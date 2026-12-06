package content_test

import (
	"context"
	"fmt"
	"html"
	"io"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/crest"
	"github.com/fletchhq/static/content"
)

type calloutProps struct {
	Kind  string `attr:"kind" validate:"oneof=tip note warning"`
	Title string `attr:"title"`
}

type youTubeProps struct {
	ID string `attr:"id" validate:"required"`
}

var testComponents = content.Components(
	content.Component("Callout", func(p calloutProps, children crest.Component) crest.Component {
		return crest.ComponentFunc(func(ctx context.Context, w io.Writer) error {
			fmt.Fprintf(w, `<div class="c-%s"><b>%s</b>`, p.Kind, html.EscapeString(p.Title))
			if err := children.Render(ctx, w); err != nil {
				return err
			}
			_, err := io.WriteString(w, "</div>\n")
			return err
		})
	}),
	content.Component("YouTube", func(p youTubeProps, children crest.Component) crest.Component {
		return crest.ComponentFunc(func(ctx context.Context, w io.Writer) error {
			fmt.Fprintf(w, "<iframe src=\"https://www.youtube-nocookie.com/embed/%s\"></iframe>\n", p.ID)
			return children.Render(ctx, w)
		})
	}),
)

func TestComponentsInMarkdown(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": `---
title: A
---
Intro.

<Callout kind="warning" title="Heads & up">
Migrations run **inside** a transaction.

<Callout
  kind='tip'
  title="Nested">
## Inside
</Callout>
</Callout>

<YouTube id="dQw4w9WgXcQ" />

<Callout kind="note" title="One line">Short *one*.</Callout>

` + "```md\n<Callout kind=\"nope\">\nnot a component inside a fence\n```\n" + `
<div class="raw">lowercase HTML stays</div>
`}, testComponents)
	e := get(t, c, "a")
	want := `<p>Intro.</p>
<div class="c-warning"><b>Heads &amp; up</b><p>Migrations run <strong>inside</strong> a transaction.</p>
<div class="c-tip"><b>Nested</b><h2 id="inside">Inside</h2>
</div>
</div>
<iframe src="https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"></iframe>
<div class="c-note"><b>One line</b><p>Short <em>one</em>.</p>
</div>
<pre data-language="md"><code class="language-md">&lt;Callout kind=&quot;nope&quot;&gt;
not a component inside a fence
</code></pre>
<div class="raw">lowercase HTML stays</div>
`
	if got := body(t, e); got != want {
		t.Errorf("body:\n%s\nwant:\n%s", got, want)
	}
	if len(e.Headings) != 1 || e.Headings[0].ID != "inside" {
		t.Errorf("Headings = %v, want the heading inside the nested component", e.Headings)
	}
	if !strings.Contains(e.Text(), "Migrations run inside a transaction.") {
		t.Errorf("Text() lacks component children: %q", e.Text())
	}
}

func TestComponentErrors(t *testing.T) {
	ds := loadErr[page](t, map[string]string{"a.md": `---
title: A
---
<Unknown />

<Callout kind="warning" colour="red">
x
</Callout>

<Callout kind="loud">
y
</Callout>

<YouTube />

<YouTube id={video} />

Inline <YouTube id="x" /> is not allowed.

</Callout>

<Callout kind="tip">
never closed
`}, testComponents)
	want := strings.Join([]string{
		`a.md:4:1: STATIC_COMPONENT unknown component <Unknown>`,
		`a.md:6:25: STATIC_COMPONENT unknown attribute "colour" on <Callout>`,
		`a.md:10:10: STATIC_COMPONENT <Callout> kind: must be one of tip, note, warning`,
		`a.md:14:1: STATIC_COMPONENT <YouTube> id: is required`,
		`a.md:16:13: STATIC_COMPONENT <YouTube> attribute id: values are quoted strings only`,
		`a.md:18:8: STATIC_COMPONENT component <YouTube id="x" /> must start its own line; inline components are not supported`,
		`a.md:20:1: STATIC_COMPONENT closing tag </Callout> has no matching opening tag`,
		`a.md:22:1: STATIC_COMPONENT <Callout> is not closed: add </Callout> on its own line`,
	}, "\n") + "\n"
	if got := diagLines(ds); got != want {
		t.Errorf("diagnostics:\n%s\nwant:\n%s", got, want)
	}
}

func TestComponentPanicsOnBadProps(t *testing.T) {
	type badProps struct {
		N int `attr:"n"`
	}
	for name, fn := range map[string]func(){
		"lowercase name": func() {
			content.Component("callout", func(calloutProps, crest.Component) crest.Component { return nil })
		},
		"non-string attr": func() {
			content.Component("Bad", func(badProps, crest.Component) crest.Component { return nil })
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Component did not panic", name)
				}
			}()
			fn()
		}()
	}
}
