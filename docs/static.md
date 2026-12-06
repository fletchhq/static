# Static export

`github.com/fletchhq/static` turns a Fletch app into a static site. Every page of a Fletch app is an `http.Handler`, so the exporter renders the app in process, captures each response, and writes the files plus the host's rule files (`_redirects`, `_headers`, `404.html`). The build path is pure Go with `CGO_ENABLED=0` and no Node or npm.

When `github.com/fletchhq/static` is in a Fletch app's `go.mod`, `fletch ax sync` and `fletch docs` discover this guide and `skills/static/SKILL.md` automatically.

## Packages

| Package | Dependencies | Role |
| --- | --- | --- |
| `github.com/fletchhq/static` | stdlib, `golang.org/x/net/html`, `fletch/router`, `fletch/cli`, `fletch/ax` | Planner, renderer, reference crawl, CSP hash pass, checks S001 to S016, `cloudflare` and `plain` targets, preview server, `export` and `preview` commands. |
| `github.com/fletchhq/static/statictest` | the root package | Export inside a test and assert on files, headers, redirects and diagnostics. |

The root package does not import the root `fletch` module. It takes any value with `Handler() http.Handler` and `Router() *router.Router`, which `*fletch.App` has.

## Wiring

```go
func Static(app *fletch.App) *static.Site {
	return static.New(app,
		static.URL("https://example.com"),
		static.Paths("docs.show", docSlugs), // /docs/{slug...}
		static.Redirect("/docs", "/docs/getting-started", http.StatusFound),
		static.Exclude("/admin/*"),
	)
}

// bootstrap/app.go
app.Command(Static(app).Commands()...) // export, preview
```

`./app export` writes `dist/`. Through the global CLI, `fletch build && ./app export` works today.

## Options

| Option | Meaning |
| --- | --- |
| `URL(u)` | Public site URL. Sets the request Host and scheme, so absolute URLs and the sitemap are right. `--url` wins, then `URL`, then `APP_URL`. With none, URLs use `http://localhost` and no sitemap is written. |
| `TrailingSlash(Never \| Always)` | Canonical URL form and file layout. Default `Never`. |
| `Paths(route, fn)` | Parameter sets for a route with path parameters. `route` is a route name or pattern. `fn` is a `PathsFunc`; a plain `func(context.Context) ([]map[string]string, error)` is assignable, because `Params` is an alias of `map[string]string`. |
| `Page(path)` | Export a URL with no route of its own, such as one served by a mount. |
| `Exclude(globs...)` | Leave paths out. A glob ending in `/*` matches everything below it; otherwise `*` stays in one segment. |
| `Redirect(from, to, status)` | A redirect rule. `from` may end in `/*`; a `*` at the end of `to` takes the matched rest. |
| `NotFound(path)` | The page that becomes `404.html`. Default: the probe below. |
| `Base(path)` | Serve under a prefix such as `/repo`. |
| `Assets(dir)` | Asset build dir with `manifest.json`. Default `public/dist`. |
| `Public(dir)` | Directory copied verbatim. Default `public`. |
| `CSPStrict()` | A cross-origin script allowed only by the nonce is an error (S008) instead of being allowlisted. |
| `Checks(fns...)` | Extra checks over the finished export, reported like the built-in ones. |

## What gets exported

1. **Auto-discovered** from `RouteTable()`: `GET` routes with no `{` in the path, `Host == ""` (or the `--host` group), outside `/_fletch/`, `/assets/`, `/healthz` and `/readyz`, and with `Authorize == nil` or `Authorize.Public` (embed `router.Public` in the input). Kind `html` and `http` become pages. Kind `text` and `json` are exported only when the path has a file extension (`/llms.txt`, `/feed.xml`); without one they are skipped with an info S015. Kind `live` is S001. Mounts are never auto-discovered.
2. **Expanded:** each `Paths` result goes through `router.URL` (or the pattern, for an unnamed route). An unknown route, a missing parameter or a failed constraint stops the export with an error that names the route.
3. **Explicit:** `Page` paths are added, then `Exclude` globs subtract.
4. **Crawled:** every exported HTML, CSS and XML body is scanned for same-origin URLs (`href`, `src`, `srcset`, `poster`, CSS `url()` and `@import`, absolute URLs in XML). A URL that is not planned, not in `public/` and not a pipeline asset is fetched through the app. A 200 becomes a file, which covers `/_fletch/alpine/*`; a 3xx becomes a redirect rule; anything else is S005. `#fragment` links are checked against the target page's `id` and `<a name>` values.

