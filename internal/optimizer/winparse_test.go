package optimizer

import "testing"

func TestParseWindowsVPNAdapters(t *testing.T) {
	if ParseWindowsVPNAdapters([]string{"Intel(R) Wi-Fi 6E AX211", "Realtek PCIe GbE Family Controller"}) {
		t.Fatal("expected false for normal physical NICs")
	}
	for _, sample := range [][]string{
		{"WireGuard Tunnel"},
		{"Tailscale Tunnel"},
		{"Wintun Userspace Tunnel"},
		{"TAP-Windows Adapter V9"},
		{"Cisco AnyConnect Secure Mobility Client"},
	} {
		if !ParseWindowsVPNAdapters(sample) {
			t.Errorf("expected true for VPN adapter %v", sample)
		}
	}
}

func TestExtractWindowsRunExecutable(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`"C:\Program Files\Demo App\demo.exe" --minimized`, `C:\Program Files\Demo App\demo.exe`},
		{`C:\Program Files\Legacy\agent.exe /tray`, `C:\Program Files\Legacy\agent.exe`},
		{`C:\Tools\helper.cmd -q`, `C:\Tools\helper.cmd`},
		{`"C:\Users\me\AppData\Local\Discord\Update.exe" --processStart Discord.exe`, `C:\Users\me\AppData\Local\Discord\Update.exe`},
	}
	for _, tc := range cases {
		if got := ExtractWindowsRunExecutable(tc.raw); got != tc.want {
			t.Errorf("ExtractWindowsRunExecutable(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
