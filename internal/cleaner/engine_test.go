package cleaner

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// held is what a file occupies on disk, which is what the cleaner reports.
func held(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Sys().(*syscall.Stat_t).Blocks * 512
}

// sparseFixture is a file 1 GiB long that holds only a few kilobytes.
func sparseFixture(t *testing.T, home, path string, age time.Duration) string {
	t.Helper()
	p := fixture(t, home, path, age)
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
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
	stamp := time.Now().Add(-age)
	if err := os.Chtimes(p, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if held(t, p) >= 1<<29 {
		t.Skip("this volume does not keep the file sparse")
	}
	return p
}

// A sparse file frees what it holds, not its length: it must not be offered
// as a gigabyte to reclaim, and it must still pass the changed-since-scan check.
func TestSparseFilesCountBytesOnDisk(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := Retention + time.Hour
	log := sparseFixture(t, home, "Library/Logs/sparse.log", old)
	blob := sparseFixture(t, home, "Library/Caches/go-build/00/sparseBlob", old)
	wantLog, wantBlob := held(t, log), held(t, blob)

	res, err := ScanWithOptions(context.Background(), home, time.Now(), ScanOptions{Retention: Retention, AggregateCaches: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items[Logs]) != 1 || res.Items[Logs][0].Bytes != wantLog {
		t.Fatalf("log items %+v, want one of %d bytes", res.Items[Logs], wantLog)
	}
	if len(res.Items[Tools]) != 1 || res.Items[Tools][0].Bytes != wantBlob {
		t.Fatalf("cache items %+v, want one of %d bytes", res.Items[Tools], wantBlob)
	}
	items := append([]Item{}, res.Items[Logs]...)
	items = append(items, res.Items[Tools]...)
	cleaned := CleanWithOptions(context.Background(), home, items, Retention, CleanOptions{Permanent: true}, nil)
	if len(cleaned.Issues) != 0 || cleaned.Bytes != wantLog+wantBlob {
		t.Fatalf("cleaned %d bytes with issues %v, want %d", cleaned.Bytes, cleaned.Issues, wantLog+wantBlob)
	}
	for _, gone := range []string{log, blob} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, err=%v", gone, err)
		}
	}
}

