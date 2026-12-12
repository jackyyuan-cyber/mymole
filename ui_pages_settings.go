package main

import (
	"clearspace/internal/permissions"
	"clearspace/internal/settings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// --- 11. Settings: macOS Access Permissions & UI Theme ---

func (a *app) settingsWorkspace(c *ui.Context, p macPalette) {
	ui.Scroll(c.Key("settings-scroll")).TrackScroll(&a.settingsScroll).Fill().Padding(62, 22, 48, 22).ScrollbarInsets(58, 0, 12, 0).Children(func() {
		ui.Column(c).Gap(16).Children(func() {
			// Section 1: Software Update (MyGo Native Updater)
			a.settingsUpdateCard(c, p)

			// Section 2: Access Permissions Management
			a.settingsPermissionsCard(c, p)

			// Section 3: UI Theme & Appearance Settings
			a.settingsThemeCard(c, p)
		})
	})
}

func (a *app) settingsUpdateCard(c *ui.Context, p macPalette) {
	st := a.updaterState
	ver := st.Version
	if ver == "" {
		ver = fallbackAppVersion
	}

	ui.Column(c).Padding(16, 18).Radius(14).Background(p.sidebarFill).Border(1, p.separator).Gap(12).Children(func() {
		// Header row
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(32, 32).Radius(9).Background(p.accentSoft).Center().Children(func() {
				symbol(c, "arrow.down.circle", 16, p.accent)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					label(c, "软件更新", 14, p.label).FontWeight(630)
					pillBadge(c, "v"+ver, p.labelSec, p.controlFill)
					if isPrereleaseVersion(ver) {
						pillBadge(c, "测试版", p.amber, p.amberSoft)
					}
					if st.Available != "" {
						pillBadge(c, "可升级 v"+st.Available, p.accent, p.accentSoft)
					} else if st.Enabled {
						pillBadge(c, "已签名", p.green, p.greenSoft)
					} else {
						pillBadge(c, "本地构建", p.labelSec, p.controlFill)
					}
				})
				meta := "当前版本 v" + ver
				if !st.LastCheck.IsZero() {
					meta = "上次检查 " + st.LastCheck.Local().Format("2006-01-02 15:04")
				}
				label(c, meta, 11.5, p.labelSec)
			})

			chkBtn := ui.ButtonBase(c.Key("upd-check")).Label("检查更新").Height(30).Padding(0, 14).Radius(8).Gap(6).Center().Cursor(ui.CursorPointer)
			chkBtn.Background(p.accent).Children(func() {
				symbol(c, "arrow.clockwise", 11.5, p.accentText)
				label(c, "检查更新", 12, p.accentText).FontWeight(600)
			}).OnClick(a.checkAppUpdates)
		})

		// Preferences toggles
		ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Grow(1).Basis(0).Padding(10, 12).Radius(10).Background(p.controlFill.Alpha(0.55)).Border(1, p.separator).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					label(c, "自动检查更新", 12.5, p.label).FontWeight(580)
					label(c, "每日检查新版本", 10.5, p.labelTert)
				})
				autoChk := st.AutoCheck
				ui.Switch(c.Key("upd-auto-chk"), &autoChk).OnChange(func() {
					a.updaterState.AutoCheck = autoChk
					if a.setUpdateAutoCheck != nil {
						a.setUpdateAutoCheck(autoChk)
					}
				})
			})

			ui.Row(c).Grow(1).Basis(0).Padding(10, 12).Radius(10).Background(p.controlFill.Alpha(0.55)).Border(1, p.separator).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					label(c, "自动下载安装", 12.5, p.label).FontWeight(580)
					label(c, "下次启动生效", 10.5, p.labelTert)
				})
				autoDl := st.AutoDownload
				ui.Switch(c.Key("upd-auto-dl"), &autoDl).OnChange(func() {
					a.updaterState.AutoDownload = autoDl
					if a.setUpdateAutoDownload != nil {
						a.setUpdateAutoDownload(autoDl)
					}
				})
			})
		})
	})
}

