package main

import (
	"clearspace/internal/analyzer"
	"clearspace/internal/status"
	"clearspace/internal/units"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// --- 4. Disk Analyzer (One-Shot Full-Disk Treemap) ---

type treemapPalette struct {
	from   ui.Color
	to     ui.Color
	fg     ui.Color
	subFg  ui.Color
	swatch ui.Color
}

func treemapColorsFor(cat analyzer.Category, p macPalette) treemapPalette {
	switch cat {
	case analyzer.CatDev:
		return treemapPalette{
			from: ui.Hex("#0F766E"), to: ui.Hex("#14B8A6"),
			fg: ui.Hex("#FFFFFF"), subFg: ui.RGBA(255, 255, 255, 0.84),
			swatch: ui.Hex("#0D9488"),
		}
	case analyzer.CatApp:
		return treemapPalette{
			from: ui.Hex("#6D28D9"), to: ui.Hex("#8B5CF6"),
			fg: ui.Hex("#FFFFFF"), subFg: ui.RGBA(255, 255, 255, 0.84),
			swatch: ui.Hex("#7C3AED"),
		}
	case analyzer.CatMedia:
		return treemapPalette{
			from: ui.Hex("#B45309"), to: ui.Hex("#F59E0B"),
			fg: ui.Hex("#FFFFFF"), subFg: ui.RGBA(255, 255, 255, 0.86),
			swatch: ui.Hex("#D97706"),
		}
	case analyzer.CatSystem:
		return treemapPalette{
			from: ui.Hex("#475569"), to: ui.Hex("#64748B"),
			fg: ui.Hex("#FFFFFF"), subFg: ui.RGBA(255, 255, 255, 0.82),
			swatch: ui.Hex("#64748B"),
		}
	case analyzer.CatFree:
		if p.dark {
			return treemapPalette{
				from: ui.RGBA(48, 209, 88, 0.14), to: ui.RGBA(48, 209, 88, 0.08),
				fg: p.green, subFg: p.green.Alpha(0.8),
				swatch: p.green,
			}
		}
		return treemapPalette{
			from: ui.RGBA(30, 158, 70, 0.10), to: ui.RGBA(30, 158, 70, 0.05),
			fg: ui.Hex("#166534"), subFg: ui.Hex("#15803D"),
			swatch: p.green,
		}
	default: // CatLibrary
		return treemapPalette{
			from: ui.Hex("#1D4ED8"), to: ui.Hex("#3B82F6"),
			fg: ui.Hex("#FFFFFF"), subFg: ui.RGBA(255, 255, 255, 0.84),
			swatch: ui.Hex("#2563EB"),
		}
	}
}

func (a *app) analyzeWorkspace(c *ui.Context, p macPalette) {
	if !a.analyzeScanned {
		emptyPane(c, "chart.pie", "磁盘分析", "一次性扫描整块磁盘并生成空间分布图，磁盘较大时需要一些时间，扫描期间无法同时执行其他任务（"+modKeyLabel()+"R）。", p, func() {
			glassPillButton(c, "empty-an-scan", "扫描磁盘", "viewfinder", true, a.job != jobIdle, p, func() {
				a.scanAnalyze(analyzer.FullDiskRootPath)
			})
		})
		return
	}

	cur := analyzer.FindNode(a.analyzeReport.Root, a.analyzeCurPath)
	if cur == nil {
		cur = a.analyzeReport.Root
	}
	if cur == nil {
		return
	}

	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Height(56).Shrink(0)

		// Single compact navigation bar: Breadcrumbs + Legend + Mode Switch
		ui.Row(c).Padding(0, 18, 10, 18).Children(func() {
			ui.Row(c).FillWidth().Padding(8, 12).Radius(12).Background(p.sidebarFill).Border(1, p.separator).Gap(10).AlignItems(ui.Center).Children(func() {
				// Breadcrumb trail
				trail := analyzer.NodeTrail(a.analyzeReport.Root, cur.Path)
				if len(trail) == 0 {
					trail = []*analyzer.Node{cur}
				}
				if len(trail) > 1 && a.analyzeViewMode != analyzeViewLarge {
					upNode := trail[len(trail)-2]
					upBtn := ui.ButtonBase(c.Key("an-up")).Label("返回上级").Size(26, 26).Radius(7).Center().Cursor(ui.CursorPointer)
					upBtn.Background(p.controlFill).Children(func() {
						symbol(c, "chevron.left", 11, p.label)
					}).OnClick(func() { a.analyzeCurPath = upNode.Path })
				}
				ui.Row(c).Grow(1).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
					if a.analyzeViewMode == analyzeViewLarge {
						label(c, fmt.Sprintf("大文件（%d）", len(a.analyzeReport.LargeFiles)), 12, p.label).FontWeight(600)
					} else {
						for i, tn := range trail {
							node := tn
							isLast := i == len(trail)-1
							if i > 0 {
								label(c, "›", 11.5, p.labelTert)
							}
							b := ui.ButtonBase(c.Key("an-cr-"+node.Path)).Label(node.Name).Height(25).Padding(0, 8).Radius(6.5).Center().Cursor(ui.CursorPointer)
							bg := ui.Transparent
							fg := p.labelSec
							if isLast {
								bg = p.accentSoft
								fg = p.accent
							} else if b.Hovered() {
								bg = p.controlFill
								fg = p.label
							}
							b.Background(bg).Children(func() {
								txt := node.Name
								if isLast && node.Bytes > 0 {
									txt = node.Name + " · " + units.BytesSI(node.Bytes)
								}
								label(c, txt, 11.5, fg).FontWeight(func() int {
									if isLast {
										return 610
									}
									return 520
								}())
							}).OnClick(func() { a.analyzeCurPath = node.Path })
						}
					}
				})

				// Compact color legend or live hovered-tile readout (Treemap mode)
				if a.analyzeViewMode == analyzeViewTreemap {
					if a.analyzeHoverName != "" {
						ui.Row(c.Key("an-hover-sync")).Gap(7).Shrink(0).AlignItems(ui.Center).Children(func() {
							label(c, a.analyzeHoverName, 11.5, p.label).FontWeight(620)
							if a.analyzeHoverPath != "" {
								ui.Text(c, a.shortPath(a.analyzeHoverPath)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelTert).MaxWidth(210).SingleLine().TruncateMiddle()
							}
							numLabel(c, units.BytesSI(a.analyzeHoverSize), 11.5, p.label).FontWeight(630)
							numLabel(c, fmt.Sprintf("%.1f%%", a.analyzeHoverPct), 10.5, p.labelSec)
						})
					} else {
						ui.Row(c.Key("an-legend")).Gap(10).Shrink(0).AlignItems(ui.Center).Children(func() {
							for _, leg := range []struct {
								name string
								col  ui.Color
							}{
								{"资源库", ui.Hex("#2563EB")},
								{"开发", ui.Hex("#0D9488")},
								{"应用", ui.Hex("#7C3AED")},
								{"媒体", ui.Hex("#D97706")},
								{"系统", ui.Hex("#64748B")},
							} {
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									ui.Box(c).Size(8, 8).Radius(2.5).Background(leg.col)
									label(c, leg.name, 10.5, p.labelSec)
								})
							}
						})
					}
				}

				// Mode switcher: Treemap / List / Large
				ui.Row(c).Padding(2.5).Radius(14).Background(p.controlFill).Gap(2).Shrink(0).AlignItems(ui.Center).Children(func() {
					for _, tab := range []struct {
						name string
						mode int
					}{{"矩形树图", analyzeViewTreemap}, {"列表", analyzeViewList}, {"大文件", analyzeViewLarge}} {
						active := a.analyzeViewMode == tab.mode
						t := tab
						b := ui.ButtonBase(c.Key(fmt.Sprintf("an-mode-%d", t.mode))).Label(t.name).Height(24).Padding(0, 10).Radius(12).Center().Cursor(ui.CursorPointer)
						bg := ui.Transparent
						fg := p.labelSec
						if active {
							bg = p.sidebarActive
							fg = p.label
						}
						b.Background(bg).Children(func() {
							label(c, t.name, 11.5, fg).FontWeight(func() int {
								if active {
									return 600
								}
								return 520
							}())
						}).OnClick(func() {
							a.analyzeViewMode = t.mode
							a.analyzeHoverName = ""
							a.analyzeHoverPath = ""
						})
					}
				})
			})
		})

		switch a.analyzeViewMode {
		case analyzeViewLarge:
			a.analyzeLargeFilesView(c, p)
		case analyzeViewList:
			a.analyzeListView(c, cur, p)
		default:
			a.analyzeTreemapView(c, cur, p)
		}
	})
}

