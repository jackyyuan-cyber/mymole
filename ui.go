package main

import (
	"clearspace/internal/analyzer"
	"clearspace/internal/cleaner"
	"clearspace/internal/settings"
	"clearspace/internal/startup"
	"clearspace/internal/units"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sfsymbols"
	"github.com/egoist/mygo/ui"
)

// 余白 palette. One flat ground per appearance, monochrome surfaces laid over it as
// translucent ink, a single accent used sparingly, and an inverse pill for the one
// primary action. In dark mode the ground takes a different deep hue per section.
type macPalette struct {
	flow          *flow // the moving ground, when it is on (see ui_ground.go)
	dark          bool
	canvas        ui.Color
	canvasSubtle  ui.Color
	shell         ui.Color
	paper         ui.Color // opaque raised sheet: islands, dialogs, toasts
	sidebarFill   ui.Color // card surface
	sidebarBorder ui.Color
	sidebarActive ui.Color
	sidebarHover  ui.Color
	rowHover      ui.Color
	rowSelected   ui.Color
	separator     ui.Color
	controlFill   ui.Color
	controlBorder ui.Color
	label         ui.Color
	labelSec      ui.Color
	labelTert     ui.Color
	accent        ui.Color
	accentHover   ui.Color
	accentPressed ui.Color
	accentSoft    ui.Color
	accentText    ui.Color
	cta           ui.Color // the inverse pill: the page's single primary action
	ctaText       ui.Color
	green         ui.Color
	greenSoft     ui.Color
	amber         ui.Color
	amberSoft     ui.Color
	red           ui.Color
	redSoft       ui.Color
	shadow        ui.Color
	glassShadow   ui.Color
	backdrop      ui.Color
}

type accentPaletteSpec struct {
	id    settings.AccentPreset
	name  string
	light ui.Color
	dark  ui.Color
}

var accentSpecs = []accentPaletteSpec{
	{id: settings.AccentBlue, name: "群青", light: ui.Hex("#2B4BA8"), dark: ui.Hex("#8FA9F0")},
	{id: settings.AccentIndigo, name: "靛蓝", light: ui.Hex("#3D3F8C"), dark: ui.Hex("#A3A5EC")},
	{id: settings.AccentPurple, name: "藕紫", light: ui.Hex("#7A3470"), dark: ui.Hex("#D39AC9")},
	{id: settings.AccentTeal, name: "青碧", light: ui.Hex("#1B7269"), dark: ui.Hex("#6CCBBB")},
	{id: settings.AccentGreen, name: "松绿", light: ui.Hex("#3A7038"), dark: ui.Hex("#98C98A")},
	{id: settings.AccentOrange, name: "赭石", light: ui.Hex("#9A5A10"), dark: ui.Hex("#E6AA5E")},
	{id: settings.AccentRose, name: "朱砂", light: ui.Hex("#B83B26"), dark: ui.Hex("#F28C74")},
	{id: settings.AccentGraphite, name: "墨灰", light: ui.Hex("#4F4E4A"), dark: ui.Hex("#C9C7BF")},
}

func accentSpecFor(preset settings.AccentPreset) accentPaletteSpec {
	for _, sp := range accentSpecs {
		if sp.id == preset {
			return sp
		}
	}
	return accentSpecs[0]
}

var (
	inkColor   = ui.Hex("#161614")
	ivoryColor = ui.Hex("#FFFFFF")
)

// Sections of the app: the five tabs of the top capsule plus settings.
const (
	groupClean = iota
	groupApps
	groupOptimize
	groupAnalyze
	groupStatus
	groupSettings
	groupCount
)

// groundTints are the dark-mode grounds: each section sits on its own deep hue.
var groundTints = [groupCount]ui.Color{
	groupClean:    ui.Hex("#0B2B27"),
	groupApps:     ui.Hex("#171C47"),
	groupOptimize: ui.Hex("#3E211B"),
	groupAnalyze:  ui.Hex("#321A36"),
	groupStatus:   ui.Hex("#0D2438"),
	groupSettings: ui.Hex("#181C22"),
}

// paperTints are the light-mode grounds: the same idea, held to a whisper.
var paperTints = [groupCount]ui.Color{
	groupClean:    ui.Hex("#E8F7F1"),
	groupApps:     ui.Hex("#ECEEFD"),
	groupOptimize: ui.Hex("#FDF2E3"),
	groupAnalyze:  ui.Hex("#FCECF4"),
	groupStatus:   ui.Hex("#E6F4FC"),
	groupSettings: ui.Hex("#F1F4F5"),
}

func paletteFor(dark bool, accent settings.AccentPreset) macPalette {
	return paletteForGroup(dark, accent, groupSettings)
}

