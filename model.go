package main

import (
	"clearspace/internal/agents"
	"clearspace/internal/analyzer"
	"clearspace/internal/appicon"
	"clearspace/internal/cleaner"
	"clearspace/internal/history"
	"clearspace/internal/installer"
	"clearspace/internal/optimizer"
	"clearspace/internal/permissions"
	"clearspace/internal/priv"
	"clearspace/internal/purge"
	"clearspace/internal/settings"
	"clearspace/internal/slimmer"
	"clearspace/internal/startup"
	"clearspace/internal/status"
	"clearspace/internal/touchid"
	"clearspace/internal/uninstaller"
	"clearspace/internal/units"
	"clearspace/internal/whitelist"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	cleanPage = iota
	uninstallPage
	purgePage
	installerPage
	agentsPage
	analyzePage
	optimizePage
	startupPage
	slimPage
	statusPage
	rulesPage
	historyPage
	issuesPage
	settingsPage
)

const (
	jobIdle = iota
	jobCleanScan
	jobCleanRun
	jobUninstallScan
	jobUninstallRun
	jobPurgeScan
	jobPurgeRun
	jobInstallerScan
	jobInstallerRun
	jobAnalyzeScan
	jobAnalyzeDelete
	jobAnalyzeBatchDelete
	jobOptimizeDiagnose
	jobOptimizeRun
	jobStartupScan
	jobStartupToggle
	jobStartupRemove
	jobSlimScan
	jobSlimRun
	jobTouchID
	jobExtVolScan
	jobAgentsScan
	jobAgentsRun
)

const (
	sortBySize = iota
	sortByDate
)

const (
	analyzeViewTreemap = iota
	analyzeViewList
	analyzeViewLarge
)

const (
	toastInfo = iota
	toastSuccess
	toastError
)

const (
	confirmNone = iota
	confirmClean
	confirmUninstall
	confirmPurge
	confirmInstaller
	confirmAnalyzeDelete
	confirmAnalyzeBatchDelete
	confirmOptimize
	confirmStartupRemove
	confirmSlim
	confirmAgents
)

type row struct {
	cleaner.Item
	chosen bool
}

type group struct {
	files              []row
	bytes, pickedBytes int64
	picked             int
}

func (g *group) choose(i int, on bool) {
	f := &g.files[i]
	if f.chosen == on {
		return
	}
	f.chosen = on
	if on {
		g.picked++
		g.pickedBytes += f.Bytes
	} else {
		g.picked--
		g.pickedBytes -= f.Bytes
	}
}

func (g *group) chooseAll(on bool) {
	for i := range g.files {
		if g.files[i].chosen != on {
			g.choose(i, on)
		}
	}
}

type completion struct {
	kind     int
	canceled bool
	err      error

	cleanScan    cleaner.ScanResult
	cleanMove    cleaner.MoveResult
	apps         []uninstaller.AppInfo
	appIcons     map[string]*ui.Bitmap
	uninstallRes uninstaller.Result
	purgeScan    purge.ScanResult
	purgeRes     purge.PurgeResult
	instScan     installer.ScanResult
	instRes      installer.RemoveResult
	agentsScan   agents.ScanResult
	agentsRes    agents.CleanResult
	agentsPerm   bool
	analyzeRep   analyzer.Report
	analyzeDel struct {
		path    string
		size    int64
		count   int
		perm    bool
		issues  []string
	}
	extVolItems []cleaner.Item
	extVolPath  string
	touchIDOn   bool
	optTasks    []optimizer.Task
	optRes       optimizer.RunResult
	startupScan   startup.ScanResult
	startupTarget startup.Item
	startupEnable bool
	startupPerm   bool
	slimScan     slimmer.ScanResult
	slimRes      slimmer.SlimResult
}

type appInspectResult struct {
	path string
	app  uninstaller.AppInfo
}

type appIconResult struct {
	path string
	bmp  *ui.Bitmap
}

type app struct {
	home         string
	total, free  int64
	page         int
	navDir       float32
	job          int
	jobLabel     string
	cancel       context.CancelFunc
	progress     atomic.Int64
	progressMax  int
	done         chan completion
	trash        func(string) error
	windowRadius func() float64

	// Deep Clean (mo clean)
	cleanCat            int // -1 = all categories, 0..CategoryCount-1 = specific category
	scanned             bool
	groups              [cleaner.CategoryCount]group
	cleanSkipped        []string
	cleanList           ui.ListState
	cleanDataRev        int
	cleanCacheRev       int
	cleanCacheCat       int
	cleanCacheQuery     string
	cleanCacheSort      int
	cleanCacheRows      []cleanRowRef
	retentionDays       int // 0, 3, 7, 30
	includeSystemClean  bool
	includeOrphansClean bool
	includeTrashClean   bool
	cleanPermanent      bool // Mole CLI default = true; tests may use Move()

	// Uninstaller (mo uninstall)
	appsScanned        bool
	apps               []uninstaller.AppInfo
	selectedAppIdx     int
	inspectingAppPath  string
	appInspectCh       chan appInspectResult
	uninstallPermanent bool // Mole CLI default = false (Trash)
	uninstallList      ui.ListState

	// Purge (mo purge)
	purgeScanned bool
	purgeItems   []purge.Artifact
	purgeRoots   []string
	purgeList    ui.ListState

	// Installer (mo installer)
	instScanned bool
	instItems   []installer.Package
	instList    ui.ListState

	// AI agents: sessions, logs and caches left by Claude Code, Codex and the like
	agentsScanned bool
	agentItems    []agents.Item
	agentKind     int // -1 = every kind, else an agents.Kind
	agentsList    ui.ListState

	// Analyzer (mo analyze — one-shot full-disk Treemap)
	analyzeTarget    string
	analyzeScanned   bool
	analyzeReport    analyzer.Report
	analyzeCurPath   string
	analyzeViewMode  int
	analyzeHoverName string
	analyzeHoverPath string
	analyzeHoverSize int64
	analyzeHoverPct  float64
	analyzeHoverCat  analyzer.Category
	analyzeShares    analyzeShares
	analyzeStageW    float32 // the treemap's stage as last drawn
	analyzeStageH    float32
	analyzeDelTarget string
	analyzeDelSize   int64
	analyzeDelPerm   bool
	analyzeSelected  map[string]int64
	analyzeList      ui.ListState

	// External Volumes & Touch ID
	extVolumes     []string
	touchIDEnabled bool

	// Optimizer (mo optimize)
	optDiagnosed bool
	optTasks     []optimizer.Task

	// Startup Items Manager (Mole for Mac Startup)
	startupScanned    bool
	startupItems      []startup.Item
	startupFilterKind startup.Kind
	startupOnlyBroken bool
	startupRemoveItem *startup.Item
	startupList       ui.ListState

	// Unified App Icon Cache & Installed App Index
	appIcons         map[string]*ui.Bitmap
	appIconRequested map[string]bool
	appIconInFlight  atomic.Int64
	appIconCh        chan appIconResult
	appIconSem       chan struct{}
	appIndex         appicon.AppIndex
	appIndexStarted  bool
	appIndexCh       chan appicon.AppIndex

	// Slimmer (mo slim)
	slimScanned bool
	slimResult  slimmer.ScanResult

	// Live Status (mo status)
	statusCollector *status.Collector
	statusSnap      status.Snapshot
	statusHasSnap   bool
	statusLastPoll  time.Time
	statusPolling   atomic.Bool
	statusCh        chan status.Snapshot

	// Whitelist & Rules Editor
	whitelistSet     *whitelist.Set
	whitelistInput   string
	purgePathInput   string
	customPurgeRoots []string
	optWhitelist     []string
	optWLInput       string

	// Settings, Permissions & Self-Updater
	prefs                 settings.Settings
	flow                  flow // the moving ground's washes and how far they have drifted
	heroSeen              bool // this build drew a hero: the ground may be as lively as it likes
	applyAppearance       func(settings.AppearanceMode)
	permItems             []permissions.Item
	hasFullDisk           bool
	appBundlePath         string
	updaterState          updaterSnapshot
	settingsScroll        ui.ScrollState
	readUpdaterState      func() updaterSnapshot
	triggerUpdateCheck    func()
	setUpdateAutoCheck    func(bool)
	setUpdateAutoDownload func(bool)

	// History, Issues, Search & Toast
	groupLast        [groupCount]int // last page visited in each section, stored +1
	cleanReview      bool            // deep clean: results list opened from the summary
	cleanDone        cleanDone       // deep clean: what the last run gave back, until dismissed
	heroFresh        bool            // a result landed that its hero has not shown yet
	events           []history.Entry
	issues           []string
	notice           string
	filterQuery      string
	sortMode         int
	confirmKind      int
	confirmPerm      bool
	toastSeq         int
	toastMsg         string
	toastTone        int
	quietRescan      bool // next chained rescan keeps the current toast instead of replacing it
	toastUntil       time.Time
}

