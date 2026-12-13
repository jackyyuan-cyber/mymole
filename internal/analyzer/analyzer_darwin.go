//go:build darwin

package analyzer

import (
	"clearspace/internal/priv"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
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
	Truncated bool // true when directory has children beyond cached drill-down depth
	ReadOnly  bool // true for synthetic System Data or Free Space nodes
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

// DefaultTargets returns the quick-pick root paths matching mo analyze workflows.
func DefaultTargets(home string) []TargetPreset {
	return []TargetPreset{
		{Name: "主目录 (~)", Path: home, Icon: "house"},
		{Name: "资源库 (~/Library)", Path: filepath.Join(home, "Library"), Icon: "books.vertical"},
		{Name: "下载目录", Path: filepath.Join(home, "Downloads"), Icon: "arrow.down.circle"},
		{Name: "应用程序", Path: "/Applications", Icon: "app.dashed"},
		{Name: "系统卷 (/)", Path: "/", Icon: "internaldrive"},
	}
}

type inodeKey struct {
	dev int32
	ino uint64
}

type collector struct {
	ctx        context.Context
	rootPath   string
	rootDev    int32
	hasRootDev bool
	visited    atomic.Int64
	mu         sync.Mutex
	seenInodes map[inodeKey]bool
	large      []LargeFile
	sem        chan struct{}
}

func (col *collector) recordInode(dev int32, ino uint64, nlink uint32) bool {
	if nlink <= 1 || ino == 0 {
		return true
	}
	k := inodeKey{dev: dev, ino: ino}
	col.mu.Lock()
	defer col.mu.Unlock()
	if col.seenInodes[k] {
		return false
	}
	col.seenInodes[k] = true
	return true
}

func (col *collector) considerLarge(name, path string, size int64, mod time.Time) {
	if size < 10*1000*1000 { // track >= 10 MB files for top large-files list
		return
	}
	col.mu.Lock()
	col.large = append(col.large, LargeFile{Name: name, Path: path, Bytes: size, Modified: mod})
	col.mu.Unlock()
}

// Scan recursively measures directory sizes under rootPath using macOS getattrlistbulk(2)
// with multi-level concurrency (depth 0 & depth 1 fan-out), staying within the same mount device
// and skipping virtual cloud FileProvider directories that can block kernel syscalls.
func Scan(ctx context.Context, rootPath string, onProgress func(files int64)) (Report, error) {
	start := time.Now()
	cleanRoot := filepath.Clean(rootPath)
	info, err := os.Lstat(cleanRoot)
	if err != nil {
		return Report{}, err
	}

	var rootDev int32
	hasRootDev := false
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		rootDev = st.Dev
		hasRootDev = true
	}

	workers := max(8, runtime.NumCPU())
	col := &collector{
		ctx:        ctx,
		rootPath:   cleanRoot,
		rootDev:    rootDev,
		hasRootDev: hasRootDev,
		seenInodes: make(map[inodeKey]bool, 2048),
		sem:        make(chan struct{}, workers),
	}

	root := &Node{
		Name:     filepath.Base(cleanRoot),
		Path:     cleanRoot,
		IsDir:    info.IsDir(),
		Modified: info.ModTime(),
	}
	if cleanRoot == "/" {
		root.Name = "/"
	}

	if !info.IsDir() {
		root.Bytes = priv.OnDisk(info)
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
	children := make([]*Node, len(entries))
	var wg sync.WaitGroup

	for i, e := range entries {
		if ctx.Err() != nil {
			break
		}
		if e.IsLink {
			continue
		}
		if hasRootDev && e.Dev != 0 && e.Dev != rootDev {
			continue
		}
		childPath := filepath.Join(cleanRoot, e.Name)
		if shouldSkipPath(cleanRoot, childPath, e.Name) {
			continue
		}
		wg.Add(1)
		go func(idx int, be priv.BulkEntry, p string) {
			defer wg.Done()
			children[idx] = col.walkNode(p, be, 0, onProgress)
		}(i, e, childPath)
	}

	// Wait non-blockingly so ctx cancellation/timeout returns immediately even if a macOS kernel call stalls.
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		return Report{}, ctx.Err()
	}
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}

	for _, ch := range children {
		if ch == nil {
			continue
		}
		root.Children = append(root.Children, ch)
		root.Bytes += ch.Bytes
		root.Files += ch.Files
	}
	sortNodeTree(root)

	sort.Slice(col.large, func(i, j int) bool {
		return col.large[i].Bytes > col.large[j].Bytes
	})
	if len(col.large) > 60 {
		col.large = col.large[:60]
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

// ScanFullDisk performs a single one-shot concurrent scan of Macintosh HD's main data areas
// (home directory top-level folders, /Applications, /Library, /opt/homebrew, /usr/local, /Users/Shared)
// with shared inode deduplication, attaching APFS system data delta and disk capacity metrics.
func ScanFullDisk(ctx context.Context, home string, onProgress func(files int64)) (Report, error) {
	start := time.Now()
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	cleanHome := filepath.Clean(home)

	var rootDev int32
	hasRootDev := false
	if info, err := os.Lstat(cleanHome); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			rootDev = st.Dev
			hasRootDev = true
		}
	}
	diskTotal, diskFree, _ := priv.DiskUsage(cleanHome)

	workers := max(8, runtime.NumCPU())
	col := &collector{
		ctx:        ctx,
		rootPath:   "/",
		rootDev:    rootDev,
		hasRootDev: hasRootDev,
		seenInodes: make(map[inodeKey]bool, 4096),
		sem:        make(chan struct{}, workers),
	}

	type scanTask struct {
		path      string
		entry     priv.BulkEntry
		labelName string
	}
	var tasks []scanTask

	// 1. Promote all top-level entries inside home (~) directly to the full-disk Treemap root
	// so ~/Library, ~/workspace, ~/Downloads, etc. are immediately visible without extra clicks.
	if homeEntries, err := priv.BulkReadDir(cleanHome); err == nil {
		for _, e := range homeEntries {
			if e.IsLink || (hasRootDev && e.Dev != 0 && e.Dev != rootDev) {
				continue
			}
			cp := filepath.Join(cleanHome, e.Name)
			if shouldSkipPath(cleanHome, cp, e.Name) {
				continue
			}
			tasks = append(tasks, scanTask{path: cp, entry: e, labelName: e.Name})
		}
	}

	// 2. Add top-level system/shared user-managed directories outside ~.
	extraRoots := []struct {
		path string
		name string
	}{
		{"/Applications", "应用程序"},
		{"/Library", "/Library"},
		{"/opt/homebrew", "Homebrew"},
		{"/usr/local", "/usr/local"},
		{"/Users/Shared", "共享目录"},
	}
	for _, er := range extraRoots {
		info, err := os.Lstat(er.path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		var dev int32
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			dev = st.Dev
			if hasRootDev && dev != 0 && dev != rootDev {
				continue
			}
		}
		be := priv.BulkEntry{
			Name:    filepath.Base(er.path),
			IsDir:   true,
			Size:    info.Size(),
			ModTime: info.ModTime(),
			Dev:     dev,
		}
		tasks = append(tasks, scanTask{path: er.path, entry: be, labelName: er.name})
	}

	children := make([]*Node, len(tasks))
	var wg sync.WaitGroup
	for i, tk := range tasks {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(idx int, t scanTask) {
			defer wg.Done()
			n := col.walkNode(t.path, t.entry, 0, onProgress)
			if n != nil && t.labelName != "" {
				n.Name = t.labelName
			}
			children[idx] = n
		}(i, tk)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		return Report{}, ctx.Err()
	}
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}

	root := &Node{
		Name:  "Macintosh HD",
		Path:  FullDiskRootPath,
		IsDir: true,
	}
	var scannedBytes int64
	for _, ch := range children {
		if ch == nil || ch.Bytes <= 0 {
			continue
		}
		root.Children = append(root.Children, ch)
		scannedBytes += ch.Bytes
		root.Files += ch.Files
	}

	// Account for macOS System volume, APFS snapshots, VM swap & TCC-protected data.
	diskUsed := diskTotal - diskFree
	if diskUsed > scannedBytes+64*1000*1000 {
		sysDelta := diskUsed - scannedBytes
		root.Children = append(root.Children, &Node{
			Name:     "系统数据",
			Path:     SystemDataPath,
			IsDir:    false,
			Bytes:    sysDelta,
			ReadOnly: true,
		})
		root.Bytes = diskUsed
	} else {
		root.Bytes = scannedBytes
	}

	sortNodeTree(root)

	sort.Slice(col.large, func(i, j int) bool {
		return col.large[i].Bytes > col.large[j].Bytes
	})
	if len(col.large) > 60 {
		col.large = col.large[:60]
	}

	return Report{
		RootPath:   FullDiskRootPath,
		Root:       root,
		LargeFiles: col.large,
		TotalBytes: root.Bytes,
		TotalFiles: root.Files,
		DiskTotal:  diskTotal,
		DiskFree:   diskFree,
		FullDisk:   true,
		Duration:   time.Since(start),
	}, nil
}