func paletteForGroup(dark bool, accent settings.AccentPreset, group int) macPalette {
	sp := accentSpecFor(accent)
	if dark {
		ground := groundTints[group]
		white := ui.Hex("#FFFFFF")
		return macPalette{
			dark:          true,
			canvas:        ground,
			canvasSubtle:  ground.Mix(white, 0.05),
			shell:         ground,
			paper:         ground.Mix(white, 0.09),
			sidebarFill:   ui.RGBA(255, 255, 255, 0.05),
			sidebarBorder: ui.RGBA(255, 255, 255, 0.07),
			sidebarActive: ui.RGBA(255, 255, 255, 0.13),
			sidebarHover:  ui.RGBA(255, 255, 255, 0.07),
			rowHover:      ui.RGBA(255, 255, 255, 0.045),
			rowSelected:   ui.RGBA(255, 255, 255, 0.085),
			separator:     ui.RGBA(255, 255, 255, 0.075),
			controlFill:   ui.RGBA(255, 255, 255, 0.075),
			controlBorder: ui.RGBA(255, 255, 255, 0.14),
			label:         ui.Hex("#F2F1EC"),
			labelSec:      ui.Hex("#B4B3AD"),
			labelTert:     ui.Hex("#93928C"),
			accent:        sp.dark,
			accentHover:   sp.dark.Mix(white, 0.18),
			accentPressed: sp.dark.Mix(inkColor, 0.16),
			accentSoft:    sp.dark.Alpha(0.15),
			accentText:    inkColor,
			cta:           ui.Hex("#F4F3EE"),
			ctaText:       ground.Mix(inkColor, 0.35),
			green:         ui.Hex("#8CCB98"),
			greenSoft:     ui.RGBA(140, 203, 152, 0.14),
			amber:         ui.Hex("#E6B05C"),
			amberSoft:     ui.RGBA(230, 176, 92, 0.14),
			red:           ui.Hex("#F08571"),
			redSoft:       ui.RGBA(240, 133, 113, 0.15),
			shadow:        ui.RGBA(0, 0, 0, 0.45),
			glassShadow:   ui.RGBA(0, 0, 0, 0.30),
			backdrop:      ui.RGBA(0, 0, 0, 0.52),
		}
	}
	return macPalette{
		dark:          false,
		canvas:        paperTints[group],
		canvasSubtle:  paperTints[group].Mix(inkColor, 0.04),
		shell:         paperTints[group],
		paper:         ui.Hex("#FFFFFF"),
		sidebarFill:   ui.RGBA(255, 255, 255, 0.74),
		sidebarBorder: ui.RGBA(22, 22, 20, 0.07),
		sidebarActive: ui.Hex("#FFFFFF"),
		sidebarHover:  ui.RGBA(22, 22, 20, 0.05),
		rowHover:      ui.RGBA(22, 22, 20, 0.035),
		rowSelected:   ui.RGBA(22, 22, 20, 0.065),
		separator:     ui.RGBA(22, 22, 20, 0.08),
		controlFill:   ui.RGBA(22, 22, 20, 0.055),
		controlBorder: ui.RGBA(22, 22, 20, 0.13),
		label:         ui.Hex("#1B1B19"),
		labelSec:      ui.Hex("#55544F"),
		labelTert:     ui.Hex("#6F6E69"),
		accent:        sp.light,
		accentHover:   sp.light.Mix(inkColor, 0.16),
		accentPressed: sp.light.Mix(inkColor, 0.30),
		accentSoft:    sp.light.Alpha(0.10),
		accentText:    ui.Hex("#FFFFFF"),
		cta:           ui.Hex("#1B1B19"),
		ctaText:       ui.Hex("#FAF9F5"),
		green:         ui.Hex("#2A7048"),
		greenSoft:     ui.RGBA(42, 112, 72, 0.11),
		amber:         ui.Hex("#8F5600"),
		amberSoft:     ui.RGBA(170, 110, 10, 0.12),
		red:           ui.Hex("#B83A26"),
		redSoft:       ui.RGBA(184, 58, 38, 0.10),
		shadow:        ui.RGBA(30, 28, 20, 0.14),
		glassShadow:   ui.RGBA(30, 28, 20, 0.10),
		backdrop:      ui.RGBA(30, 28, 20, 0.30),
	}
}

func nativeTheme(p macPalette) *ui.Theme {
	var t *ui.Theme
	if p.dark {
		t = ui.DarkTheme()
	} else {
		t = ui.LightTheme()
	}
	t.Background = p.canvas
	t.Surface = p.canvasSubtle
	t.Text = p.label
	t.TextMuted = p.labelSec
	t.Accent = p.accent
	t.AccentHover = p.accentHover
	t.AccentPressed = p.accentPressed
	t.AccentText = p.accentText
	t.Focus = p.accent.Alpha(0.55)
	t.Border = p.controlBorder
	t.Radius = 8
	t.ScrollbarStyle = ui.ScrollbarStyle{
		ThumbWidth: 5,
		TrackWidth: 11,
		Thumb:      p.label.Alpha(0.18),
		Hover:      p.label.Alpha(0.36),
		Active:     p.label.Alpha(0.52),
	}
	return t
}

type themeCacheKey struct {
	dark   bool
	accent settings.AccentPreset
	group  int
}

var cachedThemes = map[themeCacheKey]*ui.Theme{}

func themeFor(dark bool, accent settings.AccentPreset, group int) (macPalette, *ui.Theme) {
	p := paletteForGroup(dark, accent, group)
	k := themeCacheKey{dark: dark, accent: accent, group: group}
	if t, ok := cachedThemes[k]; ok {
		return p, t
	}
	t := nativeTheme(p)
	cachedThemes[k] = t
	return p, t
}