func newApp(home string, trash func(string) error) *app {
	a := &app{
		home:                home,
		trash:               trash,
		done:                make(chan completion, 1),
		statusCh:            make(chan status.Snapshot, 1),
		appInspectCh:        make(chan appInspectResult, 4),
		statusCollector:     status.NewCollector(),
		navDir:              1,
		cleanCat:            -1,
		agentKind:           -1,
		cleanCacheRev:       -1,
		selectedAppIdx:      -1,
		retentionDays:       7,
		includeSystemClean:  true,
		includeOrphansClean: true,
		includeTrashClean:   true,
		cleanPermanent:      true,
		analyzeTarget:       analyzer.FullDiskRootPath,
		analyzeSelected:     make(map[string]int64),
		appIcons:            make(map[string]*ui.Bitmap),
		appIconRequested:    make(map[string]bool),
		appIconCh:           make(chan appIconResult, 128),
		appIconSem:          make(chan struct{}, 4),
		appIndexCh:          make(chan appicon.AppIndex, 1),
		prefs:               settings.Load(home),
		appBundlePath:       permissions.AppBundlePath(),
		updaterState:        updaterSnapshot{Version: fallbackAppVersion, AutoCheck: true},
	}
	a.refreshDisk()
	a.loadHistory()
	a.reloadConfig()
	return a
}

func (a *app) reloadConfig() {
	if s, err := whitelist.Load(a.home); err == nil {
		a.whitelistSet = s
	}
	if roots, _, err := whitelist.LoadPurgeRoots(a.home); err == nil {
		a.customPurgeRoots = roots
	}
	if ow, err := whitelist.LoadOptimizeWhitelist(a.home); err == nil {
		a.optWhitelist = ow
	}
	a.extVolumes = cleaner.ExternalVolumes()
	a.refreshPermissions()
}

func (a *app) refreshPermissions() {
	a.permItems = permissions.CheckAll(a.home)
	if isWindows() {
		a.hasFullDisk = true
	} else {
		a.hasFullDisk = false
		for _, it := range a.permItems {
			if it.ID == "full_disk_access" && it.State == permissions.StateGranted {
				a.hasFullDisk = true
				break
			}
		}
	}
	a.touchIDEnabled = touchid.IsEnabled()
}

func (a *app) updateSettings(fn func(*settings.Settings)) {
	prevApp := a.prefs.Appearance
	fn(&a.prefs)
	a.prefs = a.prefs.Normalize()
	if err := settings.Save(a.home, a.prefs); err != nil {
		a.showError("保存设置失败："+err.Error(), 3000*time.Millisecond)
	}
	if a.prefs.Appearance != prevApp && a.applyAppearance != nil {
		a.applyAppearance(a.prefs.Appearance)
	}
}

func (a *app) resetThemeSettings() {
	a.updateSettings(func(s *settings.Settings) {
		*s = settings.Default()
	})
	a.showToast("已恢复默认界面与主题设置", true, 2400*time.Millisecond)
}

func (a *app) syncUpdaterState() {
	if a.readUpdaterState != nil {
		a.updaterState = a.readUpdaterState()
	}
}

func (a *app) checkAppUpdates() {
	if a.triggerUpdateCheck != nil {
		a.triggerUpdateCheck()
		return
	}
	a.showToast("当前环境未启用更新服务", false, 2400*time.Millisecond)
}

func (a *app) goTo(target int) {
	if a.page == target {
		return
	}
	if a.navOrder(target) >= a.navOrder(a.page) {
		a.navDir = 1
	} else {
		a.navDir = -1
	}
	a.page = target
	a.groupLast[groupOf(target)] = target + 1
	a.filterQuery = ""

	// Lazy-trigger lightweight diagnostics when opening Optimizer, Startup or Status.
	// The Analyzer's full-disk scan is heavy and blocks other jobs, so it only starts on request.
	if target == optimizePage && !a.optDiagnosed && a.job == jobIdle {
		a.diagnoseOptimize()
	}
	if target == startupPage && !a.startupScanned && a.job == jobIdle {
		a.scanStartup()
	}
	if target == statusPage && !a.statusHasSnap {
		a.pollStatusAsync()
	}
	if target == settingsPage {
		a.refreshPermissions()
		a.syncUpdaterState()
	}
}

func (a *app) showToast(msg string, success bool, d time.Duration) {
	tone := toastInfo
	if success {
		tone = toastSuccess
	}
	a.setToast(msg, tone, d)
}

// showError surfaces a failure with a distinct tone and keeps it on screen long enough to read.
func (a *app) showError(msg string, d time.Duration) {
	a.setToast(msg, toastError, max(d, 5*time.Second))
}

func (a *app) setToast(msg string, tone int, d time.Duration) {
	a.toastSeq++
	a.toastMsg = msg
	a.toastTone = tone
	a.toastUntil = time.Now().Add(d)
}

// jobFailureTitle names the operation that failed so a raw error is never shown without context.
func jobFailureTitle(kind int) string {
	switch kind {
	case jobCleanScan:
		return "深度扫描失败"
	case jobUninstallScan, jobSlimScan:
		return "应用扫描失败"
	case jobPurgeScan:
		return "构建产物扫描失败"
	case jobInstallerScan:
		return "安装包扫描失败"
	case jobAgentsScan:
		return "AI 助手文件扫描失败"
	case jobAnalyzeScan:
		return "磁盘扫描失败"
	case jobAnalyzeDelete, jobAnalyzeBatchDelete:
		return "删除失败"
	case jobExtVolScan:
		return "外接卷扫描失败"
	case jobStartupScan:
		return "启动项扫描失败"
	case jobStartupToggle:
		return "切换启动项失败"
	case jobStartupRemove:
		return "移除启动项失败"
	case jobTouchID:
		return "Touch ID 设置失败"
	}
	return "操作失败"
}