type treemapTileNode struct {
	node    *analyzer.Node
	cat     analyzer.Category
	isOther bool
	isFree  bool
	count   int
}

func (a *app) analyzeTreemapView(c *ui.Context, cur *analyzer.Node, p macPalette) {
	if len(cur.Children) == 0 {
		emptyPane(c, "folder", cur.Name, "", p, func() {
			ui.Row(c).Gap(10).Center().Children(func() {
				if cur.Truncated && !cur.ReadOnly {
					glassPillButton(c, "an-deep-scan", "深入扫描", "magnifyingglass", true, a.job != jobIdle, p, func() { a.scanAnalyze(cur.Path) })
				}
				if !cur.ReadOnly && cur.Path != analyzer.FullDiskRootPath {
					glassPillButton(c, "an-open-finder", fileManagerName()+"显示", "folder", false, false, p, func() { mygo.Shell.OpenPath(cur.Path) })
				}
			})
		})
		return
	}

	// Build up to 16 crisp tiles; aggregate tiny tail items into a single "其他" tile.
	var tiles []treemapTileNode
	var totalBytes int64
	for _, ch := range cur.Children {
		if ch.Bytes > 0 {
			totalBytes += ch.Bytes
		}
	}
	if cur.Path == analyzer.FullDiskRootPath && a.analyzeReport.FullDisk && a.analyzeReport.DiskFree > 0 {
		totalBytes += a.analyzeReport.DiskFree
	}
	if totalBytes <= 0 {
		totalBytes = 1
	}

	var otherBytes int64
	var otherCount int
	const maxTiles = 16
	for _, ch := range cur.Children {
		if ch.Bytes <= 0 {
			continue
		}
		pct := float64(ch.Bytes) / float64(totalBytes)
		if len(tiles) >= maxTiles || (len(tiles) >= 8 && pct < 0.012) {
			otherBytes += ch.Bytes
			otherCount++
			continue
		}
		tiles = append(tiles, treemapTileNode{
			node: ch,
			cat:  analyzer.ClassifyNode(ch.Path, ch.Name, ch.ReadOnly),
		})
	}
	if otherCount > 0 && otherBytes > 0 {
		tiles = append(tiles, treemapTileNode{
			node:    &analyzer.Node{Name: fmt.Sprintf("其他 (%d 项)", otherCount), Path: cur.Path + "#other", Bytes: otherBytes, ReadOnly: true},
			cat:     analyzer.CatSystem,
			isOther: true,
			count:   otherCount,
		})
	}
	if cur.Path == analyzer.FullDiskRootPath && a.analyzeReport.FullDisk && a.analyzeReport.DiskFree > 0 {
		tiles = append(tiles, treemapTileNode{
			node:   &analyzer.Node{Name: "可用空间", Path: analyzer.FreeSpacePath, Bytes: a.analyzeReport.DiskFree, ReadOnly: true},
			cat:    analyzer.CatFree,
			isFree: true,
		})
	}

	inputs := make([]analyzer.TreemapInput, len(tiles))
	for i, t := range tiles {
		inputs[i] = analyzer.TreemapInput{Index: i, Value: float64(t.node.Bytes)}
	}
	rects := analyzer.LayoutTreemap(inputs, 16, 9.5)

	// Main Squarified Treemap stage
	var hovName, hovPath string
	var hovSize int64
	var hovPct float64

	ui.Box(c).Grow(1).MinHeight(0).Padding(0, 18, 10, 18).Children(func() {
		ui.Box(c.Key("tm-card-"+cur.Path)).Fill().Padding(7).Radius(14).Background(p.sidebarFill).Border(1, p.separator).Children(func() {
			ui.Box(c).Fill().Children(func() {
				for _, r := range rects {
					t := tiles[r.Index]
					n := t.node
					pal := treemapColorsFor(t.cat, p)
					pct := 100 * float64(n.Bytes) / float64(totalBytes)
					tip := fmt.Sprintf("%s · %s (%.1f%%)", n.Name, units.BytesSI(n.Bytes), pct)
					if !n.ReadOnly && n.Path != "" {
						tip = fmt.Sprintf("%s\n%s · %.1f%%", a.shortPath(n.Path), units.BytesSI(n.Bytes), pct)
					}

					ui.Box(c.Key("tmw-"+n.Path)).
						Absolute().
						LeftPercent(r.X).TopPercent(r.Y).
						WidthPercent(r.W).HeightPercent(r.H).
						Padding(3).Children(func() {
						tile := ui.ButtonBase(c.Key("tmt-" + n.Path)).
							Label(n.Name).
							Fill().Radius(10).Clip().
							Tooltip(tip)
						interactive := !t.isFree && (!n.ReadOnly || t.isOther)
						if interactive {
							tile.Cursor(ui.CursorPointer)
						}
						hovered := tile.Hovered()
						if hovered && !t.isFree {
							hovName = n.Name
							if !n.ReadOnly {
								hovPath = n.Path
							}
							hovSize = n.Bytes
							hovPct = pct
						}

						if t.isFree {
							tile.Background(pal.from).Border(1.2, pal.swatch.Alpha(0.38))
						} else {
							tile.LinearGradient(ui.LinearGradient{
								Angle: 140,
								Stops: []ui.GradientStop{
									{Color: pal.from, At: 0},
									{Color: pal.to, At: 1},
								},
							}).Border(1, ui.RGBA(255, 255, 255, 0.14))
						}

						large := r.W >= 18 && r.H >= 22
						medium := r.W >= 11 && r.H >= 13
						padV, padH := float32(6), float32(8)
						if large {
							padV, padH = 11, 12
						}
						tile.Padding(padV, padH).Children(func() {
							// Style 4: subtle animated brightness tint on hover (no harsh border)
							if interactive {
								hlCol := ui.Transparent
								if hovered {
									hlCol = ui.RGBA(255, 255, 255, 0.09)
								}
								ui.Box(c).Absolute().Fill().PassThrough().
									Background(tile.AnimateColor("hl", hlCol, animColor))
							}

							ui.Column(c).Fill().Justify(ui.SpaceBetween).AlignItems(ui.Start).Children(func() {
								// Top section: icon + name + optional path
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										if large && n.IsDir && strings.HasSuffix(strings.ToLower(n.Path), ".app") {
											if bmp := a.appIconForBundle(n.Path); bmp != nil {
												ui.Image(c, bmp).Size(20, 20).Radius(5)
											}
										}
										nameSz := float32(11.5)
										if large {
											nameSz = 13.5
										}
										if medium || large {
											label(c, n.Name, nameSz, pal.fg).FontWeight(650).Grow(1).MinWidth(0)
										} else if r.W >= 6 && r.H >= 9 {
											label(c, n.Name, 10.5, pal.fg).FontWeight(620).Grow(1).MinWidth(0)
										}
									})
									if large && !n.ReadOnly && n.Path != "" {
										ui.Text(c, a.shortPath(n.Path)).Font(monoFontName()).FontSize(10).TextColor(pal.subFg).SingleLine().TruncateMiddle()
									}
								})

								// Bottom section: size + pct
								if large {
									ui.Column(c).Gap(1).Children(func() {
										numLabel(c, units.BytesSI(n.Bytes), 17, pal.fg).FontWeight(700)
										numLabel(c, fmt.Sprintf("%.1f%%", pct), 10.5, pal.subFg).FontWeight(540)
									})
								} else if medium {
									ui.Row(c).Gap(5).AlignItems(ui.Baseline).Children(func() {
										numLabel(c, units.BytesSI(n.Bytes), 13, pal.fg).FontWeight(680)
										numLabel(c, fmt.Sprintf("%.0f%%", pct), 10, pal.subFg)
									})
								} else if r.W >= 7 && r.H >= 10 {
									numLabel(c, units.BytesSI(n.Bytes), 10.5, pal.fg).FontWeight(650)
								}
							})
						}).OnClick(func() {
							a.analyzeHoverName = ""
							a.analyzeHoverPath = ""
							if t.isOther {
								a.analyzeViewMode = analyzeViewList
								return
							}
							if n.ReadOnly {
								return
							}
							if n.IsDir && len(n.Children) > 0 {
								a.analyzeCurPath = n.Path
							} else if n.IsDir && n.Truncated {
								a.scanAnalyze(n.Path)
							} else {
								mygo.Shell.ShowItemInFolder(n.Path)
							}
						})
					})
				}
			})
		})
	})

	if hovName != a.analyzeHoverName || hovPath != a.analyzeHoverPath || hovSize != a.analyzeHoverSize {
		a.analyzeHoverName = hovName
		a.analyzeHoverPath = hovPath
		a.analyzeHoverSize = hovSize
		a.analyzeHoverPct = hovPct
		c.Invalidate()
	}

	// Compact bottom Large Files strip (top 3 across disk)
	if len(a.analyzeReport.LargeFiles) > 0 {
		topN := min(3, len(a.analyzeReport.LargeFiles))
		ui.Row(c).Padding(0, 18, 16, 18).Shrink(0).Children(func() {
			ui.Row(c).FillWidth().Padding(8, 12).Radius(12).Background(p.sidebarFill).Border(1, p.separator).Gap(10).AlignItems(ui.Center).Children(func() {
				label(c, "大文件", 11.5, p.labelSec).FontWeight(620).Shrink(0)
				for i := 0; i < topN; i++ {
					lf := a.analyzeReport.LargeFiles[i]
					chip := ui.ButtonBase(c.Key("tm-lf-"+lf.Path)).Label(lf.Name).
						Grow(1).Basis(0).MinWidth(0).Height(36).Padding(0, 10).Radius(8).Gap(8).
						Justify(ui.Start).AlignItems(ui.Center).Tooltip(lf.Path).Cursor(ui.CursorPointer)
					bg := p.controlFill
					if chip.Hovered() {
						bg = p.rowHover
					}
					chip.Background(bg).Border(1, p.separator).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							label(c, lf.Name, 11.5, p.label).FontWeight(580)
							ui.Text(c, a.shortPath(filepath.Dir(lf.Path))).Font(monoFontName()).FontSize(9.5).TextColor(p.labelTert).SingleLine().TruncateMiddle()
						})
						numLabel(c, units.BytesSI(lf.Bytes), 11.5, p.red).FontWeight(650).Shrink(0)
					}).OnClick(func() { mygo.Shell.ShowItemInFolder(lf.Path) })
				}
				allBtn := ui.ButtonBase(c.Key("tm-lf-all")).Label("全部大文件").Height(30).Padding(0, 10).Radius(8).Center().Shrink(0).Cursor(ui.CursorPointer)
				allBtn.Background(p.controlFill).Children(func() {
					label(c, "全部", 11.5, p.accent).FontWeight(580)
				}).OnClick(func() { a.analyzeViewMode = analyzeViewLarge })
			})
		})
	}
}

