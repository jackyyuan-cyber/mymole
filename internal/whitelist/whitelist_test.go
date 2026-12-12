//go:build darwin

package whitelist

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWhitelistRoundTripAndGlob(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := AddEntry(home, "~/Library/Caches/my-app*"); err != nil {
		t.Fatal(err)
	}
	if err := AddEntry(home, TokenFinderMetadata); err != nil {
		t.Fatal(err)
	}
	s, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if !s.HasToken(TokenFinderMetadata) {
		t.Fatal("expected FINDER_METADATA token")
	}
	if !s.Contains(filepath.Join(home, "Library/Caches/my-app-v2/data.bin")) {
		t.Fatal("expected glob match across subpaths")
	}
	if s.Contains(filepath.Join(home, "Library/Caches/other/data.bin")) {
		t.Fatal("unexpected match on unrelated path")
	}
	on, err := ToggleEntry(home, TokenFinderMetadata)
	if err != nil || on {
		t.Fatalf("toggle off: on=%v err=%v", on, err)
	}
	if err := SavePurgeRoots(home, []string{filepath.Join(home, "Projects")}); err != nil {
		t.Fatal(err)
	}
	roots, custom, err := LoadPurgeRoots(home)
	if err != nil || !custom || len(roots) != 1 {
		t.Fatalf("purge roots: %v %v %v", roots, custom, err)
	}
}

func TestDanglingWhitelistFailsClosed(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := ConfigDir(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing-target"), FilePath(home)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home); err == nil {
		t.Fatal("expected dangling whitelist symlink to fail closed")
	}
}