var (
	easeOutQuart = ui.CubicBezier(0.25, 1, 0.5, 1)
	easeOutExpo  = ui.CubicBezier(0.16, 1, 0.3, 1)

	animColor    = ui.Animation{Duration: 150 * time.Millisecond, Ease: easeOutQuart, Oklab: true, NonMotion: true}
	animHover    = ui.Animation{Duration: 180 * time.Millisecond, Ease: easeOutQuart}
	animPage     = ui.Animation{Duration: 200 * time.Millisecond, Ease: easeOutExpo}
	animPill     = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.05}}
	animGround   = ui.Animation{Duration: 320 * time.Millisecond, Ease: easeOutQuart, Oklab: true, NonMotion: true}
	animIsland   = ui.Animation{Spring: ui.SpringOptions{Duration: 360 * time.Millisecond, Bounce: 0.08}}
	animBar      = ui.Animation{Spring: ui.SpringOptions{Duration: 460 * time.Millisecond, Bounce: 0.0}}
	animListMove = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.0}}
	animNumber   = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.0}}

	// The hero's own motion: its parts arriving, the dial waking, a result
	// counting up with one pulse, and a clean emptying its arc into the blank.
	animRise      = ui.Animation{Spring: ui.SpringOptions{Duration: 520 * time.Millisecond, Bounce: 0.0}}
	animRing      = ui.Animation{Spring: ui.SpringOptions{Duration: 620 * time.Millisecond, Bounce: 0.12}}
	animArc       = ui.Animation{Spring: ui.SpringOptions{Duration: 900 * time.Millisecond, Bounce: 0.0}, Delay: 80 * time.Millisecond}
	animDial      = ui.Animation{Duration: 320 * time.Millisecond, Ease: easeOutQuart}
	animCount     = ui.Animation{Duration: 1300 * time.Millisecond, Ease: easeOutExpo}
	animBurst     = ui.Animation{Duration: 1100 * time.Millisecond, Ease: ui.CubicBezier(0.3, 0.5, 0.6, 1)}
	animBurstLate = ui.Animation{Duration: 1100 * time.Millisecond, Ease: ui.CubicBezier(0.3, 0.5, 0.6, 1), Delay: 900 * time.Millisecond}
	animDrain     = ui.Animation{Duration: 1200 * time.Millisecond, Ease: ui.CubicBezier(0.65, 0, 0.35, 1), Delay: 350 * time.Millisecond}
)

type navPillMatch struct{}

func label(c *ui.Context, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).TextColor(col).SingleLine()
}

func numLabel(c *ui.Context, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).TextColor(col).SingleLine().FontFeatures("tnum")
}

func rollingNum(c *ui.Context, key any, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c.Key(key), s).
		FontSize(size).
		TextColor(col).
		SingleLine().
		FontFeatures("tnum").
		ContentTransition(ui.ContentTransition{Numeric: true, Animation: &animNumber})
}

func symbol(c *ui.Context, name string, size float32, col ui.Color) ui.Element {
	return sfsymbols.Symbol(c, name).Fallback(fallbackSVG(name)).Size(size).Color(col).AccessHidden(true)
}

func appIconBox(c *ui.Context, bmp *ui.Bitmap, size, radius float32, fallbackSym string, fallbackSize float32, fg, bg ui.Color) ui.Element {
	box := ui.Box(c).Size(size, size).Radius(radius).Shrink(0).Center()
	if bmp != nil {
		box.Children(func() {
			ui.Image(c, bmp).Size(size, size).Radius(radius)
		})
	} else {
		box.Background(bg).Children(func() {
			symbol(c, fallbackSym, fallbackSize, fg)
		})
	}
	return box
}

func pillBadge(c *ui.Context, text string, fg, bg ui.Color) ui.Element {
	return ui.Box(c).Padding(2, 7).Radius(99).Background(bg).Shrink(0).Children(func() {
		label(c, text, 10, fg).FontWeight(580)
	})
}

func glassPillButton(c *ui.Context, key, name, icon string, tinted, disabled bool, p macPalette, fn func()) ui.Element {
	return glassPillButtonColor(c, key, name, icon, p.accent, tinted, disabled, p, fn)
}

// glassPillButtonColor keeps its historical name. Tinted is the primary voice: the
// inverse pill, or solid red when the tint passed in is the danger colour. Untinted
// is a quiet filled pill. Neither has a border, a gradient or a shadow.
func glassPillButtonColor(c *ui.Context, key, name, icon string, tint ui.Color, tinted, disabled bool, p macPalette, fn func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).
		Label(name).
		Height(34).
		Shrink(0).
		Padding(0, 16).
		Radius(17).
		Gap(6).
		Center().
		Disabled(disabled)
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	hov, prs := b.Hovered() && !disabled, b.Pressed() && !disabled
	fg, bg := p.label, p.controlFill
	switch {
	case disabled:
		fg = p.labelTert
	case tinted:
		bg, fg = p.cta, p.ctaText
		if tint == p.red {
			bg, fg = p.red, p.accentText
		}
		if prs {
			bg = bg.Mix(p.canvas, 0.26)
		} else if hov {
			bg = bg.Mix(p.canvas, 0.13)
		}
	case prs:
		bg = p.label.Alpha(0.15)
	case hov:
		bg = p.label.Alpha(0.10)
	}
	b.Background(b.AnimateColor("bg", bg, animColor))
	scale := float32(1)
	if prs {
		scale = 0.97
	}
	b.AnimatePose(ui.Pose{Scale: scale}, animHover)
	b.Children(func() {
		if icon != "" {
			symbol(c, icon, 12.5, fg)
		}
		label(c, name, 12.5, fg).FontWeight(590)
	}).OnClick(fn)
	return b
}

// jobProgress describes the running job for whichever surface is reporting it:
// the line of text, the percentage, and whether that percentage is real.
// Jobs that cannot measure themselves report known=false and are drawn as a sweep,
// never as a bar parked at an invented value.
func (a *app) jobProgress() (msg string, pct float32, known bool) {
	msg = a.jobLabel
	switch {
	case a.job == jobCleanScan:
		idx := int(a.progress.Load())
		if idx >= 0 && idx < len(cleaner.Categories) {
			msg = "正在扫描 · " + cleaner.Categories[idx].Name
		}
		return msg, float32(idx+1) / float32(cleaner.CategoryCount) * 100, true
	case a.job == jobAnalyzeScan:
		if n := a.progress.Load(); n > 0 {
			msg = fmt.Sprintf("正在分析磁盘 · 已扫描 %d 个文件…", n)
		}
		return msg, 0, false
	case a.progressMax > 1:
		cur := int(a.progress.Load()) + 1
		if cur > a.progressMax {
			cur = a.progressMax
		}
		return fmt.Sprintf("%s（%d / %d）", a.jobLabel, cur, a.progressMax), float32(cur) / float32(a.progressMax) * 100, true
	}
	return msg, 0, false
}

