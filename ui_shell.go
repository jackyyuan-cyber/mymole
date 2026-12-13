package main

import (
	"clearspace/internal/settings"
	"clearspace/internal/units"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// The shell has no sidebar. A capsule of five sections sits in the title bar,
// a second row carries the section's pages on the left and the page's tools on
// the right, and everything below belongs to the page.
const (
	navH       float32 = 52
	subBarH    float32 = 32
	contentTop float32 = 100 // where a page's own content starts
)

var sectionNames = [groupCount]string{
	groupClean:    "清理",
	groupApps:     "应用",
	groupOptimize: "优化",
	groupAnalyze:  "分析",
	groupStatus:   "状态",
	groupSettings: "设置",
}

func groupOf(page int) int {
	switch page {
	case cleanPage, purgePage, installerPage, agentsPage:
		return groupClean
	case uninstallPage, startupPage, slimPage:
		return groupApps
	case optimizePage:
		return groupOptimize
	case analyzePage:
		return groupAnalyze
	case statusPage:
		return groupStatus
	}
	return groupSettings
}

func (a *app) groupPages(g int) []int {
	switch g {
	case groupClean:
		return []int{cleanPage, purgePage, installerPage, agentsPage}
	case groupApps:
		if isDarwin() {
			return []int{uninstallPage, startupPage, slimPage}
		}
		return []int{uninstallPage, startupPage}
	case groupOptimize:
		return []int{optimizePage}
	case groupAnalyze:
		return []int{analyzePage}
	case groupStatus:
		return []int{statusPage}
	}
	pages := []int{settingsPage, rulesPage, historyPage}
	if len(a.issues) > 0 || a.page == issuesPage {
		pages = append(pages, issuesPage)
	}
	return pages
}

// navOrder places a page along the shell's left-to-right order, so a page
// change knows which way to slide.
func (a *app) navOrder(page int) int {
	g := groupOf(page)
	for i, pg := range a.groupPages(g) {
		if pg == page {
			return g*16 + i
		}
	}
	return g * 16
}

// goGroup opens a section on the page last used there.
func (a *app) goGroup(g int) {
	pages := a.groupPages(g)
	target := pages[0]
	if last := a.groupLast[g] - 1; last >= 0 {
		for _, pg := range pages {
			if pg == last {
				target = last
			}
		}
	}
	a.goTo(target)
}

// heroShown reports whether the page is showing its single-figure first screen
// rather than a list of results.
func (a *app) heroShown() bool {
	if a.heroJob() != jobIdle {
		return true
	}
	if a.page == cleanPage && a.scanned && a.cleanDone.show {
		return true
	}
	if a.page == cleanPage && a.scanned && !a.cleanReview {
		n, _, _, _ := a.cleanTotals()
		return n > 0
	}
	return false
}

func (a *app) view(c *ui.Context) {
	dark := c.Theme().Dark
	switch a.prefs.Appearance {
	case settings.AppearanceLight:
		dark = false
	case settings.AppearanceDark:
		dark = true
	}
	group := groupOf(a.page)
	tone := group
	if a.prefs.Surface == settings.SurfaceMinimal {
		tone = groupSettings // one neutral ground everywhere
	}
	p, theme := themeFor(dark, a.prefs.Accent, tone)
	c.SetTheme(theme)

	a.poll()
	if a.job != jobIdle || a.inspectingAppPath != "" || a.appIconInFlight.Load() > 0 {
		c.After(60 * time.Millisecond)
	} else if a.page == statusPage {
		c.After(1 * time.Second)
	}
	now := time.Now()
	if !a.toastUntil.IsZero() {
		if rem := a.toastUntil.Sub(now); rem > 0 {
			c.After(min(rem, 250*time.Millisecond))
		} else {
			a.toastUntil = time.Time{}
		}
	}

	if a.confirmKind == confirmNone {
		if a.job == jobIdle {
			c.OnShortcut(ui.Cmd, ui.KeyR, a.triggerCurrentScan)
		}
		c.OnShortcut(ui.Cmd, ui.Key1, func() { a.goGroup(groupClean) })
		c.OnShortcut(ui.Cmd, ui.Key2, func() { a.goGroup(groupApps) })
		c.OnShortcut(ui.Cmd, ui.Key3, func() { a.goGroup(groupOptimize) })
		c.OnShortcut(ui.Cmd, ui.Key4, func() { a.goGroup(groupAnalyze) })
		c.OnShortcut(ui.Cmd, ui.Key5, func() { a.goGroup(groupStatus) })
		c.OnShortcut(ui.Cmd, ui.KeyComma, func() { a.goTo(settingsPage) })
		if a.filterQuery != "" {
			c.OnShortcut(0, ui.KeyEscape, func() { a.filterQuery = "" })
		}
		// A scan started from a hero stops with Escape, as the hero says.
		if a.job != jobIdle && a.job == a.heroJob() {
			c.OnShortcut(0, ui.KeyEscape, a.cancelJob)
		}
	}

	// The ground is one flat colour. Changing section slides it to that section's hue;
	// everything that fades into the ground follows the same animated value.
	ground := ui.Box(c.Key("ground")).Fill().Clip()
	p.canvas = ground.AnimateColor("bg", p.canvas, animGround)
	c.Root().Background(p.canvas)
	ground.Background(p.canvas)
	if a.prefs.Ground != settings.GroundStill {
		a.flowGround(ground, &p, tone)
	}
	a.heroSeen = false

	ground.Children(func() {
		enterM := ui.Motion{X: 14 * a.navDir, Opacity: 0}
		exitM := ui.Motion{X: -10 * a.navDir, Opacity: 0}

		ui.Box(c.Key("stage")).Absolute().Fill().ChildExit(exitM).Children(func() {
			ui.Box(c.Key(a.page)).Absolute().Fill().Transition(ui.ElementTransition{
				Enter:        &enterM,
				Exit:         &exitM,
				Animation:    &animPage,
				ExitDuration: 140 * time.Millisecond,
				ExitEase:     easeOutQuart,
			}).Children(func() {
				switch a.page {
				case cleanPage:
					a.cleanWorkspace(c, p)
				case uninstallPage:
					a.uninstallWorkspace(c, p)
				case purgePage:
					a.purgeWorkspace(c, p)
				case installerPage:
					a.installerWorkspace(c, p)
				case agentsPage:
					a.agentsWorkspace(c, p)
				case analyzePage:
					a.analyzeWorkspace(c, p)
				case optimizePage:
					a.optimizeWorkspace(c, p)
				case startupPage:
					a.startupWorkspace(c, p)
				case slimPage:
					a.slimWorkspace(c, p)
				case statusPage:
					a.statusWorkspace(c, p)
				case rulesPage:
					a.rulesWorkspace(c, p)
				case historyPage:
					a.historyWorkspace(c, p)
				case issuesPage:
					a.issuesWorkspace(c, p)
				case settingsPage:
					a.settingsWorkspace(c, p)
				}
			})
		})

		// Scrolling content dissolves into the ground beneath the two bars.
		veil(ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(contentTop+4).PassThrough(), p, 180, [2]float32{1, 0}, [2]float32{1, 0.84}, [2]float32{0, 1})

		// Behind a list or a page of cards the ground steps back, so nothing
		// competes with the rows; it is drawn after this build, and reads this.
		a.flow.quiet = !a.heroSeen

		a.topNav(c, p)
		a.subBar(c, p)
		a.floatingBottomOverlay(c, p)
	})

	if a.confirmKind != confirmNone {
		a.confirmSheet(c, p)
	}
}

// topNav is the title bar: the wordmark by the window controls, the capsule of
// sections in the centre, settings on the right. The whole strip drags the window.
func (a *app) topNav(c *ui.Context, p macPalette) {
	group := groupOf(a.page)
	ui.Box(c.Key("top-nav")).Absolute().Top(0).Left(0).Right(0).Height(navH).DragWindow().Children(func() {
		ui.Row(c).Absolute().Fill().Center().PassThrough().Children(func() {
			ui.Row(c.Key("sections")).Height(34).Padding(3).Radius(17).Gap(2).AlignItems(ui.Center).
				Background(p.controlFill).Children(func() {
				for g := groupClean; g <= groupStatus; g++ {
					a.sectionTab(c, g, p)
				}
			})
		})

		ui.Row(c).Absolute().Right(16).Top(0).Height(navH).Gap(12).AlignItems(ui.Center).PassThrough().Children(func() {
			if a.total > 0 && !a.heroShown() {
				monoLabel(c, units.BytesSI(a.free)+" 可用", 11, p.labelTert)
			}
			active := group == groupSettings
			gear := ui.ButtonBase(c.Key("gear")).
				Label("偏好设置").
				Tooltip("设置（"+modKeyLabel()+",）").
				Size(30, 30).Radius(15).Center().Cursor(ui.CursorPointer)
			bg, fg := ui.Transparent, p.labelSec
			switch {
			case active:
				bg, fg = p.sidebarActive, p.label
			case gear.Hovered():
				bg, fg = p.sidebarHover, p.label
			}
			gear.Background(gear.AnimateColor("bg", bg, animColor))
			gear.Children(func() {
				symbol(c, "gearshape", 14.5, fg)
				// One dot for anything waiting in settings: an update, a missing permission, skipped items.
				dot := ui.Transparent
				switch {
				case a.updaterState.Available != "":
					dot = p.accent
				case !a.hasFullDisk || len(a.issues) > 0:
					dot = p.amber
				}
				if dot != ui.Transparent && !active {
					ui.Box(c).Absolute().Top(4).Right(4).Size(6, 6).Radius(3).Background(dot)
				}
			}).OnClick(func() { a.goGroup(groupSettings) })
		})
	})
}

func (a *app) sectionTab(c *ui.Context, g int, p macPalette) {
	name := sectionNames[g]
	active := groupOf(a.page) == g
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("section-%d", g))).
		Label(name).
		Size(60, 28).Radius(14).Center().
		Cursor(ui.CursorPointer)
	hovered := btn.Hovered() && !active
	fgTarget := p.labelSec
	if active || hovered {
		fgTarget = p.label
	}
	fg := btn.AnimateColor("fg", fgTarget, animColor)
	btn.Children(func() {
		if active {
			pill := ui.Box(c.Key("section-pill")).
				Absolute().Fill().ZIndex(-1).Radius(14).
				Background(p.sidebarActive).
				Transition(ui.ElementTransition{Match: navPillMatch{}, Animation: &animPill}).
				PassThrough()
			if !p.dark {
				pill.Shadow(0, 1, 3, -1, p.shadow)
			}
		}
		weight := 520
		if active {
			weight = 620
		}
		label(c, name, 12.5, fg).FontWeight(weight)
	}).OnClick(func() { a.goGroup(g) })
}

