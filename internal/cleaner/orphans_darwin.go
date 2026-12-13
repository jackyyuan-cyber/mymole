//go:build darwin

package cleaner

import (
	"clearspace/internal/permissions"
	"clearspace/internal/plistutil"
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// coreProtectedBundlePrefixes protects Apple system bundles, common runtimes, and Mole/Clearspace itself
// from ever being flagged as orphaned app data.
var coreProtectedBundlePrefixes = []string{
	"com.apple.",
	"apple.",
	"group.com.apple.",
	"app.clearspace.",
	"com.mole.",
	"org.macosforge.",
	"com.google.keystone",
	"com.microsoft.autoupdate",
	"org.mozilla.",
	"com.docker.",
	"com.orbstack.",
	"com.cloudflare.",
	"io.tailscale.",
}

// collectInstalledBundleIDs recursively discovers installed .app bundles (up to depth 3 inside
// /Applications, ~/Applications, /System/Applications, Input Methods — catching Utilities, Adobe, Setapp, IMEs, etc.),
// their embedded LoginItems/PlugIns/XPCServices, and active LaunchAgents so installed apps are never misclassified as orphans.
func collectInstalledBundleIDs(ctx context.Context, home string, appRoots []string) map[string]bool {
	ids := make(map[string]bool, 384)
	roots := append([]string(nil), appRoots...)
	for _, r := range appRoots {
		if filepath.Clean(r) == "/Applications" {
			roots = append(roots,
				"/Library/Input Methods",
				filepath.Join(home, "Library", "Input Methods"),
				"/System/Library/Input Methods",
			)
			break
		}
	}
	bundles := plistutil.WalkAppBundles(ctx, roots, 3)

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, runtime.NumCPU()))
	for _, appPath := range bundles {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(p string) {
			defer wg.Done()
			defer func() { <-sem }()
			base := strings.ToLower(strings.TrimSuffix(filepath.Base(p), ".app"))
			bid := plistutil.ReadBundleIDFast(ctx, p)
			embedded := collectEmbeddedBundleIDs(ctx, p)
			mu.Lock()
			ids[base] = true
			if bid != "" {
				ids[strings.ToLower(bid)] = true
			}
			for _, sub := range embedded {
				ids[sub] = true
			}
			mu.Unlock()
		}(appPath)
	}
	wg.Wait()

	// Active LaunchAgents / LaunchDaemons also claim their bundle IDs.
	for _, agentDir := range []string{
		filepath.Join(home, "Library", "LaunchAgents"),
		"/Library/LaunchAgents",
		"/Library/LaunchDaemons",
	} {
		if entries, err := os.ReadDir(agentDir); err == nil {
			for _, e := range entries {
				name := e.Name()
				if !strings.HasSuffix(name, ".plist") {
					continue
				}
				label := strings.ToLower(strings.TrimSuffix(name, ".plist"))
				ids[label] = true
			}
		}
	}
	return ids
}

// collectEmbeddedBundleIDs reads CFBundleIdentifier from LoginItems, PlugIns, Helpers, and XPCServices inside an .app bundle.
func collectEmbeddedBundleIDs(ctx context.Context, appPath string) []string {
	subDirs := []string{
		filepath.Join(appPath, "Contents", "Library", "LoginItems"),
		filepath.Join(appPath, "Contents", "PlugIns"),
		filepath.Join(appPath, "Contents", "XPCServices"),
		filepath.Join(appPath, "Contents", "Helpers"),
	}
	var out []string
	for _, dir := range subDirs {
		if ctx.Err() != nil {
			break
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			low := strings.ToLower(e.Name())
			if !strings.HasSuffix(low, ".app") && !strings.HasSuffix(low, ".appex") && !strings.HasSuffix(low, ".xpc") {
				continue
			}
			if bid := plistutil.ReadBundleIDFast(ctx, filepath.Join(dir, e.Name())); bid != "" {
				out = append(out, strings.ToLower(bid))
			}
		}
	}
	return out
}

var helperSuffixes = []string{
	"-launchatloginhelper",
	".launchatloginhelper",
	"launchatloginhelper",
	"-launchhelper",
	".launchhelper",
	"launchhelper",
	"-loginhelper",
	".loginhelper",
	"loginhelper",
	"-helper",
	".helper",
	"helper",
	"-launcher",
	"launcher",
	"-updater",
	"updater",
}

