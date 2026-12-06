---
title: "Dev Dashboard & Local HTTPS"
description: "Inspect requests, SQL queries, jobs, events, mail, logs, and Dump output in Fletch's loopback dev dashboard, plus local HTTPS and .test DNS."
seoTitle: "Dev dashboard and local HTTPS · Fletch"
ogTitle: "Dev dashboard and local HTTPS"
ogSubtitle: "Loopback request, database, job, and mail panels plus .test TLS."
ogImageAlt: "Fletch docs card titled \"Dev dashboard and local HTTPS\" covering loopback inspection panels for fletch dev and local .test TLS."
package: "github.com/fletchhq/fletch"
packages:
  - "github.com/fletchhq/fletch/devdash"
  - "github.com/fletchhq/fletch/devtls"
offline: "dev-dashboard"
---

In development mode, Fletch serves an embedded inspection dashboard on a dedicated loopback port alongside pure-Go local HTTPS and `.test` DNS tooling.

## Introduction

Debugging a full-stack application locally usually means juggling terminal logs, a separate SQL client, a local SMTP catcher, and browser network tabs while manually wiring self-signed TLS certificates for cookies and WebSockets. Fletch embeds its dev dashboard directly inside the Go binary with no CDN and no Node runtime, and ships a local CA and reverse proxy for trusted HTTPS on `*.localhost` and `*.test`.

The dashboard runs only in dev mode (`fletch dev`, `./app serve --dev`, or `FLETCH_DEV=1`). It never boots in production and is never mounted on your application's HTTP router.

## Enabling and configuring the dashboard

When you run `fletch dev`, the dashboard starts automatically on `127.0.0.1` at your app's port plus `1000` (for example, `http://localhost:4000` when the app listens on `:3000`). If that port is busy, Fletch moves to the next free loopback port.

Address resolution follows this precedence order:

1. `--dashboard-addr` CLI flag
2. `FLETCH_DASHBOARD_ADDR` environment variable
3. `fletch.WithDevDashboard(fletch.DevDashboard{Addr: ...})` in Go
4. `127.0.0.1:<app-port + 1000>`

Configure slow-query thresholds, custom panels, or disable the dashboard from your app bootstrap with `fletch.WithDevDashboard`.

```go
app := fletch.New(
	fletch.WithDevDashboard(fletch.DevDashboard{
		Addr:      "127.0.0.1:4100",
		SlowQuery: 50 * time.Millisecond,
	}),
)
```

You may turn the dashboard off with `--no-dashboard`, `FLETCH_NO_DASHBOARD=1`, or `fletch.DevDashboard{Disabled: true}`.

| `DevDashboard` field | Default | Purpose |
| --- | --- | --- |
| `Addr` | `127.0.0.1:<port+1000>` | Loopback bind address (`127.0.0.1`, `::1`, or `localhost` only) |
| `Disabled` | `false` | Disable the dashboard server even in dev mode |
| `Panels` | `nil` | Custom `fletch.DevPanel` entries shown after the built-in panels |
| `SlowQuery` | `100ms` | Duration threshold at or above which SQL statements are flagged slow |

## Built-in panels

The dashboard sidebar organizes built-in panels into three groups: App, Data, and Runtime. Any custom panels you register appear last under Panels.

| Group | Panel | Shows and does |
| --- | --- | --- |
| App | Overview | App name, versions, uptime, goroutines, memory, URLs, counts, subsystem providers, and status strip for database, queue, mail, and TLS (`ok`, `warn`, `error`, `off`) |
| App | Routes | Every route and mount with method, name, kind, and handler; searchable, with direct links for parameter-free `GET` routes |
| App | Config | Read-only view of layered config: active environment, loaded files, values with source (`default`, `yaml`, `credentials`, `dotenv`, `env`, `provider`) and env var; secrets render as `[REDACTED]` (requires `fletch.WithConfigReport`) |
| Data | Database | SQLite and Postgres table browser with row counts, columns, indexes, sorting, paging (50 rows default, 200 max), text filtering, SQL runner with history, and one-click pending migrations |
| Data | Storage | All disks registered on `app.StorageManager()` (or `default` for a single `WithStorage`), prefix browsing, metadata, inline image/text preview (up to 64 KiB), signed URL generator, download, upload (up to 20 MiB), and delete |
| Data | Jobs | Queue provider, registered handlers, schedules, queue pause/resume toggles, state tabs (`all`, `pending`, `running`, `dead`, `completed`, `cancelled`), job detail drawer, retry/cancel/delete/purge, and run-schedule-now |
| Data | Events | Live PubSub broker view: provider, capabilities, active subscriptions, last 500 events with payload, metadata, trace, latency, and errors, plus a Publish test event form |
| Data | Mail | Captured dev outbox messages with sandboxed HTML preview (desktop and mobile widths), plain text, headers, raw RFC 5322 source, and attachments |
| Runtime | Requests | Live stream of the last 200 HTTP requests with query params, redacted headers, remote address, request ID, and recovered panic stacks |
| Runtime | Logs | Last 500 `slog` records at any level plus `log.Printf` output, filterable by level and text, without altering your app's stdout/stderr logs |
| Runtime | Dumps | Values sent from application code via `fletch.Dump` and `fletch.DumpCtx`, tagged with file, line, function, and request ID |
| Runtime | Commands | Registered app CLI commands with usage and flags; run one-off commands with live SSE stdout/stderr streaming and exit code (`serve` and `work` are excluded) |

