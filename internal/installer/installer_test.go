//go:build darwin

package installer

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestInstallerScanAndZipInspection(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dl := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dl, 0700); err != nil {
		t.Fatal(err)
	}
	dmg := filepath.Join(dl, "App-1.0.dmg")
	if err := os.WriteFile(dmg, []byte("fake dmg"), 0600); err != nil {
		t.Fatal(err)
	}
	// Installer zip containing an .app bundle
	appZip := filepath.Join(dl, "Tool.zip")
	writeZip(t, appZip, "Tool.app/Contents/Info.plist")
	// Regular document zip (should NOT be flagged)
	docZip := filepath.Join(dl, "notes.zip")
	writeZip(t, docZip, "notes/readme.txt")

	res, err := Scan(context.Background(), home, []string{dl})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 2 {
		t.Fatalf("got %d packages, want 2: %+v", len(res.Packages), res.Packages)
	}

	rm := Remove(context.Background(), home, res.Packages, nil)
	if len(rm.Removed) != 2 {
		t.Fatalf("unexpected remove: %+v", rm)
	}
	if _, err := os.Stat(docZip); err != nil {
		t.Fatal("ordinary zip should remain untouched")
	}
}

func writeZip(t *testing.T, zipPath, entry string) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	w, err := zw.Create(entry)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("payload"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

// sparseFile writes a file 1 GiB long that holds only a few kilobytes and
// returns what it occupies on disk.
func sparseFile(t *testing.T, path string) int64 {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(1 << 30); err != nil {
		t.Fatal(err)
	}
	f.Close()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	held := info.Sys().(*syscall.Stat_t).Blocks * 512
	if held >= 1<<29 {
		t.Skip("this volume does not keep the file sparse")
	}
	return held
}

// An installer image counts for what it holds on disk, not for its length.
func TestInstallerCountsBytesOnDisk(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dl := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dl, 0700); err != nil {
		t.Fatal(err)
	}
	want := sparseFile(t, filepath.Join(dl, "Sparse-1.0.dmg"))

	res, err := Scan(context.Background(), home, []string{dl})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 || res.Packages[0].Bytes != want {
		t.Fatalf("packages %+v, want one of %d bytes", res.Packages, want)
	}
	if rm := Remove(context.Background(), home, res.Packages, nil); len(rm.Removed) != 1 || rm.Bytes != want {
		t.Fatalf("removed %+v, want %d bytes", rm, want)
	}
}
