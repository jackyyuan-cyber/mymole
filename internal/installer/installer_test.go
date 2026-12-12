//go:build darwin

package installer

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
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