// heroJob is the job the current page's hero starts, or jobIdle when the page
// already shows results. While that job runs the hero reports it, so the bottom
// island and the sub bar stay out of the way.
func (a *app) heroJob() int {
	switch a.page {
	case cleanPage:
		if !a.scanned {
			return jobCleanScan
		}
	case uninstallPage:
		if !a.appsScanned {
			return jobUninstallScan
		}
	case purgePage:
		if !a.purgeScanned {
			return jobPurgeScan
		}
	case installerPage:
		if !a.instScanned {
			return jobInstallerScan
		}
	case agentsPage:
		if !a.agentsScanned {
			return jobAgentsScan
		}
	case analyzePage:
		if !a.analyzeScanned {
			return jobAnalyzeScan
		}
	case optimizePage:
		if !a.optDiagnosed {
			return jobOptimizeDiagnose
		}
	case startupPage:
		if !a.startupScanned {
			return jobStartupScan
		}
	case slimPage:
		if !a.slimScanned {
			return jobSlimScan
		}
	}
	return jobIdle
}

func (a *app) triggerCurrentScan() {
	switch a.page {
	case cleanPage:
		a.scanClean()
	case uninstallPage:
		a.scanApps()
	case purgePage:
		a.scanPurge()
	case installerPage:
		a.scanInstallers()
	case agentsPage:
		a.scanAgents()
	case analyzePage:
		a.scanAnalyze(analyzer.FullDiskRootPath)
	case optimizePage:
		a.diagnoseOptimize()
	case startupPage:
		a.scanStartup()
	case slimPage:
		a.scanSlim()
	case statusPage:
		a.pollStatusAsync()
	case settingsPage:
		a.refreshPermissions()
		a.showToast("已刷新系统权限状态", true, 2200*time.Millisecond)
	}
	// Rules, history and issues have nothing to rescan: ⌘R does nothing there
	// rather than starting a deep-clean scan on a page the user is not looking at.
}

func (a *app) toolbarHeading() (string, string) {
	switch a.page {
	case cleanPage:
		if a.scanned {
			return "深度清理", "" // the list's own masthead carries the figures
		}
		return "深度清理", fmt.Sprintf("全量 8 类扫描 · 保留近 %d 天文件", a.retentionDays)
	case uninstallPage:
		if a.appsScanned {
			return "应用卸载", "" // the count sits beside the page's name
		}
		return "应用卸载", "关联残留分析与个人数据保护"
	case purgePage:
		if a.purgeScanned {
			return "构建产物", "" // the list's own masthead carries the figures
		}
		return "构建产物", "node_modules / target / dist / .venv / Pods"
	case installerPage:
		if a.instScanned {
			return "安装包清理", ""
		}
		if isWindows() {
			return "安装包清理", "扫描 .msi / .msix / .exe 安装程序 / .iso 与压缩包"
		}
		return "安装包清理", "扫描 .dmg / .pkg / .iso / .xip 与应用压缩包"
	case agentsPage:
		if a.agentsScanned {
			return "AI 助手", ""
		}
		return "AI 助手", "Claude Code / Codex / Cursor 的会话、日志与缓存"
	case analyzePage:
		return "磁盘分析", "" // the page's own masthead carries the figures
	case optimizePage:
		return "系统优化", "DNS、访达缩略图、数据库与本地快照维护"
	case startupPage:
		if a.startupScanned {
			return "启动项管理", ""
		}
		if isWindows() {
			return "启动项管理", "管理 Windows 注册表自启动项与启动文件夹"
		}
		return "启动项管理", "管理登录项、LaunchAgents、LaunchDaemons 与后台托管项"
	case slimPage:
		if a.slimScanned {
			return "应用瘦身", ""
		}
		return "应用瘦身", "移除 Apple Silicon 上 Universal 应用的 Intel 代码"
	case statusPage:
		if a.statusHasSnap {
			return "系统状态", fmt.Sprintf("%s · 运行 %s", a.statusSnap.Chip, a.statusSnap.Uptime)
		}
		return "系统状态", "实时 CPU、内存、磁盘、网络与进程健康度"
	case rulesPage:
		return "规则与白名单", "兼容 ~/.config/mole/whitelist 配置"
	case historyPage:
		return "操作记录", fmt.Sprintf("最近 %d 次记录", len(a.events))
	case issuesPage:
		return "操作提示", fmt.Sprintf("%d 项跳过或异常", len(a.issues))
	case settingsPage:
		return "设置", "访问权限管理与界面主题外观（" + modKeyLabel() + ",）"
	}
	return "余白", ""
}

