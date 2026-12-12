//go:build darwin

package startup

import "testing"

func TestMatchOwnerByTokens(t *testing.T) {
	byBundle := map[string]appOwnerInfo{
		"com.netease.game.popo": {Name: "POPO", Path: "/Applications/popo_mac.app", BundleID: "com.netease.game.popo"},
		"dev.kdrag0n.macvirt":   {Name: "OrbStack", Path: "/Applications/OrbStack.app", BundleID: "dev.kdrag0n.MacVirt"},
		"com.netease.uuremote":  {Name: "UU远程", Path: "/Applications/UURemote.app", BundleID: "com.netease.uuremote"},
	}

	name, path := matchOwnerByTokens("com.netease.popo.xyassistant.daemonxpcservice", byBundle)
	if name != "POPO" || path != "/Applications/popo_mac.app" {
		t.Fatalf("POPO match got (%q, %q)", name, path)
	}

	name, path = matchOwnerByTokens("dev.orbstack.orbstack.privhelper", byBundle)
	if name != "OrbStack" || path != "/Applications/OrbStack.app" {
		t.Fatalf("OrbStack match got (%q, %q)", name, path)
	}

	name, path = matchOwnerByTokens("homebrew.mxcl.mysql@8.0", byBundle)
	if name != "" || path != "" {
		t.Fatalf("unexpected match for homebrew mysql: (%q, %q)", name, path)
	}
}
