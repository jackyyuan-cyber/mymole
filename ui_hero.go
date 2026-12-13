package main

import (
	"clearspace/internal/units"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// Type voices. Headings and figures are the system sans at a heavier weight;
// small labels, metadata and paths are monospaced. There is no third face.

func titleLabel(c *ui.Context, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).FontWeight(660).TextColor(col).SingleLine().LetterSpacing(-0.2)
}

func figureLabel(c *ui.Context, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).FontWeight(680).TextColor(col).SingleLine().FontFeatures("tnum").LetterSpacing(-0.4)
}

func rollingFigure(c *ui.Context, key any, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c.Key(key), s).
		FontSize(size).FontWeight(680).TextColor(col).
		SingleLine().FontFeatures("tnum").LetterSpacing(-0.4).
		ContentTransition(ui.ContentTransition{Numeric: true, Animation: &animNumber})
}

// monoLabel is the small monospaced voice for metadata, counts and key hints.
func monoLabel(c *ui.Context, s string, size float32, col ui.Color) ui.Element {
	return ui.Text(c, s).Font(monoFontName()).FontSize(size).TextColor(col).SingleLine()
}

// raise turns el into an opaque sheet above the ground: islands, dialogs, toasts.
func raise(el ui.Element, p macPalette) ui.Element {
	return el.Background(p.paper).Border(1, p.separator)
}

// ring is the app's one figure: a thin circle read as a disk. The neutral arc is
// what is used, the accent arc is what this module can give back, and the part
// left blank is free space, the 余白 the app is named for.
//
// Its motion says what the ring is doing and nothing else. Outside it sits a
// dial of ticks that only shows while something happens: a sweep runs round it
// during a scan, and one ripple crosses it when a result lands. Every value
// here either settles or runs only with a job, so a resting screen paints once.
type ring struct {
	used     float32 // 0..1 neutral arc from 12 o'clock
	mark     float32 // 0..1 accent arc, the tail end of used
	busy     bool
	progress float32 // 0..1 while busy when the job can measure itself, negative when not
	width    float32

	ticks  float32 // 0..1 how present the dial is; above 0 the sweep runs
	burst  float32 // 0..1 one pulse leaving the ring and one ripple through the dial
	origin float32 // where the ripple starts, in turns
}

// sector is a slice of a ring as one filled outline, from and to in turns
// clockwise from 12 o'clock. Filling one outline leaves none of the hairline
// seams a stroked, trimmed circle shows where its curve segments meet.
func sector(cx, cy, rad, w, from, to float32) *ui.Path {
	n := max(2, int(math.Ceil(float64(to-from)*240)))
	ro, ri := rad+w/2, rad-w/2
	at := func(i int, r float32) (float32, float32) {
		a := float64(from+(to-from)*float32(i)/float32(n))*2*math.Pi - math.Pi/2
		return cx + r*float32(math.Cos(a)), cy + r*float32(math.Sin(a))
	}
	path := &ui.Path{}
	x, y := at(0, ro)
	path.MoveTo(x, y)
	for i := 1; i <= n; i++ {
		x, y = at(i, ro)
		path.LineTo(x, y)
	}
	for i := n; i >= 0; i-- {
		x, y = at(i, ri)
		path.LineTo(x, y)
	}
	return path.Close()
}

// sweepTurn is where the scan's sweep points now: one turn every 2.4 s.
func sweepTurn(pt *ui.Painter) float32 {
	return float32(math.Mod(float64(pt.Now().UnixMilli())/2400, 1))
}

const dialTicks = 96

