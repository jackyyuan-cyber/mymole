//go:build darwin

package slimmer

import (
	"clearspace/internal/plistutil"
	"clearspace/internal/priv"
	"context"
	"debug/macho"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// Candidate describes a Universal (arm64 + x86_64) macOS app eligible for Intel-slice removal.
type Candidate struct {
	Name          string
	BundleID      string
	Path          string
	TotalBytes    int64
	ReclaimBytes  int64
	FatBinaries   []string // relative paths inside .app
	Running       bool
	Selected      bool
	SkippedReason string
}

type ScanResult struct {
	IsAppleSilicon bool
	Candidates     []Candidate
	Skipped        []Candidate
}

type SlimResult struct {
	Slimmed int
	Bytes   int64
	Issues  []string
}

// nonBinaryExts skips obvious non-Mach-O resources before opening files during bundle traversal.
var nonBinaryExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".icns": true, ".tiff": true,
	".json": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".map": true, ".css": true, ".html": true,
	".xml": true, ".plist": true, ".strings": true, ".nib": true, ".car": true, ".pak": true, ".asar": true,
	".ttf": true, ".otf": true, ".woff": true, ".woff2": true, ".wav": true, ".mp3": true, ".mp4": true, ".mov": true,
	".pdf": true, ".txt": true, ".md": true, ".zip": true, ".gz": true, ".tar": true, ".py": true, ".pyc": true,
	".rb": true, ".sh": true, ".h": true, ".c": true, ".m": true, ".swift": true, ".pem": true, ".crt": true,
}

// HostIsAppleSilicon reports whether the current Mac has an Apple Silicon CPU.
func HostIsAppleSilicon() bool {
	if runtime.GOARCH == "arm64" {
		return true
	}
	out, err := exec.Command("/usr/sbin/sysctl", "-n", "hw.optional.arm64").Output()
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

// Scan finds Developer ID-signed Universal apps whose x86_64 Mach-O slices can be safely thinned.
func Scan(ctx context.Context, home string, roots []string) (ScanResult, error) {
	res := ScanResult{IsAppleSilicon: HostIsAppleSilicon()}
	if len(roots) == 0 {
		roots = []string{"/Applications", filepath.Join(home, "Applications")}
	}
	running := priv.RunningProcessesCtx(ctx)
	rosettaIDs := loadRosettaPreferredBundles(ctx, home)
	appPaths := plistutil.WalkAppBundles(ctx, roots, 2)

	probed := make([]*Candidate, len(appPaths))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5)
	for i, p := range appPaths {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, appPath string) {
			defer wg.Done()
			defer func() { <-sem }()
			probed[idx] = inspectBundle(ctx, appPath, running, rosettaIDs)
		}(i, p)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return res, ctx.Err()
	}

	for _, c := range probed {
		if c == nil || len(c.FatBinaries) == 0 {
			continue
		}
		if c.SkippedReason != "" {
			res.Skipped = append(res.Skipped, *c)
		} else {
			res.Candidates = append(res.Candidates, *c)
		}
	}

	sort.Slice(res.Candidates, func(i, j int) bool {
		return res.Candidates[i].ReclaimBytes > res.Candidates[j].ReclaimBytes
	})
	return res, nil
}

// binarySubdirs are the bundle locations where Mach-O executables/frameworks live.
// Avoiding Contents/Resources skips tens of thousands of localization/image/asset files (10x+ faster).
var binarySubdirs = []string{
	"Contents/MacOS",
	"Contents/Frameworks",
	"Contents/PlugIns",
	"Contents/Helpers",
	"Contents/Library",
	"Contents/XPCServices",
	"Contents/SharedSupport",
}

