//go:build windows

package analyzer

import (
	"clearspace/internal/priv"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

// Node is a directory or file node in the analyzed disk tree.
type Node struct {
	Name      string
	Path      string
	IsDir     bool
	Bytes     int64
	Files     int64
	Modified  time.Time
	Children  []*Node
	Truncated bool
	ReadOnly  bool
}

// LargeFile represents a notable large file discovered during analysis.
type LargeFile struct {
	Name     string
	Path     string
	Bytes    int64
	Modified time.Time
}

// Report is the full result of analyzing a target root directory or full disk.
type Report struct {
	RootPath   string
	Root       *Node
	LargeFiles []LargeFile
	TotalBytes int64
	TotalFiles int64
	DiskTotal  int64
	DiskFree   int64
	FullDisk   bool
	Duration   time.Duration
}

// TargetPreset is a quick-switch root location in the Disk Analyzer UI.
type TargetPreset struct {
	Name string
	Path string
	Icon string
}

// DefaultTargets returns Windows quick-pick roots including user folders and all fixed local drives.
func DefaultTargets(home string) []TargetPreset {
	presets := []TargetPreset{
		{Name: "主目录", Path: home, Icon: "house"},
		{Name: "应用数据 (AppData)", Path: filepath.Join(home, "AppData"), Icon: "books.vertical"},
		{Name: "下载目录", Path: filepath.Join(home, "Downloads"), Icon: "arrow.down.circle"},
	}
	if mask, err := windows.GetLogicalDrives(); err == nil {
		for i := 0; i < 26; i++ {
			if mask&(1<<uint(i)) == 0 {
				continue
			}
			drive := fmt.Sprintf("%c:\\", 'A'+i)
			p, err := windows.UTF16PtrFromString(drive)
			if err != nil {
				continue
			}
			dt := windows.GetDriveType(p)
			if dt == windows.DRIVE_FIXED {
				presets = append(presets, TargetPreset{
					Name: fmt.Sprintf("本地磁盘 (%c:)", 'A'+i),
					Path: drive,
					Icon: "internaldrive",
				})
			}
		}
	}
	return presets
}

type collector struct {
	ctx      context.Context
	rootPath string
	visited  atomic.Int64
	mu       sync.Mutex
	large    []LargeFile
	sem      chan struct{}
}

func (col *collector) considerLarge(name, path string, size int64, mod time.Time) {
	if size < 10*1000*1000 { // >= 10 MB
		return
	}
	col.mu.Lock()
	col.large = append(col.large, LargeFile{Name: name, Path: path, Bytes: size, Modified: mod})
	col.mu.Unlock()
}

// Scan recursively measures directory sizes under rootPath concurrently on Windows,
// skipping reparse points/junctions and virtual system folders to prevent loops or hangs.
func Scan(ctx context.Context, rootPath string, onProgress func(files int64)) (Report, error) {
	start := time.Now()
	cleanRoot := filepath.Clean(rootPath)
	info, err := os.Lstat(cleanRoot)
	if err != nil {
		return Report{}, err
	}

	workers := max(8, runtime.NumCPU())
	col := &collector{
		ctx:      ctx,
		rootPath: cleanRoot,
		sem:      make(chan struct{}, workers),
	}

	name := filepath.Base(cleanRoot)
	if vol := filepath.VolumeName(cleanRoot); vol != "" && strings.EqualFold(cleanRoot, vol+`\`) {
		name = vol + `\`
	}
	root := &Node{
		Name:     name,
		Path:     cleanRoot,
		IsDir:    info.IsDir(),
		Modified: info.ModTime(),
	}

	if !info.IsDir() {
		root.Bytes = priv.OnDiskAt(cleanRoot, info)
		root.Files = 1
		return Report{
			RootPath:   cleanRoot,
			Root:       root,
			TotalBytes: root.Bytes,
			TotalFiles: 1,
			Duration:   time.Since(start),
		}, nil
	}

	entries, err := priv.BulkReadDir(cleanRoot)
	if err != nil {
		return Report{}, err
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		if e.IsLink {
			continue
		}
		childPath := filepath.Join(cleanRoot, e.Name)
		if shouldSkipPath(cleanRoot, childPath, e.Name) {
			continue
		}
		if !e.IsDir {
			if !e.IsReg {
				continue
			}
			n := &Node{
				Name:     e.Name,
				Path:     childPath,
				IsDir:    false,
				Bytes:    e.Alloc,
				Files:    1,
				Modified: e.ModTime,
			}
			col.considerLarge(e.Name, childPath, e.Alloc, e.ModTime)
			v := col.visited.Add(1)
			if onProgress != nil && v%512 == 0 {
				onProgress(v)
			}
			mu.Lock()
			root.Children = append(root.Children, n)
			root.Bytes += e.Alloc
			root.Files++
			mu.Unlock()
			continue
		}

		wg.Add(1)
		col.sem <- struct{}{}
		go func(entry priv.BulkEntry, p string) {
			defer wg.Done()
			defer func() { <-col.sem }()
			ch := col.walkNode(p, entry, 1, onProgress)
			if ch == nil {
				return
			}
			mu.Lock()
			root.Children = append(root.Children, ch)
			root.Bytes += ch.Bytes
			root.Files += ch.Files
			mu.Unlock()
		}(e, childPath)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}

	sortNodeTree(root)
	sort.Slice(col.large, func(i, j int) bool {
		if col.large[i].Bytes == col.large[j].Bytes {
			return col.large[i].Path < col.large[j].Path
		}
		return col.large[i].Bytes > col.large[j].Bytes
	})
	if len(col.large) > 100 {
		col.large = col.large[:100]
	}

	return Report{
		RootPath:   cleanRoot,
		Root:       root,
		LargeFiles: col.large,
		TotalBytes: root.Bytes,
		TotalFiles: root.Files,
		Duration:   time.Since(start),
	}, nil
}

// ScanFullDisk performs a one-shot concurrent scan of the user's primary disk on Windows.
func ScanFullDisk(ctx context.Context, home string, onProgress func(files int64)) (Report, error) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	driveRoot := sysDrive + `\`
	diskTotal, diskFree, _ := priv.DiskUsage(driveRoot)

	rep, err := Scan(ctx, home, onProgress)
	if err != nil {
		return Report{}, err
	}
	root := &Node{
		Name:     "本地磁盘 (" + sysDrive + ")",
		Path:     FullDiskRootPath,
		IsDir:    true,
		Children: rep.Root.Children,
		Files:    rep.TotalFiles,
	}
	scannedBytes := rep.TotalBytes
	diskUsed := diskTotal - diskFree
	if diskUsed > scannedBytes+64*1000*1000 {
		root.Children = append(root.Children, &Node{
			Name:     "系统数据",
			Path:     SystemDataPath,
			IsDir:    false,
			Bytes:    diskUsed - scannedBytes,
			ReadOnly: true,
		})
		root.Bytes = diskUsed
	} else {
		root.Bytes = scannedBytes
	}
	sortNodeTree(root)
	rep.RootPath = FullDiskRootPath
	rep.Root = root
	rep.TotalBytes = root.Bytes
	rep.DiskTotal = diskTotal
	rep.DiskFree = diskFree
	rep.FullDisk = true
	return rep, nil
}

const maxCachedDepth = 4

func (col *collector) walkNode(path string, be priv.BulkEntry, depth int, onProgress func(int64)) *Node {
	if col.ctx.Err() != nil {
		return nil
	}
	node := &Node{
		Name:     be.Name,
		Path:     path,
		IsDir:    true,
		Modified: be.ModTime,
	}
	entries, err := priv.BulkReadDir(path)
	if err != nil {
		return node
	}
	keepChildren := depth < maxCachedDepth
	for _, e := range entries {
		if col.ctx.Err() != nil {
			return node
		}
		if e.IsLink {
			continue
		}
		childPath := filepath.Join(path, e.Name)
		if shouldSkipPath(col.rootPath, childPath, e.Name) {
			continue
		}
		if e.IsDir {
			if keepChildren {
				ch := col.walkNode(childPath, e, depth+1, onProgress)
				if ch != nil {
					node.Bytes += ch.Bytes
					node.Files += ch.Files
					node.Children = append(node.Children, ch)
				}
			} else {
				node.Truncated = true
				b, f := col.sumDeep(childPath, onProgress)
				node.Bytes += b
				node.Files += f
			}
			continue
		}
		if !e.IsReg {
			continue
		}
		// What the file holds on disk, not its length (see priv.OnDiskAt).
		node.Bytes += e.Alloc
		node.Files++
		col.considerLarge(e.Name, childPath, e.Alloc, e.ModTime)
		v := col.visited.Add(1)
		if onProgress != nil && v%512 == 0 {
			onProgress(v)
		}
		if keepChildren {
			node.Children = append(node.Children, &Node{
				Name:     e.Name,
				Path:     childPath,
				IsDir:    false,
				Bytes:    e.Alloc,
				Files:    1,
				Modified: e.ModTime,
			})
		} else {
			node.Truncated = true
		}
	}
	return node
}

func (col *collector) sumDeep(dir string, onProgress func(int64)) (bytes, files int64) {
	if col.ctx.Err() != nil {
		return 0, 0
	}
	entries, err := priv.BulkReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if col.ctx.Err() != nil {
			return bytes, files
		}
		if e.IsLink {
			continue
		}
		childPath := filepath.Join(dir, e.Name)
		if shouldSkipPath(col.rootPath, childPath, e.Name) {
			continue
		}
		if e.IsDir {
			b, f := col.sumDeep(childPath, onProgress)
			bytes += b
			files += f
			continue
		}
		if !e.IsReg {
			continue
		}
		bytes += e.Alloc
		files++
		col.considerLarge(e.Name, childPath, e.Alloc, e.ModTime)
		v := col.visited.Add(1)
		if onProgress != nil && v%512 == 0 {
			onProgress(v)
		}
	}
	return bytes, files
}

func shouldSkipPath(scanRoot, child, name string) bool {
	low := strings.ToLower(name)
	switch low {
	case "$recycle.bin", "system volume information", "config.msi", "msocache", "recovery", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
		return true
	}
	return false
}

func sortNodeTree(n *Node) {
	if n == nil || len(n.Children) == 0 {
		return
	}
	sort.Slice(n.Children, func(i, j int) bool {
		if n.Children[i].Bytes == n.Children[j].Bytes {
			return n.Children[i].Name < n.Children[j].Name
		}
		return n.Children[i].Bytes > n.Children[j].Bytes
	})
	for _, ch := range n.Children {
		sortNodeTree(ch)
	}
}

// FindNode locates a descendant node by path (case-insensitive on Windows).
func FindNode(root *Node, target string) *Node {
	if root == nil {
		return nil
	}
	if root.Path == target {
		return root
	}
	cleanTarget := strings.ToLower(filepath.Clean(target))
	if strings.ToLower(filepath.Clean(root.Path)) == cleanTarget {
		return root
	}
	for _, ch := range root.Children {
		if ch.Path == target {
			return ch
		}
		chPath := strings.ToLower(filepath.Clean(ch.Path))
		if chPath == cleanTarget {
			return ch
		}
		if ch.IsDir && (root.Path == FullDiskRootPath || strings.HasPrefix(cleanTarget, chPath+string(filepath.Separator))) {
			if found := FindNode(ch, target); found != nil {
				return found
			}
		}
	}
	return nil
}

// Remove deletes or trashes a single path after safety validation.
func Remove(ctx context.Context, path string, permanent bool, trashFn func(string) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return priv.TrashOrRemove(path, permanent, trashFn)
}

// RemoveMany deletes or trashes multiple paths, returning the count removed and any issues.
func RemoveMany(ctx context.Context, paths []string, permanent bool, trashFn func(string) error) (removed int, issues []string) {
	for _, p := range paths {
		if ctx.Err() != nil {
			break
		}
		if err := priv.TrashOrRemove(p, permanent, trashFn); err != nil {
			issues = append(issues, p+" · "+err.Error())
			continue
		}
		removed++
	}
	return removed, issues
}
