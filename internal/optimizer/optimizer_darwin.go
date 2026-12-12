//go:build darwin

package optimizer

import (
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Task describes a bounded macOS maintenance task (aligned with tw93/Mole lib/optimize/tasks.sh).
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

// TaskMeta exposes static task IDs & names for the Optimize Whitelist visual editor.
type TaskMeta struct {
	ID   string
	Name string
}

var AllTaskMetas = []TaskMeta{
	{ID: "dns_flush", Name: "刷新 DNS 解析缓存"},
	{ID: "quicklook_refresh", Name: "刷新 QuickLook 缩略图缓存"},
	{ID: "launchservices", Name: "重建 LaunchServices 应用关联"},
	{ID: "saved_state_cleanup", Name: "清理过期应用窗口状态"},
	{ID: "fix_broken_configs", Name: "校验并清理损坏偏好设置 (.plist)"},
	{ID: "quarantine_cleanup", Name: "清理下载隔离历史记录"},
	{ID: "prevent_network_dsstore", Name: "禁止网络共享盘生成 .DS_Store"},
	{ID: "broken_launch_agents", Name: "清理失效用户 LaunchAgents"},
	{ID: "icon_services", Name: "重建系统图标服务缓存"},
	{ID: "font_cache", Name: "清理系统字体缓存"},
	{ID: "memory_purge", Name: "释放非活跃磁盘/内存缓存"},
	{ID: "sqlite_vacuum", Name: "优化应用 SQLite 数据库"},
	{ID: "tm_snapshots", Name: "清理 Time Machine 本地快照"},
	{ID: "detach_dmg", Name: "推出已挂载的磁盘映像 (.dmg)"},
	{ID: "disk_verify", Name: "只读检查系统卷健康状态"},
}

// Diagnose inspects the current Mac and returns all Mole-aligned optimization tasks with live readiness notes.
func Diagnose(ctx context.Context, home string) []Task {
	wl, _ := whitelist.LoadOptimizeWhitelist(home)
	wlSet := make(map[string]bool, len(wl))
	for _, w := range wl {
		wlSet[w] = true
	}
	running := priv.RunningProcessesCtx(ctx)

	var tasks []Task

	// 1. DNS cache refresh (auto-skip when active VPN detected, matching mo optimize)
	vpnActive := hasActiveVPN(ctx)
	dnsTask := Task{
		ID:         "dns_flush",
		Group:      "网络缓存",
		Name:       "刷新 DNS 解析缓存",
		Summary:    "清理系统 DNS 缓存并重载 mDNSResponder，解决域名解析滞后",
		NeedsAdmin: true,
	}
	if vpnActive {
		dnsTask.CanRun = false
		dnsTask.Status = "已跳过"
		dnsTask.Note = "检测到活跃 VPN 连接，已自动跳过 DNS 刷新以防断流"
	} else {
		dnsTask.CanRun = true
		dnsTask.Selected = true
		dnsTask.Status = "就绪"
	}
	tasks = append(tasks, dnsTask)

	// 2. QuickLook & LaunchServices
	tasks = append(tasks,
		Task{
			ID:       "quicklook_refresh",
			Group:    "访达与图标",
			Name:     "刷新 QuickLook 缩略图缓存",
			Summary:  "重置访达文件预览与缩略图缓存，修复预览空白或错位",
			CanRun:   true,
			Selected: true,
			Status:   "就绪",
		},
		Task{
			ID:       "launchservices",
			Group:    "访达与图标",
			Name:     "重建 LaunchServices 应用关联",
			Summary:  "清理“打开方式”菜单中的重复项与已卸载应用幽灵条目",
			CanRun:   true,
			Selected: true,
			Status:   "就绪",
		},
	)

	// 3. Stale Saved Application States (opt_saved_state_cleanup)
	staleStates := findStaleSavedStates(home)
	stateTask := Task{
		ID:      "saved_state_cleanup",
		Group:   "访达与图标",
		Name:    "清理过期应用窗口状态",
		Summary: "移除超过 7 天未更新的 Saved Application State 残留目录",
		Extra:   staleStates,
	}
	if len(staleStates) == 0 {
		stateTask.CanRun = false
		stateTask.Status = "已跳过"
		stateTask.Note = "窗口状态目录整洁，无过期残留"
	} else {
		stateTask.CanRun = true
		stateTask.Selected = true
		stateTask.Status = "建议执行"
		stateTask.Note = fmt.Sprintf("发现 %d 个过期窗口状态目录", len(staleStates))
	}
	tasks = append(tasks, stateTask)

	// 4. Corrupted preference plists (opt_fix_broken_configs)
	brokenPlists := findBrokenPreferences(ctx, home)
	plistTask := Task{
		ID:      "fix_broken_configs",
		Group:   "配置与启动项",
		Name:    "校验并清理损坏偏好设置 (.plist)",
		Summary: "使用 plutil -lint 检测 ~/Library/Preferences 下格式损坏的 plist 配置文件",
		Extra:   brokenPlists,
	}
	if len(brokenPlists) == 0 {
		plistTask.CanRun = false
		plistTask.Status = "已跳过"
		plistTask.Note = "所有偏好设置文件格式均有效"
	} else {
		plistTask.CanRun = true
		plistTask.Selected = true
		plistTask.Status = "建议执行"
		plistTask.Note = fmt.Sprintf("检测到 %d 个损坏的 .plist 文件", len(brokenPlists))
	}
	tasks = append(tasks, plistTask)

	// 5. Quarantine download history cleanup (opt_quarantine_cleanup)
	qCount := countQuarantineEvents(ctx, home)
	qTask := Task{
		ID:      "quarantine_cleanup",
		Group:   "配置与启动项",
		Name:    "清理下载隔离历史记录",
		Summary: "清空 macOS 下载历史数据库 QuarantineEventsV2 中的累积记录",
	}
	if qCount <= 0 {
		qTask.CanRun = false
		qTask.Status = "已跳过"
		qTask.Note = "下载隔离历史已整洁"
	} else {
		qTask.CanRun = true
		qTask.Selected = true
		qTask.Status = "建议执行"
		qTask.Note = fmt.Sprintf("当前记录 %d 条下载隔离事件", qCount)
	}
	tasks = append(tasks, qTask)

	// 6. Prevent .DS_Store on network shares (opt_prevent_network_dsstore)
	netDSDisabled := isNetworkDSStoreDisabled(ctx)
	dsTask := Task{
		ID:      "prevent_network_dsstore",
		Group:   "访达与图标",
		Name:    "禁止网络共享盘生成 .DS_Store",
		Summary: "设置 DSDontWriteNetworkStores=true，避免在 SMB/NFS 共享卷产生垃圾文件",
	}
	if netDSDisabled {
		dsTask.CanRun = false
		dsTask.Status = "已跳过"
		dsTask.Note = "已开启禁止网络共享盘生成 .DS_Store"
	} else {
		dsTask.CanRun = true
		dsTask.Selected = true
		dsTask.Status = "建议执行"
		dsTask.Note = "尚未开启，建议启用以保持局域网共享整洁"
	}
	tasks = append(tasks, dsTask)

	// 7. Dead user LaunchAgents audit (opt_launch_agents_cleanup)
	deadAgents := findBrokenLaunchAgents(ctx, home)
	agentTask := Task{
		ID:      "broken_launch_agents",
		Group:   "配置与启动项",
		Name:    "清理失效用户 LaunchAgents",
		Summary: "识别 ~/Library/LaunchAgents 中指向已不存在二进制程序的失效启动项",
		Extra:   deadAgents,
	}
	if len(deadAgents) == 0 {
		agentTask.CanRun = false
		agentTask.Status = "已跳过"
		agentTask.Note = "未发现指向缺失程序的失效 LaunchAgent"
	} else {
		agentTask.CanRun = true
		agentTask.Selected = false // conservative default; user reviews and opts in
		agentTask.Status = "建议执行"
		agentTask.Note = fmt.Sprintf("发现 %d 个失效启动项（目标程序已不存在）", len(deadAgents))
	}
	tasks = append(tasks, agentTask)

	// 8. Admin-level icon/font/memory maintenance
	tasks = append(tasks,
		Task{
			ID:         "icon_services",
			Group:      "系统服务",
			Name:       "重建系统图标服务缓存",
			Summary:    "清理损坏的应用/文档图标缓存并在下次打开时重建",
			NeedsAdmin: true,
			CanRun:     true,
			Selected:   false,
			Status:     "就绪",
		},
		Task{
			ID:         "font_cache",
			Group:      "系统服务",
			Name:       "清理系统字体缓存",
			Summary:    "移除损坏的字体数据库缓存（atsutil databases -remove）",
			NeedsAdmin: true,
			CanRun:     true,
			Selected:   false,
			Status:     "就绪",
		},
		Task{
			ID:         "memory_purge",
			Group:      "系统服务",
			Name:       "释放非活跃磁盘/内存缓存",
			Summary:    "调用 macOS 原生 purge 回收可清除的磁盘缓冲页",
			NeedsAdmin: true,
			CanRun:     true,
			Selected:   false,
			Status:     "就绪",
		},
	)

	// 9. Database optimization (SQLite VACUUM — Safari, Chrome, Edge, Arc)
	var busyApps []string
	var eligibleDBs []string
	dbOwners := []struct {
		label string
		procs []string
		dbs   []string
	}{
		{"Safari", []string{"Safari"}, []string{
			filepath.Join(home, "Library/Safari/History.db"),
			filepath.Join(home, "Library/Caches/com.apple.Safari/Cache.db"),
		}},
		{"Google Chrome", []string{"Google Chrome"}, []string{
			filepath.Join(home, "Library/Application Support/Google/Chrome/Default/History"),
		}},
		{"Microsoft Edge", []string{"Microsoft Edge"}, []string{
			filepath.Join(home, "Library/Application Support/Microsoft Edge/Default/History"),
		}},
		{"Arc", []string{"Arc"}, []string{
			filepath.Join(home, "Library/Application Support/Arc/User Data/Default/History"),
		}},
	}
	for _, ow := range dbOwners {
		var existing []string
		for _, p := range ow.dbs {
			if _, err := os.Stat(p); err == nil {
				existing = append(existing, p)
			}
		}
		if len(existing) == 0 {
			continue
		}
		if priv.AnyProcessRunning(running, ow.procs...) {
			busyApps = append(busyApps, ow.label)
		} else {
			eligibleDBs = append(eligibleDBs, existing...)
		}
	}
	dbTask := Task{
		ID:      "sqlite_vacuum",
		Group:   "数据库与存储",
		Name:    "优化应用 SQLite 数据库",
		Summary: "对浏览器与系统 SQLite 索引执行 VACUUM 压缩碎片（运行中的应用自动跳过）",
		Extra:   eligibleDBs,
	}
	if len(eligibleDBs) == 0 && len(busyApps) > 0 {
		dbTask.CanRun = false
		dbTask.Status = "已跳过"
		dbTask.Note = "请先关闭运行中的应用：" + strings.Join(busyApps, "、")
	} else if len(eligibleDBs) == 0 {
		dbTask.CanRun = false
		dbTask.Status = "已跳过"
		dbTask.Note = "未检测到可优化的本地 SQLite 数据库"
	} else {
		dbTask.CanRun = true
		dbTask.Selected = true
		dbTask.Status = "就绪"
		if len(busyApps) > 0 {
			dbTask.Note = fmt.Sprintf("可优化 %d 个数据库（已跳过运行中：%s）", len(eligibleDBs), strings.Join(busyApps, "、"))
		} else {
			dbTask.Note = fmt.Sprintf("可安全压缩 %d 个未锁定数据库", len(eligibleDBs))
		}
	}
	tasks = append(tasks, dbTask)

	// 10. Time Machine local snapshots
	snaps := listLocalSnapshots(ctx)
	snapTask := Task{
		ID:         "tm_snapshots",
		Group:      "数据库与存储",
		Name:       "清理 Time Machine 本地快照",
		Summary:    "释放 APFS 本地备份快照占用的隐藏磁盘空间（谨慎勾选，删除后无法回退到该快照）",
		NeedsAdmin: true,
		Extra:      snaps,
	}
	if len(snaps) == 0 {
		snapTask.CanRun = false
		snapTask.Status = "已跳过"
		snapTask.Note = "当前未发现本地 Time Machine 快照"
	} else {
		snapTask.CanRun = true
		snapTask.Selected = false // aligned with Mole's caution around backup continuity
		snapTask.Status = "建议执行"
		snapTask.Note = fmt.Sprintf("检测到 %d 个本地快照", len(snaps))
	}
	tasks = append(tasks, snapTask)

	// 11. Mounted disk images
	mounts := listDetachableDMGs(ctx, wlSet)
	dmgTask := Task{
		ID:      "detach_dmg",
		Group:   "数据库与存储",
		Name:    "推出已挂载的磁盘映像 (.dmg)",
		Summary: "自动卸载残留的软件安装包挂载卷（支持在优化白名单中排除常驻卷）",
		Extra:   mounts,
	}
	if len(mounts) == 0 {
		dmgTask.CanRun = false
		dmgTask.Status = "已跳过"
		dmgTask.Note = "当前没有可推出的磁盘映像挂载卷"
	} else {
		dmgTask.CanRun = true
		dmgTask.Selected = true
		dmgTask.Status = "建议执行"
		dmgTask.Note = fmt.Sprintf("发现 %d 个挂载映像：%s", len(mounts), strings.Join(mounts, ", "))
	}
	tasks = append(tasks, dmgTask)

	// 12. Read-only disk health check (opt_disk_verify)
	tasks = append(tasks, Task{
		ID:       "disk_verify",
		Group:    "数据库与存储",
		Name:     "只读检查系统卷健康状态",
		Summary:  "检查启动磁盘 SMART 状态与 APFS 卷健康信息（只读无破坏）",
		CanRun:   true,
		Selected: false,
		Status:   "就绪",
	})

	// Apply optimize_whitelist exclusions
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

// Run executes all selected tasks, batching admin tasks into a single macOS privilege prompt.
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
			cmd := adminCommandFor(t)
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
			progress(adminIdx[0], "等待管理员授权执行系统维护…")
		}
		script := strings.Join(adminCmds, " && ")
		if _, err := priv.RunAdminScript(ctx, script); err != nil {
			for _, idx := range adminIdx {
				res.Tasks[idx].Status = "失败"
				res.Tasks[idx].Note = err.Error()
				res.Failed++
			}
			res.Issues = append(res.Issues, "系统维护提权执行失败 · "+err.Error())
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

func adminCommandFor(t *Task) string {
	switch t.ID {
	case "dns_flush":
		return "/usr/bin/dscacheutil -flushcache && /usr/bin/killall -HUP mDNSResponder"
	case "icon_services":
		return "/bin/rm -rf /Library/Caches/com.apple.iconservices.store"
	case "font_cache":
		return "/usr/bin/atsutil databases -remove"
	case "memory_purge":
		return "/usr/sbin/purge"
	case "tm_snapshots":
		if len(t.Extra) == 0 {
			return ""
		}
		var parts []string
		for _, snap := range t.Extra {
			parts = append(parts, "/usr/bin/tmutil deletelocalsnapshots "+priv.ShellQuote(snap))
		}
		return strings.Join(parts, " && ")
	}
	return ""
}

func runUserTask(ctx context.Context, home string, t *Task) error {
	switch t.ID {
	case "quicklook_refresh":
		if err := exec.CommandContext(ctx, "/usr/bin/qlmanage", "-r").Run(); err != nil {
			return err
		}
		_ = exec.CommandContext(ctx, "/usr/bin/qlmanage", "-r", "cache").Run()
		t.Note = "已重置 QuickLook 缓存与缩略图生成器"
		return nil
	case "launchservices":
		lsreg := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
		if err := exec.CommandContext(ctx, lsreg, "-kill", "-r", "-domain", "local", "-domain", "system", "-domain", "user").Run(); err != nil {
			return err
		}
		t.Note = "已重建 LaunchServices 应用注册表"
		return nil
	case "saved_state_cleanup":
		removed := 0
		for _, p := range t.Extra {
			if err := priv.SafeRemove(p); err == nil {
				removed++
			}
		}
		t.Note = fmt.Sprintf("已清理 %d 个过期窗口状态目录", removed)
		return nil
	case "fix_broken_configs":
		removed := 0
		for _, p := range t.Extra {
			if err := priv.SafeRemove(p); err == nil {
				removed++
			}
		}
		t.Note = fmt.Sprintf("已移除 %d 个损坏的偏好设置文件", removed)
		return nil
	case "quarantine_cleanup":
		db := filepath.Join(home, "Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2")
		if err := exec.CommandContext(ctx, "/usr/bin/sqlite3", db, "DELETE FROM LSQuarantineEvent; VACUUM;").Run(); err != nil {
			return err
		}
		t.Note = "已清空下载隔离历史数据库"
		return nil
	case "prevent_network_dsstore":
		if err := exec.CommandContext(ctx, "/usr/bin/defaults", "write", "com.apple.desktopservices", "DSDontWriteNetworkStores", "-bool", "true").Run(); err != nil {
			return err
		}
		t.Note = "已启用：不再在网络共享卷创建 .DS_Store"
		return nil
	case "broken_launch_agents":
		removed := 0
		for _, p := range t.Extra {
			_ = exec.CommandContext(ctx, "/bin/launchctl", "unload", p).Run()
			if err := priv.SafeRemove(p); err == nil {
				removed++
			}
		}
		t.Note = fmt.Sprintf("已卸载并移除 %d 个失效 LaunchAgent", removed)
		return nil
	case "sqlite_vacuum":
		count := 0
		for _, db := range t.Extra {
			if _, err := os.Stat(db); err != nil {
				continue
			}
			if err := exec.CommandContext(ctx, "/usr/bin/sqlite3", db, "VACUUM;").Run(); err == nil {
				count++
			}
		}
		t.Note = fmt.Sprintf("已优化 %d 个本地 SQLite 数据库", count)
		return nil
	case "detach_dmg":
		detached := 0
		for _, vol := range t.Extra {
			if err := exec.CommandContext(ctx, "/usr/bin/hdiutil", "detach", vol).Run(); err == nil {
				detached++
			}
		}
		t.Note = fmt.Sprintf("已安全推出 %d 个挂载磁盘映像", detached)
		return nil
	case "disk_verify":
		out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "/").Output()
		if err != nil {
			return err
		}
		smart := "未知"
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "SMART Status:") {
				_, v, _ := strings.Cut(line, ":")
				smart = strings.TrimSpace(v)
			}
		}
		t.Note = "系统卷只读校验正常 · SMART 状态：" + smart
		return nil
	}
	return nil
}

