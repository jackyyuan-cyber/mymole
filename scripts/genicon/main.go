// Command genicon draws the app icon: Mount Fuji seen in a computer's screen.
// A few plain shapes on a quiet ground, so it reads as a mark rather than a
// picture; the snow cap is the blank the name 余白 stands for. Everything is
// computed per pixel, so the icon is reproducible and has no source bitmap.
//
//	go run ./scripts/genicon                           # writes resources/icon.png
//	go run ./scripts/genicon -style night -form full -o /tmp/icon.png
//	go run ./scripts/genicon -sheet /tmp/sheet.png     # every form in every style
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
)

const (
	canvas = 1024.0
	body   = 412.0 // half the icon body: macOS leaves a 100 px margin on a 1024 canvas
)

type rgb struct{ r, g, b float64 }

func hex(s string) rgb {
	var r, g, b int
	fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b)
	return rgb{float64(r) / 255, float64(g) / 255, float64(b) / 255}
}

func mix(a, b rgb, t float64) rgb {
	t = clamp(t, 0, 1)
	return rgb{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}

// add brightens a by light of colour b: what a glow does to what it falls on.
func add(a, b rgb, t float64) rgb {
	t = clamp(t, 0, 1)
	return rgb{a.r + (1-a.r)*b.r*t, a.g + (1-a.g)*b.g*t, a.b + (1-a.b)*b.b*t}
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func smooth(e0, e1, v float64) float64 {
	t := clamp((v-e0)/(e1-e0), 0, 1)
	return t * t * (3 - 2*t)
}

// cover turns a signed distance (negative inside) into edge coverage.
func cover(d float64) float64 { return clamp(0.5-d, 0, 1) }

// falloff is light fading with distance from an edge: 1 on it, 1/e at `reach`.
func falloff(d, reach float64) float64 { return math.Exp(-math.Max(d, 0) / reach) }

type stop struct {
	at float64
	c  rgb
}

// ramp is a gradient through several stops.
func ramp(t float64, s ...stop) rgb {
	if t <= s[0].at {
		return s[0].c
	}
	for i := 1; i < len(s); i++ {
		if t <= s[i].at {
			return mix(s[i-1].c, s[i].c, (t-s[i-1].at)/(s[i].at-s[i-1].at))
		}
	}
	return s[len(s)-1].c
}

func hash(ix, iy int, seed uint32) float64 {
	h := uint32(ix)*374761393 + uint32(iy)*668265263 + seed*2246822519
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h) / 4294967296.0
}

// squircle is the distance to the icon body: a superellipse, whose corners
// run on continuously instead of meeting the sides at a point.
func squircle(x, y, half float64) float64 {
	const n = 5.0
	ax, ay := math.Abs(x)/half, math.Abs(y)/half
	f := math.Pow(math.Pow(ax, n)+math.Pow(ay, n), 1/n)
	// Scale by the gradient so the edge is one pixel wide all the way round.
	g := math.Hypot(math.Pow(ax, n-1), math.Pow(ay, n-1)) / math.Max(math.Pow(f, n-1), 1e-9)
	return (f - 1) * half / math.Max(g, 1e-9)
}

// rrect is the distance to a rounded rectangle centred on the origin.
func rrect(x, y, hw, hh, r float64) float64 {
	qx, qy := math.Abs(x)-hw+r, math.Abs(y)-hh+r
	return math.Min(math.Max(qx, qy), 0) + math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) - r
}

// px is the pixel being built up, back to front.
type px struct{ c rgb }

func (p *px) over(c rgb, a float64) { p.c = mix(p.c, c, a) }
func (p *px) glow(c rgb, a float64) { p.c = add(p.c, c, a) }

// --- the mountain ---

// vf is a point on a snow line: v runs -1..1 from shoulder to shoulder, f is
// how far down the snow comes there, 0..1.
type vf struct{ v, f float64 }

// fuji is the mountain: a small summit, and long slopes that leave it steeply
// and flatten all the way out to the foot.
type fuji struct {
	cx, peakY, baseY float64
	top              float64 // half width of the summit
	left, right      float64 // how far the foot lies from the axis on either side
	curve            float64 // how sharply the slopes flatten out
	rim              float64 // height of the bumps along the crater rim
	reach, depth     float64 // where the snow line hangs from, and how far it dips, as shares of the height
	line             []vf    // the snow line

	pts [][2]float64 // the snow line laid out, set by prepare
}

