# Static export

`fletch.page/static` turns a Fletch app into a static site. Every page of a Fletch app is an `http.Handler`, so the exporter renders the app in process, captures each response, and writes the files plus the host's rule files (`_redirects`, `_headers`, `404.html`). The build path is pure Go with `CGO_ENABLED=0` and no Node or npm.

When `fletch.page/static` is in a Fletch app's `go.mod`, `fletch ax sync` and `fletch docs` discover this guide and `skills/static/SKILL.md` automatically.

## Packages

| Package | Dependencies | Role |
| --- | --- | --- |
| `fletch.page/static` | stdlib, `golang.org/x/net/html`, `andybalholm/brotli`, `fletch/router`, `fletch/cli`, `fletch/ax` | Planner, renderer, reference crawl, CSP hash pass, checks S001 to S016, all 5 targets (`cloudflare`, `vercel`, `netlify`, `github-pages`, `plain`), five-target preview emulator, `export` and `preview` commands, hybrid `Prerender`, `FromFS`, and `InvalidateOn`. |
| `fletch.page/static/feed` | stdlib | Deterministic RSS 2.0, Atom 1.0, and JSON Feed 1.1 HTTP handlers and pure renderers. |
| `fletch.page/static/search` | stdlib, `golang.org/x/net/html` | Static full-text search: a JSON index built from the exported pages and a small browser client. Reads Pagefind's `data-pagefind-*` attributes. Used by `static.Search`. |
| `fletch.page/static/seo` | the root package | `seo.Preset()`, an SEO check for `static.Checks` (codes SEO001 to SEO007). |
| `fletch.page/static/deploy/cloudflare` | stdlib | Pure-Go direct uploader for Cloudflare Workers Static Assets (zero Node). |
| `fletch.page/static/deploy/netlify` | stdlib | Pure-Go direct uploader for Netlify's SHA-1 file-digest Deploy API (zero Node). |
| `fletch.page/static/og` | `golang.org/x/image` | Pure-Go 1200x630 Open Graph card renderer and an `http.Handler` with a disk cache. Its own module; neither the root nor `content` imports it. |
| `fletch.page/static/statictest` | the root package | Export inside a test and assert on files, headers, redirects and diagnostics. |
| `fletch.page/static/content` | `yuin/goldmark` v1.8.7, `gopkg.in/yaml.v3`, `pelletier/go-toml/v2`, `fletch/crest`, `fletch/router`, `fletch/ax` | Typed Markdown collections: frontmatter, validation, GFM, callouts, code tabs, components, links, hot reload. Its own module; never imports the root package. |
| `fletch.page/static/content/highlight` | `alecthomas/chroma/v2`, `content` | `content.Highlighter` on Chroma, the Crest lexer, and the Fletch light/dark stylesheet. Its own module, so a binary that never highlights carries no Chroma. |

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
| `Checks(fns...)` | Extra checks over the finished export, reported like the built-in ones, such as `seo.Preset()`. |
| `Search(opts...)` | Build a search index of the exported pages into `/_search/`. See [Search](#search). |
| `Backend(url, opts...)` | Split deploy: Live pages become shells that join this backend, `Dynamic` paths and form posts go to it, and the export proves the backend accepts the site (S017 to S027). `--backend` wins, then `url`, then `$FLETCH_BACKEND_URL`. See [Split deploy](#split-deploy). |
| `Rewrite(from, to)` | A status-200 host rewrite, such as an SPA fallback `Rewrite("/docs-app/*", "/docs-app/index.html")`. Needs no `Backend`. `to` must be an exported file (S005); GitHub Pages cannot rewrite (S022). |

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
| S016 | A page that needs auth, or an excluded page, is exported or linked; under `Backend`, a `Dynamic` glob or link that matches no backend route | error |
| S017 | Split deploy: `Backend` with no URL, `LiveShell` naming no Live route, a `Dynamic`/`Proxy` glob or `Rewrite` path not starting with `/` | error |
| S018 | The backend has no `/_fletch/live{path}` for a shell or no `/_fletch/contract` (no `fletch.WithStaticFrontend`), or refuses the site's Origin (contract CORS, the Live handler, its middleware, or the WebSocket upgrade) | error |
| S019 | The CORS preflight of a Live endpoint does not answer 200/204 with `Access-Control-Allow-Origin: <site>`, or lacks `Access-Control-Allow-Credentials: true` under `Credentials()` | error |
| S020 | Count of links and form actions rewritten to the backend origin | info |
| S021 | `Credentials()` with a backend on another site (eTLD+1) and Live not proxied: Lax cookies are not sent | error |
| S022 | The target cannot do it: `Proxy()` or `Rewrite` on GitHub Pages (error); `Proxy()` without `LiveDirect()` on Netlify or Vercel switches to LiveDirect (warning) | error / warning |
| S023 | A Live shell answered 401, 403 or a redirect at export | error |
| S024 | CSP sources a shell or rewritten form needs: added to `connect-src` / `form-action` (info), or missing under `CSPStrict` (error) | info / error |
| S025 | The backend URL is not an absolute http(s) origin, is http under an https site (not loopback), or is the site's own origin without `Proxy()` | error |
| S026 | A path is both `Dynamic` and exported by `Page`/`Paths`, or a `Rewrite` source overlaps `Dynamic` | error |
| S027 | A Live root in the export carries a session id (`data-f-sid`), a CSRF token (`data-f-csrf`), or no endpoint | error |
| S031 | The backend speaks another Live protocol than the shells (contract `proto`, or W6015 on a probe join) | error |
| S032 | The backend runs another build than the export (`--verify-backend`/`verify-backend`); info when either build id is unknown | warning (error with `--require-build-match`) |
| S033 | The backend serves another template (fingerprint) than a shell was built from, or no such Live page; with `--site-check`, the deployed site serves another export's `static.json` | error |
| S034 | The Live probe failed: WebSocket fails but SSE works (warning), SSE fails but WebSocket works (warning), every transport fails (error) | warning / error |
| S035 | `--site-check` on a proxied topology: `<site>/_fletch/contract` is not the backend's contract | error |
| S036 | The backend is unreachable, or `/readyz` does not answer 200 | error |

## Targets

| Target | Writes | Notes |
| --- | --- | --- |
| `cloudflare` (default) | files, `_redirects`, `_headers`, `404.html` | Workers Static Assets and Pages. Redirect sources are written in both slash forms; a splat becomes `:splat`. Budgets: 2,000 static and 100 dynamic redirects, 1,000-character redirect lines, 100 header rules, 2,000-character header lines (S012). `--write-config` creates `wrangler.jsonc` with the `assets` block (`directory`, `not_found_handling: "404-page"`, `html_handling: drop-trailing-slash` or `force-trailing-slash`) and never overwrites one. |
| `vercel` | default: `.vercel/output/static/`, `.vercel/output/config.json`; with `--vercel-json`: files and `vercel.json` | Build Output API v3 needs no framework detection: `vercel deploy --prebuilt`. `config.json` holds `version: 3`, `routes` (redirects with `status` and `Location`, header rules with `continue: true`, `{ "handle": "filesystem" }`, and a last `/(.*)` route to `/404.html` with status 404) and `overrides` that map flat `x.html` files to `x`. A splat becomes `$1`. With `TrailingSlash(Always)` each page gets a 308 route to its slash form. `--vercel-json` writes `cleanUrls`, `trailingSlash`, `redirects` and `headers` for projects Vercel builds from Git. Budget: 2,048 routes per deployment, redirects and header rules together (S012). |
| `netlify` | files, `_redirects`, `_headers`, `404.html` | The flat layout works with Pretty URLs. Redirects use the Cloudflare syntax (`:splat`, a status on every line). Netlify documents no rule-count limit, so S012 covers only `public/_redirects` and `public/_headers` conflicts. A rule does not apply where a file answers the URL; the preview models that. `--write-config` creates a `netlify.toml` with `[build] publish` and never overwrites one. |
| `github-pages` (alias `gh-pages`) | files, `.nojekyll`, `404.html`, `CNAME`, redirect stubs | No rule files and no headers. Each redirect becomes an HTML stub (`<meta http-equiv="refresh">`, `<link rel="canonical">`, `<meta name="robots" content="noindex">`) at both `x.html` and `x/index.html`; a splat or placeholder, or a redirect from a non-HTML file, is an error (S012). Every page policy goes into `<meta>`, and S014 lists the headers the host cannot send, such as `Strict-Transport-Security` and `frame-ancestors`. `CNAME` comes from `--cname`, or the `--url` host unless it is a `github.io`, `localhost` or loopback address; a `public/CNAME` wins. `--base /repo` rewrites URLs for a project page, stubs and sitemap included. `--write-workflow` creates `.github/workflows/pages.yml` (checkout, setup-go, `go run . export --target github-pages`, `upload-pages-artifact`, `deploy-pages`; no Node) and never overwrites one. |
| `plain` | files, `404.html`, `static-manifest.json` | For S3, nginx or Caddy. Redirects and header rules are listed in the manifest; CSP is delivered by `<meta>`. |

## Commands

```
app export [--out dist] [--target cloudflare|vercel|netlify|github-pages|plain] [--url URL] [--base /repo] [--host HOST]
           [--drafts] [--noindex] [--verify] [--allow S007,...] [--json] [--dry-run]
           [--page-timeout 30s] [--write-config] [--vercel-json] [--cname DOMAIN]
           [--write-workflow] [--pagefind] [--serve] [--port 4321]
           [--backend URL|auto] [--verify-backend] [--require-build-match] [--cross-site]
app preview [--target cloudflare|vercel|netlify|github-pages|plain] [--port 4321] [--base /repo]
            [--backend URL|auto] [--cross-site] [--json] [dir]
app verify-backend [--dir dist] [--site URL] [--backend URL] [--require-build-match] [--site-check]
                   [--timeout 10s] [--json]
app topology [--target ...] [--url URL] [--backend URL] [--json]
```

`export` prints a summary and each diagnostic with its hint, or with `--json` only the `Report` (pages, files with SHA-256, redirects, header rules, CSP strategy, diagnostics, timings). A copy of the report goes to `.fletch/static/last-export.json`, outside the output directory. An export with errors exits 1 and leaves the output directory unchanged.

`preview` serves an export on loopback the way the host does, per target:

- **cloudflare:** `_redirects` before files, `_headers` on served files and 404s (not on redirects), `! Name` to detach a header, `html_handling` with 307 canonical redirects, the nearest `404.html`, and the base path.
- **vercel:** `.vercel/output/config.json` routes in order, `continue` routes adding headers, files moved by `overrides` answering only at their new path, and the route after `filesystem` serving `404.html` with status 404; or, with a `vercel.json`, redirects, `cleanUrls` and `trailingSlash` with 308s, and header sources.
- **netlify:** `_redirects` (a rule yields to an existing file unless it ends in `!`; status 200 rewrites), `_headers`, Pretty URLs with 301s, and the nearest `404.html`.
- **github-pages:** files only: `/x` and `/x.html` serve `x.html`, `/x` moves to `/x/` for a directory, `/x/` does not reach `x.html`, `_` paths are served, no headers, redirect stubs as pages, the base path, and only the root `404.html`.
- **plain:** files and `404.html`; rule files are ordinary files.

The emulators are written from each host's documentation. They are not a replacement for the one real smoke deploy per host. `NO_COLOR` and `--json` give clean output.

`--pagefind` (`ExportOptions.Pagefind`) runs the `pagefind` binary over the written site before it replaces the previous export, so `/pagefind/` sits next to the built-in index. It is never run otherwise, and the export fails at once if `pagefind` is not on `PATH`.

## Search

`static.Search(opts...)` indexes every exported 200 HTML page that is not noindex and writes:

- `/_search/index.json`: one file while it stays under 1 MiB (`search.ShardSize(n)` changes the limit). Above it, `index.json` keeps the page list, terms move to `t-<hex code point of the first letter>.json`, and page text to `x-<n>.json` chunks, loaded on demand.
- `/_search/client.js`: about 6 KB of plain JavaScript with no `eval`, inline handlers or inline styles, so it runs under a hashed CSP with `'self'` in `script-src` and `connect-src`.

`search.Include("/", "/docs/*")` and `search.Exclude(...)` take the same globs as `static.Exclude`. Indexing follows Pagefind's attributes, so existing markup needs no change:

| Attribute | Effect |
| --- | --- |
| `data-pagefind-body` | Index only inside these elements. Once any page has one, pages without it are left out. |
| `data-pagefind-ignore` | Leave the element out of the index; `="all"` also skips its metadata and title. `nav`, `footer`, `form`, `script`, `style`, `noscript`, `template`, `svg` and `iframe` are skipped by default. |
| `data-pagefind-meta` | `key` (element text), `key[attr]` (attribute) and a last `key:value` (runs to the end). `title` defaults to the first `h1`, then `<title>`; `image` and `image_alt` to the first `img` after the `h1`. |
| `data-pagefind-default-meta` | The same syntax, used only where nothing else set the key. |
| `data-pagefind-index-attrs` | Index the named attributes of the element, such as `alt`. |

Ranking is BM25 (k1 1.2, b 0.75) where every query word must match, as a word or as a prefix of at least two letters at half weight. Title words count five more times and heading words once more. Results carry an excerpt of 30 words around the best match, HTML-escaped, with matches in `<mark>`. `search.Build(pages).Search(q, n)` runs the same ranking in Go, and a headless-Chrome test keeps the two in step.

Load the client and mark up a search box; it is wired up on load:

```html
<script src="/_search/client.js" defer></script>
<div data-fletch-search data-limit="8" data-empty="Nothing found">
  <input type="search" aria-label="Search the docs">
  <ol data-fletch-search-results hidden></ol>
</div>
```

Each result is `<li class="fletch-search-result"><a>title</a><p class="fletch-search-excerpt">…</p></li>`, and the box fires a `fletch-search` event with the query and results. For a custom UI, call `fletchSearch.search(query, limit)`, which resolves to `{url, title, meta, score, excerpt, parts}`.

## OG cards

`fletch.page/static/og` draws 1200x630 PNG cards from a node tree: `Box` (solid or `LinearGradient` fill, border, radius, padding, fixed size), `Row` and `Column` (gap, `Align`, `Justify`, `Spacer`), `Layer` (stacked), `Text` (TTF/OTF from `og.ParseFont(bytes)`, kerning, `Balance`, `MaxLines` with an ellipsis, `MinSize` fitting), `Grid`, `Badge` and `FitTitle`. Shaping is kerning only, which suits Latin text.

`og.Handler(fn)` serves `fn`'s card as `image/png` with an ETag and caches the PNG in `.fletch/cache/static/og/` by a hash of the card's content (`og.CacheDir` changes it). A static export names files after URLs, so give card routes a `.png` path:

```go
r.Handle("GET", "/og/{slug...}", og.Handler(func(r *http.Request) (og.Node, error) {
	slug, ok := strings.CutSuffix(r.PathValue("slug"), ".png")
	doc, found := docs.Get(slug)
	if !ok || !found {
		return nil, og.ErrNotFound
	}
	return docCard(doc), nil
}))

static.Paths("/og/{slug...}", func(ctx context.Context) ([]static.Params, error) {
	ps, err := docs.Params("slug")(ctx)
	for _, p := range ps {
		p["slug"] += ".png"
	}
	return ps, err
})
```

## SEO checks

`static.Checks(seo.Preset())` checks every exported 200 HTML page that is not noindex (by `<meta name="robots">` or an `X-Robots-Tag` rule, so `--noindex` exports pass). Each finding is an error. `seo.ImageSize(w, h)` and `seo.MaxImageBytes(n)` change the image limits.

| Code | Detects |
| --- | --- |
| SEO001 | A missing or empty `<title>`, `<meta name="description">`, `<link rel="canonical">`, `og:title`, `og:description`, `og:image` or `twitter:card` |
| SEO002 | A `<title>` used by another page |
| SEO003 | A description used by another page |
| SEO004 | A canonical URL that is not the page's own absolute URL |
| SEO005 | A same-origin `og:image` that is not in the export, does not decode, is not 1200x630, or is 300,000 bytes or more |
| SEO006 | A page missing from the sitemap (a sitemap index is followed), or no `sitemap.xml` |
| SEO007 | A `<script type="application/ld+json">` that is not valid JSON |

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

## Content collections

`content.Collection[T]` loads a directory of Markdown files into typed entries. Frontmatter decodes into `T`; the body compiles once, at load, into pre-rendered HTML plus component calls, so `Entry.Body()` only copies bytes and runs components.

```go
//go:embed content
var contentFS embed.FS

type DocMeta struct {
	content.Base `yaml:",inline"`
	Badge        string `yaml:"badge" validate:"omitempty,oneof=crest live nock quiver pubsub ax"`
}

docs, err := content.New[DocMeta]("docs", content.Auto(contentFS, "content/docs"),
	content.WithHighlighter(highlight.New()),
	content.WithLinkResolver(func(from, rel string) (string, error) {
		id, frag, _ := content.LinkTarget(from, rel)
		if frag != "" {
			frag = "#" + frag
		}
		return "/docs/" + id + frag, nil
	}),
	content.WithCacheDir(".fletch/cache/static"),
	content.GitDates(),
)

site := static.New(app, static.Paths("docs.show", docs.Params("slug")))
```

| API | Meaning |
| --- | --- |
| `Embed(fsys, dir)`, `Dir(dir)`, `Auto(fsys, dir)` | Sources. `Auto` reads the disk when `FLETCH_DEV=1` and `dir` exists, else the embed. |
| `Entry[T]` | `ID` (path without extension), `Slug`, `File`, `Meta`, `Raw`, `Headings`, `Words`, `Updated`, `Body()`, `TOC(min, max)`, `ReadingTime(wpm)`, `Text()`. |
| `Get`, `All`, `Where`, `Taxonomy(field)` | `All` sorts by `Weight`, then `Date` newest first, then `ID`. `Taxonomy` groups by a string or `[]string` field. |
| `Params(key)` | One `{key: Slug}` per entry; assignable to `static.PathsFunc`. |
| `Redirects()` | The `aliases` of each entry, for `static.Redirect`. |
| `Paginate(es, per)` | `PageOf` with `Number`, `Total`, `Items`, `Prev`, `Next`. |
| `LastError()` | The last failed reload; nil after a good one. |

Options: `Check(fn)` runs after every load and reload and fails it like a bad file. `GitDates()` runs one `git log --name-only --format=%cs` over the directory; without git, dates stay zero. `IncludeDrafts(on)` (default on when `FLETCH_DEV=1`). `WithHighlighter(h)`. `WithClasses(map[content.Element]string)` uses the element names of `sight/richtext` (`h1`, `p`, `a`, `pre>code`, `ul.task`, ...); output is classless without it. `WithLinkResolver(fn)`. `Components(...)`. `Untrusted()` renders raw HTML as an omitted-HTML comment. `WithCacheDir(dir)` caches highlighted code per file hash and renderer config.

`content.Base` holds `title` (required), `description`, `date`, `updated`, `draft`, `slug`, `tags`, `weight` and `aliases`. Embed it with `yaml:",inline"`, or use your own fields.

### Frontmatter and validation

`---` is YAML (`yaml.v3`, unknown keys rejected) and `+++` is TOML (`go-toml/v2`, unknown keys rejected). `validate:` tags use the rules of `router.ValidateStruct` (`required`, `omitempty`, `min`, `max`, `oneof`), and a `Validate() error` method on `T` runs after them. A load collects every problem in every file and returns a `*content.LoadError` whose `Diagnostics` point at the value:

```
content/docs/ecosystem/sight.md:8:8: STATIC_FRONTMATTER badge: "v0.3.0" must be one of crest, live, nock, quiver, pubsub, ax
```

| Code | Detects |
| --- | --- |
| `STATIC_FRONTMATTER` | Syntax, an unknown key, a wrong type, a failed rule or `Validate`, an unclosed block |
| `STATIC_LINK` | A relative `.md` link to an entry that is not loaded (a missing file or an unpublished draft), or a resolver error |
| `STATIC_COMPONENT` | An unknown component or attribute, a failed rule, a non-string value, an unclosed or stray tag, a component not at the start of a line |
| `STATIC_COLLECTION` | A duplicate ID or slug, or a failed `Check` |
| `STATIC_MARKDOWN` | A file that cannot be read or rendered |

### Markdown

goldmark v1.8.7 with GFM tables (alignment as `align=`, never `style=`, so hashed CSP holds), strikethrough, task lists, linkify, footnotes and definition lists. The typographer is off.

- **Heading IDs** follow `github-slugger` (Astro), with `-1`, `-2` for repeats. `TestHeadingIDParity` checks all 616 headings of the 37 fletch.page docs against Astro's build.
- **Callouts:** `> [!TIP]`, `[!NOTE]`, `[!WARNING]`, `[!DIAGNOSTIC]` and `[!KIND: Custom label]` render as `<aside class="callout callout-<kind>"><div class="callout-label">Label</div>`, the markup of fletch.page's `callouts.mjs`.
- **Code tabs:** consecutive fenced blocks with `tab="Go"` in the info string render inside `<div class="code-tabs" data-tabs="Go|Crest">`, as `code-tabs.mjs` does.
- **Code blocks** render as `<pre data-language="go"><code class="language-go">`.
- **Links:** `[x](../data/nock.md#schema)` resolves through `WithLinkResolver`. `LinkTarget(from, rel)` gives the target ID and fragment.

### Components in Markdown

A tag that starts a line with a capital letter is a component. Attributes are quoted strings only. Children are Markdown, compiled and passed as a `crest.Component`. Lowercase HTML stays raw HTML. Tags inside fenced code are text.

```markdown
<Callout kind="warning" title="Heads up">
Migrations run **inside** a transaction on Postgres.
</Callout>

<YouTube id="dQw4w9WgXcQ" />
```

```go
type CalloutProps struct {
	Kind  string `attr:"kind" validate:"oneof=tip note warning"`
	Title string `attr:"title"`
}

content.Components(
	content.Component("Callout", func(p CalloutProps, children crest.Component) crest.Component {
		return components.Callout{Kind: p.Kind, Title: p.Title, Body: children}
	}),
)
```

### Hot reload

With `Dir`, or `Auto` in dev, `Get` and `All` stat the directory at most every 250 ms. Changed files are recompiled, unchanged ones reused, and the new snapshot is swapped in atomically, so a request never sees a half-loaded collection. A bad edit keeps the last good snapshot and sets `LastError()`; the same bad files are not recompiled until they change again. `fletch dev` sends `reload` for edits under `content/` without a Go rebuild.

### Highlighting

`highlight.New()` lexes with Chroma and writes one class per palette role: `hl-comment`, `hl-keyword`, `hl-tag`, `hl-attr`, `hl-string`, `hl-func`, `hl-type`, `hl-punct`. Plain text and whitespace get no span. `highlight.CSS(highlight.Fletch)` writes the stylesheet from the nine roles of fletch.page's `shiki-themes.mjs` as `light-dark()` pairs, with `:root[data-theme="light"|"dark"]` forcing a scheme; serve it as a pipeline asset.

The Crest lexer (alias `crest`, `*.crest`) follows `crest/ast`: `{expr}`, `{if}`/`{else if}`/`{else}`/`{/if}`, `{for ... key ...}`/`{/for}`, `{type T}`, `{receiver r}`, `<f:...>` built-ins, `<slot:...>`, Go components such as `<layouts.App>`, directive attributes (`class:`, `bind:`, `on:`), Alpine attributes (`:class`, `@click`), `{...spread}`, `name?={expr}`, and raw `<script>`/`<style>` bodies lexed as JavaScript and CSS.

### Measured cost (M2, recorded, not gated)

Apple M5 Pro, Go 1.27.4, Chroma v2.27.0, `CGO_ENABLED=0`, the 37 fletch.page docs at `752e312` (424 fenced blocks):

| Measure | Value |
| --- | --- |
| Binary size, program loading and rendering a collection | 9,363,682 B without `highlight`, 13,292,786 B with it: **+3.75 MiB** |
| Same, `-ldflags="-s -w"` | 6,340,354 B and 9,824,642 B: **+3.32 MiB** |
| Highlight time per block (`BenchmarkHighlightCorpus`, `-cpu 1`, 3 runs) | median **118 to 127 µs**, p95 498 to 531 µs |
| Load of all 37 docs (cold, no cache) | 18 to 19 ms without a highlighter, 91 to 94 ms with one |

Reproduce the per-block numbers with `cd content/highlight && go test -run '^$' -bench HighlightCorpus -benchtime 10x -count 3 -cpu 1`.

## Hybrid prerendering

When an application mixes dynamic routes with high-traffic public pages, `static.Prerender` caches prerendered snapshots directly inside the running Fletch server while keeping dynamic behavior untouched.

```go
pre := static.Prerender(app,
	static.Routes("/", "/pricing", "/blog/*"),
	static.Paths("blog.show", blog.Params("slug")),
	static.Warm(static.AtBoot),        // AtBoot (default) | Lazy
	static.Revalidate(10*time.Minute), // optional stale-while-revalidate; 0 = until Invalidate
)
app.Use(pre.Middleware())
app.OnStart(pre.Warm)

// On publish:
pre.Invalidate("/blog/new-post", "/blog")

// Or rebuild all prerendered snapshots:
pre.Refresh(ctx)
```

- **Conditional requests and compression**: Prerendered responses serve strong `ETag` headers with `304 Not Modified` handling and precomputed `br`/`gzip` payloads with `Vary: Accept-Encoding`.
- **Hashed CSP replacement**: Inside `secure.New`, `Prerender` replaces the per-request nonce CSP header with the snapshot's hashed CSP so cached HTML stays valid across requests.
- **Request bypasses**: Requests carrying an `Authorization` header or session cookies bypass the cache automatically. Customize bypass rules with `SkipCookies` and `SkipRequest`.
- **Response guards**: Responses with `Set-Cookie`, `Cache-Control: private`, `Cache-Control: no-store`, or `Vary: Cookie` are never stored in the prerender cache.
- **Stale-while-revalidate**: `static.Revalidate(d)` refreshes stale entries in the background using single-flight deduplication and reports refresh errors through `WithErrorReporter`. A duration of `0` holds snapshots until `Invalidate` or `Refresh`.
- **Multi-node invalidation**: Call `static.InvalidateOn(ctx, sub, pre)` to fan out invalidations across nodes (`sub` is structurally compatible with `fletch/pubsub`).
- **Embedded `plain` exports (`FromFS`)**: Embed a `plain` export (`//go:embed all:dist`) and serve it with `static.FromFS(sub)` for clean URLs, redirects, headers, `404.html`, strong `ETag`/`304`, and `br`/`gzip`.

### Tenant cache keys

By default, `/pricing` has one snapshot across **all** hosts. If the page differs by site, add `static.WithHostKey()` to `static.Prerender`. For multiple public editions per site, use `static.WithCacheKeyFunc` instead:

```go
pre := static.Prerender(app, static.Routes("/pricing"),
    static.WithCacheKeyFunc(func(r *http.Request) string {
        switch r.Header.Get("Accept-Language") {
        case "en", "fr":
            return r.Header.Get("Accept-Language")
        default:
            return "" // serve live
        }
    }),
)
```

Validate the tenant **before every lookup**, including hits. Apply trusted proxy handling first. The cache uses `router.NormalizeHost(r.Host)` (lowercase, no port or trailing dot), never raw `X-Forwarded-Host`. A valid hostname does not prove ownership. Allow only known public hosts and variants. Keep signed-in, preview and tokenized pages live. Never use the render's loopback address as authorization.

The key always includes host and path. The custom function adds an opaque variant of 1 to 256 bytes. Invalid hosts and empty or oversized variants bypass the cache. A nil function or a second key option panics. During rendering, read `edition, ok := static.CacheKey(r.Context())` and use `r.Host` for the tenant. The synthetic GET uses the configured scheme and normalized host, without the visitor's headers or context. `ok` is false on live requests and without a custom key. Custom snapshots send `Cache-Control: private, no-store` downstream. Both modes reject `Vary` fields other than `Accept-Encoding`.

`Warm` validates shared settings and enumerates `Paths`. Hosts aren't enumerable, so even `AtBoot` defers rendering and safety checks until a cacheable request. Use `WithErrorReporter` for render failures. `Routes` filters the matching host's plan. Use `Page` for a public path served by a mount. Each prerenderer admits up to 4,096 keyed entries, including pending fills and live markers. New keys go live at capacity until invalidation frees space.

- `pre.InvalidateHost("shop.test", "/pricing")` drops all editions of that path on one normalized host.
- `pre.InvalidateKey("fr")` drops the exact custom variant across hosts. Both methods accept optional paths. Omit paths for the entire scope. Invalid scopes or incompatible modes return an error without eviction.
- `pre.Invalidate("/pricing")` and `InvalidateOn` apply across hosts and variants. Only path-wide invalidation can add newly published parameterized paths. `Refresh(ctx)` replaces the plan and flushes entries only on success.

Before reassigning a domain, stop serving the old tenant and invalidate its host on every node, or include the ownership generation in the variant.

## Feeds

`fletch.page/static/feed` generates RSS 2.0, Atom 1.0, and JSON Feed 1.1 documents with deterministic output and no internal clock reads.

Write a `feed.Builder` (`func(ctx context.Context) (feed.Feed, error)`) using `Feed`, `Item`, and `Author`, then register the format handlers (`feed.RSS`, `feed.Atom`, `feed.JSON`). Routes with feed extensions (`/blog/feed.xml`, `/blog/atom.xml`, `/blog/feed.json`) are auto-discovered during static export. Call `feed.RenderRSS`, `feed.RenderAtom`, and `feed.RenderJSON` to render outside HTTP handlers.

## Direct deployers

Both direct deployers are pure Go, stdlib-only, and require zero Node tooling or host CLIs. Each exposes `Deploy(ctx, dir, Options)` and `DeployFS(ctx, fsys, Options)` returning `(*Result, error)`.

- **`fletch.page/static/deploy/cloudflare`**: Uploads an exported directory to the Cloudflare Workers Static Assets direct-upload API (`CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_API_TOKEN`), returning `Result{ID, URL, FilesUploaded, FilesSkipped}`. Pages Direct Upload is not supported because it requires BLAKE3 hashing.
- **`fletch.page/static/deploy/netlify`**: Uploads via Netlify's SHA-1 file-digest Deploy API (`NETLIFY_SITE_ID`, `NETLIFY_AUTH_TOKEN`), skipping files already stored on Netlify and returning `Result{ID, URL, DeployURL, FilesUploaded, FilesSkipped}`.

## Split deploy

You can ship Crest Live pages inside a static site by pairing your static export with a running Fletch backend. At export time, Fletch renders each Live page as a **shell**: an HTML snapshot with no session ID, CSRF token, or cookies. Once the browser loads the page, that shell connects to your backend's Live endpoint and takes over.

To keep both sides in sync, Fletch checks the contract at every stage. During export, it proves in process that your backend accepts the static site. Before and after you ship, `verify-backend` checks the same contract over the network against your deployed server. At runtime, each shell checks its protocol version and template fingerprint so a skewed backend never patches the wrong DOM.

### Topologies

Choose how browsers talk to your backend based on your static host and whether you need cookies:

| Topology | Set with | The shell joins | Dynamic links and form posts |
| --- | --- | --- | --- |
| `separate` (default) | `Backend(url)` | `https://app.example.com/_fletch/live/<path>` | rewritten to absolute backend URLs |
| `proxy` | `Backend(url, Proxy())` | `/_fletch/live/<path>`, proxied by the host | stay relative; the host proxies them |
| `mixed` | `Backend(url, Proxy(), LiveDirect())`, or `Proxy()` on Netlify/Vercel | the backend origin, as `separate` | proxied, as `proxy` |

When you enable `Credentials()`, cookies only reach the backend if both origins share a site (such as `example.com` and `app.example.com`) or if requests pass through `Proxy()`. Pointing `Credentials()` at a backend on another site without proxying Live reports `S021`.

### The static side

Pass `static.Backend` to `static.New` to set the backend URL, declare backend-owned paths, and choose how each Live shell renders:

```go
site := static.New(app,
    static.URL("https://example.com"),
    static.Backend("https://app.example.com",
        static.Dynamic("/app/*"),                    // backend-owned: not exported, links go to the backend
        static.Credentials(),                        // send cookies with Live and backend calls
        static.LiveShell("dashboard", static.Empty), // no Mount at export for this page
    ),
)
```

```go
func Backend(url string, opts ...BackendOption) Option
func Proxy(prefixes ...string) BackendOption        // proxy prefixes (default: the Dynamic globs) + /_fletch/contract + /_fletch/live/* (unless LiveDirect)
func LiveDirect() BackendOption
func Dynamic(globs ...string) BackendOption
func Credentials() BackendOption
func LiveShell(route string, mode ShellMode) BackendOption // route: name or path; mode: static.Render (default) or static.Empty
func Rewrite(from, to string) Option
```

You can also set `ExportOptions.Backend` (`--backend`) to override the URL and turn split mode on even without `static.Backend` in your code. If neither is set, `$FLETCH_BACKEND_URL` acts as the final fallback. In route globs, a trailing `/*` matches everything beneath that path, while any other `*` stays within a single segment.

### The backend side

Configure your Fletch server with `fletch.WithStaticFrontend` so it knows which static origins to allow and which cross-origin forms to accept:

```go
fletch.New(
    fletch.WithStaticFrontend(fletch.StaticFrontend{
        Origins:     []string{"https://example.com"}, // plus $FLETCH_STATIC_ORIGINS, comma-separated
        Credentials: true,
        Forms:       []string{"/contact"},          // POSTs the site sends cross-origin
    }),
    fletch.WithRoutes(routes), // MountLive pages must be registered through WithRoutes
)
```

`WithStaticFrontend` registers `GET` and `POST /_fletch/live{path}` for every `MountLive` page, serves `/_fletch/contract`, and answers CORS requests for `Origins` on both. It also tells `fletch.CSRF` to accept an allowed `Origin` header instead of a token on Live endpoints and any path listed in `Forms`.

Because `auth.CSRF` sets a cookie on every `GET` request, static exports report it as `S003`. Wrap the middleware so export renders skip it while probes still run through it to prove your form posts:

```go
func exportSafe(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        protected := mw(next)
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            if info, ok := router.ExportFrom(r.Context()); ok && !info.Probe && r.Method == http.MethodGet {
                next.ServeHTTP(w, r)
                return
            }
            protected.ServeHTTP(w, r)
        })
    }
}
```

### What the export does

When split mode is on, an export runs through these steps:

1. Every request carries `router.ExportInfo{SiteOrigin, LiveBase, Credentials, ShellEmpty}` so Live pages render as shells with `data-f-sid=""`, `data-f-endpoint`, `data-f-fp`, `data-f-proto`, `data-f-build`, `data-f-cred="include"` when `Credentials()` is enabled, and `Cache-Control: public, max-age=0, must-revalidate`.
2. Links to `Dynamic` paths are not crawled. Under `separate` (or whenever a path is not proxied), Fletch rewrites `href` and form `action` values pointing to `Dynamic` paths or backend `POST` routes to the backend origin (`S020`), and removes CSRF fields (`_csrf`, `csrf_token`, `_token`, `authenticity_token`) from those forms.
3. Page CSP policies receive `connect-src` for Live (`https://app… wss://app…`, or `'self' wss://<site>` under `proxy`, created from `default-src` when `connect-src` is absent) and `form-action` entries for rewritten forms whenever the page already defines a `form-action` directive (`S024`).
4. Before writing any files, Fletch proves each piece in process through your app's handler with `Host` set to the backend and `Origin` set to the static site:

| Proof | Code |
| --- | --- |
| Backend URL is usable | `S025` |
| `/_fletch/live{path}` route exists for each shell | `S018` |
| `GET /_fletch/contract` answers `200` with `Access-Control-Allow-Origin: <site>`, the shells' protocol, and fingerprints | `S018`, `S031` |
| SSE probe join (`{"t":"join","probe":true,"v":<proto>}`) answers a `probe` frame; a `403` is re-run as a router probe to tell the Live handler apart from middleware | `S018`, `S031` |
| CORS preflight of each endpoint (skipped under `proxy`) | `S019` |
| WebSocket probe over an in-memory listener | `S018`, `S031` |
| Each `Dynamic` glob and each link to a `Dynamic` path matches a backend route | `S016` |
| Each rewritten form's `POST` passes the route's middleware without a token (router probe: `X-Fletch-Probe: reached`) | `S002` |
| `Credentials()` and the backend are on the same site | `S021` |
| The target can proxy and rewrite | `S022` |
| Shells carry no sid, CSRF token, or cookie | `S027`, `S003` |

5. Finally, the export writes `/_fletch/static.json`:

```json
{
  "version": 1,
  "site": "https://example.com",
  "backend": "https://app.example.com",
  "topology": "separate",
  "credentials": true,
  "proto": 2,
  "build": "9f1c2ab",
  "live": [{"name": "counter", "path": "/counter", "page": "/counter",
            "endpoint": "https://app.example.com/_fletch/live/counter", "fp": "071920ed398d5cea", "mode": "render"}],
  "dynamic": ["/app/*"],
  "proxy": []
}
```

The `Report` struct and `.fletch/static/last-export.json` include the same object under `split`.

### Host output

Each target writes the proxy and rewrite configuration its static host expects:

| Target | Proxy | Live through the proxy | `Rewrite` |
| --- | --- | --- | --- |
| `cloudflare` | `fletch-proxy.js` (a Worker that `fetch`es proxied paths from the backend and serves the rest with `env.ASSETS`) and `.assetsignore`; the export prints the `wrangler.jsonc` block (`main`, `assets.binding: "ASSETS"`, `run_worker_first` with the proxied globs) and `--write-config` writes it | yes: the Worker passes the WebSocket upgrade | `_redirects` line with status `200` |
| `netlify` | `_redirects` lines `/app/* https://app.example.com/app/:splat 200`, placed before the other rules | no: falls back to `LiveDirect` (`S022` warning) | `_redirects` `200` |
| `vercel` | Build Output routes `{"src": "^/app/(.*)$", "dest": "https://app.example.com/app/$1"}` before `filesystem`; `rewrites` in `--vercel-json` | no: falls back to `LiveDirect` (`S022` warning) | routes after `filesystem` |
| `github-pages` | no (`S022`) | no | no (`S022`) |
| `plain` | `proxy.nginx.conf` and `proxy.caddy` snippets (WebSocket `Upgrade` headers and unbuffered responses on `/_fletch/live/`); `static-manifest.json` gains `split` and `rewrites` | yes | `try_files` in both snippets |

Fletch assumes Netlify and Vercel proxy rules do not forward WebSocket upgrades, so using `Proxy()` on either target falls back to `LiveDirect` (`mixed` topology) with an `S022` warning.

### Preview

`preview` reads `_fletch/static.json` and reverse-proxies its `proxy` globs to your backend, handling HTTP requests, unbuffered SSE streams, and WebSocket upgrades. Pass `--backend URL` to override the backend target.

To run the entire split deploy on one machine, use `preview --backend auto` (or `export --serve --backend auto`). Fletch starts this binary's `serve` command on a free loopback port with `FLETCH_ADDR` and `FLETCH_STATIC_ORIGINS=http://localhost:<site port>`, waits for `/readyz`, exports against `http://localhost:<backend port>` into `.fletch/static/preview`, runs `verify-backend`, serves the static site, and runs `verify-backend --site-check` through it. In-process proofs are skipped in this mode because the backend runs in the child process and the network checks cover it. Pass `--cross-site` to bind the backend to `http://127.0.0.1:<port>` (a different site from `localhost`) when you want to reproduce `S021`.

### verify-backend

Run `verify-backend` against an exported directory, or pass `export --verify-backend` to check before writing files. It reads `<dir>/_fletch/static.json` and verifies your deployed backend:

1. `GET <backend>/readyz` answers `200` (`S036`).
2. `GET <backend>/_fletch/contract` with `Origin: <site>` answers `200` with `Access-Control-Allow-Origin: <site>` (`S018`), the same `proto` (`S031`), the same `build` (`S032`), each shell's `fp` (`S033`), and `credentials` when the site sends them (`S019`).
3. Each Live endpoint passes CORS preflight (`S019`, skipped under `proxy`).
4. A probe join succeeds over WebSocket and SSE (`S034`; `S031` on `W6015`; `S018` when SSE answers `403`).
5. With `--site-check` after the static deploy, `<site>/_fletch/contract` must equal the backend's under `proxy` and `mixed` (`S035`), and `<site>/_fletch/static.json` must match the local export (`S033`). Under `proxy`, the Live probe then goes through the static site; without `--site-check`, it talks to the backend directly so you can run it before deploying the static site.

Build IDs come from `FLETCH_BUILD_ID`, falling back to the VCS revision (`-dirty` for uncommitted changes), and finally `unknown`, which skips `S032` with an info note. Set `FLETCH_BUILD_ID` to the same value for both the backend and the export.

### CI

`deploy/github-actions/split-deploy.yml` wires these steps into a GitHub Actions workflow. It installs Ship, runs `ship deploy production`, exports and checks the backend with `go run . export --target cloudflare --out dist --verify-backend --require-build-match`, deploys the static site with `wrangler deploy` (`cloudflare/wrangler-action@v3`, which uploads `fletch-proxy.js` too), and runs `go run . verify-backend --dir dist --site-check --require-build-match`. If any step after the backend deploy fails, the job stops before the static site changes.

### Topology

Run `topology` (or call `Site.Topology(ExportOptions)`) to inspect what an export will resolve without rendering pages. It prints the mode (`static`, `separate`, `proxy`, or `mixed`), site, backend, Live base, origins the backend must allow, `Dynamic` globs, proxied globs, rewrites, each Live route with its endpoint and shell mode, and any configuration diagnostics.

For a complete working setup, look at `examples/split`: a brochure site on `example.com` with a Live counter, a contact form, and `/app/*` on `app.example.com`.

## Limits

- The crawl does not follow `import` statements inside JavaScript. A pipeline bundle that splits into chunks must list them in `manifest.json`, or link them.
- `deploy/cloudflare` targets the Cloudflare Workers Static Assets direct-upload API only (Pages Direct Upload requires BLAKE3).
- GitHub Pages does not support server-configured response headers or HTTP status redirects; the `github-pages` target falls back to HTML redirect stubs and meta CSP tags, emitting `S014` for unexpressible headers.
- Split deploy: `deploy/cloudflare` uploads assets only, so the `proxy` topology's `fletch-proxy.js` Worker needs `wrangler deploy`. Netlify and Vercel are assumed not to proxy WebSockets (Live goes direct) until a real deploy shows otherwise. A `Render` shell runs `Mount` once at export with no user; its HTML is public, like any static page (use `static.Empty` or `live.IsShell(ctx)`). `fletch ax inspect` has no static section yet; use `topology --json` or the `split` object in `.fletch/static/last-export.json`.
- `static.Prerender` skips requests with `Authorization` headers or session cookies and refuses to cache responses carrying `Set-Cookie`, `private`, `no-store`, or `Vary: Cookie`.
