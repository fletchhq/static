# static

Static site export for Fletch. A Fletch app already renders every page through an `http.Handler`, so `static` renders the app in process and writes the pages, assets and host rule files a static host needs. The build path is pure Go (`CGO_ENABLED=0`) with no Node or npm.

## Install

```sh
go get github.com/fletchhq/static
```

In a Fletch app, adding `github.com/fletchhq/static` to `go.mod` lets `fletch ax sync` and `fletch docs` discover `docs/static.md` and `skills/static/SKILL.md` automatically.

## Quick start

```go
app := fletch.New(fletch.WithAlpine())
app.Use(secure.New(secure.Default()))
// ... routes ...

site := static.New(app,
	static.URL("https://example.com"),
	static.Paths("blog.show", func(ctx context.Context) ([]static.Params, error) {
		return []static.Params{{"slug": "hello"}}, nil
	}),
	static.Redirect("/old", "/new", http.StatusMovedPermanently),
)
app.Command(site.Commands()...)
```

```sh
./app export            # writes dist/ with _redirects, _headers and 404.html for Cloudflare
./app preview           # serves dist/ with Cloudflare's redirect, header and 404 rules
./app export --target vercel|netlify|github-pages   # other hosts, each with its own preview emulator
./app export --json     # the full report, diagnostics included
```

## What it does

- Exports every public, parameterless `GET` route, plus the values given to `static.Paths`, and crawls the output for anything else it links to (assets, `/_fletch/alpine/*`, pages served by mounts).
- Turns per-request CSP nonces into SHA-256 hashes, so a strict CSP survives the move to static files.
- Fails fast on pages that need a server: Live routes, cookies, CSRF forms, broken links and fragments, inline handlers under CSP, and more (S001 to S016).
- Writes `sitemap.xml` and `robots.txt` when the app does not serve them, and copies `public/` and the asset pipeline output.
- Writes atomically: a failed export leaves the previous `dist/` in place, and two exports of the same build are byte-identical.

## Packages

| Package | Purpose |
| --- | --- |
| `github.com/fletchhq/static` | Exporter, CSP hash pass, checks, `cloudflare`, `vercel`, `netlify`, `github-pages` and `plain` targets, a preview server that emulates each, `export` and `preview` commands. |
| `github.com/fletchhq/static/statictest` | Export inside a test and assert on files, headers, redirects and diagnostics. |
| `github.com/fletchhq/static/content` | Typed Markdown collections with validated frontmatter, GFM, callouts, code tabs, components in Markdown and hot reload. A separate module. |
| `github.com/fletchhq/static/content/highlight` | Chroma highlighting with a Crest lexer and the Fletch light/dark stylesheet. A separate module. |

`examples/brochure` is a five-page site with a Formspree form, the Alpine CSP build and `secure.New`, exported with no Node.

## Documentation

See [docs/static.md](docs/static.md).

## License

MIT or Apache-2.0, at your option. See `LICENSE-MIT` and `LICENSE-APACHE`.
