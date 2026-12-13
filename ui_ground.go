package main

import (
	"clearspace/internal/settings"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
)

// The ground in motion. Over the section's flat colour something light and
// slow moves, in the section's own tints: washes drifting through one another,
// curtains of light, water, rising discs or a field of dots. Whichever it is,
// it is drawn in the window's coordinates from one clock, so any piece of the
// window can draw its own part of it and match (see grounded).

// flowTints are the washes of each section: its own hue with two neighbours.
var flowTints = [groupCount][3]ui.Color{
	groupClean:    {ui.Hex("#1FE0A2"), ui.Hex("#2FC0FF"), ui.Hex("#C4EE4E")},
	groupApps:     {ui.Hex("#7A8BFF"), ui.Hex("#2CD3F5"), ui.Hex("#FF86CC")},
	groupOptimize: {ui.Hex("#FFA545"), ui.Hex("#FF7389"), ui.Hex("#FFDD4A")},
	groupAnalyze:  {ui.Hex("#FF78BE"), ui.Hex("#A688FF"), ui.Hex("#FFB36B")},
	groupStatus:   {ui.Hex("#2FBBFF"), ui.Hex("#25DDB1"), ui.Hex("#8C90FF")},
	groupSettings: {ui.Hex("#7FB2F0"), ui.Hex("#6FD8BE"), ui.Hex("#B79DF2")},
}

// wash is one drifting field: where it rests, how far it wanders and how long
// a loop takes on each axis, all in fractions of the window and in seconds.
// The periods share no factor, so the whole picture takes hours to repeat.
type wash struct {
	tint       int
	x, y       float64
	ax, ay     float64
	tx, ty     float64
	px, py     float64
	size, gain float64
}

var washes = [...]wash{
	{tint: 0, x: 0.20, y: 0.26, ax: 0.17, ay: 0.15, tx: 29, ty: 37, px: 0.10, py: 0.60, size: 0.52, gain: 1.00},
	{tint: 1, x: 0.82, y: 0.22, ax: 0.15, ay: 0.19, tx: 31, ty: 23, px: 0.45, py: 0.05, size: 0.47, gain: 0.90},
	{tint: 2, x: 0.64, y: 0.88, ax: 0.21, ay: 0.13, tx: 41, ty: 27, px: 0.80, py: 0.35, size: 0.50, gain: 0.80},
	{tint: 0, x: 0.08, y: 0.92, ax: 0.13, ay: 0.15, tx: 23, ty: 43, px: 0.30, py: 0.85, size: 0.40, gain: 0.75},
}

// flow is the state of the moving ground, kept by the app and reached by every
// piece that has to continue it (see grounded).
type flow struct {
	style settings.GroundMotion
	dots  settings.DotStyle
	win   ui.Rect // the window, as the ground last painted it
	tints [3]ui.Color
	dark  bool
	phase float64 // seconds the washes have drifted
	rate  float64 // how fast they drift now: 1 at rest, quicker while a job runs
	busy  bool
	quiet bool    // the page in front is dense with content
	level float64 // how strongly the ground is drawn, eased towards quiet's level
	last  time.Time

	// The pointer, for the dots that follow it: where it is, where the light
	// that trails it has got to, and how lit that is.
	ptrX, ptrY   float64
	ptrOver      bool
	glowX, glowY float64
	glow         float64
}

// step moves the washes on by the time since the last frame. A long gap, as a
// hidden window leaves, counts as one frame: the drift resumes, it never jumps.
func (f *flow) step(pt *ui.Painter, win ui.Rect) {
	f.win = win
	now := pt.Now()
	rest := 1.0
	if f.quiet {
		rest = 0.42
	}
	if f.level == 0 || pt.Preferences().ReduceMotion {
		f.level = rest
	}
	if pt.Preferences().ReduceMotion {
		f.last = now
		return
	}
	if f.rate == 0 {
		f.rate = 1
	}
	if !f.last.IsZero() {
		if d := min(now.Sub(f.last).Seconds(), 0.1); d > 0 {
			// Work stirs the ground: it picks up over a second and calms again after.
			to := 1.0
			if f.busy {
				to = 3.4
			}
			f.rate += (to - f.rate) * min(1, d*1.6)
			f.level += (rest - f.level) * (1 - math.Exp(-d*5))
			f.phase += d * f.rate
			// The light trails the pointer and fades once it leaves the window.
			k := 1 - math.Exp(-d*9)
			lit := 0.0
			if f.ptrOver {
				lit = 1
				if f.glow < 0.02 {
					f.glowX, f.glowY = f.ptrX, f.ptrY
				}
			}
			f.glowX += (f.ptrX - f.glowX) * k
			f.glowY += (f.ptrY - f.glowY) * k
			f.glow += (lit - f.glow) * (1 - math.Exp(-d*4))
		}
	}
	f.last = now
	pt.AnimationFrameRate(30)
}

