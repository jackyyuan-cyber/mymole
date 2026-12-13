//go:build windows

package cleaner

import (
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
	"unsafe"

	"golang.org/x/sys/windows"
)

const recycleBinSentinel = "CLEARSPACE_WINDOWS_RECYCLE_BIN"

// Item represents a scanned candidate ready for review and cleanup.
type Item struct {
	Path          string
	Group         int
	Bytes         int64
	FileCount     int64
	Modified      time.Time
	IsDir         bool
	Aggregated    bool
	NeedsAdmin    bool
	NeedsFullDisk bool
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
	Retention       time.Duration
	AggregateCaches bool
	IncludeSystem   bool
	IncludeOrphans  bool
	IncludeTrash    bool
	AppRoots        []string
}

type CleanOptions struct {
	Permanent bool
	TrashFn   func(string) error
}

type Progress func(group int)

// DefaultScanOptions returns full options for Windows user scans.
func DefaultScanOptions(home string, retention time.Duration) ScanOptions {
	sysDrive := winSysDrive()
	return ScanOptions{
		Retention:       retention,
		AggregateCaches: true,
		IncludeSystem:   true,
		IncludeOrphans:  true,
		IncludeTrash:    true,
		AppRoots: []string{
			sysDrive + `\Program Files`,
			sysDrive + `\Program Files (x86)`,
			filepath.Join(home, "AppData", "Local", "Programs"),
		},
	}
}

// Scan preserves backward compatibility for user-level isolated scans.
func Scan(ctx context.Context, home string, now time.Time, progress Progress) (ScanResult, error) {
	return ScanWithOptions(ctx, home, now, ScanOptions{
		Retention:       Retention,
		AggregateCaches: false,
		IncludeSystem:   false,
		IncludeOrphans:  false,
		IncludeTrash:    false,
	}, progress)
}

// ScanWithOptions scans all configured Windows categories concurrently with whitelist and process safety guards.
func ScanWithOptions(ctx context.Context, home string, now time.Time, opts ScanOptions, progress Progress) (ScanResult, error) {
	var out ScanResult
	actual, err := filepath.EvalSymlinks(home)
	if err != nil {
		actual = filepath.Clean(home)
	}
	if !filepath.IsAbs(actual) {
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
	var doneCount int

	recordProgress := func() {
		mu.Lock()
		doneCount++
		p := doneCount
		mu.Unlock()
		if progress != nil {
			progress(p)
		}
	}

	// 1. Standard / Aggregated user categories: Apps, Browsers, Tools, Logs, Reports
	for g := Apps; g <= Reports; g++ {
		group := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recordProgress()
			if ctx.Err() != nil {
				return
			}
			var local ScanResult
			var gErr error
			if opts.AggregateCaches && (group == Apps || group == Browsers || group == Tools) {
				gErr = scanAggregatedGroup(ctx, actual, group, Categories[group], now, opts.Retention, protected, running, &local)
			} else {
				gErr = scanStandardGroup(ctx, actual, group, Categories[group], now, opts.Retention, protected, running, &local)
			}
			mu.Lock()
			defer mu.Unlock()
			if gErr != nil && firstErr == nil {
				firstErr = gErr
			}
			out.Items[group] = append(out.Items[group], local.Items[group]...)
			out.Issues = append(out.Issues, local.Issues...)
			out.Skipped = append(out.Skipped, local.Skipped...)
		}()
	}

	// 2. Orphans (conservative stale cache subdirs of uninstalled apps in AppData\Local & Roaming)
	if opts.IncludeOrphans {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recordProgress()
			if ctx.Err() != nil {
				return
			}
			orphItems := scanOrphans(ctx, actual, now, opts.AppRoots, running, protected)
			mu.Lock()
			out.Items[Orphans] = append(out.Items[Orphans], orphItems...)
			mu.Unlock()
		}()
	} else {
		recordProgress()
	}

	// 3. Recycle Bin & Thumbs.db metadata
	if opts.IncludeTrash {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recordProgress()
			if ctx.Err() != nil {
				return
			}
			var local ScanResult
			scanTrashAndMeta(ctx, actual, protected, &local)
			mu.Lock()
			out.Items[TrashMeta] = append(out.Items[TrashMeta], local.Items[TrashMeta]...)
			out.Issues = append(out.Issues, local.Issues...)
			mu.Unlock()
		}()
	} else {
		recordProgress()
	}

	// 4. System-level caches & Windows Update downloads (NeedsAdmin)
	if opts.IncludeSystem {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recordProgress()
			if ctx.Err() != nil {
				return
			}
			var local ScanResult
			scanSystemTargets(ctx, now, opts.Retention, protected, &local)
			mu.Lock()
			out.Items[System] = append(out.Items[System], local.Items[System]...)
			out.Issues = append(out.Issues, local.Issues...)
			mu.Unlock()
		}()
	} else {
		recordProgress()
	}

	wg.Wait()
	if firstErr != nil {
		return ScanResult{}, firstErr
	}
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}

	for g := range out.Items {
		sort.Slice(out.Items[g], func(i, j int) bool {
			if out.Items[g][i].Bytes == out.Items[g][j].Bytes {
				return out.Items[g][i].Path < out.Items[g][j].Path
			}
			return out.Items[g][i].Bytes > out.Items[g][j].Bytes
		})
	}
	return out, nil
}