// drawDial draws the ticks outside the ring. Each tick is as long and as
// tinted as the sweep or the ripple makes it where it stands.
func drawDial(pt *ui.Painter, cx, cy, inner float32, g ring, p macPalette) {
	rippling := g.burst > 0.001 && g.burst < 0.999
	if g.ticks <= 0.01 && !rippling {
		return
	}
	rest := p.canvas.Mix(p.label, 0.2)
	head := sweepTurn(pt)
	for i := 0; i < dialTicks; i++ {
		t := float32(i) / dialTicks
		glow, show := float32(0), g.ticks
		if g.ticks > 0.01 {
			d := head - t
			if d < 0 {
				d++
			}
			glow = float32(math.Exp(-float64(d) * 4.4))
		}
		if rippling {
			d := float32(math.Abs(float64(t - g.origin)))
			d -= float32(math.Floor(float64(d)))
			if d > 0.5 {
				d = 1 - d
			}
			x := float64(d*2-g.burst*1.2) / 0.17
			wave := float32(math.Exp(-x*x)) * (1 - g.burst)
			glow, show = max(glow, wave), max(show, wave)
		}
		if show <= 0.01 {
			continue
		}
		a := float64(t)*2*math.Pi - math.Pi/2
		dx, dy := float32(math.Cos(a)), float32(math.Sin(a))
		r0, r1 := inner, inner+3+10*glow
		hx, hy := -dy*0.8, dx*0.8
		path := &ui.Path{}
		path.MoveTo(cx+dx*r0+hx, cy+dy*r0+hy)
		path.LineTo(cx+dx*r1+hx, cy+dy*r1+hy)
		path.LineTo(cx+dx*r1-hx, cy+dy*r1-hy)
		path.LineTo(cx+dx*r0-hx, cy+dy*r0-hy)
		pt.FillPath(path.Close(), rest.Mix(p.accent, glow).Alpha(show))
	}
}

func drawRing(pt *ui.Painter, r ui.Rect, g ring, p macPalette) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	w := g.width
	if w <= 0 {
		w = 8
	}
	rad := min(r.W, r.H)/2 - w/2
	still := pt.Preferences().ReduceMotion
	arc := func(from, to float32, col ui.Color, round bool) {
		if to-from <= 0.0005 {
			return
		}
		pt.FillPath(sector(cx, cy, rad, w, from, to), col)
		if round {
			for _, t := range [2]float32{from, to} {
				a := float64(t)*2*math.Pi - math.Pi/2
				x, y := cx+rad*float32(math.Cos(a)), cy+rad*float32(math.Sin(a))
				pt.Fill(ui.Rect{X: x - w/2, Y: y - w/2, W: w, H: w}, col, w/2)
			}
		}
	}

	// The track lets the ground through, so it sits on a moving ground as it
	// does on a flat one. What lies over it is opaque, mixed from the ground,
	// so overlapping pieces never show through.
	track := p.canvas.Mix(p.label, 0.085)
	arc(0, 1, p.label.Alpha(0.085), false)

	if !still {
		if g.burst > 0.001 && g.burst < 0.999 {
			// Two rings leave the figure one after the other, thinning and
			// fading as they go.
			for _, lag := range [2]float32{0, 0.16} {
				k := (g.burst - lag) / (1 - lag)
				if k <= 0 {
					continue
				}
				out := 1 - (1-k)*(1-k)*(1-k)
				pt.FillPath(sector(cx, cy, rad+w/2+4+58*out, max(0.8, w*0.5*(1-out)), 0, 1), p.accent.Alpha(0.7*(1-k)))
			}
		}
		drawDial(pt, cx, cy, rad+w/2+9, g, p)
		if g.ticks > 0.01 {
			pt.AnimationFrameRate(60)
		}
	}

	if g.busy {
		pt.AnimationFrameRate(60)
		head := sweepTurn(pt)
		if g.progress >= 0 {
			to := max(0.015, min(1, g.progress))
			arc(0, to, p.accent, true)
			if !still && to > 0.06 {
				// A highlight runs the length of what is done, again and again.
				at := float32(math.Mod(float64(pt.Now().UnixMilli())/1500, 1))*(to+0.16) - 0.08
				for i, half := range [3]float32{0.07, 0.045, 0.02} {
					from, end := max(0, at-half), min(to, at+half)
					if end > from {
						pt.FillPath(sector(cx, cy, rad, w, from, end), p.accent.Mix(ui.RGBA(255, 255, 255, 1), 0.1*float32(i+1)))
					}
				}
			}
			return
		}
		// Unmeasured work is a comet: a head on the sweep and a tail cooling
		// back into the track behind it.
		const tail, steps = 0.3, 18
		for i := 0; i < steps; i++ {
			k := float32(i+1) / steps
			from := head - tail + tail*float32(i)/steps
			pt.FillPath(sector(cx, cy, rad, w, from, from+tail/steps+0.002), track.Mix(p.accent, k*k))
		}
		a := float64(head)*2*math.Pi - math.Pi/2
		x, y := cx+rad*float32(math.Cos(a)), cy+rad*float32(math.Sin(a))
		pt.Fill(ui.Rect{X: x - w/2, Y: y - w/2, W: w, H: w}, p.accent, w/2)
		return
	}

	used := max(0, min(1, g.used))
	mark := max(0, min(used, g.mark))
	arc(0, used-mark, p.canvas.Mix(p.label, 0.34), false)
	if mark > 0 {
		arc(used-mark, used, p.accent, false)
	}
}

