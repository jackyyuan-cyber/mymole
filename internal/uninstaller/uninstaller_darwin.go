//go:build darwin

package uninstaller

import (
	"bufio"
	"clearspace/internal/plistutil"
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ConfigRef is a read-only shell/Hook/MCP configuration reference discovered after uninstall.
type ConfigRef struct {
	File    string
	Line    int
	Snippet string
}

// RelatedFile is a cache, log, preference, or support path associated with an installed app.
type RelatedFile struct {
	Path       string
	Kind       string
	Bytes      int64
	Personal   bool
	Shared     bool
	NeedsAdmin bool
	Selected   bool
}

// AppInfo describes an installed macOS application bundle and its discovered companion data.
type AppInfo struct {
	Name         string
	BundleID     string
	Version      string
	ExecName     string
	Path         string
	Bytes        int64
	LastUsed     time.Time
	Running      bool
	Protected    bool
	Related      []RelatedFile
	ConfigRefs   []ConfigRef
	Inspected    bool
	IncludeData  bool
	RelatedBytes int64
	DataBytes    int64
}

// DefaultRoots returns the standard macOS application directories.
func DefaultRoots(home string) []string {
	return []string{"/Applications", filepath.Join(home, "Applications")}
}

// Scan enumerates installed .app bundles across roots (including nested folders like Utilities/Adobe),
// using a single batched Spotlight mdls physical-size query with fast unsorted ReadDir(-1) fallback.
func Scan(ctx context.Context, home string, roots []string) ([]AppInfo, error) {
	if len(roots) == 0 {
		roots = DefaultRoots(home)
	}
	running := priv.RunningProcessesCtx(ctx)
	paths := plistutil.WalkAppBundles(ctx, roots, 2)
	spotlightSizes := batchSpotlightSizes(ctx, paths)

	results := make([]AppInfo, len(paths))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(6, runtime.NumCPU()))
	for i, p := range paths {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, appPath string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[idx] = probeApp(ctx, appPath, strings.TrimSuffix(filepath.Base(appPath), ".app"), running, spotlightSizes[appPath])
		}(i, p)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	var out []AppInfo
	for _, a := range results {
		if a.Path != "" {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes == out[j].Bytes {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Bytes > out[j].Bytes
	})
	return out, nil
}

// batchSpotlightSizes queries kMDItemPhysicalSize for all app bundles in one single mdls invocation (~30ms for 60 apps).
func batchSpotlightSizes(ctx context.Context, paths []string) map[string]int64 {
	out := make(map[string]int64, len(paths))
	if len(paths) == 0 {
		return out
	}
	const chunkSize = 100
	for start := 0; start < len(paths); start += chunkSize {
		end := min(start+chunkSize, len(paths))
		chunk := paths[start:end]
		args := append([]string{"-raw", "-nullMarker", "0", "-name", "kMDItemPhysicalSize"}, chunk...)
		raw, err := exec.CommandContext(ctx, "/usr/bin/mdls", args...).Output()
		if err != nil {
			continue
		}
		parts := strings.Split(string(raw), "\x00")
		if len(parts) < len(chunk) {
			continue
		}
		for i, p := range chunk {
			if v, err := strconv.ParseInt(strings.TrimSpace(parts[i]), 10, 64); err == nil && v > 0 {
				out[p] = v
			}
		}
	}
	return out
}

func probeApp(ctx context.Context, appPath, fallbackName string, running map[string]bool, cachedSize int64) AppInfo {
	info, err := os.Lstat(appPath)
	if err != nil || !info.IsDir() {
		return AppInfo{}
	}
	meta := plistutil.ReadBundleMeta(ctx, appPath)
	bid := meta.BundleID
	display := meta.PreferredName(fallbackName)
	ver := meta.Version
	execName := meta.Executable

	isRun := false
	if execName != "" && priv.AnyProcessRunning(running, execName) {
		isRun = true
	} else if priv.AnyProcessRunning(running, display, fallbackName) {
		isRun = true
	}

	protected := strings.HasPrefix(strings.ToLower(bid), "com.apple.") ||
		strings.HasPrefix(appPath, "/System/") ||
		strings.EqualFold(bid, "app.clearspace.cleaner")

	// Spotlight's figure is the bundle's physical size; without it, measure the same thing.
	sz := cachedSize
	if sz <= 0 {
		sz, _ = priv.FastDirUsage(ctx, appPath)
	}
	return AppInfo{
		Name:      display,
		BundleID:  bid,
		Version:   ver,
		ExecName:  execName,
		Path:      appPath,
		Bytes:     sz,
		LastUsed:  info.ModTime(),
		Running:   isRun,
		Protected: protected,
	}
}

// Inspect discovers related caches, logs, launch agents, and personal data for app.
// Personal data (Application Support, Preferences, Containers) is kept unselected by default (matching mo uninstall).
func Inspect(ctx context.Context, home string, app *AppInfo, allApps []AppInfo) {
	if app == nil || app.Path == "" {
		return
	}
	// Check if another installed copy shares this Bundle ID -> protect shared data.
	sharedBundle := false
	if app.BundleID != "" {
		for _, other := range allApps {
			if other.Path != app.Path && strings.EqualFold(other.BundleID, app.BundleID) {
				sharedBundle = true
				break
			}
		}
	}

	tokens := matchTokens(app)
	// Query real Spotlight last-used timestamp if available
	if lu := querySpotlightLastUsed(ctx, app.Path); !lu.IsZero() {
		app.LastUsed = lu
	}
	type spec struct {
		dir      string
		kind     string
		personal bool
		admin    bool
	}
	specs := []spec{
		{filepath.Join(home, "Library/Caches"), "缓存", false, false},
		{filepath.Join(home, "Library/Logs"), "日志", false, false},
		{filepath.Join(home, "Library/Saved Application State"), "窗口状态", false, false},
		{filepath.Join(home, "Library/HTTPStorages"), "网络存储", false, false},
		{filepath.Join(home, "Library/WebKit"), "网页缓存", false, false},
		{filepath.Join(home, "Library/LaunchAgents"), "用户启动项", false, false},
		{filepath.Join(home, "Library/Application Support"), "应用支持数据", true, false},
		{filepath.Join(home, "Library/Preferences"), "偏好设置", true, false},
		{filepath.Join(home, "Library/Containers"), "沙盒容器", true, false},
		{filepath.Join(home, "Library/Group Containers"), "共享容器", true, false},
		// System-level companion directories (matching mo uninstall; only scanned on real macOS installs)
		{"/Library/Caches", "系统级缓存", false, true},
		{"/Library/Logs", "系统级日志", false, true},
		{"/Library/LaunchAgents", "系统启动项", false, true},
		{"/Library/LaunchDaemons", "系统守护进程", false, true},
		{"/Library/PrivilegedHelperTools", "特权辅助工具", false, true},
		{"/Library/Application Support", "系统级支持数据", true, true},
		{"/Library/Preferences", "系统级偏好设置", true, true},
	}

	// Skip system /Library scan when running against isolated test homes
	isIsolatedHome := strings.HasPrefix(home, "/var/folders/") || strings.HasPrefix(home, "/private/var/folders/") || strings.HasPrefix(home, "/tmp/")

	var related []RelatedFile
	var relBytes, dataBytes int64
	seen := make(map[string]bool)

	for _, sp := range specs {
		if ctx.Err() != nil {
			break
		}
		if sp.admin && isIsolatedHome {
			continue
		}
		entries, err := os.ReadDir(sp.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			name := e.Name()
			if !matchesAppEntry(name, tokens) {
				continue
			}
			full := filepath.Join(sp.dir, name)
			if seen[full] {
				continue
			}
			seen[full] = true
			info, err := os.Lstat(full)
			if err != nil {
				continue
			}
			var sz int64
			if info.IsDir() {
				sz = dirSize(ctx, full)
			} else {
				sz = priv.OnDisk(info)
			}
			sel := !sp.personal && !sharedBundle
			if sp.personal && app.IncludeData && !sharedBundle && !strings.HasSuffix(sp.dir, "Group Containers") {
				sel = true
			}
			related = append(related, RelatedFile{
				Path:       full,
				Kind:       sp.kind,
				Bytes:      sz,
				Personal:   sp.personal,
				Shared:     sharedBundle,
				NeedsAdmin: sp.admin,
				Selected:   sel,
			})
			if sp.personal {
				dataBytes += sz
			} else {
				relBytes += sz
			}
		}
	}

	sort.Slice(related, func(i, j int) bool {
		if related[i].Personal != related[j].Personal {
			return !related[i].Personal
		}
		return related[i].Bytes > related[j].Bytes
	})
	app.Related = related
	app.RelatedBytes = relBytes
	app.DataBytes = dataBytes
	app.ConfigRefs = FindConfigReferences(home, *app)
	app.Inspected = true
}

func querySpotlightLastUsed(ctx context.Context, appPath string) time.Time {
	out, err := exec.CommandContext(ctx, "/usr/bin/mdls", "-raw", "-name", "kMDItemLastUsedDate", appPath).Output()
	if err != nil {
		return time.Time{}
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" || raw == "(null)" {
		return time.Time{}
	}
	if t, err := time.Parse("2006-01-02 15:04:05 -0700", raw); err == nil {
		return t
	}
	return time.Time{}
}

// FindConfigReferences scans shell profiles and AI/MCP config files read-only for lines referencing app
// (matching Mole CLI's post-uninstall configuration reference audit — never modifies any file).
func FindConfigReferences(home string, app AppInfo) []ConfigRef {
	needles := []string{strings.ToLower(app.Path)}
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(app.Path), ".app"))
	if len(base) >= 4 {
		needles = append(needles, base+".app")
	}
	if len(app.BundleID) >= 6 {
		needles = append(needles, strings.ToLower(app.BundleID))
	}

	cfgFiles := []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".zprofile"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".config/fish/config.fish"),
		filepath.Join(home, ".claude/settings.json"),
		filepath.Join(home, ".cursor/mcp.json"),
		filepath.Join(home, ".gemini/settings.json"),
	}

	var refs []ConfigRef
	for _, p := range cfgFiles {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := sc.Text()
			low := strings.ToLower(line)
			for _, nd := range needles {
				if strings.Contains(low, nd) {
					snip := strings.TrimSpace(line)
					if len(snip) > 96 {
						snip = snip[:96] + "…"
					}
					refs = append(refs, ConfigRef{File: p, Line: lineNo, Snippet: snip})
					break
				}
			}
			if len(refs) >= 12 {
				break
			}
		}
		f.Close()
		if len(refs) >= 12 {
			break
		}
	}
	return refs
}