var expandSubdirRoots = map[string]bool{
	`AppData\Local\JetBrains`:               true,
	`AppData\Local\Mozilla\Firefox\Profiles`: true,
}

func scanAggregatedGroup(ctx context.Context, actual string, group int, category Category, now time.Time, retention time.Duration, protected *whitelist.Set, running map[string]bool, out *ScanResult) error {
	type target struct {
		path  string
		label string
	}
	var targets []target
	seen := make(map[string]bool)

	for _, rel := range category.Roots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if group == Browsers {
			if procs, ok := browserProcessNames[rel]; ok && priv.AnyProcessRunning(running, procs...) {
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s（浏览器正在运行，已跳过）", friendlyCacheName(rel)))
				continue
			}
			if sRel, ok := browserSingletonRoots[rel]; ok && priv.SingletonLockLive(filepath.Join(actual, sRel)) {
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s（检测到活跃锁文件，已跳过）", friendlyCacheName(rel)))
				continue
			}
		}
		if group == Tools {
			if procs, ok := toolProcessNames[rel]; ok && priv.AnyProcessRunning(running, procs...) {
				out.Skipped = append(out.Skipped, fmt.Sprintf("%s（工具正在运行，已跳过）", friendlyCacheName(rel)))
				continue
			}
		}

		rootPath := filepath.Join(actual, rel)
		info, err := os.Lstat(rootPath)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if protected.Contains(rootPath) {
			continue
		}

		if expandSubdirRoots[rel] {
			entries, rErr := os.ReadDir(rootPath)
			if rErr != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink != 0 {
					continue
				}
				sub := filepath.Join(rootPath, e.Name())
				if protected.Contains(sub) {
					continue
				}
				low := strings.ToLower(sub)
				if !seen[low] {
					seen[low] = true
					targets = append(targets, target{path: sub, label: friendlyCacheName(rel) + " · " + e.Name()})
				}
			}
			continue
		}

		low := strings.ToLower(rootPath)
		if !seen[low] {
			seen[low] = true
			targets = append(targets, target{path: rootPath, label: friendlyCacheName(rel)})
		}
	}

	if len(targets) == 0 {
		return nil
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, runtime.NumCPU()))

	for _, tg := range targets {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(t target) {
			defer wg.Done()
			defer func() { <-sem }()
			effRetention := retention
			if group == Apps || group == Browsers || group == Tools {
				effRetention = 0
			}
			size, count, latest := measureEligibleCacheDir(ctx, t.path, group, now, effRetention, protected)
			if size <= 0 || count == 0 {
				return
			}
			mu.Lock()
			out.Items[group] = append(out.Items[group], Item{
				Path:       t.path,
				Group:      group,
				Bytes:      size,
				FileCount:  count,
				Modified:   latest,
				IsDir:      true,
				Aggregated: true,
				Label:      t.label,
			})
			mu.Unlock()
		}(tg)
	}
	wg.Wait()
	return ctx.Err()
}

