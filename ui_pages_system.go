package main

import (
	"clearspace/internal/analyzer"
	"clearspace/internal/status"
	"clearspace/internal/units"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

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

// Treemap categories: one flat tone each, deep enough to carry white text.
var (
	tileBlue  = ui.Hex("#2A4796")
	tileTeal  = ui.Hex("#1F6F68")
	tilePlum  = ui.Hex("#6E2F60")
	tileOchre = ui.Hex("#A26414")
	tileUmber = ui.Hex("#5F4B38")
)

func treemapFlat(pig ui.Color) treemapPalette {
	return treemapPalette{
		from: pig, to: pig, // flat: one tone per category
		fg: ivoryColor, subFg: ivoryColor.Alpha(0.82),
		swatch: pig,
	}
}

func treemapColorsFor(cat analyzer.Category, p macPalette) treemapPalette {
	switch cat {
	case analyzer.CatDev:
		return treemapFlat(tileTeal)
	case analyzer.CatApp:
		return treemapFlat(tilePlum)
	case analyzer.CatMedia:
		return treemapFlat(tileOchre)
	case analyzer.CatSystem:
		return treemapFlat(tileUmber)
	case analyzer.CatFree:
		// Free space is left as bare ground: the blank the app is named for.
		return treemapPalette{
			from: p.label.Alpha(0.045), to: p.label.Alpha(0.045),
			fg: p.label, subFg: p.labelSec,
			swatch: p.labelTert,
		}
	default: // CatLibrary
		return treemapFlat(tileBlue)
	}
}

// analyzeCats names the treemap's categories in the order of analyzer.Category.
var analyzeCats = [analyzer.CatFree]struct {
	name string
	tone ui.Color
}{
	{"资源库", tileBlue},
	{"开发", tileTeal},
	{"应用", tilePlum},
	{"媒体", tileOchre},
	{"系统", tileUmber},
}

// analyzeShares is what one folder's children add up to, by category. It is
// kept between frames: a folder can hold thousands of children.
type analyzeShares struct {
	node  *analyzer.Node
	bytes int64
	kids  int
	sums  [analyzer.CatFree]int64
}

func (a *app) sharesOf(cur *analyzer.Node) [analyzer.CatFree]int64 {
	sh := &a.analyzeShares
	if sh.node != cur || sh.bytes != cur.Bytes || sh.kids != len(cur.Children) {
		*sh = analyzeShares{node: cur, bytes: cur.Bytes, kids: len(cur.Children)}
		for _, ch := range cur.Children {
			if ch.Bytes <= 0 {
				continue
			}
			if cat := analyzer.ClassifyNode(ch.Path, ch.Name, ch.ReadOnly); cat < analyzer.CatFree {
				sh.sums[cat] += ch.Bytes
			}
		}
	}
	return sh.sums
}

// analyzeWhole is what a folder is measured against: the disk when the scan
// knows it, otherwise everything the scan covered. used is how much of it is taken.
func (a *app) analyzeWhole() (whole, used int64, disk bool) {
	rep := a.analyzeReport
	if rep.DiskTotal > 0 {
		return rep.DiskTotal, rep.DiskTotal - rep.DiskFree, true
	}
	if rep.Root != nil && rep.Root.Bytes > 0 {
		return rep.Root.Bytes, rep.Root.Bytes, false
	}
	return 1, 1, false
}

func (a *app) analyzeWorkspace(c *ui.Context, p macPalette) {
	if !a.analyzeScanned {
		a.heroPane(c, p, hero{
			key: "empty-an-scan", disk: true, title: "磁盘分析", cta: "扫描", name: "扫描磁盘",
			body: "一次性扫描整块磁盘并绘出空间分布图。磁盘较大时需要一些时间，扫描期间无法同时执行其他任务。",
			job:  jobAnalyzeScan, start: func() { a.scanAnalyze(analyzer.FullDiskRootPath) },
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

	// The view switch sits in the sub bar (see analyzeModeTabs). The page itself
	// is a figure with the way here, one bar for the whole disk, and the view.
	arrive(c, ui.Column(c.Key("analyze-results"))).Fill().Children(func() {
		ui.Box(c).Height(contentTop).Shrink(0)
		a.analyzeMasthead(c, cur, p)
		switch a.analyzeViewMode {
		case analyzeViewLarge:
			a.analyzeLargeFilesView(c, p)
		case analyzeViewList:
			a.analyzeBar(c, cur, p)
			a.analyzeListView(c, cur, p)
		default:
			a.analyzeBar(c, cur, p)
			a.analyzeTreemapView(c, cur, p)
		}
	})
}

// analyzeModeTabs are the analyzer's views, written like the page tabs of the
// other sections: the section has one page, so its views take their place.
func (a *app) analyzeModeTabs(c *ui.Context, p macPalette) {
	ui.Row(c.Key("an-modes")).Gap(20).Shrink(0).AlignItems(ui.Center).Children(func() {
		for _, tab := range []struct {
			name string
			mode int
		}{{"矩形树图", analyzeViewTreemap}, {"列表", analyzeViewList}, {"大文件", analyzeViewLarge}} {
			active := a.analyzeViewMode == tab.mode
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("an-mode-%d", tab.mode))).Label(tab.name).
				Height(28).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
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
				label(c, tab.name, 13.5, fg).FontWeight(weight)
				if n := len(a.analyzeReport.LargeFiles); tab.mode == analyzeViewLarge && n > 0 {
					monoLabel(c, fmt.Sprint(n), 10.5, p.labelTert)
				}
			}).OnClick(func() {
				a.analyzeViewMode = tab.mode
				a.analyzeHoverName = ""
				a.analyzeHoverPath = ""
			})
		}
	})
}