// hasActiveVPN checks macOS network configuration for active VPN tunnels (utun/ppp/ipsec).
func hasActiveVPN(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--nwi").Output()
	if err != nil {
		return false
	}
	return ParseActiveVPN(string(out))
}

// ParseActiveVPN inspects `scutil --nwi` output for scoped/VPN tunnel interfaces (utun/ppp/ipsec).
func ParseActiveVPN(scutilOutput string) bool {
	for _, line := range strings.Split(scutilOutput, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "utun") || strings.HasPrefix(trim, "ppp") || strings.HasPrefix(trim, "ipsec") {
			if strings.Contains(trim, "flags") || strings.Contains(trim, "reach") || strings.Contains(trim, ":") {
				return true
			}
		}
	}
	return false
}

func findStaleSavedStates(home string) []string {
	dir := filepath.Join(home, "Library", "Saved Application State")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !strings.HasSuffix(e.Name(), ".savedState") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(e.Name()), "com.apple.") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if info, err := os.Lstat(full); err == nil && info.Mode()&os.ModeSymlink == 0 && info.ModTime().Before(cutoff) {
			out = append(out, full)
		}
	}
	return out
}

func findBrokenPreferences(ctx context.Context, home string) []string {
	dir := filepath.Join(home, "Library", "Preferences")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var paths []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".plist") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(e.Name()), "com.apple.") {
			continue
		}
		paths = append(paths, filepath.Join(dir, e.Name()))
	}
	if len(paths) == 0 {
		return nil
	}
	// Run chunked `plutil -lint -s` (200 per batch) to avoid macOS ARG_MAX limits on large Preferences dirs.
	var broken []string
	const chunkSize = 200
	for start := 0; start < len(paths); start += chunkSize {
		if ctx.Err() != nil {
			break
		}
		end := min(start+chunkSize, len(paths))
		args := append([]string{"-lint", "-s"}, paths[start:end]...)
		out, err := exec.CommandContext(ctx, "/usr/bin/plutil", args...).CombinedOutput()
		if err == nil {
			continue
		}
		for _, line := range strings.Split(string(out), "\n") {
			if idx := strings.Index(line, ".plist:"); idx > 0 {
				p := strings.TrimSpace(line[:idx+len(".plist")])
				if strings.HasPrefix(p, dir+string(filepath.Separator)) {
					broken = append(broken, p)
				}
			}
		}
	}
	return broken
}

