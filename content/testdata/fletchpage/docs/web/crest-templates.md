---
title: "Crest Templates"
description: "Compile .crest HTML templates to Go with fletch gen and zero reflection: expressions, control flow, named slots, layouts, <f:icon>, and Alpine."
seoTitle: "Crest templates · Fletch"
ogTitle: "Crest templates"
ogSubtitle: "HTML-first .crest files compiled to typed Go with zero reflection."
ogImageAlt: "Fletch crest docs card titled \"Crest templates\" about HTML-first .crest files compiled to Go with zero runtime reflection."
badge: "crest"
package: "github.com/fletchhq/fletch/crest"
packages: ['github.com/fletchhq/fletch/crest']
offline: "crest-templates"
---

Crest (`github.com/fletchhq/fletch/crest`) is Fletch's standalone HTML template language. Templates live in `.crest` files and compile into ordinary `*_crest.go` files so the Go compiler checks every expression and component prop before your binary runs.

## Introduction

Runtime template engines parse markup at startup and resolve field names with reflection, which pushes typos and wrong types to runtime failures. Crest removes that gap by compiling every `.crest` file into plain Go code with a `Render(ctx context.Context, w io.Writer) error` method. There is no template parser or reflection in production.

The `crest` module has zero dependencies on the rest of Fletch. Alongside the runtime package, it includes `crest/ast`, `crest/slot`, `crest/tools/compiler`, `crest/tools/cmd/crest`, `crest/tools/lsp`, and `crest/plugin`. Run `fletch gen` inside a Fletch app, or `crest gen` when using Crest on its own.

## Component structs and generated Go code

Each `.crest` file pairs with a Go struct in the same package. By default, Crest matches the filename to a PascalCase struct name (`board.crest` binds `Board`; `task_row.crest` binds `TaskRow`) and sets the method receiver to the lowercase first letter of the type (`b` for `Board`), or reuses the receiver name of any method already declared on that struct.

Define the data struct in Go and reference its fields through the receiver in the matching `.crest` file:

```go tab="modules/tasks/views/board.go"
package views

type Task struct {
	ID    string
	Title string
	Done  bool
}

type Board struct {
	Heading string
	Tasks   []Task
}
```

```crest tab="modules/tasks/views/board.crest"
<section class="board">
	<h1>{b.Heading}</h1>
	{if len(b.Tasks) == 0}
		<p>No tasks yet.</p>
	{else}
		<ul>
			{for _, t := range b.Tasks key t.ID}
				<li class:done={t.Done}>{t.Title}</li>
			{/for}
		</ul>
	{/if}
</section>
```

Running `fletch gen` writes `board_crest.go` beside `board.crest` containing `func (b Board) Render(ctx context.Context, w io.Writer) error`. Because that method satisfies both `crest.Component` and `router.Renderer`, you may pass a `Board` value straight to `router.Page(...)` or `router.GetHTML`.

> [!TIP]
> Commit generated `*_crest.go` files to version control. Plain `go build` and `go test` then work without running a code generator first, and Go type-checks every template expression as ordinary code.

### Overriding the struct or receiver name

Two optional directives at the top of a `.crest` file override the filename conventions, one per line: `{type Name}` binds a different struct in the package, and `{receiver name}` sets the receiver identifier:

```crest
{type Board}
{receiver board}

<h1>{board.Heading}</h1>
```

## Expressions, attributes, and escaping

Crest evaluates Go expressions inside `{expr}` and escapes the result for its HTML context before writing to `w`.

- `{expr}` writes an HTML-escaped Go value into element text.
- `attr={expr}` sets a dynamic attribute value.
- `class:name={cond}` toggles CSS class `name` using `crest.ClassIf`.
- `asset("css/app.css")` resolves a fingerprinted asset URL through `crest.AssetURL`.

```crest
<link rel="stylesheet" href={asset("css/app.css")} />
<article id={p.Slug} class:featured={p.Featured}>
	<h2>{p.Title}</h2>
</article>
```

### Rendering unescaped HTML

When a value already contains sanitized or trusted HTML (such as output from a Markdown renderer), wrap it with `crest.Raw([]byte)` or `crest.RawString(string)` so Crest skips `crest.EscapeHTML`.

> [!WARNING]
> Be very careful when echoing user input with `crest.Raw` or `crest.RawString`. Both bypass HTML escaping completely and must receive only trusted or sanitized markup.

## Control flow

Crest provides two control-flow blocks, `{if}` and `{for}`, keeping logic close to Go syntax.

### Conditionals

`{if}` takes any Go boolean expression and supports `{else if}` and `{else}` branches:

```crest
{if u.IsAdmin}
	<span class="badge">Admin</span>
{else if u.IsMember}
	<span class="badge">Member</span>
{else}
	<span class="badge">Guest</span>
{/if}
```

