//go:build windows

package optimizer

import (
	"clearspace/internal/priv"
	"clearspace/internal/units"
	"clearspace/internal/whitelist"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

// TaskMeta exposes static task IDs & names for the Optimize Whitelist visual editor.
type TaskMeta struct {
	ID   string
	Name string
}

// Task describes a bounded Windows maintenance task.
type Task struct {
	ID          string
	Group       string
	Name        string
	Summary     string
	NeedsAdmin  bool
	Selected    bool
	Whitelisted bool
	CanRun      bool
	Status      string // "就绪", "建议执行", "已跳过", "已排除", "已完成", "失败"
	Note        string
	Extra       []string
}

type RunResult struct {
	Applied int
	Skipped int
	Failed  int
	Issues  []string
	Tasks   []Task
}

var AllTaskMetas = []TaskMeta{
	{ID: "dns_flush", Name: "刷新 DNS 解析缓存"},
	{ID: "icon_cache", Name: "重建资源管理器图标与缩略图缓存"},
	{ID: "recent_items", Name: "清理过期最近使用项目快捷方式"},
	{ID: "broken_startup", Name: "清理失效用户自启动项"},
	{ID: "windows_update_cache", Name: "清理 Windows Update 下载缓存"},
	{ID: "delivery_opt", Name: "清理传递优化（P2P 更新）缓存"},
	{ID: "font_cache", Name: "重建 Windows 系统字体缓存"},
	{ID: "winsock_arp", Name: "清理 ARP 与 NetBIOS 网络缓存"},
	{ID: "sqlite_vacuum", Name: "优化浏览器 SQLite 数据库"},
	{ID: "disk_verify", Name: "只读检查系统磁盘健康状态"},
}

func winSysDrive() string {
	if d := os.Getenv("SystemDrive"); d != "" {
		return d
	}
	return "C:"
}

// Diagnose inspects the current Windows host and returns all bounded maintenance tasks with live status.
func Diagnose(ctx context.Context, home string) []Task {
	wl, _ := whitelist.LoadOptimizeWhitelist(home)
	wlSet := make(map[string]bool, len(wl))
	for _, w := range wl {
		wlSet[w] = true
	}
	running := priv.RunningProcessesCtx(ctx)
	sysDrive := winSysDrive()

	var tasks []Task

	// 1. DNS cache refresh (auto-skip when active VPN tunnel detected)
	vpnActive := hasActiveWindowsVPN()
	dnsTask := Task{
		ID:      "dns_flush",
		Group:   "网络缓存",
		Name:    "刷新 DNS 解析缓存",
		Summary: "执行 ipconfig /flushdns 清空系统 DNS 解析器缓存，解决域名解析滞后",
	}
	if vpnActive {
		dnsTask.CanRun = false
		dnsTask.Status = "已跳过"
		dnsTask.Note = "检测到活跃 VPN 虚拟网卡，已自动跳过 DNS 刷新以防断流"
	} else {
		dnsTask.CanRun = true
		dnsTask.Selected = true
		dnsTask.Status = "就绪"
	}
	tasks = append(tasks, dnsTask)

	// 2. Explorer icon & thumbnail cache
	iconFiles, iconBytes := findExplorerCacheFiles(home)
	iconTask := Task{
		ID:      "icon_cache",
		Group:   "资源管理器",
		Name:    "重建资源管理器图标与缩略图缓存",
		Summary: "清理 %LOCALAPPDATA%\\Microsoft\\Windows\\Explorer 中损坏或臃肿的图标/缩略图数据库",
		Extra:   iconFiles,
	}
	if len(iconFiles) == 0 {
		iconTask.CanRun = false
		iconTask.Status = "已跳过"
		iconTask.Note = "图标与缩略图缓存为空"
	} else {
		iconTask.CanRun = true
		iconTask.Selected = true
		iconTask.Status = "建议执行"
		iconTask.Note = fmt.Sprintf("检测到 %d 个缓存库，共 %s", len(iconFiles), units.BytesSI(iconBytes))
	}
	tasks = append(tasks, iconTask)

	// 3. Stale Recent Items (> 7 days)
	staleRecent := findStaleRecentItems(home)
	recentTask := Task{
		ID:      "recent_items",
		Group:   "资源管理器",
		Name:    "清理过期最近使用项目快捷方式",
		Summary: "移除超过 7 天未更新的 Recent 快捷方式记录，减少资源管理器卡顿",
		Extra:   staleRecent,
	}
	if len(staleRecent) == 0 {
		recentTask.CanRun = false
		recentTask.Status = "已跳过"
		recentTask.Note = "最近使用记录整洁，无超过 7 天的过期项"
	} else {
		recentTask.CanRun = true
		recentTask.Selected = true
		recentTask.Status = "建议执行"
		recentTask.Note = fmt.Sprintf("发现 %d 个过期快捷方式", len(staleRecent))
	}
	tasks = append(tasks, recentTask)

	// 4. Broken HKCU Run startup entries (conservative: unselected by default)
	brokenRuns := findBrokenRunEntries()
	runTask := Task{
		ID:      "broken_startup",
		Group:   "配置与启动项",
		Name:    "清理失效用户自启动项",
		Summary: "审计 HKCU\\...\\Run 中指向已不存在可执行文件的失效启动项",
		Extra:   brokenRuns,
	}
	if len(brokenRuns) == 0 {
		runTask.CanRun = false
		runTask.Status = "已跳过"
		runTask.Note = "当前用户自启动项均有效"
	} else {
		runTask.CanRun = true
		runTask.Selected = false
		runTask.Status = "建议执行"
		runTask.Note = fmt.Sprintf("发现 %d 个目标程序已不存在的启动项", len(brokenRuns))
	}
	tasks = append(tasks, runTask)

	// 5. Windows Update download cache (Admin)
	wuDir := sysDrive + `\Windows\SoftwareDistribution\Download`
	wuBytes, wuCount := priv.FastDirUsage(ctx, wuDir)
	wuTask := Task{
		ID:         "windows_update_cache",
		Group:      "系统服务",
		Name:       "清理 Windows Update 下载缓存",
		Summary:    "暂停更新服务后清空 SoftwareDistribution\\Download 历史安装包并恢复服务",
		NeedsAdmin: true,
	}
	if wuBytes <= 0 || wuCount == 0 {
		wuTask.CanRun = false
		wuTask.Status = "已跳过"
		wuTask.Note = "Windows Update 下载缓存已整洁"
	} else {
		wuTask.CanRun = true
		wuTask.Selected = false
		wuTask.Status = "建议执行"
		wuTask.Note = fmt.Sprintf("可释放约 %s（%d 个文件）", units.BytesSI(wuBytes), wuCount)
	}
	tasks = append(tasks, wuTask)

	// 6. Delivery Optimization P2P cache (Admin)
	doDir := sysDrive + `\Windows\SoftwareDistribution\DeliveryOptimization\Cache`
	doBytes, doCount := priv.FastDirUsage(ctx, doDir)
	doTask := Task{
		ID:         "delivery_opt",
		Group:      "系统服务",
		Name:       "清理传递优化（P2P 更新）缓存",
		Summary:    "清理 Windows 传递优化服务缓存的旧更新分发切片",
		NeedsAdmin: true,
	}
	if doBytes <= 0 || doCount == 0 {
		doTask.CanRun = false
		doTask.Status = "已跳过"
		doTask.Note = "传递优化缓存为空"
	} else {
		doTask.CanRun = true
		doTask.Selected = false
		doTask.Status = "建议执行"
		doTask.Note = fmt.Sprintf("可释放约 %s（%d 个文件）", units.BytesSI(doBytes), doCount)
	}
	tasks = append(tasks, doTask)

	// 7. Font cache rebuild & ARP/NetBIOS flush (Admin, on-demand)
	tasks = append(tasks,
		Task{
			ID:         "font_cache",
			Group:      "系统服务",
			Name:       "重建 Windows 系统字体缓存",
			Summary:    "重启 FontCache 服务并清理损坏的系统字体缓存（*.dat）",
			NeedsAdmin: true,
			CanRun:     true,
			Selected:   false,
			Status:     "就绪",
		},
		Task{
			ID:         "winsock_arp",
			Group:      "网络缓存",
			Name:       "清理 ARP 与 NetBIOS 网络缓存",
			Summary:    "执行 arp -d * 与 nbtstat -R 重置局域网地址解析缓存（无需重启）",
			NeedsAdmin: true,
			CanRun:     true,
			Selected:   false,
			Status:     "就绪",
		},
	)

	// 8. Browser SQLite VACUUM (auto-skip running browsers)
	sqliteBin, hasSQLite := findSQLiteCLI()
	var busyBrowsers []string
	var eligibleDBs []string
	browserDBs := []struct {
		label string
		procs []string
		paths []string
	}{
		{"Chrome", []string{"chrome.exe"}, []string{
			filepath.Join(home, `AppData\Local\Google\Chrome\User Data\Default\History`),
			filepath.Join(home, `AppData\Local\Google\Chrome\User Data\Default\Web Data`),
		}},
		{"Edge", []string{"msedge.exe"}, []string{
			filepath.Join(home, `AppData\Local\Microsoft\Edge\User Data\Default\History`),
			filepath.Join(home, `AppData\Local\Microsoft\Edge\User Data\Default\Web Data`),
		}},
		{"Brave", []string{"brave.exe"}, []string{
			filepath.Join(home, `AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\History`),
		}},
	}
	for _, b := range browserDBs {
		if priv.AnyProcessRunning(running, b.procs...) {
			busyBrowsers = append(busyBrowsers, b.label)
			continue
		}
		for _, p := range b.paths {
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				eligibleDBs = append(eligibleDBs, p)
			}
		}
	}
	dbTask := Task{
		ID:      "sqlite_vacuum",
		Group:   "数据库与存储",
		Name:    "优化浏览器 SQLite 数据库",
		Summary: "对已关闭的 Chrome / Edge / Brave 历史数据库执行 VACUUM 碎片整理",
		Extra:   eligibleDBs,
	}
	if !hasSQLite {
		dbTask.CanRun = false
		dbTask.Status = "已跳过"
		dbTask.Note = "未检测到 sqlite3 命令行工具（可通过 winget install SQLite.SQLite 安装后启用）"
	} else if len(eligibleDBs) == 0 {
		dbTask.CanRun = false
		dbTask.Status = "已跳过"
		if len(busyBrowsers) > 0 {
			dbTask.Note = fmt.Sprintf("%s 正在运行，已自动跳过防锁库", strings.Join(busyBrowsers, " / "))
		} else {
			dbTask.Note = "未发现可优化的浏览器数据库"
		}
	} else {
		_ = sqliteBin
		dbTask.CanRun = true
		dbTask.Selected = true
		dbTask.Status = "建议执行"
		note := fmt.Sprintf("可优化 %d 个数据库", len(eligibleDBs))
		if len(busyBrowsers) > 0 {
			note += fmt.Sprintf("（已跳过运行中：%s）", strings.Join(busyBrowsers, "、"))
		}
		dbTask.Note = note
	}
	tasks = append(tasks, dbTask)

	// 9. Read-only Physical Disk / Volume Health Check
	tasks = append(tasks, Task{
		ID:       "disk_verify",
		Group:    "数据库与存储",
		Name:     "只读检查系统磁盘健康状态",
		Summary:  "通过 Windows 存储接口只读查询物理磁盘健康状态与运行状态（无破坏性）",
		CanRun:   true,
		Selected: false,
		Status:   "就绪",
	})

	for i := range tasks {
		if wlSet[tasks[i].ID] {
			tasks[i].Whitelisted = true
			tasks[i].Selected = false
			tasks[i].CanRun = false
			tasks[i].Status = "已排除"
			tasks[i].Note = "已在 ~/.config/mole/optimize_whitelist 中排除"
		}
	}
	return tasks
}