func friendlyCacheName(rel string) string {
	switch rel {
	case `AppData\Local\Temp`:
		return "用户临时文件 (Temp)"
	case `AppData\Local\Microsoft\Windows\Explorer`:
		return "资源管理器缩略图缓存"
	case `AppData\Local\Microsoft\Windows\INetCache`:
		return "Windows 网络缓存 (INetCache)"
	case `AppData\Local\Google\Chrome\User Data\Default\Cache`:
		return "Google Chrome 缓存"
	case `AppData\Local\Google\Chrome\User Data\Default\Code Cache`:
		return "Google Chrome 代码缓存"
	case `AppData\Local\Microsoft\Edge\User Data\Default\Cache`:
		return "Microsoft Edge 缓存"
	case `AppData\Local\Microsoft\Edge\User Data\Default\Code Cache`:
		return "Microsoft Edge 代码缓存"
	case `AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\Cache`:
		return "Brave 浏览器缓存"
	case `AppData\Local\Mozilla\Firefox\Profiles`:
		return "Firefox 缓存"
	case `AppData\Local\go-build`:
		return "Go 构建缓存"
	case `AppData\Local\pnpm\store`:
		return "pnpm 包缓存"
	case `AppData\Local\Yarn\Cache`:
		return "Yarn 包缓存"
	case `AppData\Local\pip\cache`:
		return "Python pip 缓存"
	case `AppData\Local\uv\cache`:
		return "Python uv 缓存"
	case `AppData\Local\NuGet\v3-cache`:
		return "NuGet 包缓存"
	case `AppData\Local\NVIDIA\DXCache`:
		return "NVIDIA DirectX 着色器缓存"
	case `AppData\Local\D3DSCache`:
		return "Direct3D 着色器缓存"
	}
	return filepath.Base(rel)
}

func measureEligibleCacheDir(ctx context.Context, root string, group int, now time.Time, retention time.Duration, protected *whitelist.Set) (totalBytes, count int64, latest time.Time) {
	cutoff := now.Add(-retention)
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
			if protected.Contains(full) {
				continue
			}
			if e.IsDir {
				walk(full)
				continue
			}
			if !e.IsReg || e.Size <= 0 {
				continue
			}
			if !matches(group, full) {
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
	}
	walk(root)
	return totalBytes, count, latest
}

func cleanAggregatedDir(ctx context.Context, root string, group int, now time.Time, retention time.Duration, protected *whitelist.Set, permanent bool, trashFn func(string) error) (bytesFreed int64, errCount int) {
	effRetention := retention
	if group == Apps || group == Browsers || group == Tools {
		effRetention = 0
	}
	cutoff := now.Add(-effRetention)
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
			if protected.Contains(full) {
				continue
			}
			if e.IsDir {
				walk(full)
				_ = os.Remove(full) // remove if now empty
				continue
			}
			if !e.IsReg || e.Size <= 0 || !matches(group, full) {
				continue
			}
			if effRetention > 0 && e.ModTime.After(cutoff) {
				continue
			}
			var delErr error
			if permanent || trashFn == nil {
				delErr = priv.SafeRemove(full)
			} else {
				delErr = trashFn(full)
			}
			if delErr != nil {
				// On Windows, locked active files in Temp/Explorer cache are expected; count softly.
				errCount++
				continue
			}
			bytesFreed += e.Alloc
		}
	}
	walk(root)
	return bytesFreed, errCount
}

func scanStandardGroup(ctx context.Context, actual string, group int, category Category, now time.Time, retention time.Duration, protected *whitelist.Set, running map[string]bool, out *ScanResult) error {
	for _, rel := range category.Roots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		root := filepath.Join(actual, rel)
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if protected.Contains(root) {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if protected.Contains(path) {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || protected.Contains(path) || !matches(group, path) {
				return nil
			}
			fi, iErr := d.Info()
			if iErr != nil || !eligibleWithRetention(fi, now, retention) {
				return nil
			}
			parentInfo, _ := os.Lstat(filepath.Dir(path))
			out.Items[group] = append(out.Items[group], Item{
				Path:     path,
				Group:    group,
				Bytes:    priv.OnDiskAt(path, fi),
				Modified: fi.ModTime(),
				file:     fi,
				parent:   parentInfo,
			})
			return nil
		})
	}
	return nil
}

