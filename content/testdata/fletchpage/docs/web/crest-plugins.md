---
title: "Crest Plugins & Built-in Elements"
description: "Use built-in <f:*> elements like <f:icon>, <f:img>, and <f:markdown>, and write custom Crest tags with crest/plugin, AssetSink, and fletch.plugins.go."
seoTitle: "Crest plugins and built-in elements · Fletch"
ogTitle: "Crest plugins"
ogSubtitle: "Built-in <f:*> elements and custom tags via ElementPlugin, AssetSink, and BuildCache."
ogImageAlt: 'Fletch Crest docs card "Crest plugins": built-in elements, ElementPlugin, AssetSink, BuildCache, and fletch.plugins.go.'
badge: "crest"
package: "github.com/fletchhq/fletch/crest/plugin"
packages:
  - "github.com/fletchhq/fletch/crest/plugin"
  - "github.com/fletchhq/fletch/elements"
---

The `github.com/fletchhq/fletch/crest/plugin` package is the public extension API of the Crest compiler. Plugins let you define custom template tags that expand into static HTML, emit fingerprinted assets, splice Crest AST nodes, or generate typed Go calls for runtime rendering. The package depends only on the Go standard library (`AssetSink` and `BuildCache`), and every built-in `<f:*>` element uses this exact same API with no private compiler hooks.

## Built-in elements

Fletch ships five built-in element packages under `github.com/fletchhq/fletch/elements`:

| Tag | Package | Mode | Attributes and options |
| :--- | :--- | :--- | :--- |
| `<f:icon>` | `elements/icon` | `StaticOrRuntime` | `name` (required), `class`, `size` (int, default `20`), `stroke` (`float64`). Option: `icon.WithDir`. |
| `<f:img>` | `elements/img` | `StaticOrRuntime` | `src` (required), `preset` (required, constant), `sizes`, `alt` (required), `priority` (bool, default `false`), `class`. Options: `img.Presets`, `img.WithProcessor`, `img.WithDir`. |
| `<f:markdown>` | `elements/markdown` | `StaticOnly` (`RawBody`) | Compiles inline CommonMark at build time; escapes raw HTML. |
| `<f:csrf>` | `elements/csrf` | `StaticOnly` | `name` (default `"_csrf"`, must match `auth.WithCSRFField`). |
| `<f:alpine>` | `elements/alpine` | `StaticOnly` | `mode` (`"csp"` or `"standard"`; omit to use the app's default). |

### `<f:icon>` (`elements/icon`)

`<f:icon>` renders SVG icons from disk or an embedded icon set. A `name` formatted as `"set:icon"` reads `<dir>/set/icon.svg` (default directory `assets/icons`, configurable via `icon.WithDir`); a name without a set reads `<dir>/icon.svg`. When every attribute is constant, the compiler inlines the `<svg>` directly at build time, adding `focusable="false"` and `aria-hidden="true"` unless the source SVG has a `<title>`, `aria-label`, or `aria-labelledby`.

```html
<!-- Inlined at build time -->
<f:icon name="lucide:arrow-right" size="18" stroke="1.75" class="inline-block" />

<!-- Dynamic attributes resolved at render time -->
<f:icon name={item.Icon} size={item.Size} class={cls} />
```

When `size`, `class`, or `stroke` is a Go expression while `name` is constant, the compiler embeds the SVG bytes and calls `iconset.Source` at render time. When `name` itself is a Go expression, it calls `iconset.Icon`, which looks up the icon from the set installed once at startup with `github.com/fletchhq/fletch/elements/icon/iconset`:

```go
//go:embed icons
var iconsFS embed.FS

sub, _ := fs.Sub(iconsFS, "icons")
iconset.Use(iconset.New(sub))
```

### `<f:img>` (`elements/img`)

`<f:img>` generates responsive `<picture>` markup with `srcset`, `width`, `height`, and optional low-resolution placeholders. A literal `src` reads from `assets/` (configurable via `img.WithDir`) and builds variants at compile time; any dynamic attribute, such as `src={images.Stored(post.CoverKey)}`, emits a runtime call to the request's `images.Service`. `preset` must always be a compile-time constant registered with `img.Presets(...)`, and `alt` is required (pass `alt=""` for decorative images). Setting `priority` emits `fetchpriority="high"` instead of `loading="lazy"`.

```html
<f:img
  src="images/hero.jpg"
  preset="hero"
  sizes="(min-width: 1024px) 960px, 100vw"
  alt="Studio workbench"
  priority
/>
```

### `<f:markdown>` (`elements/markdown`)

`<f:markdown>` captures its body raw (`RawBody: true`), strips shared indentation with `plugin.Dedent`, compiles the CommonMark core (headings, paragraphs, emphasis, code spans, fenced and indented code, links, images, lists, blockquotes, thematic breaks) once at build time, and caches the HTML via `BuildCache`. Braces like `{this}` inside the body are treated as plain text rather than Crest expressions. Raw HTML in the body is escaped, and link or image URLs are restricted to `http`, `https`, `mailto`, `tel`, and relative paths.

```html
<f:markdown>
  ## Release notes

  Markdown inside this tag compiles once at build time.
</f:markdown>
```

### `<f:csrf />` (`elements/csrf`)

`<f:csrf />` renders `<input type="hidden" name="_csrf" value="...">` carrying the request's CSRF token checked by `fletch.CSRF`. Pass `name="..."` if you customized the field name with `auth.WithCSRFField`.

```html
<form method="post" action="/checkout">
  <f:csrf />
  <button type="submit">Pay now</button>
</form>
```

### `<f:alpine />` (`elements/alpine`)

`<f:alpine />` emits the deferred, CSP-nonced `<script>` tags for the `$fletch` Live bridge and Alpine.js bundle served by `fletch.WithAlpine`. Place it in `<head>` inside your layout, outside any Live component root. Pass `mode="csp"` or `mode="standard"` to select a specific build when `alpine.Standard()` is enabled.

```html
<head>
  <f:alpine />
</head>
```

## Registering elements with `fletch.plugins.go`

Fletch does not use Go's dynamic `plugin.so` loader. Instead, you register built-in and custom elements in a `fletch.plugins.go` file at the root of your repository, guarded by the `fletchbuild` build tag:

```go
//go:build fletchbuild

package main

import (
	"github.com/fletchhq/fletch/cmd/fletchbuild"
	"github.com/fletchhq/fletch/elements/alpine"
	"github.com/fletchhq/fletch/elements/csrf"
	"github.com/fletchhq/fletch/elements/icon"
	"github.com/fletchhq/fletch/elements/img"
	"github.com/fletchhq/fletch/elements/markdown"
	"example.com/shop/presets"
)

func main() {
	fletchbuild.Main(fletchbuild.Elements(
		icon.Element(),
		img.Element(img.Presets(presets.All...)),
		markdown.Element(),
		csrf.Element(),
		alpine.Element(),
	))
}
```

When `fletch gen`, `fletch dev`, or `fletch check` compiles templates, the CLI builds `fletch.plugins.go` with `CGO_ENABLED=0`:

```bash
go build -tags fletchbuild -o .fletch/bin/compiler ./fletch.plugins.go
```

Fletch caches the compiled binary using a SHA-256 key stored in `.fletch/bin/compiler.key`. The key hashes `GOVERSION`, `fletch.plugins.go`, `go.mod`, `go.sum`, and every imported in-module `.go` file, so the compiler rebuilds only when plugin code or dependencies change.

> [!NOTE]
> If your project has no `fletch.plugins.go`, the CLI falls back to an in-process compiler with only `icon.Element()` registered. Add `fletch.plugins.go` as soon as you use `<f:img>`, `<f:markdown>`, `<f:csrf>`, `<f:alpine>`, or custom elements.

## Writing a custom `ElementPlugin`

Define a custom tag by implementing `plugin.ElementPlugin`:

```go
type ElementPlugin interface {
	Spec() ElementSpec
	Build(ctx context.Context, bc *BuildContext, el *ast.Element) (Result, error)
}
```

### Declaring `ElementSpec`

`Spec()` declares the element's tag name, attribute schema, body handling, and mode. The compiler validates every attribute against `Attrs` and fills in defaults before calling `Build`.

`Tag` holds the full element tag, such as `"f:badge"`. Set `Prefix: true` if one plugin should match every tag beginning with `Tag` (for example, `Tag: "f:chart-"` with `Prefix: true` matches `<f:chart-bar>` and `<f:chart-line>`).

Define a static `<f:badge>` plugin:

```go
package badge

import (
	"context"
	"fmt"
	"html"

	"github.com/fletchhq/fletch/crest/ast"
	"github.com/fletchhq/fletch/crest/plugin"
)

type element struct{}

func Element() plugin.ElementPlugin { return element{} }

func (element) Spec() plugin.ElementSpec {
	return plugin.ElementSpec{
		Tag:         "f:badge",
		Description: "Renders a static status badge.",
		Mode:        plugin.StaticOnly,
		Version:     "1",
		Attrs: []plugin.AttrSpec{
			{Name: "label", Type: plugin.String, Required: true, Doc: "Visible badge text."},
			{Name: "tone", Type: plugin.Enum, Default: "neutral", Enum: []string{"neutral", "warn"}, Doc: "Visual tone."},
		},
	}
}

func (element) Build(_ context.Context, _ *plugin.BuildContext, el *ast.Element) (plugin.Result, error) {
	label := html.EscapeString(el.StaticAttr("label"))
	tone := html.EscapeString(el.StaticAttr("tone"))
	return plugin.Result{
		HTML: fmt.Sprintf(`<span class="badge badge-%s">%s</span>`, tone, label),
	}, nil
}
```

Register `badge.Element()` in `fletch.plugins.go` alongside the built-in elements, then use `<f:badge label="Beta" tone="warn" />` in any `.crest` template.

### `BuildContext`, `AssetSink`, and `BuildCache`

`Build` receives a `*plugin.BuildContext` carrying:

- `File`: path to the `.crest` file being compiled.
- `Sink`: `plugin.AssetSink` (`Emit(ctx, kind, ext, data) (AssetRef, error)`) for writing content-addressed, idempotent build artifacts concurrently.
- `Cache`: `plugin.BuildCache` (`Do(ctx, key, fn) ([]byte, error)`) for memoizing expensive work across builds using hex SHA-256 keys (`plugin.KeyOf`).
- `Has`: `func(tag string) bool` to check whether another element tag is registered.
- `Report`: `func(Diagnostic)` to emit warnings or errors (build positioned diagnostics with `plugin.DiagnosticAt`).

`Build` must return a `plugin.Result` with **exactly one** output field populated:

- `HTML string`: static HTML markup with no runtime calls.
- `Crest []ast.Node`: Crest AST nodes that the compiler processes as if written directly in the template (these may contain other plugin elements).
- `Call *plugin.RuntimeCall`: a Go expression (`Expr goast.Expr`) and import list (`Imports []string`) evaluated at render time that yields a `crest.Component`.

Any `Result` may also attach `Assets []plugin.AssetRef`, where each reference records `Logical`, `Hash`, and `Integrity` (`sha384`).

## Diagnostics and determinism checks

The Crest compiler reports plugin registration, attribute validation, and build failures as structured diagnostics:

| Code | Meaning |
| :--- | :--- |
| `W0330` | Plugin tag collides with an existing Crest component |
| `W0331` | Invalid or missing attribute according to `ElementSpec.Attrs` |
| `W0332` | Dynamic attribute expression passed to a `StaticOnly` element |
| `W0340`–`W0344` | Plugin build failures, including `W0343` for non-deterministic output |

> [!DIAGNOSTIC: W0332]
> A `StaticOnly` element requires compile-time constant attributes. Pass a static value, or change the element's `Mode` to `plugin.StaticOrRuntime` and return a `*plugin.RuntimeCall` when dynamic expressions are supported.

> [!DIAGNOSTIC: W0343]
> Run `fletch check --cold-plugins` in CI to verify plugin determinism. Fletch compiles your templates twice against an empty cache and reports `W0343` if a plugin produces different output between runs.

## Inspecting registered elements

Print every registered element, its execution mode, and its attribute schema as JSON:

```bash
fletch ax inspect elements --json
```

## Reference

### `plugin.ElementSpec` fields

| Field | Type | Purpose |
| :--- | :--- | :--- |
| `Tag` | `string` | Full element tag name (for example, `"f:badge"`) |
| `Prefix` | `bool` | When `true`, matches any tag starting with `Tag` |
| `Description` | `string` | Short description shown in LSP and `fletch ax inspect elements` |
| `RawBody` | `bool` | Passes the element body unparsed as `el.RawBody` |
| `Mode` | `plugin.Mode` | `plugin.StaticOnly` or `plugin.StaticOrRuntime` |
| `Version` | `string` | Plugin version folded into cache keys when output format changes |
| `Attrs` | `[]plugin.AttrSpec` | Attribute schema (`String`, `Int`, `Bool`, `Enum`, `URL`, or a Go type name) |

### Standard library helpers in `crest/plugin`

| Helper | Purpose |
| :--- | :--- |
| `plugin.DirSink(dir, urlPrefix)` | Writes emitted assets to `dir` and returns URLs under `urlPrefix` |
| `plugin.InlineSink(maxBytes)` | Inlines assets up to `maxBytes` as data URIs |
| `plugin.FileCache(dir)` | Disk-backed `BuildCache` that deduplicates concurrent work per key |
| `plugin.KeyOf` | Computes deterministic hex SHA-256 cache keys from plugin inputs |
| `plugin.Dedent` | Strips shared leading indentation from raw element bodies |
| `plugin.ImageSize` | Reads image dimensions using only the standard library |
| `plugin.DiagnosticAt` | Constructs a positioned `plugin.Diagnostic` for `bc.Report` |