// Run executes all selected Windows maintenance tasks, batching admin tasks into a single UAC prompt.
func Run(ctx context.Context, home string, tasks []Task, progress func(int, string)) RunResult {
	res := RunResult{Tasks: slices.Clone(tasks)}
	var adminIdx []int
	var adminCmds []string

	for i := range res.Tasks {
		t := &res.Tasks[i]
		if ctx.Err() != nil {
			break
		}
		if !t.Selected || !t.CanRun {
			res.Skipped++
			continue
		}
		if progress != nil {
			progress(i, t.Name)
		}

		if t.NeedsAdmin {
			cmd := adminScriptFor(t)
			if cmd != "" {
				adminIdx = append(adminIdx, i)
				adminCmds = append(adminCmds, cmd)
			}
			continue
		}

		if err := runUserTask(ctx, home, t); err != nil {
			t.Status = "失败"
			t.Note = err.Error()
			res.Failed++
			res.Issues = append(res.Issues, t.Name+" · "+err.Error())
		} else {
			t.Status = "已完成"
			t.Selected = false
			res.Applied++
		}
	}

	if len(adminCmds) > 0 && ctx.Err() == nil {
		if progress != nil {
			progress(adminIdx[0], "等待 UAC 管理员授权执行系统维护…")
		}
		script := strings.Join(adminCmds, "\r\n")
		if _, err := priv.RunAdminScript(ctx, script); err != nil {
			for _, idx := range adminIdx {
				res.Tasks[idx].Status = "失败"
				res.Tasks[idx].Note = err.Error()
				res.Failed++
			}
			res.Issues = append(res.Issues, "系统维护 UAC 提权执行失败 · "+err.Error())
		} else {
			for _, idx := range adminIdx {
				res.Tasks[idx].Status = "已完成"
				res.Tasks[idx].Selected = false
				res.Tasks[idx].Note = "已完成系统维护"
				res.Applied++
			}
		}
	}
	return res
}