// SHQUERYRBINFO mirrors the Win32 SHQUERYRBINFO struct for SHQueryRecycleBinW.
type shQueryRBInfo struct {
	cbSize      uint32
	i64Size     int64
	i64NumItems int64
}

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procSHQueryRecycle  = modShell32.NewProc("SHQueryRecycleBinW")
	procSHEmptyRecycle  = modShell32.NewProc("SHEmptyRecycleBinW")
)

const (
	sherbNoConfirmation = 0x00000001
	sherbNoProgressUI   = 0x00000002
	sherbNoSound        = 0x00000004
)

func queryRecycleBin() (size int64, items int64, ok bool) {
	var info shQueryRBInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, _ := procSHQueryRecycle.Call(0, uintptr(unsafe.Pointer(&info)))
	if r != 0 {
		return 0, 0, false
	}
	return info.i64Size, info.i64NumItems, true
}

func emptyRecycleBin() error {
	flags := uintptr(sherbNoConfirmation | sherbNoProgressUI | sherbNoSound)
	r, _, err := procSHEmptyRecycle.Call(0, 0, flags)
	if r != 0 {
		return fmt.Errorf("清空回收站失败 (0x%x): %v", r, err)
	}
	return nil
}

func scanTrashAndMeta(ctx context.Context, actual string, protected *whitelist.Set, out *ScanResult) {
	// 1. Windows Recycle Bin (skipped when ~/.Trash is whitelisted)
	if !protected.HasEntry(whitelist.TokenTrash) {
		if size, count, ok := queryRecycleBin(); ok && (size > 0 || count > 0) {
			out.Items[TrashMeta] = append(out.Items[TrashMeta], Item{
				Path:       recycleBinSentinel,
				Group:      TrashMeta,
				Bytes:      size,
				FileCount:  count,
				Modified:   time.Now(),
				IsSnapshot: true, // sentinel marker handled specially in CleanWithOptions
				SnapshotID: recycleBinSentinel,
				Label:      fmt.Sprintf("Windows 回收站（%d 个项目）", count),
			})
		}
	}

	// 2. Legacy Thumbs.db metadata in Desktop/Downloads/Documents (max depth 4)
	if protected.HasToken(whitelist.TokenFinderMetadata) {
		return
	}
	for _, rel := range []string{"Desktop", "Downloads", "Documents"} {
		root := filepath.Join(actual, rel)
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		baseDepth := strings.Count(filepath.Clean(root), string(filepath.Separator))
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && strings.Count(path, string(filepath.Separator))-baseDepth >= 4 {
					return fs.SkipDir
				}
				if protected.Contains(path) {
					return fs.SkipDir
				}
				return nil
			}
			if strings.EqualFold(d.Name(), "Thumbs.db") && !protected.Contains(path) {
				if fi, e := d.Info(); e == nil && fi.Size() > 0 {
					out.Items[TrashMeta] = append(out.Items[TrashMeta], Item{
						Path:     path,
						Group:    TrashMeta,
						Bytes:    priv.OnDiskAt(path, fi),
						Modified: fi.ModTime(),
						Label:    "Thumbs.db 缩略图元数据",
					})
				}
			}
			return nil
		})
	}
}

func scanSystemTargets(ctx context.Context, now time.Time, retention time.Duration, protected *whitelist.Set, out *ScanResult) {
	for _, root := range Categories[System].Roots {
		if ctx.Err() != nil {
			return
		}
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if protected.Contains(path) {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || protected.Contains(path) || !matches(System, path) {
				return nil
			}
			fi, e := d.Info()
			if e != nil || !eligibleWithRetention(fi, now, retention) {
				return nil
			}
			out.Items[System] = append(out.Items[System], Item{
				Path:       path,
				Group:      System,
				Bytes:      priv.OnDiskAt(path, fi),
				Modified:   fi.ModTime(),
				NeedsAdmin: true,
				file:       fi,
			})
			return nil
		})
	}
}

func eligibleWithRetention(info os.FileInfo, now time.Time, retention time.Duration) bool {
	if info == nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return false
	}
	if retention <= 0 {
		return true
	}
	return !info.ModTime().After(now.Add(-retention))
}

type MoveResult struct {
	Moved  map[string]bool
	Bytes  int64
	Issues []string
}

