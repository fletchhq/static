# Fletch Static

Static site export, hybrid prerendering, Markdown collections, feeds, search, OG images, and direct host deployment for Fletch apps. Pure Go (`CGO_ENABLED=0`), zero Node.

## Install

```sh
go get github.com/fletchhq/static
```

Adding `github.com/fletchhq/static` to a Fletch app's `go.mod` lets `fletch ax sync` and `fletch docs` discover `docs/static.md` and `skills/static/SKILL.md` automatically.

## Quick start

Scaffold a static marketing or documentation site with the Fletch CLI:

```sh
fletch new mysite --site
cd mysite
fletch dev
```

`fletch new --site` sets up a Crest layout, a `content/` directory, `bootstrap/static.go`, and built-in `export` and `preview` commands without database or Nock boilerplate. During development, `fletch dev` watches `content/**` and triggers a browser `reload` event without recompiling Go. The Dev Dashboard **Static** panel reads `.fletch/static/last-export.json` to display your latest export summary alongside `S001–S016` and SEO diagnostics.

When you are ready to build or inspect the static output:

```sh
# Run code generation, build assets, compile, and export
fletch export

# Export and start the pure-Go target-emulating preview server
fletch export --serve
```

## Host targets

`static` ships five output targets and a pure-Go `preview` server that emulates all five locally:

- `cloudflare` (default)
- `vercel` (Build Output API v3 by default; pass `--vercel-json` for `vercel.json` output)
- `netlify`
- `github-pages` (alias `gh-pages`; supports `--base`, `--cname`, and `--write-workflow`, with HTML redirect stubs and meta CSP)
- `plain` (static files plus `static-manifest.json`)

## Hybrid prerendering and embedded exports

You do not have to export an entire application to get static speed on hot routes. `static.Prerender` caches rendered snapshots inside a live Fletch app with strong `ETag`/`304`, precomputed `br`/`gzip`, hashed CSP replacement, single-flight stale-while-revalidate, and on-demand invalidation (`Invalidate`, `Refresh`, and multi-node fan-out via `static.InvalidateOn`).

If you prefer a single self-contained binary, embed a `plain` export with `//go:embed all:dist` and serve it with `static.FromFS`. It reads `static-manifest.json` for clean URLs, redirects, custom headers, `404.html`, strong `ETag`/`304`, and `br`/`gzip`.

## Packages

| Package | Purpose |
| --- | --- |
| `github.com/fletchhq/static` | Static exporter, all 5 host targets, pure-Go preview server, split deploy with a Fletch backend (`Backend`, Live shells, `verify-backend`), hybrid `Prerender`, `FromFS`, and `InvalidateOn` |
| `github.com/fletchhq/static/content` | Typed Markdown content collections with validated frontmatter, GFM, callouts, code tabs, components, and hot reload (separate module) |
| `github.com/fletchhq/static/content/highlight` | Opt-in Chroma syntax highlighting with a Crest lexer and Fletch light/dark CSS (`+3.75 MiB` / `+3.32 MiB` stripped; median `118–127 µs` per block; separate module) |
| `github.com/fletchhq/static/og` | Pure-Go 1200×630 Open Graph card renderer and cached `http.Handler` (separate module) |
| `github.com/fletchhq/static/feed` | Deterministic RSS, Atom, and JSON Feed HTTP handlers and pure renderers |
| `github.com/fletchhq/static/search` | Pure-Go static search index and CSP-safe browser client reading `data-pagefind-*` attributes |
| `github.com/fletchhq/static/seo` | Static SEO checks (`SEO001–SEO007`) for `static.Checks` |
| `github.com/fletchhq/static/deploy/cloudflare` | Pure-Go, stdlib-only direct uploader for Cloudflare Workers Static Assets |
| `github.com/fletchhq/static/deploy/netlify` | Pure-Go, stdlib-only direct uploader for Netlify's SHA-1 file-digest Deploy API |
| `github.com/fletchhq/static/statictest` | Test helpers for static exports and handlers |

`examples/brochure` is a five-page site with a Formspree form, the Alpine CSP build, and `secure.New`, exported with no Node.

`examples/split` is a static brochure whose Live counter, contact form and `/app/*` run on a Fletch backend: `go run . preview --backend auto` runs both on one machine.

## Documentation

See [`docs/static.md`](docs/static.md) for the full guide, target details, hybrid prerendering options, direct deployers, split deploy, and `S001–S036` / `SEO001–SEO007` diagnostic reference.

## License

MIT or Apache-2.0, at your option. See `LICENSE-MIT` and `LICENSE-APACHE`.
