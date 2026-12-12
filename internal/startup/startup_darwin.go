//go:build darwin

package startup

import (
	"bytes"
	"clearspace/internal/plistutil"
	"clearspace/internal/priv"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const loginItemsSettingsURL = "x-apple.systempreferences:com.apple.LoginItems-Settings.extension"

type appOwnerInfo struct {
	Name     string
	Path     string
	BundleID string
}

type embeddedHelper struct {
	Label     string
	Name      string
	Owner     string
	OwnerPath string
	Path      string
	Kind      Kind
}

// Scan inspects Login Items, User/System LaunchAgents, System LaunchDaemons, and active
// app-embedded background helpers without touching /System/Library.
func Scan(ctx context.Context, home string) (ScanResult, error) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var res ScanResult

	uid := strconv.Itoa(os.Getuid())
	userDisabled := readLaunchctlDisabled(ctx, "gui/"+uid)
	sysDisabled := readLaunchctlDisabled(ctx, "system")
	userList := readLaunchctlList(ctx)
	runningProcs := priv.RunningProcessesCtx(ctx)

	ownersByBundle, ownersByPath, helpers := indexInstalledApps(ctx, home)

	seenLabels := make(map[string]bool)

	// 1. Scan launchd plist directories (aligned with Mole for Mac: never touch /System/Library)
	dirs := []struct {
		dir        string
		kind       Kind
		needsAdmin bool
		disabled   map[string]bool
	}{
		{filepath.Join(home, "Library", "LaunchAgents"), KindUserAgent, false, userDisabled},
		{"/Library/LaunchAgents", KindSystemAgent, true, userDisabled},
		{"/Library/LaunchDaemons", KindSystemDaemon, true, sysDisabled},
	}

	for _, d := range dirs {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		entries, err := os.ReadDir(d.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".plist") {
				continue
			}
			baseLabel := strings.TrimSuffix(e.Name(), ".plist")
			if IsProtectedSystemLabel(baseLabel) {
				continue
			}
			fullPath := filepath.Join(d.dir, e.Name())
			info, ok := readLaunchdPlist(ctx, fullPath)
			if !ok {
				continue
			}
			label := info.Label
			if label == "" {
				label = baseLabel
			}
			if IsProtectedSystemLabel(label) {
				continue
			}
			seenLabels[strings.ToLower(label)] = true

			target := ResolveLaunchdTarget(info)
			missing := isTargetMissing(target)

			// Enabled state: launchctl override table takes precedence over plist Disabled key.
			enabled := true
			if info.Disabled != nil && *info.Disabled {
				enabled = false
			}
			if ov, hasOv := d.disabled[label]; hasOv {
				enabled = !ov
			}

			pid := 0
			running := false
			if d.kind == KindSystemDaemon {
				if target != "" && !missing && isProgramRunning(runningProcs, target) {
					running = true
				}
			} else {
				if p, loaded := userList[label]; loaded && p > 0 {
					running = true
					pid = p
				} else if target != "" && !missing && enabled && isProgramRunning(runningProcs, target) {
					running = true
				}
			}

			owner, ownerPath := resolveOwner(ctx, label, target, info.AssociatedBundleIDs, ownersByBundle, ownersByPath)
			displayName := owner
			if displayName == "" {
				if appBundle := AppBundleFromPath(target); appBundle != "" {
					displayName = strings.TrimSuffix(filepath.Base(appBundle), ".app")
				} else {
					displayName = FriendlyLabelName(label)
				}
			}

			res.Items = append(res.Items, Item{
				ID:             fullPath,
				Name:           displayName,
				Label:          label,
				Owner:          owner,
				OwnerPath:      ownerPath,
				Kind:           d.kind,
				Path:           fullPath,
				Program:        target,
				Trigger:        TriggerSummary(info),
				Enabled:        enabled,
				Running:        running,
				PID:            pid,
				MissingProgram: missing,
				CanToggle:      true,
				CanRemove:      true,
				NeedsAdmin:     d.needsAdmin,
			})
		}
	}

	// 2. Scan classic System Events Login Items (Open at Login)
	loginItems, loginErr := readSystemEventsLoginItems(ctx)
	if loginErr != nil && !errors.Is(loginErr, context.Canceled) {
		res.Issues = append(res.Issues, "读取经典登录项时受限（如需查看，请允许「系统事件」自动化或前往系统设置查看）")
	}
	seenLoginNames := make(map[string]bool)
	for _, li := range loginItems {
		key := strings.ToLower(li.Name)
		if seenLoginNames[key] {
			continue
		}
		seenLoginNames[key] = true

		missing := false
		if li.Path == "" {
			missing = true
		} else {
			missing = isTargetMissing(li.Path)
		}

		owner := li.Name
		ownerPath := li.Path
		if o, ok := ownersByPath[filepath.Clean(li.Path)]; ok {
			owner = o.Name
			ownerPath = o.Path
		}

		running := false
		if li.Path != "" && !missing {
			running = isAppRunning(runningProcs, li.Path, li.Name)
		}

		trigger := "登录时自动打开"
		if li.Hidden {
			trigger = "登录时隐藏打开"
		}

		res.Items = append(res.Items, Item{
			ID:             "login-item:" + li.Name,
			Name:           owner,
			Label:          li.Name,
			Owner:          owner,
			OwnerPath:      ownerPath,
			Kind:           KindLoginItem,
			Path:           li.Path,
			Program:        li.Path,
			Trigger:        trigger,
			Enabled:        !missing,
			Running:        running,
			MissingProgram: missing,
			CanToggle:      false,
			CanRemove:      true,
			Hidden:         li.Hidden,
		})
	}

	// 3. Surface active/registered SMAppService & embedded App Background Helpers (managed by macOS System Settings)
	for _, h := range helpers {
		low := strings.ToLower(h.Label)
		if low == "" || seenLabels[low] || IsProtectedSystemLabel(h.Label) {
			continue
		}
		ovDisabled, inUserOv := userDisabled[h.Label]
		pid, inUserList := userList[h.Label]
		if !inUserOv && !inUserList {
			continue
		}
		seenLabels[low] = true
		enabled := true
		if inUserOv {
			enabled = !ovDisabled
		}
		running := inUserList && pid > 0
		res.Items = append(res.Items, Item{
			ID:              "helper:" + h.Label,
			Name:            h.Name,
			Label:           h.Label,
			Owner:           h.Owner,
			OwnerPath:       h.OwnerPath,
			Kind:            KindAppHelper,
			Path:            h.Path,
			Program:         h.Path,
			Trigger:         "后台辅助项 (SMAppService)",
			Enabled:         enabled,
			Running:         running,
			PID:             pid,
			CanToggle:       false,
			CanRemove:       false,
			ManagedBySystem: true,
		})
	}

	sortItems(res.Items)
	return res, nil
}

