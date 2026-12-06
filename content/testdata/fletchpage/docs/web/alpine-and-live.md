---
title: "Alpine.js & Live Interactivity"
description: "Embed Alpine.js 3.17.6 and the $fletch Live bridge in Go without Node, npm, or CDN: strict CSP defaults, signal entanglement, DOM hooks, and Precognition."
seoTitle: "Alpine.js and Live interactivity · Fletch"
ogTitle: "Alpine.js and Live"
ogSubtitle: "Embedded Alpine.js 3.17.6, strict CSP, and the $fletch bridge."
ogImageAlt: "Fletch live docs card titled \"Alpine.js and Live\" covering embedded Alpine.js 3.17.6, strict CSP, and the $fletch bridge."
badge: "live"
package: "github.com/fletchhq/fletch/alpine"
packages: ['github.com/fletchhq/fletch/alpine', 'github.com/fletchhq/fletch/live']
offline: "alpine"
---

The `github.com/fletchhq/fletch/alpine` package embeds official Alpine.js 3.17.6 (both `@alpinejs/csp` and standard `alpinejs`, MIT licensed) together with the `$fletch` Live bridge plugin directly in your Go binary. No Node.js, npm, or external CDN is required.

## Introduction

Many UI interactions belong purely in the browser: opening a dropdown, toggling a disclosure panel, trapping focus in a modal, or showing live field validation while the user types. Sending a network round-trip for every menu click adds latency, while adding a separate JavaScript toolchain adds build complexity.

Fletch solves that by embedding Alpine.js alongside a small `$fletch` bridge that coordinates cleanly with Live DOM patches, Live signals, and Precognition form validation. Assets are served under `alpine.Prefix` (`/_fletch/alpine/<name>.<hash>.js`) with content-hashed URLs and per-request CSP nonces from `router/secure`.

Alpine is strictly opt-in. An application that omits `fletch.WithAlpine` mounts no `/_fletch/alpine/*` routes and links none of the embedded Alpine scripts into its binary.

## Setup in a Fletch app

Enabling Alpine takes three steps: configure `fletch.WithAlpine` in `bootstrap/app.go`, register the `<f:alpine />` compiler element in `fletch.plugins.go`, and render `<f:alpine />` in your layout `<head>`.

### 1. Configure `fletch.New`

Pass `fletch.WithAlpine()` in `bootstrap/app.go` to enable the default CSP-safe build (`@alpinejs/csp`), or pass `alpine.Standard()` if you explicitly want the standard Alpine build:

```go
// Default: @alpinejs/csp (works under strict CSP with no 'unsafe-eval')
app := fletch.New(
	fletch.WithAlpine(),
)

// Explicit opt-in: standard alpinejs build
app := fletch.New(
	fletch.WithAlpine(alpine.Standard()),
)
```

`fletch.WithAlpine` mounts the content-hashed script routes, writes `data-f-signals` on every Live root so `$fletch.signal` resolves signals by name, and registers an `alpine` subsystem in `fletch ax inspect`.

### 2. Register the Crest plugin

Add `alpine.Element()` from `github.com/fletchhq/fletch/elements/alpine` to `fletch.plugins.go` next to the scaffold's `icon.Element()`:

```go
//go:build fletchbuild

package main

import (
	"github.com/fletchhq/fletch/cmd/fletchbuild"
	"github.com/fletchhq/fletch/elements/alpine"
	"github.com/fletchhq/fletch/elements/icon"
)

func main() {
	fletchbuild.Main(fletchbuild.Elements(icon.Element(), alpine.Element()))
}
```

`fletch gen` rebuilds the cached compiler in `.fletch/bin/compiler` automatically whenever `fletch.plugins.go` changes.

### 3. Render `<f:alpine />` in your layout

Place `<f:alpine />` inside `<head>` in `ui/layouts/app.crest`, outside any Live root:

