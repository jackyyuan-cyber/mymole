package uninstaller

import (
	"reflect"
	"testing"
)

func TestParseWindowsUninstallCommand(t *testing.T) {
	cases := []struct {
		raw      string
		wantExe  string
		wantArgs []string
	}{
		{
			raw:      `"C:\Program Files\My App\unins000.exe" /SILENT /NORESTART`,
			wantExe:  `C:\Program Files\My App\unins000.exe`,
			wantArgs: []string{"/SILENT", "/NORESTART"},
		},
		{
			raw:      `C:\Program Files\Legacy App\uninstall.exe /S`,
			wantExe:  `C:\Program Files\Legacy App\uninstall.exe`,
			wantArgs: []string{"/S"},
		},
		{
			raw:      `MsiExec.exe /I{12345678-ABCD-1234-ABCD-1234567890AB}`,
			wantExe:  `MsiExec.exe`,
			wantArgs: []string{`/X{12345678-ABCD-1234-ABCD-1234567890AB}`},
		},
		{
			raw:      `msiexec.exe /i {ABCD-1234} /qn`,
			wantExe:  `msiexec.exe`,
			wantArgs: []string{"/X", "{ABCD-1234}", "/qn"},
		},
		{
			raw:      `"C:\Users\me\AppData\Local\Discord\Update.exe" --uninstall -s`,
			wantExe:  `C:\Users\me\AppData\Local\Discord\Update.exe`,
			wantArgs: []string{"--uninstall", "-s"},
		},
	}

	for _, tc := range cases {
		exe, args := ParseWindowsUninstallCommand(tc.raw)
		if exe != tc.wantExe || !reflect.DeepEqual(args, tc.wantArgs) {
			t.Errorf("ParseWindowsUninstallCommand(%q) = (%q, %#v), want (%q, %#v)",
				tc.raw, exe, args, tc.wantExe, tc.wantArgs)
		}
	}
}

func TestParseDisplayIconPath(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`"C:\Program Files\App\app.exe",0`, `C:\Program Files\App\app.exe`},
		{`C:\Tools\demo.exe,-101`, `C:\Tools\demo.exe`},
		{`"C:\Tools\demo.ico"`, `C:\Tools\demo.ico`},
	}
	for _, tc := range cases {
		if got := ParseDisplayIconPath(tc.raw); got != tc.want {
			t.Errorf("ParseDisplayIconPath(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
