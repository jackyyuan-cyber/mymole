package main

import (
	"clearspace/internal/cleaner"
	"clearspace/internal/history"
	"clearspace/internal/optimizer"
	"clearspace/internal/units"
	"clearspace/internal/whitelist"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// --- 8. Rules & Visual Whitelist Editor (~/.config/mole/whitelist & purge_paths) ---

func (a *app) rulesWorkspace(c *ui.Context, p macPalette) {
	ui.Scroll(c.Key("rules")).Fill().Padding(62, 22, 48, 22).ScrollbarInsets(58, 0, 12, 0).Children(func() {
		ui.Column(c).Gap(16).Children(func() {
			// 1. Clean Scope & Retention Settings Card
			ui.Column(c).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					symbol(c, "slider.horizontal.3", 15, p.accent)
					label(c, "深度清理策略", 13.5, p.label).FontWeight(620)
					ui.Spacer(c)
					openBtn := ui.ButtonBase(c.Key("open-mole-dir")).Label("打开 ~/.config/mole").Height(26).Padding(0, 10).Radius(7).Center().Cursor(ui.CursorPointer)
					openBtn.Background(p.controlFill).Children(func() {
						label(c, "打开配置目录", 11.5, p.accent).FontWeight(560)
					}).OnClick(func() {
						dir := whitelist.ConfigDir(a.home)
						_ = os.MkdirAll(dir, 0700)
						mygo.Shell.OpenPath(dir)
					})
				})

				// Retention days pills
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					label(c, "文件保留期：", 12, p.labelSec)
					for _, opt := range []struct {
						days int
						name string
					}{{0, "立即清理 (0天)"}, {3, "3 天"}, {7, "7 天（默认）"}, {30, "30 天"}} {
						active := a.retentionDays == opt.days
						b := ui.ButtonBase(c.Key(fmt.Sprintf("ret-%d", opt.days))).Label(opt.name).Height(26).Padding(0, 10).Radius(13).Center().Cursor(ui.CursorPointer)
						bg := p.controlFill
						fg := p.labelSec
						if active {
							bg = p.accent
							fg = p.accentText
						}
						b.Background(bg).Children(func() {
							label(c, opt.name, 11.5, fg).FontWeight(560)
						}).OnClick(func() { a.retentionDays = opt.days })
					}
				})

				// Scope toggles
				ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
					sys := a.includeSystemClean
					ui.Checkbox(c.Key("opt-inc-sys"), &sys, "包含系统级缓存与本地快照（需提权）").
						OnChange(func() { a.includeSystemClean = sys })
					orph := a.includeOrphansClean
					ui.Checkbox(c.Key("opt-inc-orph"), &orph, "包含已卸载应用残留").
						OnChange(func() { a.includeOrphansClean = orph })
					tr := a.includeTrashClean
					trashChkLabel := "包含废纸篓与 .DS_Store"
					if isWindows() {
						trashChkLabel = "包含系统回收站与 Thumbs.db"
					}
					ui.Checkbox(c.Key("opt-inc-trash"), &tr, trashChkLabel).
						OnChange(func() { a.includeTrashClean = tr })
				})
			})

			// 1b. Terminal sudo Touch ID Toggle (macOS only)
			if isDarwin() {
				ui.Row(c).Padding(13, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(12).AlignItems(ui.Center).Children(func() {
					symbol(c, "touchid", 18, p.accent)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							label(c, "终端 sudo Touch ID 认证（mo touchid）", 13, p.label).FontWeight(620)
							if a.touchIDEnabled {
								pillBadge(c, "已启用", p.green, p.greenSoft)
							} else {
								pillBadge(c, "未启用", p.labelSec, p.controlFill)
							}
						})
						label(c, "通过 /etc/pam.d/sudo_local 配置指纹授权 sudo（系统更新不丢失，修改需管理员确认）。", 11.5, p.labelSec)
					})
					tidLabel := "启用 Touch ID"
					if a.touchIDEnabled {
						tidLabel = "关闭 Touch ID"
					}
					tidBtn := ui.ButtonBase(c.Key("toggle-touchid")).Label(tidLabel).Height(30).Padding(0, 12).Radius(8).Center().Disabled(a.job != jobIdle).Cursor(ui.CursorPointer)
					tidBtn.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
						label(c, tidLabel, 11.5, p.label).FontWeight(560)
					}).OnClick(a.toggleTouchID)
				})
			}

			// 2. Visual Mole Whitelist Editor (~/.config/mole/whitelist)
			ui.Column(c).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					symbol(c, "checkmark.shield.fill", 15, p.accent)
					label(c, "Mole 保护白名单（~/.config/mole/whitelist）", 13.5, p.label).FontWeight(620)
				})
				label(c, "与 Mole CLI 完全实时互通：勾选下方预设或手动添加路径/通配符后立即生效，所有清理模块都会跳过受保护路径。", 11.5, p.labelSec)

				// Built-in quick presets
				ui.Column(c).Gap(4).Children(func() {
					for _, pr := range whitelist.BuiltinPresets {
						checked := a.whitelistSet != nil && a.whitelistSet.HasEntry(pr.Entry)
						ui.Row(c.Key("wlp-"+pr.ID)).Padding(6, 8).Radius(8).Gap(10).AlignItems(ui.Center).Background(p.controlFill.Alpha(0.5)).Children(func() {
							val := checked
							ui.Checkbox(c.Key("wlp-chk-"+pr.ID), &val, "").OnChange(func() {
								if _, err := whitelist.ToggleEntry(a.home, pr.Entry); err != nil {
									a.showError("更新白名单失败："+err.Error(), 3200*time.Millisecond)
									return
								}
								a.reloadConfig()
								a.showToast("已同步更新 ~/.config/mole/whitelist", true, 2200*time.Millisecond)
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								label(c, pr.Name, 12, p.label).FontWeight(560)
								label(c, pr.Summary, 10.5, p.labelSec)
							})
							ui.Text(c, pr.Entry).Font(monoFontName()).FontSize(10.5).TextColor(p.labelTert).SingleLine()
						})
					}
				})

				// Add custom whitelist path
				ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
					ui.Row(c).Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(8).Background(p.controlFill).Border(1, p.controlBorder).AlignItems(ui.Center).Children(func() {
						ui.TextInputBase(c.Key("wl-input"), &a.whitelistInput).
							Placeholder("输入自定义保护路径或通配符，例如 ~/Library/Caches/my-app*").
							PlaceholderColor(p.labelTert).FontSize(12).TextColor(p.label).Grow(1).MinWidth(0)
					})
					addBtn := ui.ButtonBase(c.Key("wl-add")).Label("添加保护").Height(32).Padding(0, 12).Radius(8).Center().Cursor(ui.CursorPointer)
					addBtn.Background(p.accent).Children(func() {
						label(c, "添加保护", 12, p.accentText).FontWeight(580)
					}).OnClick(func() {
						if err := whitelist.AddEntry(a.home, a.whitelistInput); err != nil {
							a.showError("添加白名单失败："+err.Error(), 3000*time.Millisecond)
							return
						}
						a.whitelistInput = ""
						a.reloadConfig()
						a.showToast("已添加到 Mole 白名单", true, 2400*time.Millisecond)
					})
				})

				// Active custom entries
				if a.whitelistSet != nil && len(a.whitelistSet.Entries()) > 0 {
					ui.Row(c).Wrap().Gap(6).Margin(2, 0, 0, 0).Children(func() {
						for _, entry := range a.whitelistSet.Entries() {
							ent := entry
							ui.Row(c.Key("wle-"+ent)).Padding(4, 8).Radius(7).Background(p.accentSoft).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, ent).Font(monoFontName()).FontSize(10.5).TextColor(p.accent).SingleLine()
								rm := ui.ButtonBase(c.Key("wlrm-"+ent)).Label("移除 "+ent).Size(16, 16).Radius(8).Center().Cursor(ui.CursorPointer)
								rm.Children(func() { symbol(c, "xmark", 9.5, p.accent) }).OnClick(func() {
									if err := whitelist.RemoveEntry(a.home, ent); err == nil {
										a.reloadConfig()
									}
								})
							})
						}
					})
				}
			})

			// 3. Purge Scan Roots (~/.config/mole/purge_paths)
			ui.Column(c).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					symbol(c, "shippingbox", 15, p.accent)
					label(c, "构建产物扫描根目录（~/.config/mole/purge_paths）", 13.5, p.label).FontWeight(620)
				})
				ui.Row(c).Wrap().Gap(6).Children(func() {
					for _, dir := range a.customPurgeRoots {
						d := dir
						ui.Row(c.Key("pr-"+d)).Padding(5, 9).Radius(7).Background(p.controlFill).Border(1, p.separator).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, a.shortPath(d)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine()
							rm := ui.ButtonBase(c.Key("pr-rm-"+d)).Label("移除目录").Size(16, 16).Radius(8).Center().Cursor(ui.CursorPointer)
							rm.Children(func() { symbol(c, "xmark", 9.5, p.labelTert) }).OnClick(func() {
								next := slices.DeleteFunc(slices.Clone(a.customPurgeRoots), func(s string) bool { return s == d })
								if err := whitelist.SavePurgeRoots(a.home, next); err == nil {
									a.reloadConfig()
								}
							})
						})
					}
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(8).Background(p.controlFill).Border(1, p.controlBorder).AlignItems(ui.Center).Children(func() {
						ui.TextInputBase(c.Key("purge-path-in"), &a.purgePathInput).
							Placeholder("添加项目目录，例如 ~/workspace").
							PlaceholderColor(p.labelTert).FontSize(12).TextColor(p.label).Grow(1).MinWidth(0)
					})
					addP := ui.ButtonBase(c.Key("purge-path-add")).Label("添加目录").Height(32).Padding(0, 12).Radius(8).Center().Cursor(ui.CursorPointer)
					addP.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
						label(c, "添加目录", 12, p.label).FontWeight(560)
					}).OnClick(func() {
						pstr := strings.TrimSpace(a.purgePathInput)
						if pstr == "" {
							return
						}
						if strings.HasPrefix(pstr, "~/") {
							pstr = filepath.Join(a.home, pstr[2:])
						}
						next := append(slices.Clone(a.customPurgeRoots), pstr)
						if err := whitelist.SavePurgeRoots(a.home, next); err != nil {
							a.showError("保存扫描目录失败："+err.Error(), 3000*time.Millisecond)
							return
						}
						a.purgePathInput = ""
						a.reloadConfig()
						a.showToast("已更新构建产物扫描目录", true, 2400*time.Millisecond)
					})
				})
			})

			// 3b. Optimize Whitelist (~/.config/mole/optimize_whitelist)
			ui.Column(c).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					symbol(c, "bolt.shield", 15, p.accent)
					label(c, "系统优化排除项（~/.config/mole/optimize_whitelist）", 13.5, p.label).FontWeight(620)
				})
				label(c, "勾选不需要自动执行的维护任务，或添加需长期保持挂载、不自动推出的卷路径（如 /Volumes/Backup）。", 11.5, p.labelSec)

				optSet := make(map[string]bool, len(a.optWhitelist))
				for _, w := range a.optWhitelist {
					optSet[w] = true
				}
				ui.Row(c).Wrap().Gap(8).Children(func() {
					for _, tm := range optimizer.AllTaskMetas {
						meta := tm
						excluded := optSet[meta.ID]
						btn := ui.ButtonBase(c.Key("optwl-"+meta.ID)).Label(meta.Name).Height(28).Padding(0, 10).Radius(8).Gap(5).Center().Cursor(ui.CursorPointer)
						bg := p.controlFill
						fg := p.labelSec
						if excluded {
							bg = p.amberSoft
							fg = p.amber
						}
						btn.Background(bg).Children(func() {
							if excluded {
								symbol(c, "nosign", 11, fg)
							}
							label(c, meta.Name, 11.5, fg).FontWeight(550)
						}).OnClick(func() {
							next := slices.Clone(a.optWhitelist)
							if excluded {
								next = slices.DeleteFunc(next, func(s string) bool { return s == meta.ID })
							} else {
								next = append(next, meta.ID)
							}
							if err := whitelist.SaveOptimizeWhitelist(a.home, next); err == nil {
								a.reloadConfig()
								a.optDiagnosed = false
								a.showToast("已更新系统优化排除项", true, 2200*time.Millisecond)
							}
						})
					}
				})

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(8).Background(p.controlFill).Border(1, p.controlBorder).AlignItems(ui.Center).Children(func() {
						ui.TextInputBase(c.Key("opt-wl-in"), &a.optWLInput).
							Placeholder("添加排除的挂载卷路径，例如 /Volumes/WorkDisk").
							PlaceholderColor(p.labelTert).FontSize(12).TextColor(p.label).Grow(1).MinWidth(0)
					})
					addO := ui.ButtonBase(c.Key("opt-wl-add")).Label("添加排除").Height(32).Padding(0, 12).Radius(8).Center().Cursor(ui.CursorPointer)
					addO.Background(p.controlFill).Border(1, p.controlBorder).Children(func() {
						label(c, "添加排除", 12, p.label).FontWeight(560)
					}).OnClick(func() {
						v := strings.TrimSpace(a.optWLInput)
						if v == "" {
							return
						}
						next := append(slices.Clone(a.optWhitelist), v)
						if err := whitelist.SaveOptimizeWhitelist(a.home, next); err == nil {
							a.optWLInput = ""
							a.reloadConfig()
							a.optDiagnosed = false
							a.showToast("已添加到 optimize_whitelist", true, 2400*time.Millisecond)
						}
					})
				})
			})

			// 4. Full Clean Categories Root Reference
			ui.Column(c).BorderWidth(1, 0, 1, 0).BorderColor(p.separator).Children(func() {
				for i, cat := range cleaner.Categories {
					if i > 0 {
						ui.Box(c).Height(1).Background(p.separator)
					}
					ui.Row(c).Padding(14, 4).Gap(16).AlignItems(ui.Start).Children(func() {
						ui.Column(c).Width(196).Shrink(0).Gap(3).Children(func() {
							ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
								symbol(c, cat.Icon, 13.5, p.accent)
								label(c, cat.Name, 13, p.label).FontWeight(600)
							})
							ui.Text(c, cat.Summary).FontSize(11).TextColor(p.labelSec)
						})
						ui.Row(c).Grow(1).MinWidth(0).Wrap().Gap(6).Children(func() {
							for j, root := range cat.Roots {
								display := "~/" + root
								fullPath := filepath.Join(a.home, root)
								if strings.HasPrefix(root, "/") {
									display = root
									fullPath = root
								}
								pill := ui.ButtonBase(c.Key(fmt.Sprintf("rule-path-%d-%d", i, j))).
									Label("打开 " + display).Padding(4, 8).Radius(7).
									Tooltip("在" + fileManagerName() + "中打开 " + display).Cursor(ui.CursorPointer)
								pHover := pill.Hovered()
								pill.Background(pill.AnimateColor("bg", func() ui.Color {
									if pHover {
										return p.accentSoft
									}
									return p.sidebarFill
								}(), animColor)).Border(1, p.separator).Children(func() {
									fg := p.labelSec
									if pHover {
										fg = p.accent
									}
									ui.Text(c, display).Font(monoFontName()).FontSize(10).TextColor(fg).SingleLine()
								}).OnClick(func() {
									if pathExists(fullPath) {
										mygo.Shell.OpenPath(fullPath)
									} else {
										a.showToast("此 Mac 上不存在 "+display, false, 2400*time.Millisecond)
									}
								})
							}
						})
					})
				}
			})
		})
	})
}