// SetEnabled toggles a LaunchAgent or LaunchDaemon on or off using native launchctl domain overrides.
func SetEnabled(ctx context.Context, home string, item Item, enable bool) error {
	if !item.CanToggle || item.ManagedBySystem {
		return fmt.Errorf("该项目由 macOS 系统托管，请在「系统设置 › 登录项与扩展」中管理")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	allowedRoot, needsAdmin, err := ValidateLaunchdPlistPath(home, item.Path)
	if err != nil {
		return err
	}
	if err := priv.VerifyNoSymlinkRedirect(item.Path, allowedRoot); err != nil {
		return err
	}
	label := strings.TrimSpace(item.Label)
	if label == "" || IsProtectedSystemLabel(label) {
		return fmt.Errorf("无效或受保护的 launchd 服务标签")
	}

	uid := strconv.Itoa(os.Getuid())
	if item.Kind == KindSystemDaemon {
		return toggleSystemDaemon(ctx, item.Path, label, enable)
	}

	// UserAgent and SystemAgent operate in the user's gui/<uid> domain.
	domain := "gui/" + uid
	service := domain + "/" + label
	if enable {
		if out, err := exec.CommandContext(ctx, "/bin/launchctl", "enable", service).CombinedOutput(); err != nil {
			if needsAdmin {
				script := fmt.Sprintf("/bin/launchctl enable %s && (/bin/launchctl bootstrap %s %s 2>/dev/null || true)",
					priv.ShellQuote(service), priv.ShellQuote(domain), priv.ShellQuote(item.Path))
				_, adminErr := priv.RunAdminScript(ctx, script)
				return adminErr
			}
			return fmt.Errorf("启用启动项失败：%s", firstErrLine(out, err))
		}
		if !item.MissingProgram {
			// Best-effort immediate load; ignore error if already bootstrapped or not RunAtLoad.
			_ = exec.CommandContext(ctx, "/bin/launchctl", "bootstrap", domain, item.Path).Run()
		}
		return nil
	}

	// Disable: stop/bootout first, then persist disabled override.
	_ = exec.CommandContext(ctx, "/bin/launchctl", "bootout", domain, item.Path).Run()
	if out, err := exec.CommandContext(ctx, "/bin/launchctl", "disable", service).CombinedOutput(); err != nil {
		if needsAdmin {
			script := fmt.Sprintf("/bin/launchctl bootout %s %s 2>/dev/null || true; /bin/launchctl disable %s",
				priv.ShellQuote(domain), priv.ShellQuote(item.Path), priv.ShellQuote(service))
			_, adminErr := priv.RunAdminScript(ctx, script)
			return adminErr
		}
		return fmt.Errorf("禁用启动项失败：%s", firstErrLine(out, err))
	}
	return nil
}

func toggleSystemDaemon(ctx context.Context, plistPath, label string, enable bool) error {
	service := "system/" + label
	var script string
	if enable {
		script = fmt.Sprintf("/bin/launchctl enable %s && (/bin/launchctl bootstrap system %s 2>/dev/null || true)",
			priv.ShellQuote(service), priv.ShellQuote(plistPath))
	} else {
		script = fmt.Sprintf("/bin/launchctl bootout system %s 2>/dev/null || true; /bin/launchctl disable %s",
			priv.ShellQuote(plistPath), priv.ShellQuote(service))
	}
	_, err := priv.RunAdminScript(ctx, script)
	return err
}

// Remove safely stops a startup item and moves its plist to Trash (or deletes permanently),
// or deletes a classic System Events login item.
func Remove(ctx context.Context, home string, item Item, permanent bool, trashFn func(string) error) error {
	if !item.CanRemove || item.ManagedBySystem {
		return fmt.Errorf("该项目由 macOS 系统托管，请在「系统设置 › 登录项与扩展」中管理")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	if item.Kind == KindLoginItem {
		return removeSystemEventsLoginItem(ctx, item.Label)
	}

	allowedRoot, needsAdmin, err := ValidateLaunchdPlistPath(home, item.Path)
	if err != nil {
		return err
	}
	if err := priv.VerifyNoSymlinkRedirect(item.Path, allowedRoot); err != nil {
		return err
	}

	uid := strconv.Itoa(os.Getuid())
	label := strings.TrimSpace(item.Label)

	if !needsAdmin {
		// Always stop and disable the launchd job before moving or deleting its plist.
		if label != "" {
			domain := "gui/" + uid
			_ = exec.CommandContext(ctx, "/bin/launchctl", "bootout", domain, item.Path).Run()
			_ = exec.CommandContext(ctx, "/bin/launchctl", "disable", domain+"/"+label).Run()
		}
		return priv.TrashOrRemove(item.Path, permanent, trashFn)
	}

	// System LaunchAgents & LaunchDaemons require administrator privileges to move/delete the plist.
	var stopCmd string
	if item.Kind == KindSystemDaemon {
		stopCmd = fmt.Sprintf("/bin/launchctl bootout system %s 2>/dev/null || true", priv.ShellQuote(item.Path))
		if label != "" {
			stopCmd += fmt.Sprintf("; /bin/launchctl disable %s 2>/dev/null || true", priv.ShellQuote("system/"+label))
		}
	} else {
		domain := "gui/" + uid
		_ = exec.CommandContext(ctx, "/bin/launchctl", "bootout", domain, item.Path).Run()
		if label != "" {
			_ = exec.CommandContext(ctx, "/bin/launchctl", "disable", domain+"/"+label).Run()
		}
	}

	var rmCmd string
	if permanent {
		rmCmd = fmt.Sprintf("/bin/rm -f -- %s", priv.ShellQuote(item.Path))
	} else {
		// Move into the current user's Trash with a collision-safe name so it stays recoverable.
		trashDst := uniqueTrashTarget(filepath.Join(home, ".Trash"), filepath.Base(item.Path))
		rmCmd = fmt.Sprintf("/bin/mv -f -- %s %s && /usr/sbin/chown %s %s 2>/dev/null || true",
			priv.ShellQuote(item.Path), priv.ShellQuote(trashDst),
			priv.ShellQuote(uid), priv.ShellQuote(trashDst))
	}

	script := rmCmd
	if stopCmd != "" {
		script = stopCmd + "; " + rmCmd
	}
	_, err = priv.RunAdminScript(ctx, script)
	return err
}

// OpenSystemSettings opens macOS System Settings › General › Login Items & Extensions.
func OpenSystemSettings() error {
	return exec.Command("/usr/bin/open", loginItemsSettingsURL).Run()
}

func readLaunchdPlist(ctx context.Context, path string) (PlistInfo, bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return PlistInfo{}, false
	}
	if bytes.HasPrefix(data, []byte("bplist")) {
		xmlOut, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", path).Output()
		if err != nil || len(xmlOut) == 0 {
			return PlistInfo{}, false
		}
		return ParseLaunchdPlistXML(xmlOut)
	}
	info, ok := ParseLaunchdPlistXML(data)
	if !ok {
		xmlOut, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", path).Output()
		if err == nil && len(xmlOut) > 0 {
			return ParseLaunchdPlistXML(xmlOut)
		}
	}
	return info, ok
}

func readLaunchctlDisabled(ctx context.Context, domain string) map[string]bool {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "/bin/launchctl", "print-disabled", domain).Output()
	if err != nil {
		return nil
	}
	return ParseLaunchctlDisabled(string(out))
}