func fixture(t *testing.T, home, path string, age time.Duration) string {
	t.Helper()
	p := filepath.Join(home, path)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-age)
	if err := os.Chtimes(p, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return p
}
func TestScanFiltersAndRevalidates(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := Retention + time.Hour
	keep := fixture(t, home, "Library/Logs/untouched.log", old)
	changed := fixture(t, home, "Library/Logs/changed.log", old)
	fixture(t, home, "Library/Logs/fresh.log", time.Hour)
	fixture(t, home, "Library/Logs/document.txt", old)
	fixture(t, home, "Library/Logs/DiagnosticReports/sample.ips", old)
	other := fixture(t, home, "Documents/private.log", old)
	if err := os.Symlink(other, filepath.Join(home, "Library/Logs/alias.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(other), filepath.Join(home, "Library/Logs/linked-dir")); err != nil {
		t.Fatal(err)
	}
	linked := fixture(t, home, "Library/Logs/hard.log", old)
	if err := os.Link(linked, filepath.Join(home, "Documents/alias.log")); err != nil {
		t.Fatal(err)
	}
	result, err := Scan(context.Background(), home, time.Now(), nil)
	if err != nil || len(result.Items[Logs]) != 2 || len(result.Items[Reports]) != 1 {
		t.Fatalf("unexpected scan: %+v %v", result, err)
	}
	wantMoved := held(t, keep)
	if err := os.Rename(changed, changed+".saved"); err != nil {
		t.Fatal(err)
	}
	fixture(t, home, "Library/Logs/changed.log", old)
	target := t.TempDir()
	r := Move(context.Background(), home, result.Items[Logs], func(p string) error { return os.Rename(p, filepath.Join(target, filepath.Base(p))) }, nil)
	if !r.Moved[keep] || r.Moved[changed] || len(r.Issues) != 1 || r.Bytes != wantMoved {
		t.Fatalf("moved unexpected set %+v", r)
	}
	for _, p := range []string{other, linked, changed} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}
func TestRedirectedRootsAndCancel(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	fixture(t, outside, "test.log", Retention+time.Hour)
	if err := os.MkdirAll(filepath.Join(home, "Library"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "Library/Logs")); err != nil {
		t.Fatal(err)
	}
	r, err := Scan(context.Background(), home, time.Now(), nil)
	if err != nil || len(r.Items[Logs]) != 0 {
		t.Fatalf("followed redirect %+v %v", r, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Scan(ctx, home, time.Now(), nil)
	if err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestMoleProtectionReloadedBeforeMove(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	age := Retention + time.Hour
	first := fixture(t, home, "Library/Logs/Company/app/session1.log", age)
	second := fixture(t, home, "Library/Logs/another.log", age)
	conf := fixture(t, home, ".config/mole/whitelist", age)
	if err := os.WriteFile(conf, []byte("# glob across directory boundaries\n${HOME}/Library/Logs/*session[[:digit:]].log\n"), 0600); err != nil {
		t.Fatal(err)
	}
	scan, err := Scan(context.Background(), home, time.Now(), nil)
	if err != nil || len(scan.Items[Logs]) != 1 || scan.Items[Logs][0].Path != second {
		t.Fatalf("unexpected scan %+v, %v", scan, err)
	}
	if err := os.WriteFile(conf, []byte("~/Library/Logs\n"), 0600); err != nil {
		t.Fatal(err)
	}
	moved := Move(context.Background(), home, scan.Items[Logs], func(p string) error { t.Fatalf("moved protected file %s", p); return nil }, nil)
	if len(moved.Issues) != 1 {
		t.Fatal(moved)
	}
	for _, p := range []string{first, second} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAggregatedCacheScanAndClean(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := Retention + time.Hour
	oldA := fixture(t, home, "Library/Caches/go-build/00/blobA", old)
	oldB := fixture(t, home, "Library/Caches/go-build/01/blobB", old)
	fresh := fixture(t, home, "Library/Caches/go-build/02/freshBlob", time.Hour)
	kept := fixture(t, home, "Library/Caches/go-build/03/whitelistedBlob", old)
	conf := fixture(t, home, ".config/mole/whitelist", old)
	if err := os.WriteFile(conf, []byte("~/Library/Caches/go-build/03/whitelistedBlob\n"), 0600); err != nil {
		t.Fatal(err)
	}

	opts := ScanOptions{
		Retention:       Retention,
		AggregateCaches: true,
	}
	res, err := ScanWithOptions(context.Background(), home, time.Now(), opts, nil)
	if err != nil {
		t.Fatalf("ScanWithOptions failed: %v", err)
	}
	if len(res.Items[Tools]) != 1 {
		t.Fatalf("expected 1 aggregated item in Tools, got %d: %+v", len(res.Items[Tools]), res.Items[Tools])
	}
	it := res.Items[Tools][0]
	wantBytes := held(t, oldA) + held(t, oldB)
	if !it.Aggregated || it.FileCount != 2 || it.Bytes != wantBytes {
		t.Fatalf("unexpected aggregated item: %+v", it)
	}

	cleaned := CleanWithOptions(context.Background(), home, res.Items[Tools], Retention, CleanOptions{Permanent: true}, nil)
	if !cleaned.Moved[it.Path] || cleaned.Bytes != wantBytes || len(cleaned.Issues) != 0 {
		t.Fatalf("unexpected clean result: %+v", cleaned)
	}
	for _, gone := range []string{oldA, oldB} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, err=%v", gone, err)
		}
	}
	for _, stay := range []string{fresh, kept} {
		if _, err := os.Stat(stay); err != nil {
			t.Fatalf("expected %s to remain protected, err=%v", stay, err)
		}
	}
}

func TestOrphanWebKitCleanAndHelperOwnership(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appsDir := filepath.Join(home, "Applications")
	// Installed app: Bob with an embedded LoginItem
	bobPlist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.hezongyidev.Bob</string></dict></plist>`
	bobLoginPlist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.hezongyidev.Bob-LaunchAtLoginHelper</string></dict></plist>`
	xnipPlist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.zzd.Xnip</string></dict></plist>`

	writeFile := func(p, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(filepath.Join(appsDir, "Bob.app/Contents/Info.plist"), bobPlist)
	writeFile(filepath.Join(appsDir, "Bob.app/Contents/Library/LoginItems/BobHelper.app/Contents/Info.plist"), bobLoginPlist)
	writeFile(filepath.Join(appsDir, "Xnip.app/Contents/Info.plist"), xnipPlist)

	old := Retention + time.Hour
	// Real orphan in Library/WebKit -> must be scanned AND deletable (regression for missing Library/WebKit root)
	webkitOrphanDir := filepath.Join(home, "Library/WebKit/com.removed.OldApp")
	fixture(t, home, "Library/WebKit/com.removed.OldApp/cache.db", old)
	_ = os.Chtimes(webkitOrphanDir, time.Now().Add(-old), time.Now().Add(-old))

	// Owned helpers in Library/Containers -> must NOT be flagged as orphans
	bobHelperDir := filepath.Join(home, "Library/Containers/com.hezongyidev.Bob-LaunchAtLoginHelper")
	fixture(t, home, "Library/Containers/com.hezongyidev.Bob-LaunchAtLoginHelper/state.dat", old)
	_ = os.Chtimes(bobHelperDir, time.Now().Add(-old), time.Now().Add(-old))

	xnipHelperDir := filepath.Join(home, "Library/Containers/com.zzd.XnipHelper")
	fixture(t, home, "Library/Containers/com.zzd.XnipHelper/state.dat", old)
	_ = os.Chtimes(xnipHelperDir, time.Now().Add(-old), time.Now().Add(-old))

	opts := ScanOptions{
		Retention:      Retention,
		IncludeOrphans: true,
		AppRoots:       []string{appsDir},
	}
	res, err := ScanWithOptions(context.Background(), home, time.Now(), opts, nil)
	if err != nil {
		t.Fatalf("ScanWithOptions failed: %v", err)
	}
	if len(res.Items[Orphans]) != 1 {
		t.Fatalf("expected exactly 1 orphan (WebKit), got %d: %+v", len(res.Items[Orphans]), res.Items[Orphans])
	}
	if res.Items[Orphans][0].Path != webkitOrphanDir {
		t.Fatalf("unexpected orphan path: got %s, want %s", res.Items[Orphans][0].Path, webkitOrphanDir)
	}

	cleaned := CleanWithOptions(context.Background(), home, res.Items[Orphans], Retention, CleanOptions{Permanent: true}, nil)
	if !cleaned.Moved[webkitOrphanDir] || len(cleaned.Issues) != 0 {
		t.Fatalf("expected WebKit orphan to clean cleanly, got %+v", cleaned)
	}
	if _, err := os.Stat(webkitOrphanDir); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be deleted, err=%v", webkitOrphanDir, err)
	}
}