func (a *app) analyzeListView(c *ui.Context, cur *analyzer.Node, p macPalette) {
	if len(cur.Children) == 0 {
		emptyPane(c, "folder", cur.Name, "", p, func() {
			ui.Row(c).Gap(10).Center().Children(func() {
				if cur.Truncated && !cur.ReadOnly {
					glassPillButton(c, "an-deep-scan", "深入扫描", "magnifyingglass", true, a.job != jobIdle, p, func() { a.scanAnalyze(cur.Path) })
				}
				if !cur.ReadOnly && cur.Path != analyzer.FullDiskRootPath {
					glassPillButton(c, "an-open-finder", fileManagerName()+"显示", "folder", false, false, p, func() { mygo.Shell.OpenPath(cur.Path) })
				}
			})
		})
		return
	}

	var maxBytes int64
	if len(cur.Children) > 0 {
		maxBytes = cur.Children[0].Bytes
	}

	ui.List(c.Key("an-tree-"+cur.Path), &a.analyzeList, len(cur.Children), func(i int) {
		ch := cur.Children[i]
		pct := float64(0)
		if cur.Bytes > 0 {
			pct = 100 * float64(ch.Bytes) / float64(cur.Bytes)
		}
		ui.Box(c.Key("anw-"+ch.Path)).Padding(1, 14).Children(func() {
			r := ui.Row(c.Key("anr-"+ch.Path)).Height(52).Padding(0, 12).Radius(10).Gap(10).AlignItems(ui.Center)
			_, checked := a.analyzeSelected[ch.Path]
			if checked {
				r.Background(p.rowSelected)
			} else if r.Hovered() {
				r.Background(p.rowHover)
			}
			r.Children(func() {
				sel := checked
				ui.Checkbox(c.Key("anchk-"+ch.Path), &sel, "").Disabled(ch.ReadOnly).OnChange(func() {
					if sel {
						a.analyzeSelected[ch.Path] = ch.Bytes
					} else {
						delete(a.analyzeSelected, ch.Path)
					}
				})
				var appBmp *ui.Bitmap
				if ch.IsDir && strings.HasSuffix(strings.ToLower(ch.Path), ".app") {
					appBmp = a.appIconForBundle(ch.Path)
				}
				if appBmp != nil {
					ui.Box(c).Size(22, 22).Shrink(0).Center().Children(func() {
						ui.Image(c, appBmp).Size(22, 22).Radius(5)
					})
				} else {
					ico := "doc"
					icoCol := p.labelSec
					if ch.ReadOnly {
						ico = "lock.shield"
					} else if ch.IsDir {
						ico = "folder.fill"
						icoCol = p.accent
					}
					ui.Box(c).Size(22, 22).Shrink(0).Center().Children(func() {
						symbol(c, ico, 15, icoCol)
					})
				}

				clickBtn := ui.ButtonBase(c.Key("anc-"+ch.Path)).Label(ch.Name).
					Grow(1).MinWidth(0).Height(46).Justify(ui.Start).AlignItems(ui.Center).
					Disabled(ch.ReadOnly).Cursor(ui.CursorPointer)
				clickBtn.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							label(c, ch.Name, 13, p.label).FontWeight(560)
							if ch.ReadOnly {
								pillBadge(c, "只读", p.labelSec, p.controlFill)
							} else if ch.IsDir && len(ch.Children) > 0 {
								numLabel(c, fmt.Sprintf("%d 项", len(ch.Children)), 10.5, p.labelTert)
							}
						})
						ratio := float32(2)
						if maxBytes > 0 {
							ratio = float32(math.Max(2, 100*float64(ch.Bytes)/float64(maxBytes)))
						}
						ui.Box(c).Height(4).FillWidth().Radius(2).Background(p.label.Alpha(0.08)).Clip().Children(func() {
							ui.Box(c).Height(4).Radius(2).WidthPercent(ratio).Background(p.accent.Alpha(0.8))
						})
					})
				}).OnClick(func() {
					if ch.IsDir && len(ch.Children) > 0 {
						a.analyzeCurPath = ch.Path
					} else if ch.IsDir && ch.Truncated {
						a.scanAnalyze(ch.Path)
					} else {
						mygo.Shell.ShowItemInFolder(ch.Path)
					}
				})

				ui.Column(c).Width(94).Shrink(0).AlignItems(ui.End).Gap(1).Children(func() {
					numLabel(c, units.BytesSI(ch.Bytes), 12.5, p.label).FontWeight(600)
					numLabel(c, fmt.Sprintf("%.1f%%", pct), 10.5, p.labelTert)
				})

				if !ch.ReadOnly {
					fb := ui.ButtonBase(c.Key("anf-"+ch.Path)).Size(28, 28).Radius(7).Center().Tooltip(fileManagerName() + "显示").Cursor(ui.CursorPointer)
					fb.Children(func() { symbol(c, "arrow.up.right.square", 13, p.labelSec) }).
						OnClick(func() { mygo.Shell.ShowItemInFolder(ch.Path) })

					del := ui.ButtonBase(c.Key("and-"+ch.Path)).Size(28, 28).Radius(7).Center().Tooltip("删除").Cursor(ui.CursorPointer)
					del.Background(func() ui.Color {
						if del.Hovered() {
							return p.redSoft
						}
						return ui.Transparent
					}()).Children(func() {
						symbol(c, "trash", 12.5, p.red)
					}).OnClick(func() {
						a.analyzeDelTarget = ch.Path
						a.analyzeDelSize = ch.Bytes
						a.confirmPerm = false
						a.confirmKind = confirmAnalyzeDelete
					})
				} else {
					ui.Box(c).Width(66)
				}
			})
		})
	}).Grow(1).Padding(2, 0, 24, 0)
}