func readLaunchctlList(ctx context.Context) map[string]int {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "/bin/launchctl", "list").Output()
	if err != nil {
		return nil
	}
	return ParseLaunchctlList(string(out))
}

func readSystemEventsLoginItems(ctx context.Context) ([]LoginItemRaw, error) {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	script := `
tell application "System Events"
	set outLines to {}
	repeat with li in every login item
		set n to ""
		set p to ""
		set h to "false"
		try
			set n to (name of li as text)
		end try
		try
			set p to (path of li as text)
		on error
			set p to "missing value"
		end try
		try
			if hidden of li then set h to "true"
		end try
		set end of outLines to n & tab & p & tab & h
	end repeat
	set AppleScript's text item delimiters to linefeed
	return outLines as text
end tell`
	out, err := exec.CommandContext(tctx, "/usr/bin/osascript", "-e", script).Output()
	if err != nil {
		return nil, err
	}
	return ParseLoginItemsOutput(string(out)), nil
}

func removeSystemEventsLoginItem(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("无效的登录项名称")
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "\r", " ")
	quoted := `"` + r.Replace(name) + `"`
	script := fmt.Sprintf(`tell application "System Events" to delete login item %s`, quoted)
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("移除登录项失败：%s", firstErrLine(out, err))
	}
	return nil
}