Each page is rendered with `GET siteURL+path`, the `Host` from the site URL (or `--host`), `req.TLS` set for `https` URLs so HSTS is captured, `Accept: text/html`, `Accept-Encoding: identity`, and a per-page timeout (`--page-timeout`, default 30s). Up to `GOMAXPROCS` pages render at once. A 2xx becomes a file, a 3xx with `Location` becomes a redirect rule, and anything else is S004 with the first 200 bytes of the body.

The 404 page comes from a request to `/__fletch_static_404__`, which must answer 404. A catch-all route that answers 200 is S004; name the page with `NotFound(path)` instead.

## Output layout

| URL | `Never` (default) | `Always` |
| --- | --- | --- |
| `/` | `index.html` | `index.html` |
| `/pricing` | `pricing.html` | `pricing/index.html` |
| `/docs/web/intro` | `docs/web/intro.html` | `docs/web/intro/index.html` |
| `/llms.txt` | `llms.txt` | `llms.txt` |

Two URLs on one file, including names that differ only in case, or a file where another URL needs a directory, is S011.

The export is written into `<out>.tmp-<random>` through `os.Root` and renamed over `<out>` only when it succeeded, so a failed export leaves the previous one in place. Files are written in sorted order and every rule list is sorted, so two exports of the same build are byte-identical. `--verify` renders everything twice and reports differences as S006.

## Generated and copied files

- **Pipeline assets:** each `manifest.json` entry's file is copied to `assets/<name>`; `.br` and `.gz` siblings are skipped because hosts compress. `/assets/*` gets `Cache-Control: public, max-age=31536000, immutable`. Files the CSS references but the manifest does not list are reached by the crawl.
- **`public/`:** copied verbatim except the asset build dir, hidden files and `.DS_Store`. `public/_redirects` and `public/_headers` are merged after the generated rules (the generated rule wins); a conflicting rule is warning S012.
- **`/sitemap.xml`:** written unless the app or `public/` provides it, and only with a site URL. It lists 200 HTML pages, follows a same-origin `<link rel=canonical>`, skips `noindex` pages (meta robots, `X-Robots-Tag`, or `Describe(ctx, NoIndex())`), and takes `lastmod` from `Describe(ctx, LastMod(t))` or `article:modified_time`. Above 50,000 URLs it becomes a sitemap index with numbered parts.
- **`/robots.txt`:** written unless the app or `public/` provides it: `Allow: /` plus `Sitemap:`. `--noindex` writes `Disallow: /` (replacing `public/robots.txt`) and adds `X-Robots-Tag: noindex` to every path.

## CSP: nonces become hashes

A static file cannot carry a per-request nonce. After rendering, each page goes through a pass that keeps every byte except its edits:

- The page's `Content-Security-Policy` (or `-Report-Only`) is read and its `'nonce-N'` found.
- Every `nonce="N"` attribute is removed.
- An inline `<script>` or `<style>` that carried the nonce adds `'sha256-<base64>'` of its exact text to `script-src` / `style-src`, and to the `-elem` variant and `default-src` where those govern. Data blocks such as `application/ld+json` only lose the nonce.
- An external script that carried the nonce is covered by `'self'` when same-origin. A cross-origin one has its origin added to `script-src`, with info S008; under `CSPStrict()` that is an error and the origin must be listed in `secure.Config`.
- `'nonce-N'` is replaced by the sorted, de-duplicated hashes. `'strict-dynamic'` stays. A directive left empty becomes `'none'`.
- The nonce anywhere else in the body is S013. `on*=` handlers and `style=` attributes under a nonce policy are S007; Alpine's CSP build uses neither.

Delivery is chosen automatically and recorded in the report as `csp`:

| Strategy | When |
| --- | --- |
| `global` | Every page has the same policy. One `/*` rule. The 404 page's sources are merged in, because `404.html` is served at any path. |
| `per-path` | Policies differ and the target's header-rule budget allows one rule per page. `404.html` gets a `<meta>` policy. |
| `meta` | Otherwise, or when the target cannot set headers. Each page gets `<meta http-equiv="Content-Security-Policy">` at the top of `<head>`. `frame-ancestors`, `report-uri`, `report-to` and `sandbox` stay in a header, never `script-src` or `default-src`, because two policies intersect. |

Other headers (HSTS, nosniff, framing, referrer and permissions policy) are collected from the responses. Hop-by-hop headers, `Date`, `Content-Length`, `ETag`, `Set-Cookie`, `Vary`, `Content-Type`, `Accept-Ranges` and per-request IDs are dropped. A header with the same value on every file moves to `/*`; the rest become per-path rules.

## Diagnostics

