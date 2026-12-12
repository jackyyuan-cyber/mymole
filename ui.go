package main

import (
	"clearspace/internal/analyzer"
	"clearspace/internal/cleaner"
	"clearspace/internal/settings"
	"clearspace/internal/startup"
	"clearspace/internal/units"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/sfsymbols"
	"github.com/egoist/mygo/ui"
)

// Native macOS 26 Tahoe palette — automatically adapts to Light & Dark mode and custom accent presets.
type macPalette struct {
	dark          bool
	canvas        ui.Color
	canvasSubtle  ui.Color
	shell         ui.Color
	sidebarFill   ui.Color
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
	mistPrimary   ui.Color
	mistSecondary ui.Color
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
	id           settings.AccentPreset
	name         string
	light        ui.Color
	lightHover   ui.Color
	lightPressed ui.Color
	dark         ui.Color
	darkHover    ui.Color
	darkPressed  ui.Color
	lightMist2   ui.Color
	darkMist2    ui.Color
}

var accentSpecs = []accentPaletteSpec{
	{
		id: settings.AccentBlue, name: "海蔚蓝",
		light: ui.Hex("#007AFF"), lightHover: ui.Hex("#0066D6"), lightPressed: ui.Hex("#0055B3"),
		dark: ui.Hex("#0A84FF"), darkHover: ui.Hex("#409CFF"), darkPressed: ui.Hex("#0070E0"),
		lightMist2: ui.RGBA(158, 152, 240, 0.18), darkMist2: ui.RGBA(52, 168, 212, 0.10),
	},
	{
		id: settings.AccentIndigo, name: "靛青紫",
		light: ui.Hex("#5856D6"), lightHover: ui.Hex("#4846BF"), lightPressed: ui.Hex("#3A38A3"),
		dark: ui.Hex("#6C6AE8"), darkHover: ui.Hex("#8583F2"), darkPressed: ui.Hex("#5452CC"),
		lightMist2: ui.RGBA(112, 166, 246, 0.18), darkMist2: ui.RGBA(108, 106, 232, 0.12),
	},
	{
		id: settings.AccentPurple, name: "紫罗兰",
		light: ui.Hex("#AF52DE"), lightHover: ui.Hex("#9A3ECC"), lightPressed: ui.Hex("#822EB0"),
		dark: ui.Hex("#BF5AF2"), darkHover: ui.Hex("#D07EF7"), darkPressed: ui.Hex("#A542D9"),
		lightMist2: ui.RGBA(218, 148, 246, 0.18), darkMist2: ui.RGBA(175, 82, 222, 0.12),
	},
	{
		id: settings.AccentTeal, name: "晴空青",
		light: ui.Hex("#0D9488"), lightHover: ui.Hex("#0B7E74"), lightPressed: ui.Hex("#096860"),
		dark: ui.Hex("#2DD4BF"), darkHover: ui.Hex("#5EEAD4"), darkPressed: ui.Hex("#14B8A6"),
		lightMist2: ui.RGBA(104, 206, 212, 0.18), darkMist2: ui.RGBA(45, 212, 191, 0.10),
	},
	{
		id: settings.AccentGreen, name: "翠林绿",
		light: ui.Hex("#1E9E46"), lightHover: ui.Hex("#18853A"), lightPressed: ui.Hex("#136D2F"),
		dark: ui.Hex("#30D158"), darkHover: ui.Hex("#5CE07C"), darkPressed: ui.Hex("#24B348"),
		lightMist2: ui.RGBA(116, 214, 152, 0.18), darkMist2: ui.RGBA(48, 209, 88, 0.10),
	},
	{
		id: settings.AccentOrange, name: "琥珀橙",
		light: ui.Hex("#D97706"), lightHover: ui.Hex("#BD6504"), lightPressed: ui.Hex("#A15403"),
		dark: ui.Hex("#FF9F0A"), darkHover: ui.Hex("#FFB340"), darkPressed: ui.Hex("#E08600"),
		lightMist2: ui.RGBA(246, 186, 112, 0.18), darkMist2: ui.RGBA(255, 159, 10, 0.11),
	},
	{
		id: settings.AccentRose, name: "珊瑚红",
		light: ui.Hex("#E11D48"), lightHover: ui.Hex("#C4163D"), lightPressed: ui.Hex("#A61133"),
		dark: ui.Hex("#FF4D7D"), darkHover: ui.Hex("#FF759B"), darkPressed: ui.Hex("#E03665"),
		lightMist2: ui.RGBA(246, 142, 174, 0.18), darkMist2: ui.RGBA(255, 77, 125, 0.11),
	},
	{
		id: settings.AccentGraphite, name: "石墨灰",
		light: ui.Hex("#525866"), lightHover: ui.Hex("#404652"), lightPressed: ui.Hex("#313640"),
		dark: ui.Hex("#8E95A3"), darkHover: ui.Hex("#A8AEBA"), darkPressed: ui.Hex("#737A87"),
		lightMist2: ui.RGBA(168, 176, 192, 0.16), darkMist2: ui.RGBA(142, 149, 163, 0.09),
	},
}

func accentSpecFor(preset settings.AccentPreset) accentPaletteSpec {
	for _, sp := range accentSpecs {
		if sp.id == preset {
			return sp
		}
	}
	return accentSpecs[0]
}

