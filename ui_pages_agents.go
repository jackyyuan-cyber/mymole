package main

import (
	"clearspace/internal/agents"
	"clearspace/internal/units"
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// agentRow is one line of the agents list: a tool's heading, or one of its items.
type agentRow struct {
	item  int // index into a.agentItems, or -1 for a heading
	agent string
	app   string
	open  bool
	bytes int64
	count int
}

// agentRows lays the scanned items out by tool, largest tool first, keeping
// only the chosen kind and what the filter matches. Items arrive sorted by
// size, so each tool's rows stay in that order.
func (a *app) agentRows() (rows []agentRow, selectable []int, maxBytes int64) {
	q := strings.ToLower(strings.TrimSpace(a.filterQuery))
	type bucket struct {
		head  agentRow
		items []int
	}
	var order []string
	byAgent := map[string]*bucket{}
	for i, it := range a.agentItems {
		if a.agentKind >= 0 && int(it.Kind) != a.agentKind {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.Label+"\n"+it.Path+"\n"+it.Agent+"\n"+agents.Kinds[it.Kind].Name), q) {
			continue
		}
		b := byAgent[it.AgentID]
		if b == nil {
			b = &bucket{head: agentRow{item: -1, agent: it.Agent, app: it.App, open: it.Running}}
			byAgent[it.AgentID] = b
			order = append(order, it.AgentID)
		}
		b.items = append(b.items, i)
		b.head.bytes += it.Bytes
		b.head.count++
		if it.Bytes > maxBytes {
			maxBytes = it.Bytes
		}
		if !it.ReadOnly {
			selectable = append(selectable, i)
		}
	}
	// Largest tool first; a stable insertion keeps equal tools in scan order.
	for i := 1; i < len(order); i++ {
		for j := i; j > 0 && byAgent[order[j]].head.bytes > byAgent[order[j-1]].head.bytes; j-- {
			order[j], order[j-1] = order[j-1], order[j]
		}
	}
	for _, id := range order {
		b := byAgent[id]
		rows = append(rows, b.head)
		for _, i := range b.items {
			rows = append(rows, agentRow{item: i})
		}
	}
	return rows, selectable, maxBytes
}

func (a *app) agentsWorkspace(c *ui.Context, p macPalette) {
	if !a.agentsScanned {
		a.heroPane(c, p, hero{
			key: "empty-agents-scan", disk: true, title: "AI 助手", cta: "扫描", name: "归类 AI 助手文件",
			body: "把 Claude Code、Codex、Cursor 等留下的文件按会话、日志、缓存、快照与生成内容分开展示。会话默认不勾选，近 24 小时内活跃的文件始终保留。",
			job:  jobAgentsScan, start: a.scanAgents,
		})
		return
	}
	if len(a.agentItems) == 0 {
		emptyPane(c, "checkmark.circle", "未发现 AI 助手文件", "没有找到 Claude Code、Codex、Cursor、Gemini CLI 等工具留下的会话、日志或缓存。", p, nil)
		return
	}

	var allBytes int64
	var kindBytes [agents.KindCount]int64
	var kindCount [agents.KindCount]int
	tools := map[string]bool{}
	for _, it := range a.agentItems {
		allBytes += it.Bytes
		kindBytes[it.Kind] += it.Bytes
		kindCount[it.Kind]++
		tools[it.AgentID] = true
	}
	pickedCount, pickedBytes, _ := a.agentPicked()
	rows, selectable, maxBytes := a.agentRows()

	arrive(c, ui.Column(c.Key("agents-results"))).Fill().Children(func() {
		ui.Box(c).Height(contentTop).Shrink(0)

		ui.Row(c.Key("agents-masthead")).Padding(2, 26, 14, 26).Gap(12).AlignItems(ui.Baseline).Shrink(0).Children(func() {
			rollingFigure(c, "agents-total", units.BytesSI(allBytes), 30, p.label)
			monoLabel(c, fmt.Sprintf("%d 个工具 · %d 项 · 已选 %d 项 %s", len(tools), len(a.agentItems), pickedCount, units.BytesSI(pickedBytes)), 11.5, p.labelTert)
		})

		// The classification itself: one pill per kind, each with what it holds.
		ui.Row(c.Key("agents-kind-tabs")).Wrap().Padding(2, 18, 6, 18).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			a.agentKindPill(c, -1, "全部", "", allBytes, len(a.agentItems), p)
			for k := 0; k < int(agents.KindCount); k++ {
				if kindCount[k] == 0 {
					continue
				}
				a.agentKindPill(c, k, agents.Kinds[k].Name, agents.Kinds[k].Summary, kindBytes[k], kindCount[k], p)
			}
		})

		if len(rows) == 0 {
			emptyPane(c, "magnifyingglass", "当前分类暂无匹配项", "尝试切换分类或清除顶部筛选关键词。", p, nil)
			return
		}

		ls := &a.agentsList
		ls.Key = func(rowIdx int) any {
			if rowIdx == 0 {
				return "agents-hdr"
			}
			if i := rowIdx - 1; i < len(rows) {
				if r := rows[i]; r.item >= 0 {
					return a.agentItems[r.item].Path
				} else {
					return "agent-" + r.agent
				}
			}
			return rowIdx
		}
		ls.MoveAnimation = &animListMove

		ui.List(c.Key("agents-list"), ls, len(rows)+1, func(rowIdx int) {
			if rowIdx == 0 {
				a.agentsTableHeader(c, selectable, p)
				return
			}
			r := rows[rowIdx-1]
			if r.item < 0 {
				a.agentHeading(c, r, p)
				return
			}
			a.agentItemRow(c, r.item, maxBytes, p)
		}).Grow(1).Padding(2, 0, 88, 0).ScrollbarInsets(0, 0, 16, 0)
	})
}

