---
title: "Live Components"
description: "Stream Crest DOM diffs from Go over WebSocket with SSE+POST fallback using signals, actions, hooks, PushEvent, Redirect, and wire error codes."
seoTitle: "Live components · Fletch"
ogTitle: "Live components"
ogSubtitle: "Server-driven Go UI over WebSocket and SSE+POST with DOM diffs."
ogImageAlt: "Fletch live docs card titled \"Live components\" showing server-driven Go UI over WebSocket and SSE+POST with DOM diffs."
badge: "live"
package: "github.com/fletchhq/fletch/live"
packages: ['github.com/fletchhq/fletch/live']
offline: "live-components"
---

Fletch Live (`github.com/fletchhq/fletch/live`) renders HTML on the server using Crest templates, keeps state and business logic in Go, and streams minimal DOM diffs to the browser over WebSocket with automatic SSE+POST fallback.

## Introduction

Building interactive views usually forces you to maintain a JSON API, duplicate state and validation in a client framework, and wire up manual synchronization. Fletch Live removes that second application layer: you write a Go struct and a `.crest` template, and Live handles the initial server render, transport negotiation, event dispatch, and DOM patching.

`github.com/fletchhq/fletch/live` is a standalone Go module whose only framework dependency is `crest/slot`. You may mount Live components inside a full Fletch app or serve them from any `net/http` server.

## Mounting Live components

Inside a Fletch app, register a Live component with `fletch.MountLive`. It registers both the initial `GET` page route and the matching `POST` event endpoint under one route name. Running `fletch make live tasks counter` writes this line into your module's `routes.go`:

```go
func (m *Module) routes(a *fletch.App) {
	fletch.MountLive(
		a.Router(),
		"tasks.counter",
		"/tasks/counter",
		func() live.Component { return &Counter{} },
	)
}
```

If you prefer to register routes yourself, `fletch.Live(fn, opts...)` returns the same endpoint as a plain `http.Handler` so you can wire `GET` and `POST` on `a.Router().Handle(...)`. Outside a Fletch app, construct a `*live.Handler` directly with `live.New(newView, opts...)`, which implements `http.Handler`. Inside Live handlers on a Fletch app, read the configured database handle with `fletch.DB(ctx)`.

## Component lifecycle

A Live component is a Go struct paired with a `.crest` template that satisfies `live.Component`:

```go
type Component interface {
	slot.Renderer
	Mount(*live.Ctx) error
}
```

`fletch gen` compiles the struct's template (for example `counter.crest` for `Counter`) into `counter_crest.go`, supplying both `Render(ctx context.Context, w io.Writer) error` and `RenderSlots(*slot.Track) slot.Rendered`. You never write `Render` or slot diffing by hand.

Here is a complete counter component with an action method and a custom event handler:

```go tab="modules/tasks/counter.go"
package tasks

import (
	"context"
	"encoding/json"

	"github.com/fletchhq/fletch/live"
)

type Counter struct {
	Count int
}

func (c *Counter) Mount(ctx *live.Ctx) error {
	return nil
}

func (c *Counter) Inc(ctx context.Context) error {
	c.Count++
	return nil
}

func (c *Counter) HandleEvent(ctx *live.Ctx, name string, payload json.RawMessage) error {
	if name == "reset" {
		c.Count = 0
		return ctx.PushEvent("toast", map[string]string{"message": "Counter reset"})
	}
	return nil
}
```

```crest tab="modules/tasks/counter.crest"
<section>
	<p>Count: {c.Count}</p>
	<button type="button" on:click={c.Inc}>+</button>
</section>
```

Each lifecycle hook has a clear job:

