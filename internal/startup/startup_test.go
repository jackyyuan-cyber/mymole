package startup

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseLaunchdPlistXML(t *testing.T) {
	sample := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.example.sync.agent</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Applications/SyncApp.app/Contents/MacOS/SyncAgent</string>
		<string>--daemon</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>StartInterval</key>
	<integer>3600</integer>
	<key>Disabled</key>
	<true/>
	<key>AssociatedBundleIdentifiers</key>
	<string>com.example.sync</string>
</dict>
</plist>`

	info, ok := ParseLaunchdPlistXML([]byte(sample))
	if !ok {
		t.Fatal("expected ParseLaunchdPlistXML to succeed")
	}
	if info.Label != "com.example.sync.agent" {
		t.Fatalf("Label = %q, want com.example.sync.agent", info.Label)
	}
	if len(info.ProgramArguments) != 2 || info.ProgramArguments[0] != "/Applications/SyncApp.app/Contents/MacOS/SyncAgent" {
		t.Fatalf("ProgramArguments = %+v", info.ProgramArguments)
	}
	if !info.RunAtLoad || !info.KeepAlive {
		t.Fatalf("expected RunAtLoad=true KeepAlive=true, got %+v", info)
	}
	if info.StartInterval != 3600 {
		t.Fatalf("StartInterval = %d, want 3600", info.StartInterval)
	}
	if info.Disabled == nil || !*info.Disabled {
		t.Fatalf("expected Disabled=true, got %v", info.Disabled)
	}
	if len(info.AssociatedBundleIDs) != 1 || info.AssociatedBundleIDs[0] != "com.example.sync" {
		t.Fatalf("AssociatedBundleIDs = %+v", info.AssociatedBundleIDs)
	}
	if got := ResolveLaunchdTarget(info); got != "/Applications/SyncApp.app/Contents/MacOS/SyncAgent" {
		t.Fatalf("ResolveLaunchdTarget = %q", got)
	}
	if got := TriggerSummary(info); got != "登录时启动 · 常驻后台 · 每 1 小时" {
		t.Fatalf("TriggerSummary = %q", got)
	}
}

func TestParseLaunchctlOutputs(t *testing.T) {
	disabledOut := `
	disabled services = {
		"com.macpaw.CleanMyMac5.Updater" => disabled
		"homebrew.mxcl.mysql@8.0" => enabled
		"com.legacy.foo" => true
		"com.legacy.bar" => false
	}
`
	dm := ParseLaunchctlDisabled(disabledOut)
	if !dm["com.macpaw.CleanMyMac5.Updater"] {
		t.Fatal("expected CleanMyMac5.Updater disabled=true")
	}
	if v, ok := dm["homebrew.mxcl.mysql@8.0"]; !ok || v {
		t.Fatalf("expected mysql enabled (disabled=false), got ok=%v v=%v", ok, v)
	}
	if !dm["com.legacy.foo"] || dm["com.legacy.bar"] {
		t.Fatalf("legacy bool parse mismatch: %+v", dm)
	}

	listOut := "PID\tStatus\tLabel\n-\t0\tcom.example.idle\n4321\t0\tcom.example.active\n"
	lm := ParseLaunchctlList(listOut)
	if lm["com.example.idle"] != 0 {
		t.Fatalf("idle pid = %d, want 0", lm["com.example.idle"])
	}
	if lm["com.example.active"] != 4321 {
		t.Fatalf("active pid = %d, want 4321", lm["com.example.active"])
	}
}

func TestParseLoginItemsOutput(t *testing.T) {
	raw := "Warp\t/Applications/Warp.app\tfalse\nIce\tmissing value\tfalse\nHelper\t/Applications/Helper.app\ttrue\n"
	items := ParseLoginItemsOutput(raw)
	if len(items) != 3 {
		t.Fatalf("got %d login items, want 3", len(items))
	}
	if items[0].Name != "Warp" || items[0].Path != "/Applications/Warp.app" || items[0].Hidden {
		t.Fatalf("unexpected item[0]: %+v", items[0])
	}
	if items[1].Name != "Ice" || items[1].Path != "" {
		t.Fatalf("expected Ice to have empty path for missing value, got %+v", items[1])
	}
	if items[2].Name != "Helper" || !items[2].Hidden {
		t.Fatalf("expected Helper hidden=true, got %+v", items[2])
	}
}

func TestValidateLaunchdPlistPath(t *testing.T) {
	home := "/Users/tester"
	cases := []struct {
		path       string
		wantErr    bool
		wantAdmin  bool
		wantRoot   string
	}{
		{"/Users/tester/Library/LaunchAgents/com.foo.bar.plist", false, false, "/Users/tester/Library/LaunchAgents"},
		{"/Library/LaunchAgents/com.foo.agent.plist", false, true, "/Library/LaunchAgents"},
		{"/Library/LaunchDaemons/com.foo.daemon.plist", false, true, "/Library/LaunchDaemons"},
		{"/System/Library/LaunchAgents/com.foo.plist", true, false, ""},
		{"/System/Library/LaunchDaemons/com.apple.foo.plist", true, false, ""},
		{"/Users/tester/Library/LaunchAgents/com.apple.fake.plist", true, false, ""},
		{"/Users/tester/Library/LaunchAgents/nested/com.foo.plist", true, false, ""},
		{"/Users/tester/Library/LaunchAgents/com.foo.txt", true, false, ""},
		{"relative/com.foo.plist", true, false, ""},
	}
	for _, tc := range cases {
		root, admin, err := ValidateLaunchdPlistPath(home, tc.path)
		if (err != nil) != tc.wantErr {
			t.Errorf("ValidateLaunchdPlistPath(%q): err=%v, wantErr=%v", tc.path, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && (root != tc.wantRoot || admin != tc.wantAdmin) {
			t.Errorf("ValidateLaunchdPlistPath(%q): got (%q,%v), want (%q,%v)", tc.path, root, admin, tc.wantRoot, tc.wantAdmin)
		}
	}
}

func TestFriendlyLabelName(t *testing.T) {
	if got := FriendlyLabelName("com.netease.uuremote.agent"); got != "netease · uuremote" {
		t.Fatalf("got %q", got)
	}
	if got := FriendlyLabelName("homebrew.mxcl.mysql@8.0"); got != "homebrew · mxcl · mysql@8.0" {
		t.Fatalf("got %q", got)
	}
}

func TestScanUserLaunchAgentsDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only launchd scan test")
	}
	home := t.TempDir()
	agentsDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agentsDir, 0700); err != nil {
		t.Fatal(err)
	}
	// 1. Missing-program leftover plist
	brokenPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>com.deletedvendor.ghost.agent</string>
<key>Program</key><string>/Applications/DeletedGhost.app/Contents/MacOS/Ghost</string>
<key>RunAtLoad</key><true/>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agentsDir, "com.deletedvendor.ghost.agent.plist"), []byte(brokenPlist), 0600); err != nil {
		t.Fatal(err)
	}
	// 2. Apple plist that must be ignored
	applePlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>com.apple.shouldignore</string>
<key>Program</key><string>/nonexistent/apple</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agentsDir, "com.apple.shouldignore.plist"), []byte(applePlist), 0600); err != nil {
		t.Fatal(err)
	}

	res, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	foundGhost := false
	for _, it := range res.Items {
		if it.Label == "com.apple.shouldignore" {
			t.Fatal("com.apple.* plist should never be returned")
		}
		if it.Label == "com.deletedvendor.ghost.agent" {
			foundGhost = true
			if !it.MissingProgram {
				t.Fatalf("expected ghost agent MissingProgram=true, got %+v", it)
			}
			if !it.CanToggle || !it.CanRemove || it.NeedsAdmin {
				t.Fatalf("unexpected permissions on user agent: %+v", it)
			}
		}
	}
	if !foundGhost {
		t.Fatalf("expected to find synthetic ghost user agent in Scan result")
	}
}