func (a *app) refreshDisk() {
	if total, free, err := priv.DiskUsage(a.home); err == nil {
		a.total = total
		a.free = free
	}
}

func (a *app) loadHistory() {
	ev, err := history.Load(a.home)
	if err != nil {
		a.notice = "无法读取本地操作记录"
		return
	}
	a.events = ev
}

func (a *app) recordEvent(e history.Entry) {
	updated, err := history.Record(a.home, a.events, e)
	a.events = updated
	if err != nil {
		a.notice = "无法保存操作记录"
	}
}

func (a *app) historyStats() (cleanedBytes int64, cleanedFiles int, cleanRuns int) {
	for _, e := range a.events {
		if e.Action != "扫描文件" && e.Action != "扫描构建产物" && e.Action != "扫描安装包" && e.Bytes > 0 {
			cleanedBytes += e.Bytes
			cleanedFiles += e.Count
			cleanRuns++
		}
	}
	return
}

// --- Deep Clean helpers ---

func (a *app) cleanTotals() (count int, bytes int64, picked int, selected int64) {
	for i := range a.groups {
		g := &a.groups[i]
		count += len(g.files)
		bytes += g.bytes
		picked += g.picked
		selected += g.pickedBytes
	}
	return
}

func (a *app) cleanHasAdminSelected() bool {
	for i := range a.groups {
		for _, f := range a.groups[i].files {
			if f.chosen && f.NeedsAdmin {
				return true
			}
		}
	}
	return false
}

func (a *app) clearCleanSelection() {
	for i := range a.groups {
		a.groups[i].chooseAll(false)
	}
}

type cleanRowRef struct {
	cat int
	idx int
}

func (a *app) visibleCleanRows() []cleanRowRef {
	q := strings.ToLower(strings.TrimSpace(a.filterQuery))
	if a.cleanCacheRev == a.cleanDataRev && a.cleanCacheCat == a.cleanCat && a.cleanCacheQuery == q && a.cleanCacheSort == a.sortMode {
		return a.cleanCacheRows
	}
	var out []cleanRowRef
	for cat := 0; cat < cleaner.CategoryCount; cat++ {
		if a.cleanCat >= 0 && a.cleanCat != cat {
			continue
		}
		g := &a.groups[cat]
		for i := range g.files {
			f := &g.files[i]
			if q == "" || strings.Contains(strings.ToLower(f.Path), q) || strings.Contains(strings.ToLower(f.Label), q) {
				out = append(out, cleanRowRef{cat: cat, idx: i})
			}
		}
	}
	if a.sortMode == sortByDate {
		slices.SortStableFunc(out, func(x, y cleanRowRef) int {
			tx := a.groups[x.cat].files[x.idx].Modified
			ty := a.groups[y.cat].files[y.idx].Modified
			if tx.Before(ty) {
				return -1
			}
			if tx.After(ty) {
				return 1
			}
			return 0
		})
	} else {
		slices.SortStableFunc(out, func(x, y cleanRowRef) int {
			bx := a.groups[x.cat].files[x.idx].Bytes
			by := a.groups[y.cat].files[y.idx].Bytes
			if bx > by {
				return -1
			}
			if bx < by {
				return 1
			}
			return 0
		})
	}
	a.cleanCacheRev = a.cleanDataRev
	a.cleanCacheCat = a.cleanCat
	a.cleanCacheQuery = q
	a.cleanCacheSort = a.sortMode
	a.cleanCacheRows = out
	return out
}

// --- Job lifecycle ---

func (a *app) startJob(kind int, label string, maxSteps int) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.job = kind
	a.jobLabel = label
	a.progress.Store(0)
	a.progressMax = maxSteps
	return ctx
}

// cleanDone is the outcome of a deep clean, shown in place of the list until
// the user moves on.
type cleanDone struct {
	show      bool
	count     int
	bytes     int64
	permanent bool
}

