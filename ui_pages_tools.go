package main

import (
	"clearspace/internal/units"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// --- 1. Uninstaller (mo uninstall) ---

func (a *app) uninstallWorkspace(c *ui.Context, p macPalette) {
	if !a.appsScanned {
		desc := "扫描 /Applications 与 ~/Applications，完整定位关联缓存、启动项与个人数据，默认保护个人设置并将应用移入废纸篓。"
		if isWindows() {
			desc = "读取 Windows 注册表已安装程序列表，调用官方卸载程序并定位 AppData / ProgramData / 开机启动项残留，默认保护个人数据。"
		}
		a.heroPane(c, p, hero{
			key: "empty-app-scan", disk: true, title: "应用卸载", cta: "扫描", name: "扫描已安装应用",
			body: desc, job: jobUninstallScan, start: a.scanApps,
		})
		return
	}
	if len(a.apps) == 0 {
		noAppDesc := "请检查 /Applications 目录访问权限。"
		if isWindows() {
			noAppDesc = "未在 Windows 注册表 Uninstall 项中发现可管理程序。"
		}
		emptyPane(c, "app.badge.checkmark", "未发现可管理应用", noAppDesc, p, nil)
		return
	}

	q := strings.ToLower(strings.TrimSpace(a.filterQuery))
	var visible []int
	for i, ap := range a.apps {
		if q == "" || strings.Contains(strings.ToLower(ap.Name), q) || strings.Contains(strings.ToLower(ap.BundleID), q) {
			visible = append(visible, i)
		}
	}

	arrive(c, ui.Row(c.Key("apps-results"))).Fill().Padding(contentTop, 18, 86, 18).Gap(14).AlignItems(ui.Stretch).Children(func() {
		// Left list: installed applications
		ui.Column(c).Width(316).Shrink(0).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Clip().Children(func() {
			ui.Row(c).Height(34).Padding(0, 12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.separator).Children(func() {
				label(c, fmt.Sprintf("应用程序 (%d)", len(visible)), 11.5, p.labelSec).FontWeight(600)
			})
			ui.List(c.Key("apps-list"), &a.uninstallList, len(visible), func(i int) {
				idx := visible[i]
				ap := &a.apps[idx]
				active := a.selectedAppIdx == idx
				ui.Box(c.Key("aw-"+ap.Path)).Padding(2, 6).Children(func() {
					row := ui.ButtonBase(c.Key("app-" + ap.Path)).
						Label(ap.Name).Height(54).Padding(0, 10).Radius(9).Gap(10).
						Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					bg := ui.Transparent
					if active {
						bg = p.rowSelected
					} else if row.Hovered() {
						bg = p.rowHover
					}
					row.Background(row.AnimateColor("bg", bg, animColor)).Children(func() {
						appIconBox(c, a.appIconForBundle(ap.Path), 32, 7.5, "app.dashed", 15, p.labelSec, p.controlFill)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								label(c, ap.Name, 12.5, p.label).FontWeight(580)
								if ap.Running {
									pillBadge(c, "运行中", p.amber, p.amberSoft)
								}
								if ap.Protected {
									pillBadge(c, "系统", p.labelSec, p.controlFill)
								}
							})
							meta := ap.BundleID
							if meta == "" {
								meta = a.shortPath(ap.Path)
							}
							label(c, meta, 10.5, p.labelTert)
						})
						numLabel(c, units.BytesSI(ap.Bytes), 11.5, p.labelSec).FontWeight(560)
					}).OnClick(func() { a.selectAppForUninstall(idx) })
				})
			}).Grow(1)
		})

		// Right detail: companion files & personal data review
		ui.Column(c).Grow(1).MinWidth(0).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Clip().Children(func() {
			if a.selectedAppIdx < 0 || a.selectedAppIdx >= len(a.apps) {
				emptyPane(c, "sidebar.right", "选择左侧应用查看详情", "将自动分析其缓存、日志、启动项与个人配置数据。", p, nil)
				return
			}
			ap := &a.apps[a.selectedAppIdx]

			// Header summary
			ui.Column(c).Padding(16, 18, 12, 18).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(p.separator).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					appIconBox(c, a.appIconForBundle(ap.Path), 42, 10, "app.dashed", 19, p.labelSec, p.controlFill)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
							label(c, ap.Name, 16, p.label).FontWeight(650)
							if ap.Version != "" {
								numLabel(c, "v"+ap.Version, 11.5, p.labelTert)
							}
							if !ap.LastUsed.IsZero() {
								numLabel(c, "最近使用 "+ap.LastUsed.Format("2006-01-02"), 11, p.labelTert)
							}
						})
						ui.Text(c, a.shortPath(ap.Path)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle()
					})
					if !strings.HasPrefix(ap.Path, "HKLM\\") && !strings.HasPrefix(ap.Path, "HKCU\\") {
						openApp := ui.ButtonBase(c.Key("reveal-app")).Label("在" + fileManagerName() + "显示").Height(28).Padding(0, 12).Radius(14).Center().Cursor(ui.CursorPointer)
						openApp.Background(p.controlFill).Children(func() {
							label(c, fileManagerName()+"显示", 11.5, p.labelSec).FontWeight(550)
						}).OnClick(func() { mygo.Shell.ShowItemInFolder(ap.Path) })
					}
				})

				ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
					numLabel(c, "本体 "+units.BytesSI(ap.Bytes), 11.5, p.label).FontWeight(560).Shrink(0)
					numLabel(c, "关联 "+units.BytesSI(ap.RelatedBytes), 11.5, p.accent).FontWeight(540).Shrink(0)
					numLabel(c, "个人数据 "+units.BytesSI(ap.DataBytes), 11.5, p.labelSec).Shrink(0)
					ui.Spacer(c)
					if ap.DataBytes > 0 && !ap.Protected {
						inc := ap.IncludeData
						ui.Checkbox(c.Key("inc-personal"), &inc, "包含个人数据").
							OnChange(func() { a.toggleAppIncludeData(a.selectedAppIdx) })
					}
				})

				if ap.Running {
					ui.Row(c).Padding(7, 10).Radius(8).Background(p.amberSoft).Gap(7).AlignItems(ui.Center).Children(func() {
						symbol(c, "exclamationmark.triangle.fill", 12, p.amber)
						label(c, "该应用当前正在运行，请先退出应用后再执行卸载。", 11.5, p.amber).FontWeight(550)
					})
				} else if ap.Protected {
					ui.Row(c).Padding(7, 10).Radius(8).Background(p.controlFill).Gap(7).AlignItems(ui.Center).Children(func() {
						symbol(c, "lock.shield", 12, p.labelSec)
						label(c, "系统或自身受保护应用，不可通过此处卸载。", 11.5, p.labelSec)
					})
				}
			})

			// Related files scroll list
			ui.Scroll(c.Key("app-related-scroll")).Grow(1).Padding(10, 14).Children(func() {
				if !ap.Inspected {
					ui.Box(c).Padding(28).Center().Children(func() {
						label(c, "正在后台扫描该应用的关联缓存、启动项与个人数据…", 12, p.labelSec)
					})
					return
				}
				if len(ap.Related) == 0 {
					ui.Box(c).Padding(24).Center().Children(func() {
						label(c, "未发现额外的关联缓存或个人数据目录，卸载仅移除应用本体。", 12, p.labelSec)
					})
					return
				}
				ui.Column(c).Gap(4).Children(func() {
					for i := range ap.Related {
						rf := &ap.Related[i]
						r := ui.Row(c.Key("rf-"+rf.Path)).Padding(8, 10).Radius(8).Gap(10).AlignItems(ui.Center)
						if rf.Selected {
							r.Background(p.rowSelected)
						} else if r.Hovered() {
							r.Background(p.rowHover)
						}
						r.Children(func() {
							sel := rf.Selected
							ui.Checkbox(c.Key("rfchk-"+rf.Path), &sel, "").
								Disabled(rf.Shared || ap.Protected || ap.Running).
								OnChange(func() { rf.Selected = sel })
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									label(c, rf.Kind, 12, p.label).FontWeight(560)
									if rf.NeedsAdmin {
										pillBadge(c, "系统级 · 需授权", p.amber, p.amberSoft)
									}
									if rf.Personal {
										pillBadge(c, "个人数据 · 默认保留", p.amber, p.amberSoft)
									}
									if rf.Shared {
										pillBadge(c, "多副本共享 · 已保护", p.green, p.greenSoft)
									}
								})
								ui.Text(c, a.shortPath(rf.Path)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle().Tooltip(rf.Path)
							})
							numLabel(c, units.BytesSI(rf.Bytes), 11.5, p.label).FontWeight(550)
						})
					}
					// Read-only Shell / Hook / MCP configuration reference audit (matching mo uninstall)
					if len(ap.ConfigRefs) > 0 {
						ui.Column(c).Margin(10, 0, 0, 0).Padding(10, 12).Radius(9).Background(p.amberSoft).Gap(4).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								symbol(c, "terminal", 12, p.amber)
								label(c, fmt.Sprintf("配置文件引用提醒（只读，共 %d 处，卸载不会自动修改这些文件）", len(ap.ConfigRefs)), 11.5, p.amber).FontWeight(600)
							})
							for _, ref := range ap.ConfigRefs {
								ui.Text(c, fmt.Sprintf("%s:%d  %s", a.shortPath(ref.File), ref.Line, ref.Snippet)).
									Font(monoFontName()).FontSize(10).TextColor(p.labelSec).SingleLine().TruncateMiddle()
							}
						})
					}
				})
			})
		})
	})
}

