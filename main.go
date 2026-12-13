package main

import (
	"clearspace/internal/settings"
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	updaternative "github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
)

func themeSourceFor(mode settings.AppearanceMode) mygo.ThemeSource {
	switch mode {
	case settings.AppearanceLight:
		return mygo.ThemeLight
	case settings.AppearanceDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

func main() {
	mygo.App.SetName("余白")
	mygo.Use(updaternative.New(updater.Options{
		Language: "zh-Hans",
	}))
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	a := newApp(home, mygo.Shell.TrashItem)
	a.applyAppearance = func(mode settings.AppearanceMode) {
		mygo.Theme.SetSource(themeSourceFor(mode))
	}
	mygo.Theme.SetSource(themeSourceFor(a.prefs.Appearance))
	a.readUpdaterState = func() updaterSnapshot {
		ver := mygo.App.Version()
		if ver == "" {
			ver = fallbackAppVersion
		}
		return updaterSnapshot{
			Enabled:      mygo.Updater.Enabled(),
			Version:      ver,
			Available:    updater.AvailableVersion(),
			AutoCheck:    updater.AutomaticChecks(),
			AutoDownload: updater.AutomaticDownloads(),
			LastCheck:    updater.LastCheck(),
		}
	}
	a.triggerUpdateCheck = func() {
		updater.CheckForUpdates()
	}
	a.setUpdateAutoCheck = func(on bool) {
		updater.SetAutomaticChecks(on)
	}
	a.setUpdateAutoDownload = func(on bool) {
		updater.SetAutomaticDownloads(on)
	}
	if envFeed := os.Getenv(updateFeedURLEnvVar); envFeed != "" {
		if norm, err := validateUpdateFeedURL(envFeed); err == nil && norm != "" {
			mygo.Updater.SetSource(newHTTPDirUpdateSource(norm))
		} else if err != nil {
			log.Printf("clearspace: ignore invalid %s: %v", updateFeedURLEnvVar, err)
		}
	}

	var win *mygo.Window
	a.windowRadius = func() float64 {
		if win == nil {
			return 0
		}
		return win.CornerRadius()
	}
	updater.OnChange(func() {
		a.syncUpdaterState()
		if win != nil {
			win.Update(func() {})
		}
	})
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if win != nil {
			win.Show()
			win.Focus()
		}
	})
	mygo.App.WhenReady(func() {
		a.syncUpdaterState()
		if isDarwin() {
			mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
				{Label: "余白", Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleAbout},
					updater.MenuItem(),
					mygo.Separator(),
					{Label: "设置…", Accelerator: "CmdOrCtrl+,", Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.goTo(settingsPage)
						if win != nil {
							win.Update(func() {})
						}
					}},
					mygo.Separator(),
					{Role: mygo.RoleServices},
					mygo.Separator(),
					{Role: mygo.RoleHide},
					{Role: mygo.RoleHideOthers},
					{Role: mygo.RoleUnhide},
					mygo.Separator(),
					{Role: mygo.RoleQuit},
				}},
				{Role: mygo.RoleEditMenu},
				{Role: mygo.RoleWindowMenu},
			}))
		}
		opts := mygo.WindowOptions{
			Title:           "余白 · 文件清理",
			Width:           1060,
			Height:          720,
			MinWidth:        820,
			MinHeight:       580,
			BackgroundColor: "light-dark(#e8f7f1, #0b2b27)",
			Content:         ui.View(a.view),
		}
		if isDarwin() {
			opts.TitleBarStyle = mygo.TitleBarHiddenInset
			opts.TrafficLightPosition = &mygo.Point{X: 19, Y: 19}
		}
		win = mygo.NewWindow(opts)
		win.Update(func() {})
		win.OnClose(func(e *mygo.CloseEvent) {
			if a.job == jobCleanRun || a.job == jobUninstallRun || a.job == jobPurgeRun || a.job == jobInstallerRun || a.job == jobAgentsRun || a.job == jobOptimizeRun || a.job == jobSlimRun {
				a.cancelJob()
				e.PreventDefault()
			} else if a.job != jobIdle {
				a.cancelJob()
			}
		})
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if a.job == jobCleanRun || a.job == jobUninstallRun || a.job == jobPurgeRun || a.job == jobInstallerRun || a.job == jobAgentsRun || a.job == jobOptimizeRun || a.job == jobSlimRun {
			a.cancelJob()
			e.PreventDefault()
		}
	})
	mygo.App.OnWindowAllClosed(func() { mygo.App.Quit() })
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