// hero is a module's first screen: the ring, one headline, one line of
// explanation and a single pill. While the module's scan runs the same screen
// reports it and the pill stops it.
type hero struct {
	key   string
	icon  string // shown in the ring when it has no figure to show
	title string
	body  string
	cta   string // text on the pill
	name  string // accessible name of the pill
	job   int    // the job the pill starts; jobIdle for a pill that only navigates
	start func()

	disk   bool    // the ring reads the startup disk
	mark   float32 // share of the disk this module found, drawn in the accent
	figure string  // centre figure override, e.g. "4.9 GB"
	unit   string  // caption under the centre figure
	link   string  // optional inline action after the body
	linkFn func()

	bytes int64   // centre figure as an amount, counted up when the result is new
	drain float32 // share of the disk just given back: the accent arc empties into the blank
	fresh bool    // the result has not been seen yet: count, pulse and ripple once
}

// comeFrom shows el at from the first time it is built and lets it settle
// into its place after delay. A resting element costs nothing.
func comeFrom(c *ui.Context, el ui.Element, from ui.Pose, delay time.Duration) ui.Element {
	come := ui.Local(el, "come", func() bool { return false })
	pose := ui.Pose{}
	if !*come {
		pose, *come = from, true
		c.Invalidate()
	}
	anim := animRise
	anim.Delay = delay
	return el.AnimatePose(pose, anim)
}

// rise brings el up into its place: the parts of a first screen arrive one
// after another, each with a longer delay.
func rise(c *ui.Context, el ui.Element, delay time.Duration) ui.Element {
	return comeFrom(c, el, ui.Pose{Y: 12, Fade: 1}, delay)
}

// arrive is how a page's results take the place of its hero. The element
// needs a key of its own, or it would be the hero's column built again.
func arrive(c *ui.Context, el ui.Element) ui.Element {
	return comeFrom(c, el, ui.Pose{Y: 14, Fade: 1}, 0)
}

// grown returns to, reached from zero the first time el is built: a bar or an
// arc filling to its reading, then following it.
func grown(c *ui.Context, el ui.Element, key string, to float32, anim ui.Animation) float32 {
	begun := ui.Local(el, key+"-begun", func() bool { return false })
	if !*begun {
		to, *begun = 0, true
		c.Invalidate()
	}
	return el.AnimateTo(key, to, anim)
}