func (a *app) analyzeLargeFilesView(c *ui.Context, p macPalette) {
	files := a.analyzeReport.LargeFiles
	if len(files) == 0 {
		emptyPane(c, "doc.text.magnifyingglass", "暂无大于 10 MB 的文件", "", p, nil)
		return
	}
	maxBytes := files[0].Bytes
	ui.List(c.Key("an-large"), nil, len(files), func(i int) {
		lf := files[i]
		ui.Box(c.Key("lfw-"+lf.Path)).Padding(1, 14).Children(func() {
			r := ui.Row(c.Key("lfr-"+lf.Path)).Height(56).Padding(0, 12).Radius(10).Gap(10).AlignItems(ui.Center)
			_, checked := a.analyzeSelected[lf.Path]
			if checked {
				r.Background(p.rowSelected)
			} else if r.Hovered() {
				r.Background(p.rowHover)
			}
			r.Children(func() {
				sel := checked
				ui.Checkbox(c.Key("lfchk-"+lf.Path), &sel, "").OnChange(func() {
					if sel {
						a.analyzeSelected[lf.Path] = lf.Bytes
					} else {
						delete(a.analyzeSelected, lf.Path)
					}
				})
				symbol(c, "doc.fill", 14, p.amber)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					label(c, lf.Name, 13, p.label).FontWeight(560)
					ui.Text(c, a.shortPath(lf.Path)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle().Tooltip(lf.Path)
				})
				ui.Column(c).Width(94).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
					numLabel(c, units.BytesSI(lf.Bytes), 12.5, p.label).FontWeight(600)
					ratio := float32(math.Max(6, 100*float64(lf.Bytes)/float64(maxBytes)))
					ui.Box(c).Width(74).Height(3).Radius(1.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
						ui.Box(c).Height(3).Radius(1.5).WidthPercent(ratio).Background(p.amber)
					})
				})
				fb := ui.ButtonBase(c.Key("lff-"+lf.Path)).Size(28, 28).Radius(7).Center().Tooltip("在" + fileManagerName() + "中显示").Cursor(ui.CursorPointer)
				fb.Children(func() { symbol(c, "arrow.up.right.square", 13, p.labelSec) }).
					OnClick(func() { mygo.Shell.ShowItemInFolder(lf.Path) })
				del := ui.ButtonBase(c.Key("lfd-"+lf.Path)).Size(28, 28).Radius(7).Center().Tooltip("删除或移入" + trashName()).Cursor(ui.CursorPointer)
				del.Children(func() { symbol(c, "trash", 12.5, p.red) }).OnClick(func() {
					a.analyzeDelTarget = lf.Path
					a.analyzeDelSize = lf.Bytes
					a.confirmPerm = false
					a.confirmKind = confirmAnalyzeDelete
				})
			})
		})
	}).Grow(1).Padding(2, 0, 24, 0)
}