// --- 2. Project Build Artifact Purge (mo purge) ---

func (a *app) purgeWorkspace(c *ui.Context, p macPalette) {
	if !a.purgeScanned {
		a.heroPane(c, p, hero{
			key: "empty-purge-scan", disk: true, title: "构建产物", cta: "扫描", name: "扫描构建产物",
			body: "扫描开发目录中的 node_modules、target、.build、dist、.venv、Pods 等可重建目录。7 天内活跃的产物默认不勾选，Git 仓库与密钥自动受保护。",
			job:  jobPurgeScan, start: a.scanPurge,
		})
		return
	}
	if len(a.purgeItems) == 0 {
		emptyPane(c, "checkmark.circle", "未发现可清理构建产物", "可在「规则与白名单」中添加你的代码工作区目录（~/.config/mole/purge_paths）。", p, nil)
		return
	}

	q := strings.ToLower(strings.TrimSpace(a.filterQuery))
	var visible []int
	var maxBytes int64
	for i, it := range a.purgeItems {
		if q == "" || strings.Contains(strings.ToLower(it.Path), q) || strings.Contains(strings.ToLower(it.Project), q) || strings.Contains(strings.ToLower(it.Kind), q) {
			visible = append(visible, i)
			if it.Bytes > maxBytes {
				maxBytes = it.Bytes
			}
		}
	}

	var allBytes, pickedBytes int64
	pickedCount := 0
	for _, it := range a.purgeItems {
		allBytes += it.Bytes
		if it.Selected {
			pickedCount++
			pickedBytes += it.Bytes
		}
	}
	listMasthead(c, "purge", units.BytesSI(allBytes),
		fmt.Sprintf("%d 个产物 · 已选 %d 个 %s", len(a.purgeItems), pickedCount, units.BytesSI(pickedBytes)), p)

	arrive(c, ui.List(c.Key("purge-list"), &a.purgeList, len(visible)+1, func(rowIdx int) {
		if rowIdx == 0 {
			picked := 0
			for _, idx := range visible {
				if a.purgeItems[idx].Selected {
					picked++
				}
			}
			state := ui.CheckOff
			if picked > 0 {
				state = ui.CheckMixed
				if picked == len(visible) {
					state = ui.CheckOn
				}
			}
			ui.Row(c.Key("purge-hdr")).Height(32).Padding(0, 26).Gap(11).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.separator).Margin(0, 0, 4, 0).Children(func() {
				ui.CheckboxState(c.Key("purge-all"), &state, "").Label("全选构建产物").
					OnChange(func() {
						on := state == ui.CheckOn
						for _, idx := range visible {
							a.purgeItems[idx].Selected = on
						}
					})
				label(c, "项目与产物路径", 11, p.labelTert).FontWeight(560).Grow(1).MinWidth(0)
				label(c, "体积", 11, p.labelTert).FontWeight(560).Width(96).TextAlign(ui.End)
				label(c, "最近活动", 11, p.labelTert).FontWeight(560).Width(84).TextAlign(ui.End)
				ui.Box(c).Width(28)
			})
			return
		}

		idx := visible[rowIdx-1]
		it := &a.purgeItems[idx]

		ui.Box(c.Key("pw-"+it.Path)).Padding(1, 14).Children(func() {
			r := ui.Row(c.Key("pr-"+it.Path)).Height(58).Padding(0, 12).Radius(10).Gap(11).AlignItems(ui.Center)
			hovered := r.Hovered()
			bg := ui.Transparent
			if it.Selected {
				bg = p.rowSelected
			} else if hovered {
				bg = p.rowHover
			}
			r.Background(r.AnimateColor("bg", bg, animColor)).Children(func() {
				sel := it.Selected
				ui.Checkbox(c.Key("pchk-"+it.Path), &sel, "").OnChange(func() { it.Selected = sel })

				info := ui.ButtonBase(c.Key("pinfo-"+it.Path)).Label(it.Project+" "+it.Name).
					Grow(1).MinWidth(0).Height(52).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				info.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							label(c, it.Project+" / "+it.Name, 13, p.label).FontWeight(580)
							pillBadge(c, it.Kind, p.labelSec, p.controlFill)
							if it.Recent {
								pillBadge(c, "7天内活跃", p.amber, p.amberSoft)
							}
						})
						ui.Text(c, a.shortPath(it.Path)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle().Tooltip(it.Path)
					})
				}).OnClick(func() { it.Selected = !it.Selected })

				ui.Column(c).Width(96).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
					numLabel(c, units.BytesSI(it.Bytes), 12.5, p.label).FontWeight(580)
					ratio := float32(6)
					if maxBytes > 0 {
						ratio = float32(math.Max(6, 100*float64(it.Bytes)/float64(maxBytes)))
					}
					ui.Box(c).Width(74).Height(3).Radius(1.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
						ui.Box(c).Height(3).Radius(1.5).WidthPercent(ratio).Background(p.accent)
					})
				})

				ageDays := int(time.Since(it.Modified).Hours() / 24)
				ageStr := fmt.Sprintf("%d 天前", ageDays)
				if ageDays <= 0 {
					ageStr = "今天"
				}
				numLabel(c, ageStr, 11.5, p.labelSec).Width(84).TextAlign(ui.End)

				fb := ui.ButtonBase(c.Key("pfind-"+it.Path)).Size(28, 28).Radius(14).Center().Tooltip("在" + fileManagerName() + "中显示").Cursor(ui.CursorPointer)
				fb.Background(func() ui.Color {
					if fb.Hovered() {
						return p.label.Alpha(0.10)
					}
					return ui.Transparent
				}()).Children(func() {
					symbol(c, "arrow.up.right.square", 13.5, p.labelSec)
				}).OnClick(func() { mygo.Shell.ShowItemInFolder(it.Path) })
			})
		})
	})).Fill().Padding(contentTop+mastheadH, 0, 88, 0).ScrollbarInsets(contentTop+mastheadH-6, 0, 16, 0)
}

