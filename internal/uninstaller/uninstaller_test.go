//go:build darwin

package uninstaller

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallInspectAndTrashDefault(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appsDir := filepath.Join(home, "Applications")
	appPath := filepath.Join(appsDir, "DemoTool.app")
	if err := os.MkdirAll(filepath.Join(appPath, "Contents"), 0700); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.example.demotool</string>
<key>CFBundleName</key><string>DemoTool</string>
<key>CFBundleShortVersionString</key><string>1.2.0</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(appPath, "Contents", "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(home, "Library/Caches/com.example.demotool")
	prefFile := filepath.Join(home, "Library/Preferences/com.example.demotool.plist")
	_ = os.MkdirAll(cacheDir, 0700)
	_ = os.MkdirAll(filepath.Dir(prefFile), 0700)
	_ = os.WriteFile(filepath.Join(cacheDir, "c.dat"), []byte("cache"), 0600)
	_ = os.WriteFile(prefFile, []byte("pref"), 0600)

	apps, err := Scan(context.Background(), home, []string{appsDir})
	if err != nil || len(apps) != 1 {
		t.Fatalf("scan apps: %+v %v", apps, err)
	}
	Inspect(context.Background(), home, &apps[0], apps)
	if len(apps[0].Related) != 2 {
		t.Fatalf("expected 2 related items, got %+v", apps[0].Related)
	}
	// Personal preferences must be unselected by default (matching mo uninstall)
	for _, r := range apps[0].Related {
		if r.Personal && r.Selected {
			t.Fatal("personal data should be unselected by default")
		}
		if !r.Personal && !r.Selected {
			t.Fatal("cache should be selected by default")
		}
	}

	trashed := make(map[string]bool)
	res := Remove(context.Background(), home, apps[0], false, func(p string) error {
		trashed[p] = true
		return os.RemoveAll(p)
	})
	if res.Removed != 2 || !trashed[appPath] || !trashed[cacheDir] {
		t.Fatalf("unexpected uninstall result: %+v trashed=%v", res, trashed)
	}
	if _, err := os.Stat(prefFile); err != nil {
		t.Fatal("unselected personal preference file should be preserved")
	}

	// Verify read-only shell/MCP config reference audit
	_ = os.WriteFile(filepath.Join(home, ".zshrc"), []byte("export PATH=\"/Applications/DemoTool.app/Contents/MacOS:$PATH\"\n"), 0600)
	refs := FindConfigReferences(home, apps[0])
	if len(refs) != 1 || refs[0].Line != 1 {
		t.Fatalf("FindConfigReferences = %+v", refs)
	}
}
