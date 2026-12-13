//go:build darwin

package cleaner

import (
	"clearspace/internal/permissions"
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Item represents a scanned candidate ready for review and cleanup.
type Item struct {
	Path          string
	Group         int
	Bytes         int64 // what removing it frees: bytes held on disk, not file length
	FileCount     int64 // >1 for aggregated cache directories
	Modified      time.Time
	IsDir         bool
	Aggregated    bool // true when representing a cache directory unit whose eligible files will be cleaned
	NeedsAdmin    bool
	NeedsFullDisk bool // true when gated by macOS Full Disk Access (e.g. ~/Library/Containers)
	IsSnapshot    bool
	SnapshotID    string
	Label         string
	file, parent  os.FileInfo
}

type ScanResult struct {
	Items   [CategoryCount][]Item
	Issues  []string
	Skipped []string
}

type ScanOptions struct {
	Retention       time.Duration // minimum age; 0 cleans regardless of age
	AggregateCaches bool          // aggregate large app/browser/tool caches by directory unit (Mole CLI style)
	IncludeSystem   bool
	IncludeOrphans  bool
	IncludeTrash    bool
	AppRoots        []string // installed app roots for orphan cross-checking
}

type CleanOptions struct {
	Permanent bool // true = permanent delete (Mole CLI default); false = move to Trash
	TrashFn   func(string) error
}

type Progress func(group int)

// DefaultScanOptions returns full Mole CLI-aligned options for real user scans.
func DefaultScanOptions(home string, retention time.Duration) ScanOptions {
	return ScanOptions{
		Retention:       retention,
		AggregateCaches: true,
		IncludeSystem:   true,
		IncludeOrphans:  true,
		IncludeTrash:    true,
		AppRoots:        []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications"},
	}
}

// Scan preserves backward compatibility for user-level isolated scans (7-day retention, file-level, user home only).
func Scan(ctx context.Context, home string, now time.Time, progress Progress) (ScanResult, error) {
	return ScanWithOptions(ctx, home, now, ScanOptions{
		Retention:       Retention,
		AggregateCaches: false,
		IncludeSystem:   false,
		IncludeOrphans:  false,
		IncludeTrash:    false,
	}, progress)
}

// ScanWithOptions scans all configured categories concurrently with whitelist, process, and symlink safety guards.
func ScanWithOptions(ctx context.Context, home string, now time.Time, opts ScanOptions, progress Progress) (ScanResult, error) {
	var out ScanResult
	actual, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(actual) || actual == "/" {
		return out, errors.New("无法访问用户主目录")
	}
	protected, err := whitelist.Load(actual)
	if err != nil {
		return out, err
	}
	running := priv.RunningProcessesCtx(ctx)

	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	workers := max(4, min(runtime.NumCPU(), 8))
	sem := make(chan struct{}, workers)

	for group := 0; group < CategoryCount; group++ {
		if ctx.Err() != nil {
			break
		}
		cat := Categories[group]
		wg.Add(1)
		sem <- struct{}{}
		go func(g int, category Category) {
			defer wg.Done()
			defer func() { <-sem }()
			if progress != nil {
				progress(g)
			}
			var local ScanResult
			var gErr error
			switch g {
			case Orphans:
				if opts.IncludeOrphans {
					items, issues := scanOrphans(ctx, actual, now, opts.Retention, opts.AppRoots, protected)
					local.Items[g] = items
					local.Issues = issues
				}
			case TrashMeta:
				if opts.IncludeTrash {
					scanTrashAndMeta(ctx, actual, protected, &local)
				}
			case System:
				if opts.IncludeSystem {
					scanSystemTargets(ctx, now, opts.Retention, protected, &local)
				}
			default:
				if opts.AggregateCaches && (g == Apps || g == Browsers || g == Tools) {
					gErr = scanAggregatedGroup(ctx, actual, g, category, now, opts.Retention, protected, running, &local)
				} else {
					gErr = scanStandardGroup(ctx, actual, g, category, now, opts.Retention, protected, running, &local)
				}
			}

			items := local.Items[g]
			sort.Slice(items, func(i, j int) bool {
				if items[i].Bytes == items[j].Bytes {
					return items[i].Path < items[j].Path
				}
				return items[i].Bytes > items[j].Bytes
			})

			mu.Lock()
			if gErr != nil && firstErr == nil {
				firstErr = gErr
			}
			out.Items[g] = items
			out.Issues = append(out.Issues, local.Issues...)
			out.Skipped = append(out.Skipped, local.Skipped...)
			mu.Unlock()
		}(group, cat)
	}
	wg.Wait()
	if firstErr != nil {
		return ScanResult{}, firstErr
	}
	return out, ctx.Err()
}

// multiUnitCacheRoots are roots whose immediate children are distinct projects/apps
// (e.g., Xcode/DerivedData/<Project>, JetBrains/<IDE>) and should be listed per child folder.
var multiUnitCacheRoots = map[string]bool{
	"Library/Developer/Xcode/DerivedData": true,
	"Library/Caches/JetBrains":            true,
	"Library/Caches/Firefox/Profiles":     true,
}

// scanAggregatedGroup scans large cache roots concurrently and aggregates them into clean directory-level items,
// cutting 280,000+ hash-blob entries down to ~30-100 human-readable cache units and speeding up scans & deletes 10x+.
func scanAggregatedGroup(ctx context.Context, actual string, group int, category Category, now time.Time, retention time.Duration, protected *whitelist.Set, running map[string]bool, out *ScanResult) error {
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, min(runtime.NumCPU(), 8)))

	for _, rel := range category.Roots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		root := filepath.Join(actual, rel)
		if protected.Contains(root) {
			continue
		}
		if group == Browsers {
			if procs, ok := browserProcessNames[rel]; ok && priv.AnyProcessRunning(running, procs...) {
				mu.Lock()
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s 运行中，已跳过活跃缓存", procs[0]))
				mu.Unlock()
				continue
			}
			if supRel, ok := browserSingletonRoots[rel]; ok && priv.SingletonLockLive(filepath.Join(actual, supRel)) {
				mu.Lock()
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s 检测到活跃锁，已跳过", filepath.Base(rel)))
				mu.Unlock()
				continue
			}
		}
		if group == Tools {
			if procs, ok := toolProcessNames[rel]; ok && priv.AnyProcessRunning(running, procs...) {
				mu.Lock()
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s 正在运行，已跳过活跃缓存", procs[0]))
				mu.Unlock()
				continue
			}
		}

		physical, err := filepath.EvalSymlinks(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || physical != root {
			continue
		}

		type unit struct {
			path  string
			label string
		}
		var unitsToScan []unit
		if multiUnitCacheRoots[rel] {
			if entries, err := os.ReadDir(root); err == nil {
				for _, e := range entries {
					if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
						p := filepath.Join(root, e.Name())
						if !protected.Contains(p) {
							unitsToScan = append(unitsToScan, unit{
								path:  p,
								label: filepath.Base(rel) + " · " + e.Name(),
							})
						}
					}
				}
			}
		} else {
			unitsToScan = []unit{{path: root, label: friendlyCacheName(rel)}}
		}

		for _, u := range unitsToScan {
			wg.Add(1)
			sem <- struct{}{}
			go func(un unit) {
				defer wg.Done()
				defer func() { <-sem }()
				sz, cnt, latest := measureEligibleCacheDir(ctx, un.path, group, now, retention, protected)
				if cnt == 0 || sz <= 0 {
					return
				}
				lbl := fmt.Sprintf("%s（%d 个文件）", un.label, cnt)
				mu.Lock()
				out.Items[group] = append(out.Items[group], Item{
					Path:       un.path,
					Group:      group,
					Bytes:      sz,
					FileCount:  cnt,
					Modified:   latest,
					IsDir:      true,
					Aggregated: true,
					Label:      lbl,
				})
				mu.Unlock()
			}(u)
		}
	}
	wg.Wait()
	return ctx.Err()
}