// pageMeta is the small count shown after a page's name in the sub bar.
func (a *app) pageMeta(page int, p macPalette) (string, ui.Color) {
	switch page {
	case cleanPage:
		if _, reclaim, _, _ := a.cleanTotals(); a.scanned && reclaim > 0 {
			return units.BytesSI(reclaim), p.accent
		}
	case uninstallPage:
		if a.appsScanned {
			return fmt.Sprint(len(a.apps)), p.labelTert
		}
	case purgePage:
		if a.purgeScanned && len(a.purgeItems) > 0 {
			return fmt.Sprint(len(a.purgeItems)), p.labelTert
		}
	case installerPage:
		if a.instScanned && len(a.instItems) > 0 {
			return fmt.Sprint(len(a.instItems)), p.labelTert
		}
	case agentsPage:
		if a.agentsScanned && len(a.agentItems) > 0 {
			var total int64
			for _, it := range a.agentItems {
				total += it.Bytes
			}
			return units.BytesSI(total), p.labelTert
		}
	case startupPage:
		if a.startupScanned {
			total, _, _, missing := a.startupStats()
			if missing > 0 {
				return fmt.Sprintf("%d 缺失", missing), p.amber
			}
			if total > 0 {
				return fmt.Sprint(total), p.labelTert
			}
		}
	case slimPage:
		if a.slimScanned && len(a.slimResult.Candidates) > 0 {
			return fmt.Sprint(len(a.slimResult.Candidates)), p.labelTert
		}
	case rulesPage:
		if a.whitelistSet != nil && len(a.whitelistSet.Entries()) > 0 {
			return fmt.Sprint(len(a.whitelistSet.Entries())), p.labelTert
		}
	case historyPage:
		if len(a.events) > 0 {
			return fmt.Sprint(len(a.events)), p.labelTert
		}
	case issuesPage:
		if len(a.issues) > 0 {
			return fmt.Sprint(len(a.issues)), p.amber
		}
	case settingsPage:
		if a.updaterState.Available != "" {
			return "新版", p.accent
		}
		if !a.hasFullDisk {
			return "权限", p.amber
		}
	}
	return "", p.labelTert
}