func (col *collector) walkNode(path string, be priv.BulkEntry, depth int, onProgress func(int64)) *Node {
	if col.ctx.Err() != nil {
		return nil
	}
	if be.IsLink {
		return nil
	}
	if col.hasRootDev && be.Dev != 0 && be.Dev != col.rootDev {
		return nil
	}
	if !be.IsDir {
		if !be.IsReg {
			return nil
		}
		if !col.recordInode(be.Dev, be.Ino, be.Nlink) {
			return nil
		}
		// What the file takes on disk, not its length: a sparse disk image a
		// few terabytes long may hold a few gigabytes.
		sz := be.Alloc
		n := col.visited.Add(1)
		if onProgress != nil && n%2000 == 0 {
			onProgress(n)
		}
		col.considerLarge(be.Name, path, sz, be.ModTime)
		return &Node{
			Name:     be.Name,
			Path:     path,
			IsDir:    false,
			Bytes:    sz,
			Files:    1,
			Modified: be.ModTime,
		}
	}

	node := &Node{
		Name:     be.Name,
		Path:     path,
		IsDir:    true,
		Modified: be.ModTime,
	}
	entries, err := priv.BulkReadDir(path)
	if err != nil || len(entries) == 0 {
		return node
	}

	// Fan out depth 0 directory children concurrently across worker pool so huge folders like ~/Library and ~/workspace use all CPU cores.
	if depth == 0 && len(entries) > 1 {
		subNodes := make([]*Node, len(entries))
		var wg sync.WaitGroup
		for i, e := range entries {
			if col.ctx.Err() != nil {
				break
			}
			if e.IsLink || (col.hasRootDev && e.Dev != 0 && e.Dev != col.rootDev) {
				continue
			}
			cp := filepath.Join(path, e.Name)
			if shouldSkipPath(col.rootPath, cp, e.Name) {
				continue
			}
			select {
			case col.sem <- struct{}{}:
			case <-col.ctx.Done():
				break
			}
			if col.ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(idx int, ce priv.BulkEntry, p string) {
				defer wg.Done()
				defer func() { <-col.sem }()
				subNodes[idx] = col.walkNode(p, ce, 1, onProgress)
			}(i, e, cp)
		}
		wg.Wait()
		for _, ch := range subNodes {
			if ch == nil {
				continue
			}
			node.Bytes += ch.Bytes
			node.Files += ch.Files
			node.Children = append(node.Children, ch)
		}
		return node
	}

	if depth == 0 {
		select {
		case col.sem <- struct{}{}:
			defer func() { <-col.sem }()
		case <-col.ctx.Done():
			return nil
		}
	}

	keepChildren := depth < 5
	for _, e := range entries {
		if col.ctx.Err() != nil {
			return node
		}
		if e.IsLink || (col.hasRootDev && e.Dev != 0 && e.Dev != col.rootDev) {
			continue
		}
		cp := filepath.Join(path, e.Name)
		if shouldSkipPath(col.rootPath, cp, e.Name) {
			continue
		}
		ch := col.walkNode(cp, e, depth+1, onProgress)
		if ch == nil {
			continue
		}
		node.Bytes += ch.Bytes
		node.Files += ch.Files
		if keepChildren {
			node.Children = append(node.Children, ch)
		} else {
			node.Truncated = true
		}
	}
	return node
}