// analyzeMasthead is the page's one large figure: the size of the folder in
// view, followed by the way to it, with its share of the disk at the far end.
func (a *app) analyzeMasthead(c *ui.Context, cur *analyzer.Node, p macPalette) {
	rep := a.analyzeReport
	ui.Row(c.Key("an-masthead")).Shrink(0).Height(mastheadH).Padding(2, 26, 12, 26).Gap(10).AlignItems(ui.End).Children(func() {
		note := func(s string) {
			ui.Box(c).Shrink(0).Padding(0, 0, 6, 0).Children(func() { monoLabel(c, s, 11.5, p.labelTert) })
		}
		if a.analyzeViewMode == analyzeViewLarge {
			var sum int64
			for _, lf := range rep.LargeFiles {
				sum += lf.Bytes
			}
			rollingFigure(c, "an-total", units.BytesSI(sum), 30, p.label).Shrink(0)
			ui.Spacer(c)
			note(fmt.Sprintf("%d 个大于 10 MB 的文件", len(rep.LargeFiles)))
			return
		}

		trail := analyzer.NodeTrail(rep.Root, cur.Path)
		if len(trail) == 0 {
			trail = []*analyzer.Node{cur}
		}
		if len(trail) > 1 {
			up := trail[len(trail)-2]
			ui.Box(c).Shrink(0).Padding(0, 0, 4, 0).Children(func() {
				quietButton(c, "an-up", "返回上级", "chevron.left", "", false, p, func() { a.analyzeCurPath = up.Path })
			})
		}
		rollingFigure(c, "an-total", units.BytesSI(cur.Bytes), 30, p.label).Shrink(0)

		// A long way here keeps its two ends: the disk, then the last two folders.
		shown, cut := trail, -1
		if len(trail) > 4 {
			shown, cut = []*analyzer.Node{trail[0], trail[len(trail)-2], trail[len(trail)-1]}, 1
		}
		ui.Row(c.Key("an-crumbs")).Grow(1).MinWidth(0).Clip().Padding(0, 0, 3, 0).Gap(1).AlignItems(ui.Center).Children(func() {
			for i, node := range shown {
				last := i == len(shown)-1
				if i > 0 {
					label(c, "›", 12, p.labelTert).Shrink(0)
				}
				if i == cut {
					label(c, "…", 12, p.labelTert).Shrink(0)
					label(c, "›", 12, p.labelTert).Shrink(0)
				}
				b := ui.ButtonBase(c.Key("an-cr-"+node.Path)).Label(node.Name).Height(24).Padding(0, 6).Radius(12).Center().Shrink(0)
				fg, weight := p.labelSec, 520
				if last {
					fg, weight = p.label, 620
				} else {
					b.Cursor(ui.CursorPointer)
					if b.Hovered() {
						fg = p.label
						b.Background(p.controlFill)
					}
				}
				b.Children(func() {
					label(c, node.Name, 12.5, fg).FontWeight(weight).MaxWidth(220)
				}).OnClick(func() { a.analyzeCurPath = node.Path })
			}
		})

		whole, _, disk := a.analyzeWhole()
		switch {
		case cur == rep.Root && disk:
			note(fmt.Sprintf("共 %s · 已用 %.0f%%", units.BytesSI(whole), 100*float64(cur.Bytes)/float64(whole)))
		case cur == rep.Root:
			note(fmt.Sprintf("%d 项", len(cur.Children)))
		case disk:
			note(fmt.Sprintf("占磁盘 %.1f%% · %d 项", 100*float64(cur.Bytes)/float64(whole), len(cur.Children)))
		default:
			note(fmt.Sprintf("占扫描范围 %.1f%% · %d 项", 100*float64(cur.Bytes)/float64(whole), len(cur.Children)))
		}
	})
}

