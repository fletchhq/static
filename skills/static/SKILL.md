---
name: static
description: Read when working with github.com/fletchhq/static: static exports, split deploys with a Fletch backend (static.Backend, Live shells, verify-backend), target preview, hybrid Prerender/FromFS, content collections, feeds, search, OG cards, direct deployers, or S001–S036 / SEO001–SEO007 / STATIC_* diagnostics.
---

# Fletch Static

Full reference: `docs/static.md`.

## CLI and Dev Workflow
- Scaffold static marketing or docs sites with `fletch new <name> --site` (wires `content/`, Crest layout, `bootstrap/static.go`, `export`/`preview` commands, no DB/nock).
- Use `fletch dev` during authoring: it watches `content/**` and sends a browser `reload` event without rebuilding Go.
- Run `fletch export [args...]` to run gen, assets, compile, and `<bin> export [args...]`; add `--serve` to start the pure-Go target-emulating preview server.
- Check the Dev Dashboard **Static** panel (reads `.fletch/static/last-export.json`) for export summaries and `S001–S036`/SEO diagnostics.

## Targets and Preview
- Supported targets: `cloudflare` (default), `vercel` (Build Output API v3 default; `--vercel-json` option), `netlify`, `github-pages` (alias `gh-pages`), and `plain` (files + `static-manifest.json`).
- On `github-pages`, use `--base`, `--cname`, and `--write-workflow`; expect HTML redirect stubs, meta CSP, and `S014` for rules GitHub Pages cannot enforce as HTTP headers.
- Verify output locally with the pure-Go `preview` server, which emulates all 5 targets.

## Split Deploy (static site + Fletch backend)
- Configure the static side with `static.Backend("https://app.example.com", static.Dynamic("/app/*"), static.Credentials())`. Add `static.Proxy()` (optionally `static.LiveDirect()`) for a same-origin host proxy, `static.LiveShell(route, static.Empty)` to skip `Mount` during export, and `static.Rewrite(from, to)` for 200 rewrites. Backend URL precedence: `--backend` > `Backend(url)` > `$FLETCH_BACKEND_URL`.
- Configure the Fletch backend with `fletch.WithStaticFrontend(fletch.StaticFrontend{Origins: []string{"https://example.com"}, Credentials: true, Forms: []string{"/contact"}})` and mount Live pages via `fletch.MountLive` inside `fletch.WithRoutes`. Skip `auth.CSRF`'s cookie on export GETs (`router.ExportFrom(ctx)` with `!info.Probe`), or the export fails with `S003`.
- At export time, Live pages emit shells that connect to `/_fletch/live{path}`. Unproxied dynamic links and backend form posts rewrite to the backend (`S020`), CSP receives `connect-src`/`form-action` (`S024`), and `/_fletch/static.json` is written. Proofs `S017–S027` and `S031` run before any files are written.
- Per-target proxy output: `cloudflare` writes `fletch-proxy.js` and `.assetsignore` (`wrangler` `main`, `run_worker_first`); `netlify` writes `_redirects` 200 proxies; `vercel` writes routes; `plain` writes `proxy.nginx.conf` and `proxy.caddy`; `github-pages` rejects `Proxy`/`Rewrite` (`S022`). Netlify and Vercel keep Live direct (`S022` warning).
- Verify a live backend with `verify-backend [--dir dist] [--require-build-match] [--site-check]` or `export --verify-backend` (`S031–S036`). Test the full setup locally with `preview --backend auto`, and inspect the resolved wiring with `topology --json`. See `deploy/github-actions/split-deploy.yml` for CI and `examples/split` for a working app.

## Hybrid Prerendering and Embedded Exports
- Wrap live Fletch routes with `static.Prerender(app, opts...)`, configuring `static.Routes(...)`, `static.Paths(routeName, params)`, `static.Warm(static.AtBoot|static.Lazy)`, and optional `static.Revalidate(d)` (`0` holds until `Invalidate`).
- Mount with `app.Use(pre.Middleware())` and `app.OnStart(pre.Warm)`; call `pre.Invalidate(paths...)` on publish or `pre.Refresh(ctx)` for a full rebuild.
- Built-in cache safety: serves strong `ETag`/`304`, precomputed `br`/`gzip` (`Vary: Accept-Encoding`), and hashed CSP replacing `secure.New` nonces; bypasses on `Authorization`/session cookies (`SkipCookies`, `SkipRequest`); never caches `Set-Cookie`, `private`, `no-store`, or `Vary: Cookie`; runs single-flight SWR with `WithErrorReporter`.
- Fan out invalidations across nodes with `static.InvalidateOn(ctx, sub, pre)` (structurally compatible with `fletch/pubsub`).
- Serve an embedded `plain` export (`//go:embed all:dist`) via `static.FromFS(fsys)` with `static-manifest.json` clean URLs/redirects/headers, `404.html`, strong `ETag`/`304`, and `br`/`gzip`.

## Content, Feeds, Search, SEO, and OG
- Load Markdown with `content.New[Meta]("docs", content.Auto(fsys, "content/docs"), opts...)` at boot; embed `content.Base` with `yaml:",inline"`. Opt into `content/highlight` only when syntax highlighting is needed (`+3.75 MiB` / `+3.32 MiB` stripped, median `118–127 µs` per block).
- Register deterministic, clock-free feeds via `feed.RSS(fn)`, `feed.Atom(fn)`, and `feed.JSON(fn)` (`Builder func(ctx context.Context) (Feed, error)` using `Feed`, `Item`, `Author`); routes with feed extensions like `/blog/feed.xml`, `/blog/atom.xml`, and `/blog/feed.json` are auto-discovered. Use `feed.RenderRSS`, `feed.RenderAtom`, and `feed.RenderJSON` for pure rendering.
- Use `static.Search()`, `static.Checks(seo.Preset())` (`SEO001–SEO007`), `github.com/fletchhq/static/og` (`og.Handler`), and `statictest.Export(t, app, opts...)`.

## Direct Deployers
- Both `deploy/cloudflare` and `deploy/netlify` are pure Go, stdlib-only, zero-Node packages exposing `Deploy(ctx, dir, Options)` and `DeployFS(ctx, fsys, Options)`.
- `deploy/cloudflare` uploads to Cloudflare Workers Static Assets (`CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_API_TOKEN`) returning `Result{ID, URL, FilesUploaded, FilesSkipped}`; do not use it for Pages Direct Upload (requires BLAKE3).
- `deploy/netlify` uploads via Netlify's SHA-1 file-digest Deploy API (`NETLIFY_SITE_ID`, `NETLIFY_AUTH_TOKEN`) returning `Result{ID, URL, DeployURL, FilesUploaded, FilesSkipped}`.

## Diagnostics
- Inspect `S001–S036`, `SEO001–SEO007`, and `STATIC_*` diagnostics in CLI output, `.fletch/static/last-export.json`, or the Dev Dashboard Static panel; consult `docs/static.md` for full rules.
