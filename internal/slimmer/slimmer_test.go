//go:build darwin

package slimmer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeUniversalRejectsNonMachO(t *testing.T) {
	f := filepath.Join(t.TempDir(), "plain.bin")
	_ = os.WriteFile(f, []byte("not a macho binary"), 0600)
	if got := probeUniversalX86Bytes(f); got != 0 {
		t.Fatalf("expected 0 for non-Mach-O, got %d", got)
	}
}

func TestParseCodeResourcesHash2(t *testing.T) {
	sample := `<plist><dict>
<key>files2</key>
<dict>
	<key>Resources/helper.dylib</key>
	<dict>
		<key>hash2</key>
		<data>AAAA</data>
	</dict>
	<key>Frameworks/Nested.framework</key>
	<dict>
		<key>cdhash</key>
		<data>BBBB</data>
		<key>hash2</key>
		<data>CCCC</data>
	</dict>
</dict>
<key>rules</key>
</dict></plist>`
	sealed := ParseCodeResourcesHash2(sample)
	if !sealed["Resources/helper.dylib"] {
		t.Fatalf("expected plain hash2-sealed key to be detected: %+v", sealed)
	}
	if sealed["Frameworks/Nested.framework"] {
		t.Fatalf("cdhash-sealed key should not be flagged as plain hash2: %+v", sealed)
	}
}
