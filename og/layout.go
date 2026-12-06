package og

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// Node is one element of a card: Box, Row, Column, Layer, Text, Spacer or
// Grid.
type Node interface {
	// measure returns the size the node needs within maxW x maxH.
	measure(c *ctx, maxW, maxH float64) (w, h float64)
	draw(c *ctx, dst *image.RGBA, r rect)
	writeKey(k *keyWriter)
}

// Insets are space on each side of a box, in pixels.
type Insets struct{ Top, Right, Bottom, Left float64 }

// All returns v on every side.
func All(v float64) Insets { return Insets{v, v, v, v} }

// XY returns x on the left and right and y on the top and bottom.
func XY(x, y float64) Insets { return Insets{y, x, y, x} }

// Border is a box outline drawn inside the box's edge.
type Border struct {
	Width float64
	Color color.Color
}

// Box draws a fill and a border with rounded corners, and lays out Child
// inside its padding. A Box with no Child is a shape, such as an accent bar;
// give it a Width and Height, or put it in a Layer to fill the card.
type Box struct {
	Fill    Fill
	Border  Border
	Radius  float64
	Padding Insets
	// Width and Height fix the box size; zero fits the content.
	Width, Height float64
	Child         Node
}

func (b Box) frame() Insets {
	bw := b.Border.Width
	return Insets{b.Padding.Top + bw, b.Padding.Right + bw, b.Padding.Bottom + bw, b.Padding.Left + bw}
}

func (b Box) measure(c *ctx, maxW, maxH float64) (float64, float64) {
	f := b.frame()
	px, py := f.Left+f.Right, f.Top+f.Bottom
	w, h := b.Width, b.Height
	if b.Child != nil {
		aw, ah := maxW, maxH
		if w > 0 {
			aw = w
		}
		if h > 0 {
			ah = h
		}
		cw, ch := b.Child.measure(c, max(0, aw-px), max(0, ah-py))
		if w == 0 {
			w = cw + px
		}
		if h == 0 {
			h = ch + py
		}
	}
	return min(max(w, px), maxW), min(max(h, py), maxH)
}

func (b Box) draw(c *ctx, dst *image.RGBA, r rect) {
	if b.Fill != nil {
		fillRounded(dst, r, b.Radius, nil, 0, b.Fill.image(r))
	}
	if bw := b.Border.Width; bw > 0 && b.Border.Color != nil {
		inner := r.inset(All(bw))
		fillRounded(dst, r, b.Radius, &inner, max(0, b.Radius-bw), image.NewUniform(b.Border.Color))
	}
	if b.Child != nil {
		b.Child.draw(c, dst, r.inset(b.frame()))
	}
}

// Align places children across a stack: a Row's children vertically, a
// Column's horizontally.
type Align int

// Align values. Start is the zero value.
const (
	Start Align = iota
	Center
	End
	Stretch
)

// Justify distributes the free space along a stack. A Spacer takes the free
// space instead.
type Justify int

// Justify values. JustifyStart is the zero value.
const (
	JustifyStart Justify = iota
	JustifyCenter
	JustifyEnd
	JustifyBetween
)

// Row lays its children out left to right.
type Row struct {
	Gap      float64
	Align    Align
	Justify  Justify
	Children []Node
}

// Column lays its children out top to bottom.
type Column struct {
	Gap      float64
	Align    Align
	Justify  Justify
	Children []Node
}

func (s Row) measure(c *ctx, maxW, maxH float64) (float64, float64) {
	return stackMeasure(c, true, s.Gap, s.Children, maxW, maxH)
}

func (s Row) draw(c *ctx, dst *image.RGBA, r rect) {
	stackDraw(c, dst, r, true, s.Gap, s.Align, s.Justify, s.Children)
}

func (s Column) measure(c *ctx, maxW, maxH float64) (float64, float64) {
	return stackMeasure(c, false, s.Gap, s.Children, maxW, maxH)
}

func (s Column) draw(c *ctx, dst *image.RGBA, r rect) {
	stackDraw(c, dst, r, false, s.Gap, s.Align, s.Justify, s.Children)
}

// stackSizes measures children in order, each within the main-axis space the
// earlier ones left. Spacers measure zero.
func stackSizes(c *ctx, row bool, gap float64, children []Node, mainMax, crossMax float64) (sizes [][2]float64, used, cross float64) {
	sizes = make([][2]float64, len(children))
	left := mainMax - gap*float64(max(0, len(children)-1))
	for i, ch := range children {
		if _, ok := ch.(Spacer); ok || ch == nil {
			continue
		}
		var m, x float64
		if row {
			m, x = ch.measure(c, max(0, left), crossMax)
		} else {
			x, m = ch.measure(c, crossMax, max(0, left))
		}
		sizes[i] = [2]float64{m, x}
		used += m
		left -= m
		cross = max(cross, x)
	}
	return sizes, used, cross
}