func shouldSkipPath(scanRoot, child, name string) bool {
	switch child {
	case "/dev", "/System/Volumes/Data", "/System/Volumes/VM", "/System/Volumes/Preboot", "/System/Volumes/Update", "/Volumes/Macintosh HD":
		return true
	}
	// Skip virtual cloud FileProvider & system daemon mounts whose kernel fdopendir/stat RPCs can block indefinitely.
	// Users can still inspect these directories explicitly by choosing them directly as scanRoot.
	if strings.HasSuffix(filepath.Dir(child), "/Library") && scanRoot != child {
		switch name {
		case "CloudStorage", "Mobile Documents", "Daemon Containers":
			return true
		}
	}
	return false
}

func sortNodeTree(n *Node) {
	if n == nil || len(n.Children) == 0 {
		return
	}
	sort.Slice(n.Children, func(i, j int) bool {
		if n.Children[i].Bytes == n.Children[j].Bytes {
			return strings.ToLower(n.Children[i].Name) < strings.ToLower(n.Children[j].Name)
		}
		return n.Children[i].Bytes > n.Children[j].Bytes
	})
	for _, ch := range n.Children {
		sortNodeTree(ch)
	}
}

// FindNode looks up a path within the cached tree; returns nil if deeper than cached depth.
func FindNode(root *Node, target string) *Node {
	if root == nil {
		return nil
	}
	if root.Path == target {
		return root
	}
	clean := filepath.Clean(target)
	if root.Path == clean {
		return root
	}
	if root.Path != FullDiskRootPath && root.Path != "/" && !strings.HasPrefix(clean, root.Path+string(filepath.Separator)) {
		return nil
	}
	for _, ch := range root.Children {
		if found := FindNode(ch, target); found != nil {
			return found
		}
	}
	return nil
}