// --- 9. Operation History (mo history) ---

func (a *app) historyWorkspace(c *ui.Context, p macPalette) {
	if len(a.events) == 0 {
		msg := "完成扫描、清理、卸载、优化或瘦身后，每次操作的时间、数量与空间变化都会记录于此，并同步写入 ~/Library/Logs/mole/operations.log。"
		if a.notice == "无法读取本地操作记录" {
			msg = a.notice
		}
		emptyPane(c, "clock.arrow.circlepath", "暂无操作记录", msg, p, nil)
		return
	}

	cleanedBytes, cleanedFiles, cleanRuns := a.historyStats()

	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Height(60).Shrink(0)
		ui.Row(c).Padding(0, 22, 12, 22).Children(func() {
			ui.Row(c).FillWidth().Padding(12, 18).Radius(12).Background(p.sidebarFill).Border(1, p.separator).Gap(24).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					label(c, "累计释放空间", 10.5, p.labelSec)
					rollingNum(c, "hist-bytes", units.BytesSI(cleanedBytes), 17, p.accent).FontWeight(650)
				})
				ui.Box(c).Width(1).Height(24).Background(p.separator)
				ui.Column(c).Gap(2).Children(func() {
					label(c, "清理项目", 10.5, p.labelSec)
					numLabel(c, fmt.Sprintf("%d 项", cleanedFiles), 14.5, p.label).FontWeight(600)
				})
				ui.Box(c).Width(1).Height(24).Background(p.separator)
				ui.Column(c).Gap(2).Children(func() {
					label(c, "执行次数", 10.5, p.labelSec)
					numLabel(c, fmt.Sprintf("%d 次", cleanRuns), 14.5, p.label).FontWeight(600)
				})
				ui.Spacer(c)
				logBtn := ui.ButtonBase(c.Key("open-oplog")).Label("打开 Mole 日志").Height(28).Padding(0, 10).Radius(7).Center().Cursor(ui.CursorPointer)
				logBtn.Background(p.controlFill).Children(func() {
					label(c, "查看 operations.log", 11, p.accent).FontWeight(550)
				}).OnClick(func() {
					lp := history.MoleOpLogPath(a.home)
					if pathExists(lp) {
						mygo.Shell.ShowItemInFolder(lp)
					} else {
						a.showToast("尚未生成 operations.log", false, 2400*time.Millisecond)
					}
				})
			})
		})

		ui.List(c.Key("events"), nil, len(a.events), func(i int) {
			e := a.events[i]
			ui.Box(c.Key(fmt.Sprintf("ev-w-%d-%d", i, e.When.UnixNano()))).Padding(1, 14).Children(func() {
				row := ui.Row(c).Height(58).Padding(0, 12).Radius(10).Gap(12).AlignItems(ui.Center)
				if row.Hovered() {
					row.Background(p.rowHover)
				}
				row.Children(func() {
					ico, modName := moduleMeta(e.Module)
					icoBg := p.controlFill
					icoFg := p.labelSec
					if e.Bytes > 0 && e.Action != "扫描文件" {
						icoBg = p.accentSoft
						icoFg = p.accent
					}
					ui.Box(c).Size(32, 32).Radius(16).Center().Background(icoBg).Children(func() {
						symbol(c, ico, 13.5, icoFg)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
							label(c, e.Action, 13, p.label).FontWeight(580)
							pillBadge(c, modName, p.labelSec, p.controlFill)
							if e.Detail != "" {
								label(c, e.Detail, 11.5, p.labelSec)
							}
							if e.Canceled {
								pillBadge(c, "已停止", p.amber, p.amberSoft)
							}
							if e.Issues > 0 {
								pillBadge(c, fmt.Sprintf("%d 项提示", e.Issues), p.amber, p.amberSoft)
							}
						})
						numLabel(c, e.When.Local().Format("2006-01-02  15:04:05"), 11, p.labelSec)
					})
					ui.Column(c).AlignItems(ui.End).Gap(2).Children(func() {
						valCol := p.label
						if e.Bytes > 0 && e.Action != "扫描文件" {
							valCol = p.accent
						}
						if e.Bytes > 0 {
							numLabel(c, units.BytesSI(e.Bytes), 13.5, valCol).FontWeight(600)
						}
						numLabel(c, fmt.Sprintf("%d 项", e.Count), 11, p.labelSec)
					})
				})
			})
		}).Grow(1).Padding(0, 0, 24, 0)
	})
}