func (a *app) pageName(page int) string {
	saved := a.page
	a.page = page
	name, _ := a.toolbarHeading()
	a.page = saved
	return name
}

// subBar is the second row: the section's pages as plain text tabs on the left,
// then what the page found, and the page's tools on the right.
func (a *app) subBar(c *ui.Context, p macPalette) {
	pages := a.groupPages(groupOf(a.page))
	hero := a.heroShown()
	title, sub := a.toolbarHeading()

	ui.Row(c.Key("sub-bar")).Absolute().Top(navH + 2).Left(26).Right(22).Height(subBarH).Gap(14).AlignItems(ui.Center).Children(func() {
		if len(pages) > 1 {
			ui.Row(c.Key("pages")).Gap(20).Shrink(0).AlignItems(ui.Center).Children(func() {
				for _, pg := range pages {
					a.pageTab(c, pg, p)
				}
			})
		} else if a.page == analyzePage && a.analyzeScanned {
			a.analyzeModeTabs(c, p)
		} else if !hero {
			titleLabel(c, title, 13.5, p.label).Shrink(0)
		}

		if !hero && sub != "" {
			ui.Box(c).Width(1).Height(12).Shrink(0).Background(p.separator)
			rollingNum(c, fmt.Sprintf("tb-sub-%d", a.page), sub, 12, p.labelTert).Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}

		if !hero {
			a.subBarTools(c, p)
		}
		if groupOf(a.page) == groupClean {
			// Says where it goes: a bare bin beside the scan tools would read as "delete".
			quietButton(c, "trash", "打开"+trashName(), "arrow.up.right", trashName(), false, p, func() {
				if err := openSystemTrash(a.home); err != nil {
					a.showError("无法打开系统"+trashName(), 3*time.Second)
				}
			})
		}
	})
}