// Remove deletes a file or directory chosen in Disk Analyzer (Trash by default, optional permanent).
func Remove(ctx context.Context, path string, permanent bool, trashFn func(string) error) error {
	if err := priv.TrashOrRemove(path, permanent, trashFn); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "permission") || strings.Contains(strings.ToLower(err.Error()), "not permitted") {
			return priv.RemovePathsAdmin(ctx, []string{path})
		}
		return err
	}
	return nil
}

// RemoveMany deletes multiple selected paths, batching any permission-denied items into a single admin prompt.
func RemoveMany(ctx context.Context, paths []string, permanent bool, trashFn func(string) error) (removed int, issues []string) {
	var needAdmin []string
	for _, p := range paths {
		if ctx.Err() != nil {
			break
		}
		if err := priv.TrashOrRemove(p, permanent, trashFn); err != nil {
			low := strings.ToLower(err.Error())
			if strings.Contains(low, "permission") || strings.Contains(low, "not permitted") {
				needAdmin = append(needAdmin, p)
				continue
			}
			issues = append(issues, p+" · "+err.Error())
			continue
		}
		removed++
	}
	if len(needAdmin) > 0 && ctx.Err() == nil {
		if err := priv.RemovePathsAdmin(ctx, needAdmin); err != nil {
			issues = append(issues, "管理员权限删除失败 · "+err.Error())
		} else {
			removed += len(needAdmin)
		}
	}
	return removed, issues
}