// surface is the height of the outline at x.
func (m *fuji) surface(x float64) float64 {
	dx, side := x-m.cx, m.right
	if dx < 0 {
		dx, side = -dx, m.left
	}
	if dx <= m.top {
		// The crater rim: three low bumps, the left one a little the highest.
		s := (x - m.cx + m.top) / (2 * m.top)
		b := math.Sin(3 * math.Pi * s)
		return m.peakY - m.rim*b*b*(1-0.45*s)
	}
	u := math.Min((dx-m.top)/(side-m.top), 1)
	return m.peakY + (m.baseY-m.peakY)*(1-math.Exp(-m.curve*u))/(1-math.Exp(-m.curve))
}

// shoulder is how far from the axis the outline has dropped by the share f
// of the mountain's height, on the side whose foot lies `side` away.
func (m *fuji) shoulder(f, side float64) float64 {
	u := -math.Log(1-f*(1-math.Exp(-m.curve))) / m.curve
	return m.top + u*(side-m.top)
}

func (m *fuji) prepare() {
	if len(m.pts) > 0 {
		return
	}
	h := m.baseY - m.peakY
	l, r := m.shoulder(m.reach, m.left), m.shoulder(m.reach, m.right)
	for _, p := range m.line {
		half := r
		if p.v < 0 {
			half = l
		}
		m.pts = append(m.pts, [2]float64{m.cx + p.v*half, m.peakY + h*(m.reach+m.depth*p.f)})
	}
}

// dist is the distance to the mountain standing on its base line, negative
// inside it.
func (m *fuji) dist(x, y float64) float64 {
	xc := clamp(x, m.cx-m.left, m.cx+m.right)
	top := m.surface(xc)
	inside := x == xc && y >= top
	// The outline is no further away than it is straight up or down.
	r := math.Hypot(x-xc, top-y)
	switch {
	case inside && r > 60:
		return math.Max(-r, y-m.baseY) // deep inside, where only the sign matters
	case !inside && r > 500:
		return r // nothing is drawn this far from the mountain
	}
	best := r
	for j := -12; j <= 12; j++ {
		xs := clamp(x+r*float64(j)/12, m.cx-m.left, m.cx+m.right)
		best = math.Min(best, math.Hypot(xs-x, m.surface(xs)-y))
	}
	if inside {
		return math.Max(-best, y-m.baseY)
	}
	return best
}

// snow is how much of (x, y) lies above the snow line, and how far the line is.
func (m *fuji) snow(x, y float64) (snowCap, d float64) {
	above := false
	d = math.Inf(1)
	for i := 1; i < len(m.pts); i++ {
		a, b := m.pts[i-1], m.pts[i]
		ex, ey := b[0]-a[0], b[1]-a[1]
		t := clamp(((x-a[0])*ex+(y-a[1])*ey)/(ex*ex+ey*ey), 0, 1)
		d = math.Min(d, math.Hypot(x-a[0]-t*ex, y-a[1]-t*ey))
		if x >= a[0] && x < b[0] {
			above = y < a[1]+(x-a[0])/ex*ey
		}
	}
	if above {
		return clamp(0.5+d, 0, 1), d
	}
	return clamp(0.5-d, 0, 1), d
}

// height is 0 at the summit and 1 at the foot.
func (m *fuji) height(y float64) float64 { return clamp((y-m.peakY)/(m.baseY-m.peakY), 0, 1) }

// ragged is a snow line of uneven points, as the snow lies in spring.
var ragged = []vf{{-1, 0}, {-0.72, 0.62}, {-0.50, 0.18}, {-0.22, 1}, {0.04, 0.30}, {0.30, 0.80}, {0.56, 0.12}, {0.80, 0.50}, {1, 0}}

// --- the forms: how the mountain and the computer come together ---

// form is one composition. shape gives, at a point, the distance to the
// computer's solid parts and to its screen, the distance to its whole
// silhouette (for shadows and glows), and how far down the screen the point is.
type form struct {
	name, note string
	m          *fuji
	cut        bool // the screen is solid and the mountain is cut out of it
	flush      bool // the screen is the icon itself
	shape      func(x, y float64) (device, screen, solid, t float64)
}

const line = 16.0 // the width of a bezel