```crest
<!doctype html>
<html lang="en">
<head>
	<meta charset="utf-8" />
	<slot name="head" />
	<f:alpine />
</head>
<body>
	<slot />
	<slot name="scripts" />
</body>
</html>
```

`<f:alpine />` emits two deferred `<script>` tags carrying the request's CSP nonce: the `$fletch` bridge loads first, followed by Alpine. Rendering `<f:alpine />` without `fletch.WithAlpine` configured fails with `alpinert.ErrNotEnabled`.

## CSP build vs. standard build

Fletch defaults to `@alpinejs/csp` so you can keep Fletch's strict nonce-based Content Security Policy (`script-src 'self' 'nonce-...'`) without enabling `'unsafe-eval'`. Choose between the two builds based on how you author Alpine behavior:

| Build | Option | Script CSP requirement | Allowed inline expressions |
| --- | --- | --- | --- |
| `@alpinejs/csp` (default) | `fletch.WithAlpine()` | `script-src 'self' 'nonce-...'` | Property access, method calls, object literals, direct assignments |
| `alpinejs` (standard) | `fletch.WithAlpine(alpine.Standard())` | Requires `'unsafe-eval'` in `secure.Config` | Full JavaScript expressions, including arrow functions and inline operators |

### Writing components for `@alpinejs/csp`

Under the default `@alpinejs/csp` build, inline attributes support property lookups, method calls, object literals, and direct assignments, while rejecting arbitrary inline JavaScript and arrow functions. Put multi-step logic in `Alpine.data("name", function () { ... })` inside a nonce'd `<script>` tag or same-origin JS file on the `alpine:init` event:

```js tab="resources/js/dropdown.js"
document.addEventListener("alpine:init", function () {
	Alpine.data("dropdown", function () {
		return {
			open: false,
			toggle() {
				this.open = !this.open;
			},
			close() {
				this.open = false;
			},
		};
	});
});
```

```crest tab="ui/components/dropdown.crest"
<div x-data="dropdown" @click.outside="close">
	<button type="button" @click="toggle">Menu</button>
	<div x-show="open" x-cloak>
		<slot />
	</div>
</div>
```

This keeps templates readable and lets your browser enforce a strict CSP across every page, including Fletch's built-in `fletchPrecognition` component.

### Opting into `alpine.Standard()` and per-layout selection

When you configure `fletch.WithAlpine(alpine.Standard())`, Fletch serves both embedded builds:

- `<f:alpine />` emits the standard `alpinejs` build by default.
- `<f:alpine mode="csp" />` still selects `@alpinejs/csp` for individual layouts (such as checkout or account security screens) where you want zero `'unsafe-eval'`.

If you write `<f:alpine mode="standard" />` without passing `alpine.Standard()` to `fletch.WithAlpine`, rendering fails with `alpine.ErrStandardDisabled`.

> [!DIAGNOSTIC: W0315]
> `fletch check` emits diagnostic `W0315` when `alpine.Standard()` is configured and no Go code in your application adds `'unsafe-eval'` to `secure.Config`. Either switch back to the default `@alpinejs/csp` build or explicitly allow `'unsafe-eval'` in `secure.Config`.

## The `$fletch` bridge API

The `$fletch` Alpine magic targets the closest enclosing `[data-f-live]` root element. Every bridge method works even if Alpine initializes before the Live transport finishes connecting.

| Member | Behavior |
| --- | --- |
| `$fletch.push(name, payload)` | Sends `name` and `payload` to the enclosing component's `HandleEvent(ctx, name, payload)` without waiting for a response. |
| `$fletch.call(name, payload)` | Sends `name` and `payload` to `HandleEvent(ctx, name, payload)` and returns a `Promise` that resolves after the server's DOM diff is applied. |
| `$fletch.on(name, fn)` | Subscribes to server-pushed events from `ctx.PushEvent(name, payload)` (`fletch:event:<name>`). Detaches automatically on Alpine teardown and returns `undefined` so `x-init="$fletch.on(...)"` is safe. |
| `$fletch.signal(name)` | Entangles an Alpine property with a Live signal by case-insensitive Go field name (matching `$open` in Crest). |
| `$fletch.root` | The closest enclosing `[data-f-live]` DOM element, or `null` outside a Live root. |