// --- 5. System Optimizer (mo optimize) ---

func (a *app) optimizeWorkspace(c *ui.Context, p macPalette) {
	if !a.optDiagnosed {
		optDesc := "检查 DNS 缓存、QuickLook 缩略图、LaunchServices、SQLite 数据库、本地快照与已挂载映像状态。"
		if isWindows() {
			optDesc = "检查 DNS 缓存、资源管理器图标与缩略图、失效启动项、Windows Update / 传递优化缓存、字体缓存、浏览器 SQLite 数据库与磁盘健康状态。"
		}
		emptyPane(c, "bolt.shield", "系统维护与服务优化", optDesc, p, func() {
			glassPillButton(c, "empty-opt-diag", "开始系统诊断", "stethoscope", true, a.job != jobIdle, p, a.diagnoseOptimize)
		})
		return
	}

	ui.Scroll(c.Key("opt-scroll")).Fill().Padding(62, 20, 92, 20).ScrollbarInsets(58, 0, 16, 0).Children(func() {
		ui.Column(c).Gap(10).Children(func() {
			// Summary banner
			readyCnt, skipCnt := 0, 0
			for _, t := range a.optTasks {
				if t.CanRun {
					readyCnt++
				} else {
					skipCnt++
				}
			}
			ui.Row(c).Padding(12, 16).Radius(12).Background(p.sidebarFill).Border(1, p.separator).Gap(12).AlignItems(ui.Center).Children(func() {
				symbol(c, "bolt.shield.fill", 18, p.accent)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					label(c, fmt.Sprintf("诊断就绪：%d 项可执行 · %d 项自动跳过", readyCnt, skipCnt), 13, p.label).FontWeight(600)
					optBannerNote := "所有需管理员权限的维护命令将合并为一次 macOS 授权弹窗；受 ~/.config/mole/optimize_whitelist 排除的任务不会执行。"
					if isWindows() {
						optBannerNote = "所有需管理员权限的维护命令将合并为一次 Windows UAC 授权弹窗；受 ~/.config/mole/optimize_whitelist 排除的任务不会执行。"
					}
					label(c, optBannerNote, 11.5, p.labelSec)
				})
			})

			for i := range a.optTasks {
				t := &a.optTasks[i]
				card := ui.Row(c.Key("opt-"+t.ID)).Padding(12, 14).Radius(11).Gap(12).AlignItems(ui.Center).Border(1, p.separator)
				if t.Selected && t.CanRun {
					card.Background(p.rowSelected)
				} else {
					card.Background(p.sidebarFill)
				}
				card.Children(func() {
					sel := t.Selected
					ui.Checkbox(c.Key("ochk-"+t.ID), &sel, "").
						Disabled(!t.CanRun || a.job != jobIdle).
						OnChange(func() { t.Selected = sel })

					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
							label(c, t.Name, 13, p.label).FontWeight(590)
							pillBadge(c, t.Group, p.labelSec, p.controlFill)
							if t.NeedsAdmin {
								pillBadge(c, "需管理员授权", p.amber, p.amberSoft)
							}
						})
						label(c, t.Summary, 11.5, p.labelSec)
						if t.Note != "" {
							noteCol := p.labelTert
							if t.Status == "失败" {
								noteCol = p.red
							} else if t.Status == "已完成" {
								noteCol = p.green
							} else if t.Status == "建议执行" {
								noteCol = p.accent
							}
							label(c, t.Note, 11, noteCol).FontWeight(520)
						}
					})

					stFg, stBg := p.labelSec, p.controlFill
					switch t.Status {
					case "建议执行":
						stFg, stBg = p.accent, p.accentSoft
					case "已完成":
						stFg, stBg = p.green, p.greenSoft
					case "失败":
						stFg, stBg = p.red, p.redSoft
					case "已跳过", "已排除":
						stFg, stBg = p.amber, p.amberSoft
					}
					pillBadge(c, t.Status, stFg, stBg)
				})
			}
		})
	})
}

