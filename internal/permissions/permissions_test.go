//go:build darwin

package permissions

import (
	"path/filepath"
	"testing"
)

func TestIsTCCProtectedPath(t *testing.T) {
	home := "/Users/alice"
	cases := []struct {
		path string
		want bool
	}{
		{filepath.Join(home, "Library/Containers/com.vendor.app"), true},
		{filepath.Join(home, "Library/Group Containers/group.vendor.app"), true},
		{filepath.Join(home, "Library/Safari/Bookmarks.plist"), true},
		{filepath.Join(home, "Library/WebKit/com.vendor.app"), false},
		{filepath.Join(home, "Library/Caches/com.vendor.app"), false},
	}
	for _, tc := range cases {
		if got := IsTCCProtectedPath(home, tc.path); got != tc.want {
			t.Errorf("IsTCCProtectedPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestAppBundlePathNonEmpty(t *testing.T) {
	if got := AppBundlePath(); got == "" {
		t.Fatal("expected non-empty AppBundlePath")
	}
}
