//go:build darwin

package main

import (
	"clearspace/internal/agents"
	"clearspace/internal/analyzer"
	"clearspace/internal/appicon"
	"clearspace/internal/cleaner"
	"clearspace/internal/history"
	"clearspace/internal/installer"
	"clearspace/internal/optimizer"
	"clearspace/internal/purge"
	"clearspace/internal/settings"
	"clearspace/internal/slimmer"
	"clearspace/internal/startup"
	"clearspace/internal/status"
	"clearspace/internal/uninstaller"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestFullWorkflowAndNavigation(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "Library/Logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "sample.log")
	if err := os.WriteFile(p, []byte("log-data"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}

	a := newApp(home, func(path string) error { return os.RemoveAll(path) })
	a.includeSystemClean = false
	a.includeOrphansClean = false
	a.includeTrashClean = false

	tt := ui.NewTester(a.view, 1100, 740)
	click := func(name string) {
		t.Helper()
		if e := tt.Click(name); e != nil {
			t.Fatalf("%s: %v (page %d)", name, e, a.page)
		}
	}
	wait := func() {
		t.Helper()
		until := time.Now().Add(8 * time.Second)
		for a.job != jobIdle && time.Now().Before(until) {
			time.Sleep(5 * time.Millisecond)
			tt.Frame()
		}
		if a.job != jobIdle {
			t.Fatal("job did not finish")
		}
	}

	// Navigate through the title-bar capsule, the settings button and the page tabs.
	tt.Frame()
	click("偏好设置")
	if a.page != settingsPage {
		t.Fatalf("page %d, want settingsPage", a.page)
	}
	click("规则与白名单")
	if a.page != rulesPage {
		t.Fatalf("page %d, want rulesPage", a.page)
	}
	click("操作记录")
	if a.page != historyPage {
		t.Fatalf("page %d, want historyPage", a.page)
	}
	click("清理")
	if a.page != cleanPage {
		t.Fatalf("page %d, want cleanPage", a.page)
	}
	click("开始深度扫描")
	wait()
	if !a.scanned {
		t.Fatal("expected scanned=true")
	}
	// The scan ends on the finding; the list opens from there.
	if tt.HasText("按大小") {
		t.Fatal("the summary should come before the list and its tools")
	}
	click("查看结果")
	if !a.cleanReview {
		t.Fatal("expected the results list after 查看结果")
	}
	click("按大小")
	if a.sortMode != sortByDate {
		t.Fatalf("sortMode %d, want sortByDate", a.sortMode)
	}
	click("按时间")
	if a.sortMode != sortBySize {
		t.Fatalf("sortMode %d, want sortBySize", a.sortMode)
	}
	click("选择 " + p)
	_, _, picked, _ := a.cleanTotals()
	if picked != 1 {
		t.Fatalf("picked %d, want 1", picked)
	}
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	click("立即清理")
	click("取消")
	if _, err := os.Stat(p); err != nil {
		t.Fatal("cancel should not delete file")
	}
	// Return must never confirm a permanent deletion: the default button is Cancel.
	click("立即清理")
	tt.Key(0, ui.KeyEnter)
	wait()
	if _, err := os.Stat(p); err != nil {
		t.Fatal("Return in a destructive confirmation must not delete the file")
	}
	if a.confirmKind == confirmNone {
		click("立即清理")
	}
	click("永久清理")
	wait()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("expected permanent deletion of confirmed clean item")
	}
	// The page reports the clean itself, in place of the list and its toast.
	tt.Frame()
	if !a.cleanDone.show || !tt.HasText("清理完成") || !tt.HasText("已释放") {
		t.Fatalf("expected the clean-complete hero, texts: %v", tt.Texts())
	}
	if tt.HasText("按大小") {
		t.Fatal("the clean-complete hero should replace the list and its tools")
	}
	doneName := "完成清理"
	if n, _, _, _ := a.cleanTotals(); n > 0 {
		doneName = "查看剩余项目"
	}
	click(doneName)
	if a.cleanDone.show {
		t.Fatal("the hero's pill should dismiss the clean-complete state")
	}

	// ⌘1–⌘5 open the five sections; a section reopens on the page last used there.
	tt.Key(ui.Cmd, ui.Key2)
	if a.page != uninstallPage {
		t.Fatalf("Cmd+2 want uninstallPage, got %d", a.page)
	}
	click("启动项管理")
	if a.page != startupPage {
		t.Fatalf("want startupPage, got %d", a.page)
	}
	wait()
	if !a.startupScanned {
		t.Fatal("expected lazy startup scan when opening startup items")
	}
	tt.Key(ui.Cmd, ui.Key3)
	if a.page != optimizePage {
		t.Fatalf("Cmd+3 want optimizePage, got %d", a.page)
	}
	wait()
	tt.Key(ui.Cmd, ui.Key4)
	if a.page != analyzePage {
		t.Fatalf("Cmd+4 want analyzePage, got %d", a.page)
	}
	if a.job == jobAnalyzeScan {
		a.cancelJob()
		wait()
	}
	tt.Key(ui.Cmd, ui.Key5)
	if a.page != statusPage {
		t.Fatalf("Cmd+5 want statusPage, got %d", a.page)
	}
	tt.Key(ui.Cmd, ui.Key2)
	if a.page != startupPage {
		t.Fatalf("Cmd+2 should reopen the section's last page, got %d", a.page)
	}
	tt.Key(ui.Cmd, ui.Key1)
	click("构建产物")
	if a.page != purgePage {
		t.Fatalf("want purgePage, got %d", a.page)
	}
	click("安装包清理")
	if a.page != installerPage {
		t.Fatalf("want installerPage, got %d", a.page)
	}

	reopened := newApp(home, nil)
	if len(reopened.events) < 2 {
		t.Fatalf("expected persisted history entries, got %+v", reopened.events)
	}

	// Verify Settings page navigation, Cmd+, shortcut, updater card, and persisted theme preferences
	tt.Key(ui.Cmd, ui.KeyComma)
	if a.page != settingsPage {
		t.Fatalf("Cmd+, want settingsPage, got %d", a.page)
	}
	updateChecked := false
	a.triggerUpdateCheck = func() { updateChecked = true }
	click("检查更新")
	if !updateChecked {
		t.Fatal("expected 检查更新 button to trigger update check")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	a.settingsScroll.Y = 340
	tt.Frame()
	click("深色模式")
	click("藕紫")
	click("统一底色")
	// The ground is a field of dots rolling like cloth by default, and its dot
	// styles are offered only while it is one.
	if a.prefs.Ground != settings.GroundGrid || a.prefs.Dots != settings.DotsMesh {
		t.Fatalf("default ground %q / %q, want the rolling dots", a.prefs.Ground, a.prefs.Dots)
	}
	for _, g := range []struct {
		name string
		want settings.GroundMotion
	}{
		{"纯色底色", settings.GroundStill}, {"极光底色", settings.GroundAurora}, {"水波底色", settings.GroundWaves},
		{"浮光底色", settings.GroundBokeh}, {"流彩底色", settings.GroundFlow},
	} {
		click(g.name)
		if a.prefs.Ground != g.want {
			t.Fatalf("after %s ground is %q, want %q", g.name, a.prefs.Ground, g.want)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	if tt.HasText("点阵样式") {
		t.Fatal("dot styles should stay hidden for other grounds")
	}
	click("点阵底色")
	a.settingsScroll.Y = 520
	tt.Frame()
	for _, d := range []struct {
		name string
		want settings.DotStyle
	}{
		{"涌浪点阵", settings.DotsSwell}, {"涟漪点阵", settings.DotsRipple}, {"星点点阵", settings.DotsTwinkle},
		{"雨落点阵", settings.DotsRain}, {"追光点阵", settings.DotsPointer}, {"起伏点阵", settings.DotsMesh},
	} {
		click(d.name)
		if a.prefs.Dots != d.want {
			t.Fatalf("after %s dots are %q, want %q", d.name, a.prefs.Dots, d.want)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	click("紧凑高效")
	reloaded := newApp(home, nil)
	if reloaded.prefs.Appearance != settings.AppearanceDark ||
		reloaded.prefs.Accent != settings.AccentPurple ||
		reloaded.prefs.Surface != settings.SurfaceMinimal ||
		reloaded.prefs.Density != settings.DensityCompact {
		t.Fatalf("settings not persisted: got %+v", reloaded.prefs)
	}
}

// TestRenderAllModuleSnapshots renders 2x high-DPI snapshots for every Mole module when CLEARSPACE_SNAPSHOT_DIR is set.
func TestRenderAllModuleSnapshots(t *testing.T) {
	outDir := os.Getenv("CLEARSPACE_SNAPSHOT_DIR")
	if outDir == "" {
		t.Skip("CLEARSPACE_SNAPSHOT_DIR not set")
	}
	if err := os.MkdirAll(outDir, 0755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	a := newApp(home, func(string) error { return nil })
	a.total = 494_400_000_000
	a.free = 143_500_000_000
	now := time.Now()

	// Seed rich deterministic state across ALL 8 Mole modules
	a.scanned = true
	a.cleanSkipped = []string{"Google Chrome 运行中，已跳过活跃缓存"}
	a.groups[cleaner.Browsers] = group{
		files: []row{
			{Item: cleaner.Item{Path: filepath.Join(home, "Library/Caches/com.apple.Safari/WebKitCache/blobs.bin"), Group: cleaner.Browsers, Bytes: 642_000_000, Modified: now.Add(-12 * 24 * time.Hour)}, chosen: true},
		},
		bytes: 642_000_000, pickedBytes: 642_000_000, picked: 1,
	}
	a.groups[cleaner.Tools] = group{
		files: []row{
			{Item: cleaner.Item{Path: filepath.Join(home, "Library/Developer/Xcode/DerivedData/MyApp-abc/Build.noindex"), Group: cleaner.Tools, Bytes: 2_840_000_000, Modified: now.Add(-18 * 24 * time.Hour)}, chosen: true},
			{Item: cleaner.Item{Path: filepath.Join(home, "Library/Caches/Homebrew/downloads/llvm-19.bottle.tar.gz"), Group: cleaner.Tools, Bytes: 960_000_000, Modified: now.Add(-25 * 24 * time.Hour)}},
		},
		bytes: 3_800_000_000, pickedBytes: 2_840_000_000, picked: 1,
	}
	a.groups[cleaner.Orphans] = group{
		files: []row{
			{Item: cleaner.Item{Path: filepath.Join(home, "Library/Caches/com.oldvendor.LegacyApp"), Group: cleaner.Orphans, Bytes: 412_000_000, Modified: now.Add(-42 * 24 * time.Hour), IsDir: true, Label: "com.oldvendor.LegacyApp (Caches)"}},
		},
		bytes: 412_000_000,
	}
	a.groups[cleaner.System] = group{
		files: []row{
			{Item: cleaner.Item{Path: "tm-snapshot://2026-11-24-090000", Group: cleaner.System, NeedsAdmin: true, IsSnapshot: true, SnapshotID: "2026-11-24-090000", Label: "Time Machine 本地快照 · 2026-11-24-090000", Modified: now}},
		},
	}

	a.appsScanned = true
	a.apps = []uninstaller.AppInfo{
		{
			Name: "Adobe Photoshop 2026", BundleID: "com.adobe.Photoshop", Version: "27.1", Path: "/Applications/Adobe Photoshop 2026.app", Bytes: 4_200_000_000, Inspected: true, RelatedBytes: 680_000_000, DataBytes: 320_000_000,
			Related: []uninstaller.RelatedFile{
				{Path: filepath.Join(home, "Library/Caches/com.adobe.Photoshop"), Kind: "缓存", Bytes: 520_000_000, Selected: true},
				{Path: filepath.Join(home, "Library/Logs/Adobe/Photoshop.log"), Kind: "日志", Bytes: 160_000_000, Selected: true},
				{Path: filepath.Join(home, "Library/Application Support/Adobe/Photoshop"), Kind: "应用支持数据", Bytes: 290_000_000, Personal: true, Selected: false},
				{Path: filepath.Join(home, "Library/Preferences/com.adobe.Photoshop.plist"), Kind: "偏好设置", Bytes: 30_000_000, Personal: true, Selected: false},
			},
		},
		{Name: "IntelliJ IDEA", BundleID: "com.jetbrains.intellij", Version: "2026.2", Path: "/Applications/IntelliJ IDEA.app", Bytes: 2_800_000_000, Running: true},
	}
	a.selectedAppIdx = 0

	a.purgeScanned = true
	a.purgeItems = []purge.Artifact{
		{Project: "web-dashboard", Name: "node_modules", Kind: "Node 依赖", Path: filepath.Join(home, "workspace/web-dashboard/node_modules"), Bytes: 1_840_000_000, Modified: now.Add(-28 * 24 * time.Hour), Selected: true},
		{Project: "rust-engine", Name: "target", Kind: "Rust / Maven 构建", Path: filepath.Join(home, "workspace/rust-engine/target"), Bytes: 3_210_000_000, Modified: now.Add(-45 * 24 * time.Hour), Selected: true},
		{Project: "web-dashboard", Name: "dist", Kind: "前端分发产物", Path: filepath.Join(home, "workspace/web-dashboard/dist"), Bytes: 186_000_000, Modified: now.Add(-12 * time.Hour), Recent: true, Selected: false},
	}

	a.instScanned = true
	a.instItems = []installer.Package{
		{Name: "Docker-4.38.0.dmg", Kind: "磁盘映像 (.dmg)", Path: filepath.Join(home, "Downloads/Docker-4.38.0.dmg"), Bytes: 742_000_000, Modified: now.Add(-14 * 24 * time.Hour), Selected: true},
		{Name: "Xcode-CommandLineTools.pkg", Kind: "安装包 (.pkg)", Path: filepath.Join(home, "Downloads/Xcode-CommandLineTools.pkg"), Bytes: 615_000_000, Modified: now.Add(-32 * 24 * time.Hour)},
	}

	a.analyzeScanned = true
	a.analyzeTarget = analyzer.FullDiskRootPath
	a.analyzeCurPath = analyzer.FullDiskRootPath
	a.analyzeReport = analyzer.Report{
		RootPath:   analyzer.FullDiskRootPath,
		TotalBytes: 342_100_000_000,
		TotalFiles: 318210,
		DiskTotal:  494_400_000_000,
		DiskFree:   152_300_000_000,
		FullDisk:   true,
		Root: &analyzer.Node{
			Name: "Macintosh HD", Path: analyzer.FullDiskRootPath, IsDir: true, Bytes: 342_100_000_000,
			Children: []*analyzer.Node{
				{Name: "Library", Path: filepath.Join(home, "Library"), IsDir: true, Bytes: 98_400_000_000, Children: []*analyzer.Node{
					{Name: "Caches", Path: filepath.Join(home, "Library/Caches"), IsDir: true, Bytes: 34_200_000_000},
					{Name: "Group Containers", Path: filepath.Join(home, "Library/Group Containers"), IsDir: true, Bytes: 21_600_000_000},
					{Name: "Developer", Path: filepath.Join(home, "Library/Developer"), IsDir: true, Bytes: 17_900_000_000},
					{Name: "Application Support", Path: filepath.Join(home, "Library/Application Support"), IsDir: true, Bytes: 14_300_000_000},
					{Name: "Containers", Path: filepath.Join(home, "Library/Containers"), IsDir: true, Bytes: 6_800_000_000},
					{Name: "Mail", Path: filepath.Join(home, "Library/Mail"), IsDir: true, Bytes: 2_100_000_000},
					{Name: "Logs", Path: filepath.Join(home, "Library/Logs"), IsDir: true, Bytes: 900_000_000},
					{Name: "Fonts", Path: filepath.Join(home, "Library/Fonts"), IsDir: true, Bytes: 400_000_000},
					{Name: "Preferences", Path: filepath.Join(home, "Library/Preferences"), IsDir: true, Bytes: 200_000_000},
				}},
				{Name: "workspace", Path: filepath.Join(home, "workspace"), IsDir: true, Bytes: 62_800_000_000},
				{Name: "应用程序", Path: "/Applications", IsDir: true, Bytes: 54_200_000_000},
				{Name: "Homebrew", Path: "/opt/homebrew", IsDir: true, Bytes: 39_500_000_000},
				{Name: "Downloads", Path: filepath.Join(home, "Downloads"), IsDir: true, Bytes: 18_400_000_000},
				{Name: "系统数据", Path: analyzer.SystemDataPath, IsDir: false, Bytes: 26_700_000_000, ReadOnly: true},
				{Name: ".ollama", Path: filepath.Join(home, ".ollama"), IsDir: true, Bytes: 21_400_000_000},
				{Name: "Movies", Path: filepath.Join(home, "Movies"), IsDir: true, Bytes: 9_100_000_000},
				{Name: "Documents", Path: filepath.Join(home, "Documents"), IsDir: true, Bytes: 5_200_000_000},
				{Name: "Pictures", Path: filepath.Join(home, "Pictures"), IsDir: true, Bytes: 3_300_000_000},
				{Name: "private", Path: "/private", IsDir: true, Bytes: 1_400_000_000},
				{Name: "Desktop", Path: filepath.Join(home, "Desktop"), IsDir: true, Bytes: 900_000_000},
				{Name: "Music", Path: filepath.Join(home, "Music"), IsDir: true, Bytes: 500_000_000},
				{Name: "usr", Path: "/usr", IsDir: true, Bytes: 300_000_000},
			},
		},
		LargeFiles: []analyzer.LargeFile{
			{Name: "qwen3-32b-q4.gguf", Path: filepath.Join(home, ".ollama/models/blobs/qwen3-32b-q4.gguf"), Bytes: 19_600_000_000},
			{Name: "orbstack-data.img", Path: filepath.Join(home, "Library/Group Containers/OrbStack/orbstack-data.img"), Bytes: 14_200_000_000},
			{Name: "iOS_18.4_Simulator.dmg", Path: filepath.Join(home, "Library/Developer/CoreSimulator/iOS_18.4_Simulator.dmg"), Bytes: 8_900_000_000},
		},
	}

	a.optDiagnosed = true
	a.optTasks = []optimizer.Task{
		{ID: "dns_flush", Group: "网络缓存", Name: "刷新 DNS 解析缓存", Summary: "清理系统 DNS 缓存并重载 mDNSResponder", NeedsAdmin: true, CanRun: true, Selected: true, Status: "就绪"},
		{ID: "quicklook_refresh", Group: "访达与图标", Name: "刷新 QuickLook 缩略图缓存", Summary: "重置访达文件预览与缩略图缓存", CanRun: true, Selected: true, Status: "就绪"},
		{ID: "tm_snapshots", Group: "数据库与存储", Name: "清理 Time Machine 本地快照", Summary: "释放 APFS 本地快照占用的隐藏磁盘空间", NeedsAdmin: true, CanRun: true, Selected: true, Status: "建议执行", Note: "检测到 2 个本地快照"},
		{ID: "sqlite_vacuum", Group: "数据库与存储", Name: "优化应用 SQLite 数据库", Summary: "压缩本地历史与索引数据库碎片", CanRun: false, Status: "已跳过", Note: "请先关闭运行中的应用：Safari"},
	}

	a.startupScanned = true
	a.startupItems = []startup.Item{
		{ID: "ghost", Name: "OldGhostApp", Label: "com.oldvendor.ghost.agent", Kind: startup.KindUserAgent, Path: filepath.Join(home, "Library/LaunchAgents/com.oldvendor.ghost.agent.plist"), Program: "/Applications/OldGhostApp.app/Contents/MacOS/Ghost", Trigger: "登录时启动", Enabled: true, MissingProgram: true, CanToggle: true, CanRemove: true},
		{ID: "orb", Name: "OrbStack", Owner: "OrbStack", OwnerPath: "/Applications/OrbStack.app", Label: "dev.orbstack.OrbStack.privhelper", Kind: startup.KindSystemDaemon, Path: "/Library/LaunchDaemons/dev.orbstack.OrbStack.privhelper.plist", Program: "/Applications/OrbStack.app/Contents/MacOS/OrbStack", Trigger: "按需后台服务", Enabled: true, Running: true, CanToggle: true, CanRemove: true, NeedsAdmin: true},
		{ID: "warp", Name: "Warp", Owner: "Warp", OwnerPath: "/Applications/Warp.app", Label: "Warp", Kind: startup.KindLoginItem, Path: "/Applications/Warp.app", Program: "/Applications/Warp.app", Trigger: "登录时自动打开", Enabled: true, Running: true, CanRemove: true},
		{ID: "mysql", Name: "homebrew · mxcl · mysql@8.0", Label: "homebrew.mxcl.mysql@8.0", Kind: startup.KindUserAgent, Path: filepath.Join(home, "Library/LaunchAgents/homebrew.mxcl.mysql@8.0.plist"), Program: "/opt/homebrew/opt/mysql@8.0/bin/mysqld_safe", Trigger: "登录时启动 · 常驻后台", Enabled: true, Running: true, PID: 15051, CanToggle: true, CanRemove: true},
		{ID: "bob", Name: "Bob", Owner: "Bob", OwnerPath: "/Applications/Bob.app", Label: "com.hezongyidev.Bob-LaunchAtLoginHelper", Kind: startup.KindAppHelper, Path: "/Applications/Bob.app/Contents/Library/LoginItems/BobHelper.app", Program: "/Applications/Bob.app/Contents/Library/LoginItems/BobHelper.app", Trigger: "后台辅助项 (SMAppService)", Enabled: true, ManagedBySystem: true},
	}
	if pngBytes, err := os.ReadFile("resources/icon.png"); err == nil {
		if bmp, err := ui.DecodeBitmapScaled(pngBytes, 96); err == nil && bmp != nil {
			a.appIndexStarted = true
			a.appIndex = appicon.AppIndex{
				ByBundle: map[string]string{
					"com.apple.safari": "/Applications/Safari.app",
				},
				ByName: map[string]string{
					"xcode":         "/Applications/Xcode.app",
					"google chrome": "/Applications/Google Chrome.app",
				},
			}
			for _, ap := range []string{
				"/Applications/OrbStack.app",
				"/Applications/Warp.app",
				"/Applications/Bob.app",
				"/Applications/Adobe Photoshop 2026.app",
				"/Applications/IntelliJ IDEA.app",
				"/Applications/Visual Studio Code.app",
				"/Applications/WeChat.app",
				"/Applications/Safari.app",
				"/Applications/Xcode.app",
				"/Applications/Google Chrome.app",
			} {
				a.appIcons[ap] = bmp
				a.appIconRequested[ap] = true
			}
		}
	}

	a.slimScanned = true
	a.slimResult = slimmer.ScanResult{
		IsAppleSilicon: true,
		Candidates: []slimmer.Candidate{
			{Name: "Visual Studio Code", Path: "/Applications/Visual Studio Code.app", TotalBytes: 540_000_000, ReclaimBytes: 198_000_000, FatBinaries: []string{"Contents/MacOS/Electron", "Contents/Frameworks/Electron Framework.framework/Electron Framework"}, Selected: true},
		},
		Skipped: []slimmer.Candidate{
			{Name: "WeChat", Path: "/Applications/WeChat.app", ReclaimBytes: 145_000_000, SkippedReason: "Mac App Store 签名受限"},
		},
	}

	a.statusHasSnap = true
	a.statusLastPoll = now
	a.statusSnap = status.Snapshot{
		HostName: "MacBook-Pro", Chip: "Apple M4 Pro", OSVersion: "macOS 26.1", Uptime: "6 天 14 小时", HealthScore: 93,
		LogicalCPU: 14, CPUPct: 24.6, LoadAvg: [3]float64{2.18, 2.04, 1.92},
		MemTotal: 36 * 1024 * 1024 * 1024, MemUsed: 21 * 1024 * 1024 * 1024, MemUsedPct: 58.3, SwapUsed: 512 * 1024 * 1024,
		DiskTotal: 494_400_000_000, DiskFree: 143_500_000_000, DiskUsedPct: 71.0,
		NetRxRate: 1_840_000, NetTxRate: 320_000,
		BatteryPresent: true, BatteryPct: 86, BatteryState: "电池供电", BatteryCycles: 42,
		TopProcs: []status.ProcInfo{
			{PID: 1042, Name: "Google Chrome", CPUPct: 18.4, MemPct: 12.1},
			{PID: 8821, Name: "gopls", CPUPct: 11.2, MemPct: 4.5},
			{PID: 401, Name: "WindowServer", CPUPct: 7.8, MemPct: 3.2},
		},
	}

	a.events = []history.Entry{
		{When: now.Add(-2 * time.Hour), Module: "clean", Action: "深度清理", Count: 18, Bytes: 3_420_000_000, Permanent: true},
		{When: now.Add(-4 * time.Hour), Module: "purge", Action: "清理构建产物", Count: 3, Bytes: 5_100_000_000, Permanent: true},
		{When: now.Add(-24 * time.Hour), Module: "optimize", Action: "系统优化维护", Detail: "完成 3 项，跳过 1 项", Count: 3},
	}

	tt := ui.NewTester(a.view, 1100, 740)
	tt.SetScale(2)
	save := func(name string) {
		t.Helper()
		tt.Frame()
		tt.Advance(550 * time.Millisecond)
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	a.page = cleanPage
	save("01-clean-found-light.png")
	tt.SetDark(true)
	save("01b-clean-found-dark.png")
	tt.SetDark(false)

	a.cleanReview = true
	save("02-clean-list-light.png")
	tt.SetDark(true)
	save("02b-clean-list-dark.png")
	a.page = uninstallPage
	save("03b-uninstall-dark.png")
	a.page = statusPage
	save("07b-status-dark.png")
	tt.SetDark(false)

	a.page = uninstallPage
	save("03-uninstall-light.png")

	a.page = purgePage
	save("04-purge-light.png")

	a.agentsScanned = true
	a.agentItems = []agents.Item{
		{AgentID: "claude-code", Agent: "Claude Code", Kind: agents.Sessions, Label: "ticket-cards-app", Noun: "会话", Units: 66, Held: 246_600_000, Path: filepath.Join(home, ".claude/projects/-Users-me-workspace-ticket-cards-app"), Bytes: 2_686_600_000, Modified: now.Add(-3 * 24 * time.Hour)},
		{AgentID: "codex", Agent: "Codex", App: "Codex", Kind: agents.Sessions, Label: "2026 年 09 月", Noun: "会话", Units: 404, Path: filepath.Join(home, ".codex/sessions/2026/09"), Bytes: 1_806_300_000, Modified: now.Add(-74 * 24 * time.Hour)},
		{AgentID: "codex", Agent: "Codex", App: "Codex", Kind: agents.Sessions, Label: "会话历史数据库", ReadOnly: true, Note: "使用中的数据库，仅展示占用", Path: filepath.Join(home, ".codex/thread_history_1.sqlite"), Bytes: 1_795_200_000, Modified: now},
		{AgentID: "claude-desktop", Agent: "Claude 桌面端", App: "Claude", Running: true, Kind: agents.Caches, Label: "网页缓存", Held: 40_400_000, Path: filepath.Join(home, "Library/Application Support/Claude/Cache"), Bytes: 1_283_500_000, Modified: now.Add(-2 * 24 * time.Hour)},
		{AgentID: "claude-code", Agent: "Claude Code", Kind: agents.Sessions, Label: "daily-notebook", Noun: "会话", Units: 55, Path: filepath.Join(home, ".claude/projects/-Users-me-workspace-daily-notebook"), Bytes: 887_100_000, Modified: now.Add(-9 * 24 * time.Hour)},
		{AgentID: "codex", Agent: "Codex", App: "Codex", Kind: agents.Outputs, Label: "生成的图片", Path: filepath.Join(home, ".codex/generated_images"), Bytes: 497_300_000, Modified: now.Add(-12 * 24 * time.Hour)},
		{AgentID: "codex", Agent: "Codex", App: "Codex", Kind: agents.Caches, Label: "插件目录与工具缓存", Selected: true, Path: filepath.Join(home, ".codex/cache"), Bytes: 103_300_000, Modified: now.Add(-2 * 24 * time.Hour)},
		{AgentID: "codex", Agent: "Codex", App: "Codex", Kind: agents.Logs, Label: "应用日志", Selected: true, Path: filepath.Join(home, "Library/Logs/com.openai.codex"), Bytes: 42_000_000, Modified: now.Add(-2 * 24 * time.Hour)},
		{AgentID: "claude-code", Agent: "Claude Code", Kind: agents.Snapshots, Label: "文件编辑检查点", Noun: "会话", Units: 98, Path: filepath.Join(home, ".claude/file-history"), Bytes: 26_300_000, Modified: now.Add(-2 * 24 * time.Hour)},
	}
	a.page = agentsPage
	save("04c-agents-light.png")
	tt.SetDark(true)
	save("04d-agents-dark.png")
	tt.SetDark(false)
	a.agentKind = int(agents.Sessions)
	save("04e-agents-sessions-light.png")
	a.agentKind = -1
	a.agentItems[0].Selected = true
	a.openCurrentConfirm()
	save("04f-agents-confirm-light.png")
	a.confirmKind = confirmNone
	a.agentItems[0].Selected = false

	a.page = analyzePage
	save("05-analyze-light.png")
	tt.SetDark(true)
	save("05b-analyze-dark.png")
	tt.SetDark(false)
	a.analyzeCurPath = filepath.Join(home, "Library")
	save("05c-analyze-folder-light.png")
	a.analyzeViewMode = analyzeViewList
	save("05d-analyze-list-light.png")
	a.analyzeViewMode = analyzeViewLarge
	save("05e-analyze-large-light.png")
	a.analyzeViewMode, a.analyzeCurPath = analyzeViewTreemap, analyzer.FullDiskRootPath
	{
		// The smallest window: the map folds more of its tail away to stay readable.
		small := ui.NewTester(a.view, 820, 580)
		small.SetScale(2)
		small.Frame()
		small.Advance(1200 * time.Millisecond)
		small.Frame()
		f, err := os.Create(filepath.Join(outDir, "05f-analyze-minimum-820x580.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, small.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
		a.analyzeStageW, a.analyzeStageH = 0, 0
	}

	a.page = optimizePage
	save("06-optimize-light.png")

	a.page = startupPage
	save("06b-startup-light.png")

	a.page = slimPage
	save("06c-slim-light.png")

	a.page = statusPage
	save("07-status-light.png")

	a.page = rulesPage
	save("08-rules-whitelist-light.png")

	a.page = settingsPage
	save("08b-settings-light.png")
	a.prefs.Appearance = settings.AppearanceDark
	a.prefs.Accent = settings.AccentPurple
	save("08c-settings-dark-purple.png")
	a.prefs = settings.Default()

	// First screens: the hero before any scan, at rest and at work.
	a.scanned = false
	a.analyzeScanned = false
	a.purgeScanned = false
	a.page = cleanPage
	save("11-hero-clean-light.png")
	tt.SetDark(true)
	save("12-hero-clean-dark.png")
	tt.SetDark(false)

	a.job = jobCleanScan
	a.jobLabel = "正在深度扫描…"
	a.progressMax = cleaner.CategoryCount
	a.progress.Store(4)
	save("13-hero-scanning-light.png")
	a.page = purgePage
	save("14-hero-blocked-with-island.png")
	a.job = jobIdle

	a.prefs.Accent = settings.AccentRose
	a.page = analyzePage
	save("15-hero-analyze-rose.png")
	a.prefs.Appearance = settings.AppearanceDark
	a.prefs.Accent = settings.AccentTeal
	a.page = purgePage
	save("16-hero-purge-dark-teal.png")
	a.prefs = settings.Default()
}

// TestInteractionGuards covers behaviours that protect the user from losing feedback,
// confirming a deletion by accident, or being locked behind a scan they did not ask for.
func TestInteractionGuards(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(home, func(path string) error { return os.RemoveAll(path) })
	tt := ui.NewTester(a.view, 1100, 740)
	settle := func() {
		t.Helper()
		tt.Frame()
		tt.Advance(550 * time.Millisecond)
		tt.Frame()
	}
	snap := func(name string) {
		t.Helper()
		dir := os.Getenv("CLEARSPACE_SNAPSHOT_DIR")
		if dir == "" {
			return
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	// ⌘R has nothing to rescan on the history page, and opening the analyzer must not
	// start a full-disk scan on its own.
	a.goTo(historyPage)
	settle()
	tt.Key(ui.Cmd, ui.KeyR)
	if a.job != jobIdle {
		t.Fatalf("Cmd+R on the history page started job %d", a.job)
	}
	tt.Key(ui.Cmd, ui.Key4)
	if a.page != analyzePage || a.job != jobIdle || a.analyzeScanned {
		t.Fatalf("opening the analyzer must not scan: page=%d job=%d", a.page, a.job)
	}

	// A result toast stays visible together with the selection island.
	a.purgeScanned = true
	a.purgeItems = []purge.Artifact{
		{Project: "web", Name: "node_modules", Kind: "Node 依赖", Path: filepath.Join(home, "web/node_modules"), Bytes: 1_840_000_000, Modified: time.Now().Add(-30 * 24 * time.Hour), Selected: true},
	}
	a.goTo(purgePage)
	a.showToast("发现 1 个构建产物（共 1.84 GB）", true, time.Minute)
	settle()
	toastRect, okToast := tt.Find("发现 1 个构建产物（共 1.84 GB）")
	islandRect, okIsland := tt.Find("永久清理")
	if !okToast || !okIsland {
		t.Fatalf("toast and action island must both be on screen: toast=%v island=%v", okToast, okIsland)
	}
	if toastRect.Y+toastRect.H > islandRect.Y {
		t.Fatalf("toast must sit above the island: toast=%+v island=%+v", toastRect, islandRect)
	}
	snap("20-toast-with-island.png")

	// A destructive confirmation focuses Cancel, so Return cannot delete.
	a.openCurrentConfirm()
	settle()
	if !tt.Focused("取消") {
		t.Fatal("destructive confirmation must focus 取消 by default")
	}
	snap("21-danger-confirm.png")
	tt.Key(0, ui.KeyEnter)
	settle()
	if a.job != jobIdle || len(a.purgeItems) != 1 {
		t.Fatal("Return in a destructive confirmation must not run the purge")
	}
	a.confirmKind = confirmNone
	settle()

	// Failures get their own tone and name the operation that failed.
	a.job = jobCleanScan
	a.finishJob(completion{kind: jobCleanScan, err: errors.New("disk I/O error")})
	if a.toastTone != toastError || !strings.HasPrefix(a.toastMsg, "深度扫描失败：") {
		t.Fatalf("failure toast = tone %d %q", a.toastTone, a.toastMsg)
	}
	settle()
	snap("22-error-toast.png")

	// A refresh chained after a toggle keeps the toast the user is reading...
	a.showToast("已禁用「Ghost」", true, time.Minute)
	a.quietRescan = true
	a.job = jobStartupScan
	a.finishJob(completion{kind: jobStartupScan})
	if a.toastMsg != "已禁用「Ghost」" {
		t.Fatalf("chained rescan replaced the toast with %q", a.toastMsg)
	}
	// ...while a scan the user asked for still reports its result.
	a.job = jobStartupScan
	a.finishJob(completion{kind: jobStartupScan})
	if !strings.HasPrefix(a.toastMsg, "已扫描") {
		t.Fatalf("explicit startup scan should announce its result, got %q", a.toastMsg)
	}

	// Deleting from the analyzer updates the cached tree in place: no rescan, and the
	// user stays in the folder they drilled into.
	proj := filepath.Join(home, "proj")
	big := filepath.Join(proj, "big.bin")
	keep := filepath.Join(proj, "keep.txt")
	if err := os.MkdirAll(proj, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	projNode := &analyzer.Node{Name: "proj", Path: proj, IsDir: true, Bytes: 600, Files: 2, Children: []*analyzer.Node{
		{Name: "big.bin", Path: big, Bytes: 500},
		{Name: "keep.txt", Path: keep, Bytes: 100},
	}}
	a.analyzeScanned = true
	a.analyzeReport = analyzer.Report{
		RootPath: home, TotalBytes: 900, TotalFiles: 3,
		Root: &analyzer.Node{Name: "home", Path: home, IsDir: true, Bytes: 900, Files: 3, Children: []*analyzer.Node{
			projNode,
			{Name: "other", Path: filepath.Join(home, "other"), IsDir: true, Bytes: 300, Files: 1},
		}},
		LargeFiles: []analyzer.LargeFile{{Name: "big.bin", Path: big, Bytes: 500}},
	}
	a.analyzeCurPath = proj
	// big.bin is gone from disk; keep.txt was selected too but its delete failed.
	a.analyzeSelected = map[string]int64{big: 500, keep: 100}
	a.job = jobAnalyzeBatchDelete
	done := completion{kind: jobAnalyzeBatchDelete}
	done.analyzeDel.count = 1
	done.analyzeDel.size = 500
	a.finishJob(done)
	if a.job != jobIdle {
		t.Fatalf("analyzer delete must not trigger a rescan, job=%d", a.job)
	}
	if a.analyzeCurPath != proj {
		t.Fatalf("analyzer delete moved the user to %q", a.analyzeCurPath)
	}
	if projNode.Bytes != 100 || len(projNode.Children) != 1 || projNode.Children[0].Path != keep {
		t.Fatalf("tree not updated in place: %+v", projNode)
	}
	if a.analyzeReport.TotalBytes != 400 || len(a.analyzeReport.LargeFiles) != 0 {
		t.Fatalf("report not updated: total=%d large=%d", a.analyzeReport.TotalBytes, len(a.analyzeReport.LargeFiles))
	}

	// The health badge in the sidebar and the hero agree, and an alert is called out.
	a.statusHasSnap = true
	a.statusLastPoll = time.Now().Add(time.Hour)
	a.statusSnap = status.Snapshot{
		HostName: "MacBook-Pro", Chip: "Apple M5 Pro", OSVersion: "macOS 26.6", Uptime: "12 天", LogicalCPU: 18,
		CPUPct: 93, MemTotal: 64 << 30, MemUsed: 50 << 30, MemUsedPct: 78, DiskTotal: 994_600_000_000, DiskFree: 60_000_000_000, DiskUsedPct: 94,
		BatteryPresent: true, BatteryPct: 7, BatteryState: "电池供电", BatteryCycles: 39,
		HighCPUAlerts: []status.ProcInfo{{PID: 19870, Name: "PerfPowerServices", CPUPct: 177, HighCPU: true}},
		TopProcs:      []status.ProcInfo{{PID: 19870, Name: "PerfPowerServices", CPUPct: 177, HighCPU: true}},
	}
	a.statusSnap.HealthScore = status.ComputeHealthScore(&a.statusSnap)
	a.page = statusPage
	a.toastUntil = time.Time{}
	settle()
	if !tt.HasText("1 项提示") {
		t.Fatal("status hero should call out the active alert next to the score")
	}
	if !tt.HasText("电池") {
		t.Fatal("battery bar must be labelled as the battery")
	}
	snap("23-status-alerts.png")
}

// TestHero covers the first screen of a module: the pill is the one call to action,
// and while its scan runs the same screen is the progress and the stop control.
func TestHero(t *testing.T) {
	a := newApp(t.TempDir(), func(string) error { return nil })
	tt := ui.NewTester(a.view, 1100, 740)
	tt.Frame()

	if _, ok := tt.Find("开始深度扫描"); !ok {
		t.Fatal("hero should offer the scan before any results exist")
	}
	if tt.HasText("重新扫描") {
		t.Fatal("the sub bar must not offer a second scan control beside the hero's")
	}

	// A running hero scan: the hero reports it and stops it; no island, no second cancel.
	stops := 0
	a.job = jobCleanScan
	a.jobLabel = "正在深度扫描…"
	a.progressMax = cleaner.CategoryCount
	a.progress.Store(2)
	a.cancel = func() { stops++ }
	tt.Frame()
	if !tt.HasText("正在扫描 · " + cleaner.Categories[2].Name) {
		t.Fatalf("hero should report scan progress, texts: %v", tt.Texts())
	}
	if tt.HasText("取消") {
		t.Fatal("progress island should stay hidden while the hero reports its own scan")
	}
	if err := tt.Click("停止扫描"); err != nil {
		t.Fatal(err)
	}
	if stops != 1 {
		t.Fatalf("clicking the running hero should cancel once, got %d", stops)
	}
	tt.Key(0, ui.KeyEscape)
	if stops != 2 {
		t.Fatalf("Escape should stop a hero scan, got %d", stops)
	}

	// Another module's hero is blocked by that job and the island takes over reporting.
	a.page = purgePage
	tt.Frame()
	if !tt.HasText("取消") {
		t.Fatal("a job from another module should be reported by the progress island")
	}
	a.job = jobIdle

	// Unmeasured jobs never claim a percentage.
	a.job = jobAnalyzeScan
	if _, _, known := a.jobProgress(); known {
		t.Fatal("analyzer scan has no measurable total; progress must be indeterminate")
	}
	a.job = jobIdle
}

// TestShellFitsMinimumWindow keeps the title bar's three parts apart at the smallest
// window: the wordmark, the capsule of sections and the settings button never overlap.
func TestShellFitsMinimumWindow(t *testing.T) {
	a := newApp(t.TempDir(), func(string) error { return nil })
	a.scanned, a.cleanReview = true, true
	a.groups[cleaner.Tools] = group{
		files: []row{{Item: cleaner.Item{Path: "/tmp/x/cache.bin", Group: cleaner.Tools, Bytes: 1_000_000}}},
		bytes: 1_000_000,
	}
	tt := ui.NewTester(a.view, 820, 580)
	tt.Frame()
	// The title bar carries no wordmark: the window is the app.
	if tt.HasText("余白") {
		t.Fatal("the title bar still shows the app's name")
	}
	first, ok := tt.Find("清理")
	if !ok {
		t.Fatal("section capsule not found")
	}
	last, ok := tt.Find("状态")
	if !ok {
		t.Fatal("last section not found")
	}
	gear, ok := tt.Find("偏好设置")
	if !ok {
		t.Fatal("settings button not found")
	}
	if first.X < 92 || last.X+last.W > gear.X {
		t.Fatalf("title bar overlaps: sections %.0f–%.0f, window controls to 92, settings from %.0f",
			first.X, last.X+last.W, gear.X)
	}
	// The sub bar's tools stay on screen beside the page tabs.
	rescan, ok := tt.Find("重新扫描")
	if !ok {
		t.Fatal("rescan tool not found")
	}
	if rescan.X+rescan.W > 820 || rescan.X < 0 {
		t.Fatalf("rescan tool off screen at %.0f–%.0f", rescan.X, rescan.X+rescan.W)
	}
	if out := os.Getenv("CLEARSPACE_SNAPSHOT_DIR"); out != "" {
		tt.SetScale(2)
		tt.Frame()
		f, err := os.Create(filepath.Join(out, "17-minimum-window-820x580.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

// A result plays its arrival once: the figure counts up to the amount found,
// a later visit shows it at rest, and a desktop asking for less motion never
// sees it move.
func TestHeroArrival(t *testing.T) {
	seed := func() *app {
		a := newApp(t.TempDir(), func(string) error { return nil })
		a.total, a.free = 494_400_000_000, 143_500_000_000
		a.scanned, a.heroFresh = true, true
		a.groups[cleaner.Tools] = group{
			files: []row{{Item: cleaner.Item{Path: "/tmp/x", Group: cleaner.Tools, Bytes: 4_854_000_000}}},
			bytes: 4_854_000_000,
		}
		return a
	}

	// The ring's figure and its unit are the first two texts of the page; the page tab repeats the total.
	figure := func(tt *ui.Tester) string { x := tt.Texts(); return x[0] + " " + x[1] }

	a := seed()
	tt := ui.NewTester(a.view, 1100, 740)
	tt.Frame()
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	if figure(tt) == "4.9 GB" {
		t.Fatalf("a new result should count up, not start on its total: %v", tt.Texts())
	}
	if a.heroFresh {
		t.Fatal("the hero should take the arrival once")
	}
	tt.Advance(3 * time.Second)
	tt.Frame()
	if figure(tt) != "4.9 GB" {
		t.Fatalf("the count should end on the amount found: %v", tt.Texts())
	}

	// Leaving and coming back builds the hero again, at rest.
	tt.Key(ui.Cmd, ui.Key5)
	tt.Advance(time.Second)
	tt.Frame()
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	tt.Frame()
	if figure(tt) != "4.9 GB" {
		t.Fatalf("a result already seen should not count again: %v", tt.Texts())
	}

	b := seed()
	still := ui.NewTesterWith(b.view, 1100, 740, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	still.Frame()
	still.Frame()
	if figure(still) != "4.9 GB" {
		t.Fatalf("with reduced motion the figure should be there at once: %v", still.Texts())
	}
}