func indexInstalledApps(ctx context.Context, home string) (map[string]appOwnerInfo, map[string]appOwnerInfo, []embeddedHelper) {
	byBundle := make(map[string]appOwnerInfo, 128)
	byPath := make(map[string]appOwnerInfo, 128)
	var helpers []embeddedHelper

	roots := []string{"/Applications", filepath.Join(home, "Applications")}
	appPaths := plistutil.WalkAppBundles(ctx, roots, 2)
	for _, ap := range appPaths {
		if ctx.Err() != nil {
			break
		}
		meta := plistutil.ReadBundleMeta(ctx, ap)
		fallback := strings.TrimSuffix(filepath.Base(ap), ".app")
		name := meta.PreferredName(fallback)
		owner := appOwnerInfo{Name: name, Path: ap, BundleID: meta.BundleID}
		cleanAP := filepath.Clean(ap)
		byPath[cleanAP] = owner
		if meta.BundleID != "" {
			byBundle[strings.ToLower(meta.BundleID)] = owner
		}

		// Discover embedded LoginItems inside the .app bundle (SMAppService / SMLoginItemSetEnabled).
		loginItemsDir := filepath.Join(ap, "Contents", "Library", "LoginItems")
		if entries, err := os.ReadDir(loginItemsDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".app") {
					continue
				}
				hp := filepath.Join(loginItemsDir, e.Name())
				bid := plistutil.ReadBundleIDFast(ctx, hp)
				if bid == "" {
					continue
				}
				helpers = append(helpers, embeddedHelper{
					Label:     bid,
					Name:      name,
					Owner:     name,
					OwnerPath: cleanAP,
					Path:      hp,
					Kind:      KindAppHelper,
				})
			}
		}
	}
	return byBundle, byPath, helpers
}