func paletteFor(dark bool, accent settings.AccentPreset) macPalette {
	sp := accentSpecFor(accent)
	if dark {
		return macPalette{
			dark:          true,
			canvas:        ui.Hex("#18191D"),
			canvasSubtle:  ui.Hex("#23252C"),
			shell:         ui.Hex("#18191D"),
			sidebarFill:   ui.RGBA(33, 35, 42, 0.95),
			sidebarBorder: ui.RGBA(255, 255, 255, 0.08),
			sidebarActive: ui.RGBA(255, 255, 255, 0.11),
			sidebarHover:  ui.RGBA(255, 255, 255, 0.065),
			rowHover:      ui.RGBA(255, 255, 255, 0.05),
			rowSelected:   sp.dark.Alpha(0.18),
			separator:     ui.RGBA(255, 255, 255, 0.09),
			controlFill:   ui.RGBA(255, 255, 255, 0.08),
			controlBorder: ui.RGBA(255, 255, 255, 0.14),
			label:         ui.Hex("#F5F5F7"),
			labelSec:      ui.Hex("#A1A1A6"),
			labelTert:     ui.Hex("#76767B"),
			accent:        sp.dark,
			accentHover:   sp.darkHover,
			accentPressed: sp.darkPressed,
			accentSoft:    sp.dark.Alpha(0.18),
			accentText:    ui.Hex("#FFFFFF"),
			mistPrimary:   sp.dark.Alpha(0.24),
			mistSecondary: sp.darkMist2,
			green:         ui.Hex("#30D158"),
			greenSoft:     ui.RGBA(48, 209, 88, 0.16),
			amber:         ui.Hex("#FF9F0A"),
			amberSoft:     ui.RGBA(255, 159, 10, 0.16),
			red:           ui.Hex("#FF453A"),
			redSoft:       ui.RGBA(255, 69, 58, 0.16),
			shadow:        ui.RGBA(0, 0, 0, 0.42),
			glassShadow:   ui.RGBA(0, 0, 0, 0.46),
			backdrop:      ui.RGBA(0, 0, 0, 0.48),
		}
	}
	return macPalette{
		dark:          false,
		canvas:        ui.Hex("#F3F5F9"),
		canvasSubtle:  ui.Hex("#E8EDF5"),
		shell:         ui.Hex("#EEF1F7"),
		sidebarFill:   ui.RGBA(247, 249, 252, 0.94),
		sidebarBorder: ui.RGBA(15, 23, 42, 0.075),
		sidebarActive: ui.Hex("#FFFFFF"),
		sidebarHover:  ui.RGBA(15, 23, 42, 0.045),
		rowHover:      ui.RGBA(255, 255, 255, 0.72),
		rowSelected:   sp.light.Alpha(0.10),
		separator:     ui.RGBA(15, 23, 42, 0.08),
		controlFill:   ui.RGBA(15, 23, 42, 0.05),
		controlBorder: ui.RGBA(15, 23, 42, 0.11),
		label:         ui.Hex("#1D1D1F"),
		labelSec:      ui.Hex("#55575E"),
		labelTert:     ui.Hex("#82858E"),
		accent:        sp.light,
		accentHover:   sp.lightHover,
		accentPressed: sp.lightPressed,
		accentSoft:    sp.light.Alpha(0.11),
		accentText:    ui.Hex("#FFFFFF"),
		mistPrimary:   sp.light.Alpha(0.20),
		mistSecondary: sp.lightMist2,
		green:         ui.Hex("#1E9E46"),
		greenSoft:     ui.RGBA(52, 199, 89, 0.14),
		amber:         ui.Hex("#C96B00"),
		amberSoft:     ui.RGBA(255, 149, 0, 0.14),
		red:           ui.Hex("#D92D20"),
		redSoft:       ui.RGBA(255, 59, 48, 0.12),
		shadow:        ui.RGBA(15, 28, 52, 0.12),
		glassShadow:   ui.RGBA(15, 32, 64, 0.14),
		backdrop:      ui.RGBA(15, 23, 42, 0.24),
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
}

var cachedThemes = map[themeCacheKey]*ui.Theme{}

func themeFor(dark bool, accent settings.AccentPreset) (macPalette, *ui.Theme) {
	p := paletteFor(dark, accent)
	k := themeCacheKey{dark: dark, accent: accent}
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
	animSidebar  = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.0}}
	animIsland   = ui.Animation{Spring: ui.SpringOptions{Duration: 360 * time.Millisecond, Bounce: 0.08}}
	animBar      = ui.Animation{Spring: ui.SpringOptions{Duration: 460 * time.Millisecond, Bounce: 0.0}}
	animListMove = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.0}}
	animNumber   = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.0}}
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

func glassPillButtonColor(c *ui.Context, key, name, icon string, tint ui.Color, tinted, disabled bool, p macPalette, fn func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).
		Label(name).
		Height(34).
		Shrink(0).
		Padding(0, 14).
		Radius(17).
		Gap(6).
		Center().
		Disabled(disabled)
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	fg := p.label
	mat := glass.Glass{Interactive: !disabled}
	if tinted && !disabled {
		mat.Tint = tint
		fg = p.accentText
	} else if disabled {
		fg = p.labelTert
	}
	b.Material(mat)
	b.Children(func() {
		if icon != "" {
			symbol(c, icon, 13, fg)
		}
		label(c, name, 12.5, fg).FontWeight(560)
	}).OnClick(fn)
	return b
}

func emptyPane(c *ui.Context, icon, title, body string, p macPalette, action func()) {
	ui.Column(c).Fill().Center().Gap(10).Padding(72, 32, 48, 32).Children(func() {
		ui.Box(c).Size(54, 54).Radius(27).Background(p.controlFill).Center().Children(func() {
			symbol(c, icon, 22, p.labelSec)
		})
		label(c, title, 16, p.label).FontWeight(620).Margin(4, 0, 0, 0)
		ui.Text(c, body).FontSize(12.5).TextColor(p.labelSec)
		if action != nil {
			ui.Box(c).Height(6)
			action()
		}
	})
}

const (
	sidebarFullW float32 = 238
	sidebarInset float32 = 6
)

func (a *app) sidebarRadius() float32 {
	if a.windowRadius == nil {
		return 10
	}
	r := float32(a.windowRadius())
	if r <= 0 {
		return 10
	}
	return max(r-sidebarInset, 6)
}

