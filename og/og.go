// Package og renders Open Graph cards, 1200x630 PNG images, in pure Go.
//
// A card is a tree of nodes: Box (fill, border, rounded corners, padding),
// Row and Column stacks, Layer (nodes drawn on top of each other), Text
// (OpenType fonts with kerning, balanced word wrap, a line clamp with an
// ellipsis, and font-size fitting), Spacer, Grid and Badge:
//
//	title, _ := og.ParseFont(boldTTF)
//	card := og.Layer{
//		og.Box{Fill: og.LinearGradient(135, og.Stop{0, og.Hex(0x1a1024)}, og.Stop{1, og.Hex(0x3b0a45)})},
//		og.Grid{Spacing: 40, Color: color.RGBA{255, 255, 255, 12}},
//		og.Box{Padding: og.All(72), Child: og.Column{Gap: 24, Children: []og.Node{
//			og.Badge("Docs", body, 22, og.Hex(0xffffff), og.Solid(og.Hex(0xa21caf))),
//			og.FitTitle("Static export", title, 84, 48, 3, og.Hex(0xffffff)),
//		}}},
//	}
//	png, err := og.PNG(card)
//
// Handler serves a card per request as image/png and caches the PNG under
// .fletch/cache/static/og by a hash of the card's content, so a route such as
// /og/{slug...} renders on demand in dev and is exported like any other file.
//
// Text shaping is kerning only (no ligatures or complex scripts), which suits
// Latin titles.
package og

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// Card size in pixels.
const (
	Width  = 1200
	Height = 630
)

// Font is a parsed TrueType or OpenType font.
type Font struct {
	f   *opentype.Font
	sum [sha256.Size]byte
}

// ParseFont parses a TTF or OTF file.
func ParseFont(data []byte) (*Font, error) {
	f, err := opentype.Parse(data)
	if err != nil {
		return nil, err
	}
	return &Font{f: f, sum: sha256.Sum256(data)}, nil
}

// Hex returns the opaque color 0xRRGGBB.
func Hex(rgb uint32) color.RGBA {
	return color.RGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 0xff}
}

// Render draws n onto a white 1200x630 canvas.
func Render(n Node) (*image.RGBA, error) {
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	c := &ctx{faces: map[faceKey]font.Face{}}
	if n != nil {
		n.draw(c, img, rect{0, 0, Width, Height})
	}
	if c.err != nil {
		return nil, c.err
	}
	return img, nil
}

// Encode renders n and writes it to w as a PNG.
func Encode(w io.Writer, n Node) error {
	img, err := Render(n)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	return enc.Encode(w, img)
}

// PNG renders n and returns the PNG file.
func PNG(n Node) ([]byte, error) {
	var buf bytes.Buffer
	if err := Encode(&buf, n); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ctx holds what one render shares: font faces by size, and the first error.
type ctx struct {
	faces map[faceKey]font.Face
	err   error
}

type faceKey struct {
	f    *Font
	size float64
}

var errNoFont = errors.New("og: Text has no Font")

func (c *ctx) face(f *Font, size float64) font.Face {
	if f == nil {
		c.fail(errNoFont)
		return nil
	}
	k := faceKey{f, size}
	if fc, ok := c.faces[k]; ok {
		return fc
	}
	fc, err := opentype.NewFace(f.f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		c.fail(err)
		return nil
	}
	c.faces[k] = fc
	return fc
}

func (c *ctx) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

type rect struct{ x, y, w, h float64 }

func (r rect) inset(in Insets) rect {
	return rect{r.x + in.Left, r.y + in.Top, max(0, r.w-in.Left-in.Right), max(0, r.h-in.Top-in.Bottom)}
}