func laptopShape(x, y float64) (device, screen, solid, t float64) {
	const cy, hw, hh, r = -22.0, 302.0, 196.0, 40.0
	outer := rrect(x, y-cy, hw, hh, r)
	screen = rrect(x, y-cy, hw-line, hh-line, r-line)
	// The base, with the thumb scoop in its front edge.
	base := math.Max(rrect(x, y-(cy+hh+30), 358, 12, 12), -rrect(x, y-(cy+hh+19), 52, 8, 8))
	return math.Min(math.Max(outer, -screen), base), screen, math.Min(outer, base), (y - cy + hh) / (2 * hh)
}

func displayShape(x, y float64) (device, screen, solid, t float64) {
	const cy, hw, hh, r = -36.0, 312.0, 200.0, 44.0
	outer := rrect(x, y-cy, hw, hh, r)
	screen = rrect(x, y-cy, hw-line, hh-line, r-line)
	stand := math.Min(rrect(x, y-(cy+hh+24), 30, 28, 2), rrect(x, y-(cy+hh+58), 118, 10, 10))
	return math.Min(math.Max(outer, -screen), stand), screen, math.Min(outer, stand), (y - cy + hh) / (2 * hh)
}

// fullShape makes the icon itself the screen: all there is of the computer is
// its bezel, and the camera housing let into the top of it.
func fullShape(x, y float64) (device, screen, solid, t float64) {
	const bezel = 22.0
	screen = squircle(x, y, body-bezel)
	housing := rrect(x, y+body-bezel, 74, 26, 16)
	return math.Min(-screen, housing), screen, math.Inf(1), (y + body) / (2 * body)
}

var (
	inLaptop  = &fuji{cx: 0, peakY: -70, baseY: 158, top: 30, left: 336, right: 336, curve: 1.8, rim: 5, reach: 0.20, depth: 0.15, line: ragged}
	inDisplay = &fuji{cx: 0, peakY: -86, baseY: 148, top: 30, left: 346, right: 346, curve: 1.8, rim: 5, reach: 0.20, depth: 0.15, line: ragged}
	inFull    = &fuji{cx: 0, peakY: 6, baseY: 400, top: 44, left: 640, right: 640, curve: 1.7, rim: 7, reach: 0.21, depth: 0.15, line: ragged}
)

var forms = []form{
	{name: "laptop", note: "笔记本 · 山在屏幕里", m: inLaptop, shape: laptopShape},
	{name: "cutout", note: "镂空 · 屏幕是实的，山是留白", m: inLaptop, shape: laptopShape, cut: true},
	{name: "display", note: "显示器 · 山在屏幕里", m: inDisplay, shape: displayShape},
	{name: "full", note: "满屏 · 整个图标就是屏幕", m: inFull, shape: fullShape, flush: true},
}

// layers is how much of a point each part of a form covers.
type layers struct {
	device, sky, slope, snow float64
	outline                  float64 // the line round the snow cap, for styles that leave the cap blank
	seam                     float64 // the line between cap and slope, for styles that draw both alike
	e, t                     float64 // how far down the mountain, and down the screen
}

func (f *form) at(x, y float64) layers {
	dd, sd, _, t := f.shape(x, y)
	l := layers{device: cover(dd), e: f.m.height(y), t: clamp(t, 0, 1)}
	scr := cover(sd) * (1 - l.device)
	md := f.m.dist(x, y)
	mt := scr * cover(md)
	l.sky = scr - mt
	if mt > 0 {
		snowCap, d := f.m.snow(x, y)
		l.snow, l.slope = mt*snowCap, mt*(1-snowCap)
		l.outline = l.snow * (1 - cover(md+13))
		l.seam = mt * cover(d-5)
	}
	return l
}

// solid is the distance to the form's silhouette.
func (f *form) solid(x, y float64) float64 {
	_, _, s, _ := f.shape(x, y)
	return s
}

type style struct {
	name, note string
	draw       func(f *form, x, y float64) rgb // inside the body; x, y from the centre
	shadow     rgb
	rim        float64 // strength of the lit upper edge
	shade      float64 // strength of the shaded lower edge
}

var (
	white = hex("#FFFFFF")
	black = hex("#000000")
)

// --- ink: the app's own paper and ink ---

var (
	paper    = []stop{{0, hex("#FEFDFB")}, {1, hex("#F1EEE7")}}
	inkTop   = hex("#2C2C2A")
	inkLow   = hex("#161615")
	inkShade = hex("#6B6455")
)

