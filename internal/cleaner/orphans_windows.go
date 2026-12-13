//go:build windows

package cleaner

import (
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

var winProtectedOrphanFolders = map[string]bool{
	"microsoft": true, "windows": true, "packages": true, "temp": true, "programs": true,
	"common files": true, "windowsapps": true, "clearspace": true, "mole": true,
	"google": true, "mozilla": true, "intel": true, "amd": true, "nvidia": true,
	"nvidia corporation": true, "d3dscache": true, "crashdumps": true, "elevateddiagnostics": true,
	"connecteddevicesplatform": true, "comms": true, "publishers": true, "peerdistrepub": true,
	"pip": true, "uv": true, "go-build": true, "npm-cache": true, "pnpm": true, "yarn": true,
	"nuget": true, "jetbrains": true, "docker": true, "github": true, "git": true,
	"python": true, "node": true, "rust": true, "cargo": true, "adobe": true,
	"apple": true, "apple computer": true, "valve": true, "steam": true,
	"tencent": true, "dingtalk": true, "larkshell": true, "bytedance": true,
	"code": true, "cursor": true, "discord": true, "slack": true, "figma": true,
	"notion": true, "spotify": true, "telegram desktop": true, "vivaldi": true,
	"bravesoftware": true, "opera software": true, "chromium": true,
}

func collectInstalledWinAppTokens(home string, appRoots []string, running map[string]bool) map[string]bool {
	tokens := make(map[string]bool, 512)
	add := func(s string) {
		low := strings.ToLower(strings.TrimSpace(s))
		if len(low) >= 3 {
			tokens[low] = true
		}
	}
	for proc := range running {
		add(strings.TrimSuffix(proc, ".exe"))
	}
	for _, root := range appRoots {
		if entries, err := os.ReadDir(root); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					add(e.Name())
				}
			}
		}
	}

	hives := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}
	for _, h := range hives {
		k, err := registry.OpenKey(h.root, h.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		subs, _ := k.ReadSubKeyNames(-1)
		_ = k.Close()
		for _, sub := range subs {
			sk, err := registry.OpenKey(h.root, h.path+`\`+sub, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			if dn, _, err := sk.GetStringValue("DisplayName"); err == nil {
				add(dn)
				if fields := strings.Fields(dn); len(fields) > 0 {
					add(fields[0])
				}
			}
			if pub, _, err := sk.GetStringValue("Publisher"); err == nil {
				add(pub)
				if fields := strings.Fields(pub); len(fields) > 0 {
					add(fields[0])
				}
			}
			if loc, _, err := sk.GetStringValue("InstallLocation"); err == nil && loc != "" {
				add(filepath.Base(strings.Trim(loc, `"`)))
			}
			_ = sk.Close()
		}
	}
	return tokens
}

// scanOrphans conservatively finds leftover cache subdirectories (Cache / Code Cache / GPUCache / CachedData)
// older than 30 days inside AppData\Local & AppData\Roaming folders whose owning app is no longer installed.
func scanOrphans(ctx context.Context, home string, now time.Time, appRoots []string, running map[string]bool, protected *whitelist.Set) []Item {
	installed := collectInstalledWinAppTokens(home, appRoots, running)
	staleCutoff := now.Add(-30 * 24 * time.Hour)
	cacheSubdirs := []string{"Cache", "Code Cache", "GPUCache", "CachedData"}

	var items []Item
	for _, baseRel := range []string{`AppData\Local`, `AppData\Roaming`} {
		baseDir := filepath.Join(home, baseRel)
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return items
			}
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			low := strings.ToLower(name)
			if strings.HasPrefix(low, ".") || winProtectedOrphanFolders[low] || installed[low] {
				continue
			}
			// Also skip if any installed token contains or matches this folder name.
			owned := false
			for tok := range installed {
				if len(tok) >= 4 && (strings.Contains(tok, low) || strings.Contains(low, tok)) {
					owned = true
					break
				}
			}
			if owned {
				continue
			}

			appDir := filepath.Join(baseDir, name)
			if protected != nil && protected.Contains(appDir) {
				continue
			}
			for _, sub := range cacheSubdirs {
				cand := filepath.Join(appDir, sub)
				info, err := os.Lstat(cand)
				if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
					continue
				}
				if info.ModTime().After(staleCutoff) {
					continue
				}
				if protected != nil && protected.Contains(cand) {
					continue
				}
				sz, cnt := priv.FastDirUsage(ctx, cand)
				if sz < 100*1024 || cnt == 0 { // skip tiny folders < 100 KB
					continue
				}
				items = append(items, Item{
					Path:      cand,
					Group:     Orphans,
					Bytes:     sz,
					FileCount: cnt,
					Modified:  info.ModTime(),
					IsDir:     true,
					Label:     name + " · 已卸载缓存残留",
				})
			}
		}
	}
	return items
}
