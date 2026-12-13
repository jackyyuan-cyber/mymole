//go:build darwin

package purge

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestPurgeScanSafetyAndClean(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(home, "Projects", "webapp")
	nm := filepath.Join(proj, "node_modules", "pkg")
	if err := os.MkdirAll(nm, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "package.json"), []byte(`{"name":"web"}`), 0600); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(nm, "index.js")
	if err := os.WriteFile(f, []byte("console.log(1)"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-15 * 24 * time.Hour)
	_ = os.Chtimes(f, old, old)

	// Protected artifact with keypair should be skipped
	badDist := filepath.Join(proj, "dist")
	_ = os.MkdirAll(badDist, 0700)
	_ = os.WriteFile(filepath.Join(badDist, "deploy.pem"), []byte("KEY"), 0600)

	res, err := Scan(context.Background(), home, []string{filepath.Join(home, "Projects")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Artifacts) != 1 || res.Artifacts[0].Name != "node_modules" || !res.Artifacts[0].Selected {
		t.Fatalf("unexpected artifacts: %+v", res.Artifacts)
	}

	cleaned := Clean(context.Background(), home, res.Artifacts, nil)
	if len(cleaned.Removed) != 1 || cleaned.Bytes <= 0 {
		t.Fatalf("unexpected clean result: %+v", cleaned)
	}
	if _, err := os.Stat(filepath.Join(proj, "node_modules")); !os.IsNotExist(err) {
		t.Fatal("expected node_modules to be deleted")
	}
	if _, err := os.Stat(badDist); err != nil {
		t.Fatal("protected keypair directory should remain untouched")
	}
}

// A build folder is worth what it holds on disk: a sparse file inside it
// counts by its blocks, not by its length.
func TestPurgeCountsBytesOnDisk(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(home, "Projects", "vm")
	nm := filepath.Join(proj, "node_modules", "pkg")
	if err := os.MkdirAll(nm, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "package.json"), []byte(`{"name":"vm"}`), 0600); err != nil {
		t.Fatal(err)
	}
	sparse := filepath.Join(nm, "disk.img")
	f, err := os.Create(sparse)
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
	old := time.Now().Add(-15 * 24 * time.Hour)
	_ = os.Chtimes(sparse, old, old)
	info, err := os.Lstat(sparse)
	if err != nil {
		t.Fatal(err)
	}
	want := info.Sys().(*syscall.Stat_t).Blocks * 512
	if want >= 1<<29 {
		t.Skip("this volume does not keep the file sparse")
	}

	res, err := Scan(context.Background(), home, []string{filepath.Join(home, "Projects")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Artifacts) != 1 || res.Artifacts[0].Bytes != want {
		t.Fatalf("artifacts %+v, want one of %d bytes", res.Artifacts, want)
	}
}
