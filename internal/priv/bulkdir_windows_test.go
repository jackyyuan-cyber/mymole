//go:build windows

package priv

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A sparse file counts for what it holds on disk, in a single lookup, in a
// directory listing and in a directory total; its length is still reported
// where length is asked for.
func TestSparseFileCountsBytesOnDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sparse.img")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	var returned uint32
	if err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &returned, nil); err != nil {
		f.Close()
		t.Skipf("this volume has no sparse files: %v", err)
	}
	if _, err := f.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	const length = 1 << 30
	if err := f.Truncate(length); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	held := OnDiskAt(path, info)
	if info.Size() != length || held >= length/2 {
		t.Fatalf("a %d-byte sparse file holds %d bytes on disk", info.Size(), held)
	}

	entries, err := BulkReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Size != length || entries[0].Alloc != held {
		t.Fatalf("listing %+v, want one entry %d long holding %d", entries, int64(length), held)
	}

	plain := filepath.Join(dir, "plain.bin")
	if err := os.WriteFile(plain, make([]byte, 12288), 0600); err != nil {
		t.Fatal(err)
	}
	usage, n := FastDirUsage(context.Background(), dir)
	if usage != held+12288 || n != 2 {
		t.Fatalf("usage on disk (%d bytes, %d files), want (%d, 2)", usage, n, held+12288)
	}
	if size, _ := FastDirSize(context.Background(), dir); size != length+12288 {
		t.Fatalf("FastDirSize reports %d, want the lengths %d", size, int64(length+12288))
	}
}