The UI uses a monochrome limestone and graphite palette built with CSS `light-dark()`, Inter and JetBrains Mono typography, tabular numerics, keyboard navigation, and a `system` / `light` / `dark` theme toggle.

## Dumping values from code

Call `fletch.Dump` or `fletch.DumpCtx` anywhere in your code to send structured snapshots straight to the Dumps panel without cluttering stdout logs.

```go
func (m *Module) checkout(c *router.Context, in CheckoutInput) error {
	fletch.DumpCtx(c.Request().Context(), in, cartTotal)
	// ...
	return nil
}
```

Each call records the caller file, line number, function name, Go type, indented JSON (when serializable), and `%+v` text in a 200-entry ring buffer. Passing a request context to `fletch.DumpCtx` attaches the `request_id` so the dump also shows up inside that request's timeline. When no dev dashboard is running, both `Dump` and `DumpCtx` return immediately and do nothing.

## Request timelines, query insights, and exceptions

### Correlated request timelines

Clicking a row in the Requests panel opens the Request Detail drawer backed by `GET /api/requests/{id}`. Every event recorded under that `request_id` appears in chronological order alongside a time-in-handler breakdown bar and a Copy as cURL button:

- SQL queries
- Logs and `DumpCtx` snapshots
- Sent mail
- Queued Quiver jobs
- Outbound HTTP calls
- Cache operations
- Crest page render timings
- RBAC gate decisions

### Query insights and `EXPLAIN` plans

The Queries view reads aggregated telemetry from `GET /api/query-insights`:

- **Slow queries:** Flagged whenever duration meets or exceeds `DevDashboard.SlowQuery` (default `100ms`).
- **Duplicate and N+1 detection:** Queries are grouped by normalized SQL shape (showing duplicate counts such as `14× duplicate`) with formatted SQL and bound arguments.
- **Opt-in `EXPLAIN` plans:** Requesting a query plan hits `POST /api/queries/explain`. The endpoint runs only on the loopback dev server, enforces CSRF and same-origin checks, accepts only a single read-only `SELECT` or `WITH` statement, reuses the recorded arguments inside a rolled-back read-only transaction, and never runs `ANALYZE`.

### Grouped exceptions

Recovered panics and recorded errors are grouped by fingerprint (error type plus top application stack frame) at `GET /api/exceptions`. Each group tracks occurrence count, first-seen and last-seen timestamps, linked request IDs, and stack traces separating application frames from framework and standard-library frames. Clear recorded groups with `POST /api/exceptions/clear`.

## Telemetry watchers

Telemetry watchers incur zero overhead when the dev dashboard is not active. Recorded spans can be queried by kind at `GET /api/spans?kind=`.

Wrap outbound HTTP clients so third-party API calls show up on your request timelines, with credential query parameters redacted automatically.

```go
httpClient := fletch.WrapHTTPClient(&http.Client{
	Timeout: 5 * time.Second,
})
```

You may also wrap an existing `http.RoundTripper` directly with `fletch.ObserveTransport(rt)`.

| Subsystem | API | Notes |
| --- | --- | --- |
| Outbound HTTP | `fletch.ObserveTransport(rt http.RoundTripper) http.RoundTripper`<br>`fletch.WrapHTTPClient(c *http.Client) *http.Client` | Redacts credential query parameters automatically |
| Cache | `fletch.ObserveCache(c cache.Cache) cache.Cache` | Default cache is observed automatically; wrap custom `WithCache` stores |
| Quiver jobs & schedules | `app.JobObserver() quiver.Observer` | Default queue is observed automatically; pass to `quiver.WithObserver` for custom queues (`GET /api/schedule-runs` lists schedule history) |
| RBAC gate decisions | `app.GateObserver() fletch.DecisionObserver` | Wire with `policy.Observe(app.GateObserver())` |
| Crest page renders | `router.WithRenderObserver(fn)` | Wired automatically on typed HTML and page routes (zero allocations) |

## Custom panels

Extend the dashboard with app-specific inspection panels by passing `[]fletch.DevPanel` to `fletch.WithDevDashboard`.

```go
app := fletch.New(
	fletch.WithDevDashboard(fletch.DevDashboard{
		Panels: []fletch.DevPanel{
			{
				ID:    "feature-flags",
				Title: "Feature Flags",
				Data: func(r *http.Request) (any, error) {
					return flags.Snapshot(), nil
				},
				Action: func(r *http.Request) (any, error) {
					return flags.Reload(r.Context())
				},
			},
		},
	}),
)
```

Each panel's `ID` must contain only lowercase letters, digits, and hyphens (starting with a letter). Fletch serves `Data` as JSON at `GET /api/<ID>` (rendering slices of objects as tables and other values as JSON) and routes panel button actions to `POST /api/<ID>/action` behind the dashboard's CSRF and same-origin guards.