func (a *app) agentsTableHeader(c *ui.Context, selectable []int, p macPalette) {
	picked := 0
	for _, i := range selectable {
		if a.agentItems[i].Selected {
			picked++
		}
	}
	state := ui.CheckOff
	if picked > 0 {
		state = ui.CheckMixed
		if picked == len(selectable) {
			state = ui.CheckOn
		}
	}
	ui.Row(c.Key("agents-tbl-hdr")).Height(32).Padding(0, 26).Gap(11).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.separator).Children(func() {
		ui.CheckboxState(c.Key("agents-all"), &state, "").Label("全选当前列表").
			Disabled(a.job != jobIdle || len(selectable) == 0).
			OnChange(func() {
				on := state == ui.CheckOn
				for _, i := range selectable {
					a.agentItems[i].Selected = on
				}
			})
		label(c, "全选 · 名称与路径", 11, p.labelTert).FontWeight(560).Grow(1).MinWidth(0)
		label(c, "占用", 11, p.labelTert).FontWeight(560).Width(96).TextAlign(ui.End)
		label(c, "最近改动", 11, p.labelTert).FontWeight(560).Width(84).TextAlign(ui.End)
		ui.Box(c).Width(28)
	})
}

// agentHeading names a tool above its items, with what the tool holds in all.
func (a *app) agentHeading(c *ui.Context, r agentRow, p macPalette) {
	ui.Row(c.Key("agent-head-"+r.agent)).Height(44).Padding(12, 26, 0, 26).Gap(9).AlignItems(ui.Center).Children(func() {
		var bmp *ui.Bitmap
		if r.app != "" {
			bmp = a.appIconForBundle("/Applications/" + r.app + ".app")
		}
		appIconBox(c, bmp, 20, 5, "terminal", 11, p.labelSec, p.controlFill)
		label(c, r.agent, 13, p.label).FontWeight(640)
		monoLabel(c, fmt.Sprintf("%s · %d 项", units.BytesSI(r.bytes), r.count), 11, p.labelTert)
		if r.open {
			pillBadge(c, "运行中", p.amber, p.amberSoft).Tooltip("应用正在运行，其缓存与日志默认不勾选")
		}
	})
}