func resolveOwner(ctx context.Context, label, target string, assocBundles []string, byBundle, byPath map[string]appOwnerInfo) (string, string) {
	// 1. Direct match from target executable path inside an installed .app bundle.
	if appBundle := AppBundleFromPath(target); appBundle != "" {
		clean := filepath.Clean(appBundle)
		if o, ok := byPath[clean]; ok {
			return o.Name, o.Path
		}
		// Support helper .app bundles located outside /Applications (e.g. /Library/Application Support/.../*.app)
		if st, err := os.Stat(clean); err == nil && st.IsDir() {
			meta := plistutil.ReadBundleMeta(ctx, clean)
			fallback := strings.TrimSuffix(filepath.Base(clean), ".app")
			return meta.PreferredName(fallback), clean
		}
	}
	// 2. AssociatedBundleIdentifiers from launchd plist.
	for _, bid := range assocBundles {
		if o, ok := byBundle[strings.ToLower(bid)]; ok {
			return o.Name, o.Path
		}
	}
	// 3. Exact or prefix match of label against installed BundleIDs.
	lowLabel := strings.ToLower(label)
	if o, ok := byBundle[lowLabel]; ok {
		return o.Name, o.Path
	}
	bestLen := 0
	var best appOwnerInfo
	for bid, o := range byBundle {
		if len(bid) < 6 {
			continue
		}
		if strings.HasPrefix(lowLabel, bid+".") || strings.HasPrefix(lowLabel, bid+"-") {
			if len(bid) > bestLen {
				bestLen = len(bid)
				best = o
			}
		}
	}
	if bestLen > 0 {
		return best.Name, best.Path
	}

	// 4. Smart token matching for apps whose helper label differs slightly from main BundleID
	// (e.g. label "com.netease.popo.xyassistant..." -> BundleID "com.netease.game.popo",
	//  or label "dev.orbstack.OrbStack.privhelper" -> AppName "OrbStack").
	return matchOwnerByTokens(lowLabel, byBundle)
}

var genericBundleTokens = map[string]bool{
	"com": true, "org": true, "net": true, "io": true, "dev": true, "cn": true, "ai": true,
	"co": true, "me": true, "app": true, "apps": true, "mac": true, "macos": true, "osx": true,
	"desktop": true, "client": true, "game": true, "games": true, "github": true,
	"agent": true, "daemon": true, "service": true, "helper": true, "privhelper": true,
	"updater": true, "update": true, "launcher": true, "launchagent": true, "xpcservice": true,
	"daemonxpcservice": true, "loginitem": true, "monitor": true, "status": true, "menu": true,
	"stable": true, "beta": true, "nightly": true, "release": true,
}

func tokenizeIdentifier(s string) []string {
	parts := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || r == ' '
	})
	var out []string
	for _, p := range parts {
		if len(p) < 3 || genericBundleTokens[p] {
			continue
		}
		out = append(out, p)
	}
	return out
}

