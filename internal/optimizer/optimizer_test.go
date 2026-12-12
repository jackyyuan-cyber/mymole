//go:build darwin

package optimizer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseDetachableDMGsAndWhitelist(t *testing.T) {
	sample := `================================================
image-path      : /Users/me/Downloads/Tool.dmg
/dev/disk4          	GUID_partition_scheme
/dev/disk4s1        	Apple_HFS                      	/Volumes/Tool Installer
================================================
image-path      : /Users/me/Backup.sparsebundle
/dev/disk5s1        	Apple_APFS                     	/Volumes/KeepMounted
`
	vols := ParseDetachableDMGs(sample, map[string]bool{"/Volumes/KeepMounted": true})
	if len(vols) != 1 || vols[0] != "/Volumes/Tool Installer" {
		t.Fatalf("ParseDetachableDMGs = %+v", vols)
	}

	home := t.TempDir()
	wlDir := filepath.Join(home, ".config", "mole")
	_ = os.MkdirAll(wlDir, 0700)
	_ = os.WriteFile(filepath.Join(wlDir, "optimize_whitelist"), []byte("dns_flush\n"), 0600)

	tasks := Diagnose(context.Background(), home)
	foundExcluded := false
	for _, tk := range tasks {
		if tk.ID == "dns_flush" && tk.Whitelisted && !tk.CanRun && tk.Status == "已排除" {
			foundExcluded = true
		}
	}
	if !foundExcluded {
		t.Fatalf("expected dns_flush to be excluded by optimize_whitelist: %+v", tasks)
	}
	if !ParseActiveVPN("utun4 : flags: 0x5 (IPv4,DNS)\n") {
		t.Fatal("expected active utun VPN to be detected")
	}
	if ParseActiveVPN("en0 : flags: 0x5 (IPv4,DNS)\n") {
		t.Fatal("en0 should not be treated as VPN")
	}
}