func (a *app) agentItemRow(c *ui.Context, idx int, maxBytes int64, p macPalette) {
	it := &a.agentItems[idx]
	kind := agents.Kinds[it.Kind]

	ui.Box(c.Key("agw-"+it.Path)).Padding(1, 14).Children(func() {
		r := ui.Row(c.Key("agr-"+it.Path)).Height(58).Padding(0, 12).Radius(10).Gap(11).AlignItems(ui.Center)
		hovered := r.Hovered()
		bg := ui.Transparent
		if it.Selected {
			bg = p.rowSelected
		} else if hovered {
			bg = p.rowHover
		}
		r.Background(r.AnimateColor("bg", bg, animColor)).Children(func() {
			sel := it.Selected
			ui.Checkbox(c.Key("agchk-"+it.Path), &sel, "").Label("选择 " + it.Label).
				Disabled(it.ReadOnly || a.job != jobIdle).
				OnChange(func() { it.Selected = sel })

			iconFg := p.labelSec
			if it.ReadOnly {
				iconFg = p.labelTert
			}
			appIconBox(c, nil, 28, 6.5, kind.Icon, 13, iconFg, p.controlFill)

			titleCol := p.label
			if it.ReadOnly {
				titleCol = p.labelSec
			}
			info := ui.ButtonBase(c.Key("aginfo-" + it.Path)).Label(it.Agent + " " + it.Label).
				Grow(1).MinWidth(0).Height(52).Justify(ui.Start).AlignItems(ui.Center).
				Disabled(it.ReadOnly || a.job != jobIdle)
			if !it.ReadOnly {
				info.Cursor(ui.CursorPointer)
			}
			info.Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						label(c, it.Label, 13, titleCol).FontWeight(560).Shrink(1).MinWidth(0).Tooltip(it.Path)
						if a.agentKind == -1 {
							pillBadge(c, kind.Name, p.labelSec, p.controlFill)
						}
						if it.ReadOnly {
							pillBadge(c, "仅展示", p.labelTert, p.controlFill).Tooltip(it.Note)
						}
						if note := agentItemNote(it); note != "" {
							label(c, note, 11, p.labelTert).Shrink(0)
						}
					})
					ui.Text(c, a.shortPath(it.Path)).Font(monoFontName()).FontSize(10.5).TextColor(p.labelSec).SingleLine().TruncateMiddle().Tooltip(it.Path)
				})
			}).OnClick(func() { it.Selected = !it.Selected })

			ui.Column(c).Width(96).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
				numLabel(c, units.BytesSI(it.Bytes), 12.5, titleCol).FontWeight(580)
				ratio := float32(6)
				if maxBytes > 0 {
					ratio = float32(math.Max(6, 100*float64(it.Bytes)/float64(maxBytes)))
				}
				ui.Box(c).Width(74).Height(3).Radius(1.5).Background(p.label.Alpha(0.08)).Clip().Children(func() {
					bar := p.accent.Alpha(0.72)
					if it.ReadOnly {
						bar = p.label.Alpha(0.22)
					} else if it.Selected {
						bar = p.accent
					}
					ui.Box(c).Height(3).Radius(1.5).WidthPercent(ratio).Background(bar)
				})
			})

			numLabel(c, it.Modified.Format("2006-01-02"), 11.5, p.labelSec).Width(84).TextAlign(ui.End)

			fb := ui.ButtonBase(c.Key("agfind-"+it.Path)).Size(28, 28).Radius(14).Center().
				Label("在" + fileManagerName() + "中显示 " + it.Path).Tooltip("在" + fileManagerName() + "中显示").Cursor(ui.CursorPointer)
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
}

// agentItemNote is the quiet line beside an item's name: how many sessions it
// counts, and how much was left alone for being in use.
func agentItemNote(it *agents.Item) string {
	var parts []string
	if it.Units > 0 && it.Noun != "" {
		parts = append(parts, fmt.Sprintf("%d 个%s", it.Units, it.Noun))
	}
	if it.Held >= 1_000_000 {
		parts = append(parts, "另有 "+units.BytesSI(it.Held)+" 活跃中，已保留")
	}
	return strings.Join(parts, " · ")
}

func (a *app) agentKindPill(c *ui.Context, kind int, name, tip string, bytes int64, count int, p macPalette) {
	active := a.agentKind == kind
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("agent-kind-%d", kind))).
		Label(name).Height(28).Padding(0, 11).Radius(14).Gap(5).Center().
		Cursor(ui.CursorPointer)
	if tip != "" {
		btn.Tooltip(tip)
	}
	bg, fg := p.controlFill, p.labelSec
	if active {
		bg, fg = p.cta, p.ctaText
	} else if btn.Hovered() {
		bg, fg = p.sidebarActive, p.label
	}
	btn.Background(btn.AnimateColor("bg", bg, animColor)).Children(func() {
		weight := 520
		if active {
			weight = 600
		}
		label(c, name, 11.5, fg).FontWeight(weight)
		if count > 0 {
			metaCol := p.labelTert
			if active {
				metaCol = p.ctaText.Alpha(0.72)
			}
			numLabel(c, units.BytesSI(bytes), 10.5, metaCol).FontWeight(540)
		}
	}).OnClick(func() { a.agentKind = kind })
}