func friendlyCacheName(rel string) string {
	switch rel {
	case ".npm/_cacache/content-v2", ".npm/_cacache/tmp", ".npm/_prebuilds":
		return "npm · " + filepath.Base(rel)
	case ".tnpm/_cacache/content-v2":
		return "tnpm 缓存"
	case ".bun/install/cache":
		return "Bun 离线缓存"
	case ".cargo/registry/cache":
		return "Cargo Registry 缓存"
	case ".gradle/caches":
		return "Gradle 构建缓存"
	case ".m2/repository":
		return "Maven 本地仓库缓存"
	case "Library/Caches/go-build":
		return "Go 编译缓存 (go-build)"
	case "Library/Caches/Homebrew":
		return "Homebrew 下载缓存"
	case "Library/Caches/pnpm":
		return "pnpm 存储缓存"
	case "Library/Caches/Yarn":
		return "Yarn 缓存"
	case "Library/Caches/pip":
		return "pip 缓存"
	case "Library/Caches/uv":
		return "uv Python 缓存"
	case "Library/Developer/Xcode/iOS DeviceSupport":
		return "Xcode iOS 设备支持包"
	case "Library/Developer/CoreSimulator/Caches":
		return "CoreSimulator 模拟器缓存"
	default:
		return filepath.Base(rel)
	}
}