func stackMeasure(c *ctx, row bool, gap float64, children []Node, maxW, maxH float64) (float64, float64) {
	mainMax, crossMax := maxH, maxW
	if row {
		mainMax, crossMax = maxW, maxH
	}
	_, used, cross := stackSizes(c, row, gap, children, mainMax, crossMax)
	main := min(used+gap*float64(max(0, len(children)-1)), mainMax)
	if row {
		return main, cross
	}
	return cross, main
}

func stackDraw(c *ctx, dst *image.RGBA, r rect, row bool, gap float64, align Align, justify Justify, children []Node) {
	mainMax, crossMax := r.h, r.w
	if row {
		mainMax, crossMax = r.w, r.h
	}
	sizes, used, _ := stackSizes(c, row, gap, children, mainMax, crossMax)
	free := max(0, mainMax-used-gap*float64(max(0, len(children)-1)))
	spacers := 0
	for _, ch := range children {
		if _, ok := ch.(Spacer); ok {
			spacers++
		}
	}
	pos := 0.0
	switch {
	case spacers > 0:
	case justify == JustifyCenter:
		pos = free / 2
	case justify == JustifyEnd:
		pos = free
	case justify == JustifyBetween && len(children) > 1:
		gap += free / float64(len(children)-1)
	}
	for i, ch := range children {
		if ch == nil {
			continue
		}
		m, x := sizes[i][0], sizes[i][1]
		if _, ok := ch.(Spacer); ok {
			m = free / float64(spacers)
		}
		off := 0.0
		switch align {
		case Center:
			off = (crossMax - x) / 2
		case End:
			off = crossMax - x
		case Stretch:
			x = crossMax
		}
		if row {
			ch.draw(c, dst, rect{r.x + pos, r.y + off, m, x})
		} else {
			ch.draw(c, dst, rect{r.x + off, r.y + pos, x, m})
		}
		pos += m + gap
	}
}

// Spacer takes the free space of a Row or Column, shared equally with other
// Spacers.
type Spacer struct{}

func (Spacer) measure(*ctx, float64, float64) (float64, float64) { return 0, 0 }
func (Spacer) draw(*ctx, *image.RGBA, rect)                      {}

// Layer draws its nodes on top of each other, each in the full area, first
// at the back. Use it to put content over a background and a Grid.
type Layer []Node

func (l Layer) measure(c *ctx, maxW, maxH float64) (float64, float64) {
	var w, h float64
	for _, n := range l {
		if n != nil {
			nw, nh := n.measure(c, maxW, maxH)
			w, h = max(w, nw), max(h, nh)
		}
	}
	return w, h
}

func (l Layer) draw(c *ctx, dst *image.RGBA, r rect) {
	for _, n := range l {
		if n != nil {
			n.draw(c, dst, r)
		}
	}
}

// Grid draws evenly spaced vertical and horizontal lines over its area, a
// subtle background texture when Color is mostly transparent.
type Grid struct {
	Spacing float64
	// Line is the line width in pixels. Default 1.
	Line  float64
	Color color.Color
}

func (Grid) measure(*ctx, float64, float64) (float64, float64) { return 0, 0 }

func (g Grid) draw(_ *ctx, dst *image.RGBA, r rect) {
	if g.Spacing <= 0 || g.Color == nil {
		return
	}
	lw := int(math.Max(1, math.Round(g.Line)))
	src := image.NewUniform(g.Color)
	area := image.Rect(int(r.x), int(r.y), int(r.x+r.w), int(r.y+r.h))
	for x := r.x + g.Spacing; x < r.x+r.w; x += g.Spacing {
		xi := int(math.Round(x))
		draw.Draw(dst, image.Rect(xi, area.Min.Y, xi+lw, area.Max.Y).Intersect(area), src, image.Point{}, draw.Over)
	}
	for y := r.y + g.Spacing; y < r.y+r.h; y += g.Spacing {
		yi := int(math.Round(y))
		draw.Draw(dst, image.Rect(area.Min.X, yi, area.Max.X, yi+lw).Intersect(area), src, image.Point{}, draw.Over)
	}
}

// Badge is a pill: text of the given size on bg, with rounded ends.
func Badge(text string, f *Font, size float64, fg color.Color, bg Fill) Box {
	return Box{
		Fill: bg, Radius: size, Padding: XY(size*0.7, size*0.35),
		Child: Text{Text: text, Font: f, Size: size, Color: fg, MaxLines: 1, LineHeight: 1.2},
	}
}