// isOwnedByInstalled reports whether a reverse-DNS bundle ID belongs to an installed app or one of its helpers.
func isOwnedByInstalled(lowBID string, installed map[string]bool) bool {
	if installed[lowBID] {
		return true
	}
	for inst := range installed {
		if !strings.Contains(inst, ".") {
			continue
		}
		if strings.HasPrefix(lowBID, inst+".") || strings.HasPrefix(inst, lowBID+".") || strings.HasPrefix(lowBID, inst+"-") {
			return true
		}
	}
	for _, suf := range helperSuffixes {
		if strings.HasSuffix(lowBID, suf) {
			trimmed := strings.TrimSuffix(lowBID, suf)
			if len(trimmed) >= 6 && strings.Contains(trimmed, ".") {
				if installed[trimmed] {
					return true
				}
				for inst := range installed {
					if strings.Contains(inst, ".") && (strings.HasPrefix(trimmed, inst+".") || strings.HasPrefix(inst, trimmed+".") || inst == trimmed) {
						return true
					}
				}
			}
		}
	}
	return false
}

func isProtectedBundleName(name string) bool {
	low := strings.ToLower(name)
	for _, pref := range coreProtectedBundlePrefixes {
		if strings.HasPrefix(low, pref) {
			return true
		}
	}
	return false
}

// looksLikeReverseDNS matches bundle-style names such as "com.vendor.app" or "io.foo.bar".
func looksLikeReverseDNS(name string) bool {
	if strings.HasPrefix(name, ".") || strings.Contains(name, " ") {
		return false
	}
	parts := strings.Split(name, ".")
	if len(parts) < 3 {
		return false
	}
	first := strings.ToLower(parts[0])
	switch first {
	case "com", "org", "net", "io", "app", "dev", "me", "co", "ai", "cn", "jp", "de", "uk", "fr", "cc", "xyz", "tv", "fm", "so", "gg":
		return true
	}
	return false
}

// scanOrphans finds reverse-DNS folders/files in Library/* that belong to uninstalled apps.
func scanOrphans(ctx context.Context, home string, now time.Time, retention time.Duration, appRoots []string, protected *whitelist.Set) ([]Item, []string) {
	installed := collectInstalledBundleIDs(ctx, home, appRoots)
	if len(installed) == 0 {
		// Fail closed if we couldn't read any installed apps (e.g., isolated test dir without /Applications).
		return nil, nil
	}

	var items []Item
	var issues []string
	targets := []struct {
		rel      string
		stripExt string
	}{
		{"Library/Caches", ""},
		{"Library/Saved Application State", ".savedState"},
		{"Library/HTTPStorages", ""},
		{"Library/WebKit", ""},
		{"Library/Containers", ""},
		{"Library/Preferences", ".plist"},
	}

	for _, t := range targets {
		if ctx.Err() != nil {
			return items, issues
		}
		dir := filepath.Join(home, t.rel)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return items, issues
			}
			name := e.Name()
			if t.stripExt != "" && !strings.HasSuffix(name, t.stripExt) {
				continue
			}
			bid := strings.TrimSuffix(name, t.stripExt)
			if !looksLikeReverseDNS(bid) || isProtectedBundleName(bid) {
				continue
			}
			lowBID := strings.ToLower(bid)
			if isOwnedByInstalled(lowBID, installed) {
				continue
			}

			fullPath := filepath.Join(dir, name)
			if protected != nil && protected.Contains(fullPath) {
				continue
			}
			info, err := os.Lstat(fullPath)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if retention > 0 && info.ModTime().After(now.Add(-retention)) {
				continue
			}
			sz := dirOrFileSize(ctx, fullPath, info)
			if sz <= 0 {
				continue
			}
			needsFDA := t.rel == "Library/Containers" && permissions.IsContainerProtected(fullPath)
			items = append(items, Item{
				Path:          fullPath,
				Group:         Orphans,
				Bytes:         sz,
				Modified:      info.ModTime(),
				IsDir:         info.IsDir(),
				NeedsFullDisk: needsFDA,
				Label:         bid + " (" + filepath.Base(t.rel) + ")",
			})
		}
	}
	// Also audit /Library/PrivilegedHelperTools for non-Apple orphaned privileged helpers
	if entries, err := os.ReadDir("/Library/PrivilegedHelperTools"); err == nil {
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			name := e.Name()
			if !looksLikeReverseDNS(name) || isProtectedBundleName(name) {
				continue
			}
			low := strings.ToLower(name)
			if isOwnedByInstalled(low, installed) {
				continue
			}
			full := filepath.Join("/Library/PrivilegedHelperTools", name)
			if protected != nil && protected.Contains(full) {
				continue
			}
			if info, e := os.Lstat(full); e == nil && info.Mode().IsRegular() && info.Size() > 0 {
				items = append(items, Item{
					Path:       full,
					Group:      Orphans,
					Bytes:      priv.OnDisk(info),
					Modified:   info.ModTime(),
					NeedsAdmin: true,
					Label:      name + " (PrivilegedHelper)",
				})
			}
		}
	}

	return items, issues
}