// measureEligibleCacheDir walks dir using macOS getattrlistbulk(2) (zero per-file lstat syscalls)
// and fans out top-level subdirectories across workers for massive caches like go-build or npm/_cacache.
func measureEligibleCacheDir(ctx context.Context, root string, group int, now time.Time, retention time.Duration, protected *whitelist.Set) (totalBytes, count int64, latest time.Time) {
	cutoff := now.Add(-retention)
	walkSub := func(startDir string) (bytes int64, cnt int64, mod time.Time) {
		var walk func(dir string)
		walk = func(dir string) {
			if ctx.Err() != nil {
				return
			}
			entries, err := priv.BulkReadDir(dir)
			if err != nil {
				return
			}
			for _, e := range entries {
				if ctx.Err() != nil {
					return
				}
				if e.IsLink {
					continue
				}
				full := filepath.Join(dir, e.Name)
				if e.IsDir {
					if strings.HasPrefix(e.Name, ".") || (protected != nil && protected.Contains(full)) {
						continue
					}
					walk(full)
					continue
				}
				if !e.IsReg || e.Size <= 0 || e.Nlink != 1 || !matches(group, full) || (protected != nil && protected.Contains(full)) {
					continue
				}
				if retention > 0 && e.ModTime.After(cutoff) {
					continue
				}
				bytes += e.Alloc
				cnt++
				if e.ModTime.After(mod) {
					mod = e.ModTime
				}
			}
		}
		walk(startDir)
		return bytes, cnt, mod
	}

	topEntries, err := priv.BulkReadDir(root)
	if err != nil {
		return 0, 0, time.Time{}
	}
	var subDirs []string
	for _, e := range topEntries {
		if ctx.Err() != nil {
			return totalBytes, count, latest
		}
		if e.IsLink {
			continue
		}
		full := filepath.Join(root, e.Name)
		if e.IsDir {
			if strings.HasPrefix(e.Name, ".") || (protected != nil && protected.Contains(full)) {
				continue
			}
			subDirs = append(subDirs, full)
			continue
		}
		if !e.IsReg || e.Size <= 0 || e.Nlink != 1 || !matches(group, full) || (protected != nil && protected.Contains(full)) {
			continue
		}
		if retention > 0 && e.ModTime.After(cutoff) {
			continue
		}
		totalBytes += e.Alloc
		count++
		if e.ModTime.After(latest) {
			latest = e.ModTime
		}
	}

	if len(subDirs) < 4 {
		for _, sd := range subDirs {
			b, c, m := walkSub(sd)
			totalBytes += b
			count += c
			if m.After(latest) {
				latest = m
			}
		}
		return totalBytes, count, latest
	}

	type part struct {
		b int64
		c int64
		m time.Time
	}
	parts := make([]part, len(subDirs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, min(runtime.NumCPU(), len(subDirs))))
	for i, sd := range subDirs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, d string) {
			defer wg.Done()
			defer func() { <-sem }()
			b, c, m := walkSub(d)
			parts[idx] = part{b: b, c: c, m: m}
		}(i, sd)
	}
	wg.Wait()
	for _, p := range parts {
		totalBytes += p.b
		count += p.c
		if p.m.After(latest) {
			latest = p.m
		}
	}
	return totalBytes, count, latest
}