// --- 6. App Slimmer (mo slim) ---

func (a *app) slimWorkspace(c *ui.Context, p macPalette) {
	if !a.slimScanned {
		emptyPane(c, "arrow.down.right.and.arrow.up.left", "Universal 通用应用架构瘦身", "在 Apple Silicon Mac 上移除通用应用内未使用的 Intel (x86_64) 二进制代码。采用克隆瘦身 + codesign 严格校验 + 原应用移入废纸篓保护机制。", p, func() {
			glassPillButton(c, "empty-slim-scan", "扫描可瘦身应用", "viewfinder", true, a.job != jobIdle, p, a.scanSlim)
		})
		return
	}

	ui.Scroll(c.Key("slim-scroll")).Fill().Padding(62, 20, 92, 20).ScrollbarInsets(58, 0, 16, 0).Children(func() {
		ui.Column(c).Gap(12).Children(func() {
			if !a.slimResult.IsAppleSilicon {
				ui.Row(c).Padding(12, 16).Radius(12).Background(p.amberSoft).Gap(10).AlignItems(ui.Center).Children(func() {
					symbol(c, "exclamationmark.triangle.fill", 16, p.amber)
					label(c, "当前为 Intel Mac，应用瘦身仅支持在 Apple Silicon (arm64) 设备上执行。", 12.5, p.amber).FontWeight(560)
				})
			}

			if len(a.slimResult.Candidates) == 0 {
				ui.Row(c).Padding(20).Radius(12).Background(p.sidebarFill).Border(1, p.separator).Center().Children(func() {
					label(c, "未发现满足 Developer ID 签名且可安全瘦身的 Universal 通用应用。", 12.5, p.labelSec)
				})
			} else {
				label(c, fmt.Sprintf("可安全瘦身的应用 (%d)", len(a.slimResult.Candidates)), 12, p.labelSec).FontWeight(600)
				for i := range a.slimResult.Candidates {
					cand := &a.slimResult.Candidates[i]
					card := ui.Row(c.Key("slim-"+cand.Path)).Padding(12, 14).Radius(11).Gap(12).AlignItems(ui.Center).Border(1, p.separator)
					if cand.Selected {
						card.Background(p.rowSelected)
					} else {
						card.Background(p.sidebarFill)
					}
					card.Children(func() {
						sel := cand.Selected
						ui.Checkbox(c.Key("schk-"+cand.Path), &sel, "").
							Disabled(!a.slimResult.IsAppleSilicon || cand.Running || a.job != jobIdle).
							OnChange(func() { cand.Selected = sel })
						appIconBox(c, a.appIconForBundle(cand.Path), 34, 8, "app.dashed", 15, p.labelSec, p.controlFill)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								label(c, cand.Name, 13, p.label).FontWeight(600)
								pillBadge(c, fmt.Sprintf("%d 个通用二进制", len(cand.FatBinaries)), p.labelSec, p.controlFill)
								if cand.Running {
									pillBadge(c, "运行中 · 请先退出", p.amber, p.amberSoft)
								}
							})
							ui.Text(c, a.shortPath(cand.Path)).Font("Menlo").FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle()
						})
						ui.Column(c).AlignItems(ui.End).Gap(2).Children(func() {
							numLabel(c, "可省 "+units.BytesSI(cand.ReclaimBytes), 12.5, p.accent).FontWeight(620)
							numLabel(c, "总计 "+units.BytesSI(cand.TotalBytes), 10.5, p.labelTert)
						})
					})
				}
			}

			if len(a.slimResult.Skipped) > 0 {
				label(c, fmt.Sprintf("出于签名与安全策略已自动排除的通用应用 (%d)", len(a.slimResult.Skipped)), 11.5, p.labelTert).FontWeight(600).Margin(8, 0, 0, 0)
				for _, sk := range a.slimResult.Skipped {
					ui.Row(c.Key("slim-sk-"+sk.Path)).Padding(9, 12).Radius(9).Background(p.controlFill).Gap(10).AlignItems(ui.Center).Children(func() {
						appIconBox(c, a.appIconForBundle(sk.Path), 22, 5, "app.dashed", 11.5, p.labelTert, p.sidebarFill)
						label(c, sk.Name, 12, p.labelSec).FontWeight(550).Grow(1).MinWidth(0)
						pillBadge(c, sk.SkippedReason, p.labelSec, p.sidebarFill)
						numLabel(c, units.BytesSI(sk.ReclaimBytes), 11, p.labelTert)
					})
				}
			}
		})
	})
}