Each is an `ax.Diagnostic` with `Code`, `Severity`, `Message`, `Hint` and, when the page called `Describe(ctx, Source("file:line"))`, `File` and `Line`. `static.Diagnostic` adds `Route` (name and pattern) and `Path`. Errors fail the export unless named in `--allow`.

| Code | Detects | Severity |
| --- | --- | --- |
| S001 | A route of kind `live`, or `data-f-live` in a page | error |
| S002 | A same-origin `<form method=post>` with a CSRF field (`_csrf`, `csrf_token`, `_token`, `authenticity_token`). A cross-origin action such as Formspree is fine. | error |
| S003 | `Set-Cookie` on a response | error |
| S004 | An unexpected status, a render timeout or panic, or a bad 404 probe | error |
| S005 | A broken link or asset, or a missing `#fragment` | error |
| S006 | Two renders differ (`--verify`) | warning |
| S007 | `on*=` or `style=` under a hashed policy | error |
| S008 | A cross-origin script origin was added to `script-src` (error under `CSPStrict`) | info |
| S009 | `Cache-Control: private` / `no-store`, or `Vary: Cookie` | warning |
| S010 | A root-relative URL in inline script or JSON when `Base` is set | warning |
| S011 | Two URLs on one output file, case-insensitive, or a file where a directory is needed | error |
| S012 | A host rule budget exceeded (error), or a `public/` rule-file conflict (warning) | error / warning |
| S013 | The nonce outside a `nonce` attribute | error |
| S014 | The target cannot express a header or CSP directive | info |
| S015 | `Content-Type` does not match the extension (warning), or a non-HTML route without one was skipped (info) | warning / info |
| S016 | A page that needs auth, or an excluded page, is exported or linked | error |

## Targets

| Target | Writes | Notes |
| --- | --- | --- |
| `cloudflare` (default) | files, `_redirects`, `_headers`, `404.html` | Workers Static Assets and Pages. Redirect sources are written in both slash forms; a splat becomes `:splat`. Budgets: 2,000 static and 100 dynamic redirects, 1,000-character redirect lines, 100 header rules, 2,000-character header lines (S012). `--write-config` creates `wrangler.jsonc` with the `assets` block (`directory`, `not_found_handling: "404-page"`, `html_handling: drop-trailing-slash` or `force-trailing-slash`) and never overwrites one. |
| `plain` | files, `404.html`, `static-manifest.json` | For S3, nginx or Caddy. Redirects and header rules are listed in the manifest; CSP is delivered by `<meta>`. |

## Commands

```
app export [--out dist] [--target cloudflare|plain] [--url URL] [--base /repo] [--host HOST]
           [--drafts] [--noindex] [--verify] [--allow S007,...] [--json] [--dry-run]
           [--page-timeout 30s] [--write-config] [--serve] [--port 4321]
app preview [--target cloudflare|plain] [--port 4321] [--base /repo] [--json] [dir]
```

`export` prints a summary and each diagnostic with its hint, or with `--json` only the `Report` (pages, files with SHA-256, redirects, header rules, CSP strategy, diagnostics, timings). A copy of the report goes to `.fletch/static/last-export.json`, outside the output directory. An export with errors exits 1 and leaves the output directory unchanged.

`preview` serves an export on loopback the way the host does: `_redirects` before files, `_headers` on served files and 404s (not on redirects), `! Name` to detach a header, `html_handling` with 307 canonical redirects, the nearest `404.html`, and the base path. `NO_COLOR` and `--json` give clean output.

## In handlers

`static.Exporting(ctx)` reports an export request, so a handler can skip analytics or session writes. `static.BasePath(ctx)` returns the base path for URLs built inside inline scripts. `static.Drafts(ctx)` reports `--drafts`. `static.Describe(ctx, LastMod(t), NoIndex(), Source("content/x.md:12"), Priority(0.8))` records page facts for the sitemap and diagnostics. All of them do nothing outside an export.

## Testing

```go
func TestSiteExports(t *testing.T) {
	res := statictest.Export(t, newApp(), static.URL("https://example.com")).OK()
	if loc, _, ok := res.Redirect("/old"); !ok || loc != "/new" {
		t.Fatalf("/old -> %q", loc)
	}
	if res.Header("/", "Content-Security-Policy") == "" {
		t.Fatal("no CSP")
	}
}
```

`Get`, `Header` and `Redirect` go through the target's preview, so they show what the host will serve. `Diagnostics(code)` and `HasDiagnostic(code, path)` read the report; `Err` holds an export failure for tests that expect one.

## Limits

- The crawl does not follow `import` statements inside JavaScript. A pipeline bundle that splits into chunks must list them in `manifest.json`, or link them.
- Vercel, Netlify and GitHub Pages targets and hybrid prerendering are later milestones.