// cleanAggregatedDir removes only eligible, non-protected files inside an aggregated cache directory,
// then prunes empty subdirectories while leaving the root directory itself intact.
func cleanAggregatedDir(ctx context.Context, root string, group int, now time.Time, retention time.Duration, protected *whitelist.Set, permanent bool, trashFn func(string) error) (bytesFreed int64, errCount int) {
	cutoff := now.Add(-retention)
	var walk func(dir string) bool
	walk = func(dir string) bool {
		if ctx.Err() != nil {
			return false
		}
		f, err := os.Open(dir)
		if err != nil {
			return false
		}
		entries, err := f.ReadDir(-1)
		f.Close()
		if err != nil && len(entries) == 0 {
			return false
		}
		allRemoved := true
		for _, e := range entries {
			if ctx.Err() != nil {
				return false
			}
			t := e.Type()
			name := e.Name()
			full := filepath.Join(dir, name)
			if t&os.ModeSymlink != 0 || (protected != nil && protected.Contains(full)) {
				allRemoved = false
				continue
			}
			if t.IsDir() {
				if strings.HasPrefix(name, ".") {
					allRemoved = false
					continue
				}
				if walk(full) {
					_ = os.Remove(full) // remove now-empty subdir
				} else {
					allRemoved = false
				}
				continue
			}
			if !t.IsRegular() || !matches(group, full) {
				allRemoved = false
				continue
			}
			info, ie := e.Info()
			if ie != nil || info.Size() <= 0 {
				allRemoved = false
				continue
			}
			if retention > 0 && info.ModTime().After(cutoff) {
				allRemoved = false
				continue
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || st.Nlink != 1 {
				allRemoved = false
				continue
			}
			var rErr error
			if permanent || trashFn == nil {
				rErr = os.Remove(full)
			} else {
				rErr = trashFn(full)
			}
			if rErr != nil {
				errCount++
				allRemoved = false
				continue
			}
			bytesFreed += priv.OnDisk(info)
		}
		return allRemoved && dir != root
	}
	walk(root)
	return bytesFreed, errCount
}

func scanStandardGroup(ctx context.Context, actual string, group int, category Category, now time.Time, retention time.Duration, protected *whitelist.Set, running map[string]bool, out *ScanResult) error {
	for _, relative := range category.Roots {
		if err := ctx.Err(); err != nil {
			return err
		}
		root := filepath.Join(actual, relative)
		if protected.Contains(root) {
			continue
		}
		// Browser live-process & SingletonLock guard
		if group == Browsers {
			if procs, ok := browserProcessNames[relative]; ok && priv.AnyProcessRunning(running, procs...) {
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s 运行中，已跳过活跃缓存", procs[0]))
				continue
			}
			if supRel, ok := browserSingletonRoots[relative]; ok && priv.SingletonLockLive(filepath.Join(actual, supRel)) {
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s 检测到活跃锁，已跳过", filepath.Base(relative)))
				continue
			}
		}
		// Package manager live-process guard (matching Mole's pnpm/brew busy skip)
		if group == Tools {
			if procs, ok := toolProcessNames[relative]; ok && priv.AnyProcessRunning(running, procs...) {
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s 正在运行，已跳过活跃缓存", procs[0]))
				continue
			}
		}

		physical, err := filepath.EvalSymlinks(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			out.Issues = append(out.Issues, fmt.Sprintf("%s · %v", relative, err))
			continue
		}
		if physical != root {
			continue
		}
		var lastDir string
		var parent os.FileInfo
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if e := ctx.Err(); e != nil {
				return e
			}
			if walkErr != nil {
				if !errors.Is(walkErr, fs.ErrNotExist) && !errors.Is(walkErr, fs.ErrPermission) {
					out.Issues = append(out.Issues, walkErr.Error())
				}
				return nil
			}
			if d.IsDir() {
				if protected.Contains(path) || path != root && (strings.HasPrefix(d.Name(), ".") || (group == Logs && path == filepath.Join(actual, "Library/Logs/DiagnosticReports"))) {
					return fs.SkipDir
				}
				return nil
			}
			if path == root || !d.Type().IsRegular() || !matches(group, path) || protected.Contains(path) {
				return nil
			}
			info, e := d.Info()
			if e != nil {
				if !errors.Is(e, fs.ErrNotExist) && !errors.Is(e, fs.ErrPermission) {
					out.Issues = append(out.Issues, e.Error())
				}
				return nil
			}
			if !eligibleWithRetention(info, now, retention) {
				return nil
			}
			dir := filepath.Dir(path)
			if dir != lastDir {
				dirInfo, e := os.Lstat(dir)
				if e != nil {
					out.Issues = append(out.Issues, e.Error())
					return nil
				}
				parent, lastDir = dirInfo, dir
			}
			if !parent.IsDir() {
				return nil
			}
			out.Items[group] = append(out.Items[group], Item{
				Path:     path,
				Group:    group,
				Bytes:    priv.OnDisk(info),
				Modified: info.ModTime(),
				file:     info,
				parent:   parent,
			})
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func scanTrashAndMeta(ctx context.Context, actual string, protected *whitelist.Set, out *ScanResult) {
	// 1. ~/.Trash entries (unless protected by whitelist)
	trashDir := filepath.Join(actual, ".Trash")
	if !protected.Contains(trashDir) {
		if entries, err := os.ReadDir(trashDir); err == nil {
			for _, e := range entries {
				if ctx.Err() != nil {
					return
				}
				if e.Name() == ".DS_Store" {
					continue
				}
				full := filepath.Join(trashDir, e.Name())
				if protected.Contains(full) {
					continue
				}
				info, err := os.Lstat(full)
				if err != nil {
					continue
				}
				sz := dirOrFileSize(ctx, full, info)
				out.Items[TrashMeta] = append(out.Items[TrashMeta], Item{
					Path:     full,
					Group:    TrashMeta,
					Bytes:    sz,
					Modified: info.ModTime(),
					IsDir:    info.IsDir(),
					Label:    "废纸篓 · " + e.Name(),
				})
			}
		}
	}

	// 2. Finder .DS_Store metadata (skipped when FINDER_METADATA is whitelisted)
	if protected.HasToken(whitelist.TokenFinderMetadata) {
		return
	}
	for _, rel := range []string{"Desktop", "Downloads", "Documents"} {
		root := filepath.Join(actual, rel)
		if protected.Contains(root) {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || protected.Contains(path)) {
					return fs.SkipDir
				}
				return nil
			}
			if d.Name() == ".DS_Store" && d.Type().IsRegular() && !protected.Contains(path) {
				if info, e := d.Info(); e == nil && info.Size() > 0 {
					out.Items[TrashMeta] = append(out.Items[TrashMeta], Item{
						Path:     path,
						Group:    TrashMeta,
						Bytes:    priv.OnDisk(info),
						Modified: info.ModTime(),
						file:     info,
					})
				}
			}
			return nil
		})
	}
}