func (a *app) cancelJob() {
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *app) scanClean() {
	if a.job != jobIdle {
		return
	}
	a.cleanDone = cleanDone{}
	ctx := a.startJob(jobCleanScan, "正在深度扫描…", cleaner.CategoryCount)
	ret := time.Duration(a.retentionDays) * 24 * time.Hour
	opts := cleaner.ScanOptions{
		Retention:       ret,
		AggregateCaches: true,
		IncludeSystem:   a.includeSystemClean,
		IncludeOrphans:  a.includeOrphansClean,
		IncludeTrash:    a.includeTrashClean,
		AppRoots:        []string{"/Applications", filepath.Join(a.home, "Applications"), "/System/Applications"},
	}
	home := a.home
	go func() {
		r, err := cleaner.ScanWithOptions(ctx, home, time.Now(), opts, func(g int) { a.progress.Store(int64(g)) })
		a.done <- completion{kind: jobCleanScan, cleanScan: r, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) runClean() {
	if a.job != jobIdle {
		return
	}
	var items []cleaner.Item
	for _, g := range a.groups {
		for _, f := range g.files {
			if f.chosen {
				items = append(items, f.Item)
			}
		}
	}
	if len(items) == 0 {
		return
	}
	ctx := a.startJob(jobCleanRun, "正在清理所选项目…", len(items))
	ret := time.Duration(a.retentionDays) * 24 * time.Hour
	opts := cleaner.CleanOptions{Permanent: a.cleanPermanent, TrashFn: a.trash}
	home := a.home
	go func() {
		r := cleaner.CleanWithOptions(ctx, home, items, ret, opts, func(i int) { a.progress.Store(int64(i)) })
		a.done <- completion{kind: jobCleanRun, cleanMove: r, canceled: ctx.Err() != nil}
	}()
}

func (a *app) scanApps() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobUninstallScan, "正在扫描已安装应用…", 1)
	home := a.home
	go func() {
		apps, err := uninstaller.Scan(ctx, home, nil)
		var icons map[string]*ui.Bitmap
		if err == nil && len(apps) > 0 {
			paths := make([]string, 0, len(apps))
			for _, ap := range apps {
				paths = append(paths, ap.Path)
			}
			icons = preloadAppIcons(ctx, paths)
		}
		a.done <- completion{kind: jobUninstallScan, apps: apps, appIcons: icons, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) selectAppForUninstall(idx int) {
	if idx < 0 || idx >= len(a.apps) {
		return
	}
	a.selectedAppIdx = idx
	if !a.apps[idx].Inspected {
		a.inspectAppAsync(idx)
	}
}

func (a *app) inspectAppAsync(idx int) {
	if idx < 0 || idx >= len(a.apps) {
		return
	}
	target := a.apps[idx]
	if target.Inspected || a.inspectingAppPath == target.Path {
		return
	}
	a.inspectingAppPath = target.Path
	snapshot := slices.Clone(a.apps)
	home := a.home
	go func() {
		uninstaller.Inspect(context.Background(), home, &target, snapshot)
		select {
		case a.appInspectCh <- appInspectResult{path: target.Path, app: target}:
		default:
		}
	}()
}

func (a *app) toggleAppIncludeData(idx int) {
	if idx < 0 || idx >= len(a.apps) {
		return
	}
	appItem := &a.apps[idx]
	appItem.IncludeData = !appItem.IncludeData
	for i := range appItem.Related {
		if appItem.Related[i].Personal && !appItem.Related[i].Shared {
			appItem.Related[i].Selected = appItem.IncludeData
		}
	}
}

func (a *app) runUninstall(permanent bool) {
	if a.job != jobIdle || a.selectedAppIdx < 0 || a.selectedAppIdx >= len(a.apps) {
		return
	}
	target := a.apps[a.selectedAppIdx]
	ctx := a.startJob(jobUninstallRun, "正在卸载 "+target.Name+"…", 1)
	home := a.home
	trashFn := a.trash
	go func() {
		r := uninstaller.Remove(ctx, home, target, permanent, trashFn)
		a.done <- completion{kind: jobUninstallRun, uninstallRes: r, canceled: ctx.Err() != nil}
	}()
}

func (a *app) scanPurge() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobPurgeScan, "正在扫描项目构建产物…", 1)
	home := a.home
	go func() {
		r, err := purge.Scan(ctx, home, nil, time.Now())
		a.done <- completion{kind: jobPurgeScan, purgeScan: r, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) runPurge() {
	if a.job != jobIdle {
		return
	}
	var sel []purge.Artifact
	for _, it := range a.purgeItems {
		if it.Selected {
			sel = append(sel, it)
		}
	}
	if len(sel) == 0 {
		return
	}
	ctx := a.startJob(jobPurgeRun, "正在永久清理构建产物…", len(sel))
	home := a.home
	go func() {
		r := purge.Clean(ctx, home, sel, func(i int) { a.progress.Store(int64(i)) })
		a.done <- completion{kind: jobPurgeRun, purgeRes: r, canceled: ctx.Err() != nil}
	}()
}

func (a *app) scanInstallers() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobInstallerScan, "正在扫描残留安装包…", 1)
	home := a.home
	go func() {
		r, err := installer.Scan(ctx, home, nil)
		a.done <- completion{kind: jobInstallerScan, instScan: r, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) runInstallers() {
	if a.job != jobIdle {
		return
	}
	var sel []installer.Package
	for _, it := range a.instItems {
		if it.Selected {
			sel = append(sel, it)
		}
	}
	if len(sel) == 0 {
		return
	}
	ctx := a.startJob(jobInstallerRun, "正在删除所选安装包…", len(sel))
	home := a.home
	go func() {
		r := installer.Remove(ctx, home, sel, func(i int) { a.progress.Store(int64(i)) })
		a.done <- completion{kind: jobInstallerRun, instRes: r, canceled: ctx.Err() != nil}
	}()
}

func (a *app) scanAgents() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobAgentsScan, "正在归类 AI 助手文件…", 1)
	home := a.home
	go func() {
		r, err := agents.Scan(ctx, home, time.Now())
		a.done <- completion{kind: jobAgentsScan, agentsScan: r, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

// runAgents clears the chosen agent files. Logs and caches are removed
// outright; sessions, snapshots and generated files go to the Trash unless
// permanent is set.
func (a *app) runAgents(permanent bool) {
	if a.job != jobIdle {
		return
	}
	var sel []agents.Item
	for _, it := range a.agentItems {
		if it.Selected && !it.ReadOnly {
			sel = append(sel, it)
		}
	}
	if len(sel) == 0 {
		return
	}
	ctx := a.startJob(jobAgentsRun, "正在清理 AI 助手文件…", len(sel))
	home, trash := a.home, a.trash
	go func() {
		r := agents.Clean(ctx, home, sel, agents.CleanOptions{Permanent: permanent, TrashFn: trash}, func(i int) { a.progress.Store(int64(i)) })
		a.done <- completion{kind: jobAgentsRun, agentsRes: r, agentsPerm: permanent, canceled: ctx.Err() != nil}
	}()
}

// agentPicked sums the chosen agent items: how many, how much, and how much
// of that is the user's own data rather than something rebuilt on demand.
func (a *app) agentPicked() (count int, bytes, keepsake int64) {
	for _, it := range a.agentItems {
		if !it.Selected || it.ReadOnly {
			continue
		}
		count++
		bytes += it.Bytes
		if !it.Kind.Rebuildable() {
			keepsake += it.Bytes
		}
	}
	return
}

func (a *app) scanAnalyze(target string) {
	if a.job != jobIdle {
		return
	}
	if target == "" {
		target = analyzer.FullDiskRootPath
	}
	a.analyzeTarget = target
	ctx := a.startJob(jobAnalyzeScan, "正在扫描磁盘…", 1)
	home := a.home
	go func() {
		var rep analyzer.Report
		var err error
		if target == analyzer.FullDiskRootPath {
			rep, err = analyzer.ScanFullDisk(ctx, home, func(n int64) { a.progress.Store(n) })
		} else {
			rep, err = analyzer.Scan(ctx, target, func(n int64) { a.progress.Store(n) })
		}
		a.done <- completion{kind: jobAnalyzeScan, analyzeRep: rep, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) deleteAnalyzedPath(target string, size int64, permanent bool) {
	if target == "" || a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobAnalyzeDelete, "正在删除 "+filepath.Base(target)+"…", 1)
	trashFn := a.trash
	go func() {
		err := analyzer.Remove(ctx, target, permanent, trashFn)
		comp := completion{kind: jobAnalyzeDelete, err: err, canceled: errors.Is(err, context.Canceled)}
		comp.analyzeDel.path = target
		comp.analyzeDel.size = size
		comp.analyzeDel.count = 1
		comp.analyzeDel.perm = permanent
		a.done <- comp
	}()
}

func (a *app) deleteAnalyzeBatch(permanent bool) {
	if len(a.analyzeSelected) == 0 || a.job != jobIdle {
		return
	}
	paths := make([]string, 0, len(a.analyzeSelected))
	var total int64
	for p, sz := range a.analyzeSelected {
		paths = append(paths, p)
		total += sz
	}
	ctx := a.startJob(jobAnalyzeBatchDelete, fmt.Sprintf("正在批量删除 %d 项…", len(paths)), len(paths))
	trashFn := a.trash
	go func() {
		removed, issues := analyzer.RemoveMany(ctx, paths, permanent, trashFn)
		comp := completion{kind: jobAnalyzeBatchDelete, canceled: ctx.Err() != nil}
		comp.analyzeDel.count = removed
		comp.analyzeDel.size = total
		comp.analyzeDel.perm = permanent
		comp.analyzeDel.issues = issues
		a.done <- comp
	}()
}

// pruneAnalyzed updates the cached analyzer report in place after a delete, so the
// user keeps their drill-down position instead of waiting for a full rescan that
// would also send them back to the root. Only paths that are really gone are pruned.
func (a *app) pruneAnalyzed(deleted map[string]int64) {
	root := a.analyzeReport.Root
	if root == nil || len(deleted) == 0 {
		return
	}
	paths := make([]string, 0, len(deleted))
	for p := range deleted {
		if _, err := os.Lstat(p); err == nil {
			continue // still on disk: the delete failed or was canceled for this item
		}
		paths = append(paths, p)
	}
	// Parents first, so a child selected together with its parent is not subtracted twice.
	slices.SortFunc(paths, func(x, y string) int { return len(x) - len(y) })
	var gone []string
	for _, p := range paths {
		covered := slices.ContainsFunc(gone, func(g string) bool {
			return strings.HasPrefix(p, g+string(filepath.Separator))
		})
		if covered {
			continue
		}
		bytes, files := analyzer.PruneNode(root, p, deleted[p])
		a.analyzeReport.TotalBytes = max(0, a.analyzeReport.TotalBytes-bytes)
		a.analyzeReport.TotalFiles = max(0, a.analyzeReport.TotalFiles-files)
		gone = append(gone, p)
	}
	if len(gone) == 0 {
		return
	}
	a.analyzeReport.LargeFiles = analyzer.PruneLargeFiles(a.analyzeReport.LargeFiles, gone)

	// Stay where the user was; step up only if the folder being viewed was itself deleted.
	for cur := a.analyzeCurPath; analyzer.FindNode(root, cur) == nil; {
		parent := filepath.Dir(cur)
		if parent == cur || cur == "" {
			cur = a.analyzeReport.RootPath
		} else {
			cur = parent
		}
		a.analyzeCurPath = cur
		if cur == a.analyzeReport.RootPath {
			break
		}
	}
	a.analyzeHoverName, a.analyzeHoverPath = "", ""

	a.refreshDisk()
	if a.analyzeReport.FullDisk && a.total > 0 {
		a.analyzeReport.DiskTotal = a.total
		a.analyzeReport.DiskFree = a.free
	}
}

func (a *app) scanExternalVolume(volPath string) {
	if volPath == "" || a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobExtVolScan, "正在扫描外接卷 "+filepath.Base(volPath)+"…", 1)
	home := a.home
	go func() {
		items, err := cleaner.ScanExternalVolume(ctx, home, volPath)
		a.done <- completion{kind: jobExtVolScan, extVolItems: items, extVolPath: volPath, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) toggleTouchID() {
	if a.job != jobIdle {
		return
	}
	target := !a.touchIDEnabled
	lbl := "正在启用终端 sudo Touch ID…"
	if !target {
		lbl = "正在关闭终端 sudo Touch ID…"
	}
	ctx := a.startJob(jobTouchID, lbl, 1)
	go func() {
		err := touchid.SetEnabled(ctx, target)
		a.done <- completion{kind: jobTouchID, touchIDOn: target, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) diagnoseOptimize() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobOptimizeDiagnose, "正在诊断系统维护项…", 1)
	home := a.home
	go func() {
		tasks := optimizer.Diagnose(ctx, home)
		a.done <- completion{kind: jobOptimizeDiagnose, optTasks: tasks, canceled: ctx.Err() != nil}
	}()
}

func (a *app) runOptimize() {
	if a.job != jobIdle {
		return
	}
	tasks := slices.Clone(a.optTasks)
	ctx := a.startJob(jobOptimizeRun, "正在执行系统维护…", len(tasks))
	home := a.home
	go func() {
		r := optimizer.Run(ctx, home, tasks, func(i int, _ string) { a.progress.Store(int64(i)) })
		a.done <- completion{kind: jobOptimizeRun, optRes: r, canceled: ctx.Err() != nil}
	}()
}

func (a *app) scanStartup() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobStartupScan, "正在扫描开机启动项与后台服务…", 1)
	home := a.home
	go func() {
		r, err := startup.Scan(ctx, home)
		var icons map[string]*ui.Bitmap
		if err == nil && len(r.Items) > 0 {
			paths := make([]string, 0, len(r.Items))
			for _, it := range r.Items {
				if ap := startupIconAppPath(it); ap != "" {
					paths = append(paths, ap)
				}
			}
			icons = preloadAppIcons(ctx, paths)
		}
		a.done <- completion{kind: jobStartupScan, startupScan: r, appIcons: icons, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func preloadAppIcons(ctx context.Context, paths []string) map[string]*ui.Bitmap {
	if !isDarwin() || len(paths) == 0 {
		return nil
	}
	icons := make(map[string]*ui.Bitmap, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		if ctx.Err() != nil {
			break
		}
		clean := filepath.Clean(raw)
		if clean == "" || !strings.HasSuffix(strings.ToLower(clean), ".app") || seen[clean] {
			continue
		}
		seen[clean] = true
		if pngData := appicon.ExtractAppPNG(ctx, clean); len(pngData) > 0 {
			if bmp, err := ui.DecodeBitmapScaled(pngData, 96); err == nil && bmp != nil {
				icons[clean] = bmp
			}
		}
	}
	return icons
}

func (a *app) mergeAppIcons(icons map[string]*ui.Bitmap) {
	for p, bmp := range icons {
		clean := filepath.Clean(p)
		a.appIcons[clean] = bmp
		a.appIconRequested[clean] = true
	}
}

func (a *app) ensureAppIndex() {
	if a.appIndexStarted || !isDarwin() {
		return
	}
	a.appIndexStarted = true
	home := a.home
	go func() {
		idx := appicon.BuildIndex(context.Background(), home)
		select {
		case a.appIndexCh <- idx:
		default:
		}
	}()
}

func (a *app) appIconForBundle(appPath string) *ui.Bitmap {
	if appPath == "" {
		return nil
	}
	clean := filepath.Clean(appPath)
	if bmp, ok := a.appIcons[clean]; ok {
		return bmp
	}
	if !isDarwin() || !strings.HasSuffix(strings.ToLower(clean), ".app") {
		return nil
	}
	if a.appIconRequested[clean] {
		return nil
	}
	a.appIconRequested[clean] = true
	a.appIconInFlight.Add(1)
	go func(p string) {
		defer a.appIconInFlight.Add(-1)
		a.appIconSem <- struct{}{}
		defer func() { <-a.appIconSem }()
		var bmp *ui.Bitmap
		if pngData := appicon.ExtractAppPNG(context.Background(), p); len(pngData) > 0 {
			if decoded, err := ui.DecodeBitmapScaled(pngData, 96); err == nil {
				bmp = decoded
			}
		}
		a.appIconCh <- appIconResult{path: p, bmp: bmp}
	}(clean)
	return nil
}

func (a *app) appIconForPath(p string) *ui.Bitmap {
	if p == "" {
		return nil
	}
	a.ensureAppIndex()
	if ap := a.appIndex.MatchPath(p); ap != "" {
		return a.appIconForBundle(ap)
	}
	return nil
}

func (a *app) appIconForProcess(procName string) *ui.Bitmap {
	if procName == "" {
		return nil
	}
	a.ensureAppIndex()
	if ap := a.appIndex.MatchProcess(procName); ap != "" {
		return a.appIconForBundle(ap)
	}
	return nil
}

func startupIconAppPath(it startup.Item) string {
	if it.OwnerPath != "" && strings.HasSuffix(strings.ToLower(it.OwnerPath), ".app") {
		return it.OwnerPath
	}
	if ap := startup.AppBundleFromPath(it.Program); ap != "" {
		return ap
	}
	if ap := startup.AppBundleFromPath(it.Path); ap != "" {
		return ap
	}
	return ""
}

func (a *app) startupIconFor(it startup.Item) *ui.Bitmap {
	if ap := startupIconAppPath(it); ap != "" {
		return a.appIconForBundle(ap)
	}
	return nil
}

func (a *app) toggleStartupItem(it startup.Item, enable bool) {
	if a.job != jobIdle || !it.CanToggle || it.ManagedBySystem {
		return
	}
	lbl := "正在禁用启动项 " + it.Name + "…"
	if enable {
		lbl = "正在启用启动项 " + it.Name + "…"
	}
	ctx := a.startJob(jobStartupToggle, lbl, 1)
	home := a.home
	go func() {
		err := startup.SetEnabled(ctx, home, it, enable)
		a.done <- completion{
			kind:          jobStartupToggle,
			startupTarget: it,
			startupEnable: enable,
			err:           err,
			canceled:      errors.Is(err, context.Canceled) || errors.Is(err, priv.ErrCanceled),
		}
	}()
}

func (a *app) removeStartupItem(it startup.Item, permanent bool) {
	if a.job != jobIdle || !it.CanRemove || it.ManagedBySystem {
		return
	}
	ctx := a.startJob(jobStartupRemove, "正在移除启动项 "+it.Name+"…", 1)
	home := a.home
	trashFn := a.trash
	go func() {
		err := startup.Remove(ctx, home, it, permanent, trashFn)
		a.done <- completion{
			kind:          jobStartupRemove,
			startupTarget: it,
			startupPerm:   permanent,
			err:           err,
			canceled:      errors.Is(err, context.Canceled) || errors.Is(err, priv.ErrCanceled),
		}
	}()
}

func (a *app) startupStats() (total, enabled, running, missing int) {
	total = len(a.startupItems)
	for _, it := range a.startupItems {
		if it.Enabled {
			enabled++
		}
		if it.Running {
			running++
		}
		if it.MissingProgram {
			missing++
		}
	}
	return
}

func (a *app) scanSlim() {
	if a.job != jobIdle {
		return
	}
	ctx := a.startJob(jobSlimScan, "正在扫描通用架构应用…", 1)
	home := a.home
	go func() {
		r, err := slimmer.Scan(ctx, home, nil)
		var icons map[string]*ui.Bitmap
		if err == nil {
			paths := make([]string, 0, len(r.Candidates)+len(r.Skipped))
			for _, c := range r.Candidates {
				paths = append(paths, c.Path)
			}
			for _, sk := range r.Skipped {
				paths = append(paths, sk.Path)
			}
			icons = preloadAppIcons(ctx, paths)
		}
		a.done <- completion{kind: jobSlimScan, slimScan: r, appIcons: icons, err: err, canceled: errors.Is(err, context.Canceled)}
	}()
}

func (a *app) runSlim() {
	if a.job != jobIdle {
		return
	}
	var sel []slimmer.Candidate
	for _, c := range a.slimResult.Candidates {
		if c.Selected {
			sel = append(sel, c)
		}
	}
	if len(sel) == 0 {
		return
	}
	ctx := a.startJob(jobSlimRun, "正在校验并瘦身应用…", len(sel))
	home := a.home
	trashFn := a.trash
	go func() {
		r := slimmer.Slim(ctx, home, sel, trashFn, func(i int, _ string) { a.progress.Store(int64(i)) })
		a.done <- completion{kind: jobSlimRun, slimRes: r, canceled: ctx.Err() != nil}
	}()
}

func (a *app) pollStatusAsync() {
	if !a.statusPolling.CompareAndSwap(false, true) {
		return
	}
	home := a.home
	col := a.statusCollector
	go func() {
		defer a.statusPolling.Store(false)
		snap := col.Collect(context.Background(), home)
		select {
		case a.statusCh <- snap:
		default:
		}
	}()
}

func (a *app) poll() {
	// Drain async app companion-file inspection results
	for {
		select {
		case res := <-a.appInspectCh:
			if a.inspectingAppPath == res.path {
				a.inspectingAppPath = ""
			}
			for i := range a.apps {
				if a.apps[i].Path == res.path {
					a.apps[i] = res.app
					break
				}
			}
		default:
			goto drainedInspect
		}
	}
drainedInspect:

	// Drain installed app index & on-demand icon decode results
	select {
	case idx := <-a.appIndexCh:
		a.appIndex = idx
	default:
	}
	for {
		select {
		case res := <-a.appIconCh:
			a.appIcons[res.path] = res.bmp
		default:
			goto drainedIcons
		}
	}
drainedIcons:

	// Poll live status channel
	select {
	case snap := <-a.statusCh:
		a.statusSnap = snap
		a.statusHasSnap = true
		a.statusLastPoll = time.Now()
		a.total = int64(snap.DiskTotal)
		a.free = int64(snap.DiskFree)
	default:
	}

	if a.page == statusPage && (!a.statusHasSnap || time.Since(a.statusLastPoll) >= 2*time.Second) {
		a.pollStatusAsync()
	}

	if a.job == jobIdle {
		return
	}
	select {
	case r := <-a.done:
		a.finishJob(r)
	default:
	}
}

func (a *app) finishJob(r completion) {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.job = jobIdle
	a.jobLabel = ""
	quiet := a.quietRescan
	a.quietRescan = false

	if r.canceled && r.err != nil {
		a.showToast("已取消当前操作", false, 2800*time.Millisecond)
		return
	}
	if r.err != nil {
		a.showError(jobFailureTitle(r.kind)+"："+r.err.Error(), 5*time.Second)
		return
	}

	switch r.kind {
	case jobCleanScan:
		a.scanned = true
		a.cleanReview = false
		a.cleanDone = cleanDone{}
		a.heroFresh = true
		a.cleanDataRev++
		a.groups = [cleaner.CategoryCount]group{}
		a.issues = r.cleanScan.Issues
		a.cleanSkipped = r.cleanScan.Skipped
		for i, items := range r.cleanScan.Items {
			g := &a.groups[i]
			g.files = make([]row, len(items))
			for j, it := range items {
				g.files[j] = row{Item: it}
				g.bytes += it.Bytes
			}
		}
		cnt, sz, _, _ := a.cleanTotals()
		a.recordEvent(history.Entry{Module: "clean", Action: "扫描文件", Count: cnt, Bytes: sz, Issues: len(a.issues)})
		if cnt > 0 {
			a.showToast(fmt.Sprintf("深度扫描完成 · 发现 %d 项（%s）", cnt, units.BytesSI(sz)), true, 3600*time.Millisecond)
		} else {
			a.showToast("系统很整洁 · 未发现可清理文件", true, 3200*time.Millisecond)
		}

	case jobCleanRun:
		a.cleanDataRev++
		a.issues = r.cleanMove.Issues
		for i := range a.groups {
			g := &a.groups[i]
			g.files = slices.DeleteFunc(g.files, func(f row) bool {
				if r.cleanMove.Moved[f.Path] {
					g.bytes -= f.Bytes
					if f.chosen {
						g.picked--
						g.pickedBytes -= f.Bytes
					}
					return true
				}
				return false
			})
		}
		cnt := len(r.cleanMove.Moved)
		action := "深度清理"
		if !a.cleanPermanent {
			action = "移入废纸篓"
		}
		a.recordEvent(history.Entry{
			Module:    "clean",
			Action:    action,
			Count:     cnt,
			Bytes:     r.cleanMove.Bytes,
			Issues:    len(a.issues),
			Canceled:  r.canceled,
			Permanent: a.cleanPermanent,
		})
		if cnt > 0 && a.page == cleanPage {
			// The page itself reports it: the ring gives the space back.
			a.cleanDone = cleanDone{show: true, count: cnt, bytes: r.cleanMove.Bytes, permanent: a.cleanPermanent}
			a.heroFresh = true
		} else {
			a.showToast(fmt.Sprintf("已清理 %d 项，释放 %s", cnt, units.BytesSI(r.cleanMove.Bytes)), !r.canceled && cnt > 0, 4200*time.Millisecond)
		}

	case jobUninstallScan:
		a.appsScanned = true
		a.apps = r.apps
		a.mergeAppIcons(r.appIcons)
		if len(a.apps) > 0 {
			a.selectedAppIdx = 0
			a.inspectAppAsync(0)
		} else {
			a.selectedAppIdx = -1
		}
		a.showToast(fmt.Sprintf("已扫描 %d 个应用程序", len(a.apps)), true, 2800*time.Millisecond)

	case jobUninstallRun:
		a.issues = r.uninstallRes.Issues
		removedName := ""
		if a.selectedAppIdx >= 0 && a.selectedAppIdx < len(a.apps) {
			removedName = a.apps[a.selectedAppIdx].Name
			if r.uninstallRes.Removed > 0 {
				a.apps = slices.Delete(a.apps, a.selectedAppIdx, a.selectedAppIdx+1)
				if a.selectedAppIdx >= len(a.apps) {
					a.selectedAppIdx = len(a.apps) - 1
				}
				if a.selectedAppIdx >= 0 {
					a.inspectAppAsync(a.selectedAppIdx)
				}
			}
		}
		a.recordEvent(history.Entry{
			Module:    "uninstall",
			Action:    "卸载应用",
			Detail:    removedName,
			Count:     r.uninstallRes.Removed,
			Bytes:     r.uninstallRes.Bytes,
			Issues:    len(a.issues),
			Permanent: a.confirmPerm,
		})
		if r.uninstallRes.Removed > 0 {
			a.showToast(fmt.Sprintf("已卸载 %s，释放 %s", removedName, units.BytesSI(r.uninstallRes.Bytes)), true, 4000*time.Millisecond)
		} else if len(a.issues) > 0 {
			a.showError(a.issues[0], 5*time.Second)
		}

	case jobPurgeScan:
		a.purgeScanned = true
		a.purgeItems = r.purgeScan.Artifacts
		a.purgeRoots = r.purgeScan.Roots
		a.issues = r.purgeScan.Issues
		var total int64
		for _, it := range a.purgeItems {
			total += it.Bytes
		}
		a.showToast(fmt.Sprintf("发现 %d 个构建产物（共 %s）", len(a.purgeItems), units.BytesSI(total)), true, 3200*time.Millisecond)

	case jobPurgeRun:
		a.issues = r.purgeRes.Issues
		a.purgeItems = slices.DeleteFunc(a.purgeItems, func(it purge.Artifact) bool {
			return r.purgeRes.Removed[it.Path]
		})
		cnt := len(r.purgeRes.Removed)
		a.recordEvent(history.Entry{
			Module:    "purge",
			Action:    "清理构建产物",
			Count:     cnt,
			Bytes:     r.purgeRes.Bytes,
			Issues:    len(a.issues),
			Canceled:  r.canceled,
			Permanent: true,
		})
		a.showToast(fmt.Sprintf("已永久清理 %d 个产物，释放 %s", cnt, units.BytesSI(r.purgeRes.Bytes)), cnt > 0, 4000*time.Millisecond)

	case jobAgentsScan:
		a.agentsScanned = true
		a.agentItems = r.agentsScan.Items
		a.issues = r.agentsScan.Issues
		var total int64
		for _, it := range a.agentItems {
			total += it.Bytes
		}
		if len(a.agentItems) > 0 {
			a.showToast(fmt.Sprintf("归类完成 · %d 项（共 %s）", len(a.agentItems), units.BytesSI(total)), true, 3200*time.Millisecond)
		}

	case jobAgentsRun:
		a.issues = r.agentsRes.Issues
		a.agentItems = slices.DeleteFunc(a.agentItems, func(it agents.Item) bool {
			return r.agentsRes.Removed[it.Path]
		})
		cnt := len(r.agentsRes.Removed)
		a.recordEvent(history.Entry{
			Module:    "agents",
			Action:    "清理 AI 助手文件",
			Count:     cnt,
			Bytes:     r.agentsRes.Bytes,
			Issues:    len(a.issues),
			Canceled:  r.canceled,
			Permanent: r.agentsPerm,
		})
		if cnt > 0 {
			a.showToast(fmt.Sprintf("已清理 %d 项，释放 %s", cnt, units.BytesSI(r.agentsRes.Bytes)), true, 4000*time.Millisecond)
		} else if len(a.issues) > 0 {
			a.showError(a.issues[0], 5*time.Second)
		}

	case jobInstallerScan:
		a.instScanned = true
		a.instItems = r.instScan.Packages
		a.issues = r.instScan.Issues
		var total int64
		for _, it := range a.instItems {
			total += it.Bytes
		}
		a.showToast(fmt.Sprintf("发现 %d 个残留安装包（共 %s）", len(a.instItems), units.BytesSI(total)), true, 3200*time.Millisecond)

	case jobInstallerRun:
		a.issues = r.instRes.Issues
		a.instItems = slices.DeleteFunc(a.instItems, func(it installer.Package) bool {
			return r.instRes.Removed[it.Path]
		})
		cnt := len(r.instRes.Removed)
		a.recordEvent(history.Entry{
			Module:    "installer",
			Action:    "清理安装包",
			Count:     cnt,
			Bytes:     r.instRes.Bytes,
			Issues:    len(a.issues),
			Canceled:  r.canceled,
			Permanent: true,
		})
		a.showToast(fmt.Sprintf("已删除 %d 个安装包，释放 %s", cnt, units.BytesSI(r.instRes.Bytes)), cnt > 0, 4000*time.Millisecond)

	case jobAnalyzeScan:
		a.analyzeScanned = true
		a.analyzeReport = r.analyzeRep
		a.analyzeCurPath = r.analyzeRep.RootPath
		a.analyzeHoverName = ""
		a.analyzeHoverPath = ""
		if r.analyzeRep.DiskTotal > 0 {
			a.total = r.analyzeRep.DiskTotal
			a.free = r.analyzeRep.DiskFree
		}
		clear(a.analyzeSelected)
		a.showToast(fmt.Sprintf("扫描完成 · %s（%.1fs）", units.BytesSI(r.analyzeRep.TotalBytes), r.analyzeRep.Duration.Seconds()), true, 2800*time.Millisecond)

	case jobAnalyzeDelete:
		delete(a.analyzeSelected, r.analyzeDel.path)
		action := "移入废纸篓"
		if r.analyzeDel.perm {
			action = "永久删除"
		}
		a.recordEvent(history.Entry{
			Module:    "analyze",
			Action:    "磁盘分析 · " + action,
			Detail:    filepath.Base(r.analyzeDel.path),
			Count:     1,
			Bytes:     r.analyzeDel.size,
			Permanent: r.analyzeDel.perm,
		})
		a.showToast(fmt.Sprintf("已%s %s（%s）", action, filepath.Base(r.analyzeDel.path), units.BytesSI(r.analyzeDel.size)), true, 3200*time.Millisecond)
		a.pruneAnalyzed(map[string]int64{r.analyzeDel.path: r.analyzeDel.size})

	case jobAnalyzeBatchDelete:
		a.pruneAnalyzed(a.analyzeSelected)
		clear(a.analyzeSelected)
		a.issues = r.analyzeDel.issues
		action := "移入废纸篓"
		if r.analyzeDel.perm {
			action = "永久删除"
		}
		a.recordEvent(history.Entry{
			Module:    "analyze",
			Action:    "磁盘分析批量" + action,
			Count:     r.analyzeDel.count,
			Bytes:     r.analyzeDel.size,
			Issues:    len(a.issues),
			Permanent: r.analyzeDel.perm,
		})
		a.showToast(fmt.Sprintf("已批量%s %d 项（%s）", action, r.analyzeDel.count, units.BytesSI(r.analyzeDel.size)), r.analyzeDel.count > 0, 3600*time.Millisecond)

	case jobExtVolScan:
		a.scanned = true
		a.cleanDataRev++
		g := &a.groups[cleaner.TrashMeta]
		existing := make(map[string]bool, len(g.files))
		for _, f := range g.files {
			existing[f.Path] = true
		}
		added := 0
		var addedBytes int64
		for _, it := range r.extVolItems {
			if existing[it.Path] {
				continue
			}
			g.files = append(g.files, row{Item: it})
			g.bytes += it.Bytes
			added++
			addedBytes += it.Bytes
		}
		a.cleanCat = cleaner.TrashMeta
		if added > 0 {
			a.showToast(fmt.Sprintf("外接卷 %s 发现 %d 项元数据（%s）", filepath.Base(r.extVolPath), added, units.BytesSI(addedBytes)), true, 3500*time.Millisecond)
		} else {
			a.showToast(fmt.Sprintf("外接卷 %s 很整洁，未发现可清理元数据", filepath.Base(r.extVolPath)), true, 3000*time.Millisecond)
		}

	case jobTouchID:
		a.touchIDEnabled = touchid.IsEnabled()
		if a.touchIDEnabled {
			a.showToast("已开启终端 sudo Touch ID 认证", true, 3200*time.Millisecond)
		} else {
			a.showToast("已关闭终端 sudo Touch ID 认证", true, 3200*time.Millisecond)
		}

	case jobOptimizeDiagnose:
		a.optDiagnosed = true
		a.optTasks = r.optTasks

	case jobOptimizeRun:
		a.optTasks = r.optRes.Tasks
		a.issues = r.optRes.Issues
		a.recordEvent(history.Entry{
			Module: "optimize",
			Action: "系统优化维护",
			Detail: fmt.Sprintf("完成 %d 项，跳过 %d 项", r.optRes.Applied, r.optRes.Skipped),
			Count:  r.optRes.Applied,
			Issues: len(a.issues),
		})
		a.showToast(fmt.Sprintf("优化完成 · 执行 %d 项，跳过 %d 项", r.optRes.Applied, r.optRes.Skipped), r.optRes.Failed == 0, 4000*time.Millisecond)

	case jobStartupScan:
		a.startupScanned = true
		a.startupItems = r.startupScan.Items
		a.mergeAppIcons(r.appIcons)
		if len(r.startupScan.Issues) > 0 {
			a.issues = r.startupScan.Issues
		}
		total, enabled, _, missing := a.startupStats()
		if quiet {
			// Refresh after a toggle: keep the "已启用/已禁用" toast the user is reading.
		} else if missing > 0 {
			a.showToast(fmt.Sprintf("已扫描 %d 个启动项（%d 个已启用，%d 个目标程序缺失）", total, enabled, missing), true, 3600*time.Millisecond)
		} else {
			a.showToast(fmt.Sprintf("已扫描 %d 个启动项（%d 个已启用）", total, enabled), true, 2800*time.Millisecond)
		}

	case jobStartupToggle:
		act := "禁用启动项"
		if r.startupEnable {
			act = "启用启动项"
		}
		a.recordEvent(history.Entry{
			Module: "startup",
			Action: act,
			Detail: r.startupTarget.Name + " (" + r.startupTarget.Label + ")",
			Count:  1,
		})
		for i := range a.startupItems {
			if a.startupItems[i].ID == r.startupTarget.ID {
				a.startupItems[i].Enabled = r.startupEnable
				if !r.startupEnable {
					a.startupItems[i].Running = false
					a.startupItems[i].PID = 0
				}
				break
			}
		}
		a.showToast(fmt.Sprintf("已%s「%s」", strings.TrimSuffix(act, "启动项"), r.startupTarget.Name), true, 2800*time.Millisecond)
		a.quietRescan = true
		a.scanStartup()

	case jobStartupRemove:
		a.startupRemoveItem = nil
		a.startupItems = slices.DeleteFunc(a.startupItems, func(it startup.Item) bool {
			return it.ID == r.startupTarget.ID
		})
		act := "移除启动项"
		if r.startupTarget.Kind != startup.KindLoginItem && !r.startupPerm {
			act = "移入" + trashName() + "（启动项）"
		}
		a.recordEvent(history.Entry{
			Module:    "startup",
			Action:    act,
			Detail:    r.startupTarget.Name + " (" + r.startupTarget.Label + ")",
			Count:     1,
			Permanent: r.startupPerm,
		})
		a.showToast(fmt.Sprintf("已停止并移除启动项「%s」", r.startupTarget.Name), true, 3200*time.Millisecond)

	case jobSlimScan:
		a.slimScanned = true
		a.slimResult = r.slimScan
		a.mergeAppIcons(r.appIcons)
		var total int64
		for _, c := range r.slimScan.Candidates {
			total += c.ReclaimBytes
		}
		if !quiet {
			a.showToast(fmt.Sprintf("发现 %d 个可瘦身通用应用（预计释放 %s）", len(r.slimScan.Candidates), units.BytesSI(total)), true, 3400*time.Millisecond)
		}

	case jobSlimRun:
		a.issues = r.slimRes.Issues
		a.recordEvent(history.Entry{
			Module: "slim",
			Action: "应用架构瘦身",
			Count:  r.slimRes.Slimmed,
			Bytes:  r.slimRes.Bytes,
			Issues: len(a.issues),
		})
		if r.slimRes.Slimmed > 0 {
			a.showToast(fmt.Sprintf("已瘦身 %d 个应用，释放 %s（原应用已移入废纸篓）", r.slimRes.Slimmed, units.BytesSI(r.slimRes.Bytes)), true, 4200*time.Millisecond)
			a.quietRescan = true
			a.scanSlim()
		} else if len(a.issues) > 0 {
			a.showError(a.issues[0], 5*time.Second)
		}
	}
	a.refreshDisk()
}

func (a *app) shortPath(p string) string {
	if strings.HasPrefix(p, a.home+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(p, a.home)
	}
	if p == a.home {
		return "~"
	}
	return p
}

// Helper to verify existence of a path safely.
func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