func Move(ctx context.Context, home string, items []Item, trash func(string) error, progress func(int)) MoveResult {
	return CleanWithOptions(ctx, home, items, Retention, CleanOptions{Permanent: false, TrashFn: trash}, progress)
}

func CleanWithOptions(ctx context.Context, home string, items []Item, retention time.Duration, opts CleanOptions, progress func(int)) MoveResult {
	out := MoveResult{Moved: make(map[string]bool)}
	actual, err := filepath.EvalSymlinks(home)
	if err != nil {
		actual = filepath.Clean(home)
	}
	protected, err := whitelist.Load(actual)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}

	var adminItems []Item
	for i, it := range items {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if it.Path == recycleBinSentinel || it.SnapshotID == recycleBinSentinel {
			if err := emptyRecycleBin(); err != nil {
				out.Issues = append(out.Issues, err.Error())
			} else {
				out.Moved[it.Path] = true
				out.Bytes += it.Bytes
			}
			continue
		}
		if protected.Contains(it.Path) {
			out.Issues = append(out.Issues, it.Path+" · 已受保护名单保护")
			continue
		}
		if it.Aggregated {
			if err := priv.VerifyNoSymlinkRedirect(it.Path, actual); err != nil {
				out.Issues = append(out.Issues, it.Path+" · "+err.Error())
				continue
			}
			freed, errs := cleanAggregatedDir(ctx, it.Path, it.Group, time.Now(), retention, protected, opts.Permanent, opts.TrashFn)
			if errs > 0 && freed == 0 {
				out.Issues = append(out.Issues, fmt.Sprintf("%s · %d 个文件正被占用无法删除", it.Path, errs))
			}
			out.Moved[it.Path] = true
			out.Bytes += freed
			continue
		}
		if priv.ForbiddenDeletionPath(it.Path) {
			out.Issues = append(out.Issues, it.Path+" · 路径受安全边界保护")
			continue
		}
		if it.NeedsAdmin && !priv.IsElevated() {
			adminItems = append(adminItems, it)
			continue
		}
		var delErr error
		if opts.Permanent || it.Group == TrashMeta || it.NeedsAdmin {
			delErr = priv.SafeRemove(it.Path)
		} else if opts.TrashFn != nil {
			delErr = opts.TrashFn(it.Path)
		} else {
			delErr = priv.SafeRemove(it.Path)
		}
		if delErr != nil {
			if errors.Is(delErr, fs.ErrPermission) || errors.Is(delErr, syscall.EACCES) {
				adminItems = append(adminItems, it)
				continue
			}
			out.Issues = append(out.Issues, it.Path+" · "+delErr.Error())
			continue
		}
		out.Moved[it.Path] = true
		out.Bytes += it.Bytes
	}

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

	return out
}

// ExternalVolumes enumerates removable drives (USB / SD cards) on Windows.
func ExternalVolumes() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+i)
		p, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		if windows.GetDriveType(p) == windows.DRIVE_REMOVABLE {
			out = append(out, root)
		}
	}
	return out
}

// ScanExternalVolume scans a removable Windows drive for leftover junk metadata (.DS_Store, Thumbs.db, System Volume Information skipped).
func ScanExternalVolume(ctx context.Context, home, volPath string) ([]Item, error) {
	protected, _ := whitelist.Load(home)
	var items []Item
	baseDepth := strings.Count(filepath.Clean(volPath), string(filepath.Separator))
	_ = filepath.WalkDir(volPath, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			low := strings.ToLower(d.Name())
			if low == "system volume information" || low == "$recycle.bin" {
				return fs.SkipDir
			}
			if path != volPath && strings.Count(path, string(filepath.Separator))-baseDepth >= 4 {
				return fs.SkipDir
			}
			return nil
		}
		low := strings.ToLower(d.Name())
		if (low == "thumbs.db" || low == ".ds_store" || strings.HasPrefix(low, "._")) && (protected == nil || !protected.Contains(path)) {
			if fi, e := d.Info(); e == nil && fi.Size() > 0 {
				items = append(items, Item{
					Path:     path,
					Group:    TrashMeta,
					Bytes:    priv.OnDiskAt(path, fi),
					Modified: fi.ModTime(),
					Label:    "外接卷残留元数据",
				})
			}
		}
		return nil
	})
	return items, nil
}
