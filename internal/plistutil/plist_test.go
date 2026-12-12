//go:build darwin

package plistutil

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReadBundleMetaAndWalkNestedApps(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "Adobe Suite", "Photo.app")
	if err := os.MkdirAll(filepath.Join(nested, "Contents", "Resources", "zh-Hans.lproj"), 0700); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.adobe.Photo</string>
<key>CFBundleName</key><string>Photo</string>
<key>CFBundleShortVersionString</key><string>2.0</string>
<key>CFBundleExecutable</key><string>PhotoBin</string>
</dict></plist>`
	_ = os.WriteFile(filepath.Join(nested, "Contents", "Info.plist"), []byte(plist), 0600)
	_ = os.WriteFile(filepath.Join(nested, "Contents", "Resources", "zh-Hans.lproj", "InfoPlist.strings"), []byte(`"CFBundleDisplayName" = "影像工坊";`+"\n"), 0600)

	apps := WalkAppBundles(context.Background(), []string{root}, 2)
	if len(apps) != 1 || apps[0] != nested {
		t.Fatalf("WalkAppBundles = %+v", apps)
	}
	meta := ReadBundleMeta(context.Background(), nested)
	if meta.BundleID != "com.adobe.Photo" || meta.Version != "2.0" || meta.PreferredName("fallback") != "影像工坊" {
		t.Fatalf("ReadBundleMeta = %+v", meta)
	}
}