func inspectBundle(ctx context.Context, appPath string, running map[string]bool, rosettaIDs map[string]bool) *Candidate {
	baseName := strings.TrimSuffix(filepath.Base(appPath), ".app")
	meta := plistutil.ReadBundleMeta(ctx, appPath)
	bid := meta.BundleID
	display := meta.PreferredName(baseName)

	// Fast-path eligibility gates BEFORE walking any files (10x+ speedup on ineligible apps!).
	skipReason := ""
	switch {
	case strings.HasPrefix(strings.ToLower(bid), "com.apple.") || strings.HasPrefix(appPath, "/System/"):
		skipReason = "系统受保护应用"
	case rosettaIDs[strings.ToLower(bid)]:
		skipReason = "已开启 Rosetta 运行模式"
	case func() bool { _, err := os.Stat(filepath.Join(appPath, "Contents", "_MASReceipt", "receipt")); return err == nil }():
		skipReason = "Mac App Store 签名受限"
	case !hasDeveloperIDTeam(ctx, appPath):
		skipReason = "非 Developer ID 签名"
	}

	// Quick probe: check main executable first for skipped apps so we only list actual Universal apps in Skipped,
	// without walking 100k+ files inside non-eligible bundles.
	if skipReason != "" {
		mainBin := ""
		if meta.Executable != "" {
			mainBin = filepath.Join(appPath, "Contents", "MacOS", meta.Executable)
		}
		if mainBin == "" || !plistutil.HasFatMachOMagic(mainBin) {
			return nil
		}
		x86Bytes := probeUniversalX86Bytes(mainBin)
		if info, e := os.Lstat(mainBin); e == nil {
			x86Bytes = min(x86Bytes, priv.OnDisk(info))
		}
		if x86Bytes < 512*1024 {
			return nil
		}
		return &Candidate{
			Name:          display,
			BundleID:      bid,
			Path:          appPath,
			ReclaimBytes:  x86Bytes,
			FatBinaries:   []string{filepath.Join("Contents/MacOS", meta.Executable)},
			Running:       priv.AnyProcessRunning(running, meta.Executable, baseName, display),
			SkippedReason: skipReason,
		}
	}

	// Eligible Developer ID app: scan only binary subdirectories using unsorted ReadDir(-1)
	var fatFiles []string
	var reclaimBytes int64
	var walkBin func(dir string)
	walkBin = func(dir string) {
		if ctx.Err() != nil {
			return
		}
		f, err := os.Open(dir)
		if err != nil {
			return
		}
		entries, err := f.ReadDir(-1)
		f.Close()
		if err != nil && len(entries) == 0 {
			return
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			t := e.Type()
			if t&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			full := filepath.Join(dir, name)
			if t.IsDir() {
				if name == "Resources" || name == "_CodeSignature" {
					continue
				}
				walkBin(full)
				continue
			}
			if !t.IsRegular() {
				continue
			}
			if nonBinaryExts[strings.ToLower(filepath.Ext(name))] {
				continue
			}
			info, ie := e.Info()
			if ie != nil || info.Size() < 16384 {
				continue
			}
			if !plistutil.HasFatMachOMagic(full) {
				continue
			}
			// A slice cannot give back more than its file holds on disk.
			if x86Bytes := min(probeUniversalX86Bytes(full), priv.OnDisk(info)); x86Bytes > 0 {
				if rel, rErr := filepath.Rel(appPath, full); rErr == nil {
					fatFiles = append(fatFiles, rel)
					reclaimBytes += x86Bytes
				}
			}
		}
	}

	for _, sub := range binarySubdirs {
		walkBin(filepath.Join(appPath, sub))
	}

	if len(fatFiles) == 0 || reclaimBytes < 1024*1024 {
		return nil
	}

	totalBytes, _ := priv.FastDirUsage(ctx, appPath)
	c := &Candidate{
		Name:         display,
		BundleID:     bid,
		Path:         appPath,
		TotalBytes:   totalBytes,
		ReclaimBytes: reclaimBytes,
		FatBinaries:  fatFiles,
		Running:      priv.AnyProcessRunning(running, meta.Executable, baseName, display),
	}

	// Pre-check _CodeSignature/CodeResources for hash2-sealed binaries (exact Mole slim.sh parity)
	if sealed := parseSealedHash2Keys(appPath); len(sealed) > 0 {
		for _, rel := range fatFiles {
			trimmed := strings.TrimPrefix(rel, "Contents/")
			if sealed[trimmed] {
				c.SkippedReason = "包含 hash2 强密封二进制，不可瘦身"
				return c
			}
		}
	}
	return c
}

// parseSealedHash2Keys parses Contents/_CodeSignature/CodeResources XML to identify files2 keys
// sealed by hash2 (plain-file seal) rather than cdhash (nested code seal).
func parseSealedHash2Keys(appPath string) map[string]bool {
	data, err := os.ReadFile(filepath.Join(appPath, "Contents", "_CodeSignature", "CodeResources"))
	if err != nil {
		return nil
	}
	return ParseCodeResourcesHash2(string(data))
}