// --- 7. Live System Status Dashboard (mo status) ---

func (a *app) statusWorkspace(c *ui.Context, p macPalette) {
	if !a.statusHasSnap {
		emptyPane(c, "gauge.with.dots.needle.67percent", "正在采集系统实时状态…", "获取 CPU、内存、磁盘、网络、电池与进程健康数据。", p, nil)
		return
	}
	s := a.statusSnap
	scoreCol, scoreLabel := healthTone(s.HealthScore, p)
	alertCnt := len(s.HighCPUAlerts)
	if s.ZombieCount > 0 {
		alertCnt++
	}

	ui.Scroll(c.Key("status-scroll")).Fill().Padding(62, 20, 32, 20).ScrollbarInsets(58, 0, 16, 0).Children(func() {
		ui.Column(c).Gap(14).Children(func() {
			// Hero Health Banner
			ui.Row(c).Padding(16, 20).Radius(14).Background(p.sidebarFill).Border(1, p.separator).Gap(18).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(64, 64).Radius(32).Background(scoreCol.Alpha(0.14)).Border(2, scoreCol).Center().Children(func() {
					rollingNum(c, "st-score", fmt.Sprintf("%d", s.HealthScore), 24, scoreCol).FontWeight(720)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						label(c, s.HostName, 16, p.label).FontWeight(650)
						pillBadge(c, scoreLabel, scoreCol, scoreCol.Alpha(0.15))
						if alertCnt > 0 {
							pillBadge(c, fmt.Sprintf("%d 项提示", alertCnt), p.amber, p.amberSoft)
						}
					})
					label(c, fmt.Sprintf("%s · %s · %d 逻辑核心", s.Chip, s.OSVersion, s.LogicalCPU), 12, p.labelSec)
					numLabel(c, fmt.Sprintf("平均负载 %.2f / %.2f / %.2f · 已运行 %s", s.LoadAvg[0], s.LoadAvg[1], s.LoadAvg[2], s.Uptime), 11.5, p.labelTert)
				})
			})

			// 2x2 Live Telemetry Grid (CPU/GPU/Thermal, Memory/Swap, Disk/IO/SMART, Network/Battery)
			ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
				cpuSub := fmt.Sprintf("负载 %.2f / %.2f / %.2f · 温控 %s", s.LoadAvg[0], s.LoadAvg[1], s.LoadAvg[2], s.ThermalStatus)
				if s.GPUAvailable {
					cpuSub = fmt.Sprintf("GPU %.0f%% · 负载 %.2f · 温控 %s", s.GPUUtilPct, s.LoadAvg[0], s.ThermalStatus)
				}
				a.statusMetricCard(c, "CPU 与 GPU", "cpu", fmt.Sprintf("%.1f%%", s.CPUPct),
					cpuSub,
					float32(s.CPUPct), usageColor(s.CPUPct, p), p)
				a.statusMetricCard(c, "内存使用", "memorychip", fmt.Sprintf("%.1f%%", s.MemUsedPct),
					fmt.Sprintf("%s / %s · Swap %s", units.BytesRAM(int64(s.MemUsed)), units.BytesRAM(int64(s.MemTotal)), units.BytesRAM(int64(s.SwapUsed))),
					float32(s.MemUsedPct), usageColor(s.MemUsedPct, p), p)
			})

			ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
				diskSub := fmt.Sprintf("可用 %s · 读 %s/s 写 %s/s · SMART %s",
					units.BytesSI(int64(s.DiskFree)), units.BytesSI(int64(s.DiskReadRate)), units.BytesSI(int64(s.DiskWriteRate)), s.DiskSMART)
				a.statusMetricCard(c, "磁盘容量与 I/O", "internaldrive", fmt.Sprintf("%.1f%%", s.DiskUsedPct),
					diskSub,
					float32(s.DiskUsedPct), usageColor(s.DiskUsedPct, p), p)

				a.statusNetPowerCard(c, s, p)
			})

			// High-CPU alert or Zombie process diagnostic banner (read-only, matching mo status)
			if len(s.HighCPUAlerts) > 0 || s.ZombieCount > 0 {
				ui.Row(c).Padding(12, 16).Radius(12).Background(p.amberSoft).Gap(10).AlignItems(ui.Center).Children(func() {
					symbol(c, "exclamationmark.triangle.fill", 15, p.amber)
					var parts []string
					if len(s.HighCPUAlerts) > 0 {
						parts = append(parts, fmt.Sprintf("高 CPU 告警：%s (%.0f%%)", s.HighCPUAlerts[0].Name, s.HighCPUAlerts[0].CPUPct))
					}
					if s.ZombieCount > 0 {
						zmsg := fmt.Sprintf("检测到 %d 个僵尸进程（只读诊断）", s.ZombieCount)
						if len(s.ZombieParents) > 0 {
							zmsg += fmt.Sprintf(" · 父进程 %s(%d)", s.ZombieParents[0].Name, s.ZombieParents[0].Count)
						}
						parts = append(parts, zmsg)
					}
					label(c, strings.Join(parts, "  |  "), 12, p.amber).FontWeight(560).Grow(1).MinWidth(0)
				})
			}

			// Top Processes Card
			ui.Column(c).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(8).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					label(c, "高占用进程 Top 8", 13, p.label).FontWeight(620)
					ui.Spacer(c)
					numLabel(c, fmt.Sprintf("僵尸进程：%d", s.ZombieCount), 11, p.labelTert)
				})
				for _, proc := range s.TopProcs {
					ui.Row(c).Height(30).Gap(10).AlignItems(ui.Center).Children(func() {
						numLabel(c, fmt.Sprintf("%d", proc.PID), 11, p.labelTert).Width(54)
						appIconBox(c, a.appIconForProcess(proc.Name), 20, 4.5, "terminal", 10.5, p.labelTert, p.controlFill)
						label(c, proc.Name, 12, p.label).FontWeight(540).Grow(1).MinWidth(0)
						barCol := p.accent
						if proc.HighCPU {
							barCol = p.amber
						}
						ui.Box(c).Width(90).Height(4).Radius(2).Background(p.label.Alpha(0.08)).Clip().Children(func() {
							ui.Box(c).Height(4).Radius(2).WidthPercent(float32(min(100, proc.CPUPct))).Background(barCol)
						})
						numLabel(c, fmt.Sprintf("%.1f%% CPU", proc.CPUPct), 11.5, barCol).Width(88).Shrink(0).TextAlign(ui.End).FontWeight(580)
						numLabel(c, fmt.Sprintf("%.1f%% MEM", proc.MemPct), 11, p.labelSec).Width(72).Shrink(0).TextAlign(ui.End)
					})
				}
			})
		})
	})
}