// --- 3. Installer Cleaner (mo installer) ---

func (a *app) installerWorkspace(c *ui.Context, p macPalette) {
	if !a.instScanned {
		a.heroPane(c, p, hero{
			key: "empty-inst-scan", disk: true, title: "安装包清理", cta: "扫描", name: "扫描安装包",
			body: "扫描下载、桌面、文稿、iCloud、邮件与 Telegram 中的 .dmg、.pkg、.iso、.xip 及应用压缩安装包。",
			job:  jobInstallerScan, start: a.scanInstallers,
		})
		return
	}
	if len(a.instItems) == 0 {
		emptyPane(c, "checkmark.circle", "未发现残留安装包", "你的下载与常用目录非常整洁。", p, nil)
		return
	}

	q := strings.ToLower(strings.TrimSpace(a.filterQuery))
	var visible []int
	var maxBytes int64
	for i, it := range a.instItems {
		if q == "" || strings.Contains(strings.ToLower(it.Name), q) || strings.Contains(strings.ToLower(it.Path), q) {
			visible = append(visible, i)
			if it.Bytes > maxBytes {
				maxBytes = it.Bytes
			}
		}
	}

	var allBytes, pickedBytes int64
	pickedCount := 0
	for _, it := range a.instItems {
		allBytes += it.Bytes
		if it.Selected {
			pickedCount++
			pickedBytes += it.Bytes
		}
	}
	listMasthead(c, "inst", units.BytesSI(allBytes),
		fmt.Sprintf("%d 个安装包 · 已选 %d 个 %s", len(a.instItems), pickedCount, units.BytesSI(pickedBytes)), p)

	arrive(c, ui.List(c.Key("inst-list"), &a.instList, len(visible)+1, func(rowIdx int) {
		if rowIdx == 0 {
			picked := 0
			for _, idx := range visible {
				if a.instItems[idx].Selected {
					picked++
				}
			}
			state := ui.CheckOff
			if picked > 0 {
				state = ui.CheckMixed
				if picked == len(visible) {
					state = ui.CheckOn
				}
			}
			ui.Row(c.Key("inst-hdr")).Height(32).Padding(0, 26).Gap(11).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.separator).Margin(0, 0, 4, 0).Children(func() {
				ui.CheckboxState(c.Key("inst-all"), &state, "").Label("全选安装包").
					OnChange(func() {
						on := state == ui.CheckOn
						for _, idx := range visible {
							a.instItems[idx].Selected = on
						}
					})
				label(c, "安装包名称与路径", 11, p.labelTert).FontWeight(560).Grow(1).MinWidth(0)
				label(c, "大小", 11, p.labelTert).FontWeight(560).Width(96).TextAlign(ui.End)
				label(c, "修改日期", 11, p.labelTert).FontWeight(560).Width(84).TextAlign(ui.End)
				ui.Box(c).Width(28)
			})
			return
		}

		idx := visible[rowIdx-1]
		it := &a.instItems[idx]

		ui.Box(c.Key("iw-"+it.Path)).Padding(1, 14).Children(func() {
			r := ui.Row(c.Key("ir-"+it.Path)).Height(58).Padding(0, 12).Radius(10).Gap(11).AlignItems(ui.Center)
			hovered := r.Hovered()
			bg := ui.Transparent
			if it.Selected {
				bg = p.rowSelected
			} else if hovered {
				bg = p.rowHover
			}
			r.Background(r.AnimateColor("bg", bg, animColor)).Children(func() {
				sel := it.Selected
				ui.Checkbox(c.Key("ichk-"+it.Path), &sel, "").OnChange(func() { it.Selected = sel })

				info := ui.ButtonBase(c.Key("iinfo-"+it.Path)).Label(it.Name).
					Grow(1).MinWidth(0).Height(52).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				info.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							label(c, it.Name, 13, p.label).FontWeight(560)
							pillBadge(c, it.Kind, p.accent, p.accentSoft)
						})
						ui.Text(c, a.shortPath(it.Path)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle().Tooltip(it.Path)
					})
				}).OnClick(func() { it.Selected = !it.Selected })

				ui.Column(c).Width(96).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
					numLabel(c, units.BytesSI(it.Bytes), 12.5, p.label).FontWeight(580)
					ratio := float32(6)
					if maxBytes > 0 {
						ratio = float32(math.Max(6, 100*float64(it.Bytes)/float64(maxBytes)))
					}
					ui.Box(c).Width(74).Height(3).Radius(1.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
						ui.Box(c).Height(3).Radius(1.5).WidthPercent(ratio).Background(p.accent)
					})
				})

				numLabel(c, it.Modified.Format("2006-01-02"), 11.5, p.labelSec).Width(84).TextAlign(ui.End)

				fb := ui.ButtonBase(c.Key("ifind-"+it.Path)).Size(28, 28).Radius(14).Center().Tooltip("在" + fileManagerName() + "中显示").Cursor(ui.CursorPointer)
				fb.Background(func() ui.Color {
					if fb.Hovered() {
						return p.label.Alpha(0.10)
					}
					return ui.Transparent
				}()).Children(func() {
					symbol(c, "arrow.up.right.square", 13.5, p.labelSec)
				}).OnClick(func() { mygo.Shell.ShowItemInFolder(it.Path) })
			})
		})
	})).Fill().Padding(contentTop+mastheadH, 0, 88, 0).ScrollbarInsets(contentTop+mastheadH-6, 0, 16, 0)
}