func ink(f *form, x, y float64) rgb {
	p := px{c: ramp((y+body)/(2*body), paper...)}
	p.over(inkShade, 0.20*smooth(48, -14, f.solid(x, y-18)))
	l := f.at(x, y)
	col := mix(inkTop, inkLow, smooth(-body*0.6, body*0.6, y))
	glass := mix(p.c, white, 0.7)
	if f.flush {
		glass = p.c
	}
	if f.cut {
		// A screen of ink, the mountain left as blank paper, one line for the snow.
		p.over(col, l.sky+l.seam)
		p.over(white, l.slope+l.snow-l.seam)
	} else {
		// The mountain in ink, its snow left blank and held in by a line.
		p.over(glass, l.sky+l.snow-l.outline)
		p.over(col, l.slope+l.outline)
	}
	p.over(col, l.device)
	return p.c
}

// --- night: graphite, the screen the only light ---

var (
	graphite   = []stop{{0, hex("#23252C")}, {0.55, hex("#15161A")}, {1, hex("#0B0C0E")}}
	nightSky   = []stop{{0, hex("#0C1130")}, {0.6, hex("#1B2A72")}, {1, hex("#3C55C4")}}
	nightSlope = []stop{{0.15, hex("#B4C9FF")}, {0.6, hex("#6C88F2")}, {1, hex("#3F58C8")}}
	nightLit   = []stop{{0, hex("#C2D2FF")}, {1, hex("#4B66E4")}}
	nightGlow  = hex("#4668E8")
	snowCool   = hex("#DDE7FF")
	aluTop     = hex("#EDF0F4")
	aluLow     = hex("#8F97A5")
	nightDark  = hex("#101116")
)

func night(f *form, x, y float64) rgb {
	p := px{c: ramp((y+body)/(2*body), graphite...)}
	p.glow(nightGlow, 0.15*falloff(f.solid(x, y), 120))
	l := f.at(x, y)
	if f.cut {
		lit := ramp(l.t, nightLit...)
		p.over(lit, l.sky+l.seam)
		p.over(nightDark, l.slope+l.snow-l.seam)
	} else {
		p.over(ramp(l.t, nightSky...), l.sky)
		p.over(ramp(l.e, nightSlope...), l.slope)
		p.over(mix(white, snowCool, l.e/(f.m.reach+f.m.depth)), l.snow)
	}
	metal := mix(aluTop, aluLow, smooth(-body*0.6, body*0.6, y))
	if f.flush {
		metal = black
	}
	p.over(metal, l.device)
	return p.c
}

// --- indigo: a white mark on Hokusai's blue ---

var (
	indigoSky   = []stop{{0, hex("#4B78E6")}, {1, hex("#1D3792")}}
	indigoShade = hex("#0E1F66")
)

func indigo(f *form, x, y float64) rgb {
	p := px{c: ramp((y+body)/(2*body), indigoSky...)}
	p.glow(white, 0.14*falloff(math.Hypot(x+240, y+340), 360))
	p.over(indigoShade, 0.26*smooth(52, -14, f.solid(x, y-20)))
	l := f.at(x, y)
	if f.cut {
		p.over(white, l.sky+l.seam)
	} else {
		// The cap solid, the slope a veil that thins toward the foot.
		if !f.flush {
			p.over(white, 0.12*l.sky)
		}
		p.over(white, (0.60-0.26*l.e)*l.slope)
		p.over(white, l.snow)
	}
	p.over(white, l.device)
	return p.c
}

var styles = []style{
	{name: "ink", note: "墨 · 纸与墨", draw: ink, shadow: hex("#4A4538"), shade: 0.07},
	{name: "night", note: "夜 · 石墨底，屏幕发光", draw: night, shadow: hex("#050608"), rim: 0.16},
	{name: "indigo", note: "蓝 · 靛蓝底白色标志", draw: indigo, shadow: hex("#0C1B5A"), rim: 0.26},
}

