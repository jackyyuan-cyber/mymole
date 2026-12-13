//go:build darwin

package analyzer

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAnalyzeTreeAndHardlinkDedup(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "big")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(sub, "a.bin")
	data := make([]byte, 4096)
	if err := os.WriteFile(f1, data, 0600); err != nil {
		t.Fatal(err)
	}
	// Hardlink should be counted only once
	if err := os.Link(f1, filepath.Join(sub, "a-link.bin")); err != nil {
		t.Fatal(err)
	}
	rep, err := Scan(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalBytes != 4096 || rep.TotalFiles != 1 {
		t.Fatalf("unexpected totals: bytes=%d files=%d", rep.TotalBytes, rep.TotalFiles)
	}
	if node := FindNode(rep.Root, sub); node == nil || node.Bytes != 4096 {
		t.Fatalf("FindNode failed: %+v", node)
	}
}

func TestLayoutTreemapAndNodeTrail(t *testing.T) {
	items := []TreemapInput{
		{Index: 0, Value: 60},
		{Index: 1, Value: 25},
		{Index: 2, Value: 10},
		{Index: 3, Value: 5},
	}
	rects := LayoutTreemap(items, 16, 10)
	if len(rects) != 4 {
		t.Fatalf("expected 4 rects, got %d", len(rects))
	}
	var areaSum float64
	for _, r := range rects {
		if r.W <= 0 || r.H <= 0 || r.X < -0.01 || r.Y < -0.01 || r.X+r.W > 100.1 || r.Y+r.H > 100.1 {
			t.Fatalf("invalid rect bounds: %+v", r)
		}
		areaSum += float64(r.W) * float64(r.H)
	}
	if areaSum < 9990 || areaSum > 10010 {
		t.Fatalf("expected total area ~10000 (100%%x100%%), got %.2f", areaSum)
	}

	root := &Node{
		Name: "Macintosh HD", Path: FullDiskRootPath, IsDir: true,
		Children: []*Node{
			{Name: "Library", Path: "/Users/test/Library", IsDir: true, Children: []*Node{
				{Name: "Developer", Path: "/Users/test/Library/Developer", IsDir: true},
			}},
		},
	}
	if got := FindNode(root, "/Users/test/Library/Developer"); got == nil || got.Name != "Developer" {
		t.Fatalf("FindNode through FullDiskRootPath failed: %+v", got)
	}
	trail := NodeTrail(root, "/Users/test/Library/Developer")
	if len(trail) != 3 || trail[0].Path != FullDiskRootPath || trail[2].Name != "Developer" {
		t.Fatalf("unexpected trail: %+v", trail)
	}
}

func TestPruneNodeUpdatesAncestorsInPlace(t *testing.T) {
	root := &Node{
		Name: "Macintosh HD", Path: FullDiskRootPath, IsDir: true, Bytes: 1000, Files: 10,
		Children: []*Node{
			{Name: "Library", Path: "/Users/test/Library", IsDir: true, Bytes: 700, Files: 7, Children: []*Node{
				{Name: "Caches", Path: "/Users/test/Library/Caches", IsDir: true, Bytes: 500, Files: 5},
				{Name: "Logs", Path: "/Users/test/Library/Logs", IsDir: true, Bytes: 200, Files: 2},
			}},
			{Name: "Movies", Path: "/Users/test/Movies", IsDir: true, Bytes: 300, Files: 3},
		},
	}

	// A cached node is removed and every ancestor shrinks; siblings re-sort by size.
	bytes, files := PruneNode(root, "/Users/test/Library/Caches", 0)
	if bytes != 500 || files != 5 {
		t.Fatalf("PruneNode = (%d, %d), want (500, 5)", bytes, files)
	}
	if FindNode(root, "/Users/test/Library/Caches") != nil {
		t.Fatal("pruned node is still in the tree")
	}
	if lib := FindNode(root, "/Users/test/Library"); lib.Bytes != 200 || lib.Files != 2 || len(lib.Children) != 1 {
		t.Fatalf("parent not updated: %+v", lib)
	}
	if root.Bytes != 500 || root.Files != 5 {
		t.Fatalf("root not updated: bytes=%d files=%d", root.Bytes, root.Files)
	}
	if root.Children[0].Name != "Movies" {
		t.Fatalf("children not re-sorted by size: first is %s", root.Children[0].Name)
	}

	// A file below the cached depth shrinks its deepest cached ancestor chain instead.
	bytes, _ = PruneNode(root, "/Users/test/Movies/2025/trip/clip.mov", 120)
	if bytes != 120 {
		t.Fatalf("fallback PruneNode bytes = %d, want 120", bytes)
	}
	if mv := FindNode(root, "/Users/test/Movies"); mv.Bytes != 180 {
		t.Fatalf("uncached delete did not shrink ancestor: %d", mv.Bytes)
	}
	if root.Bytes != 380 {
		t.Fatalf("root after fallback = %d, want 380", root.Bytes)
	}

	// Paths outside the tree and the root itself are left alone.
	if b, _ := PruneNode(root, "/private/var/tmp/x", 50); b != 0 || root.Bytes != 380 {
		t.Fatalf("out-of-tree path changed the tree: %d / %d", b, root.Bytes)
	}
	if b, _ := PruneNode(root, FullDiskRootPath, 50); b != 0 {
		t.Fatal("root must not be prunable")
	}

	large := []LargeFile{
		{Name: "a.bin", Path: "/Users/test/Movies/a.bin"},
		{Name: "b.bin", Path: "/Users/test/Movies2/b.bin"},
		{Name: "c.bin", Path: "/Users/test/Library/Logs/c.bin"},
	}
	left := PruneLargeFiles(large, []string{"/Users/test/Movies", "/Users/test/Library/Logs/c.bin"})
	if len(left) != 1 || left[0].Name != "b.bin" {
		t.Fatalf("PruneLargeFiles = %+v, want only b.bin", left)
	}
}

// A sparse file counts for what it holds on disk, not for its length: a disk
// image terabytes long must not outweigh the disk it lives on.
func TestSparseFileCountsAllocatedBytes(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sparse := filepath.Join(root, "disk.img")
	f, err := os.Create(sparse)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	const length = 64 << 30
	if err := f.Truncate(length); err != nil {
		t.Fatal(err)
	}
	f.Close()
	info, err := os.Stat(sparse)
	if err != nil {
		t.Fatal(err)
	}
	onDisk := info.Sys().(*syscall.Stat_t).Blocks * 512
	if onDisk >= length/2 {
		t.Skipf("this volume does not keep the file sparse (%d bytes on disk)", onDisk)
	}
	if err := os.WriteFile(filepath.Join(root, "plain.bin"), make([]byte, 12288), 0600); err != nil {
		t.Fatal(err)
	}

	rep, err := Scan(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := onDisk + 12288; rep.TotalBytes != want {
		t.Fatalf("total %d bytes, want the %d on disk (the sparse file is %d long)", rep.TotalBytes, want, int64(length))
	}
	if node := FindNode(rep.Root, sparse); node == nil || node.Bytes != onDisk {
		t.Fatalf("sparse file node %+v, want %d bytes", node, onDisk)
	}
}
