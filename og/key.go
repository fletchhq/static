package og

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"image/color"
	"math"
)

// keyVersion changes whenever the renderer's output for the same card does,
// so cached PNGs from an older renderer are not reused.
const keyVersion = "og/1"

// keyWriter hashes a card's content: every field that changes its pixels.
type keyWriter struct{ h hash.Hash }

func (k *keyWriter) str(s string) {
	k.num(float64(len(s)))
	k.h.Write([]byte(s))
}

func (k *keyWriter) num(f float64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(f))
	k.h.Write(b[:])
}

func (k *keyWriter) color(c color.Color) {
	if c == nil {
		k.str("nil")
		return
	}
	r, g, b, a := c.RGBA()
	for _, v := range []uint32{r, g, b, a} {
		k.num(float64(v))
	}
}

func (k *keyWriter) node(n Node) {
	if n == nil {
		k.str("nil")
		return
	}
	n.writeKey(k)
}

// key returns the content hash of n.
func key(n Node) string {
	k := &keyWriter{h: sha256.New()}
	k.str(keyVersion)
	k.node(n)
	return hex.EncodeToString(k.h.Sum(nil))
}

func (b Box) writeKey(k *keyWriter) {
	k.str("box")
	if b.Fill == nil {
		k.str("nil")
	} else {
		b.Fill.writeKey(k)
	}
	k.num(b.Border.Width)
	k.color(b.Border.Color)
	for _, v := range []float64{b.Radius, b.Padding.Top, b.Padding.Right, b.Padding.Bottom, b.Padding.Left, b.Width, b.Height} {
		k.num(v)
	}
	k.node(b.Child)
}

func stackKey(k *keyWriter, kind string, gap float64, align Align, justify Justify, children []Node) {
	k.str(kind)
	k.num(gap)
	k.num(float64(align))
	k.num(float64(justify))
	k.num(float64(len(children)))
	for _, c := range children {
		k.node(c)
	}
}

func (s Row) writeKey(k *keyWriter) { stackKey(k, "row", s.Gap, s.Align, s.Justify, s.Children) }

func (s Column) writeKey(k *keyWriter) {
	stackKey(k, "column", s.Gap, s.Align, s.Justify, s.Children)
}

func (Spacer) writeKey(k *keyWriter) { k.str("spacer") }

func (l Layer) writeKey(k *keyWriter) {
	k.str("layer")
	k.num(float64(len(l)))
	for _, n := range l {
		k.node(n)
	}
}

func (g Grid) writeKey(k *keyWriter) {
	k.str("grid")
	k.num(g.Spacing)
	k.num(g.Line)
	k.color(g.Color)
}

func (t Text) writeKey(k *keyWriter) {
	k.str("text")
	k.str(t.Text)
	if t.Font == nil {
		k.str("nil")
	} else {
		k.h.Write(t.Font.sum[:])
	}
	for _, v := range []float64{t.Size, t.MinSize, t.LineHeight, float64(t.MaxLines), float64(t.Align)} {
		k.num(v)
	}
	balance := 0.0
	if t.Balance {
		balance = 1
	}
	k.num(balance)
	k.color(t.Color)
}

func (s solid) writeKey(k *keyWriter) {
	k.str("solid")
	k.color(s.c)
}

func (g linear) writeKey(k *keyWriter) {
	k.str("linear")
	k.num(g.angle)
	k.num(float64(len(g.stops)))
	for _, s := range g.stops {
		k.num(s.At)
		k.color(s.Color)
	}
}
