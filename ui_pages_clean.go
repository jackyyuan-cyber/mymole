package main

import (
	"clearspace/internal/cleaner"
	"clearspace/internal/settings"
	"clearspace/internal/units"
	"fmt"
	"math"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *app) cleanWorkspace(c *ui.Context, p macPalette) {
	if !a.scanned {
		a.heroPane(c, p, hero{
			key: "empty-scan", disk: true, title: "深度清理", cta: "扫描", name: "开始深度扫描",
			body: "扫描应用缓存、浏览器、开发工具、日志诊断、" + trashName() + "与系统缓存，按保留天数筛出可以安全清理的文件。",
			job:  jobCleanScan, start: a.scanClean,
		})
		return
	}

	totalCount, totalBytes, _, _ := a.cleanTotals()
	// Take the flag once: only the hero built right after a result lands plays
	// its arrival; coming back to the page later shows it at rest.
	fresh := a.heroFresh
	a.heroFresh = false
	if d := a.cleanDone; d.show {
		// The clean, reported by the ring: what was found leaves it, and the
		// blank it leaves is the space given back.
		where := "已移入" + trashName()
		if d.permanent {
			where = "已永久删除"
		}
		h := hero{
			key: "clean-done", disk: true, title: "清理完成", cta: "完成", name: "完成清理",
			bytes: d.bytes, unit: "已释放", fresh: fresh,
			body:  fmt.Sprintf("%d 项%s", d.count, where),
			start: func() { a.cleanDone = cleanDone{}; a.scanned = false },
		}
		if totalCount > 0 {
			h.cta, h.name = "查看剩余", "查看剩余项目"
			h.body += fmt.Sprintf("，还有 %d 项未清理", totalCount)
			h.start = func() { a.cleanDone = cleanDone{}; a.cleanReview = true }
		}
		if a.total > 0 {
			h.drain = max(float32(float64(d.bytes)/float64(a.total)), 0.0001)
		}
		a.heroPane(c, p, h)
		return
	}
	if totalCount > 0 && !a.cleanReview {
		// The finding, before the list: how much of the disk can come back.
		cats := 0
		for cat := range a.groups {
			if len(a.groups[cat].files) > 0 {
				cats++
			}
		}
		h := hero{
			key: "clean-found", disk: true, title: "扫描完成", cta: "查看结果", name: "查看结果",
			figure: units.BytesSI(totalBytes), bytes: totalBytes, unit: "可释放", fresh: fresh,
			body:   fmt.Sprintf("%d 项，分布在 %d 个分类", totalCount, cats),
			link:   "重新扫描", linkFn: a.scanClean,
			start: func() { a.cleanReview = true },
		}
		if a.total > 0 {
			h.mark = float32(float64(totalBytes) / float64(a.total))
		}
		a.heroPane(c, p, h)
		return
	}
	if totalCount == 0 {
		cleanTitle := "你的 Mac 很整洁"
		if isWindows() {
			cleanTitle = "你的电脑很整洁"
		}
		emptyPane(c, "checkmark.circle", cleanTitle, "当前保留策略下未发现可清理文件，可在「规则与白名单」中调整保留天数。", p, nil)
		return
	}

	rows := a.visibleCleanRows()
	var maxBytes int64
	for _, r := range rows {
		if b := a.groups[r.cat].files[r.idx].Bytes; b > maxBytes {
			maxBytes = b
		}
	}

	_, _, pickedCount, pickedBytes := a.cleanTotals()

	arrive(c, ui.Column(c.Key("clean-results"))).Fill().Children(func() {
		ui.Box(c).Height(contentTop).Shrink(0)

		// The finding, set large; the selection beside it in the small mono voice.
		ui.Row(c.Key("clean-masthead")).Padding(2, 26, 14, 26).Gap(12).AlignItems(ui.Baseline).Shrink(0).Children(func() {
			rollingFigure(c, "clean-total", units.BytesSI(totalBytes), 30, p.label)
			monoLabel(c, fmt.Sprintf("可释放 · %d 项 · 已选 %d 项 %s · 保留近 %d 天", totalCount, pickedCount, units.BytesSI(pickedBytes), a.retentionDays), 11.5, p.labelTert)
		})

		// Category Filter Pills (All + 8 Mole Clean Categories)
		ui.Row(c.Key("clean-cat-tabs")).Wrap().Padding(2, 18, 6, 18).Gap(6).AlignItems(ui.Center).Children(func() {
			a.cleanCatPill(c, -1, "全部", totalBytes, totalCount, p)
			for cat := 0; cat < cleaner.CategoryCount; cat++ {
				g := &a.groups[cat]
				a.cleanCatPill(c, cat, cleaner.Categories[cat].Name, g.bytes, len(g.files), p)
			}
		})

		// External volume quick-scan chips (mo clean /Volumes/xxx)
		if len(a.extVolumes) > 0 {
			ui.Row(c).Wrap().Padding(0, 18, 4, 18).Gap(6).AlignItems(ui.Center).Children(func() {
				label(c, "外接磁盘：", 11, p.labelTert).FontWeight(550)
				for _, v := range a.extVolumes {
					vol := v
					vb := ui.ButtonBase(c.Key("extvol-"+vol)).Label("扫描 "+filepath.Base(vol)).Height(24).Padding(0, 9).Radius(12).Gap(4).Center().Cursor(ui.CursorPointer)
					vb.Background(p.controlFill).Border(1, p.separator).Children(func() {
						symbol(c, "externaldrive", 10.5, p.accent)
						label(c, filepath.Base(vol), 11, p.labelSec).FontWeight(540)
					}).OnClick(func() { a.scanExternalVolume(vol) })
				}
			})
		}

		// Optional skipped-browsers/tools info banner (matching Mole's live-owner guard transparency)
		if len(a.cleanSkipped) > 0 && (a.cleanCat == -1 || a.cleanCat == cleaner.Browsers || a.cleanCat == cleaner.Tools) {
			ui.Row(c).Margin(2, 20, 4, 20).Padding(7, 12).Radius(9).Background(p.amberSoft).Gap(8).AlignItems(ui.Center).Children(func() {
				symbol(c, "shield.lefthalf.filled", 12.5, p.amber)
				label(c, a.cleanSkipped[0], 11.5, p.amber).FontWeight(550).Grow(1).MinWidth(0)
				if len(a.cleanSkipped) > 1 {
					numLabel(c, fmt.Sprintf("等 %d 项运行中保护", len(a.cleanSkipped)), 11, p.amber)
				}
			})
		}

		// Full Disk Access guidance banner when protected sandbox containers exist under Orphans
		fdaBlocked := 0
		if a.cleanCat == -1 || a.cleanCat == cleaner.Orphans {
			for _, f := range a.groups[cleaner.Orphans].files {
				if f.NeedsFullDisk {
					fdaBlocked++
				}
			}
		}
		if fdaBlocked > 0 && !a.hasFullDisk {
			ui.Row(c).Margin(2, 20, 4, 20).Padding(8, 12).Radius(9).Background(p.amberSoft).Gap(8).AlignItems(ui.Center).Children(func() {
				symbol(c, "lock.shield.fill", 13, p.amber)
				label(c, fmt.Sprintf("%d 项沙盒容器受 macOS 隐私保护，需开启「完全磁盘访问权限」后才能清理。", fdaBlocked), 11.5, p.amber).FontWeight(550).Grow(1).MinWidth(0)
				goSet := ui.ButtonBase(c.Key("clean-open-fda-settings")).Label("前往设置").Height(24).Padding(0, 10).Radius(12).Center().Cursor(ui.CursorPointer)
				goSet.Background(p.amber).Children(func() {
					label(c, "前往设置", 11, p.accentText).FontWeight(600)
				}).OnClick(func() { a.goTo(settingsPage) })
			})
		}

		if len(rows) == 0 {
			emptyPane(c, "magnifyingglass", "当前分类暂无匹配项", "尝试切换分类或清除顶部筛选关键词。", p, nil)
			return
		}

		ls := &a.cleanList
		ls.Key = func(rowIdx int) any {
			if rowIdx == 0 {
				return "clean-hdr"
			}
			i := rowIdx - 1
			if i >= 0 && i < len(rows) {
				r := rows[i]
				return a.groups[r.cat].files[r.idx].Path
			}
			return rowIdx
		}
		ls.MoveAnimation = &animListMove

		ui.List(c.Key("clean-files"), ls, len(rows)+1, func(rowIdx int) {
			if rowIdx == 0 {
				// Select-all header for currently visible rows
				pickedVis := 0
				for _, r := range rows {
					if a.groups[r.cat].files[r.idx].chosen {
						pickedVis++
					}
				}
				state := ui.CheckOff
				if pickedVis > 0 {
					state = ui.CheckMixed
					if pickedVis == len(rows) {
						state = ui.CheckOn
					}
				}
				ui.Row(c.Key("clean-tbl-hdr")).
					Height(32).Padding(0, 26).Gap(11).AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).BorderColor(p.separator).
					Margin(0, 0, 4, 0).
					Children(func() {
						ui.CheckboxState(c.Key("clean-sel-all"), &state, "").
							Label("全选当前列表").
							Disabled(a.job != jobIdle).
							OnChange(func() {
								on := state == ui.CheckOn
								for _, r := range rows {
									a.groups[r.cat].choose(r.idx, on)
								}
							})
						label(c, "全选 · 名称与路径", 11, p.labelTert).FontWeight(560).Grow(1).MinWidth(0)
						label(c, "大小", 11, p.labelTert).FontWeight(560).Width(96).TextAlign(ui.End)
						label(c, "修改日期", 11, p.labelTert).FontWeight(560).Width(84).TextAlign(ui.End)
						ui.Box(c).Width(28)
					})
				return
			}

			ref := rows[rowIdx-1]
			g := &a.groups[ref.cat]
			f := &g.files[ref.idx]
			rowH := float32(58)
			infoH := float32(52)
			if a.prefs.Density == settings.DensityCompact {
				rowH = 46
				infoH = 42
			}

			ui.Box(c.Key("cwrap-"+f.Path)).Padding(1, 14).Children(func() {
				r := ui.Row(c.Key("crow-"+f.Path)).
					Height(rowH).Padding(0, 12).Radius(10).Gap(11).AlignItems(ui.Center)
				hovered := r.Hovered()
				bg := ui.Transparent
				if f.chosen {
					bg = p.rowSelected
				} else if hovered {
					bg = p.rowHover
				}
				r.Background(r.AnimateColor("bg", bg, animColor))

				r.Children(func() {
					val := f.chosen
					ui.Checkbox(c.Key("cchk-"+f.Path), &val, "").
						Label("选择 " + f.Path).
						Disabled(a.job != jobIdle).
						OnChange(func() { g.choose(ref.idx, val) })

					iconSz := float32(28)
					iconRad := float32(6.5)
					symSz := float32(13)
					if a.prefs.Density == settings.DensityCompact {
						iconSz = 22
						iconRad = 5
						symSz = 11.5
					}
					var cleanBmp *ui.Bitmap
					if !f.IsSnapshot {
						cleanBmp = a.appIconForPath(f.Path)
					}
					appIconBox(c, cleanBmp, iconSz, iconRad, cleaner.Categories[ref.cat].Icon, symSz, p.labelSec, p.controlFill)

					titleText := f.Label
					if titleText == "" {
						titleText = filepath.Base(f.Path)
					}
					info := ui.ButtonBase(c.Key("cinfo-"+f.Path)).
						Label(titleText).Grow(1).MinWidth(0).Height(infoH).
						Justify(ui.Start).AlignItems(ui.Center).
						Disabled(a.job != jobIdle).Cursor(ui.CursorPointer)
					info.Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								label(c, titleText, 13, p.label).FontWeight(550).Tooltip(f.Path)
								if a.cleanCat == -1 {
									pillBadge(c, cleaner.Categories[ref.cat].Name, p.labelSec, p.controlFill)
								}
								if f.NeedsFullDisk && !a.hasFullDisk {
									pillBadge(c, "需磁盘权限", p.amber, p.amberSoft)
								} else if f.NeedsAdmin {
									pillBadge(c, "需授权", p.amber, p.amberSoft)
								}
							})
							ui.Text(c, a.shortPath(f.Path)).
								Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).
								SingleLine().TruncateMiddle().Tooltip(f.Path)
						})
					}).OnClick(func() { g.choose(ref.idx, !f.chosen) })

					// Size + weight bar
					ui.Column(c).Width(96).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
						szText := units.BytesSI(f.Bytes)
						if f.IsSnapshot {
							szText = "快照"
						}
						numLabel(c, szText, 12.5, p.label).FontWeight(560)
						ratio := float32(6)
						if maxBytes > 0 && f.Bytes > 0 {
							ratio = float32(math.Max(6, 100*float64(f.Bytes)/float64(maxBytes)))
						}
						ui.Box(c).Width(74).Height(3).Radius(1.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
							barCol := p.accent.Alpha(0.72)
							if f.chosen {
								barCol = p.accent
							}
							ui.Box(c).Height(3).Radius(1.5).WidthPercent(ratio).Background(barCol)
						})
					})

					numLabel(c, f.Modified.Format("2006-01-02"), 11.5, p.labelSec).Width(84).TextAlign(ui.End)

					if !f.IsSnapshot {
						findBtn := ui.ButtonBase(c.Key("cfind-" + f.Path)).
							Size(28, 28).Radius(14).Center().
							Label("在" + fileManagerName() + "中显示 " + f.Path).Tooltip("在" + fileManagerName() + "中显示").
							Cursor(ui.CursorPointer)
						fHover := findBtn.Hovered()
						findBtn.Background(findBtn.AnimateColor("bg", func() ui.Color {
							if fHover {
								return p.label.Alpha(0.10)
							}
							if hovered {
								return p.controlFill
							}
							return ui.Transparent
						}(), animColor))
						fFg := findBtn.AnimateColor("fg", func() ui.Color {
							if fHover {
								return p.accent
							}
							if hovered {
								return p.label
							}
							return p.labelTert
						}(), animColor)
						findBtn.Children(func() {
							symbol(c, "arrow.up.right.square", 13.5, fFg)
						}).OnClick(func() { mygo.Shell.ShowItemInFolder(f.Path) })
					} else {
						ui.Box(c).Width(28)
					}
				})
			})
		}).Grow(1).Padding(2, 0, 88, 0).ScrollbarInsets(0, 0, 16, 0)
	})
}

func (a *app) cleanCatPill(c *ui.Context, cat int, name string, bytes int64, count int, p macPalette) {
	active := a.cleanCat == cat
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("cat-tab-%d", cat))).
		Label(name).Height(28).Padding(0, 11).Radius(14).Gap(5).Center().
		Cursor(ui.CursorPointer)
	bg := p.controlFill
	fg := p.labelSec
	if active {
		bg = p.cta
		fg = p.ctaText
	} else if btn.Hovered() {
		bg = p.sidebarActive
		fg = p.label
	}
	btn.Background(btn.AnimateColor("bg", bg, animColor)).Children(func() {
		label(c, name, 11.5, fg).FontWeight(func() int {
			if active {
				return 600
			}
			return 520
		}())
		if count > 0 {
			meta := units.BytesSI(bytes)
			if bytes == 0 {
				meta = fmt.Sprintf("%d", count)
			}
			metaCol := p.labelTert
			if active {
				metaCol = p.ctaText.Alpha(0.72)
			}
			numLabel(c, meta, 10.5, metaCol).FontWeight(540)
		}
	}).OnClick(func() { a.cleanCat = cat })
}