func (a *app) view(c *ui.Context) {
	dark := c.Theme().Dark
	switch a.prefs.Appearance {
	case settings.AppearanceLight:
		dark = false
	case settings.AppearanceDark:
		dark = true
	}
	p, theme := themeFor(dark, a.prefs.Accent)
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

	// Keyboard shortcuts
	if a.confirmKind == confirmNone {
		if a.job == jobIdle {
			c.OnShortcut(ui.Cmd, ui.KeyR, a.triggerCurrentScan)
		}
		c.OnShortcut(ui.Cmd, ui.Key1, func() { a.goTo(cleanPage) })
		c.OnShortcut(ui.Cmd, ui.Key2, func() { a.goTo(uninstallPage) })
		c.OnShortcut(ui.Cmd, ui.Key3, func() { a.goTo(purgePage) })
		c.OnShortcut(ui.Cmd, ui.Key4, func() { a.goTo(installerPage) })
		c.OnShortcut(ui.Cmd, ui.Key5, func() { a.goTo(analyzePage) })
		c.OnShortcut(ui.Cmd, ui.Key6, func() { a.goTo(optimizePage) })
		if isDarwin() {
			c.OnShortcut(ui.Cmd, ui.Key7, func() { a.goTo(slimPage) })
		}
		c.OnShortcut(ui.Cmd, ui.Key8, func() { a.goTo(statusPage) })
		c.OnShortcut(ui.Cmd, ui.Key9, func() { a.goTo(rulesPage) })
		c.OnShortcut(ui.Cmd, ui.Key0, func() { a.goTo(startupPage) })
		c.OnShortcut(ui.Cmd, ui.KeyComma, func() { a.goTo(settingsPage) })
		c.OnShortcut(ui.Cmd|ui.Alt, ui.KeyS, a.toggleSidebar)
		c.OnShortcut(ui.Cmd, ui.KeyBackslash, a.toggleSidebar)
		if a.filterQuery != "" {
			c.OnShortcut(0, ui.KeyEscape, func() { a.filterQuery = "" })
		}
	}

	c.Root().Background(p.canvas)

	// Unified macOS 26 Tahoe Canvas with optional atmospheric top mist
	ui.Box(c).Fill().Background(p.canvas).Clip().Children(func() {
		if a.prefs.Surface != settings.SurfaceMinimal {
			if p.dark {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(220).ZIndex(-1).PassThrough().
					LinearGradient(ui.LinearGradient{
						Angle: 180,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: ui.RGBA(40, 54, 86, 0.52), At: 0},
							{Color: ui.RGBA(28, 36, 54, 0.22), At: 0.34},
							{Color: ui.RGBA(24, 28, 40, 0.06), At: 0.68},
							{Color: ui.Transparent, At: 1},
						},
					})
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(340).ZIndex(-1).PassThrough().
					RadialGradient(ui.RadialGradient{
						Center: ui.Point{X: 0.80, Y: 0.05},
						Radius: 260,
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: p.mistPrimary, At: 0},
							{Color: p.mistSecondary, At: 0.48},
							{Color: ui.Transparent, At: 1},
						},
					})
			} else {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(220).ZIndex(-1).PassThrough().
					LinearGradient(ui.LinearGradient{
						Angle: 180,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: ui.RGBA(202, 216, 239, 0.78), At: 0},
							{Color: ui.RGBA(218, 228, 244, 0.38), At: 0.32},
							{Color: ui.RGBA(232, 238, 248, 0.12), At: 0.66},
							{Color: ui.Transparent, At: 1},
						},
					})
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(340).ZIndex(-1).PassThrough().
					RadialGradient(ui.RadialGradient{
						Center: ui.Point{X: 0.78, Y: 0.05},
						Radius: 250,
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: p.mistPrimary, At: 0},
							{Color: p.mistSecondary, At: 0.50},
							{Color: ui.Transparent, At: 1},
						},
					})
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(300).ZIndex(-1).PassThrough().
					RadialGradient(ui.RadialGradient{
						Center: ui.Point{X: 0.94, Y: 0.04},
						Radius: 195,
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: p.mistSecondary, At: 0},
							{Color: ui.Transparent, At: 1},
						},
					})
			}
		}

		ui.Row(c).Absolute().Fill().AlignItems(ui.Stretch).Children(func() {
			// Left Floating Sidebar inset smoothly over the unified canvas
			sidebarTarget := sidebarFullW
			if a.sidebarCollapsed {
				sidebarTarget = 0
			}
			sidebarSlot := ui.Box(c.Key("sidebar-slot")).Shrink(0).FillHeight()
			sbW := sidebarSlot.AnimateTo("w", sidebarTarget, animSidebar)
			sidebarSlot.Width(sbW)
			fullyExpanded := !a.sidebarCollapsed && sbW >= sidebarFullW-0.5
			if !fullyExpanded {
				sidebarSlot.Clip()
			}
			if sbW > 0.5 || !a.sidebarCollapsed {
				sidebarSlot.Children(func() {
					frame := ui.Box(c.Key("sidebar-frame")).
						Absolute().Top(sidebarInset).Bottom(sidebarInset).Right(0).Width(sidebarFullW - sidebarInset)
					if !fullyExpanded {
						frame.Opacity(min(float32(1), max(float32(0), sbW/sidebarFullW)))
					}
					frame.Children(func() {
						a.floatingSidebar(c, p)
					})
				})
			}

			// Right Content Stage
			workspace := ui.Box(c.Key("workspace")).
				Grow(1).MinWidth(0).
				FillHeight().
				Clip()

			enterM := ui.Motion{Y: 10 * a.navDir, Opacity: 0}
			exitM := ui.Motion{Y: -8 * a.navDir, Opacity: 0}

			workspace.Children(func() {
				ui.Box(c.Key("stage")).Fill().ChildExit(exitM).Children(func() {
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

				// Progressive backdrop blur under top floating toolbar
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(66).PassThrough().
					Material(glass.Blur{
						Radius: 7,
						Mask: &ui.LinearGradient{
							From:  ui.RGB(0, 0, 0),
							To:    ui.Transparent,
							Angle: 180,
							Start: 0.35,
							End:   1,
						},
					})

				a.floatingTopToolbar(c, p)
				a.floatingBottomOverlay(c, p)
			})
		})
	})

	if a.confirmKind != confirmNone {
		a.confirmSheet(c, p)
	}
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