func (a *app) floatingBottomOverlay(c *ui.Context, p macPalette) {
	// A scan started from a hero is reported by that hero.
	showProgress := a.job != jobIdle && a.job != a.heroJob()
	actionTitle, actionSummary, actionBtn, actionIcon, actionDanger, actionCount := a.bottomIslandAction()
	showAction := a.job == jobIdle && actionCount > 0 && !a.heroShown()
	// The toast stacks above the progress / action island instead of yielding to it,
	// so results and failures stay visible while a selection or a follow-up job is on screen.
	showToast := a.toastMsg != "" && !a.toastUntil.IsZero() && time.Now().Before(a.toastUntil)

	if showAction || showProgress {
		// The list dissolves into the ground under the island instead of running into it.
		veil(ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(96).PassThrough(), p, 0, [2]float32{0.96, 0}, [2]float32{0.72, 0.45}, [2]float32{0, 1})
	}

	ui.Column(c).Absolute().Left(0).Right(0).Bottom(18).Gap(10).AlignItems(ui.Center).PassThrough().Children(func() {
		if showToast {
			a.toastPill(c, p)
		}

		if showProgress {
			island := ui.Row(c.Key("island-progress")).
				Height(50).Padding(0, 8, 0, 16).Radius(25).Gap(12).AlignItems(ui.Center).
				Shadow(0, 14, 34, -12, p.shadow).
				Transition(ui.ElementTransition{
					Enter:     &ui.Motion{Y: 22, Opacity: 0, Scale: 0.94},
					Exit:      &ui.Motion{Y: 16, Opacity: 0, Scale: 0.95},
					Animation: &animIsland,
				})
			raise(island, p)
			island.Children(func() {
				msg, pct, known := a.jobProgress()
				g := ring{busy: true, progress: -1, width: 3}
				if known {
					// Unmeasured work sweeps; it never parks at an invented percentage.
					g.progress = pct / 100
				}
				ui.Box(c).Size(20, 20).Shrink(0).AccessHidden(true).
					Draw(func(pt *ui.Painter, r ui.Rect) { drawRing(pt, r, g, p) })
				numLabel(c, msg, 12.5, p.label).FontWeight(550).MaxWidth(420)
				ui.Box(c).Width(4)
				glassPillButton(c, "island-stop", "取消", "", false, false, p, a.cancelJob)
			})
			return
		}

		if showAction {
			island := ui.Row(c.Key("island-action")).
				Height(52).Padding(0, 9, 0, 22).Radius(26).Gap(14).AlignItems(ui.Center).
				Shadow(0, 16, 38, -12, p.shadow).
				Transition(ui.ElementTransition{
					Enter:     &ui.Motion{Y: 26, Opacity: 0, Scale: 0.92},
					Exit:      &ui.Motion{Y: 18, Opacity: 0, Scale: 0.94},
					Animation: &animIsland,
				})
			raise(island, p)
			island.Children(func() {
				ui.Row(c).Gap(10).Shrink(0).AlignItems(ui.Baseline).Children(func() {
					if actionSummary != "" {
						rollingNum(c, "isl-sz", actionSummary, 13.5, p.label).FontWeight(640).Shrink(0)
					}
					rollingNum(c, "isl-cnt", actionTitle, 12, p.labelSec).Shrink(0)
				})

				if a.page != uninstallPage {
					clr := ui.ButtonBase(c.Key("island-clear")).Label("取消选择").Height(30).Padding(0, 10).Radius(15).Center().Cursor(ui.CursorPointer)
					clr.Background(clr.AnimateColor("bg", func() ui.Color {
						if clr.Hovered() {
							return p.sidebarHover
						}
						return ui.Transparent
					}(), animColor)).Children(func() {
						label(c, "取消选择", 12, p.labelSec).FontWeight(500)
					}).OnClick(a.clearCurrentSelection)
				}

				tint := p.accent
				if actionDanger {
					tint = p.red
				}
				glassPillButtonColor(c, "island-submit", actionBtn, actionIcon, tint, true, false, p, a.openCurrentConfirm)
			})
		}
	})
}

func (a *app) toastPill(c *ui.Context, p macPalette) {
	ico, col := "info.circle.fill", p.labelSec
	switch a.toastTone {
	case toastSuccess:
		ico, col = "checkmark.circle.fill", p.green
	case toastError:
		ico, col = "exclamationmark.triangle.fill", p.red
	}
	toast := ui.Row(c.Key(fmt.Sprint("toast-", a.toastSeq))).
		MinHeight(38).MaxWidth(560).Padding(9, 16).Radius(19).Gap(8).AlignItems(ui.Center).
		Shadow(0, 10, 26, -10, p.shadow).
		Transition(ui.ElementTransition{
			Enter:     &ui.Motion{Y: 18, Opacity: 0, Scale: 0.94},
			Exit:      &ui.Motion{Y: 12, Opacity: 0, Scale: 0.95},
			Animation: &animIsland,
		})
	raise(toast, p)
	toast.Children(func() {
		symbol(c, ico, 14, col).Shrink(0)
		// Wraps instead of truncating: failure messages carry paths and system errors.
		ui.Text(c, a.toastMsg).FontSize(12.5).TextColor(p.label).FontWeight(520).MinWidth(0)
	})
}