// paint draws the ground's motion as it is now, in the window's own
// coordinates: whatever is clipped to a part of the window shows that part of
// it. clip is the part being painted, for the styles made of many small marks.
func (f *flow) paint(pt *ui.Painter, clip ui.Rect) {
	if f.win.W <= 0 || f.win.H <= 0 {
		return
	}
	switch f.style {
	case settings.GroundAurora:
		f.aurora(pt)
	case settings.GroundWaves:
		f.waves(pt)
	case settings.GroundBokeh:
		f.bokeh(pt, clip)
	case settings.GroundGrid:
		f.grid(pt, clip)
	default:
		f.washes(pt)
	}
}

// lift is how much stronger a tint is laid on paper than on a deep ground,
// where the same tint glows.
func (f *flow) lift() float64 {
	if f.dark {
		return 1
	}
	return 1.7
}

// turn is sin of a whole number of turns: the unit every loop here is timed in.
func turn(x float64) float64 { return math.Sin(2 * math.Pi * x) }

// soft is a radial fade from col at a to nothing, with no edge to find.
func soft(col ui.Color, a float32) []ui.GradientStop {
	return []ui.GradientStop{
		{Color: col.Alpha(a), At: 0},
		{Color: col.Alpha(a * 0.82), At: 0.22},
		{Color: col.Alpha(a * 0.5), At: 0.45},
		{Color: col.Alpha(a * 0.2), At: 0.68},
		{Color: col.Alpha(a * 0.05), At: 0.86},
		{Color: col.Alpha(0), At: 1},
	}
}

// washes: a few wide fields of colour drift on slow loops and pass through
// one another, so the window is never quite the same twice and never busy.
func (f *flow) washes(pt *ui.Painter) {
	w, h := float64(f.win.W), float64(f.win.H)
	strength := 0.2 * f.lift()
	span := max(w, h)
	t := f.phase + 11 // a start where the washes sit well apart
	for i, b := range washes {
		x := float64(f.win.X) + w*(b.x+b.ax*math.Sin(2*math.Pi*(t/b.tx+b.px)))
		y := float64(f.win.Y) + h*(b.y+b.ay*math.Cos(2*math.Pi*(t/b.ty+b.py)))
		rad := span * b.size * (1 + 0.1*math.Sin(2*math.Pi*t/(53+float64(i)*7)))
		col, a := f.tints[b.tint], float32(strength*b.gain)
		pt.FillRadialGradient(
			ui.Rect{X: float32(x - rad), Y: float32(y - rad), W: float32(2 * rad), H: float32(2 * rad)},
			ui.RadialGradient{Radius: float32(rad), Stops: soft(col, a)}, 0)
	}
}

// curtain is one band of the aurora: where it hangs, how it sways and how
// fast light runs along its rays.
type curtain struct {
	tint         int
	y, sway      float64 // height in the window and how far the band bends
	bends, light float64 // bends across the width, bright patches across the width
	tSway, tRun  float64 // seconds for the band to sway once, for a patch to pass
	reach, gain  float64 // how tall the rays are, in window heights
}

var curtains = [...]curtain{
	{tint: 0, y: 0.20, sway: 0.07, bends: 1.1, light: 1.6, tSway: 23, tRun: 13, reach: 0.34, gain: 1.0},
	{tint: 1, y: 0.34, sway: 0.09, bends: 0.8, light: 2.3, tSway: 31, tRun: 17, reach: 0.30, gain: 0.8},
	{tint: 2, y: 0.12, sway: 0.05, bends: 1.7, light: 1.2, tSway: 19, tRun: 11, reach: 0.24, gain: 0.6},
}