func runUserTask(ctx context.Context, home string, t *Task) error {
	switch t.ID {
	case "dns_flush":
		cmd := exec.CommandContext(ctx, "ipconfig.exe", "/flushdns")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("DNS 刷新失败：%s", strings.TrimSpace(string(out)))
		}
		t.Note = "已刷新 Windows DNS 解析缓存"
		return nil

	case "icon_cache":
		removed := 0
		for _, p := range t.Extra {
			if err := priv.SafeRemove(p); err == nil {
				removed++
			}
		}
		t.Note = fmt.Sprintf("已清理 %d/%d 个图标与缩略图缓存（被占用项将在注销/重启后自动重建）", removed, len(t.Extra))
		return nil

	case "recent_items":
		removed := 0
		for _, p := range t.Extra {
			if err := priv.SafeRemove(p); err == nil {
				removed++
			}
		}
		t.Note = fmt.Sprintf("已清理 %d 个过期最近项目快捷方式", removed)
		return nil

	case "broken_startup":
		k, err := registry.OpenKey(registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		removed := 0
		for _, name := range t.Extra {
			if err := k.DeleteValue(name); err == nil {
				removed++
			}
		}
		t.Note = fmt.Sprintf("已移除 %d 个失效用户自启动项", removed)
		return nil

	case "sqlite_vacuum":
		sqliteBin, ok := findSQLiteCLI()
		if !ok {
			return fmt.Errorf("未找到 sqlite3 命令")
		}
		done := 0
		for _, db := range t.Extra {
			cmd := exec.CommandContext(ctx, sqliteBin, db, "VACUUM;")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Run(); err == nil {
				done++
			}
		}
		t.Note = fmt.Sprintf("已优化 %d/%d 个 SQLite 数据库", done, len(t.Extra))
		return nil

	case "disk_verify":
		ps := `Get-PhysicalDisk | ForEach-Object { "$($_.FriendlyName): $($_.HealthStatus) ($($_.OperationalStatus))" }`
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("磁盘健康检查失败：%s", strings.TrimSpace(string(out)))
		}
		summary := strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", " · ")
		if summary == "" {
			summary = "磁盘状态正常"
		}
		t.Note = summary
		return nil
	}
	return nil
}