// protectedSystemSubdirs lists critical macOS system directories under /Library/Caches and /private/var/log
// that should never be swept blindly by System cleanup.
var protectedSystemSubdirs = map[string]bool{
	"com.apple.iconservices.store": true,
	"com.apple.aned":               true,
	"com.apple.nsurlsessiond":      true,
	"com.apple.xpc.launchd":        true,
	"asl":                          true,
	"DiagnosticMessages":           true,
	"cups":                         true,
	"opendirectory":                true,
	"powermanagement":              true,
}

func scanSystemTargets(ctx context.Context, now time.Time, retention time.Duration, protected *whitelist.Set, out *ScanResult) {
	// 1. Time Machine local snapshots
	out.Items[System] = append(out.Items[System], scanLocalSnapshots(ctx)...)

	// 2. Leftover macOS Installers in /Applications ("Install macOS *.app") & failed Time Machine backups
	out.Items[System] = append(out.Items[System], scanMacOSInstallersAndFailedBackups(ctx, protected)...)

	// 3. /Library/Caches, /Library/Logs, /private/var/log readable files (excluding protected core system subdirs)
	for _, root := range Categories[System].Roots {
		if ctx.Err() != nil {
			return
		}
		if protected.Contains(root) {
			continue
		}
		if phys, err := filepath.EvalSymlinks(root); err != nil || phys != root {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && (strings.HasPrefix(d.Name(), ".") || protectedSystemSubdirs[d.Name()] || protected.Contains(path)) {
					return fs.SkipDir
				}
				return nil
			}
			if path == root || !d.Type().IsRegular() || !matches(System, path) || protected.Contains(path) {
				return nil
			}
			info, e := d.Info()
			if e != nil || !eligibleWithRetention(info, now, retention) {
				return nil
			}
			out.Items[System] = append(out.Items[System], Item{
				Path:       path,
				Group:      System,
				Bytes:      priv.OnDisk(info),
				Modified:   info.ModTime(),
				NeedsAdmin: true,
				file:       info,
			})
			return nil
		})
	}
}