func matchTokens(app *AppInfo) []string {
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if len(s) >= 4 {
			out = append(out, s)
		}
	}
	if app.BundleID != "" {
		add(app.BundleID)
	}
	base := strings.TrimSuffix(filepath.Base(app.Path), ".app")
	add(base)
	if app.Name != "" && !strings.EqualFold(app.Name, base) {
		add(app.Name)
	}
	return out
}

func matchesAppEntry(entryName string, tokens []string) bool {
	low := strings.ToLower(entryName)
	lowNoExt := strings.TrimSuffix(strings.TrimSuffix(low, ".plist"), ".savedstate")
	for _, tok := range tokens {
		if low == tok || lowNoExt == tok {
			return true
		}
		// Match reverse-DNS bundle ID prefixes (e.g. com.vendor.app.helper or TEAMID.com.vendor.app)
		if strings.Contains(tok, ".") {
			if strings.HasPrefix(lowNoExt, tok+".") || strings.HasSuffix(lowNoExt, "."+tok) {
				return true
			}
		}
	}
	return false
}

// Result reports the outcome of an uninstall operation.
type Result struct {
	Removed int
	Bytes   int64
	Issues  []string
}

// Remove uninstalls app and all currently selected related files.
// Aligns with Mole CLI: defaults to Trash (permanent=false), optional permanent delete (permanent=true),
// and escalates via macOS admin prompt only when a path lacks user write permission.
func Remove(ctx context.Context, home string, app AppInfo, permanent bool, trashFn func(string) error) Result {
	var res Result
	if app.Protected {
		res.Issues = append(res.Issues, app.Name+" · 受系统保护，禁止卸载")
		return res
	}
	if app.Running {
		res.Issues = append(res.Issues, app.Name+" · 应用正在运行，请先退出后再卸载")
		return res
	}
	protected, _ := whitelist.Load(home)

	type target struct {
		path  string
		bytes int64
	}
	targets := []target{{path: app.Path, bytes: app.Bytes}}
	for _, rf := range app.Related {
		if !rf.Selected || rf.Shared {
			continue
		}
		if protected != nil && protected.Contains(rf.Path) {
			res.Issues = append(res.Issues, rf.Path+" · 已受 Mole 白名单保护，已跳过")
			continue
		}
		targets = append(targets, target{path: rf.Path, bytes: rf.Bytes})
	}

	var needAdmin []target
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		if err := priv.TrashOrRemove(t.path, permanent, trashFn); err != nil {
			if errors.Is(err, fs.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "permission") || strings.Contains(strings.ToLower(err.Error()), "operation not permitted") {
				needAdmin = append(needAdmin, t)
				continue
			}
			res.Issues = append(res.Issues, t.path+" · "+err.Error())
			continue
		}
		res.Removed++
		res.Bytes += t.bytes
	}

	if len(needAdmin) > 0 && ctx.Err() == nil {
		paths := make([]string, len(needAdmin))
		for i, t := range needAdmin {
			paths[i] = t.path
		}
		if err := priv.RemovePathsAdmin(ctx, paths); err != nil {
			res.Issues = append(res.Issues, "管理员权限卸载失败 · "+err.Error())
		} else {
			for _, t := range needAdmin {
				res.Removed++
				res.Bytes += t.bytes
			}
		}
	}
	return res
}

// dirSize is what a leftover folder holds on disk (see priv.OnDisk).
func dirSize(ctx context.Context, root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if fi, e := d.Info(); e == nil {
			total += priv.OnDisk(fi)
		}
		return nil
	})
	return total
}