func splitFigure(s string) (num, unit string) {
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

func (a *app) heroPane(c *ui.Context, p macPalette, h hero) {
	running := h.job != jobIdle && a.job == h.job
	blocked := a.job != jobIdle && !running
	a.heroSeen = true

	ui.Column(c.Key("hero")).Fill().Center().Padding(contentTop-24, 40, 64, 40).Children(func() {
		g := ring{width: 9}
		if h.disk && a.total > 0 {
			g.used = float32(float64(a.total-a.free) / float64(a.total))
			g.mark = h.mark
			if g.mark > 0 {
				g.mark = max(g.mark, 0.018)
			}
		}
		msg, pct, known := a.jobProgress()
		if running {
			g.busy, g.progress = true, -1
			if known {
				g.progress = pct / 100
			}
		}
		ringBox := ui.Box(c.Key(h.key+"-ring")).Size(232, 232).Shrink(0).Center().AccessHidden(true)
		// What moves is decided the first time the ring is built. The arcs draw
		// themselves in from 12 o'clock; a result nobody has seen yet also counts
		// its figure up and sends one pulse out; a clean starts with what it
		// freed still on the ring and lets it empty into the blank.
		first := ui.Local(ringBox, "first", func() bool { return true })
		fresh := ui.Local(ringBox, "fresh", func() bool { return h.fresh })
		pillHover := ui.Local(ringBox, "pill-hover", func() bool { return false })
		usedTo, markTo, countTo, burstTo := g.used, g.mark, float32(1), float32(1)
		g.origin = g.used - g.mark/2 // the ripple starts where the finding sits
		arcAnim, burstAnim, pose := animArc, animBurst, ui.Pose{}
		if h.drain > 0 {
			markTo = 0
			if *fresh {
				arcAnim, burstAnim = animDrain, animBurstLate
			}
		}
		if *first {
			*first = false
			c.Invalidate()
			pose = ui.Pose{Scale: 0.92, Fade: 1}
			switch {
			case h.drain > 0 && *fresh:
				d := max(h.drain, 0.045)
				usedTo, markTo = min(1, g.used+d), d
			case h.drain <= 0:
				usedTo, markTo = 0, 0
			}
			if *fresh {
				countTo, burstTo = 0, 0
			}
		}
		g.used = ringBox.AnimateTo("used", usedTo, arcAnim)
		g.mark = ringBox.AnimateTo("mark", markTo, arcAnim)
		count := ringBox.AnimateTo("count", countTo, animCount)
		g.burst = ringBox.AnimateTo("burst", burstTo, burstAnim)
		// The dial shows while the scan runs, and wakes a little under the pointer
		// on the pill that would start one.
		tickTo := float32(0)
		switch {
		case running:
			tickTo = 1
		case *pillHover && !blocked && h.job != jobIdle:
			tickTo = 0.55
		}
		g.ticks = ringBox.AnimateTo("ticks", tickTo, animDial)
		if running && known {
			g.progress = ringBox.AnimateTo("progress", g.progress, animBar)
		}
		ringBox.AnimatePose(pose, animRing)
		ringBox.Draw(func(pt *ui.Painter, r ui.Rect) { drawRing(pt, r, g, p) }).
			Children(func() {
				switch {
				case running && known:
					ui.Column(c).AlignItems(ui.Center).Gap(2).Children(func() {
						rollingFigure(c, h.key+"-pct", strconv.Itoa(int(pct))+"%", 44, p.label)
						monoLabel(c, "扫描中", 11, p.labelTert)
					})
				case running:
					monoLabel(c, "扫描中", 12, p.labelSec)
				case h.bytes > 0 || h.figure != "" || (h.disk && a.total > 0):
					fig, unit := h.figure, h.unit
					if h.bytes > 0 {
						fig = units.BytesSI(int64(float64(h.bytes) * float64(max(0, min(1, count)))))
					} else if fig == "" {
						fig, unit = units.BytesSI(a.free), "可用"
					}
					num, suffix := splitFigure(fig)
					ui.Column(c).AlignItems(ui.Center).Gap(3).Children(func() {
						ui.Row(c).Gap(5).AlignItems(ui.Baseline).Children(func() {
							if h.bytes > 0 {
								// Counted by its own value above: rolling the glyphs as well
								// would smear a figure that changes every frame.
								figureLabel(c, num, 50, p.label)
							} else {
								rollingFigure(c, h.key+"-fig", num, 50, p.label)
							}
							if suffix != "" {
								label(c, suffix, 16, p.labelSec).FontWeight(600)
							}
						})
						monoLabel(c, unit, 11, p.labelTert)
					})
				default:
					symbol(c, h.icon, 30, p.labelSec)
				}
			})

		ui.Box(c).Height(26)
		rise(c, ui.Column(c.Key(h.key+"-title")).AlignItems(ui.Center), 70*time.Millisecond).Children(func() {
			titleLabel(c, h.title, 22, p.label)
		})
		ui.Box(c).Height(8)
		rise(c, ui.Column(c.Key(h.key+"-body")).AlignItems(ui.Center), 120*time.Millisecond).Children(func() {
			if running {
				numLabel(c, msg, 13, p.labelSec)
				return
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, h.body).FontSize(13).TextColor(p.labelSec).TextAlign(ui.Center).FixedLineHeight(20).MaxWidth(440)
				if h.link != "" {
					label(c, "·", 13, p.labelTert)
					lk := ui.ButtonBase(c.Key(h.key + "-link")).Label(h.link).Cursor(ui.CursorPointer).Disabled(blocked)
					lk.Children(func() {
						col := p.accent
						if lk.Hovered() {
							col = p.accentHover
						}
						label(c, h.link, 13, col).FontWeight(560)
					}).OnClick(h.linkFn)
				}
			})
		})

		ui.Box(c).Height(24)
		name, word, hint := h.name, h.cta, modKeyLabel()+"R"
		if running {
			name, word, hint = "停止扫描", "停止", "esc"
		}
		if h.job == jobIdle {
			hint = ""
		}
		rise(c, ui.Column(c.Key(h.key+"-action")).AlignItems(ui.Center), 170*time.Millisecond).Children(func() {
			btn := ui.ButtonBase(c.Key(h.key)).
				Label(name).
				Height(42).MinWidth(168).Padding(0, 30).Radius(21).Shrink(0).Center().
				Disabled(blocked)
			if hov := btn.Hovered(); hov != *pillHover {
				*pillHover = hov
				c.Invalidate()
			}
			bg, fg := p.cta, p.ctaText
			switch {
			case blocked:
				bg, fg = p.controlFill, p.labelTert
			case running:
				bg, fg = p.controlFill, p.label
				if btn.Hovered() {
					bg = p.sidebarActive
				}
			case btn.Hovered():
				bg = p.cta.Mix(p.canvas, 0.14)
			}
			if !blocked {
				btn.Cursor(ui.CursorPointer)
			}
			scale := float32(1)
			if btn.Pressed() && !blocked {
				scale = 0.97
			}
			btn.Background(btn.AnimateColor("bg", bg, animColor)).AnimatePose(ui.Pose{Scale: scale}, animHover)
			btn.Children(func() {
				label(c, word, 14, fg).FontWeight(620)
			})
			if running {
				btn.OnClick(a.cancelJob)
			} else {
				btn.OnClick(h.start)
			}
			ui.Box(c).Height(10)
			monoLabel(c, hint, 10.5, p.labelTert).Height(14)
		})
	})
}

