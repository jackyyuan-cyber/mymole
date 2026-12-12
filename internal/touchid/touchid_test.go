//go:build darwin

package touchid

import "testing"

func TestParseEnablesTouchID(t *testing.T) {
	if ParseEnablesTouchID("#auth sufficient pam_tid.so\n") {
		t.Fatal("commented rule should not count as enabled")
	}
	if !ParseEnablesTouchID("# header\nauth       sufficient     pam_tid.so\n") {
		t.Fatal("active pam_tid.so rule should be detected")
	}
}