// healthTone maps the 0-100 health score to its color and label; the sidebar badge
// and the status hero share it so they can never disagree.
func healthTone(score int, p macPalette) (ui.Color, string) {
	switch {
	case score < 65:
		return p.red, "负载偏高"
	case score < 85:
		return p.amber, "轻度繁忙"
	}
	return p.green, "健康良好"
}

// usageColor escalates a utilisation bar as it approaches capacity.
func usageColor(pct float64, p macPalette) ui.Color {
	switch {
	case pct >= 90:
		return p.red
	case pct >= 75:
		return p.amber
	}
	return p.accent
}

// batteryColor follows the charge level; a low battery that is charging is a caution, not an alarm.
func batteryColor(pct int, charging bool, p macPalette) ui.Color {
	switch {
	case pct <= 20 && !charging:
		return p.red
	case pct <= 40:
		return p.amber
	}
	return p.green
}

// statusNetPowerCard keeps network throughput and battery charge as two separately
// labelled readings: the bar belongs to the battery and says so.
func (a *app) statusNetPowerCard(c *ui.Context, s status.Snapshot, p macPalette) {
	ui.Column(c).Grow(1).Basis(0).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(8).Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			symbol(c, "network", 13.5, p.accent)
			label(c, "网络与电源", 12, p.labelSec).FontWeight(580)
		})
		numLabel(c, fmt.Sprintf("↓ %s/s · ↑ %s/s", units.BytesSI(int64(s.NetRxRate)), units.BytesSI(int64(s.NetTxRate))), 19, p.label).FontWeight(670)
		if !s.BatteryPresent {
			numLabel(c, "实时活动网卡吞吐 · 未检测到电池", 11, p.labelTert)
			return
		}
		battCol := batteryColor(s.BatteryPct, s.BatteryCharging, p)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			label(c, "电池", 11, p.labelSec).FontWeight(560).Shrink(0)
			ui.Box(c).Height(5).Grow(1).MinWidth(0).Radius(2.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
				ui.Box(c).Height(5).Radius(2.5).WidthPercent(float32(min(100, max(2, s.BatteryPct)))).Background(battCol)
			})
			numLabel(c, fmt.Sprintf("%d%%", s.BatteryPct), 11, battCol).FontWeight(620).Shrink(0)
		})
		numLabel(c, fmt.Sprintf("%s · 循环 %d 次", s.BatteryState, s.BatteryCycles), 11, p.labelTert)
	})
}

func (a *app) statusMetricCard(c *ui.Context, title, icon, value, sub string, pct float32, barCol ui.Color, p macPalette) {
	ui.Column(c).Grow(1).Basis(0).Padding(14, 16).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(8).Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			symbol(c, icon, 13.5, barCol)
			label(c, title, 12, p.labelSec).FontWeight(580)
		})
		numLabel(c, value, 19, p.label).FontWeight(670)
		if pct > 0 {
			ui.Box(c).Height(5).FillWidth().Radius(2.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
				ui.Box(c).Height(5).Radius(2.5).WidthPercent(min(100, max(2, pct))).Background(barCol)
			})
		}
		numLabel(c, sub, 11, p.labelTert)
	})
}