// emptyPane marks a "nothing here" state: an icon, a title, a note, and an
// optional action. No ring, no pill: it is not a call to action.
func emptyPane(c *ui.Context, icon, title, body string, p macPalette, action func()) {
	ui.Column(c).Fill().Center().Gap(8).Padding(contentTop, 40, 56, 40).Children(func() {
		symbol(c, icon, 26, p.labelTert)
		titleLabel(c, title, 16, p.label).Margin(8, 0, 0, 0)
		if body != "" {
			ui.Text(c, body).FontSize(12.5).TextColor(p.labelSec).TextAlign(ui.Center).FixedLineHeight(19).MaxWidth(420)
		}
		if action != nil {
			ui.Box(c).Height(8)
			action()
		}
	})
}

// mastheadH is the room a list leaves above itself for listMasthead.
const mastheadH float32 = 50

// listMasthead heads a results list: the finding set large, the selection
// beside it in the small mono voice. It floats over the list's top inset, so
// the list scrolls under the bars exactly as it does without one.
func listMasthead(c *ui.Context, key, figure, note string, p macPalette) {
	bar := ui.Row(c.Key(key+"-masthead")).Absolute().Top(contentTop).Left(0).Right(0).Height(mastheadH).
		Padding(2, 26, 14, 26).Gap(12).AlignItems(ui.Baseline).ZIndex(1)
	grounded(bar, p).Children(func() {
		rollingFigure(c, key+"-total", figure, 30, p.label)
		monoLabel(c, note, 11.5, p.labelTert)
	})
}