func (a *app) settingsPermissionsCard(c *ui.Context, p macPalette) {
	ui.Column(c).Padding(16, 18).Radius(14).Background(p.sidebarFill).Border(1, p.separator).Gap(12).Children(func() {
		// Header row
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(32, 32).Radius(9).Background(p.accentSoft).Center().Children(func() {
				symbol(c, "lock.shield.fill", 15, p.accent)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					label(c, "系统访问权限管理", 14, p.label).FontWeight(630)
					if isWindows() {
						if len(a.permItems) > 0 && a.permItems[0].State == permissions.StateGranted {
							pillBadge(c, "管理员模式", p.green, p.greenSoft)
						} else {
							pillBadge(c, "标准用户", p.labelSec, p.controlFill)
						}
					} else if a.hasFullDisk {
						pillBadge(c, "权限完整", p.green, p.greenSoft)
					} else {
						pillBadge(c, "缺少完全磁盘访问权限", p.amber, p.amberSoft)
					}
				})
				if isWindows() {
					label(c, "查看当前 Windows 权限状态；普通用户缓存可直接清理，系统目录清理将在执行时按需请求 UAC 授权。", 11.5, p.labelSec)
				} else {
					label(c, "管理 macOS 隐私授权，确保沙盒容器残留（~/Library/Containers）、Safari 缓存与受保护应用可正常清理。", 11.5, p.labelSec)
				}
			})

			if a.appBundlePath != "" {
				locBtn := ui.ButtonBase(c.Key("perm-locate-app")).Label("定位应用").Height(28).Padding(0, 11).Radius(8).Gap(5).Center().Cursor(ui.CursorPointer)
				locBtn.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
					symbol(c, "folder", 11.5, p.label)
					label(c, "定位应用", 11.5, p.label).FontWeight(560)
				}).OnClick(func() {
					mygo.Shell.ShowItemInFolder(a.appBundlePath)
				})
			}

			refBtn := ui.ButtonBase(c.Key("perm-recheck")).Label("重新检测").Height(28).Padding(0, 11).Radius(8).Gap(5).Center().Cursor(ui.CursorPointer)
			refBtn.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
				symbol(c, "arrow.clockwise", 11.5, p.accent)
				label(c, "重新检测", 11.5, p.accent).FontWeight(580)
			}).OnClick(func() {
				a.refreshPermissions()
				if a.hasFullDisk {
					a.showToast("已获得完全磁盘访问权限", true, 2600*time.Millisecond)
				} else {
					a.showToast("尚未获得完全磁盘访问权限，请在系统设置中授权后重启应用", false, 3400*time.Millisecond)
				}
			})
		})

		// Individual macOS Privacy Permission items
		for _, item := range a.permItems {
			it := item
			rowBg := p.controlFill.Alpha(0.55)
			if it.State == permissions.StateDenied {
				rowBg = p.amberSoft.Alpha(0.65)
			}
			ui.Column(c.Key("perm-item-"+it.ID)).Padding(12, 14).Radius(11).Background(rowBg).Border(1, p.separator).Gap(6).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							label(c, it.Name, 13, p.label).FontWeight(600)
							switch it.State {
							case permissions.StateGranted:
								pillBadge(c, "已授权", p.green, p.greenSoft)
							case permissions.StateDenied:
								pillBadge(c, "未授权", p.amber, p.amberSoft)
							default:
								pillBadge(c, "按需授权", p.labelSec, p.controlFill)
							}
						})
						ui.Text(c, it.Summary).FontSize(11.5).TextColor(p.labelSec)
					})

					openBtnLabel := "打开系统设置"
					if isWindows() && it.ID == "admin_elevation" {
						openBtnLabel = "以管理员重启"
					} else if it.State == permissions.StateDenied {
						openBtnLabel = "前往系统设置"
					}
					openBtn := ui.ButtonBase(c.Key("perm-open-"+it.ID)).Label(openBtnLabel+" · "+it.Name).Height(30).Padding(0, 12).Radius(8).Gap(5).Center().Cursor(ui.CursorPointer)
					if it.State == permissions.StateDenied {
						openBtn.Background(p.accent).Children(func() {
							symbol(c, "gearshape", 11.5, p.accentText)
							label(c, openBtnLabel, 11.5, p.accentText).FontWeight(600)
						})
					} else {
						openBtn.Background(p.sidebarActive).Border(1, p.controlBorder).Children(func() {
							symbol(c, "arrow.up.right.square", 11.5, p.label)
							label(c, openBtnLabel, 11.5, p.label).FontWeight(560)
						})
					}
					openBtn.OnClick(func() {
						if err := permissions.OpenPrivacyPane(it.SettingsURL); err != nil {
							a.showToast("无法打开系统设置："+err.Error(), false, 3200*time.Millisecond)
							return
						}
						if isWindows() && it.ID == "admin_elevation" {
							a.showToast("已请求以管理员身份重新启动", true, 3200*time.Millisecond)
						} else {
							a.showToast("已打开系统设置，授权后重启应用生效", true, 3200*time.Millisecond)
						}
					})
				})

				if it.Guide != "" {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						symbol(c, "info.circle", 11, p.labelTert)
						ui.Text(c, it.Guide).FontSize(11).TextColor(p.labelTert).Grow(1).MinWidth(0)
					})
				}
			})
		}

		// Terminal sudo Touch ID quick control (macOS only)
		if isDarwin() {
			ui.Row(c).Padding(11, 14).Radius(11).Background(p.controlFill.Alpha(0.55)).Border(1, p.separator).Gap(10).AlignItems(ui.Center).Children(func() {
				symbol(c, "touchid", 16, p.accent)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						label(c, "终端 sudo Touch ID 授权", 12.5, p.label).FontWeight(600)
						if a.touchIDEnabled {
							pillBadge(c, "已启用", p.green, p.greenSoft)
						} else {
							pillBadge(c, "未启用", p.labelSec, p.controlFill)
						}
					})
					label(c, "在终端中执行提权命令时允许使用指纹认证（写入 /etc/pam.d/sudo_local）。", 11, p.labelSec)
				})
				tidText := "启用 Touch ID"
				if a.touchIDEnabled {
					tidText = "关闭 Touch ID"
				}
				tidBtn := ui.ButtonBase(c.Key("set-toggle-touchid")).Label(tidText).Height(28).Padding(0, 11).Radius(8).Center().Disabled(a.job != jobIdle).Cursor(ui.CursorPointer)
				tidBtn.Background(p.sidebarActive).Border(1, p.controlBorder).Children(func() {
					label(c, tidText, 11.5, p.label).FontWeight(560)
				}).OnClick(a.toggleTouchID)
			})
		}
	})
}