func (a *app) floatingSidebar(c *ui.Context, p macPalette) {
	_, reclaimBytes, _, selectedBytes := a.cleanTotals()
	isBusy := a.job != jobIdle

	pane := ui.Column(c.Key("floating-sidebar")).
		Fill().
		Radius(a.sidebarRadius()).
		Padding(0, 9, 9, 9).
		Background(p.sidebarFill).
		Border(1, p.sidebarBorder).
		Shadow(0, 6, 20, -10, p.shadow)

	pane.Children(func() {
		// Traffic-light drag strip (macOS reserves 74px for traffic lights; Windows uses native title bar)
		dragLeftPad := float32(74)
		if isWindows() {
			dragLeftPad = 10
		}
		ui.Row(c).Height(38).Shrink(0).Padding(0, 2, 0, dragLeftPad).AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Spacer(c)
			collapseBtn := ui.ButtonBase(c.Key("sidebar-collapse")).
				Label("收起侧边栏").
				Tooltip("收起侧边栏 (" + modKeyLabel() + "S)").
				Size(28, 28).Radius(8).Center().
				Cursor(ui.CursorPointer)
			cHover := collapseBtn.Hovered()
			collapseBtn.Background(collapseBtn.AnimateColor("bg", func() ui.Color {
				if cHover {
					return p.sidebarHover
				}
				return ui.Transparent
			}(), animColor))
			cFg := collapseBtn.AnimateColor("fg", func() ui.Color {
				if cHover {
					return p.label
				}
				return p.labelSec
			}(), animColor)
			collapseBtn.Children(func() {
				symbol(c, "sidebar.left", 14.5, cFg)
			}).OnClick(func() { a.sidebarCollapsed = true })
		})

		// Compact Disk Space Meter
		ui.Column(c.Key("disk-inline")).Padding(4, 10, 10, 10).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Children(func() {
				label(c, "可用空间", 11, p.labelSec).FontWeight(500)
				ui.Spacer(c)
				freeStr := "—"
				if a.total > 0 {
					freeStr = units.BytesSI(a.free)
				}
				rollingNum(c, "side-free", freeStr, 13, p.label).FontWeight(630)
			})
			if a.total > 0 {
				used := a.total - a.free
				usedPct := float32(math.Min(100, math.Max(0, 100*float64(used)/float64(a.total))))
				recPct := float32(0)
				if a.scanned && reclaimBytes > 0 {
					recPct = float32(math.Min(float64(usedPct), math.Max(5.5, 100*float64(reclaimBytes)/float64(a.total))))
				}
				track := ui.Box(c.Key("side-track")).Height(4).Radius(2).Background(p.label.Alpha(0.09)).Clip()
				uW := track.AnimateTo("u", usedPct, animBar)
				rW := track.AnimateTo("r", recPct, animBar)
				track.Children(func() {
					ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).WidthPercent(uW).Radius(2).Background(p.labelTert.Alpha(0.55))
					if rW > 0.2 {
						start := max(float32(0), uW-rW)
						barCol := p.accent
						if selectedBytes == 0 {
							barCol = p.accent.Alpha(0.7)
						}
						ui.Box(c).Absolute().LeftPercent(start).Top(0).Bottom(0).WidthPercent(rW).Radius(2).Background(barCol)
					}
				})
				if isBusy {
					track.DrawOver(func(pt *ui.Painter, r ui.Rect) {
						pt.AnimationFrameRate(60)
						pt.Clip(r, r.H/2, func() {
							t := float32(math.Mod(float64(pt.Now().UnixMilli())/1200.0, 1.0))
							w := r.W * 0.42
							sx := r.X - w + t*(r.W+w)
							pt.FillGradient(ui.Rect{X: sx, Y: r.Y, W: w, H: r.H}, ui.LinearGradient{
								Angle: 90,
								Stops: []ui.GradientStop{
									{Color: p.accent.Alpha(0), At: 0},
									{Color: p.accent.Alpha(0.92), At: 0.5},
									{Color: p.accent.Alpha(0), At: 1},
								},
							}, r.H/2)
						})
					})
				}
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					if a.scanned && reclaimBytes > 0 {
						numLabel(c, "可释放 "+units.BytesSI(reclaimBytes), 10, p.accent).FontWeight(560)
					} else {
						numLabel(c, "已用 "+units.BytesSI(used), 10, p.labelTert)
					}
					ui.Spacer(c)
					numLabel(c, units.BytesSI(a.total), 10, p.labelTert)
				})
			}
		})

		ui.Box(c).Height(1).Background(p.separator).Margin(0, 8, 8, 8)

		// Scrollable Navigation Groups (3 clean sections covering all Mole CLI modules)
		ui.Scroll(c.Key("side-nav-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				label(c, "清理与卸载", 10, p.labelTert).FontWeight(620).Padding(2, 10, 4, 10)
				cleanMeta := ""
				if a.scanned && reclaimBytes > 0 {
					cleanMeta = units.BytesSI(reclaimBytes)
				}
				a.sidebarNavItem(c, cleanPage, "深度清理", "sparkles", cleanMeta, p.accent, p)
				appMeta := ""
				if a.appsScanned {
					appMeta = fmt.Sprintf("%d", len(a.apps))
				}
				a.sidebarNavItem(c, uninstallPage, "应用卸载", "app.badge.checkmark", appMeta, p.labelTert, p)
				purgeMeta := ""
				if a.purgeScanned && len(a.purgeItems) > 0 {
					purgeMeta = fmt.Sprintf("%d", len(a.purgeItems))
				}
				a.sidebarNavItem(c, purgePage, "构建产物", "shippingbox", purgeMeta, p.labelTert, p)
				instMeta := ""
				if a.instScanned && len(a.instItems) > 0 {
					instMeta = fmt.Sprintf("%d", len(a.instItems))
				}
				a.sidebarNavItem(c, installerPage, "安装包清理", "opticaldiscdrive", instMeta, p.labelTert, p)

				ui.Box(c).Height(1).Background(p.separator).Margin(8, 8, 8, 8)

				label(c, "分析与优化", 10, p.labelTert).FontWeight(620).Padding(0, 10, 4, 10)
				a.sidebarNavItem(c, analyzePage, "磁盘分析", "chart.pie", "", p.labelTert, p)
				a.sidebarNavItem(c, optimizePage, "系统优化", "bolt.shield", "", p.labelTert, p)
				startupMeta, startupCol := "", p.labelTert
				if a.startupScanned {
					totalSt, _, _, missSt := a.startupStats()
					if missSt > 0 {
						startupMeta, startupCol = fmt.Sprintf("%d 缺失", missSt), p.amber
					} else if totalSt > 0 {
						startupMeta = fmt.Sprintf("%d", totalSt)
					}
				}
				a.sidebarNavItem(c, startupPage, "启动项管理", "power", startupMeta, startupCol, p)
				if isDarwin() {
					slimMeta := ""
					if a.slimScanned && len(a.slimResult.Candidates) > 0 {
						slimMeta = fmt.Sprintf("%d", len(a.slimResult.Candidates))
					}
					a.sidebarNavItem(c, slimPage, "应用瘦身", "arrow.down.right.and.arrow.up.left", slimMeta, p.labelTert, p)
				}
				statusMeta, statusCol := "", p.green
				if a.statusHasSnap {
					statusMeta = fmt.Sprintf("%d", a.statusSnap.HealthScore)
					statusCol, _ = healthTone(a.statusSnap.HealthScore, p)
				}
				a.sidebarNavItem(c, statusPage, "系统状态", "gauge.with.dots.needle.67percent", statusMeta, statusCol, p)

				ui.Box(c).Height(1).Background(p.separator).Margin(8, 8, 8, 8)

				label(c, "管理", 10, p.labelTert).FontWeight(620).Padding(0, 10, 4, 10)
				wlMeta := ""
				if a.whitelistSet != nil && len(a.whitelistSet.Entries()) > 0 {
					wlMeta = fmt.Sprintf("%d", len(a.whitelistSet.Entries()))
				}
				a.sidebarNavItem(c, rulesPage, "规则与白名单", "slider.horizontal.3", wlMeta, p.labelTert, p)
				histMeta := ""
				if len(a.events) > 0 {
					histMeta = fmt.Sprintf("%d", len(a.events))
				}
				a.sidebarNavItem(c, historyPage, "操作记录", "clock.arrow.circlepath", histMeta, p.labelTert, p)
				if len(a.issues) > 0 {
					a.sidebarNavItem(c, issuesPage, "操作提示", "exclamationmark.triangle", fmt.Sprintf("%d", len(a.issues)), p.amber, p)
				}
				setMeta, setCol := "", p.labelTert
				if a.updaterState.Available != "" {
					setMeta, setCol = "新版", p.accent
				} else if !a.hasFullDisk {
					setMeta, setCol = "权限", p.amber
				}
				a.sidebarNavItem(c, settingsPage, "设置", "gearshape", setMeta, setCol, p)
			})
		})

		ui.Box(c).Height(1).Background(p.separator).Margin(6, 8, 6, 8)

		// Open System Trash / Recycle Bin utility row
		trashLabel := "打开" + trashName()
		trashBtn := ui.ButtonBase(c.Key("trash")).
			Label(trashLabel).
			Height(32).Radius(9).Padding(0, 10).Gap(8).
			Justify(ui.Start).AlignItems(ui.Center).
			Cursor(ui.CursorPointer)
		tHover := trashBtn.Hovered()
		trashBtn.Background(trashBtn.AnimateColor("bg", func() ui.Color {
			if tHover {
				return p.sidebarHover
			}
			return ui.Transparent
		}(), animColor))
		tFg := trashBtn.AnimateColor("fg", func() ui.Color {
			if tHover {
				return p.label
			}
			return p.labelSec
		}(), animColor)
		trashBtn.Children(func() {
			symbol(c, "trash", 13.5, tFg)
			label(c, trashLabel, 12, tFg).FontWeight(500).Grow(1).MinWidth(0)
			arr := symbol(c, "arrow.up.right", 10, p.labelTert)
			dx, dy := float32(0), float32(0)
			if tHover {
				dx, dy = 1.5, -1.5
			}
			arr.AnimatePose(ui.Pose{X: dx, Y: dy}, animHover)
		}).OnClick(func() {
			if err := openSystemTrash(a.home); err != nil {
				a.showError("无法打开系统"+trashName(), 3*time.Second)
			}
		})
	})
}