func moduleMeta(mod string) (icon, name string) {
	switch mod {
	case "uninstall":
		return "app.badge.checkmark", "应用卸载"
	case "purge":
		return "shippingbox", "构建产物"
	case "installer":
		return "opticaldiscdrive", "安装包"
	case "analyze":
		return "chart.pie", "磁盘分析"
	case "optimize":
		return "bolt.shield", "系统优化"
	case "startup":
		return "power", "启动项管理"
	case "slim":
		return "arrow.down.right.and.arrow.up.left", "应用瘦身"
	default:
		return "sparkles", "深度清理"
	}
}

// --- 10. Issues Log ---

func (a *app) issuesWorkspace(c *ui.Context, p macPalette) {
	if len(a.issues) == 0 {
		emptyPane(c, "checkmark.circle", "没有异常提示", "最近一次操作全部顺利完成。", p, nil)
		return
	}
	ui.List(c.Key("issues"), nil, len(a.issues), func(i int) {
		ui.Row(c).Padding(12, 24).Gap(10).BorderWidth(0, 0, 1, 0).BorderColor(p.separator).AlignItems(ui.Center).Children(func() {
			symbol(c, "exclamationmark.triangle", 13.5, p.amber)
			ui.Text(c, a.issues[i]).FontSize(12.5).TextColor(p.labelSec).Grow(1).MinWidth(0)
		})
	}).Fill().Padding(62, 0, 28, 0).ScrollbarInsets(58, 0, 12, 0)
}
