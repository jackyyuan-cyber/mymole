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
	ui.Scroll(c.Key("settings-scroll")).TrackScroll(&a.settingsScroll).Fill().Padding(contentTop, 22, 48, 22).ScrollbarInsets(contentTop-6, 0, 12, 0).Children(func() {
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
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					titleLabel(c, "软件更新", 15.5, p.label)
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

			chkBtn := ui.ButtonBase(c.Key("upd-check")).Label("检查更新").Height(30).Padding(0, 14).Radius(15).Gap(6).Center().Cursor(ui.CursorPointer)
			chkBtn.Background(p.cta).Children(func() {
				symbol(c, "arrow.clockwise", 11.5, p.ctaText)
				label(c, "检查更新", 12, p.ctaText).FontWeight(600)
			}).OnClick(a.checkAppUpdates)
		})

		// Preferences toggles
		ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Grow(1).Basis(0).Padding(10, 12).Radius(10).Background(p.controlFill.Alpha(0.6)).Gap(10).AlignItems(ui.Center).Children(func() {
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

			ui.Row(c).Grow(1).Basis(0).Padding(10, 12).Radius(10).Background(p.controlFill.Alpha(0.6)).Gap(10).AlignItems(ui.Center).Children(func() {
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
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					titleLabel(c, "系统访问权限管理", 15.5, p.label)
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
				locBtn := ui.ButtonBase(c.Key("perm-locate-app")).Label("定位应用").Height(28).Padding(0, 11).Radius(14).Gap(5).Center().Cursor(ui.CursorPointer)
				locBtn.Background(p.controlFill).Children(func() {
					symbol(c, "folder", 11.5, p.label)
					label(c, "定位应用", 11.5, p.label).FontWeight(560)
				}).OnClick(func() {
					mygo.Shell.ShowItemInFolder(a.appBundlePath)
				})
			}

			refBtn := ui.ButtonBase(c.Key("perm-recheck")).Label("重新检测").Height(28).Padding(0, 11).Radius(14).Gap(5).Center().Cursor(ui.CursorPointer)
			refBtn.Background(p.controlFill).Children(func() {
				symbol(c, "arrow.clockwise", 11.5, p.label)
				label(c, "重新检测", 11.5, p.label).FontWeight(560)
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
			rowBg := p.controlFill.Alpha(0.6)
			if it.State == permissions.StateDenied {
				rowBg = p.amberSoft.Alpha(0.65)
			}
			ui.Column(c.Key("perm-item-"+it.ID)).Padding(12, 14).Radius(11).Background(rowBg).Gap(6).Children(func() {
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
					openBtn := ui.ButtonBase(c.Key("perm-open-"+it.ID)).Label(openBtnLabel+" · "+it.Name).Height(30).Padding(0, 12).Radius(15).Gap(5).Center().Cursor(ui.CursorPointer)
					if it.State == permissions.StateDenied {
						openBtn.Background(p.cta).Children(func() {
							symbol(c, "gearshape", 11.5, p.ctaText)
							label(c, openBtnLabel, 11.5, p.ctaText).FontWeight(600)
						})
					} else {
						openBtn.Background(p.controlFill).Children(func() {
							symbol(c, "arrow.up.right.square", 11.5, p.label)
							label(c, openBtnLabel, 11.5, p.label).FontWeight(560)
						})
					}
					openBtn.OnClick(func() {
						if err := permissions.OpenPrivacyPane(it.SettingsURL); err != nil {
							a.showError("无法打开系统设置："+err.Error(), 3200*time.Millisecond)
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
			ui.Row(c).Padding(11, 14).Radius(11).Background(p.controlFill.Alpha(0.6)).Gap(10).AlignItems(ui.Center).Children(func() {
				symbol(c, "touchid", 16, p.labelSec)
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
				tidBtn := ui.ButtonBase(c.Key("set-toggle-touchid")).Label(tidText).Height(28).Padding(0, 11).Radius(14).Center().Disabled(a.job != jobIdle).Cursor(ui.CursorPointer)
				tidBtn.Background(p.controlFill).Children(func() {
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
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				titleLabel(c, "界面与主题外观", 15.5, p.label)
				label(c, "浅色或深色、一种强调色、分区底色与列表密度，设置自动保存在本地。", 11.5, p.labelSec)
			})

			resetBtn := ui.ButtonBase(c.Key("theme-reset")).Label("恢复默认").Height(28).Padding(0, 11).Radius(14).Center().Cursor(ui.CursorPointer)
			resetBtn.Background(p.controlFill).Children(func() {
				label(c, "恢复默认", 11.5, p.label).FontWeight(560)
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
					{settings.AppearanceLight, "浅色模式", "始终使用浅色"},
					{settings.AppearanceDark, "深色模式", "始终使用深色"},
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
						bCol = p.label
						bg = p.controlFill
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
										symbol(c, "checkmark.circle.fill", 12, p.label)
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
				label(c, "强调色", 12.5, p.label).FontWeight(600)
				ui.Spacer(c)
				monoLabel(c, accentSpecFor(a.prefs.Accent).name, 11, p.labelTert)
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
						Padding(6, 12, 6, 8).Radius(17).Gap(7).Center().Cursor(ui.CursorPointer)
					bg := ui.Transparent
					borderCol := ui.Transparent
					if active {
						bg = p.controlFill
						borderCol = p.label
					} else if btn.Hovered() {
						bg = p.sidebarHover
					}
					btn.Background(btn.AnimateColor("bg", bg, animColor)).Border(1.5, borderCol).Children(func() {
						ui.Box(c).Size(18, 18).Radius(9).Background(swatchCol).Center().Children(func() {
							if active {
								symbol(c, "checkmark", 9.5, p.accentText)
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
						{settings.SurfaceTahoe, "分区底色", "circle.lefthalf.filled"},
						{settings.SurfaceMinimal, "统一底色", "rectangle"},
					} {
						cur := opt
						active := a.prefs.Surface == cur.val
						b := ui.ButtonBase(c.Key("surface-"+string(cur.val))).
							Label(cur.name).Grow(1).Basis(0).Height(32).Radius(9).Gap(5).Center().Cursor(ui.CursorPointer)
						bg, fg := p.controlFill, p.labelSec
						if active {
							bg, fg = p.cta, p.ctaText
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
				label(c, "分区底色让清理、应用、优化、分析、状态各有一种底色；统一底色则全部使用同一种中性色。", 10.5, p.labelTert)

				// What moves on the ground, if anything.
				label(c, "底色动态", 12.5, p.label).FontWeight(600).Margin(6, 0, 0, 0)
				grounds := []struct {
					val  settings.GroundMotion
					name string
				}{
					{settings.GroundFlow, "流彩"},
					{settings.GroundAurora, "极光"},
					{settings.GroundWaves, "水波"},
					{settings.GroundBokeh, "浮光"},
					{settings.GroundGrid, "点阵"},
					{settings.GroundStill, "纯色"},
				}
				for row := 0; row < len(grounds); row += 3 {
					ui.Row(c).Gap(6).Children(func() {
						for _, opt := range grounds[row : row+3] {
							cur := opt
							active := a.prefs.Ground == cur.val
							b := ui.ButtonBase(c.Key("ground-"+string(cur.val))).
								Label(cur.name+"底色").Grow(1).Basis(0).Height(32).Radius(9).Center().Cursor(ui.CursorPointer)
							bg, fg := p.controlFill, p.labelSec
							if active {
								bg, fg = p.cta, p.ctaText
							}
							b.Background(b.AnimateColor("bg", bg, animColor)).Children(func() {
								label(c, cur.name, 11.5, fg).FontWeight(580)
							}).OnClick(func() {
								a.updateSettings(func(s *settings.Settings) {
									s.Ground = cur.val
								})
							})
						}
					})
				}
				label(c, "流彩是几片浅色缓慢游移，极光是顶部摇曳的光带，水波在底部起伏，浮光是上升的光斑，点阵是随波明暗的圆点；纯色则保持静止。", 10.5, p.labelTert)

				// How the dots move, once the ground is a field of them.
				if a.prefs.Ground == settings.GroundGrid {
					label(c, "点阵样式", 12.5, p.label).FontWeight(600).Margin(6, 0, 0, 0)
					dots := []struct {
						val  settings.DotStyle
						name string
					}{
						{settings.DotsSwell, "涌浪"},
						{settings.DotsRipple, "涟漪"},
						{settings.DotsMesh, "起伏"},
						{settings.DotsTwinkle, "星点"},
						{settings.DotsRain, "雨落"},
						{settings.DotsPointer, "追光"},
					}
					for row := 0; row < len(dots); row += 3 {
						ui.Row(c).Gap(6).Children(func() {
							for _, opt := range dots[row : row+3] {
								cur := opt
								active := a.prefs.Dots == cur.val
								b := ui.ButtonBase(c.Key("dots-"+string(cur.val))).
									Label(cur.name+"点阵").Grow(1).Basis(0).Height(32).Radius(9).Center().Cursor(ui.CursorPointer)
								bg, fg := p.controlFill, p.labelSec
								if active {
									bg, fg = p.cta, p.ctaText
								}
								b.Background(b.AnimateColor("bg", bg, animColor)).Children(func() {
									label(c, cur.name, 11.5, fg).FontWeight(580)
								}).OnClick(func() {
									a.updateSettings(func(s *settings.Settings) {
										s.Dots = cur.val
									})
								})
							}
						})
					}
					label(c, "涌浪是几道慢波穿过点阵，涟漪从中间一圈圈荡开，起伏让整片点阵像布面一样翻滚，星点逐个点亮，雨落沿列下坠，追光让指针附近的圆点亮起。", 10.5, p.labelTert)
				}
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
							bg, fg = p.cta, p.ctaText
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

// appearancePreviewThumb draws the shell in miniature in each mode's own palette:
// the capsule, the ring and the pill. "Follow system" is split down the middle.
func (a *app) appearancePreviewThumb(c *ui.Context, mode settings.AppearanceMode, p macPalette) {
	light, dark := paletteFor(false, a.prefs.Accent), paletteFor(true, a.prefs.Accent)
	draw := func(pt *ui.Painter, r ui.Rect, q macPalette) {
		cx := r.X + r.W/2
		pt.Fill(r, q.canvas, 0)
		pt.Fill(ui.Rect{X: cx - 18, Y: r.Y + 6, W: 36, H: 5}, q.label.Alpha(0.14), 2.5)
		cy := r.Y + 28
		circle := func() *ui.Path { return (&ui.Path{}).Circle(cx, cy, 9) }
		pt.StrokePath(circle(), 2, q.label.Alpha(0.16))
		pt.Transform(ui.Rotation(-90), cx, cy, func() {
			pt.StrokePath(circle().Trim(0, 0.34).Cap(ui.ButtCap), 2, q.accent)
		})
		pt.Fill(ui.Rect{X: cx - 11, Y: r.Y + 45, W: 22, H: 5}, q.cta, 2.5)
	}
	ui.Box(c).FillWidth().Height(56).Radius(8).Clip().Border(1, p.separator).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			switch mode {
			case settings.AppearanceLight:
				draw(pt, r, light)
			case settings.AppearanceDark:
				draw(pt, r, dark)
			default:
				half := r.W / 2
				pt.Clip(ui.Rect{X: r.X, Y: r.Y, W: half, H: r.H}, 0, func() { draw(pt, r, light) })
				pt.Clip(ui.Rect{X: r.X + half, Y: r.Y, W: r.W - half, H: r.H}, 0, func() { draw(pt, r, dark) })
			}
		})
}