func (a *app) sidebarNavItem(c *ui.Context, pageID int, name, icon, meta string, metaCol ui.Color, p macPalette) {
	active := a.page == pageID
	btn := ui.ButtonBase(c.Key("nav-"+name)).
		Label(name).
		Height(33).Radius(9).Padding(0, 10).Gap(9).
		Justify(ui.Start).AlignItems(ui.Center).
		Cursor(ui.CursorPointer)

	hovered := btn.Hovered() && !active
	btn.Background(btn.AnimateColor("bg", func() ui.Color {
		if hovered {
			return p.sidebarHover
		}
		return ui.Transparent
	}(), animColor))

	fg := btn.AnimateColor("fg", func() ui.Color {
		if active || hovered {
			return p.label
		}
		return p.labelSec
	}(), animColor)

	btn.Children(func() {
		if active {
			pill := ui.Box(c.Key("nav-pill")).
				Absolute().Fill().ZIndex(-1).
				Radius(9).
				Background(p.sidebarActive).
				Border(1, p.sidebarBorder).
				Transition(ui.ElementTransition{Match: navPillMatch{}, Animation: &animPill}).
				PassThrough()
			if !p.dark {
				pill.Shadow(0, 2, 8, -3, p.shadow)
			}
		}
		icoCol := fg
		if active {
			icoCol = p.accent
		} else if pageID == issuesPage {
			icoCol = p.amber
		}
		symbol(c, icon, 13.5, icoCol)
		label(c, name, 12.5, fg).FontWeight(func() int {
			if active {
				return 600
			}
			return 500
		}()).Grow(1).MinWidth(0)
		if meta != "" {
			col := metaCol
			if active && col == p.labelTert {
				col = p.label
			}
			numLabel(c, meta, 11, col).FontWeight(560)
		}
	}).OnClick(func() { a.goTo(pageID) })
}