## Security model

Because the dashboard can run SQL queries, trigger app commands, and inspect mail, it enforces strict local-only boundaries:

- **Loopback only:** Binding fails if `--dashboard-addr` or `DevDashboard.Addr` points to a non-loopback interface.
- **Strict CSP:** No inline scripts, no `eval`, and no external CDN assets.
- **CSRF and same-origin enforcement:** Every mutating endpoint (`POST` and `DELETE`) validates the dashboard's CSRF token and same-origin headers.
- **Sandboxed mail previews:** Rendered HTML emails load inside sandboxed iframes.
- **Disabled in production:** Outside dev mode, the dashboard server is never started.

## Local HTTPS and `.test` DNS

Fletch includes a pure-Go local certificate authority (`devtls`), DNS responder, and reverse proxy so you can test `Secure` cookies, WebAuthn passkeys, OAuth callbacks, and multi-domain tenant hosts locally over trusted HTTPS.

Start by trusting the local development CA once on your machine.

```sh
fletch tls trust
```

Restart open browsers after trusting the CA so they pick up the new root certificate.

### Mode A: `https://<app>.localhost:<port>`

Pass `--https` to `fletch dev` (or `./app serve --dev --https`, or `FLETCH_HTTPS=1`) to serve your app over HTTPS with no root privileges and no extra proxy process.

```sh
fletch dev --https
```

Fletch mints a leaf certificate covering `<app>.localhost`, `*.<app>.localhost` (for `tenant.<app>.localhost`), `localhost`, `127.0.0.1`, and `::1`. The dashboard remains on plain `http://localhost:<port+1000>`. Passing `--https` outside dev mode returns an error.

### Mode B: `https://<app>.test` on port 443

To run multiple apps side by side on standard ports 80 and 443 under `.test` hostnames, configure local DNS once, run `fletch proxy`, and link each project directory.

```sh
fletch tls trust
sudo fletch dns setup     # once: route *.test to loopback
sudo fletch proxy         # keep running; listens on loopback :80 and :443
fletch dev                # inside each app directory
fletch link               # serves https://shop.test and https://dashboard.shop.test
```

`fletch proxy` terminates TLS for every linked site, redirects HTTP to HTTPS (`308`), proxies WebSockets and SSE streams, and answers DNS queries for `.test` on `127.0.0.1:53535`. Running `fletch link` or `fletch unlink` updates the running proxy immediately without a restart.

On macOS, `fletch dns setup` writes `/etc/resolver/test`, covering every hostname under `.test`. On Linux and Windows, it writes a fenced `# BEGIN FLETCH` / `# END FLETCH` block into the system hosts file; re-run `fletch dns setup` after linking new apps on those platforms. Use `fletch dns teardown` and `fletch tls untrust` to clean up both.

| Feature | Mode A (`--https`) | Mode B (`fletch proxy`) |
| --- | --- | --- |
| App URL | `https://shop.localhost:3000` | `https://shop.test` |
| Root required | No | Once for `dns setup`, and for `fletch proxy` on `:80`/`:443` |
| Extra process | No | `fletch proxy` |
| Multiple apps on `:443` | No | Yes |
| Dashboard URL | `http://localhost:4000` | `https://dashboard.shop.test` |

### Local TLS and proxy command reference

| Command | Purpose |
| --- | --- |
| `fletch tls trust [--dry-run] [--json]` | Create (if needed) and trust the local CA in the OS trust store |
| `fletch tls untrust [--dry-run]` | Remove the local CA from the OS trust store (leaves files on disk) |
| `fletch tls status [--json]` | Inspect CA path, SHA-1 fingerprint, expiry, and trust status |
| `fletch tls cert <host> [host...] [--json]` | Mint or reuse a leaf cert+key PEM file for the given host SANs |
| `fletch dns setup [--tld test] [--port 53535] [--dry-run]` | Configure OS DNS resolution for the local TLD |
| `fletch dns teardown [--tld test] [--dry-run]` | Remove the resolver file or hosts-file block |
| `fletch dns status [--tld test] [--json]` | Show current local DNS resolver state |
| `fletch link [name] [--app-addr ...] [--dash-addr ...] [--tld test]` | Register the current app with `fletch proxy` |
| `fletch unlink [name]` | Remove a linked site |
| `fletch sites [--json]` | List all linked sites and their upstream addresses |
| `fletch proxy [--http-addr ...] [--https-addr ...] [--dns-addr ...] [--tld test]` | Run the loopback HTTPS proxy, HTTP redirector, and DNS responder |

> [!WARNING]
> Your local CA private key lives in `~/.fletch/ca` (or `$FLETCH_TLS_DIR/ca`). Anyone who can read that key can mint certificates trusted by your browser. Never share or commit that directory, and run `fletch tls untrust` if you stop using local HTTPS.

Leaves are minted only for `localhost`, `*.localhost`, `*.test`, and loopback addresses, and TLS advertises HTTP/1.1 only so Live WebSockets never encounter HTTP/2 extended `CONNECT` incompatibilities.
