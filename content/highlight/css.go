package highlight

import (
	"fmt"
	"strings"
)

// Colors is one theme of a Palette: the nine roles of fletch.page's Shiki
// themes plus the code background.
type Colors struct {
	FG, BG, Comment, Keyword, Tag, Attr, String, Func, Type, Punct string
}

// Palette is a light and a dark theme.
type Palette struct {
	Light, Dark Colors
}

// Fletch is the palette of fletch.page (src/lib/shiki-themes.mjs): Paper
// light and Ink dark.
var Fletch = Palette{
	Light: Colors{
		FG: "#2A2E35", BG: "#F3F1EB", Punct: "#5A6069", Keyword: "#A8431E", Tag: "#A8431E",
		Attr: "#8A5300", String: "#166534", Func: "#2F4BA8", Type: "#1F6572", Comment: "#5E646E",
	},
	Dark: Colors{
		FG: "#E9EAEE", BG: "#181C23", Punct: "#A1A7B3", Keyword: "#F2A186", Tag: "#F0A07A",
		Attr: "#F5B544", String: "#86EFAC", Func: "#9DB0F5", Type: "#67C7D4", Comment: "#8C929C",
	},
}

// CSS returns the stylesheet for p. Colours are light-dark() pairs, so code
// follows the page's color-scheme; :root[data-theme="light"|"dark"] forces
// one, as the Ink/Paper toggle and the dev dashboard do. Code blocks are the
// pre[data-language] elements content renders.
func CSS(p Palette) string {
	vars := []struct{ name, light, dark string }{
		{"fg", p.Light.FG, p.Dark.FG}, {"bg", p.Light.BG, p.Dark.BG},
		{"comment", p.Light.Comment, p.Dark.Comment}, {"keyword", p.Light.Keyword, p.Dark.Keyword},
		{"tag", p.Light.Tag, p.Dark.Tag}, {"attr", p.Light.Attr, p.Dark.Attr},
		{"string", p.Light.String, p.Dark.String}, {"func", p.Light.Func, p.Dark.Func},
		{"type", p.Light.Type, p.Dark.Type}, {"punct", p.Light.Punct, p.Dark.Punct},
	}
	var b strings.Builder
	b.WriteString(":root {\n")
	for _, v := range vars {
		fmt.Fprintf(&b, "  --hl-%s: light-dark(%s, %s);\n", v.name, v.light, v.dark)
	}
	b.WriteString("}\n")
	b.WriteString(":root[data-theme=\"light\"] { color-scheme: light; }\n")
	b.WriteString(":root[data-theme=\"dark\"] { color-scheme: dark; }\n")
	b.WriteString("pre[data-language] { color: var(--hl-fg); background: var(--hl-bg); }\n")
	for _, r := range roles {
		fmt.Fprintf(&b, ".hl-%s { color: var(--hl-%s);", r, r)
		if r == roleComment {
			b.WriteString(" font-style: italic;")
		}
		b.WriteString(" }\n")
	}
	return b.String()
}