func matchOwnerByTokens(lowLabel string, byBundle map[string]appOwnerInfo) (string, string) {
	labelToks := tokenizeIdentifier(lowLabel)
	if len(labelToks) == 0 {
		return "", ""
	}
	labelSet := make(map[string]bool, len(labelToks))
	for _, t := range labelToks {
		labelSet[t] = true
	}

	bestScore := 0
	var best appOwnerInfo
	for bid, o := range byBundle {
		score := 0
		bidToks := tokenizeIdentifier(bid)
		matchedBid := 0
		for _, bt := range bidToks {
			if labelSet[bt] {
				matchedBid++
			}
		}
		// Require at least 2 matching significant tokens from BundleID (e.g. vendor + product: netease + popo).
		if matchedBid >= 2 {
			score += matchedBid * 10
		}

		// Check normalized app name / bundle stem (e.g. "orbstack" in "dev.orbstack.orbstack.privhelper").
		appStem := strings.ToLower(strings.TrimSuffix(filepath.Base(o.Path), ".app"))
		nameNorm := strings.ToLower(strings.ReplaceAll(o.Name, " ", ""))
		for _, cand := range []string{appStem, nameNorm} {
			if len(cand) >= 4 && !genericBundleTokens[cand] && labelSet[cand] {
				score += 15 + len(cand)
				break
			}
		}

		if score > bestScore {
			bestScore = score
			best = o
		}
	}
	if bestScore >= 19 {
		return best.Name, best.Path
	}
	return "", ""
}

func isTargetMissing(target string) bool {
	if target == "" || !filepath.IsAbs(target) {
		return false
	}
	// Never flag standard OS tools or interpreters.
	if strings.HasPrefix(target, "/bin/") || strings.HasPrefix(target, "/usr/bin/") || strings.HasPrefix(target, "/sbin/") || strings.HasPrefix(target, "/usr/sbin/") {
		return false
	}
	// If target lives on an unmounted external volume (/Volumes/<name>/...), don't falsely mark missing.
	if strings.HasPrefix(target, "/Volumes/") {
		rest := strings.TrimPrefix(target, "/Volumes/")
		volName, _, _ := strings.Cut(rest, "/")
		if volName != "" {
			if _, err := os.Stat(filepath.Join("/Volumes", volName)); os.IsNotExist(err) {
				return false
			}
		}
	}
	_, err := os.Stat(target)
	return os.IsNotExist(err)
}

func isProgramRunning(running map[string]bool, target string) bool {
	if len(running) == 0 || target == "" {
		return false
	}
	low := strings.ToLower(target)
	if running[low] || running[strings.ToLower(filepath.Base(target))] {
		return true
	}
	return false
}

func isAppRunning(running map[string]bool, appPath, name string) bool {
	if len(running) == 0 {
		return false
	}
	if name != "" && running[strings.ToLower(name)] {
		return true
	}
	if appPath != "" {
		base := strings.TrimSuffix(filepath.Base(appPath), ".app")
		if running[strings.ToLower(base)] {
			return true
		}
		lowPath := strings.ToLower(appPath) + "/contents/macos/"
		for proc := range running {
			if strings.HasPrefix(proc, lowPath) {
				return true
			}
		}
	}
	return false
}

func uniqueTrashTarget(trashDir, base string) string {
	dst := filepath.Join(trashDir, base)
	if _, err := os.Lstat(dst); os.IsNotExist(err) {
		return dst
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	return filepath.Join(trashDir, fmt.Sprintf("%s-%d%s", stem, time.Now().Unix(), ext))
}

func firstErrLine(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if s != "" {
		if line, _, ok := strings.Cut(s, "\n"); ok {
			return strings.TrimSpace(line)
		}
		return s
	}
	if err != nil {
		return err.Error()
	}
	return "未知错误"
}

func sortItems(items []Item) {
	slices.SortStableFunc(items, func(a, b Item) int {
		// 1. Missing program leftovers first so users notice broken entries immediately.
		if a.MissingProgram != b.MissingProgram {
			if a.MissingProgram {
				return -1
			}
			return 1
		}
		// 2. Enabled before disabled.
		if a.Enabled != b.Enabled {
			if a.Enabled {
				return -1
			}
			return 1
		}
		// 3. Running before idle.
		if a.Running != b.Running {
			if a.Running {
				return -1
			}
			return 1
		}
		// 4. Kind order.
		if a.Kind != b.Kind {
			if a.Kind < b.Kind {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}