func (a *app) settingsThemeCard(c *ui.Context, p macPalette) {
	ui.Column(c).Padding(16, 18).Radius(14).Background(p.sidebarFill).Border(1, p.separator).Gap(16).Children(func() {
		// Header row
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(32, 32).Radius(9).Background(p.accentSoft).Center().Children(func() {
				symbol(c, "paintbrush.fill", 15, p.accent)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				label(c, "界面与主题外观", 14, p.label).FontWeight(630)
				label(c, "实时切换浅色/深色外观、主题强调色、画布氛围与列表密度，设置自动保存在本地。", 11.5, p.labelSec)
			})

			resetBtn := ui.ButtonBase(c.Key("theme-reset")).Label("恢复默认").Height(28).Padding(0, 11).Radius(8).Center().Cursor(ui.CursorPointer)
			resetBtn.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
				label(c, "恢复默认", 11.5, p.labelSec).FontWeight(560)
			}).OnClick(a.resetThemeSettings)
		})

		// 1. Appearance Mode (System / Light / Dark) with visual preview thumbnails
		ui.Column(c).Gap(8).Children(func() {
			label(c, "外观模式", 12.5, p.label).FontWeight(600)
			ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
				modes := []struct {
					mode settings.AppearanceMode
					name string
					desc string
				}{
					{settings.AppearanceSystem, "跟随系统", "随系统外观自动切换"},
					{settings.AppearanceLight, "浅色模式", "清透明亮液态玻璃"},
					{settings.AppearanceDark, "深色模式", "低眩光深邃暗夜"},
				}
				for _, m := range modes {
					cur := m
					active := a.prefs.Appearance == cur.mode
					card := ui.ButtonBase(c.Key("app-mode-"+string(cur.mode))).
						Label(cur.name).
						Grow(1).Basis(0).Padding(10).Radius(12).Cursor(ui.CursorPointer)
					bCol := p.separator
					bg := p.controlFill.Alpha(0.45)
					if active {
						bCol = p.accent
						bg = p.accentSoft
					} else if card.Hovered() {
						bg = p.sidebarHover
					}
					card.Background(card.AnimateColor("bg", bg, animColor)).Border(func() float32 {
						if active {
							return 1.5
						}
						return 1
					}(), bCol).Children(func() {
						ui.Column(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							// Mini window preview swatch
							a.appearancePreviewThumb(c, cur.mode, p)
							ui.Column(c).Gap(1.5).AlignItems(ui.Center).Children(func() {
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									label(c, cur.name, 12.5, p.label).FontWeight(600)
									if active {
										symbol(c, "checkmark.circle.fill", 12, p.accent)
									}
								})
								label(c, cur.desc, 10.5, p.labelTert)
							})
						})
					}).OnClick(func() {
						a.updateSettings(func(s *settings.Settings) {
							s.Appearance = cur.mode
						})
					})
				}
			})
		})

		ui.Box(c).Height(1).Background(p.separator)

		// 2. Accent Color Picker (8 macOS-native presets)
		ui.Column(c).Gap(9).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				label(c, "主题强调色", 12.5, p.label).FontWeight(600)
				ui.Spacer(c)
				label(c, accentSpecFor(a.prefs.Accent).name, 11.5, p.accent).FontWeight(580)
			})
			ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
				for _, sp := range accentSpecs {
					spec := sp
					active := a.prefs.Accent == spec.id
					swatchCol := spec.light
					if p.dark {
						swatchCol = spec.dark
					}
					btn := ui.ButtonBase(c.Key("accent-"+string(spec.id))).
						Label(spec.name).
						Padding(6, 10).Radius(10).Gap(7).Center().Cursor(ui.CursorPointer)
					bg := p.controlFill.Alpha(0.45)
					borderCol := p.separator
					if active {
						bg = swatchCol.Alpha(0.14)
						borderCol = swatchCol
					} else if btn.Hovered() {
						bg = p.sidebarHover
					}
					btn.Background(btn.AnimateColor("bg", bg, animColor)).Border(1, borderCol).Children(func() {
						ui.Box(c).Size(18, 18).Radius(9).Background(swatchCol).Center().Children(func() {
							if active {
								symbol(c, "checkmark", 9.5, ui.Hex("#FFFFFF"))
							}
						})
						label(c, spec.name, 11.5, p.label).FontWeight(func() int {
							if active {
								return 620
							}
							return 520
						}())
					}).OnClick(func() {
						a.updateSettings(func(s *settings.Settings) {
							s.Accent = spec.id
						})
					})
				}
			})
		})

		ui.Box(c).Height(1).Background(p.separator)

		// 3. Canvas Atmosphere & List Density (2-column compact row)
		ui.Row(c).Gap(14).AlignItems(ui.Stretch).Children(func() {
			// Canvas Surface Style
			ui.Column(c).Grow(1).Basis(0).Gap(8).Children(func() {
				label(c, "画布氛围", 12.5, p.label).FontWeight(600)
				ui.Row(c).Gap(6).Children(func() {
					for _, opt := range []struct {
						val  settings.SurfaceStyle
						name string
						icon string
					}{
						{settings.SurfaceTahoe, "液态光晕", "sparkles"},
						{settings.SurfaceMinimal, "纯净留白", "rectangle"},
					} {
						cur := opt
						active := a.prefs.Surface == cur.val
						b := ui.ButtonBase(c.Key("surface-"+string(cur.val))).
							Label(cur.name).Grow(1).Basis(0).Height(32).Radius(9).Gap(5).Center().Cursor(ui.CursorPointer)
						bg, fg := p.controlFill, p.labelSec
						if active {
							bg, fg = p.accent, p.accentText
						}
						b.Background(b.AnimateColor("bg", bg, animColor)).Children(func() {
							symbol(c, cur.icon, 11.5, fg)
							label(c, cur.name, 11.5, fg).FontWeight(580)
						}).OnClick(func() {
							a.updateSettings(func(s *settings.Settings) {
								s.Surface = cur.val
							})
						})
					}
				})
				label(c, "关闭顶部氛围光晕可获得更纯粹的极简留白界面。", 10.5, p.labelTert)
			})

			// List Density
			ui.Column(c).Grow(1).Basis(0).Gap(8).Children(func() {
				label(c, "列表密度", 12.5, p.label).FontWeight(600)
				ui.Row(c).Gap(6).Children(func() {
					for _, opt := range []struct {
						val  settings.DensityMode
						name string
						icon string
					}{
						{settings.DensityComfortable, "标准舒适", "list.bullet"},
						{settings.DensityCompact, "紧凑高效", "line.3.horizontal"},
					} {
						cur := opt
						active := a.prefs.Density == cur.val
						b := ui.ButtonBase(c.Key("density-"+string(cur.val))).
							Label(cur.name).Grow(1).Basis(0).Height(32).Radius(9).Gap(5).Center().Cursor(ui.CursorPointer)
						bg, fg := p.controlFill, p.labelSec
						if active {
							bg, fg = p.accent, p.accentText
						}
						b.Background(b.AnimateColor("bg", bg, animColor)).Children(func() {
							symbol(c, cur.icon, 11.5, fg)
							label(c, cur.name, 11.5, fg).FontWeight(580)
						}).OnClick(func() {
							a.updateSettings(func(s *settings.Settings) {
								s.Density = cur.val
							})
						})
					}
				})
				label(c, "紧凑模式可减小深度清理列表行高，一屏浏览更多条目。", 10.5, p.labelTert)
			})
		})

		// Footer config path hint
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			symbol(c, "doc.text", 11, p.labelTert)
			ui.Text(c, "主题配置文件："+a.shortPath(settings.Path(a.home))).Font(monoFontName()).FontSize(10.5).TextColor(p.labelTert).SingleLine().TruncateMiddle()
		})
	})
}

