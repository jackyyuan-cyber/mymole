//go:build darwin

package priv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShellQuoteAndForbiddenPaths(t *testing.T) {
	if got := ShellQuote("a'b"); got != `'a'\''b'` {
		t.Fatalf("ShellQuote = %q", got)
	}
	for _, bad := range []string{"/", "/System", "/Applications", "/Library", "/Library/Caches", "/private/var/log", "relative/path", ""} {
		if !ForbiddenDeletionPath(bad) {
			t.Fatalf("expected forbidden path: %q", bad)
		}
	}
	tmp := filepath.Join(t.TempDir(), "safe.log")
	if ForbiddenDeletionPath(tmp) {
		t.Fatalf("expected temp file to be allowed: %q", tmp)
	}
}

func TestVerifyNoSymlinkRedirect(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realFile := filepath.Join(root, "ok.log")
	_ = os.WriteFile(realFile, []byte("ok"), 0600)
	if err := VerifyNoSymlinkRedirect(realFile, root); err != nil {
		t.Fatalf("expected valid path: %v", err)
	}
	secret := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(secret, []byte("secret"), 0600)
	link := filepath.Join(root, "evil.log")
	_ = os.Symlink(secret, link)
	if err := VerifyNoSymlinkRedirect(link, root); err == nil {
		t.Fatal("expected symlink to be rejected")
	}
}