### Calling server handlers and pre-connect queueing

Before the WebSocket join completes or the SSE stream fires `open`, `$fletch` buffers up to 32 `push` and `call` invocations in order and flushes them once connected. A 33rd pre-connect call rejects immediately with code `W6014` (`too many events before connect`). If the connection drops while a `$fletch.call` is in flight, its `Promise` rejects with `W6014` (`connection lost`), noting that the server may or may not have run `HandleEvent`.

`$fletch.call` always routes through `HandleEvent(ctx, name, payload)` and never calls Go action methods directly by name. When `HandleEvent` returns an error (such as `W6005`), the `Promise` rejects with an `Error` carrying `code`, `msg`, and `field` properties:

```js
document.addEventListener("alpine:init", function () {
	Alpine.data("renameForm", function () {
		return {
			title: "",
			saving: false,
			error: "",
			async submit() {
				this.saving = true;
				this.error = "";
				try {
					await this.$fletch.call("rename", { title: this.title });
				} catch (err) {
					this.error = err.msg || "Save failed";
				} finally {
					this.saving = false;
				}
			},
		};
	});
});
```

### Listening to `PushEvent` from Go

Use `$fletch.on` inside `x-init` or an `Alpine.data` `init()` hook to react to `ctx.PushEvent(name, payload)` calls from your Live component:

```js tab="resources/js/toast.js"
document.addEventListener("alpine:init", function () {
	Alpine.data("toastBanner", function () {
		return {
			notice: "",
			init() {
				this.$fletch.on("saved", (detail) => {
					this.notice = detail.message || "";
				});
			},
		};
	});
});
```

```crest tab="ui/partials/toast.crest"
<div x-data="toastBanner">
	<p x-show="notice" x-text="notice"></p>
</div>
```

Because `$fletch.on` returns `undefined`, Alpine does not interpret an `x-init` expression as a cleanup function; listener teardown is wired automatically when Alpine destroys the element tree.

### Entangling Live signals with `$fletch.signal`

`$fletch.signal(name)` binds an Alpine property directly to a Live `Local` or `Shared` signal using the Go field name (case-insensitive, matching `$open` in Crest). Writes from Alpine update the Live signal, and updates pushed from Go update the Alpine property.

## DOM patch lifecycle and ownership

Live and Alpine coordinate automatically whenever the server patches the DOM:

1. Before removing elements during a replaced branch, removed keyed row, or full re-render, Live calls `Alpine.destroyTree` so component `destroy()` hooks run and `$fletch.on` listeners detach cleanly.
2. After inserting new elements, Live calls `Alpine.initTree` before dispatching any `PushEvent` payloads carried in the same frame.
3. Keyed `{for ... key <expr>}` rows that move positions preserve their Alpine state.
4. Elements marked with `data-f-ignore` and a stable `id` keep their Alpine state across parent re-renders.

Keep DOM ownership separated between Live and Alpine. Never put Crest dynamic expressions inside `<template x-if>`, `<template x-for>`, `x-html`, or `x-text`. Wrap any subtree whose DOM structure Alpine owns in `data-f-ignore` with a stable `id`:

```crest
<div id="tag-editor" data-f-ignore x-data="tagEditor">
	<template x-for="tag in tags" :key="tag">
		<span x-text="tag"></span>
	</template>
</div>
```

## Crest attribute parity and `W0313`

Crest passes standard quoted Alpine attributes through as static HTML without treating `{ ... }` inside quotes as Go expressions. Directives such as `x-data="{ open: false }"`, `:class="{ 'is-open': open }"`, `@click.outside="open = false"`, `x-on:keydown.escape.window="open = false"`, `x-transition:enter="..."`, and `x-cloak` sit directly beside Crest's `class:`, `on:`, and `bind:` directives:

```crest
<div
	x-data="{ open: false }"
	@click.outside="open = false"
	x-on:keydown.escape.window="open = false"
	class:is-loading={c.Loading}
>
	<button type="button" @click="open = !open" :class="{ 'is-open': open }">
		Actions
	</button>
</div>
```

To prevent script injection, Crest rejects unquoted Go expressions inside Alpine directive attributes (`x-data={...}`, `@click={...}`, `:class={...}`, and any `x-*` attribute except `x-transition*` and `x-ref`) with diagnostic `W0313`. Pass server-rendered values via `data-*` attributes or `$fletch.signal` instead:

```crest
<!-- Blocked by W0313 -->
<div x-data={c.InitialJSON}></div>

<!-- Safe: read data-* inside Alpine.data init(), or bind with $fletch.signal -->
<div data-initial-tab={c.Tab} x-data="tabs"></div>
```

## Live validation with `fletchPrecognition`

Fletch registers a built-in `x-data="fletchPrecognition"` Alpine component that runs under strict `@alpinejs/csp` with no `eval` or `new Function`. It validates inputs against the form's own typed route as the user types by sending `Precognition: true` and `Precognition-Validate-Only: <field>` headers.

Attach `x-data="fletchPrecognition"` to any standard HTML form backed by a Fletch typed route:

```crest
<form method="post" action="/signup" x-data="fletchPrecognition">
	<input name="email" :aria-invalid="hasError('email')" />
	<p x-show="hasError('email')" x-text="errors.email"></p>
</form>
```

Your route's authentication, middleware, input binding, and validation run on the server, returning `204 No Content` when valid or `422 Unprocessable Entity` with field errors without executing the form's handler. See [Forms & Uploads](/docs/web/forms-and-uploads) for server-side Precognition headers and plain `http.Handler` helpers.

### Configuration attributes

| Attribute | Default | Purpose |
| --- | --- | --- |
| `data-precognition-debounce` | `300` | Debounce delay in milliseconds before firing a validation request. |
| `data-precognition-action` | Form `action` | Overrides the target validation URL. |
| `data-precognition-method` | Form `method` | Overrides the HTTP method used for validation requests. |

### Component state and methods

| Member | Purpose |
| --- | --- |
| `errors` | Map of field names to validation error messages. |
| `valid` | Map of field names to boolean validation results. |
| `touched` | Tracks fields the user has interacted with. |
| `validating` | Boolean indicating an in-flight validation request. |
| `hasError(name)` | Returns whether the named field currently has a validation error. |
| `isValid(name)` | Returns whether the named field has been validated with no errors. |

## Standalone usage without the `fletch` meta-module

Applications using `crest`, `router`, and `live` directly without importing `github.com/fletchhq/fletch` can wire the Alpine bundle manually:

```go
b := alpine.New() // or alpine.New(alpine.Standard())

// Mount the embedded script handler at each path returned by b.Paths()
handler := b.Handler()
for _, p := range b.Paths() {
	mux.Handle(p, handler)
}

// Inject the tag renderer into request context for <f:alpine />
ctx = alpinert.WithTags(ctx, func(ctx context.Context, mode string) (string, error) {
	return b.Tags(alpine.Mode(mode), nonce)
})
```

`alpinert` is `github.com/fletchhq/fletch/elements/alpine/rt`. Its `TagsFunc` receives the render context and the `mode` attribute of `<f:alpine />` as a string (`""`, `"csp"`, or `"standard"`); convert it to `alpine.Mode` for `Bundle.Tags`, passing the current request's CSP `nonce`.

When mounting standalone Live components alongside Alpine, pass `live.WithSignalNames(...)` so Live writes `data-f-signals` on the root element for `$fletch.signal` lookups.

See [Live Components](/docs/web/live-components) for the full server lifecycle and wire error codes, and [Crest Templates](/docs/web/crest-templates) for template attribute rules.