// aurora: bands of tall rays hang across the upper window and sway, and
// patches of light run along them, so the rays brighten and lengthen in turn.
func (f *flow) aurora(pt *ui.Painter) {
	w, h := float64(f.win.W), float64(f.win.H)
	t := f.phase + 5
	const rays = 27
	rx := w * 0.055
	for ci, cur := range curtains {
		col := f.tints[cur.tint]
		for i := 0; i < rays; i++ {
			u := float64(i) / (rays - 1)
			x := float64(f.win.X) + w*(-0.06+1.12*u)
			y := float64(f.win.Y) + h*(cur.y+cur.sway*turn(u*cur.bends+t/cur.tSway))
			// A broad patch of light passing along the band, broken into rays
			// by a finer, slower ripple.
			lum := 0.5 + 0.5*turn(u*cur.light-t/cur.tRun+float64(ci)*0.3)
			lum *= 0.55 + 0.45*turn(u*6.3+t/(cur.tRun*1.7)+float64(ci)*0.41)
			lum = 0.12 + 0.88*lum*lum
			stretch := h * cur.reach * (0.6 + 0.7*lum) / rx
			a := float32(0.17 * f.lift() * cur.gain * lum)
			pt.Transform(ui.Scaling(1, float32(stretch)), float32(x), float32(y), func() {
				pt.FillRadialGradient(
					ui.Rect{X: float32(x - rx), Y: float32(y - rx), W: float32(2 * rx), H: float32(2 * rx)},
					ui.RadialGradient{Radius: float32(rx), Stops: soft(col, a)}, 0)
			})
		}
	}
}

// swell is one layer of water: its level, how high and long its waves are and
// which way they travel, in window widths a second.
type swell struct {
	tint               int
	level, rise, waves float64
	speed, gain        float64
}

var swells = [...]swell{
	{tint: 1, level: 0.60, rise: 0.030, waves: 1.3, speed: 0.021, gain: 0.55},
	{tint: 0, level: 0.70, rise: 0.034, waves: 1.0, speed: -0.027, gain: 0.70},
	{tint: 2, level: 0.79, rise: 0.028, waves: 1.6, speed: 0.034, gain: 0.60},
	{tint: 0, level: 0.89, rise: 0.024, waves: 1.2, speed: -0.043, gain: 0.90},
}

// waves: layers of water fill the lower window, each rolling its own way, the
// nearer ones lower, quicker and deeper in colour.
func (f *flow) waves(pt *ui.Painter) {
	w, h := float64(f.win.W), float64(f.win.H)
	x0, y0 := float64(f.win.X), float64(f.win.Y)
	t := f.phase + 3
	const step = 12.0
	for li, l := range swells {
		col := f.tints[l.tint]
		path := &ui.Path{}
		crest := make([][2]float32, 0, int(w/step)+4)
		for x := -step; x <= w+step; x += step {
			u := x / w
			y := h * (l.level + l.rise*(0.7*turn(u*l.waves+t*l.speed)+0.3*turn(u*l.waves*2.3-t*l.speed*1.9+float64(li)*0.27)))
			px, py := float32(x0+x), float32(y0+y)
			if len(crest) == 0 {
				path.MoveTo(px, py)
			} else {
				path.LineTo(px, py)
			}
			crest = append(crest, [2]float32{px, py})
		}
		path.LineTo(float32(x0+w+step), float32(y0+h+2)).LineTo(float32(x0-step), float32(y0+h+2)).Close()
		a := float32(0.15 * f.lift() * l.gain)
		pt.FillPathGradient(path, ui.LinearGradient{From: col.Alpha(a), To: col.Alpha(a * 0.3), Angle: 180})
		pt.StrokePolyline(crest, 1, col.Alpha(a*1.5))
	}
}

// scatter is a fixed number between 0 and 1 for the i-th mark's k-th trait:
// the same marks every frame, with no state to keep.
func scatter(i, k int) float64 {
	v := math.Sin(float64(i)*12.9898+float64(k)*78.233) * 43758.5453
	return v - math.Floor(v)
}

// bokeh: soft discs of light rise through the window at their own pace,
// swaying a little, each fading in from below and out before the top.
func (f *flow) bokeh(pt *ui.Painter, clip ui.Rect) {
	w, h := float64(f.win.W), float64(f.win.H)
	t := f.phase + 40
	const discs = 30
	for i := 0; i < discs; i++ {
		life := 20 + 26*scatter(i, 1)
		prog := t/life + scatter(i, 2)
		prog -= math.Floor(prog)
		big := scatter(i, 6)
		rad := 12 + 74*big*big
		x := float64(f.win.X) + w*(scatter(i, 3)+0.03*turn(t/(9+7*scatter(i, 4))+scatter(i, 5)))
		y := float64(f.win.Y) + h*(1.14-1.28*prog)
		if x+rad < float64(clip.X) || x-rad > float64(clip.X+clip.W) || y+rad < float64(clip.Y) || y-rad > float64(clip.Y+clip.H) {
			continue
		}
		glow := math.Sin(math.Pi*prog) * (0.6 + 0.4*turn(t/(5+6*scatter(i, 7))+scatter(i, 8)))
		// Large discs are far and faint, small ones near and bright.
		a := float32(f.lift() * glow * (0.22 - 0.13*big))
		col := f.tints[i%3]
		pt.FillRadialGradient(
			ui.Rect{X: float32(x - rad), Y: float32(y - rad), W: float32(2 * rad), H: float32(2 * rad)},
			ui.RadialGradient{Radius: float32(rad), Stops: []ui.GradientStop{
				{Color: col.Alpha(a), At: 0},
				{Color: col.Alpha(a * 0.92), At: 0.6},
				{Color: col.Alpha(a * 0.4), At: 0.86},
				{Color: col.Alpha(0), At: 1},
			}}, 0)
	}
}

