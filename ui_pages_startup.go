package main

import (
	"clearspace/internal/startup"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// --- Startup Items & Background Services Manager (Aligned with Mole for Mac) ---

func (a *app) startupWorkspace(c *ui.Context, p macPalette) {
	if !a.startupScanned {
		desc := "集中审计 macOS 登录项、用户/系统 LaunchAgents、LaunchDaemons 与系统托管后台项；自动标记目标程序已缺失的残留启动项，支持一键开关与安全移入废纸篓。"
		if isWindows() {
			desc = "集中审计 Windows 注册表自启动项（HKCU / HKLM）与启动文件夹快捷方式，自动标记缺失程序残留并支持一键开关或移除。"
		}
		emptyPane(c, "power", "开机启动与后台项管理", desc, p, func() {
			glassPillButton(c, "empty-startup-scan", "扫描启动项", "viewfinder", true, a.job != jobIdle, p, a.scanStartup)
		})
		return
	}

	total, enabled, running, missing := a.startupStats()
	visible := a.visibleStartupItems()

	// Per-category counts for filter pills
	kindCounts := map[startup.Kind]int{}
	for _, it := range a.startupItems {
		kindCounts[it.Kind]++
	}

	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Height(58).Shrink(0)

		// Top summary card + System Settings shortcut
		ui.Row(c).Padding(0, 20, 10, 20).Children(func() {
			ui.Row(c).FillWidth().Padding(11, 16).Radius(12).Background(p.sidebarFill).Border(1, p.separator).Gap(18).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(1).Children(func() {
					label(c, "启动项总数", 10.5, p.labelSec)
					rollingNum(c, "st-total", fmt.Sprintf("%d 项", total), 15, p.label).FontWeight(640)
				})
				ui.Box(c).Width(1).Height(24).Background(p.separator)
				ui.Column(c).Gap(1).Children(func() {
					label(c, "已启用", 10.5, p.labelSec)
					rollingNum(c, "st-enabled", fmt.Sprintf("%d 项", enabled), 15, p.accent).FontWeight(640)
				})
				ui.Box(c).Width(1).Height(24).Background(p.separator)
				ui.Column(c).Gap(1).Children(func() {
					label(c, "运行中", 10.5, p.labelSec)
					rollingNum(c, "st-running", fmt.Sprintf("%d 项", running), 15, p.green).FontWeight(640)
				})
				if missing > 0 {
					ui.Box(c).Width(1).Height(24).Background(p.separator)
					missBtn := ui.ButtonBase(c.Key("st-stat-missing")).Label("筛选失效启动项").Padding(2, 6).Radius(7).Cursor(ui.CursorPointer)
					if a.startupOnlyBroken {
						missBtn.Background(p.amberSoft)
					}
					missBtn.Children(func() {
						ui.Column(c).Gap(1).AlignItems(ui.Start).Children(func() {
							label(c, "目标缺失", 10.5, p.amber)
							rollingNum(c, "st-missing", fmt.Sprintf("%d 项残留", missing), 15, p.red).FontWeight(650)
						})
					}).OnClick(func() {
						a.startupOnlyBroken = !a.startupOnlyBroken
						if a.startupOnlyBroken {
							a.startupFilterKind = startup.KindAll
						}
					})
				}

				ui.Spacer(c)

				sysLabel := "系统登录项设置"
				if isWindows() {
					sysLabel = "Windows 启动设置"
				}
				sysBtn := ui.ButtonBase(c.Key("st-open-sys")).Label(sysLabel).Height(30).Padding(0, 12).Radius(8).Gap(6).Center().Cursor(ui.CursorPointer)
				sysBtn.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
					symbol(c, "gearshape", 12, p.label)
					label(c, sysLabel, 11.5, p.label).FontWeight(560)
				}).OnClick(func() {
					if err := startup.OpenSystemSettings(); err != nil {
						a.showToast("无法打开系统登录项设置："+err.Error(), false, 3200*time.Millisecond)
						return
					}
					if isWindows() {
						a.showToast("已打开 Windows 启动应用设置", true, 2400*time.Millisecond)
					} else {
						a.showToast("已打开系统设置 › 通用 › 登录项与扩展", true, 2600*time.Millisecond)
					}
				})
			})
		})

		// Category filter strip
		ui.Row(c).Padding(0, 20, 8, 20).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			addPill := func(key, text string, active, warn bool, fn func()) {
				b := ui.ButtonBase(c.Key(key)).Label(text).Height(27).Padding(0, 11).Radius(13.5).Center().Cursor(ui.CursorPointer)
				bg := p.controlFill
				fg := p.labelSec
				if active {
					bg = p.accent
					fg = p.accentText
					if warn {
						bg = p.amber
					}
				} else if warn {
					bg = p.amberSoft
					fg = p.amber
				} else if b.Hovered() {
					bg = p.sidebarActive
					fg = p.label
				}
				b.Background(b.AnimateColor("bg", bg, animColor)).Children(func() {
					label(c, text, 11.5, fg).FontWeight(560)
				}).OnClick(fn)
			}

			addPill("stf-all", fmt.Sprintf("全部 (%d)", total), !a.startupOnlyBroken && a.startupFilterKind == startup.KindAll, false, func() {
				a.startupOnlyBroken = false
				a.startupFilterKind = startup.KindAll
			})
			if missing > 0 {
				addPill("stf-missing", fmt.Sprintf("缺失残留 (%d)", missing), a.startupOnlyBroken, true, func() {
					a.startupOnlyBroken = true
					a.startupFilterKind = startup.KindAll
				})
			}

			order := []startup.Kind{
				startup.KindLoginItem,
				startup.KindUserAgent,
				startup.KindSystemAgent,
				startup.KindSystemDaemon,
				startup.KindAppHelper,
			}
			for _, k := range order {
				cnt := kindCounts[k]
				if cnt == 0 {
					continue
				}
				kind := k
				addPill(fmt.Sprintf("stf-k-%d", kind), fmt.Sprintf("%s (%d)", kind.Label(), cnt), !a.startupOnlyBroken && a.startupFilterKind == kind, false, func() {
					a.startupOnlyBroken = false
					a.startupFilterKind = kind
				})
			}

			ui.Spacer(c)
			safetyNote := "不修改 /System/Library · 移除前自动停止后台服务"
			if isWindows() {
				safetyNote = "仅管理用户与第三方自启动项"
			}
			label(c, safetyNote, 10.5, p.labelTert)
		})

		if len(visible) == 0 {
			emptyMsg := "当前筛选条件下没有匹配的启动项。"
			if total == 0 {
				emptyMsg = "未发现第三方开机启动项或后台代理。"
			}
			emptyPane(c, "checkmark.circle", "没有匹配的启动项", emptyMsg, p, nil)
			return
		}

		// Virtualized Startup Items List
		ui.List(c.Key("startup-list"), &a.startupList, len(visible), func(i int) {
			it := a.startupItems[visible[i]]
			ui.Box(c.Key("stw-"+it.ID)).Padding(2, 16).Children(func() {
				row := ui.Row(c.Key("str-"+it.ID)).
					Height(68).Padding(0, 14).Radius(11).Gap(12).
					AlignItems(ui.Center).Border(1, p.separator)
				bg := p.sidebarFill
				if it.MissingProgram {
					bg = p.amberSoft.Alpha(0.45)
				} else if row.Hovered() {
					bg = p.rowHover
				}
				row.Background(bg).Children(func() {
					// Left icon: real macOS App icon when resolved, or semantic service icon fallback
					bmp := a.startupIconFor(it)
					iconBox := ui.Box(c).Size(36, 36).Shrink(0).Center()
					if bmp != nil {
						if it.OwnerPath != "" {
							iconBox.Tooltip("所属应用：" + it.Name + "\n" + a.shortPath(it.OwnerPath))
						}
						iconBox.Children(func() {
							img := ui.Image(c, bmp).Size(34, 34).Radius(8)
							if !it.Enabled && !it.MissingProgram {
								img.Opacity(0.48)
							}
							if it.MissingProgram {
								ui.Box(c).Absolute().Right(0).Bottom(0).Size(11, 11).Radius(5.5).Background(p.red).Border(1.5, p.sidebarFill)
							} else if it.Running {
								ui.Box(c).Absolute().Right(0).Bottom(0).Size(10, 10).Radius(5).Background(p.green).Border(1.5, p.sidebarFill)
							}
						})
					} else {
						ico := startupFallbackSymbol(it)
						icoFg := p.labelTert
						icoBg := p.controlFill
						if it.MissingProgram {
							ico = "exclamationmark.triangle.fill"
							icoFg = p.red
							icoBg = p.redSoft
						} else if it.Running {
							icoFg = p.green
							icoBg = p.greenSoft
						} else if it.Enabled {
							icoFg = p.accent
							icoBg = p.accentSoft
						}
						iconBox.Radius(10).Background(icoBg).Children(func() {
							symbol(c, ico, 15.5, icoFg)
						})
					}

					// Center metadata
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							label(c, it.Name, 13, p.label).FontWeight(610)
							if it.Owner != "" && !strings.EqualFold(it.Owner, it.Name) {
								pillBadge(c, "所属 · "+it.Owner, p.accent, p.accentSoft)
							}
							pillBadge(c, it.Kind.Label(), p.labelSec, p.controlFill)
							if it.Trigger != "" {
								pillBadge(c, it.Trigger, p.labelSec, p.controlFill)
							}
							if it.MissingProgram {
								pillBadge(c, "目标程序已缺失", p.red, p.redSoft)
							} else if it.Running {
								runTxt := "运行中"
								if it.PID > 0 {
									runTxt = fmt.Sprintf("运行中 · PID %d", it.PID)
								}
								pillBadge(c, runTxt, p.green, p.greenSoft)
							} else if !it.Enabled {
								pillBadge(c, "已禁用", p.labelTert, p.controlFill)
							}
							if it.NeedsAdmin {
								pillBadge(c, "需管理员", p.amber, p.amberSoft)
							}
						})

						sub := it.Label
						if it.Program != "" && it.Program != it.Label {
							if it.Label != "" && !strings.EqualFold(it.Label, it.Name) {
								sub = it.Label + "  ·  " + a.shortPath(it.Program)
							} else {
								sub = a.shortPath(it.Program)
							}
						} else if it.Path != "" && it.Path != it.Label {
							if it.Label != "" && !strings.EqualFold(it.Label, it.Name) {
								sub = it.Label + "  ·  " + a.shortPath(it.Path)
							} else {
								sub = a.shortPath(it.Path)
							}
						}
						tip := it.Path
						if it.OwnerPath != "" {
							tip = "所属应用：" + it.OwnerPath + "\n程序：" + it.Program + "\n配置：" + it.Path
						} else if it.Program != "" {
							tip = "程序：" + it.Program + "\n配置：" + it.Path
						}
						ui.Text(c, sub).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle().Tooltip(tip)
					})

					// Right actions
					ui.Row(c).Gap(8).Shrink(0).AlignItems(ui.Center).Children(func() {
						if it.CanToggle {
							on := it.Enabled
							targetItem := it
							ui.Switch(c.Key("st-sw-"+it.ID), &on).
								Disabled(a.job != jobIdle).
								Tooltip(func() string {
									if targetItem.Enabled {
										return "禁用此启动项"
									}
									return "启用此启动项"
								}()).
								OnChange(func() {
									a.toggleStartupItem(targetItem, on)
								})
						} else if it.ManagedBySystem {
							cfgBtn := ui.ButtonBase(c.Key("st-sys-"+it.ID)).
								Label("在系统设置中管理 " + it.Name).
								Height(28).Padding(0, 10).Radius(7).Gap(4).Center().Cursor(ui.CursorPointer)
							cfgBtn.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
								symbol(c, "gearshape", 11, p.accent)
								label(c, "系统设置", 11, p.accent).FontWeight(560)
							}).OnClick(func() {
								if err := startup.OpenSystemSettings(); err != nil {
									a.showToast("无法打开系统设置："+err.Error(), false, 3000*time.Millisecond)
								}
							})
						}

						revealPath := it.Path
						if revealPath == "" || strings.HasPrefix(revealPath, "HKCU\\") || strings.HasPrefix(revealPath, "HKLM\\") {
							revealPath = it.Program
						}
						if revealPath != "" && !strings.HasPrefix(revealPath, "HKCU\\") && !strings.HasPrefix(revealPath, "HKLM\\") && pathExists(revealPath) {
							rp := revealPath
							fb := ui.ButtonBase(c.Key("st-rev-"+it.ID)).
								Label("显示 " + it.Name).
								Size(28, 28).Radius(7).Center().
								Tooltip("在" + fileManagerName() + "中显示").Cursor(ui.CursorPointer)
							fb.Background(func() ui.Color {
								if fb.Hovered() {
									return p.controlFill
								}
								return ui.Transparent
							}()).Children(func() {
								symbol(c, "arrow.up.right.square", 13, p.labelSec)
							}).OnClick(func() {
								mygo.Shell.ShowItemInFolder(rp)
							})
						}

						if it.CanRemove {
							targetItem := it
							del := ui.ButtonBase(c.Key("st-del-"+it.ID)).
								Label("移除 " + it.Name).
								Size(28, 28).Radius(7).Center().
								Disabled(a.job != jobIdle).
								Tooltip(func() string {
									if targetItem.Kind == startup.KindLoginItem {
										return "从登录项中移除"
									}
									return "停止服务并移入" + trashName()
								}()).Cursor(ui.CursorPointer)
							del.Background(func() ui.Color {
								if del.Hovered() {
									return p.redSoft
								}
								return ui.Transparent
							}()).Children(func() {
								symbol(c, "trash", 12.5, p.red)
							}).OnClick(func() {
								cp := targetItem
								a.startupRemoveItem = &cp
								a.confirmPerm = false
								a.confirmKind = confirmStartupRemove
							})
						}
					})
				})
			})
		}).Grow(1).Padding(2, 0, 28, 0)
	})
}