func eligibleWithRetention(info os.FileInfo, now time.Time, retention time.Duration) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 || !info.Mode().IsRegular() || info.Size() <= 0 {
		return false
	}
	if retention <= 0 {
		return true
	}
	return !info.ModTime().After(now.Add(-retention))
}

func eligible(info os.FileInfo, now time.Time) bool {
	return eligibleWithRetention(info, now, Retention)
}

// Revalidate the scan snapshot immediately before removing/trashing a scanned regular file.
func (it Item) check(home string, now time.Time, retention time.Duration) error {
	if it.IsSnapshot {
		return nil
	}
	if it.Group < 0 || it.Group >= CategoryCount {
		return errors.New("无效的扫描记录")
	}
	if it.Group == Orphans || it.Group == TrashMeta || it.Group == System {
		if priv.ForbiddenDeletionPath(it.Path) {
			return errors.New("路径受安全边界保护")
		}
		expectedRoot := ""
		for _, root := range Categories[it.Group].Roots {
			cand := root
			if !strings.HasPrefix(root, "/") {
				cand = filepath.Join(home, root)
			}
			if strings.HasPrefix(it.Path, cand+string(filepath.Separator)) {
				expectedRoot = cand
				break
			}
		}
		if expectedRoot == "" {
			for _, extraRoot := range []string{"/Applications", "/Volumes", "/Library/PrivilegedHelperTools"} {
				if strings.HasPrefix(it.Path, extraRoot+string(filepath.Separator)) {
					expectedRoot = extraRoot
					break
				}
			}
		}
		if expectedRoot == "" {
			return errors.New("文件不在扫描范围内")
		}
		return priv.VerifyNoSymlinkRedirect(it.Path, expectedRoot)
	}
	if it.file == nil || it.parent == nil {
		return errors.New("无效的扫描记录")
	}
	allowed := false
	for _, root := range Categories[it.Group].Roots {
		if strings.HasPrefix(it.Path, filepath.Join(home, root)+string(filepath.Separator)) {
			allowed = true
			break
		}
	}
	if !allowed || !matches(it.Group, it.Path) {
		return errors.New("文件不在扫描范围内")
	}
	abs, err := filepath.EvalSymlinks(it.Path)
	if err != nil {
		return err
	}
	if abs != it.Path {
		return errors.New("路径已重定向")
	}
	dir, err := os.Lstat(filepath.Dir(abs))
	if err != nil {
		return err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if !os.SameFile(dir, it.parent) || !os.SameFile(info, it.file) || !eligibleWithRetention(info, now, retention) || info.Size() != it.file.Size() || !it.Modified.Equal(info.ModTime()) {
		return errors.New("文件在扫描后发生了变化")
	}
	return nil
}

type MoveResult struct {
	Moved  map[string]bool
	Bytes  int64
	Issues []string
}

// Move preserves backward compatibility (moves validated items via trashFn).
func Move(ctx context.Context, home string, items []Item, trash func(string) error, progress func(int)) MoveResult {
	return CleanWithOptions(ctx, home, items, Retention, CleanOptions{Permanent: false, TrashFn: trash}, progress)
}

// CleanWithOptions removes validated items permanently (Mole CLI behavior) or via TrashFn,
// batching any admin-required system paths & local snapshots into a single macOS privilege prompt.
func CleanWithOptions(ctx context.Context, home string, items []Item, retention time.Duration, opts CleanOptions, progress func(int)) MoveResult {
	out := MoveResult{Moved: make(map[string]bool)}
	actual, err := filepath.EvalSymlinks(home)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}
	protected, err := whitelist.Load(actual)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}

	var adminItems []Item
	var snapItems []Item

	for i, it := range items {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if !it.IsSnapshot && protected.Contains(it.Path) {
			out.Issues = append(out.Issues, it.Path+" · 已受 Mole 保护名单保护")
			continue
		}
		if it.IsSnapshot {
			snapItems = append(snapItems, it)
			continue
		}
		if it.Aggregated {
			if err := priv.VerifyNoSymlinkRedirect(it.Path, actual); err != nil {
				out.Issues = append(out.Issues, it.Path+" · "+err.Error())
				continue
			}
			freed, errs := cleanAggregatedDir(ctx, it.Path, it.Group, time.Now(), retention, protected, opts.Permanent, opts.TrashFn)
			if errs > 0 {
				out.Issues = append(out.Issues, fmt.Sprintf("%s · %d 个文件清理失败", it.Path, errs))
			}
			out.Moved[it.Path] = true
			out.Bytes += freed
			continue
		}
		if err := it.check(actual, time.Now(), retention); err != nil {
			out.Issues = append(out.Issues, it.Path+" · "+err.Error())
			continue
		}
		if it.NeedsAdmin {
			adminItems = append(adminItems, it)
			continue
		}
		// User-level deletion: permanent delete when opts.Permanent (Mole CLI default), else TrashFn
		var delErr error
		if opts.Permanent || it.Group == TrashMeta {
			delErr = priv.SafeRemove(it.Path)
		} else if opts.TrashFn != nil {
			delErr = opts.TrashFn(it.Path)
		} else {
			delErr = priv.SafeRemove(it.Path)
		}
		if delErr != nil {
			isPerm := errors.Is(delErr, fs.ErrPermission) || errors.Is(delErr, syscall.EPERM) || errors.Is(delErr, syscall.EACCES)
			if isPerm && (it.NeedsFullDisk || (permissions.IsTCCProtectedPath(actual, it.Path) && !permissions.HasFullDiskAccess(actual))) {
				out.Issues = append(out.Issues, it.Path+" · 受 macOS 隐私保护，请前往「设置 → 访问权限」授予完全磁盘访问权限并重启应用后重试")
				continue
			}
			if isPerm {
				adminItems = append(adminItems, it)
				continue
			}
			out.Issues = append(out.Issues, it.Path+" · "+delErr.Error())
			continue
		}
		out.Moved[it.Path] = true
		out.Bytes += it.Bytes
	}

	// Execute admin deletions in one prompt
	if len(adminItems) > 0 && ctx.Err() == nil {
		paths := make([]string, len(adminItems))
		for i, it := range adminItems {
			paths[i] = it.Path
		}
		if err := priv.RemovePathsAdmin(ctx, paths); err != nil {
			out.Issues = append(out.Issues, "管理员清理失败 · "+err.Error())
		} else {
			for _, it := range adminItems {
				out.Moved[it.Path] = true
				out.Bytes += it.Bytes
			}
		}
	}

	// Delete selected Time Machine local snapshots in one prompt
	if len(snapItems) > 0 && ctx.Err() == nil {
		ids := make([]string, len(snapItems))
		for i, it := range snapItems {
			ids[i] = it.SnapshotID
		}
		if err := deleteLocalSnapshotsAdmin(ctx, ids); err != nil {
			out.Issues = append(out.Issues, "清理本地快照失败 · "+err.Error())
		} else {
			for _, it := range snapItems {
				out.Moved[it.Path] = true
			}
		}
	}

	return out
}
