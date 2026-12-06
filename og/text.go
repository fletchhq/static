package og

import (
	"image"
	"image/color"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// TextAlign aligns each line of a Text.
type TextAlign int

// TextAlign values. Left is the zero value.
const (
	Left TextAlign = iota
	Centered
	Right
)

// Text is wrapped text in one font. Lines break at spaces, and at any
// character inside a word too long for a line; "\n" starts a new line.
type Text struct {
	Text string
	Font *Font
	// Size is the font size in pixels. Default 32.
	Size float64
	// MinSize turns on fitting: the size shrinks from Size, a pixel at a
	// time, until the text fits MaxLines and the available height, but not
	// below MinSize.
	MinSize float64
	Color   color.Color
	// LineHeight is a multiple of Size. Default 1.2.
	LineHeight float64
	// MaxLines clamps the text, ending the last line with "…". Zero is no
	// limit.
	MaxLines int
	// Balance evens out line lengths without adding a line, like CSS
	// text-wrap: balance.
	Balance bool
	Align   TextAlign
}

// FitTitle returns a balanced title that shrinks from maxSize to minSize to
// fit within maxLines, and is clamped with an ellipsis if it still does not.
func FitTitle(text string, f *Font, maxSize, minSize float64, maxLines int, c color.Color) Text {
	return Text{Text: text, Font: f, Size: maxSize, MinSize: minSize, MaxLines: maxLines, Balance: true, Color: c, LineHeight: 1.1}
}

const ellipsis = "…"

type textLayout struct {
	face  font.Face
	size  float64
	lines []string
	lineH float64
	width float64
}

func (t Text) size() float64 {
	if t.Size > 0 {
		return t.Size
	}
	return 32
}

func (t Text) lineHeight() float64 {
	if t.LineHeight > 0 {
		return t.LineHeight
	}
	return 1.2
}

func (t Text) layout(c *ctx, maxW, maxH float64) textLayout {
	paras := paragraphs(t.Text)
	size := t.size()
	if t.MinSize > 0 && t.MinSize < size {
		for s := size; ; s-- {
			s = max(s, t.MinSize)
			face := c.face(t.Font, s)
			if face == nil {
				return textLayout{}
			}
			n := len(wrap(face, paras, maxW))
			fits := (t.MaxLines <= 0 || n <= t.MaxLines) && (maxH <= 0 || float64(n)*s*t.lineHeight() <= maxH)
			if fits || s == t.MinSize {
				size = s
				break
			}
		}
	}
	face := c.face(t.Font, size)
	if face == nil {
		return textLayout{}
	}
	lines := wrap(face, paras, maxW)
	if t.Balance && len(lines) > 1 {
		lines = balance(face, paras, maxW, len(lines))
	}
	if t.MaxLines > 0 && len(lines) > t.MaxLines {
		lines = clampLines(face, lines, t.MaxLines, maxW)
	}
	l := textLayout{face: face, size: size, lines: lines, lineH: size * t.lineHeight()}
	for _, ln := range lines {
		l.width = max(l.width, measure(face, ln))
	}
	return l
}

func (t Text) measure(c *ctx, maxW, maxH float64) (float64, float64) {
	l := t.layout(c, maxW, maxH)
	return min(l.width, maxW), float64(len(l.lines)) * l.lineH
}

func (t Text) draw(c *ctx, dst *image.RGBA, r rect) {
	l := t.layout(c, r.w, r.h)
	if l.face == nil {
		return
	}
	col := t.Color
	if col == nil {
		col = color.Black
	}
	m := l.face.Metrics()
	ascent, descent := fix(m.Ascent), fix(m.Descent)
	d := font.Drawer{Dst: dst, Src: image.NewUniform(col), Face: l.face}
	for i, ln := range l.lines {
		x := r.x
		switch t.Align {
		case Centered:
			x += (r.w - measure(l.face, ln)) / 2
		case Right:
			x += r.w - measure(l.face, ln)
		}
		baseline := r.y + float64(i)*l.lineH + (l.lineH-ascent-descent)/2 + ascent
		d.Dot = fixed.Point26_6{X: toFix(x), Y: toFix(baseline)}
		d.DrawString(ln)
	}
}

func paragraphs(s string) [][]string {
	var out [][]string
	for p := range strings.SplitSeq(s, "\n") {
		out = append(out, strings.Fields(p))
	}
	return out
}

// measure is the advance width of s, kerning included.
func measure(face font.Face, s string) float64 { return fix(font.MeasureString(face, s)) }

func fix(v fixed.Int26_6) float64 { return float64(v) / 64 }

func toFix(v float64) fixed.Int26_6 { return fixed.Int26_6(v * 64) }

// wrap breaks paragraphs greedily into lines no wider than width.
func wrap(face font.Face, paras [][]string, width float64) []string {
	var lines []string
	for _, words := range paras {
		line := ""
		for _, w := range words {
			cand := w
			if line != "" {
				cand = line + " " + w
			}
			if measure(face, cand) <= width {
				line = cand
				continue
			}
			if line != "" {
				lines = append(lines, line)
			}
			line = w
			for measure(face, line) > width {
				head := fitPrefix(face, line, width)
				lines = append(lines, head)
				line = line[len(head):]
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// fitPrefix is the longest prefix of s, at least one character, no wider
// than width.
func fitPrefix(face font.Face, s string, width float64) string {
	_, n := utf8.DecodeRuneInString(s)
	for n < len(s) {
		_, size := utf8.DecodeRuneInString(s[n:])
		if measure(face, s[:n+size]) > width {
			break
		}
		n += size
	}
	return s[:n]
}

// balance finds the narrowest width that keeps the line count, by bisection.
func balance(face font.Face, paras [][]string, width float64, lines int) []string {
	lo, hi := 0.0, width
	for range 24 {
		mid := (lo + hi) / 2
		if len(wrap(face, paras, mid)) <= lines {
			hi = mid
		} else {
			lo = mid
		}
	}
	return wrap(face, paras, hi)
}

// clampLines keeps n lines and ends the last with an ellipsis, dropping
// words, then characters, until it fits.
func clampLines(face font.Face, lines []string, n int, width float64) []string {
	out := append([]string(nil), lines[:n]...)
	last := out[n-1]
	for {
		cand := strings.TrimRight(last, " ,;:") + ellipsis
		if measure(face, cand) <= width || last == "" {
			out[n-1] = cand
			return out
		}
		if i := strings.LastIndexByte(last, ' '); i > 0 {
			last = last[:i]
		} else {
			_, size := utf8.DecodeLastRuneInString(last)
			last = last[:len(last)-size]
		}
	}
}