// ParseCodeResourcesHash2 extracts keys under <key>files2</key> whose value dict uses <key>hash2</key> without <key>cdhash</key>.
func ParseCodeResourcesHash2(xmlText string) map[string]bool {
	idx := strings.Index(xmlText, "<key>files2</key>")
	if idx < 0 {
		return nil
	}
	sub := xmlText[idx+len("<key>files2</key>"):]
	// Stop at next top-level section (e.g. <key>rules</key>)
	if end := strings.Index(sub, "<key>rules"); end > 0 {
		sub = sub[:end]
	}
	out := make(map[string]bool)
	lines := strings.Split(sub, "\n")
	var curFile string
	inEntry := false
	hasHash2 := false
	hasCDHash := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inEntry && strings.HasPrefix(trim, "<key>") && strings.HasSuffix(trim, "</key>") {
			curFile = strings.TrimSuffix(strings.TrimPrefix(trim, "<key>"), "</key>")
		} else if curFile != "" && trim == "<dict>" {
			inEntry = true
			hasHash2 = false
			hasCDHash = false
		} else if inEntry {
			if trim == "<key>hash2</key>" {
				hasHash2 = true
			} else if trim == "<key>cdhash</key>" {
				hasCDHash = true
			} else if trim == "</dict>" {
				if hasHash2 && !hasCDHash {
					out[curFile] = true
				}
				curFile = ""
				inEntry = false
			}
		}
	}
	return out
}

// loadRosettaPreferredBundles reads LaunchServices preferences to detect apps set to "Open using Rosetta".
func loadRosettaPreferredBundles(ctx context.Context, home string) map[string]bool {
	out := make(map[string]bool)
	plistPath := filepath.Join(home, "Library", "Preferences", "com.apple.LaunchServices", "com.apple.LaunchServices.plist")
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", plistPath).Output()
	if err != nil {
		return out
	}
	// Look for x86_64 preferred architecture entries near bundle identifiers
	text := string(raw)
	if !strings.Contains(text, "x86_64") {
		return out
	}
	// Parse LSArchitecturesForX86_64 / LSBundleIDs if present
	lines := strings.Split(text, "\n")
	var lastKey string
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "<key>") && strings.HasSuffix(trim, "</key>") {
			lastKey = strings.TrimSuffix(strings.TrimPrefix(trim, "<key>"), "</key>")
		} else if strings.Contains(trim, "x86_64") && strings.Contains(lastKey, ".") {
			out[strings.ToLower(lastKey)] = true
		}
	}
	return out
}

// probeUniversalX86Bytes returns the x86_64 slice size if path is a Fat Mach-O containing both arm64 and x86_64.
func probeUniversalX86Bytes(path string) int64 {
	ff, err := macho.OpenFat(path)
	if err != nil {
		return 0
	}
	defer ff.Close()
	var hasArm64 bool
	var x86Size int64
	for _, arch := range ff.Arches {
		if arch.Cpu == macho.CpuArm64 {
			hasArm64 = true
		} else if arch.Cpu == macho.CpuAmd64 {
			x86Size += int64(arch.Size)
		}
	}
	if hasArm64 && x86Size > 0 {
		return x86Size
	}
	return 0
}

func hasDeveloperIDTeam(ctx context.Context, appPath string) bool {
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", appPath).CombinedOutput()
	if err != nil {
		return false
	}
	text := string(out)
	return strings.Contains(text, "Authority=Developer ID Application") && !strings.Contains(text, "TeamIdentifier=not set")
}

// Slim thins each selected Universal app on a clone, verifies codesign strictly,
// then atomically swaps the verified thinned app into place and sends the original to Trash.
func Slim(ctx context.Context, home string, candidates []Candidate, trashFn func(string) error, progress func(int, string)) SlimResult {
	var res SlimResult
	if !HostIsAppleSilicon() {
		res.Issues = append(res.Issues, "仅支持在 Apple Silicon Mac 上执行应用瘦身")
		return res
	}

	for i, c := range candidates {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i, c.Name)
		}
		if c.Running {
			res.Issues = append(res.Issues, c.Name+" · 应用正在运行，请先退出后再瘦身")
			continue
		}
		if err := slimSingleApp(ctx, home, c, trashFn); err != nil {
			res.Issues = append(res.Issues, c.Name+" · "+err.Error())
			continue
		}
		res.Slimmed++
		res.Bytes += c.ReclaimBytes
	}
	return res
}

