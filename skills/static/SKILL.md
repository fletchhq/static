---
name: static
description: "Read when exporting a Fletch or router app to static files, deploying it to Cloudflare or a plain file host, previewing an export, loading Markdown content collections, adding site search or OG images, or fixing an S001-S016, SEO001-SEO007 or STATIC_* diagnostic."
---

# Static export

Full reference: `docs/static.md`.

## Wiring

- `static.New(app, opts...)` takes any value with `Handler()` and `Router()`; `*fletch.App` works. Register the commands with `app.Command(site.Commands()...)`, then run `./app export` and `./app preview`.
- Set the site URL with `static.URL(...)`, `--url`, or `APP_URL`. Without one there is no sitemap and absolute URLs use `http://localhost`.
- Parameterless public `GET` routes export on their own. Give routes with parameters their values with `static.Paths("route.name", fn)`; a `func(context.Context) ([]map[string]string, error)` is accepted as is.
- A route whose input runs a real `Authorize` is private and never exported. Embed `router.Public` in the input of public typed pages.
- Text and JSON routes export only with a file extension in the path (`/llms.txt`, `/feed.xml`).
- Use `static.Page(path)` for URLs served by a mount, `static.Exclude("/admin/*")` to leave paths out, and `static.NotFound(path)` when a catch-all route would answer the 404 probe.

## In handlers

- Skip side effects with `static.Exporting(ctx)`: cookies (S003), analytics, session writes.
- Call `static.Describe(ctx, static.Source(file), static.LastMod(t))` on content pages so diagnostics point at the source file and the sitemap has `lastmod`.
- Never copy `secure.Nonce(ctx)` into page text or data (S013). Keep the nonce on `<script>`/`<style>` tags; the export replaces it with hashes.
- No `onclick=` or `style=` attributes (S007). Use the Alpine CSP build and classes.
- Forms post to an outside service (Formspree and the like); a same-origin POST with a CSRF token is S002.
- Output must not depend on time or randomness; check with `export --verify` (S006).

## Content collections

- Load Markdown with `content.New[Meta]("docs", content.Auto(fsys, "content/docs"), opts...)` at boot; a bad file fails boot and export, never a request. Pass `docs.Params("slug")` to `static.Paths`.
- Embed `content.Base` with `yaml:",inline"`. Frontmatter keys are strict: an unknown key is an error, so add the field to `Meta` instead of ignoring it.
- A `STATIC_*` diagnostic names `file:line:col`; fix the value there. `STATIC_LINK` means a relative `.md` link names a file that is not loaded (missing, or a draft).
- Components in Markdown start a line with a capital-letter tag and take quoted string attributes only. Register each with `content.Components(content.Component("Name", fn))`.
- Highlighting lives in `github.com/fletchhq/static/content/highlight`; serve `highlight.CSS(highlight.Fletch)` as an asset.

## Search, OG cards, SEO

- `static.Search()` writes `/_search/index.json` and `/_search/client.js`. Keep Pagefind markup (`data-pagefind-body`, `-ignore`, `-meta`); load the client with `<script src="/_search/client.js" defer>` and use a `data-fletch-search` box. `--pagefind` runs the real binary only when asked.
- OG cards come from `github.com/fletchhq/static/og` (its own module): `og.Handler(fn)` on a route whose URLs end in `.png`, listed with `static.Paths`.
- `static.Checks(seo.Preset())` turns missing head tags, duplicate titles or descriptions, a wrong canonical, a bad `og:image`, sitemap gaps and broken JSON-LD into SEO00X errors; fix the page head, not the check.

## Fixing diagnostics

- Read the `Hint` on each diagnostic first; `--json` prints the full report, and `.fletch/static/last-export.json` keeps the last one.
- S005 broken link: fix the URL or add the page; for a `#fragment`, add the `id` on the target page.
- S008 info: the cross-origin script origin was added to `script-src`. List it in `secure.Config` to make it explicit; `static.CSPStrict()` turns it into an error.
- S011: two routes map to one file, often `/About` and `/about`; rename or exclude one.
- S012 error: too many redirect or header rules for the host; collapse redirects with a splat (`/old/*`).
- Use `--allow S00X` only for an error you have checked is harmless.

## Testing

- `statictest.Export(t, app, opts...).OK()` exports into a temp dir and fails on export errors.
- `res.Get`, `res.Header` and `res.Redirect` answer as the host's preview would; `res.HasDiagnostic(code, path)` asserts a check fired.