`{if}` accepts a plain boolean expression only; Go initializer statements such as `{if msg := f(); msg != ""}` are rejected by the parser.

### Loops and row keys

`{for}` takes a Go `range` clause followed by `key <expr>`:

```crest
{for _, item := range l.Items key item.ID}
	<div>{item.Name}</div>
{/for}
```

> [!DIAGNOSTIC: W0310]
> Include a stable `key` on every `{for}` loop. Omitting `key` emits warning `W0310`: the template still compiles, but Live diffs rows by index instead of identity, so inserting or removing a row can disturb DOM state in the rows below it.

## Components, layouts, and slots

Any uppercase tag resolves as a Go component. Standard HTML tags, SVG tags, tags containing a hyphen (`<my-element>`), and `<f:*>` tags are never treated as Go components.

- `<Card title="Tasks">` instantiates `Card` in the same package.
- `<components.Badge label={t.Status} />` instantiates `Badge` from an imported package.

When a template references a component from another package that the companion `.go` file does not mention directly, add a blank import in that `.go` file (for example `_ "myapp/ui/components"`) so the package resolves. Unexported or misspelled prop names and slots fail static checks with diagnostic `W0308`.

### Application layouts and named slots

Shared UI lives under `ui/`: layouts in `ui/layouts/`, reusable primitives in `ui/components/`, fragments in `ui/partials/`, and HTML email templates in `ui/emails/` (see [Emails & Mailers](/docs/web/emails-and-mailers)).

The scaffolded `ui/layouts/app.crest` binds the `App` struct, whose `Head`, `Scripts`, and `Children` fields (each a `crest.Component`) back the named and default slots:

```go tab="ui/layouts/app.go"
package layouts

import "github.com/fletchhq/fletch/crest"

type App struct {
	Title    string
	Head     crest.Component
	Children crest.Component
	Scripts  crest.Component
}
```

```crest tab="ui/layouts/app.crest"
<!doctype html>
<html lang="en">
<head>
	<meta charset="utf-8" />
	<title>{a.Title}</title>
	<link rel="stylesheet" href={asset("css/app.css")} />
	<slot name="head" />
</head>
<body>
	<main><slot /></main>
	<script type="module" src={asset("js/app.js")}></script>
	<slot name="scripts" />
</body>
</html>
```

Views compose the layout as a component element and pass named slots via `<slot:name>` alongside the default body. Remember to blank-import `_ "myapp/ui/layouts"` in the view's `.go` file:

```crest
<layouts.App title="Tasks">
	<slot:head>
		<meta name="description" content="Team task board" />
	</slot:head>

	<h1>Tasks</h1>
	<p>Rendered into the default slot.</p>

	<slot:scripts>
		<script src={asset("js/board.js")} defer></script>
	</slot:scripts>
</layouts.App>
```

`<slot />` renders the component's `Children` field, while `<slot name="head" />` renders `Head` and `<slot name="scripts" />` renders `Scripts`.

## Built-in `<f:*>` elements

Built-in `<f:*>` elements run through the exact same `crest/plugin` interface available to custom project elements.

| Element | Purpose |
| --- | --- |
| `<f:csrf />` | Emits the hidden CSRF token input for HTML forms. |
| `<f:img>` | Renders responsive `<picture>` markup backed by `github.com/fletchhq/fletch/images`. |
| `<f:markdown>` | Compiles inline Markdown at build time into sanitized HTML. |
| `<f:alpine />` | Emits nonce'd `$fletch` bridge and Alpine.js `<script>` tags inside `<head>`. |
| `<f:icon>` | Inlines SVG icons resolved through `elements/icon/iconset`. |

### Dynamic props on `<f:icon>`

`<f:icon>` resolves static icon names from `elements/icon/iconset` at compile time while accepting dynamic Go expressions for `size` and `class`:

```crest
<f:icon name="check" size={sizeExpr} class={classExpr} />
```

Register custom SVG packs or icon lookups through `elements/icon/iconset` so project-specific names resolve during `fletch gen`. To author your own `<f:*>` compiler elements, see [Crest Plugins](/docs/web/crest-plugins).

## Live attributes in Crest

When a template backs a Live component, Crest compiles event handlers and signal bindings directly into the generated Go file.

### Delegated events and modifiers

Attach server actions with `on:EVENT={handler}` or `on:EVENT.modifier={handler}`:

```crest
<form on:submit.prevent={b.Save}>
	<input type="text" bind:value={$query} on:keydown.escape={b.Clear} />
	<label>
		<input type="checkbox" bind:checked={$onlyOpen} />
		Open only
	</label>
	<p show={b.HasMatches}>Matches found</p>
	<span text={$status}></span>
</form>
```