func slimSingleApp(ctx context.Context, home string, c Candidate, trashFn func(string) error) error {
	tmpDir, err := os.MkdirTemp("", "clearspace-slim-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	clonePath := filepath.Join(tmpDir, filepath.Base(c.Path))
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", c.Path, clonePath).CombinedOutput(); err != nil {
		return fmt.Errorf("克隆应用失败：%s", strings.TrimSpace(string(out)))
	}

	// Thin every universal Mach-O slice inside the clone
	for _, rel := range c.FatBinaries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		binPath := filepath.Join(clonePath, rel)
		thinOut := binPath + ".arm64.tmp"
		if out, err := exec.CommandContext(ctx, "/usr/bin/lipo", "-thin", "arm64", binPath, "-output", thinOut).CombinedOutput(); err != nil {
			return fmt.Errorf("lipo 处理 %s 失败：%s", rel, strings.TrimSpace(string(out)))
		}
		if info, e := os.Stat(binPath); e == nil {
			_ = os.Chmod(thinOut, info.Mode())
		}
		if err := os.Rename(thinOut, binPath); err != nil {
			return err
		}
	}

	// Strict signature verification before touching the real app!
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", clonePath).CombinedOutput(); err != nil {
		return fmt.Errorf("瘦身后签名校验未通过，已自动放弃以保护原应用：%s", strings.TrimSpace(string(out)))
	}

	// Atomic rollback-safe swap: stage in the same parent dir first so os.Rename is atomic!
	parentDir := filepath.Dir(c.Path)
	stagedPath := c.Path + ".clearspace-slim-new"
	backupPath := c.Path + ".clearspace-slim-orig"
	_ = os.RemoveAll(stagedPath)
	_ = os.RemoveAll(backupPath)

	if err := exec.CommandContext(ctx, "/usr/bin/ditto", clonePath, stagedPath).Run(); err == nil {
		if err := os.Rename(c.Path, backupPath); err == nil {
			if err := os.Rename(stagedPath, c.Path); err != nil {
				// Immediate rollback so original app is NEVER lost
				_ = os.Rename(backupPath, c.Path)
				_ = os.RemoveAll(stagedPath)
				return fmt.Errorf("原子替换失败，已自动恢复原应用：%w", err)
			}
			// Move original backup to Trash (never leave dangling backup in /Applications)
			if trashFn != nil {
				if tErr := trashFn(backupPath); tErr != nil {
					_ = os.RemoveAll(backupPath)
				}
			} else {
				_ = os.RemoveAll(backupPath)
			}
			return nil
		}
		_ = os.RemoveAll(stagedPath)
	}

	// Fallback: parent directory (e.g. /Applications) requires administrator privileges.
	// Perform atomic swap with rollback inside one admin script, and move original into user's ~/.Trash.
	trashDest := filepath.Join(home, ".Trash", filepath.Base(c.Path)+".slim-backup")
	script := fmt.Sprintf(
		"set -e; "+
			"rm -rf %s %s; "+
			"/usr/bin/ditto %s %s; "+
			"mv %s %s; "+
			"if ! mv %s %s; then mv %s %s; rm -rf %s; exit 1; fi; "+
			"rm -rf %s && mv %s %s || rm -rf %s",
		priv.ShellQuote(stagedPath), priv.ShellQuote(backupPath),
		priv.ShellQuote(clonePath), priv.ShellQuote(stagedPath),
		priv.ShellQuote(c.Path), priv.ShellQuote(backupPath),
		priv.ShellQuote(stagedPath), priv.ShellQuote(c.Path),
		priv.ShellQuote(backupPath), priv.ShellQuote(c.Path), priv.ShellQuote(stagedPath),
		priv.ShellQuote(trashDest), priv.ShellQuote(backupPath), priv.ShellQuote(trashDest), priv.ShellQuote(backupPath),
	)
	_ = parentDir
	if _, err := priv.RunAdminScript(ctx, script); err != nil {
		if errors.Is(err, priv.ErrCanceled) {
			return err
		}
		return fmt.Errorf("替换应用失败：%w", err)
	}
	return nil
}