func (a *app) visibleStartupItems() []int {
	q := strings.ToLower(strings.TrimSpace(a.filterQuery))
	var out []int
	for i, it := range a.startupItems {
		if a.startupOnlyBroken && !it.MissingProgram {
			continue
		}
		if a.startupFilterKind != startup.KindAll && it.Kind != a.startupFilterKind {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(it.Name), q) &&
				!strings.Contains(strings.ToLower(it.Label), q) &&
				!strings.Contains(strings.ToLower(it.Owner), q) &&
				!strings.Contains(strings.ToLower(it.Program), q) &&
				!strings.Contains(strings.ToLower(it.Path), q) {
				continue
			}
		}
		out = append(out, i)
	}
	return out
}

func startupFallbackSymbol(it startup.Item) string {
	prog := strings.ToLower(it.Program)
	lbl := strings.ToLower(it.Label)
	if strings.HasPrefix(lbl, "homebrew.") ||
		strings.Contains(prog, "/homebrew/") ||
		strings.HasPrefix(prog, "/usr/local/bin/") ||
		strings.HasPrefix(prog, "/usr/local/opt/") ||
		strings.HasPrefix(prog, "/opt/") {
		return "terminal"
	}
	switch it.Kind {
	case startup.KindSystemDaemon:
		return "bolt.shield"
	case startup.KindLoginItem, startup.KindAppHelper:
		return "app.dashed"
	default:
		return "gearshape"
	}
}