// swatchTone lifts a tile colour where it has to read as a small mark on the
// dark ground rather than carry white text.
func swatchTone(col ui.Color, p macPalette) ui.Color {
	if p.dark {
		return col.Mix(ivoryColor, 0.3)
	}
	return col
}

// analyzeBar is the whole disk in one line: the folder in view by category,
// the rest of what is used in grey, and what is free left blank. Under it the
// categories are named with their sizes, or the tile under the pointer is.
func (a *app) analyzeBar(c *ui.Context, cur *analyzer.Node, p macPalette) {
	sums := a.sharesOf(cur)
	whole, used, disk := a.analyzeWhole()
	rest := max(0, used-cur.Bytes)

	ui.Column(c).Shrink(0).Padding(0, 26, 10, 26).Gap(9).Children(func() {
		bar := ui.Box(c.Key("an-bar-" + cur.Path)).FillWidth().Height(8)
		fill := grown(c, bar, "fill", 1, animArc)
		bar.Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Clip(r, 4, func() {
				pt.Fill(r, p.label.Alpha(0.07), 0)
				x := r.X
				seg := func(bytes int64, col ui.Color) {
					if bytes <= 0 {
						return
					}
					w := max(3, float32(float64(bytes)/float64(whole))*r.W) * fill
					pt.Fill(ui.Rect{X: x, Y: r.Y, W: max(1, w-1.5), H: r.H}, col, 0)
					x += w
				}
				for i, sum := range sums {
					seg(sum, swatchTone(analyzeCats[i].tone, p))
				}
				seg(rest, p.label.Alpha(0.18))
			})
		})

		if a.analyzeViewMode == analyzeViewTreemap && a.analyzeHoverName != "" {
			ui.Row(c.Key("an-hover-sync")).FillWidth().Height(18).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(2.5).Shrink(0).Background(swatchTone(analyzeCats[min(a.analyzeHoverCat, analyzer.CatSystem)].tone, p))
				label(c, a.analyzeHoverName, 11.5, p.label).FontWeight(620).Shrink(0).MaxWidth(280)
				numLabel(c, units.BytesSI(a.analyzeHoverSize), 11.5, p.label).FontWeight(630).Shrink(0)
				numLabel(c, fmt.Sprintf("%.1f%%", a.analyzeHoverPct), 10.5, p.labelSec).Shrink(0)
				if a.analyzeHoverPath != "" {
					ui.Text(c, a.shortPath(a.analyzeHoverPath)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelTert).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
				}
			})
			return
		}
		ui.Row(c.Key("an-legend")).FillWidth().Height(18).Gap(16).AlignItems(ui.Center).Clip().Children(func() {
			item := func(mark func(ui.Element) ui.Element, name string, bytes int64) {
				ui.Row(c).Gap(5).Shrink(0).AlignItems(ui.Center).Children(func() {
					mark(ui.Box(c).Size(8, 8).Radius(2.5))
					label(c, name, 11.5, p.labelSec)
					monoLabel(c, units.BytesSI(bytes), 10.5, p.labelTert)
				})
			}
			for i, sum := range sums {
				if sum <= 0 {
					continue
				}
				tone := swatchTone(analyzeCats[i].tone, p)
				item(func(el ui.Element) ui.Element { return el.Background(tone) }, analyzeCats[i].name, sum)
			}
			if rest > 0 {
				name := "磁盘其余"
				if !disk {
					name = "其余"
				}
				item(func(el ui.Element) ui.Element { return el.Background(p.label.Alpha(0.18)) }, name, rest)
			}
			if free := whole - used; disk && free > 0 {
				item(func(el ui.Element) ui.Element { return el.Border(1, p.labelTert) }, "可用", free)
			}
		})
	})
}