func (a *app) appearancePreviewThumb(c *ui.Context, mode settings.AppearanceMode, p macPalette) {
	lightBg := ui.Hex("#F3F5F9")
	lightBar := ui.Hex("#FFFFFF")
	darkBg := ui.Hex("#18191D")
	darkBar := ui.Hex("#272A33")

	ui.Row(c).FillWidth().Height(52).Radius(8).Clip().Border(1, p.separator).Children(func() {
		switch mode {
		case settings.AppearanceLight:
			ui.Row(c).Fill().Background(lightBg).Padding(6).Gap(5).Children(func() {
				ui.Box(c).Width(24).FillHeight().Radius(4).Background(lightBar).Border(1, ui.RGBA(15, 23, 42, 0.08))
				ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
					ui.Box(c).Height(8).WidthPercent(62).Radius(3).Background(p.accent.Alpha(0.85))
					ui.Box(c).Height(6).FillWidth().Radius(2.5).Background(ui.RGBA(15, 23, 42, 0.12))
					ui.Box(c).Height(6).WidthPercent(78).Radius(2.5).Background(ui.RGBA(15, 23, 42, 0.08))
				})
			})
		case settings.AppearanceDark:
			ui.Row(c).Fill().Background(darkBg).Padding(6).Gap(5).Children(func() {
				ui.Box(c).Width(24).FillHeight().Radius(4).Background(darkBar).Border(1, ui.RGBA(255, 255, 255, 0.10))
				ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
					ui.Box(c).Height(8).WidthPercent(62).Radius(3).Background(p.accent.Alpha(0.9))
					ui.Box(c).Height(6).FillWidth().Radius(2.5).Background(ui.RGBA(255, 255, 255, 0.16))
					ui.Box(c).Height(6).WidthPercent(78).Radius(2.5).Background(ui.RGBA(255, 255, 255, 0.09))
				})
			})
		default:
			// Split Light / Dark preview for System
			ui.Row(c).Grow(1).Basis(0).FillHeight().Background(lightBg).Padding(6, 3, 6, 6).Gap(4).Children(func() {
				ui.Box(c).Width(18).FillHeight().Radius(3).Background(lightBar).Border(1, ui.RGBA(15, 23, 42, 0.08))
				ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
					ui.Box(c).Height(7).FillWidth().Radius(2.5).Background(p.accent.Alpha(0.85))
					ui.Box(c).Height(5).FillWidth().Radius(2).Background(ui.RGBA(15, 23, 42, 0.12))
				})
			})
			ui.Row(c).Grow(1).Basis(0).FillHeight().Background(darkBg).Padding(6, 6, 6, 4).Gap(4).Children(func() {
				ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
					ui.Box(c).Height(7).FillWidth().Radius(2.5).Background(p.accent.Alpha(0.9))
					ui.Box(c).Height(5).FillWidth().Radius(2).Background(ui.RGBA(255, 255, 255, 0.16))
					ui.Box(c).Height(5).WidthPercent(70).Radius(2).Background(ui.RGBA(255, 255, 255, 0.09))
				})
			})
		}
	})
}