// dot is what the field makes of one dot this frame: how far it has moved
// from its place on the grid, how lit it is, from 0 to 1, and, for a field
// that colours its own dots, where among the three tints it is, from 0 to 3
// (below zero leaves the colour to the dot's place in the window).
type dot struct{ dx, dy, v, hue float64 }

// near is a fixed number between 0 and 1 for a trait of the dot in column i,
// row j, as scatter is for a single index.
func near(i, j, k int) float64 { return scatter(i*131+j*17, k) }

// dotAt is the field of each dot style: x and y are the dot's place in the
// window, i and j its column and row, t the ground's clock.
func (f *flow) dotAt(i, j int, x, y, t float64) dot {
	w, h := float64(f.win.W), float64(f.win.H)
	swell := func() float64 {
		v := 0.5 + (math.Sin(x*0.011+t*0.8)+math.Sin(y*0.014-t*0.6)+math.Sin((x+y)*0.007+t*0.45))/6
		return v * v
	}
	switch f.dots {
	case settings.DotsRipple:
		// Rings leave the middle of the window one after another, a few dots
		// wide, and dim a little as they spread.
		// Each ring keeps one tint all the way out, and the next ring takes
		// the next: the field is never one colour.
		d := math.Hypot(x-w*0.5, y-h*0.44)
		at := d/230 - t/5.2
		s := 0.5 + 0.5*turn(at)
		ring := math.Mod(math.Round(at-0.25), 3)
		if ring < 0 {
			ring += 3
		}
		return dot{v: s * s * s / (1 + d/1500), hue: ring}

	case settings.DotsMesh:
		// The field is a sheet seen from above: a roll passes under it, lifting
		// the dots towards the eye, where they are larger and brighter.
		// Each roll keeps one tint as it crosses the window and the next roll
		// takes the next, shading into it through the trough between them.
		roll := x*0.0085 + y*0.003 + t*0.85
		z := 0.6*math.Sin(roll) + 0.4*math.Sin(y*0.013-x*0.004-t*0.6)
		lean := math.Cos(roll)
		u := 0.5 + 0.5*z
		hue := math.Mod(roll/(2*math.Pi)-0.25, 3)
		if hue < 0 {
			hue += 3
		}
		// Whole at a crest, a half in the trough after it: hold the tint
		// across the crest and change it within the trough.
		crest, into := math.Modf(hue)
		hue = math.Mod(crest+max(0, min(1, (into-0.5)*3+0.5)), 3)
		return dot{dx: lean * 5, dy: -z * 12, v: 0.16 + 0.84*u*math.Sqrt(u), hue: hue}

	case settings.DotsTwinkle:
		// Each dot keeps its own slow clock and is lit for a short part of it.
		s := turn(t/(3.2+6.5*near(i, j, 1)) + near(i, j, 2))
		if s <= 0 {
			return dot{hue: -1}
		}
		s *= s
		return dot{v: s * s * s, hue: float64((i*7 + j*3) % 3)}

	case settings.DotsRain:
		// Some columns carry a streak: a bright head falling at its own speed
		// and a tail thinning out behind it, then a wait before the next.
		if scatter(i, 1) > 0.78 {
			return dot{hue: -1}
		}
		rows := h / dotGap
		tail := 8 + 8*scatter(i, 3)
		cycle := rows + tail + 14*scatter(i, 4)
		pos := math.Mod(t*(2.6+4.6*scatter(i, 2))+scatter(i, 5)*cycle, cycle)
		d := pos - float64(j)
		if d < 0 || d > tail {
			return dot{hue: -1}
		}
		return dot{v: math.Pow(1-d/tail, 1.3), hue: float64(i % 3)}

	case settings.DotsPointer:
		// A faint swell everywhere, and under the pointer a pool of light the
		// dots rise into and lean away from.
		base := 0.3 * swell()
		if f.glow < 0.01 {
			return dot{v: base, hue: -1}
		}
		px, py := x-f.glowX, y-f.glowY
		d := math.Hypot(px, py)
		g := f.glow * math.Exp(-(d*d)/(150*150))
		push := g * 9 / max(d, 1)
		return dot{dx: px * push, dy: py * push, v: max(base, g), hue: -1}
	}
	return dot{v: swell(), hue: -1}
}