func (a *app) bottomIslandAction() (title, summary, btnLabel, icon string, danger bool, count int) {
	switch a.page {
	case cleanPage:
		_, _, picked, sz := a.cleanTotals()
		if picked == 0 {
			return
		}
		if a.cleanPermanent {
			return fmt.Sprintf("已选 %d 项", picked), "释放 " + units.BytesSI(sz), "立即清理", "trash", true, picked
		}
		return fmt.Sprintf("已选 %d 项", picked), "释放 " + units.BytesSI(sz), "移入废纸篓", "trash", false, picked

	case uninstallPage:
		if a.selectedAppIdx < 0 || a.selectedAppIdx >= len(a.apps) {
			return
		}
		sel := a.apps[a.selectedAppIdx]
		if sel.Protected || sel.Running {
			return
		}
		total := sel.Bytes
		extraCnt := 0
		for _, r := range sel.Related {
			if r.Selected && !r.Shared {
				total += r.Bytes
				extraCnt++
			}
		}
		return fmt.Sprintf("%s（+%d 项关联）", sel.Name, extraCnt), "释放 " + units.BytesSI(total), "卸载应用", "trash", false, 1

	case purgePage:
		var sz int64
		for _, it := range a.purgeItems {
			if it.Selected {
				count++
				sz += it.Bytes
			}
		}
		if count > 0 {
			return fmt.Sprintf("已选 %d 个产物", count), "释放 " + units.BytesSI(sz), "永久清理", "trash", true, count
		}

	case installerPage:
		var sz int64
		for _, it := range a.instItems {
			if it.Selected {
				count++
				sz += it.Bytes
			}
		}
		if count > 0 {
			return fmt.Sprintf("已选 %d 个安装包", count), "释放 " + units.BytesSI(sz), "永久删除", "trash", true, count
		}

	case agentsPage:
		if n, sz, keepsake := a.agentPicked(); n > 0 {
			// Only logs and caches chosen: nothing of the user's own is at stake.
			if keepsake == 0 {
				return fmt.Sprintf("已选 %d 项", n), "释放 " + units.BytesSI(sz), "立即清理", "trash", true, n
			}
			return fmt.Sprintf("已选 %d 项", n), "释放 " + units.BytesSI(sz), "清理所选", "trash", false, n
		}

	case analyzePage:
		if len(a.analyzeSelected) > 0 {
			var sz int64
			for _, b := range a.analyzeSelected {
				sz += b
			}
			return fmt.Sprintf("已选 %d 项", len(a.analyzeSelected)), "共 " + units.BytesSI(sz), "删除所选", "trash", false, len(a.analyzeSelected)
		}

	case optimizePage:
		for _, t := range a.optTasks {
			if t.Selected && t.CanRun {
				count++
			}
		}
		if count > 0 {
			return fmt.Sprintf("已选 %d 项维护任务", count), "", "执行优化", "bolt.fill", false, count
		}

	case slimPage:
		var sz int64
		for _, it := range a.slimResult.Candidates {
			if it.Selected && !it.Running {
				count++
				sz += it.ReclaimBytes
			}
		}
		if count > 0 {
			return fmt.Sprintf("已选 %d 个应用", count), "预计释放 " + units.BytesSI(sz), "开始瘦身", "arrow.down.right.and.arrow.up.left", false, count
		}
	}
	return
}

func (a *app) clearCurrentSelection() {
	switch a.page {
	case cleanPage:
		a.clearCleanSelection()
	case purgePage:
		for i := range a.purgeItems {
			a.purgeItems[i].Selected = false
		}
	case installerPage:
		for i := range a.instItems {
			a.instItems[i].Selected = false
		}
	case agentsPage:
		for i := range a.agentItems {
			a.agentItems[i].Selected = false
		}
	case analyzePage:
		clear(a.analyzeSelected)
	case optimizePage:
		for i := range a.optTasks {
			a.optTasks[i].Selected = false
		}
	case slimPage:
		for i := range a.slimResult.Candidates {
			a.slimResult.Candidates[i].Selected = false
		}
	}
}

func (a *app) openCurrentConfirm() {
	a.confirmPerm = false
	switch a.page {
	case cleanPage:
		a.confirmKind = confirmClean
		a.confirmPerm = a.cleanPermanent
	case uninstallPage:
		a.confirmKind = confirmUninstall
		a.confirmPerm = false // Mole CLI default: Trash for uninstall, optional permanent toggle
	case purgePage:
		a.confirmKind = confirmPurge
		a.confirmPerm = true
	case installerPage:
		a.confirmKind = confirmInstaller
		a.confirmPerm = true
	case agentsPage:
		a.confirmKind = confirmAgents
		a.confirmPerm = false // sessions and backups go to the Trash unless asked otherwise
	case analyzePage:
		a.confirmKind = confirmAnalyzeBatchDelete
		a.confirmPerm = false
	case optimizePage:
		a.confirmKind = confirmOptimize
	case slimPage:
		a.confirmKind = confirmSlim
	}
}

