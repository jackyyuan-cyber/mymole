//go:build windows

package uninstaller

import (
	"bufio"
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

// RelatedFile represents a companion cache, log, startup, or data path belonging to an installed app.
type RelatedFile struct {
	Path       string
	Kind       string
	Bytes      int64
	Personal   bool
	Shared     bool
	NeedsAdmin bool
	Selected   bool
}

// ConfigRef represents a shell/config line referencing an application's path.
type ConfigRef struct {
	File    string
	Line    int
	Snippet string
}

// AppInfo describes an installed Windows application and its discovered companion data.
type AppInfo struct {
	Name         string
	BundleID     string
	Version      string
	ExecName     string
	Path         string
	Bytes        int64
	LastUsed     time.Time
	Running      bool
	Protected    bool
	Related      []RelatedFile
	ConfigRefs   []ConfigRef
	Inspected    bool
	IncludeData  bool
	RelatedBytes int64
	DataBytes    int64
}

type Result struct {
	Removed int
	Bytes   int64
	Issues  []string
}

type winAppMeta struct {
	UninstallString      string
	QuietUninstallString string
	InstallLocation      string
	Publisher            string
	IsHKLM               bool
	RegKeyPath           string
}

var (
	metaMu    sync.RWMutex
	metaCache = make(map[string]winAppMeta)
)

func setWinMeta(path string, m winAppMeta) {
	metaMu.Lock()
	metaCache[strings.ToLower(path)] = m
	metaMu.Unlock()
}

func getWinMeta(path string) (winAppMeta, bool) {
	metaMu.RLock()
	m, ok := metaCache[strings.ToLower(path)]
	metaMu.RUnlock()
	return m, ok
}

// DefaultRoots returns standard Windows application installation directories.
func DefaultRoots(home string) []string {
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	return []string{
		sysDrive + `\Program Files`,
		sysDrive + `\Program Files (x86)`,
		filepath.Join(home, "AppData", "Local", "Programs"),
	}
}

type regHive struct {
	root   registry.Key
	prefix string
	path   string
	isHKLM bool
}

var uninstallHives = []regHive{
	{root: registry.LOCAL_MACHINE, prefix: "HKLM", path: `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, isHKLM: true},
	{root: registry.LOCAL_MACHINE, prefix: "HKLM", path: `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`, isHKLM: true},
	{root: registry.CURRENT_USER, prefix: "HKCU", path: `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, isHKLM: false},
}

// Scan enumerates installed Windows applications from HKLM / WOW6432Node / HKCU Uninstall registry hives.
func Scan(ctx context.Context, home string, roots []string) ([]AppInfo, error) {
	running := priv.RunningProcessesCtx(ctx)
	var out []AppInfo
	seen := make(map[string]bool)

	for _, hive := range uninstallHives {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		k, err := registry.OpenKey(hive.root, hive.path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		subKeys, err := k.ReadSubKeyNames(-1)
		_ = k.Close()
		if err != nil {
			continue
		}

		for _, subName := range subKeys {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			sk, err := registry.OpenKey(hive.root, hive.path+`\`+subName, registry.QUERY_VALUE)
			if err != nil {
				continue
			}

			app, meta, ok := readRegistryApp(ctx, sk, hive, subName, running)
			_ = sk.Close()
			if !ok {
				continue
			}
			dedupKey := strings.ToLower(app.Name) + "|" + strings.ToLower(app.Version) + "|" + strings.ToLower(meta.InstallLocation)
			if seen[dedupKey] {
				continue
			}
			seen[dedupKey] = true
			setWinMeta(app.Path, meta)
			out = append(out, app)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes == out[j].Bytes {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Bytes > out[j].Bytes
	})
	return out, nil
}

func readRegistryApp(ctx context.Context, sk registry.Key, hive regHive, subName string, running map[string]bool) (AppInfo, winAppMeta, bool) {
	// Skip hidden system components and Windows updates/hotfixes.
	if sysComp, _, err := sk.GetIntegerValue("SystemComponent"); err == nil && sysComp == 1 {
		return AppInfo{}, winAppMeta{}, false
	}
	if parent, _, err := sk.GetStringValue("ParentKeyName"); err == nil && strings.TrimSpace(parent) != "" {
		return AppInfo{}, winAppMeta{}, false
	}
	if relType, _, err := sk.GetStringValue("ReleaseType"); err == nil {
		low := strings.ToLower(relType)
		if strings.Contains(low, "update") || strings.Contains(low, "hotfix") {
			return AppInfo{}, winAppMeta{}, false
		}
	}

	name, _, err := sk.GetStringValue("DisplayName")
	name = strings.TrimSpace(name)
	if err != nil || name == "" {
		return AppInfo{}, winAppMeta{}, false
	}
	uninstStr, _, _ := sk.GetStringValue("UninstallString")
	quietUninst, _, _ := sk.GetStringValue("QuietUninstallString")
	uninstStr = strings.TrimSpace(uninstStr)
	quietUninst = strings.TrimSpace(quietUninst)
	if uninstStr == "" && quietUninst == "" {
		return AppInfo{}, winAppMeta{}, false
	}

	ver, _, _ := sk.GetStringValue("DisplayVersion")
	pub, _, _ := sk.GetStringValue("Publisher")
	instLoc, _, _ := sk.GetStringValue("InstallLocation")
	instLoc = strings.Trim(strings.TrimSpace(instLoc), `"`)
	dispIcon, _, _ := sk.GetStringValue("DisplayIcon")
	instDate, _, _ := sk.GetStringValue("InstallDate")

	var sizeBytes int64
	if estKB, _, err := sk.GetIntegerValue("EstimatedSize"); err == nil && estKB > 0 {
		sizeBytes = int64(estKB) * 1024
	}

	iconPath := ParseDisplayIconPath(dispIcon)
	execName := ""
	if strings.HasSuffix(strings.ToLower(iconPath), ".exe") {
		execName = filepath.Base(iconPath)
	}

	// Determine representative directory path for UI reveal & residual matching.
	appPath := ""
	if instLoc != "" {
		if info, err := os.Stat(instLoc); err == nil && info.IsDir() {
			appPath = filepath.Clean(instLoc)
		}
	}
	if appPath == "" && iconPath != "" {
		dir := filepath.Dir(iconPath)
		if info, err := os.Stat(dir); err == nil && info.IsDir() && !priv.ForbiddenDeletionPath(dir) {
			appPath = filepath.Clean(dir)
		}
	}
	if appPath == "" {
		appPath = hive.prefix + `\` + hive.path + `\` + subName
	}

	// Fallback size estimation when EstimatedSize is missing and InstallLocation is a valid non-system directory.
	if sizeBytes <= 0 && instLoc != "" && !priv.ForbiddenDeletionPath(instLoc) {
		if info, err := os.Stat(instLoc); err == nil && info.IsDir() {
			sizeBytes, _ = priv.FastDirUsage(ctx, instLoc)
		}
	}

	var lastUsed time.Time
	if len(instDate) == 8 {
		if t, err := time.Parse("20060102", instDate); err == nil {
			lastUsed = t
		}
	}
	if lastUsed.IsZero() && instLoc != "" {
		if info, err := os.Stat(instLoc); err == nil {
			lastUsed = info.ModTime()
		}
	}

	isRun := false
	if execName != "" && priv.AnyProcessRunning(running, execName) {
		isRun = true
	} else if priv.AnyProcessRunning(running, name) {
		isRun = true
	}

	lowName := strings.ToLower(name)
	lowPub := strings.ToLower(pub)
	protected := strings.Contains(lowName, "clearspace") ||
		strings.Contains(name, "余白") ||
		strings.Contains(lowName, "microsoft visual c++") ||
		strings.Contains(lowName, "windows sdk") ||
		strings.Contains(lowName, "microsoft edge webview2") ||
		(strings.Contains(lowPub, "microsoft") && strings.Contains(lowName, "runtime"))

	bid := subName
	if pub != "" && !strings.HasPrefix(subName, "{") {
		bid = pub + " · " + subName
	} else if pub != "" {
		bid = pub
	}

	meta := winAppMeta{
		UninstallString:      uninstStr,
		QuietUninstallString: quietUninst,
		InstallLocation:      instLoc,
		Publisher:            pub,
		IsHKLM:               hive.isHKLM,
		RegKeyPath:           hive.prefix + `\` + hive.path + `\` + subName,
	}

	return AppInfo{
		Name:      name,
		BundleID:  bid,
		Version:   strings.TrimSpace(ver),
		ExecName:  execName,
		Path:      appPath,
		Bytes:     sizeBytes,
		LastUsed:  lastUsed,
		Running:   isRun,
		Protected: protected,
	}, meta, true
}

// Inspect discovers related AppData / ProgramData / Temp / Startup files and shell config references for app.
func Inspect(ctx context.Context, home string, app *AppInfo, allApps []AppInfo) {
	if app == nil {
		return
	}
	meta, _ := getWinMeta(app.Path)
	tokens := winMatchTokens(app, meta)
	otherTokens := make(map[string]bool)
	for i := range allApps {
		if strings.EqualFold(allApps[i].Path, app.Path) || strings.EqualFold(allApps[i].Name, app.Name) {
			continue
		}
		om, _ := getWinMeta(allApps[i].Path)
		for _, tok := range winMatchTokens(&allApps[i], om) {
			otherTokens[tok] = true
		}
	}

	type searchArea struct {
		dir        string
		kind       string
		personal   bool
		needsAdmin bool
	}
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	areas := []searchArea{
		{dir: filepath.Join(home, "AppData", "Local", "Temp"), kind: "临时缓存", personal: false},
		{dir: filepath.Join(home, "AppData", "Local"), kind: "本地应用数据 (Local)", personal: true},
		{dir: filepath.Join(home, "AppData", "Roaming"), kind: "配置与漫游数据 (Roaming)", personal: true},
		{dir: filepath.Join(home, "AppData", "LocalLow"), kind: "低权限应用数据 (LocalLow)", personal: true},
		{dir: filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Startup"), kind: "开机启动项", personal: false},
		{dir: sysDrive + `\ProgramData`, kind: "系统共享应用数据 (ProgramData)", personal: true, needsAdmin: true},
	}

	var related []RelatedFile
	seen := make(map[string]bool)
	var relBytes, dataBytes int64

	for _, area := range areas {
		if ctx.Err() != nil {
			break
		}
		entries, err := os.ReadDir(area.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			name := e.Name()
			if isProtectedWinVendorDir(name) {
				continue
			}
			matchedTok := findMatchingWinToken(name, tokens)
			if matchedTok == "" {
				continue
			}
			full := filepath.Join(area.dir, name)
			lowFull := strings.ToLower(filepath.Clean(full))
			if seen[lowFull] || strings.EqualFold(filepath.Clean(full), filepath.Clean(app.Path)) {
				continue
			}
			if priv.ForbiddenDeletionPath(full) {
				continue
			}
			seen[lowFull] = true

			shared := otherTokens[matchedTok]
			var sz int64
			if e.IsDir() {
				sz, _ = priv.FastDirUsage(ctx, full)
			} else if info, err := e.Info(); err == nil {
				sz = priv.OnDiskAt(full, info)
			}
			if sz <= 0 {
				continue
			}
			rf := RelatedFile{
				Path:       full,
				Kind:       area.kind,
				Bytes:      sz,
				Personal:   area.personal,
				Shared:     shared,
				NeedsAdmin: area.needsAdmin,
				Selected:   !area.personal && !shared,
			}
			related = append(related, rf)
			if area.personal {
				dataBytes += sz
			} else {
				relBytes += sz
			}
		}
	}

	sort.Slice(related, func(i, j int) bool {
		if related[i].Personal != related[j].Personal {
			return !related[i].Personal
		}
		return related[i].Bytes > related[j].Bytes
	})

	app.Related = related
	app.RelatedBytes = relBytes
	app.DataBytes = dataBytes
	app.ConfigRefs = FindConfigReferences(home, *app)
	app.Inspected = true
}

var protectedWinDirs = map[string]bool{
	"microsoft": true, "windows": true, "packages": true, "temp": true, "programs": true,
	"common files": true, "windowsapps": true, "clearspace": true, "google": true,
	"mozilla": true, "intel": true, "amd": true, "nvidia": true, "nvidia corporation": true,
	"application data": true, "history": true, "inetcache": true, "d3dscache": true,
	"elevateddiagnostics": true, "crashdumps": true, "connecteddevicesplatform": true,
}

func isProtectedWinVendorDir(name string) bool {
	return protectedWinDirs[strings.ToLower(strings.TrimSpace(name))]
}

func winMatchTokens(app *AppInfo, meta winAppMeta) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if len(s) < 4 || seen[s] || protectedWinDirs[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	if app.Name != "" {
		add(app.Name)
		// Strip trailing version numbers, e.g. "App Name 2.3.1" -> "App Name"
		fields := strings.Fields(app.Name)
		if len(fields) >= 2 {
			last := fields[len(fields)-1]
			if len(last) > 0 && (last[0] >= '0' && last[0] <= '9' || strings.HasPrefix(strings.ToLower(last), "v")) {
				add(strings.Join(fields[:len(fields)-1], " "))
			}
		}
	}
	if meta.InstallLocation != "" {
		add(filepath.Base(meta.InstallLocation))
	}
	if app.ExecName != "" {
		add(strings.TrimSuffix(app.ExecName, filepath.Ext(app.ExecName)))
	}
	return out
}

func findMatchingWinToken(entryName string, tokens []string) string {
	low := strings.ToLower(strings.TrimSuffix(entryName, filepath.Ext(entryName)))
	for _, tok := range tokens {
		if low == tok {
			return tok
		}
	}
	return ""
}

// FindConfigReferences scans PowerShell profiles and common shell configs for references to app.
func FindConfigReferences(home string, app AppInfo) []ConfigRef {
	candidates := []string{
		filepath.Join(home, "Documents", "PowerShell", "Microsoft.PowerShell_profile.ps1"),
		filepath.Join(home, "Documents", "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".gitconfig"),
	}
	var needles []string
	if app.Path != "" && !strings.HasPrefix(app.Path, "HKLM\\") && !strings.HasPrefix(app.Path, "HKCU\\") {
		needles = append(needles, strings.ToLower(app.Path))
	}
	if len(app.ExecName) >= 5 {
		needles = append(needles, strings.ToLower(app.ExecName))
	}
	if len(needles) == 0 {
		return nil
	}

	var refs []ConfigRef
	for _, p := range candidates {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := sc.Text()
			low := strings.ToLower(line)
			for _, nd := range needles {
				if strings.Contains(low, nd) {
					snip := strings.TrimSpace(line)
					if len(snip) > 96 {
						snip = snip[:96] + "…"
					}
					refs = append(refs, ConfigRef{File: p, Line: lineNo, Snippet: snip})
					break
				}
			}
			if len(refs) >= 12 {
				break
			}
		}
		_ = f.Close()
		if len(refs) >= 12 {
			break
		}
	}
	return refs
}

// Remove executes the Windows official uninstaller from Registry and then cleans selected residual files.
func Remove(ctx context.Context, home string, app AppInfo, permanent bool, trashFn func(string) error) Result {
	var res Result
	if app.Protected {
		res.Issues = append(res.Issues, app.Name+" · 受系统保护，禁止卸载")
		return res
	}
	if app.Running {
		res.Issues = append(res.Issues, app.Name+" · 应用正在运行，请先退出后再卸载")
		return res
	}
	protected, _ := whitelist.Load(home)

	// 1. Run official registered uninstaller (prefer QuietUninstallString only when available & safe, else standard UninstallString)
	meta, hasMeta := getWinMeta(app.Path)
	rawCmd := ""
	if hasMeta {
		if meta.UninstallString != "" {
			rawCmd = meta.UninstallString
		} else {
			rawCmd = meta.QuietUninstallString
		}
	}

	if rawCmd != "" {
		exe, args := ParseWindowsUninstallCommand(rawCmd)
		if exe == "" {
			res.Issues = append(res.Issues, app.Name+" · 无法解析卸载命令："+rawCmd)
			return res
		}
		var runErr error
		if meta.IsHKLM && !priv.IsElevated() {
			psArgs := make([]string, len(args))
			for i, a := range args {
				psArgs[i] = priv.ShellQuote(a)
			}
			var ps string
			if len(psArgs) > 0 {
				ps = fmt.Sprintf("$p = Start-Process -FilePath %s -ArgumentList @(%s) -PassThru -Wait; exit $p.ExitCode",
					priv.ShellQuote(exe), strings.Join(psArgs, ","))
			} else {
				ps = fmt.Sprintf("$p = Start-Process -FilePath %s -PassThru -Wait; exit $p.ExitCode", priv.ShellQuote(exe))
			}
			_, runErr = priv.RunAdminScript(ctx, ps)
		} else {
			cmd := exec.CommandContext(ctx, exe, args...)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: false}
			runErr = cmd.Run()
		}
		if runErr != nil {
			res.Issues = append(res.Issues, app.Name+" · 官方卸载程序返回异常："+runErr.Error())
			return res
		}
		res.Removed++
		res.Bytes += app.Bytes
	} else {
		res.Issues = append(res.Issues, app.Name+" · 未找到注册表卸载命令")
		return res
	}

	// 2. Clean selected residual files after official uninstaller completes.
	type target struct {
		path  string
		bytes int64
	}
	var targets []target
	for _, rf := range app.Related {
		if !rf.Selected || rf.Shared {
			continue
		}
		if protected != nil && protected.Contains(rf.Path) {
			res.Issues = append(res.Issues, rf.Path+" · 已受保护名单保护，已跳过")
			continue
		}
		targets = append(targets, target{path: rf.Path, bytes: rf.Bytes})
	}

	var needAdmin []target
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		if _, err := os.Lstat(t.path); errors.Is(err, fs.ErrNotExist) {
			// Already cleaned by official uninstaller!
			res.Removed++
			res.Bytes += t.bytes
			continue
		}
		if err := priv.TrashOrRemove(t.path, permanent, trashFn); err != nil {
			if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EACCES) {
				needAdmin = append(needAdmin, t)
				continue
			}
			res.Issues = append(res.Issues, t.path+" · "+err.Error())
			continue
		}
		res.Removed++
		res.Bytes += t.bytes
	}

	if len(needAdmin) > 0 && ctx.Err() == nil {
		paths := make([]string, len(needAdmin))
		for i, t := range needAdmin {
			paths[i] = t.path
		}
		if err := priv.RemovePathsAdmin(ctx, paths); err != nil {
			res.Issues = append(res.Issues, "管理员清理残留失败 · "+err.Error())
		} else {
			for _, t := range needAdmin {
				res.Removed++
				res.Bytes += t.bytes
			}
		}
	}

	return res
}