const dotGap = 26.0

// grid: an even field of dots that a slow motion passes through, lighting and
// enlarging the dots it reaches (see dotAt for the motions).
func (f *flow) grid(pt *ui.Painter, clip ui.Rect) {
	w := float64(f.win.W)
	x0, y0 := float64(f.win.X), float64(f.win.Y)
	t := f.phase
	lift := f.lift()
	// One cell of margin: a dot may have moved into the part being painted.
	i0, i1 := int(math.Floor((float64(clip.X)-x0)/dotGap))-1, int(math.Ceil((float64(clip.X+clip.W)-x0)/dotGap))+1
	j0, j1 := int(math.Floor((float64(clip.Y)-y0)/dotGap))-1, int(math.Ceil((float64(clip.Y+clip.H)-y0)/dotGap))+1
	for j := max(0, j0); j <= j1; j++ {
		y := (float64(j) + 0.5) * dotGap
		if y > float64(f.win.H) {
			break
		}
		for i := max(0, i0); i <= i1; i++ {
			x := (float64(i) + 0.5) * dotGap
			if x > w {
				break
			}
			d := f.dotAt(i, j, x, y, t)
			r := float32(0.9 + 2.3*d.v)
			a := float32(min(1, lift*(0.07+0.58*d.v)) * f.level)
			var col ui.Color
			if d.hue >= 0 {
				n := int(d.hue) % 3
				col = f.tints[n].Mix(f.tints[(n+1)%3], float32(d.hue-math.Floor(d.hue)))
			} else {
				// Across the window the dots run through all three tints.
				u := 2 * x / w
				n := min(1, int(u))
				col = f.tints[n].Mix(f.tints[n+1], float32(u-float64(n)))
			}
			pt.Fill(ui.Rect{X: float32(x0+x+d.dx) - r, Y: float32(y0+y+d.dy) - r, W: 2 * r, H: 2 * r}, col.Alpha(a), r)
		}
	}
}

// flowGround turns the moving ground on for this frame: it draws on ground and
// p carries it to the bars that sit over scrolling content. The tints follow
// the section as the flat colour does.
func (a *app) flowGround(ground ui.Element, p *macPalette, tone int) {
	f := &a.flow
	for i, col := range flowTints[tone] {
		f.tints[i] = ground.AnimateColor("wash-"+strconv.Itoa(i), col, animGround)
	}
	f.style, f.dots, f.dark, f.busy = a.prefs.Ground, a.prefs.Dots, p.dark, a.job != jobIdle
	f.ptrOver = false
	if f.style == settings.GroundGrid && f.dots == settings.DotsPointer {
		// Asking is what has the window build again as the pointer moves.
		if x, y, ok := ground.PointerPosition(); ok {
			f.ptrX, f.ptrY, f.ptrOver = float64(x), float64(y), true
		}
	}
	p.flow = f
	ground.Draw(func(pt *ui.Painter, r ui.Rect) {
		f.step(pt, r)
		f.paint(pt, r)
	})
}

// grounded fills el with the ground as it is right behind it, so a bar laid
// over a scrolling list hides the rows and nothing else: the flat colour, or
// the very washes the window is drawing there.
func grounded(el ui.Element, p macPalette) ui.Element {
	f := p.flow
	if f == nil {
		return el.Background(p.canvas)
	}
	return el.Draw(func(pt *ui.Painter, r ui.Rect) {
		pt.Clip(r, 0, func() {
			pt.Fill(r, p.canvas, 0)
			f.paint(pt, r)
		})
	})
}

// veil is a strip of ground laid over the edge of scrolling content, fading
// out along angle: each stop is how opaque it is and where.
func veil(el ui.Element, p macPalette, angle float32, stops ...[2]float32) ui.Element {
	if p.flow == nil {
		g := ui.LinearGradient{Angle: angle, Oklab: true}
		for _, s := range stops {
			g.Stops = append(g.Stops, ui.GradientStop{Color: p.canvas.Alpha(s[0]), At: s[1]})
		}
		return el.LinearGradient(g)
	}
	// The same strip of the moving ground, shown through a mask of that shape.
	g := ui.LinearGradient{Angle: angle}
	for _, s := range stops {
		g.Stops = append(g.Stops, ui.GradientStop{Color: ui.RGBA(0, 0, 0, s[0]), At: s[1]})
	}
	return grounded(el, p).MaskLinearGradient(g)
}