func (a *app) confirmSheet(c *ui.Context, p macPalette) {
	open := a.confirmKind != confirmNone
	var title, sub, body, btnText, icon string
	var confirmBmp *ui.Bitmap
	var danger, showPermToggle bool

	switch a.confirmKind {
	case confirmClean:
		_, _, picked, sz := a.cleanTotals()
		icon = "trash"
		sub = fmt.Sprintf("%d 项 · 共 %s", picked, units.BytesSI(sz))
		if a.cleanPermanent {
			title = "确认永久清理所选项目？"
			body = "所选缓存、日志与残留文件将被直接永久删除（无法从" + trashName() + "恢复）。清理前将再次校验白名单与文件状态。"
			if a.cleanHasAdminSelected() {
				if isWindows() {
					body += " 包含系统级项目，将弹出 Windows UAC 管理员授权窗口。"
				} else {
					body += " 包含系统级项目，将弹出 macOS 管理员授权窗口。"
				}
			}
			btnText = "永久清理"
			danger = true
		} else {
			title = "将所选文件移入" + trashName() + "？"
			body = "这些文件不会被立即永久删除，你可以在" + fileManagerName() + "的" + trashName() + "中随时查看或恢复。"
			btnText = "移入" + trashName()
		}
	case confirmUninstall:
		if a.selectedAppIdx >= 0 && a.selectedAppIdx < len(a.apps) {
			sel := a.apps[a.selectedAppIdx]
			total := sel.Bytes
			cnt := 1
			for _, r := range sel.Related {
				if r.Selected && !r.Shared {
					total += r.Bytes
					cnt++
				}
			}
			title = "确认卸载「" + sel.Name + "」？"
			sub = fmt.Sprintf("应用本体及 %d 项关联文件 · 共 %s", cnt-1, units.BytesSI(total))
			icon = "app.badge.checkmark"
			confirmBmp = a.appIconForBundle(sel.Path)
			if isWindows() {
				body = "将调用系统注册表记录的官方卸载程序，完成后清理所选的关联缓存与残留文件；若为系统级安装程序将按需请求 UAC 授权。"
				btnText = "开始卸载"
				if a.confirmPerm {
					btnText = "卸载并永久清理残留"
					danger = true
				}
			} else {
				body = "默认对齐 Mole CLI 将应用移入废纸篓以便随时恢复；如应用位于受保护的 /Applications 目录，系统将按需请求管理员授权。"
				btnText = "移入废纸篓"
				if a.confirmPerm {
					btnText = "永久卸载"
					danger = true
				}
			}
			showPermToggle = true
		}
	case confirmPurge:
		cnt := 0
		var sz int64
		for _, it := range a.purgeItems {
			if it.Selected {
				cnt++
				sz += it.Bytes
			}
		}
		title = "确认永久清理所选构建产物？"
		sub = fmt.Sprintf("%d 个目录 · 预计释放 %s", cnt, units.BytesSI(sz))
		body = "所选依赖与编译目录（如 node_modules / target / dist）将被直接永久删除，后续可通过包管理器或构建工具随时重新生成。"
		icon = "shippingbox"
		btnText = "永久清理"
		danger = true
	case confirmInstaller:
		cnt := 0
		var sz int64
		for _, it := range a.instItems {
			if it.Selected {
				cnt++
				sz += it.Bytes
			}
		}
		title = "确认永久删除所选安装包？"
		sub = fmt.Sprintf("%d 个安装包 · 共 %s", cnt, units.BytesSI(sz))
		if isWindows() {
			body = "这些 .msi / .msix / .exe 安装程序 / .iso 与压缩包将被永久删除，不会进入回收站。"
		} else {
			body = "这些 .dmg / .pkg / 压缩安装包将被永久删除，不会进入废纸篓。"
		}
		icon = "opticaldiscdrive"
		btnText = "永久删除"
		danger = true
	case confirmAgents:
		cnt, sz, keepsake := a.agentPicked()
		icon = "trash"
		guard := "近 24 小时内有改动的文件始终保留。"
		if keepsake == 0 {
			title = "确认清理所选日志与缓存？"
			sub = fmt.Sprintf("%d 项 · 预计释放 %s", cnt, units.BytesSI(sz))
			body = "日志与缓存会被直接永久删除，相关工具下次运行时会自动重建。" + guard
			btnText = "永久清理"
			danger = true
		} else {
			title = "确认清理所选 AI 助手文件？"
			sub = fmt.Sprintf("%d 项 · %s，其中会话等个人数据 %s", cnt, units.BytesSI(sz), units.BytesSI(keepsake))
			body = "会话记录、快照与生成内容将移入" + trashName() + "，可以放回原处；清空" + trashName() + "后才真正释放空间，届时这些会话将无法继续或回看。所选日志与缓存直接永久删除。" + guard
			btnText = "移入" + trashName()
			if a.confirmPerm {
				btnText = "永久删除"
				danger = true
			}
			showPermToggle = true
		}
	case confirmAnalyzeDelete:
		title = "确认删除「" + filepath.Base(a.analyzeDelTarget) + "」？"
		sub = a.shortPath(a.analyzeDelTarget) + " · " + units.BytesSI(a.analyzeDelSize)
		body = "默认将所选文件或目录移入系统" + trashName() + "，也可勾选下方选项直接永久删除。"
		icon = "folder.badge.minus"
		btnText = "移入" + trashName()
		if a.confirmPerm {
			btnText = "永久删除"
			danger = true
		}
		showPermToggle = true
	case confirmAnalyzeBatchDelete:
		var total int64
		for _, b := range a.analyzeSelected {
			total += b
		}
		title = fmt.Sprintf("确认批量删除所选 %d 项？", len(a.analyzeSelected))
		sub = fmt.Sprintf("共 %s", units.BytesSI(total))
		body = "默认将所选文件与目录移入系统" + trashName() + "以便随时恢复；勾选下方选项可直接永久删除。"
		icon = "folder.badge.minus"
		btnText = "移入" + trashName()
		if a.confirmPerm {
			btnText = "永久删除"
			danger = true
		}
		showPermToggle = true
	case confirmOptimize:
		cnt, adminCnt := 0, 0
		for _, t := range a.optTasks {
			if t.Selected && t.CanRun {
				cnt++
				if t.NeedsAdmin {
					adminCnt++
				}
			}
		}
		title = "确认执行系统维护优化？"
		sub = fmt.Sprintf("共 %d 项任务（其中 %d 项需要管理员授权）", cnt, adminCnt)
		body = "仅执行你勾选的有界维护任务；所有需管理员权限的命令将合并为一次系统授权弹窗。"
		icon = "bolt.shield"
		btnText = "立即执行"
	case confirmStartupRemove:
		if a.startupRemoveItem != nil {
			it := *a.startupRemoveItem
			icon = "power"
			confirmBmp = a.startupIconFor(it)
			title = "确认移除启动项「" + it.Name + "」？"
			sub = it.Kind.Label() + " · " + it.Label
			if it.Kind == startup.KindLoginItem && isDarwin() {
				body = "将从 macOS「登录时打开」列表中移除该登录项，不会删除应用本体文件；后续可随时在系统设置中重新添加。"
				btnText = "移除登录项"
				danger = true
			} else if isWindows() && (strings.HasPrefix(it.Path, "HKCU\\") || strings.HasPrefix(it.Path, "HKLM\\")) {
				body = "将从 Windows 注册表 Run 项中删除该自启动条目，不会卸载程序本体；系统级条目将请求 UAC 管理员授权。"
				btnText = "移除启动项"
				danger = true
			} else {
				body = "将先安全停止并禁用该后台服务，再将配置文件移入系统" + trashName() + "以便随时恢复。"
				if it.NeedsAdmin {
					if isWindows() {
						body += " 该项属于系统级启动项，将请求 Windows UAC 管理员授权。"
					} else {
						body += " 该项位于 /Library 系统目录，将弹出 macOS 管理员授权窗口。"
					}
				}
				btnText = "停止并移入" + trashName()
				if a.confirmPerm {
					btnText = "停止并永久删除"
					danger = true
				}
				showPermToggle = true
			}
		}
	case confirmSlim:
		cnt := 0
		var sz int64
		for _, it := range a.slimResult.Candidates {
			if it.Selected && !it.Running {
				cnt++
				sz += it.ReclaimBytes
			}
		}
		title = "确认对所选应用执行架构瘦身？"
		sub = fmt.Sprintf("%d 个通用应用 · 预计释放 %s", cnt, units.BytesSI(sz))
		body = "每个应用会先在临时副本上移除 Intel (x86_64) 代码并通过严格 codesign 校验，通过后才替换原应用；原应用会自动移入废纸篓备份。"
		icon = "arrow.down.right.and.arrow.up.left"
		btnText = "开始瘦身"
	}

	confirm := func() {
		kind := a.confirmKind
		perm := a.confirmPerm
		a.confirmKind = confirmNone
		switch kind {
		case confirmClean:
			a.runClean()
		case confirmUninstall:
			a.runUninstall(perm)
		case confirmPurge:
			a.runPurge()
		case confirmInstaller:
			a.runInstallers()
		case confirmAgents:
			a.runAgents(perm)
		case confirmAnalyzeDelete:
			a.deleteAnalyzedPath(a.analyzeDelTarget, a.analyzeDelSize, perm)
		case confirmAnalyzeBatchDelete:
			a.deleteAnalyzeBatch(perm)
		case confirmOptimize:
			a.runOptimize()
		case confirmStartupRemove:
			if a.startupRemoveItem != nil {
				it := *a.startupRemoveItem
				a.removeStartupItem(it, perm)
			}
		case confirmSlim:
			a.runSlim()
		}
	}

	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		entered := ui.Local(panel, "entered", func() bool { return false })
		backPose := ui.Pose{}
		panelPose := ui.Pose{Scale: 1}
		if !*entered {
			backPose = ui.Pose{Fade: 1}
			panelPose = ui.Pose{Y: 12, Scale: 0.94, Fade: 1}
			*entered = true
			c.Invalidate()
		}
		backdrop.Background(p.backdrop).
			AnimatePose(backPose, ui.Animation{Duration: 160 * time.Millisecond, Ease: easeOutQuart, NonMotion: true})
		// Return only confirms recoverable actions. A destructive confirmation has to be
		// clicked on purpose; its default (focused) button is Cancel.
		if !danger && backdrop.OverlayShortcut(0, ui.KeyEnter) {
			confirm()
			return
		}
		if !open {
			a.confirmKind = confirmNone
			return
		}

		raise(panel, p).Width(428).
			Padding(24, 24, 20, 24).
			Radius(18).
			Shadow(0, 28, 60, -16, p.shadow).
			AnimatePose(panelPose, animIsland)

		icoBg := p.controlFill
		icoFg := p.label
		subCol := p.labelSec
		btnTint := p.accent
		if danger {
			icoBg = p.redSoft
			icoFg = p.red
			subCol = p.red
			btnTint = p.red
		}

		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).Gap(13).AlignItems(ui.Center).Children(func() {
				if confirmBmp != nil {
					ui.Box(c).Size(44, 44).Shrink(0).Center().Children(func() {
						ui.Image(c, confirmBmp).Size(44, 44).Radius(11)
					})
				} else {
					ui.Box(c).Size(44, 44).Radius(22).Shrink(0).Center().Background(icoBg).Children(func() {
						symbol(c, icon, 18, icoFg)
					})
				}
				ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
					titleLabel(c, title, 16, p.label)
					monoLabel(c, sub, 11.5, subCol)
				})
			})

			ui.Text(c, body).FontSize(12.5).TextColor(p.labelSec).FixedLineHeight(20)

			if showPermToggle {
				ui.Row(c).Padding(8, 10).Radius(9).Background(p.controlFill).Gap(8).AlignItems(ui.Center).Children(func() {
					val := a.confirmPerm
					ui.Checkbox(c.Key("dlg-perm-chk"), &val, "直接永久删除（跳过"+trashName()+"，无法恢复）").
						OnChange(func() { a.confirmPerm = val })
				})
			}

			ui.Row(c).FillWidth().Gap(10).Justify(ui.End).Margin(4, 0, 0, 0).Children(func() {
				cancelBtn := glassPillButton(c, "dlg-cancel", "取消", "", false, false, p, func() {
					a.confirmKind = confirmNone
				})
				confirmBtn := glassPillButtonColor(c, "dlg-confirm", btnText, icon, btnTint, true, false, p, confirm)
				if danger {
					cancelBtn.AutoFocus()
				} else {
					confirmBtn.AutoFocus()
				}
			})
		})
	})
}