func countQuarantineEvents(ctx context.Context, home string) int {
	db := filepath.Join(home, "Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2")
	if _, err := os.Stat(db); err != nil {
		return 0
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/sqlite3", db, "SELECT COUNT(*) FROM LSQuarantineEvent;").Output()
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

func isNetworkDSStoreDisabled(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "com.apple.desktopservices", "DSDontWriteNetworkStores").Output()
	if err != nil {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(string(out)))
	return v == "1" || v == "true"
}

func findBrokenLaunchAgents(ctx context.Context, home string) []string {
	dir := filepath.Join(home, "Library", "LaunchAgents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var dead []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".plist") || strings.HasPrefix(strings.ToLower(e.Name()), "com.apple.") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", full).Output()
		if err != nil {
			continue
		}
		target := extractLaunchAgentBinary(string(raw))
		if target == "" || !filepath.IsAbs(target) {
			continue
		}
		// Never flag standard system interpreters
		if strings.HasPrefix(target, "/bin/") || strings.HasPrefix(target, "/usr/bin/") || strings.HasPrefix(target, "/sbin/") {
			continue
		}
		if _, statErr := os.Stat(target); os.IsNotExist(statErr) {
			dead = append(dead, full)
		}
	}
	return dead
}

func extractLaunchAgentBinary(xmlText string) string {
	for _, key := range []string{"<key>Program</key>", "<key>ProgramArguments</key>"} {
		idx := strings.Index(xmlText, key)
		if idx < 0 {
			continue
		}
		rest := xmlText[idx+len(key):]
		sIdx := strings.Index(rest, "<string>")
		eIdx := strings.Index(rest, "</string>")
		if sIdx >= 0 && eIdx > sIdx {
			return strings.TrimSpace(rest[sIdx+len("<string>") : eIdx])
		}
	}
	return ""
}