func adminScriptFor(t *Task) string {
	sysDrive := winSysDrive()
	switch t.ID {
	case "windows_update_cache":
		dir := sysDrive + `\Windows\SoftwareDistribution\Download\*`
		return fmt.Sprintf(
			"Stop-Service -Name wuauserv -Force -ErrorAction SilentlyContinue; "+
				"Remove-Item -Path %s -Recurse -Force -ErrorAction SilentlyContinue; "+
				"Start-Service -Name wuauserv -ErrorAction SilentlyContinue",
			priv.ShellQuote(dir),
		)
	case "delivery_opt":
		dir := sysDrive + `\Windows\SoftwareDistribution\DeliveryOptimization\Cache\*`
		return fmt.Sprintf(
			"Stop-Service -Name DoSvc -Force -ErrorAction SilentlyContinue; "+
				"Remove-Item -Path %s -Recurse -Force -ErrorAction SilentlyContinue; "+
				"Start-Service -Name DoSvc -ErrorAction SilentlyContinue",
			priv.ShellQuote(dir),
		)
	case "font_cache":
		dir := sysDrive + `\Windows\ServiceProfiles\LocalService\AppData\Local\FontCache\*.dat`
		return fmt.Sprintf(
			"Stop-Service -Name FontCache -Force -ErrorAction SilentlyContinue; "+
				"Remove-Item -Path %s -Force -ErrorAction SilentlyContinue; "+
				"Start-Service -Name FontCache -ErrorAction SilentlyContinue",
			priv.ShellQuote(dir),
		)
	case "winsock_arp":
		return "arp -d * 2>$null; nbtstat -R 2>$null"
	}
	return ""
}