- `Mount(ctx *live.Ctx) error` runs once per session on initial render or remount. `*live.Ctx` embeds `context.Context` and cancels automatically when the session closes or is evicted.
- Action methods take `context.Context` (which is the session's `*live.Ctx` at runtime) plus an optional pointer to a typed input struct. Any action input struct must implement `Authorize(context.Context) error` or embed `fletch.Public`; generated code runs `Authorize` before invoking the action.
- `HandleEvent(ctx *live.Ctx, name string, payload json.RawMessage) error` (`live.EventHandler`) receives custom events sent from JavaScript hooks or Alpine's `$fletch.push` and `$fletch.call`.
- `Recover(ctx *live.Ctx, r live.Recovery) error` restores client-held state after a reconnect. Call `r.Signal(&c.Draft)` to recover a client signal value or `r.Form("title")` to read a recovered form input.

### Pushing events and redirecting from Go

From `Mount`, an action, or `HandleEvent`, call two methods on `*live.Ctx` to drive browser behavior directly:

- `ctx.PushEvent(name, payload) error` dispatches a custom `fletch:event:<name>` browser event to JavaScript hooks or Alpine's `$fletch.on`.
- `ctx.Redirect(url) error` navigates the browser after a server-side state transition (for example, redirecting to a newly created record).

## Per-view `<head>` tags and embeddable roots

### Setting `<head>` metadata with `Head()`

Implement `Head() template.HTML` (`live.HeadProvider`) on a component to inject per-view `<head>` markup such as `<title>` or `<meta>` tags on the initial HTTP render:

```go
func (c *Counter) Head() template.HTML {
	return template.HTML(`<title>Counter · Tasks</title>`)
}
```

`Head()` runs once right after `Mount` during the initial HTTP response. When using a custom shell via `live.WithLayout`, read the rendered head markup from the request with `live.Head(r)`.

### Embeddable Live roots

You do not need an entire page to be owned by Live. To mount a Live component inside a standard or cached HTML page, configure the Live handler with `live.WithEndpoint(path)` (which writes `data-f-endpoint`) and render the mount point in your host page with `live.EmbedHTML(endpoint, nonce)`:

```go
h := live.New(
	func() live.Component { return &CartWidget{} },
	live.WithEndpoint("/_live/cart"),
	live.WithNonce(secure.Nonce),
)

// Inside the surrounding static or server-rendered page:
embed := live.EmbedHTML("/_live/cart", secure.Nonce(r.Context()))
```

`live.EmbedHTML` emits `<div data-f-live data-f-endpoint="/_live/cart"></div>` together with the nonce'd runtime `<script type="module">` tag so the surrounding page stays cacheable while the widget connects and streams updates on its own.

## Signals

Signals separate fast client-side reactive UI state from full server re-renders:

- `live.Local[T]` holds client-owned UI state such as modal visibility, active tab, or draft input text. Client changes apply locally in the browser without a server round-trip.
- `live.Shared[T]` stays synchronized between client interactions and updates pushed from Go.

Crest binds signals directly on elements:

```crest
<button type="button" on:click={c.Save}>Save</button>
<p show={$dirty}>Unsaved changes</p>
<span text={$status}></span>
<div class:is-open={$open}></div>
<input type="text" bind:value={$query} />
<input type="checkbox" bind:checked={$archived} />
```

Invalid `bind:value` or `bind:checked` bindings fail at compile time with diagnostic `W0309`.

When pairing standalone Live handlers with Alpine.js (without `fletch.WithAlpine`), pass `live.WithSignalNames(...)` so Live writes `data-f-signals` on the root element and `$fletch.signal` can look up signals by field name.

## Client interop: hooks, `data-f-ignore`, and Alpine.js

Use three mechanisms to coordinate browser-only JavaScript with Live DOM patches:

- **`data-f-hook`:** Attach a client-side lifecycle hook to an element managed by Live (useful for charting libraries, rich text editors, or clipboard widgets). Register the hook in JavaScript with `Fletch.registerHook`:

```js
Fletch.registerHook("Clipboard", {
	mounted() {
		this.el.addEventListener("click", () => {
			navigator.clipboard.writeText(this.el.dataset.copy || "");
		});
	},
	updated() {},
	destroyed() {},
});
```

```crest
<button type="button" data-f-hook="Clipboard" data-copy={c.ShareURL}>
	Copy link
</button>
```

- **`data-f-ignore`:** Tell Live's DOM patcher to leave an element's subtree untouched. Pair `data-f-ignore` with a stable `id` so third-party widgets or client-managed DOM survive parent re-renders. `data-f-ignore` only controls DOM patching; it is not a security boundary.
- **Alpine.js with `$fletch`:** Combine lightweight client state with Live actions, `PushEvent`, and entangled signals under strict CSP. See [Alpine.js & Live Interactivity](/docs/web/alpine-and-live) for setup, CSP vs. standard builds, and DOM patch guarantees.

## Client-side Go islands (`live/wasm`)

When an interactive widget needs local Go execution directly in the browser without a server round-trip (for example, heavy canvas rendering, offline calculation, or high-frequency pointer math), `github.com/fletchhq/fletch/live/wasm` supports TinyGo-compiled WebAssembly islands alongside server-driven Live components.

Use standard server-driven Live components and signals for typical application UI, and reserve `live/wasm` islands for isolated browser workloads where keeping logic in Go matters and per-frame latency cannot cross the network.

## Security and session binding

Live checks CSRF tokens and `Origin` headers before upgrading WebSocket connections or accepting SSE+POST frames. Configure allowed origins, CSRF token lookup, and CSP nonces with `live.WithOriginPatterns`, `live.WithCSRFToken`, and `live.WithNonce`.

### Session eviction (`EvictBinding`)

Authenticated Live sessions bind to the user's session via a binding key (`live.WithSessionBinding`). When a user logs out or an administrator revokes a session, call `(*live.Handler).EvictBinding(key)` to terminate every Live connection carrying that key. The browser receives error `W6013` (`session revoked`) and the WebSocket closes with status `1008`.

Inside a Fletch app, `(*fletch.App).EvictLiveBinding(key)` evicts matching connections across every mounted Live handler, and `app.SessionCookie(...)` wires this automatically on logout and revocation. If an incoming frame carries a binding that no longer matches the session (for example, after signing in as a different user), Live rejects it with `W6007`.

### PCI card-name lint (`W0314`)

> [!DIAGNOSTIC: W0314]
> `fletch check` inspects Live templates with diagnostic `W0314` and flags form inputs whose names look like payment card data (such as card number or CVV). Collect payment card fields inside your payment provider's hosted iframe or element so card numbers never touch your Go server, Live state, or wire frames. `data-f-ignore` does not satisfy this check because inputs inside an ignored subtree still belong to your page and forms.

### PHI redaction in `live_state`

Tag sensitive component struct fields with `fletch:"phi"` so diagnostic endpoints (such as `/_fletch/ax/live_state`) and inspection snapshots redact protected health information automatically.

## Transport, shutdown, and deploys

Live selects its transport through `live.WithTransport(...)`:

- `live.TransportAuto` (default): connects over WebSocket first and falls back to SSE+POST automatically when corporate proxies or firewalls block WebSockets. On HTTP/2 and newer connections, it starts directly on SSE+POST.
- `live.TransportWebSocket`: requires WebSocket transport.
- `live.TransportSSE`: forces SSE+POST transport.

During graceful shutdown (including ECS task drains on `SIGTERM`), `(*live.Handler).Shutdown(ctx)` and `fletch.Run` stop accepting new joins, close active Live WebSockets with status `1001` (`StatusGoingAway`), and drain SSE streams so clients reconnect cleanly to healthy instances.

### Checking deploy compatibility with `fletch state plan`

Before rolling out a new build, run `fletch state plan` to compare Live component state schemas against the previous release. Each component is classified into one of three deploy outcomes:

| Classification | Meaning |
| --- | --- |
| `resume` | State schema is compatible; existing client sessions resume in place. |
| `rerender` | Template or non-breaking state layout changed; sessions keep state and perform a fresh render. |
| `remount` | Breaking state change; clients remount the component cleanly on reconnect. |

Inspect registered components and metadata at any time with `fletch ax inspect components --json`.

## Reference

### Handler options (`live.New` and `fletch.MountLive`)

| Option | Purpose |
| --- | --- |
| `WithTransport(m)` | Selects `TransportAuto`, `TransportWebSocket`, or `TransportSSE`. |
| `WithEndpoint(path)` | Sets `data-f-endpoint` for embeddable Live roots. |
| `WithLayout(fn)` | Wraps initial HTTP renders in a custom HTML layout (read head markup via `live.Head(r)`). |
| `WithNonce(fn)` | Supplies the per-request CSP nonce for embedded scripts. |
| `WithSecret` / `WithSessionBinding` | Configures state signing and session binding keys for eviction. |
| `WithOriginPatterns` / `WithCSRFToken` | Controls allowed WebSocket/SSE origins and CSRF validation. |
| `WithSignalNames` | Emits `data-f-signals` on the root element for standalone `$fletch.signal` lookups. |
| `WithEventLimit(n, per)` / `WithEventAuthorizer` | Rate-limits and authorizes incoming Live events. |
| `WithPendingTTL` / `WithGrace` / `WithReplay` | Tunes pending join TTL, detach grace period, and event replay buffer. |
| `WithMailbox` / `WithMaxSessions` / `WithMaxDetached` / `WithMaxHandlers` | Bounds per-session queues and server capacity. |
| `WithRuntimeURL` / `WithObserver` / `WithDevErrors` | Overrides client runtime URL, attaches telemetry observers, or enables verbose dev errors. |

### Wire error codes

Live returns structured error codes over the wire and on `$fletch.call` rejections:

| Code | Meaning |
| --- | --- |
| `W0403` | Event refused |
| `W0429` | Rate limited |
| `W6001` | Session limit reached |
| `W6002` | Mailbox or backlog overflow |
| `W6003` | Component mount failed |
| `W6004` | Unknown, forged, or stale component ref |
| `W6005` | Action or `HandleEvent` failed |
| `W6007` | Auth session binding mismatch |
| `W6008` | Subscription handler failed |
| `W6009` | Recover failed |
| `W6010` | Field validation error |
| `W6011` | Stream closed |
| `W6013` | Session revoked (binding evicted after logout or revocation; closes with WebSocket `1008`) |
| `W6014` | Client pre-connect queue overflow (>32 events) or connection lost while a call was in flight |
