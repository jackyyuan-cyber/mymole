//go:build darwin

package priv

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestBulkReadDirAccuracy(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "subdir")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(f1, []byte("hello world 12345"), 0644); err != nil {
		t.Fatal(err)
	}
	oldStamp := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(f1, oldStamp, oldStamp); err != nil {
		t.Fatal(err)
	}
	f2 := filepath.Join(dir, "hardlink.txt")
	if err := os.Link(f1, f2); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "sym.txt")
	if err := os.Symlink(f1, link); err != nil {
		t.Fatal(err)
	}

	entries, err := BulkReadDir(dir)
	if err != nil {
		t.Fatalf("BulkReadDir failed: %v", err)
	}
	byName := make(map[string]BulkEntry, len(entries))
	for _, e := range entries {
		byName[e.Name] = e
	}
	if len(byName) != 4 {
		t.Fatalf("expected 4 entries, got %d: %+v", len(byName), entries)
	}
	if !byName["subdir"].IsDir {
		t.Fatalf("subdir should be IsDir: %+v", byName["subdir"])
	}
	if !byName["sym.txt"].IsLink {
		t.Fatalf("sym.txt should be IsLink: %+v", byName["sym.txt"])
	}
	h := byName["hello.txt"]
	stInfo, err := os.Lstat(f1)
	if err != nil {
		t.Fatal(err)
	}
	st := stInfo.Sys().(*syscall.Stat_t)
	if !h.IsReg || h.Size != 17 || h.Alloc != st.Blocks*512 || h.Nlink != 2 || h.Ino != st.Ino || h.Dev != st.Dev {
		t.Fatalf("hello.txt mismatch: bulk=%+v stat_ino=%d stat_dev=%d", h, st.Ino, st.Dev)
	}
	if h.ModTime.Unix() != oldStamp.Unix() {
		t.Fatalf("hello.txt mtime mismatch: got %v want %v", h.ModTime, oldStamp)
	}

	// Verify FastDirSize & FastDirSizeParallel match exact byte counts
	if err := os.WriteFile(filepath.Join(sub, "nested.bin"), make([]byte, 1024), 0644); err != nil {
		t.Fatal(err)
	}
	b1, c1 := FastDirSize(context.Background(), dir)
	b2, c2 := FastDirSizeParallel(context.Background(), dir)
	wantBytes := int64(17 + 17 + 1024)
	if b1 != wantBytes || c1 != 3 || b2 != wantBytes || c2 != 3 {
		t.Fatalf("dir size mismatch: fast=(%d,%d) parallel=(%d,%d) want=(%d,3)", b1, c1, b2, c2, wantBytes)
	}

	// FastDirUsage counts what the files hold on disk: a sparse file by its
	// blocks, not by its length.
	sparse := filepath.Join(sub, "sparse.img")
	sf, err := os.Create(sparse)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sf.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	if err := sf.Truncate(1 << 30); err != nil {
		t.Fatal(err)
	}
	sf.Close()
	var wantUsage int64
	err = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			wantUsage += OnDisk(info)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, n := FastDirUsage(context.Background(), dir); got != wantUsage || n != 4 {
		t.Fatalf("usage on disk (%d bytes, %d files), want (%d, 4)", got, n, wantUsage)
	}
	if length, _ := FastDirSize(context.Background(), dir); length < 1<<30 {
		t.Fatalf("FastDirSize still reports lengths, got %d", length)
	}
}