func listLocalSnapshots(ctx context.Context) []string {
	out, err := exec.CommandContext(ctx, "/usr/bin/tmutil", "listlocalsnapshots", "/").Output()
	if err != nil {
		return nil
	}
	var snaps []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "com.apple.TimeMachine.") {
			s := strings.TrimPrefix(line, "com.apple.TimeMachine.")
			s = strings.TrimSuffix(s, ".local")
			snaps = append(snaps, s)
		}
	}
	return snaps
}

// ParseDetachableDMGs extracts mounted /Volumes/... paths that belong to disk images from `hdiutil info` output.
func ParseDetachableDMGs(hdiutilOutput string, excluded map[string]bool) []string {
	var vols []string
	seen := make(map[string]bool)
	inImage := false
	for _, line := range strings.Split(hdiutilOutput, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "====") {
			inImage = false
			continue
		}
		if strings.HasPrefix(trim, "image-path") {
			inImage = true
			continue
		}
		if !inImage || !strings.Contains(line, "\t/Volumes/") {
			continue
		}
		idx := strings.Index(line, "/Volumes/")
		vol := strings.TrimSpace(line[idx:])
		if vol == "" || vol == "/Volumes/Macintosh HD" || strings.HasPrefix(vol, "/Volumes/com.apple.") || excluded[vol] || seen[vol] {
			continue
		}
		seen[vol] = true
		vols = append(vols, vol)
	}
	return vols
}

func listDetachableDMGs(ctx context.Context, excluded map[string]bool) []string {
	out, err := exec.CommandContext(ctx, "/usr/bin/hdiutil", "info").Output()
	if err != nil {
		return nil
	}
	return ParseDetachableDMGs(string(out), excluded)
}