type treemapTileNode struct {
	node    *analyzer.Node
	cat     analyzer.Category
	isOther bool
}

// treemapTiles lays the children of cur out on a w×h stage. A tile too small
// to carry its own name says nothing, so the tail is gathered into one "其他"
// tile until every tile left, that one included, can be read.
func treemapTiles(cur *analyzer.Node, w, h float32) ([]treemapTileNode, []analyzer.TreemapRect, int64) {
	var kids []*analyzer.Node
	var total int64
	for _, ch := range cur.Children {
		if ch.Bytes > 0 {
			kids = append(kids, ch)
			total += ch.Bytes
		}
	}
	const maxTiles, minTiles = 16, 4
	keep := min(len(kids), maxTiles)
	for {
		if len(kids)-keep == 1 && keep > minTiles {
			keep-- // a tile that stands for one item is just that item, unnamed
		}
		tiles := make([]treemapTileNode, 0, keep+1)
		for _, ch := range kids[:keep] {
			tiles = append(tiles, treemapTileNode{node: ch, cat: analyzer.ClassifyNode(ch.Path, ch.Name, ch.ReadOnly)})
		}
		if keep < len(kids) {
			var bytes int64
			for _, ch := range kids[keep:] {
				bytes += ch.Bytes
			}
			tiles = append(tiles, treemapTileNode{
				node:    &analyzer.Node{Name: fmt.Sprintf("其他 %d 项", len(kids)-keep), Path: cur.Path + "#other", Bytes: bytes, ReadOnly: true},
				cat:     analyzer.CatSystem,
				isOther: true,
			})
		}
		// The layout wants largest first, and the gathered tile may outgrow its neighbours.
		sort.SliceStable(tiles, func(i, j int) bool { return tiles[i].node.Bytes > tiles[j].node.Bytes })
		inputs := make([]analyzer.TreemapInput, len(tiles))
		for i, t := range tiles {
			inputs[i] = analyzer.TreemapInput{Index: i, Value: float64(t.node.Bytes)}
		}
		rects := analyzer.LayoutTreemap(inputs, float64(w), float64(h))
		if keep <= minTiles {
			return tiles, rects, total
		}
		cramped := false
		for _, r := range rects {
			if r.W/100*w < tileMinW || r.H/100*h < tileMinH {
				cramped = true
				break
			}
		}
		if !cramped {
			return tiles, rects, total
		}
		keep--
	}
}