func hasActiveWindowsVPN() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	var names []string
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		names = append(names, ifc.Name)
	}
	return ParseWindowsVPNAdapters(names)
}

func findExplorerCacheFiles(home string) ([]string, int64) {
	dir := filepath.Join(home, "AppData", "Local", "Microsoft", "Windows", "Explorer")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0
	}
	var files []string
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		if (strings.HasPrefix(low, "iconcache_") || strings.HasPrefix(low, "thumbcache_")) && strings.HasSuffix(low, ".db") {
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				files = append(files, filepath.Join(dir, e.Name()))
				total += priv.OnDiskAt(filepath.Join(dir, e.Name()), info)
			}
		}
	}
	return files, total
}

func findStaleRecentItems(home string) []string {
	dir := filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "Recent")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".lnk") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func findBrokenRunEntries() []string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return nil
	}
	var broken []string
	for _, name := range names {
		val, _, err := k.GetStringValue(name)
		if err != nil {
			continue
		}
		exe := ExtractWindowsRunExecutable(val)
		if exe == "" || !filepath.IsAbs(exe) {
			continue
		}
		if _, err := os.Stat(exe); os.IsNotExist(err) {
			broken = append(broken, name)
		}
	}
	return broken
}

func findSQLiteCLI() (string, bool) {
	if p, err := exec.LookPath("sqlite3.exe"); err == nil {
		return p, true
	}
	if p, err := exec.LookPath("sqlite3"); err == nil {
		return p, true
	}
	return "", false
}

// ParseActiveVPN and ParseDetachableDMGs kept for cross-platform API parity.
func ParseActiveVPN(output string) bool {
	return ParseWindowsVPNAdapters(strings.Split(output, "\n"))
}

func ParseDetachableDMGs(output string, excluded map[string]bool) []string {
	return nil
}