func (a *app) floatingTopToolbar(c *ui.Context, p macPalette) {
	title, sub := a.toolbarHeading()

	showSearch := (a.page == cleanPage && a.scanned) ||
		(a.page == uninstallPage && a.appsScanned) ||
		(a.page == purgePage && a.purgeScanned) ||
		(a.page == installerPage && a.instScanned) ||
		(a.page == startupPage && a.startupScanned)
	showSort := a.page == cleanPage && a.scanned

	scanBtnLabel := "扫描"
	switch a.page {
	case cleanPage:
		if a.scanned {
			scanBtnLabel = "重新扫描"
		} else {
			scanBtnLabel = "开始扫描"
		}
	case uninstallPage:
		scanBtnLabel = "扫描应用"
		if a.appsScanned {
			scanBtnLabel = "刷新应用"
		}
	case purgePage:
		scanBtnLabel = "扫描产物"
	case installerPage:
		scanBtnLabel = "扫描安装包"
	case analyzePage:
		scanBtnLabel = "重新扫描"
		if !a.analyzeScanned {
			scanBtnLabel = "扫描磁盘"
		}
	case optimizePage:
		scanBtnLabel = "重新诊断"
	case startupPage:
		scanBtnLabel = "刷新启动项"
		if !a.startupScanned {
			scanBtnLabel = "扫描启动项"
		}
	case slimPage:
		scanBtnLabel = "扫描应用"
	case statusPage:
		scanBtnLabel = "立即刷新"
	case settingsPage:
		scanBtnLabel = "检测权限"
	default:
		scanBtnLabel = ""
	}

	if a.sidebarCollapsed && isDarwin() {
		ui.Box(c.Key("traffic-drag-strip")).Absolute().Top(0).Left(0).Width(88).Height(44).DragWindow()
	}

	tbRow := ui.Row(c.Key("top-toolbar")).
		Absolute().Top(sidebarInset).Right(20).Height(38).
		Gap(12).AlignItems(ui.Center)
	tbLeftTarget := float32(20)
	if a.sidebarCollapsed && isDarwin() {
		tbLeftTarget = 88
	}
	tbRow.Left(tbRow.AnimateTo("left", tbLeftTarget, animSidebar))
	tbRow.Children(func() {
		if a.sidebarCollapsed {
			expandBtn := ui.ButtonBase(c.Key("sidebar-expand")).
				Label("展开侧边栏").
				Tooltip("展开侧边栏 (⌥⌘S)").
				Size(34, 34).Radius(17).Shrink(0).Center().
				Material(glass.Glass{Interactive: true}).
				Shadow(0, 4, 16, -6, p.glassShadow).
				Cursor(ui.CursorPointer)
			expandBtn.Children(func() {
				symbol(c, "sidebar.left", 14.5, p.label)
			}).OnClick(func() { a.sidebarCollapsed = false })
		}

		// Horizontally aligned title lockup (center Y = 29, exact match with inputs, buttons & traffic lights)
		ui.Row(c).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
				label(c, title, 18, p.label).FontWeight(650).LetterSpacing(-0.3)
				if sub != "" {
					rollingNum(c, fmt.Sprintf("tb-sub-%d", a.page), sub, 12, p.labelSec)
				}
			})
		})

		if showSearch {
			searchBox := ui.Row(c.Key("glass-search")).
				Width(182).Height(34).Padding(0, 12).Radius(17).Gap(7).AlignItems(ui.Center).
				Material(glass.Glass{Interactive: true}).
				Shadow(0, 4, 16, -6, p.glassShadow)
			searchBox.Children(func() {
				symbol(c, "magnifyingglass", 12.5, p.labelSec)
				ui.TextInputBase(c.Key("top-filter"), &a.filterQuery).
					Placeholder("筛选…").
					PlaceholderColor(p.labelTert).
					FontSize(12).TextColor(p.label).
					Grow(1).MinWidth(0)
				if a.filterQuery != "" {
					clr := ui.ButtonBase(c.Key("clear-filter")).Label("清除筛选").Size(16, 16).Radius(8).Center().Cursor(ui.CursorPointer)
					clr.Children(func() { symbol(c, "xmark.circle.fill", 12, p.labelTert) }).OnClick(func() { a.filterQuery = "" })
				}
			})
		}

		if showSort || scanBtnLabel != "" {
			grp := glass.NewGroup(c)
			grp.Radius = 17
			grp.Element.Radius(17).Shadow(0, 4, 16, -6, p.glassShadow)
			grp.Gap(4).AlignItems(ui.Center).Children(func() {
				if showSort {
					sortName := "按大小"
					nextSort := sortByDate
					if a.sortMode == sortByDate {
						sortName = "按时间"
						nextSort = sortBySize
					}
					sb := ui.ButtonBase(c.Key("sort-toggle")).
						Label(sortName).Height(34).Padding(0, 13).Radius(17).Gap(6).Center().
						Cursor(ui.CursorPointer)
					sb.Background(sb.AnimateColor("bg", func() ui.Color {
						if sb.Hovered() {
							return p.sidebarHover
						}
						return ui.Transparent
					}(), animColor))
					sb.Children(func() {
						symbol(c, "arrow.up.arrow.down", 12.5, p.label)
						label(c, sortName, 12.5, p.label).FontWeight(550)
					}).OnClick(func() { a.sortMode = nextSort })
					grp.Pane(sb)
				}

				if scanBtnLabel != "" {
					if a.job != jobIdle {
						cb := ui.ButtonBase(c.Key("job-cancel")).
							Label("取消操作").Height(34).Padding(0, 14).Radius(17).Gap(6).Center().
							Cursor(ui.CursorPointer)
						cb.Background(cb.AnimateColor("bg", func() ui.Color {
							if cb.Hovered() {
								return p.sidebarHover
							}
							return ui.Transparent
						}(), animColor))
						cb.Children(func() {
							symbol(c, "stop.fill", 12, p.label)
							label(c, "取消", 12.5, p.label).FontWeight(560)
						}).OnClick(a.cancelJob)
						grp.Pane(cb)
					} else {
						scb := ui.ButtonBase(c.Key("top-action")).
							Label(scanBtnLabel).Height(34).Padding(0, 14).Radius(17).Gap(6).Center().
							Cursor(ui.CursorPointer)
						scb.Background(scb.AnimateColor("bg", func() ui.Color {
							if scb.Hovered() {
								return p.sidebarHover
							}
							return ui.Transparent
						}(), animColor))
						scb.Children(func() {
							symbol(c, "arrow.clockwise", 12.5, p.label)
							label(c, scanBtnLabel, 12.5, p.label).FontWeight(560)
						}).OnClick(a.triggerCurrentScan)
						grp.Pane(scb)
					}
				}
			})
		}
	})
}