Crest delegates `click`, `dblclick`, `submit`, `change`, `input`, `keydown`, `keyup`, `focusin`, and `focusout`, and accepts modifiers `escape`, `enter`, `tab`, `space`, `up`, `down`, `left`, `right`, `delete`, `backspace`, `prevent`, `stop`, and `self`. Non-delegated event names or unknown modifiers emit warning `W0311`, and duplicate `on:` handlers for the same event on one element fail with `W0304`.

For reactive DOM bindings, `show={expr}` lowers to `hidden` plus `data-f-show`, `text={expr}` lowers to `data-f-text`, and two-way input bindings allow `bind:value={$sig}` and `bind:checked={$sig}` only (any other `bind:` target fails with `W0309`). See [Live Components](/docs/web/live-components) for the full Live lifecycle.

## Alpine.js attribute pass-through

Quoted Alpine.js attributes pass through Crest untouched as static HTML. Curly braces inside quoted Alpine expressions do not collide with Crest's `{expr}` syntax, so directives like `x-data="{ open: false }"`, `:class="{ 'is-open': open }"`, `@click.outside="open = false"`, `x-on:keydown.escape.window="open = false"`, and `x-transition:enter="..."` work directly beside Crest's `class:`, `on:`, and `bind:` directives:

```crest
<div
	x-data="{ open: false }"
	@click.outside="open = false"
	x-on:keydown.escape.window="open = false"
>
	<button type="button" @click="open = !open" :class="{ 'is-active': open }">
		Options
	</button>
	<div x-show="open" x-transition:enter="fade-in">
		<slot />
	</div>
</div>
```

To stop untrusted server strings from turning into executable JavaScript, Crest blocks unquoted Go expressions in Alpine and inline JS handler attributes (`x-data={...}`, `@click={...}`, `:class={...}`, and any `x-*` attribute except `x-transition*` and `x-ref`) with diagnostic `W0313`. Pass dynamic server values through `data-*` attributes or `$fletch.signal` instead. See [Alpine.js & Live Interactivity](/docs/web/alpine-and-live) for setup and CSP rules.

## Reference

### Core Go API (`github.com/fletchhq/fletch/crest`)

| Symbol | Purpose |
| --- | --- |
| `crest.Component` | Interface implemented by generated templates: `Render(ctx context.Context, w io.Writer) error`. |
| `crest.ComponentFunc` | Adapts a `func(context.Context, io.Writer) error` to `crest.Component`. |
| `crest.Raw` / `crest.RawString` | Writes pre-escaped HTML without calling `EscapeHTML`. |
| `crest.AssetResolver` / `WithAssetResolver` / `AssetURL` | Resolves logical asset paths to fingerprinted URLs via context. |
| `crest.EscapeHTML` | Escapes text for HTML output. |
| `crest.ClassIf` / `crest.ClassList` | Conditional and combined CSS class helpers used by generated templates. |
| `crest.NewWriter` | Constructs a template writer. |

### Compiler diagnostics (`fletch gen` and `fletch check`)

`fletch check --json` compiles and type-checks every template. Go compiler errors inside `*_crest.go` map back to the original `.crest` file, line, and column under diagnostic code `GO`.

| Code | Cause | Resolution |
| --- | --- | --- |
| `GO` | Go type-check error in generated `*_crest.go` | Fix the Go expression at the reported `.crest` line and column. |
| `W0302` | Form field mismatch | Align input field names with the target form struct. |
| `W0303` | Unknown signal reference | Declare the signal field on the Live component struct. |
| `W0304` | Duplicate `on:` handler for the same event on one element | Keep one `on:<event>` attribute per event on each element. |
| `W0308` | Cross-package component resolution, unexported prop, or misspelled slot | Add a blank import for the component package and verify exported field names. |
| `W0309` | Unsupported `bind:` target or incompatible element | Use `bind:value` or `bind:checked` bound to a valid Live signal on a matching form input. |
| `W0310` | Warning: `{for}` loop has no `key` | Add a stable unique key: `{for _, x := range xs key x.ID}`. |
| `W0311` | Non-delegated event name or unknown event modifier | Use a supported delegated event name and modifier. |
| `W0313` | Dynamic Go expression in an Alpine or JS handler attribute | Pass values via `data-*` attributes or `$fletch.signal` (only `x-transition*` and `x-ref` allow dynamic Go expressions). |
| `W0314` | Live form input matches PCI payment card field naming | Collect card fields in your payment provider's hosted iframe or element. |
| `W0315` | `alpine.Standard()` enabled without `'unsafe-eval'` in `secure.Config` | Use the default `@alpinejs/csp` build, or explicitly allow `'unsafe-eval'` in `secure.Config`. |
| `W0330`–`W0344` | `<f:*>` plugin registration, attribute, or build errors | Check `fletch.plugins.go`, element attributes, and deterministic build output (`fletch check --cold-plugins`). |
| `W0401` | Unresolved `asset("...")` reference | Confirm the path exists under `resources/` and matches the asset manifest. |
