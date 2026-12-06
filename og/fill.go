package og

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	"golang.org/x/image/vector"
)

// Fill paints the inside of a Box.
type Fill interface {
	image(r rect) image.Image
	writeKey(k *keyWriter)
}

// Solid fills with one color.
func Solid(c color.Color) Fill { return solid{c} }

type solid struct{ c color.Color }

func (s solid) image(rect) image.Image { return image.NewUniform(s.c) }

// Stop is a color at a position from 0 to 1 along a gradient.
type Stop struct {
	At    float64
	Color color.Color
}

// LinearGradient fills with a gradient at angle degrees, as in CSS: 0 runs
// bottom to top, 90 left to right, 180 top to bottom.
func LinearGradient(angle float64, stops ...Stop) Fill {
	s := slices.Clone(stops)
	slices.SortStableFunc(s, func(a, b Stop) int {
		switch {
		case a.At < b.At:
			return -1
		case a.At > b.At:
			return 1
		}
		return 0
	})
	return linear{angle: angle, stops: s}
}

type linear struct {
	angle float64
	stops []Stop
}

func (g linear) image(r rect) image.Image {
	rad := g.angle * math.Pi / 180
	dx, dy := math.Sin(rad), -math.Cos(rad)
	length := math.Abs(r.w*dx) + math.Abs(r.h*dy)
	stops := make([]color.NRGBA64, len(g.stops))
	for i, s := range g.stops {
		stops[i] = color.NRGBA64Model.Convert(s.Color).(color.NRGBA64)
	}
	return &gradient{
		bounds: image.Rect(int(math.Floor(r.x)), int(math.Floor(r.y)), int(math.Ceil(r.x+r.w)), int(math.Ceil(r.y+r.h))),
		cx:     r.x + r.w/2, cy: r.y + r.h/2, dx: dx, dy: dy, length: length,
		at: g.stops, colors: stops,
	}
}

type gradient struct {
	bounds         image.Rectangle
	cx, cy, dx, dy float64
	length         float64
	at             []Stop
	colors         []color.NRGBA64
}

func (g *gradient) ColorModel() color.Model { return color.RGBA64Model }
func (g *gradient) Bounds() image.Rectangle { return g.bounds }

func (g *gradient) At(x, y int) color.Color {
	if len(g.colors) == 0 {
		return color.Transparent
	}
	t := 0.5
	if g.length > 0 {
		t = ((float64(x)+0.5-g.cx)*g.dx+(float64(y)+0.5-g.cy)*g.dy)/g.length + 0.5
	}
	if t <= g.at[0].At {
		return g.colors[0]
	}
	for i := 1; i < len(g.at); i++ {
		if t <= g.at[i].At {
			span := g.at[i].At - g.at[i-1].At
			f := 0.0
			if span > 0 {
				f = (t - g.at[i-1].At) / span
			}
			a, b := g.colors[i-1], g.colors[i]
			mix := func(p, q uint16) uint16 { return uint16(math.Round(float64(p) + (float64(q)-float64(p))*f)) }
			return color.NRGBA64{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: mix(a.A, b.A)}
		}
	}
	return g.colors[len(g.colors)-1]
}

// fillRounded paints a rounded rectangle with src, leaving out hole (a ring
// when hole is the inner edge of a border).
func fillRounded(dst *image.RGBA, r rect, radius float64, hole *rect, holeRadius float64, src image.Image) {
	b := image.Rect(int(math.Floor(r.x)), int(math.Floor(r.y)), int(math.Ceil(r.x+r.w)), int(math.Ceil(r.y+r.h)))
	if b.Empty() {
		return
	}
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	z.DrawOp = draw.Over
	ox, oy := float64(b.Min.X), float64(b.Min.Y)
	roundedPath(z, rect{r.x - ox, r.y - oy, r.w, r.h}, radius, false)
	if hole != nil && hole.w > 0 && hole.h > 0 {
		roundedPath(z, rect{hole.x - ox, hole.y - oy, hole.w, hole.h}, holeRadius, true)
	}
	z.Draw(dst, b, src, b.Min)
}

// kappa places cubic control points that approximate a quarter circle.
const kappa = 0.5522847498

// roundedPath adds a rounded rectangle; reverse winds it the other way so it
// cuts a hole in a shape wound forwards.
func roundedPath(z *vector.Rasterizer, r rect, radius float64, reverse bool) {
	rad := max(0, min(radius, r.w/2, r.h/2))
	k := rad * kappa
	x0, y0, x1, y1 := r.x, r.y, r.x+r.w, r.y+r.h
	pt := func(x, y float64) (float32, float32) { return float32(x), float32(y) }
	line := func(x, y float64) { z.LineTo(pt(x, y)) }
	cube := func(ax, ay, bx, by, cx, cy float64) {
		a, b := pt(ax, ay)
		c, d := pt(bx, by)
		e, f := pt(cx, cy)
		z.CubeTo(a, b, c, d, e, f)
	}
	if !reverse {
		z.MoveTo(pt(x0+rad, y0))
		line(x1-rad, y0)
		cube(x1-rad+k, y0, x1, y0+rad-k, x1, y0+rad)
		line(x1, y1-rad)
		cube(x1, y1-rad+k, x1-rad+k, y1, x1-rad, y1)
		line(x0+rad, y1)
		cube(x0+rad-k, y1, x0, y1-rad+k, x0, y1-rad)
		line(x0, y0+rad)
		cube(x0, y0+rad-k, x0+rad-k, y0, x0+rad, y0)
	} else {
		z.MoveTo(pt(x0+rad, y0))
		cube(x0+rad-k, y0, x0, y0+rad-k, x0, y0+rad)
		line(x0, y1-rad)
		cube(x0, y1-rad+k, x0+rad-k, y1, x0+rad, y1)
		line(x1-rad, y1)
		cube(x1-rad+k, y1, x1, y1-rad+k, x1, y1-rad)
		line(x1, y0+rad)
		cube(x1, y0+rad-k, x1-rad+k, y0, x1-rad, y0)
		line(x0+rad, y0)
	}
	z.ClosePath()
}