func (a *app) toolbarHeading() (string, string) {
	switch a.page {
	case cleanPage:
		if a.scanned {
			cnt, sz, _, _ := a.cleanTotals()
			return "深度清理", fmt.Sprintf("%d 项可清理 · %s", cnt, units.BytesSI(sz))
		}
		return "深度清理", fmt.Sprintf("全量 8 类扫描 · 保留近 %d 天文件", a.retentionDays)
	case uninstallPage:
		if a.appsScanned {
			return "应用卸载", fmt.Sprintf("已发现 %d 个应用", len(a.apps))
		}
		return "应用卸载", "关联残留分析与个人数据保护"
	case purgePage:
		if a.purgeScanned {
			var total int64
			for _, it := range a.purgeItems {
				total += it.Bytes
			}
			return "构建产物", fmt.Sprintf("%d 个产物 · %s", len(a.purgeItems), units.BytesSI(total))
		}
		return "构建产物", "node_modules / target / dist / .venv / Pods"
	case installerPage:
		if a.instScanned {
			var total int64
			for _, it := range a.instItems {
				total += it.Bytes
			}
			return "安装包清理", fmt.Sprintf("%d 个安装包 · %s", len(a.instItems), units.BytesSI(total))
		}
		if isWindows() {
			return "安装包清理", "扫描 .msi / .msix / .exe 安装程序 / .iso 与压缩包"
		}
		return "安装包清理", "扫描 .dmg / .pkg / .iso / .xip 与应用压缩包"
	case analyzePage:
		if a.analyzeScanned {
			if a.analyzeReport.FullDisk && a.analyzeReport.DiskTotal > 0 {
				return "磁盘分析", fmt.Sprintf("%s / %s", units.BytesSI(a.analyzeReport.TotalBytes), units.BytesSI(a.analyzeReport.DiskTotal))
			}
			return "磁盘分析", units.BytesSI(a.analyzeReport.TotalBytes)
		}
		return "磁盘分析", ""
	case optimizePage:
		return "系统优化", "DNS、访达缩略图、数据库与本地快照维护"
	case startupPage:
		if a.startupScanned {
			totalSt, enabledSt, _, missSt := a.startupStats()
			if missSt > 0 {
				return "启动项管理", fmt.Sprintf("%d 项 · %d 已启用 · %d 项缺失残留", totalSt, enabledSt, missSt)
			}
			return "启动项管理", fmt.Sprintf("%d 项 · %d 已启用", totalSt, enabledSt)
		}
		if isWindows() {
			return "启动项管理", "管理 Windows 注册表自启动项与启动文件夹"
		}
		return "启动项管理", "管理登录项、LaunchAgents、LaunchDaemons 与后台托管项"
	case slimPage:
		if a.slimScanned {
			return "应用瘦身", fmt.Sprintf("%d 个可瘦身通用应用", len(a.slimResult.Candidates))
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
	showProgress := a.job != jobIdle
	actionTitle, actionSummary, actionBtn, actionIcon, actionDanger, actionCount := a.bottomIslandAction()
	showAction := !showProgress && actionCount > 0
	// The toast stacks above the progress / action island instead of yielding to it,
	// so results and failures stay visible while a selection or a follow-up job is on screen.
	showToast := a.toastMsg != "" && !a.toastUntil.IsZero() && time.Now().Before(a.toastUntil)

	if showAction || showProgress {
		bottomMist := ui.RGBA(138, 178, 242, 0.18)
		if p.dark {
			bottomMist = ui.RGBA(52, 114, 232, 0.16)
		}
		ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(180).PassThrough().
			RadialGradient(ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.96},
				Radius: 170,
				Oklab:  true,
				Stops: []ui.GradientStop{
					{Color: bottomMist, At: 0},
					{Color: ui.Transparent, At: 1},
				},
			})
		ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(74).PassThrough().
			Material(glass.Blur{
				Radius: 7,
				Mask: &ui.LinearGradient{
					From:  ui.RGB(0, 0, 0),
					To:    ui.Transparent,
					Angle: 0,
					Start: 0.3,
					End:   1,
				},
			})
	}

	ui.Column(c).Absolute().Left(0).Right(0).Bottom(18).Gap(10).AlignItems(ui.Center).PassThrough().Children(func() {
		if showToast {
			a.toastPill(c, p)
		}

		if showProgress {
			island := ui.Row(c.Key("island-progress")).
				Height(46).Padding(0, 8, 0, 16).Radius(23).Gap(12).AlignItems(ui.Center).
				Material(glass.Glass{}).
				Shadow(0, 14, 34, -10, p.shadow).
				Transition(ui.ElementTransition{
					Enter:     &ui.Motion{Y: 22, Opacity: 0, Scale: 0.94},
					Exit:      &ui.Motion{Y: 16, Opacity: 0, Scale: 0.95},
					Animation: &animIsland,
				})
			island.Children(func() {
				msg := a.jobLabel
				progPct := float32(25)
				if a.job == jobCleanScan {
					idx := int(a.progress.Load())
					if idx >= 0 && idx < len(cleaner.Categories) {
						msg = "正在扫描 · " + cleaner.Categories[idx].Name
					}
					progPct = float32(idx+1) / float32(cleaner.CategoryCount) * 100
				} else if a.job == jobAnalyzeScan {
					n := a.progress.Load()
					if n > 0 {
						msg = fmt.Sprintf("正在分析磁盘 · 已扫描 %d 个文件…", n)
					}
					progPct = 55
				} else if a.progressMax > 1 {
					cur := int(a.progress.Load()) + 1
					if cur > a.progressMax {
						cur = a.progressMax
					}
					msg = fmt.Sprintf("%s（%d / %d）", a.jobLabel, cur, a.progressMax)
					progPct = float32(cur) / float32(a.progressMax) * 100
				}
				symbol(c, "sparkles", 14, p.accent)
				ui.Column(c).Gap(4).Children(func() {
					numLabel(c, msg, 12.5, p.label).FontWeight(550)
					bar := ui.Box(c.Key("island-bar")).Width(170).Height(3).Radius(2).Background(p.label.Alpha(0.12)).Clip()
					w := bar.AnimateTo("w", max(10, min(100, progPct)), animBar)
					bar.Children(func() {
						ui.Box(c).Height(3).Radius(2).WidthPercent(w).Background(p.accent)
					})
				})
				glassPillButton(c, "island-stop", "取消", "", false, false, p, a.cancelJob)
			})
			return
		}

		if showAction {
			island := ui.Row(c.Key("island-action")).
				Height(48).Padding(0, 7, 0, 18).Radius(24).Gap(14).AlignItems(ui.Center).
				Material(glass.Glass{}).
				Shadow(0, 16, 38, -10, p.shadow).
				Transition(ui.ElementTransition{
					Enter:     &ui.Motion{Y: 26, Opacity: 0, Scale: 0.92},
					Exit:      &ui.Motion{Y: 18, Opacity: 0, Scale: 0.94},
					Animation: &animIsland,
				})
			island.Children(func() {
				ui.Row(c).Gap(6).Shrink(0).AlignItems(ui.Baseline).Children(func() {
					rollingNum(c, "isl-cnt", actionTitle, 12.5, p.labelSec).FontWeight(520).Shrink(0)
					if actionSummary != "" {
						label(c, "·", 12, p.labelTert).Shrink(0)
						rollingNum(c, "isl-sz", actionSummary, 13, p.label).FontWeight(640).Shrink(0)
					}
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
	ico, col := "info.circle.fill", p.accent
	switch a.toastTone {
	case toastSuccess:
		ico, col = "checkmark.circle.fill", p.green
	case toastError:
		ico, col = "exclamationmark.triangle.fill", p.red
	}
	toast := ui.Row(c.Key(fmt.Sprint("toast-", a.toastSeq))).
		MinHeight(38).MaxWidth(560).Padding(9, 16).Radius(19).Gap(8).AlignItems(ui.Center).
		Material(glass.Glass{}).
		Shadow(0, 10, 26, -8, p.shadow).
		Transition(ui.ElementTransition{
			Enter:     &ui.Motion{Y: 18, Opacity: 0, Scale: 0.94},
			Exit:      &ui.Motion{Y: 12, Opacity: 0, Scale: 0.95},
			Animation: &animIsland,
		})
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

		panel.Width(428).
			Padding(24).
			Radius(20).
			Material(glass.Glass{}).
			Shadow(0, 28, 60, -14, p.shadow).
			AnimatePose(panelPose, animIsland)

		icoBg := p.accentSoft
		icoFg := p.accent
		btnTint := p.accent
		if danger {
			icoBg = p.redSoft
			icoFg = p.red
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
						symbol(c, icon, 19, icoFg)
					})
				}
				ui.Column(c).Gap(3).Grow(1).MinWidth(0).Children(func() {
					label(c, title, 15.5, p.label).FontWeight(650)
					numLabel(c, sub, 12, icoFg).FontWeight(580)
				})
			})

			ui.Text(c, body).FontSize(12.5).TextColor(p.labelSec).FixedLineHeight(19)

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
