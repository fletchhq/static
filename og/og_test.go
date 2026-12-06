package og

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

func fonts(t *testing.T) (regular, bold *Font) {
	t.Helper()
	r, err := ParseFont(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseFont(gobold.TTF)
	if err != nil {
		t.Fatal(err)
	}
	return r, b
}

var (
	ink    = Hex(0x1a1024)
	accent = Hex(0xa21caf)
	white  = Hex(0xffffff)
)

func docsCard(regular, bold *Font, title, desc string) Node {
	return Layer{
		Box{Fill: LinearGradient(135, Stop{0, ink}, Stop{1, Hex(0x3b0a45)})},
		Grid{Spacing: 48, Color: color.RGBA{255, 255, 255, 10}},
		Box{Padding: All(72), Child: Column{Gap: 28, Align: Stretch, Children: []Node{
			Row{Gap: 16, Align: Center, Children: []Node{
				Box{Width: 40, Height: 40, Radius: 8, Fill: Solid(accent)},
				Text{Text: "fletch.page", Font: bold, Size: 30, Color: white},
				Spacer{},
				Badge("Docs", bold, 22, white, Solid(accent)),
			}},
			FitTitle(title, bold, 84, 48, 2, white),
			Text{Text: desc, Font: regular, Size: 32, Color: Hex(0xd8c8e0), MaxLines: 2},
			Spacer{},
			Box{Width: 120, Height: 6, Radius: 3, Fill: Solid(accent)},
		}}},
	}
}

func TestRenderCard(t *testing.T) {
	regular, bold := fonts(t)
	data, err := PNG(docsCard(regular, bold, "Static export: render a Fletch app to files for any host",
		"Pages, redirects, headers and a 404 page, with per-request CSP nonces turned into hashes and every static-safety check run before a single file is written."))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 1200 || cfg.Height != 630 {
		t.Errorf("card is %dx%d, want 1200x630", cfg.Width, cfg.Height)
	}
	if len(data) >= 300_000 {
		t.Errorf("card is %d bytes, want under 300 KB", len(data))
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	colors := map[color.RGBA]bool{}
	bright := 0
	for y := 0; y < Height; y += 2 {
		for x := 0; x < Width; x += 2 {
			r, g, b, _ := img.At(x, y).RGBA()
			colors[color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0}] = true
			if r>>8 > 0xf0 && g>>8 > 0xf0 && b>>8 > 0xf0 {
				bright++
			}
		}
	}
	if len(colors) < 100 {
		t.Errorf("card has %d colors; it looks blank", len(colors))
	}
	if bright < 2000 {
		t.Errorf("card has %d white pixels; the title text did not draw", bright)
	}
	if r, _, _, _ := img.At(5, 5).RGBA(); r>>8 > 0x40 {
		t.Errorf("top-left pixel %v is not the dark gradient", img.At(5, 5))
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	regular, bold := fonts(t)
	a, err := PNG(docsCard(regular, bold, "Same card", "Same text"))
	if err != nil {
		t.Fatal(err)
	}
	regular2, bold2 := fonts(t)
	b, err := PNG(docsCard(regular2, bold2, "Same card", "Same text"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("two renders of the same card differ")
	}
	if key(docsCard(regular, bold, "Same card", "Same text")) != key(docsCard(regular2, bold2, "Same card", "Same text")) {
		t.Error("the same card has two keys")
	}
	if key(docsCard(regular, bold, "Same card", "Same text")) == key(docsCard(regular, bold, "Same card", "Other text")) {
		t.Error("different cards share a key")
	}
	if key(docsCard(regular, bold, "A", "B")) == key(docsCard(bold, bold, "A", "B")) {
		t.Error("cards in different fonts share a key")
	}
}

func layoutOf(t *testing.T, tx Text, w, h float64) textLayout {
	t.Helper()
	c := &ctx{faces: map[faceKey]font.Face{}}
	l := tx.layout(c, w, h)
	if c.err != nil {
		t.Fatal(c.err)
	}
	return l
}

func TestLineClamp(t *testing.T) {
	regular, _ := fonts(t)
	long := strings.Repeat("the quick brown fox jumps over the lazy dog ", 8)
	l := layoutOf(t, Text{Text: long, Font: regular, Size: 32, MaxLines: 2}, 600, 0)
	if len(l.lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(l.lines))
	}
	if !strings.HasSuffix(l.lines[1], "…") {
		t.Errorf("last line %q does not end in an ellipsis", l.lines[1])
	}
	for _, ln := range l.lines {
		if w := measure(l.face, ln); w > 600 {
			t.Errorf("line %q is %.1fpx wide, over 600", ln, w)
		}
	}
	short := layoutOf(t, Text{Text: "short", Font: regular, Size: 32, MaxLines: 2}, 600, 0)
	if len(short.lines) != 1 || short.lines[0] != "short" {
		t.Errorf("unclamped text = %q", short.lines)
	}
}

func TestLongWordBreaks(t *testing.T) {
	regular, _ := fonts(t)
	l := layoutOf(t, Text{Text: strings.Repeat("x", 200), Font: regular, Size: 32}, 300, 0)
	if len(l.lines) < 2 || strings.Join(l.lines, "") != strings.Repeat("x", 200) {
		t.Errorf("a long word was not broken across lines: %q", l.lines)
	}
}

func TestBalancedWrap(t *testing.T) {
	regular, _ := fonts(t)
	text := "Static export renders every page of a Fletch app to files ok"
	greedy := layoutOf(t, Text{Text: text, Font: regular, Size: 48}, 900, 0)
	bal := layoutOf(t, Text{Text: text, Font: regular, Size: 48, Balance: true}, 900, 0)
	if len(greedy.lines) != 2 || len(bal.lines) != 2 {
		t.Fatalf("lines: greedy %q, balanced %q; want 2 each", greedy.lines, bal.lines)
	}
	spread := func(l textLayout) float64 {
		return math.Abs(measure(l.face, l.lines[0]) - measure(l.face, l.lines[1]))
	}
	if spread(bal) >= spread(greedy) {
		t.Errorf("balanced lines %q are not more even than greedy %q", bal.lines, greedy.lines)
	}
}

func TestFitTitle(t *testing.T) {
	_, bold := fonts(t)
	short := layoutOf(t, FitTitle("Router", bold, 84, 48, 2, white), 1000, 0)
	if short.size != 84 {
		t.Errorf("a short title shrank to %.0f", short.size)
	}
	long := "Content collections, frontmatter validation, syntax highlighting and feeds"
	fit := layoutOf(t, FitTitle(long, bold, 84, 40, 2, white), 1000, 0)
	if fit.size >= 84 || fit.size < 40 || len(fit.lines) > 2 || strings.HasSuffix(fit.lines[len(fit.lines)-1], "…") {
		t.Errorf("fitted title: size %.0f, lines %q; want a smaller size that fits 2 lines unclamped", fit.size, fit.lines)
	}
	if over := layoutOf(t, Text{Text: long, Font: bold, Size: 84, MaxLines: 2}, 1000, 0); len(over.lines) != 2 || !strings.HasSuffix(over.lines[1], "…") {
		t.Errorf("without fitting the title should clamp: %q", over.lines)
	}
	tiny := layoutOf(t, FitTitle(strings.Repeat(long+" ", 5), bold, 84, 60, 2, white), 1000, 0)
	if tiny.size != 60 || len(tiny.lines) != 2 || !strings.HasSuffix(tiny.lines[1], "…") {
		t.Errorf("an overlong title: size %.0f, lines %q; want MinSize and a clamp", tiny.size, tiny.lines)
	}
	byHeight := layoutOf(t, Text{Text: long, Font: bold, Size: 84, MinSize: 20}, 1000, 120)
	if h := float64(len(byHeight.lines)) * byHeight.lineH; h > 120 {
		t.Errorf("fitting to 120px height gave %.0fpx", h)
	}
}

// TestKerning needs a font with kerning pairs; the Go fonts have none, so it
// loads a common system font, or $FLETCH_KERN_FONT.
func TestKerning(t *testing.T) {
	var f *Font
	for _, p := range []string{os.Getenv("FLETCH_KERN_FONT"),
		"/System/Library/Fonts/Supplemental/Arial.ttf",
		"/System/Library/Fonts/Supplemental/Verdana.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		"/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
		`C:\Windows\Fonts\arial.ttf`} {
		if p == "" {
			continue
		}
		if data, err := os.ReadFile(p); err == nil {
			if f, err = ParseFont(data); err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			break
		}
	}
	if f == nil {
		t.Skip("no system font with kerning found; set FLETCH_KERN_FONT")
	}
	l := layoutOf(t, Text{Text: "AV To", Font: f, Size: 100}, 1000, 0)
	for _, pair := range []string{"AV", "To"} {
		got := measure(l.face, pair)
		if apart := measure(l.face, pair[:1]) + measure(l.face, pair[1:]); got >= apart {
			t.Errorf("%s is %.2fpx, apart %.2fpx; kerning was not applied", pair, got, apart)
		}
	}
	line := layoutOf(t, Text{Text: "AVAVAVAVAV", Font: f, Size: 100}, 2000, 0)
	if apart := 5 * (measure(line.face, "A") + measure(line.face, "V")); line.width >= apart {
		t.Errorf("the line is %.1fpx, its letters %.1fpx apart; the layout ignores kerning", line.width, apart)
	}
}

func TestBorderIsARing(t *testing.T) {
	img, err := Render(Layer{
		Box{Fill: Solid(Hex(0x000000))},
		Row{Children: []Node{Box{Width: 200, Height: 100, Radius: 20, Border: Border{Width: 10, Color: Hex(0xff0000)}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c := img.RGBAAt(100, 50); c != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("inside the border = %v, want the black background", c)
	}
	if c := img.RGBAAt(100, 4); c != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("on the border = %v, want red", c)
	}
	if c := img.RGBAAt(1, 1); c != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("outside the rounded corner = %v, want black", c)
	}
}

func TestStackLayout(t *testing.T) {
	c := &ctx{faces: map[faceKey]font.Face{}}
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	var got []rect
	rec := recorder{&got}
	Row{Gap: 10, Align: Center, Children: []Node{sized{100, 50, rec}, Spacer{}, sized{200, 20, rec}}}.draw(c, img, rect{0, 0, 1000, 100})
	want := []rect{{0, 25, 100, 50}, {800, 40, 200, 20}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("row with a spacer placed %v, want %v", got, want)
	}
	got = nil
	Column{Gap: 10, Justify: JustifyCenter, Align: Stretch, Children: []Node{sized{100, 50, rec}, sized{200, 20, rec}}}.draw(c, img, rect{0, 0, 300, 200})
	want = []rect{{0, 60, 300, 50}, {0, 120, 300, 20}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("centered column placed %v, want %v", got, want)
	}
}

type recorder struct{ rects *[]rect }

// sized is a fixed-size node that records where it was drawn.
type sized struct {
	w, h float64
	rec  recorder
}

func (s sized) measure(*ctx, float64, float64) (float64, float64) { return s.w, s.h }
func (s sized) draw(_ *ctx, _ *image.RGBA, r rect)                { *s.rec.rects = append(*s.rec.rects, r) }
func (s sized) writeKey(*keyWriter)                               {}

func TestTextWithoutFontFails(t *testing.T) {
	if _, err := PNG(Text{Text: "x"}); !errors.Is(err, errNoFont) {
		t.Errorf("PNG = %v, want errNoFont", err)
	}
}

func TestHandler(t *testing.T) {
	regular, bold := fonts(t)
	dir := filepath.Join(t.TempDir(), "og")
	var calls atomic.Int32
	h := Handler(func(r *http.Request) (Node, error) {
		calls.Add(1)
		slug, ok := strings.CutSuffix(r.PathValue("slug"), ".png")
		if !ok || slug == "missing" {
			return nil, ErrNotFound
		}
		return docsCard(regular, bold, "Docs: "+slug, "About "+slug), nil
	}, CacheDir(dir))
	mux := http.NewServeMux()
	mux.Handle("GET /og/{slug...}", h)

	get := func(path, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	first := get("/og/docs/intro.png", "")
	if first.Code != 200 || first.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET = %d %q", first.Code, first.Header().Get("Content-Type"))
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(first.Body.Bytes())); err != nil || cfg.Width != 1200 || cfg.Height != 630 {
		t.Errorf("served %v %v", cfg, err)
	}
	cached, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	if len(cached) != 1 {
		t.Fatalf("cache holds %v, want one PNG", cached)
	}
	if err := os.WriteFile(cached[0], []byte("cached"), 0o644); err != nil {
		t.Fatal(err)
	}
	if again := get("/og/docs/intro.png", ""); again.Body.String() != "cached" {
		t.Error("an unchanged card was rendered again instead of read from the cache")
	}
	if nm := get("/og/docs/intro.png", first.Header().Get("ETag")); nm.Code != http.StatusNotModified {
		t.Errorf("If-None-Match = %d, want 304", nm.Code)
	}
	if other := get("/og/docs/setup.png", ""); other.Code != 200 || other.Header().Get("ETag") == first.Header().Get("ETag") {
		t.Errorf("another card: %d, same ETag %v", other.Code, other.Header().Get("ETag") == first.Header().Get("ETag"))
	}
	if nf := get("/og/missing.png", ""); nf.Code != 404 {
		t.Errorf("missing card = %d, want 404", nf.Code)
	}
	if bad := get("/og/no-extension", ""); bad.Code != 404 {
		t.Errorf("a URL without .png = %d, want 404", bad.Code)
	}
}

func TestHandlerWithoutCache(t *testing.T) {
	regular, bold := fonts(t)
	t.Chdir(t.TempDir())
	h := Handler(func(*http.Request) (Node, error) { return docsCard(regular, bold, "x", "y"), nil }, CacheDir(""))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/og/x.png", nil))
	if rec.Code != 200 {
		t.Fatalf("GET = %d", rec.Code)
	}
	if _, err := os.Stat(DefaultCacheDir); !os.IsNotExist(err) {
		t.Errorf("CacheDir(\"\") still wrote %s", DefaultCacheDir)
	}
}

func TestHandlerError(t *testing.T) {
	h := Handler(func(*http.Request) (Node, error) { return nil, errors.New("boom") }, CacheDir(""))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/og/x.png", nil))
	if rec.Code != 500 {
		t.Errorf("GET = %d, want 500", rec.Code)
	}
}