// The smallest tile that still carries its name, gutter included.
const (
	tileMinW float32 = 66
	tileMinH float32 = 40
)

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

	// The map holds only what is used: free space is the blank end of the bar
	// above, not a tile. Until the stage has been drawn once its size is a guess.
	stageW, stageH := a.analyzeStageW, a.analyzeStageH
	if stageW <= 0 || stageH <= 0 {
		stageW, stageH = 1000, 440
	}
	tiles, rects, totalBytes := treemapTiles(cur, stageW, stageH)
	if totalBytes <= 0 {
		totalBytes = 1
	}

	var hovName, hovPath string
	var hovSize int64
	var hovPct float64
	var hovCat analyzer.Category

	ui.Box(c).Grow(1).MinHeight(0).Padding(0, 23, 8, 23).Children(func() {
		stage := ui.Box(c.Key("tm-stage-" + cur.Path)).Fill()
		stage.Draw(func(_ *ui.Painter, r ui.Rect) {
			if r.W != a.analyzeStageW || r.H != a.analyzeStageH {
				a.analyzeStageW, a.analyzeStageH = r.W, r.H
				c.Invalidate()
			}
		})
		stage.Children(func() {
			for ri, r := range rects {
				t := tiles[r.Index]
				n := t.node
				pal := treemapColorsFor(t.cat, p)
				pct := 100 * float64(n.Bytes) / float64(totalBytes)
				tip := fmt.Sprintf("%s · %s (%.1f%%)", n.Name, units.BytesSI(n.Bytes), pct)
				if !n.ReadOnly && n.Path != "" {
					tip = fmt.Sprintf("%s\n%s · %.1f%%", a.shortPath(n.Path), units.BytesSI(n.Bytes), pct)
				}
				// What the tile has to write in, inside its gutter.
				tw, th := r.W/100*stageW-6, r.H/100*stageH-6

				// Tiles land largest first, each a beat after the one before.
				comeFrom(c, ui.Box(c.Key("tmw-"+n.Path)), ui.Pose{Scale: 0.9, Fade: 1}, time.Duration(min(ri, 14))*26*time.Millisecond).
					Absolute().
					LeftPercent(r.X).TopPercent(r.Y).
					WidthPercent(r.W).HeightPercent(r.H).
					Padding(3).Children(func() {
					tile := ui.ButtonBase(c.Key("tmt-" + n.Path)).
						Label(n.Name).
						Fill().Radius(10).Clip().
						Tooltip(tip)
					interactive := !n.ReadOnly || t.isOther
					if interactive {
						tile.Cursor(ui.CursorPointer)
					}
					hovered := tile.Hovered()
					if hovered {
						hovName = n.Name
						if !n.ReadOnly {
							hovPath = n.Path
						}
						hovSize = n.Bytes
						hovPct = pct
						hovCat = t.cat
					}
					tile.Background(pal.from)

					large := tw >= 150 && th >= 104
					medium := tw >= 92 && th >= 62
					small := tw >= tileMinW-8 && th >= tileMinH-8
					padV, padH := float32(6), float32(8)
					if large {
						padV, padH = 11, 12
					}
					tile.Padding(padV, padH).Children(func() {
						if interactive {
							hlCol := ui.Transparent
							if hovered {
								hlCol = ui.RGBA(255, 255, 255, 0.09)
							}
							ui.Box(c).Absolute().Fill().PassThrough().
								Background(tile.AnimateColor("hl", hlCol, animColor))
						}

						ui.Column(c).Fill().Justify(ui.SpaceBetween).AlignItems(ui.Start).Children(func() {
							ui.Column(c).FillWidth().Gap(2).Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									if large && n.IsDir && strings.HasSuffix(strings.ToLower(n.Path), ".app") {
										if bmp := a.appIconForBundle(n.Path); bmp != nil {
											ui.Image(c, bmp).Size(20, 20).Radius(5)
										}
									}
									switch {
									case large:
										label(c, n.Name, 13.5, pal.fg).FontWeight(650).Grow(1).MinWidth(0)
									case medium:
										label(c, n.Name, 11.5, pal.fg).FontWeight(650).Grow(1).MinWidth(0)
									case small:
										label(c, n.Name, 10.5, pal.fg).FontWeight(620).Grow(1).MinWidth(0)
									}
								})
								if large && !n.ReadOnly && n.Path != "" {
									ui.Text(c, a.shortPath(n.Path)).Font(monoFontName()).FontSize(10).TextColor(pal.subFg).SingleLine().TruncateMiddle()
								}
							})

							switch {
							case large:
								ui.Column(c).Gap(1).Children(func() {
									figureLabel(c, units.BytesSI(n.Bytes), 21, pal.fg)
									numLabel(c, fmt.Sprintf("%.1f%%", pct), 10.5, pal.subFg).FontWeight(540)
								})
							case medium:
								ui.Row(c).Gap(5).AlignItems(ui.Baseline).Children(func() {
									figureLabel(c, units.BytesSI(n.Bytes), 15.5, pal.fg)
									if tw >= 120 {
										numLabel(c, fmt.Sprintf("%.0f%%", pct), 10, pal.subFg)
									}
								})
							case small && th >= 46:
								numLabel(c, units.BytesSI(n.Bytes), 10.5, pal.subFg).FontWeight(600)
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

	if hovName != a.analyzeHoverName || hovPath != a.analyzeHoverPath || hovSize != a.analyzeHoverSize {
		a.analyzeHoverName = hovName
		a.analyzeHoverPath = hovPath
		a.analyzeHoverSize = hovSize
		a.analyzeHoverPct = hovPct
		a.analyzeHoverCat = hovCat
		c.Invalidate()
	}

	// The three largest files on the disk, one click from Finder.
	if len(a.analyzeReport.LargeFiles) > 0 {
		topN := min(3, len(a.analyzeReport.LargeFiles))
		ui.Row(c).Padding(0, 26, 18, 26).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Shrink(0).Padding(0, 6, 0, 0).Children(func() { monoLabel(c, "大文件", 11, p.labelTert) })
			for i := 0; i < topN; i++ {
				lf := a.analyzeReport.LargeFiles[i]
				chip := ui.ButtonBase(c.Key("tm-lf-"+lf.Path)).Label(lf.Name).
					Grow(1).Basis(0).MinWidth(0).Height(40).Padding(0, 12).Radius(10).Gap(8).
					Justify(ui.Start).AlignItems(ui.Center).Tooltip(lf.Path).Cursor(ui.CursorPointer)
				bg := p.label.Alpha(0.045)
				if chip.Hovered() {
					bg = p.label.Alpha(0.09)
				}
				chip.Background(chip.AnimateColor("bg", bg, animColor)).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						label(c, lf.Name, 11.5, p.label).FontWeight(580)
						ui.Text(c, a.shortPath(filepath.Dir(lf.Path))).Font(monoFontName()).FontSize(9.5).TextColor(p.labelTert).SingleLine().TruncateMiddle()
					})
					numLabel(c, units.BytesSI(lf.Bytes), 11.5, p.label).FontWeight(650).Shrink(0)
				}).OnClick(func() { mygo.Shell.ShowItemInFolder(lf.Path) })
			}
			quietButton(c, "tm-lf-all", "全部大文件", "arrow.right", "全部", false, p, func() { a.analyzeViewMode = analyzeViewLarge })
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
					fb := ui.ButtonBase(c.Key("anf-"+ch.Path)).Size(28, 28).Radius(14).Center().Tooltip(fileManagerName() + "显示").Cursor(ui.CursorPointer)
					fb.Children(func() { symbol(c, "arrow.up.right.square", 13, p.labelSec) }).
						OnClick(func() { mygo.Shell.ShowItemInFolder(ch.Path) })

					del := ui.ButtonBase(c.Key("and-"+ch.Path)).Size(28, 28).Radius(14).Center().Tooltip("删除").Cursor(ui.CursorPointer)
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
				fb := ui.ButtonBase(c.Key("lff-"+lf.Path)).Size(28, 28).Radius(14).Center().Tooltip("在" + fileManagerName() + "中显示").Cursor(ui.CursorPointer)
				fb.Children(func() { symbol(c, "arrow.up.right.square", 13, p.labelSec) }).
					OnClick(func() { mygo.Shell.ShowItemInFolder(lf.Path) })
				del := ui.ButtonBase(c.Key("lfd-"+lf.Path)).Size(28, 28).Radius(14).Center().Tooltip("删除或移入" + trashName()).Cursor(ui.CursorPointer)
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
		a.heroPane(c, p, hero{
			key: "empty-opt-diag", icon: "bolt.shield", title: "系统优化", cta: "诊断", name: "开始系统诊断",
			body: optDesc, job: jobOptimizeDiagnose, start: a.diagnoseOptimize,
		})
		return
	}

	arrive(c, ui.Scroll(c.Key("opt-scroll"))).Fill().Padding(contentTop, 20, 92, 20).ScrollbarInsets(contentTop-6, 0, 16, 0).Children(func() {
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
				symbol(c, "bolt.shield.fill", 18, p.labelSec)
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
				card := ui.Row(c.Key("opt-"+t.ID)).Padding(12, 14).Radius(11).Gap(12).AlignItems(ui.Center)
				if t.Selected && t.CanRun {
					card.Background(p.rowSelected)
				} else if card.Hovered() {
					card.Background(p.rowHover)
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
		a.heroPane(c, p, hero{
			key: "empty-slim-scan", disk: true, title: "应用瘦身", cta: "扫描", name: "扫描可瘦身应用",
			body: "在 Apple Silicon Mac 上移除通用应用里用不到的 Intel (x86_64) 代码。先在副本上瘦身并通过严格 codesign 校验，原应用移入废纸篓留作备份。",
			job:  jobSlimScan, start: a.scanSlim,
		})
		return
	}

	arrive(c, ui.Scroll(c.Key("slim-scroll"))).Fill().Padding(contentTop, 20, 92, 20).ScrollbarInsets(contentTop-6, 0, 16, 0).Children(func() {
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
					card := ui.Row(c.Key("slim-"+cand.Path)).Padding(12, 14).Radius(11).Gap(12).AlignItems(ui.Center)
					if cand.Selected {
						card.Background(p.rowSelected)
					} else if card.Hovered() {
						card.Background(p.rowHover)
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

	arrive(c, ui.Scroll(c.Key("status-scroll"))).Fill().Padding(contentTop, 20, 32, 20).ScrollbarInsets(contentTop-6, 0, 16, 0).Children(func() {
		ui.Column(c).Gap(14).Children(func() {
			// Hero Health Banner
			ui.Row(c).Padding(16, 20).Radius(14).Background(p.sidebarFill).Border(1, p.separator).Gap(18).AlignItems(ui.Center).Children(func() {
				// The score is the arc of a ring, in the tone of the score.
				tone := p
				tone.accent = scoreCol
				dialBox := ui.Box(c.Key("st-dial")).Size(76, 76).Shrink(0).Center()
				score := grown(c, dialBox, "score", float32(s.HealthScore)/100, animArc)
				dial := ring{used: score, mark: score, width: 5}
				dialBox.
					Draw(func(pt *ui.Painter, r ui.Rect) { drawRing(pt, r, dial, tone) }).
					Children(func() {
						rollingFigure(c, "st-score", fmt.Sprintf("%d", s.HealthScore), 26, p.label)
					})
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						titleLabel(c, s.HostName, 18, p.label)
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
					titleLabel(c, "高占用进程 Top 8", 15, p.label)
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
	ui.Column(c).Grow(1).Basis(0).Padding(15, 17).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(9).Children(func() {
		label(c, "网络与电源", 11.5, p.labelTert).FontWeight(560)
		ui.Row(c).Gap(14).AlignItems(ui.Baseline).Height(36).Children(func() {
			for _, dir := range [2]struct {
				arrow string
				rate  float64
			}{{"↓", s.NetRxRate}, {"↑", s.NetTxRate}} {
				num, unit := splitFigure(units.BytesSI(int64(dir.rate)))
				ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
					label(c, dir.arrow, 14, p.labelTert).FontWeight(600)
					figureLabel(c, num, 30, p.label)
					label(c, unit+"/s", 13, p.labelSec).FontWeight(600)
				})
			}
		})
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

// statusMetricCard is one reading: a small mono label, the figure set large with
// its unit small beside it, a thin bar, and a line of detail.
func (a *app) statusMetricCard(c *ui.Context, title, _ string, value, sub string, pct float32, barCol ui.Color, p macPalette) {
	ui.Column(c).Grow(1).Basis(0).Padding(15, 17).Radius(13).Background(p.sidebarFill).Border(1, p.separator).Gap(9).Children(func() {
		label(c, title, 11.5, p.labelTert).FontWeight(560)
		num, unit := value, ""
		if strings.HasSuffix(value, "%") {
			num, unit = strings.TrimSuffix(value, "%"), "%"
		}
		ui.Row(c).Gap(3).AlignItems(ui.Baseline).Children(func() {
			rollingFigure(c, "st-fig-"+title, num, 30, p.label)
			if unit != "" {
				label(c, unit, 14, p.labelSec).FontWeight(600)
			}
		})
		if pct > 0 {
			ui.Box(c).Height(4).FillWidth().Radius(2).Background(p.label.Alpha(0.08)).Clip().Children(func() {
				bar := ui.Box(c.Key("st-bar-" + title)).Height(4).Radius(2)
				bar.WidthPercent(grown(c, bar, "w", min(100, max(2, pct)), animArc)).
					Background(bar.AnimateColor("tone", barCol, animGround))
			})
		}
		numLabel(c, sub, 11, p.labelTert)
	})
}