// scanMacOSInstallersAndFailedBackups finds leftover "Install macOS *.app" bundles and interrupted Time Machine backups.
func scanMacOSInstallersAndFailedBackups(ctx context.Context, protected *whitelist.Set) []Item {
	var out []Item
	if entries, err := os.ReadDir("/Applications"); err == nil {
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			name := e.Name()
			if !strings.HasPrefix(name, "Install macOS ") || !strings.HasSuffix(name, ".app") {
				continue
			}
			full := filepath.Join("/Applications", name)
			if protected != nil && protected.Contains(full) {
				continue
			}
			if info, e := os.Lstat(full); e == nil && info.IsDir() {
				sz := dirOrFileSize(ctx, full, info)
				if sz > 0 {
					out = append(out, Item{
						Path:       full,
						Group:      System,
						Bytes:      sz,
						Modified:   info.ModTime(),
						IsDir:      true,
						NeedsAdmin: true,
						Label:      "系统安装器残留 · " + name,
					})
				}
			}
		}
	}
	// Scan external volumes for failed Time Machine *.inProgress / *.interrupted backups
	for _, vol := range ExternalVolumes() {
		if ctx.Err() != nil {
			break
		}
		entries, err := os.ReadDir(vol)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".inProgress") && !strings.HasSuffix(name, ".interrupted") {
				continue
			}
			full := filepath.Join(vol, name)
			if protected != nil && protected.Contains(full) {
				continue
			}
			if info, e := os.Lstat(full); e == nil {
				out = append(out, Item{
					Path:       full,
					Group:      System,
					Bytes:      dirOrFileSize(ctx, full, info),
					Modified:   info.ModTime(),
					IsDir:      info.IsDir(),
					NeedsAdmin: true,
					Label:      "失败的时间机器备份 · " + name,
				})
			}
		}
	}
	return out
}

// ExternalVolumes returns mounted non-system external volume paths under /Volumes.
func ExternalVolumes() []string {
	entries, err := os.ReadDir("/Volumes")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "Macintosh HD" || strings.HasPrefix(name, "com.apple.") {
			continue
		}
		full := filepath.Join("/Volumes", name)
		if info, err := os.Lstat(full); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			out = append(out, full)
		}
	}
	return out
}

// ScanExternalVolume scans an external disk volume for junk metadata (.DS_Store, ._*, .TemporaryItems).
func ScanExternalVolume(ctx context.Context, home, volPath string) ([]Item, error) {
	protected, err := whitelist.Load(home)
	if err != nil {
		return nil, err
	}
	clean := filepath.Clean(volPath)
	if !strings.HasPrefix(clean, "/Volumes/") || clean == "/Volumes/Macintosh HD" {
		return nil, os.ErrInvalid
	}
	var items []Item
	baseDepth := strings.Count(clean, string(filepath.Separator))
	_ = filepath.WalkDir(clean, func(path string, d os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != clean {
				if d.Name() == ".Spotlight-V100" || d.Name() == ".fseventsd" || strings.Count(path, string(filepath.Separator))-baseDepth > 5 {
					return fs.SkipDir
				}
				if protected != nil && protected.Contains(path) {
					return fs.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() || (protected != nil && protected.Contains(path)) {
			return nil
		}
		name := d.Name()
		if name == ".DS_Store" || strings.HasPrefix(name, "._") {
			if info, e := d.Info(); e == nil && info.Size() > 0 {
				items = append(items, Item{
					Path:     path,
					Group:    TrashMeta,
					Bytes:    priv.OnDisk(info),
					Modified: info.ModTime(),
					Label:    "外接卷元数据 · " + name,
				})
			}
		}
		return nil
	})
	return items, ctx.Err()
}

// scanLocalSnapshots enumerates macOS APFS Time Machine local snapshots via tmutil.
func scanLocalSnapshots(ctx context.Context) []Item {
	out, err := exec.CommandContext(ctx, "/usr/bin/tmutil", "listlocalsnapshots", "/").Output()
	if err != nil {
		return nil
	}
	var items []Item
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "com.apple.TimeMachine.") {
			continue
		}
		snapDate := strings.TrimPrefix(line, "com.apple.TimeMachine.")
		snapDate = strings.TrimSuffix(snapDate, ".local")
		items = append(items, Item{
			Path:       "tm-snapshot://" + snapDate,
			Group:      System,
			Bytes:      0,
			Modified:   time.Now(),
			NeedsAdmin: true,
			IsSnapshot: true,
			SnapshotID: snapDate,
			Label:      "Time Machine 本地快照 · " + snapDate,
		})
	}
	return items
}

func deleteLocalSnapshotsAdmin(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var cmds []string
	for _, id := range ids {
		cmds = append(cmds, "/usr/bin/tmutil deletelocalsnapshots "+priv.ShellQuote(id))
	}
	_, err := priv.RunAdminScript(ctx, strings.Join(cmds, " && "))
	return err
}

func dirOrFileSize(ctx context.Context, root string, info os.FileInfo) int64 {
	if !info.IsDir() {
		return priv.OnDisk(info)
	}
	sz, _ := priv.FastDirUsage(ctx, root)
	return sz
}