func (a *app) pageTab(c *ui.Context, page int, p macPalette) {
	name := a.pageName(page)
	active := a.page == page
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("page-%d", page))).
		Label(name).
		Height(28).Gap(6).AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	fgTarget := p.labelTert
	if active || btn.Hovered() {
		fgTarget = p.label
	}
	fg := btn.AnimateColor("fg", fgTarget, animColor)
	btn.Children(func() {
		weight := 520
		if active {
			weight = 640
		}
		label(c, name, 13.5, fg).FontWeight(weight)
		if meta, tone := a.pageMeta(page, p); meta != "" {
			monoLabel(c, meta, 10.5, tone)
		}
	}).OnClick(func() { a.goTo(page) })
}

// quietButton is a tool in the sub bar: no fill until hovered. With an empty
// text it is an icon alone.
func quietButton(c *ui.Context, key, name, icon, text string, disabled bool, p macPalette, fn func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Label(name).Height(30).Radius(15).Gap(6).Shrink(0).Center().Disabled(disabled)
	if text == "" {
		b.Width(30)
	} else {
		b.Padding(0, 12)
	}
	bg, fg := ui.Transparent, p.labelSec
	switch {
	case disabled:
		fg = p.labelTert.Alpha(0.6)
	case b.Hovered():
		bg, fg = p.controlFill, p.label
	}
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	b.Background(b.AnimateColor("bg", bg, animColor))
	b.Children(func() {
		symbol(c, icon, 12.5, fg)
		if text != "" {
			label(c, text, 12.5, fg).FontWeight(540)
		}
	}).OnClick(fn)
	return b
}

func (a *app) subBarTools(c *ui.Context, p macPalette) {
	showSearch := (a.page == cleanPage && a.scanned) ||
		(a.page == uninstallPage && a.appsScanned) ||
		(a.page == purgePage && a.purgeScanned) ||
		(a.page == installerPage && a.instScanned) ||
		(a.page == agentsPage && a.agentsScanned) ||
		(a.page == startupPage && a.startupScanned)
	showSort := a.page == cleanPage && a.scanned

	rescan := ""
	switch a.page {
	case cleanPage, analyzePage:
		rescan = "重新扫描"
	case uninstallPage:
		rescan = "刷新应用"
	case purgePage:
		rescan = "扫描产物"
	case installerPage:
		rescan = "扫描安装包"
	case agentsPage:
		rescan = "重新归类"
	case optimizePage:
		rescan = "重新诊断"
	case startupPage:
		rescan = "刷新启动项"
	case slimPage:
		rescan = "扫描应用"
	case statusPage:
		rescan = "立即刷新"
	case settingsPage:
		rescan = "检测权限"
	}

	if showSearch {
		ui.Row(c.Key("glass-search")).
			Width(176).MinWidth(96).Height(30).Padding(0, 11).Radius(15).Gap(7).Shrink(1).AlignItems(ui.Center).
			Background(p.controlFill).Children(func() {
			symbol(c, "magnifyingglass", 12, p.labelTert)
			ui.TextInputBase(c.Key("top-filter"), &a.filterQuery).
				Placeholder("筛选").
				PlaceholderColor(p.labelTert).
				FontSize(12.5).TextColor(p.label).
				Grow(1).MinWidth(0)
			if a.filterQuery != "" {
				clr := ui.ButtonBase(c.Key("clear-filter")).Label("清除筛选").Size(16, 16).Radius(8).Center().Cursor(ui.CursorPointer)
				clr.Children(func() { symbol(c, "xmark.circle.fill", 12, p.labelTert) }).OnClick(func() { a.filterQuery = "" })
			}
		})
	}
	if showSort {
		sortName, nextSort := "按大小", sortByDate
		if a.sortMode == sortByDate {
			sortName, nextSort = "按时间", sortBySize
		}
		quietButton(c, "sort-toggle", sortName, "arrow.up.arrow.down", sortName, false, p, func() { a.sortMode = nextSort })
	}
	if rescan != "" {
		// While a job runs its progress island owns the cancel control.
		quietButton(c, "top-action", rescan, "arrow.clockwise", rescan, a.job != jobIdle, p, a.triggerCurrentScan)
	}
}