func render(s style, f *form, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := canvas / float64(size)
	const ss = 4 // supersampling: the snow line is drawn with hard edges
	for iy := 0; iy < size; iy++ {
		for ix := 0; ix < size; ix++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(ix)+(float64(sx)+0.5)/ss)*scale - canvas/2
					y := (float64(iy)+(float64(sy)+0.5)/ss)*scale - canvas/2
					d := squircle(x, y, body)
					// The shadow falls a little below the body.
					ds := squircle(x, y-16, body)
					sh := 0.30 * math.Pow(smooth(46, -8, ds), 1.6)
					in := cover(d / scale)
					alpha := in + (1-in)*sh
					if alpha <= 0 {
						continue
					}
					c := s.shadow
					if in > 0 {
						c = s.draw(f, x, y)
						// The edge of the slab: lit above, in shade below.
						edge := cover((math.Abs(d+2.2) - 2.2) / scale)
						c = mix(c, white, s.rim*edge*smooth(body*0.2, -body, y))
						c = mix(c, black, s.shade*edge*smooth(-body*0.2, body, y))
						c = mix(s.shadow, c, in/alpha)
					}
					r += c.r * alpha
					g += c.g * alpha
					b += c.b * alpha
					a += alpha
				}
			}
			if a <= 0 {
				continue
			}
			// A grain of noise keeps the long gradients from banding.
			n := (hash(ix, iy, 77) - 0.5) * 0.008
			q := func(v float64) uint8 { return uint8(math.Round(255 * clamp(v/a+n, 0, 1))) }
			img.SetNRGBA(ix, iy, color.NRGBA{R: q(r), G: q(g), B: q(b), A: uint8(math.Round(255 * a / (ss * ss)))})
		}
	}
	return img
}

func save(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		log.Fatal(err)
	}
}

// sheet lays out every form (across) in every style (down), then each form
// again at Dock and list sizes on a light and a dark strip, to judge them
// where they will be seen.
func sheet(path string, big int) {
	const pad = 24
	sizes := []int{128, 64, 32}
	cell := big + pad
	gridH := pad + cell*len(styles)
	w, h := pad+cell*len(forms), gridH+2*(128+pad)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	fill := func(r image.Rectangle, c color.NRGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				out.SetNRGBA(x, y, c)
			}
		}
	}
	paste := func(src *image.NRGBA, ox, oy int) {
		b := src.Bounds()
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				s := src.NRGBAAt(x, y)
				d := out.NRGBAAt(ox+x, oy+y)
				a := float64(s.A) / 255
				out.SetNRGBA(ox+x, oy+y, color.NRGBA{
					R: uint8(float64(s.R)*a + float64(d.R)*(1-a)),
					G: uint8(float64(s.G)*a + float64(d.G)*(1-a)),
					B: uint8(float64(s.B)*a + float64(d.B)*(1-a)), A: 255,
				})
			}
		}
	}
	fill(out.Bounds(), color.NRGBA{236, 238, 241, 255})
	fill(image.Rect(0, gridH+128+pad/2, w, h), color.NRGBA{30, 32, 36, 255})
	for col := range forms {
		f := &forms[col]
		ox := pad + col*cell
		for row, s := range styles {
			paste(render(s, f, big), ox, pad+row*cell)
		}
		// The small sizes: the first style on the light strip, the second on the dark.
		for row := 0; row < 2; row++ {
			x := ox
			for _, size := range sizes {
				paste(render(styles[row], f, size), x, gridH+row*(128+pad)+(128-size)/2)
				x += size + 20
			}
		}
	}
	save(path, out)
}

func main() {
	var styleNames, formNames []string
	for _, s := range styles {
		styleNames = append(styleNames, s.name)
	}
	for _, f := range forms {
		f.m.prepare()
		formNames = append(formNames, f.name)
	}
	// The defaults are the icon the app ships with.
	styleName := flag.String("style", "ink", fmt.Sprintf("which treatment to use %v", styleNames))
	formName := flag.String("form", "full", fmt.Sprintf("which composition to draw %v", formNames))
	out := flag.String("o", "resources/icon.png", "where to write the 1024 px icon")
	sheetPath := flag.String("sheet", "", "write a comparison sheet of every form in every style here instead")
	big := flag.Int("big", 300, "size of the large renders on the sheet")
	flag.Parse()

	if *sheetPath != "" {
		sheet(*sheetPath, *big)
		return
	}
	for _, s := range styles {
		for i := range forms {
			if s.name == *styleName && forms[i].name == *formName {
				save(*out, render(s, &forms[i], int(canvas)))
				return
			}
		}
	}
	log.Fatalf("unknown style %q or form %q, want one of %v and %v", *styleName, *formName, styleNames, formNames)
}
