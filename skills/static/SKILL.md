---
name: static
description: "Read when exporting a Fletch or router app to static files, deploying it to Cloudflare or a plain file host, previewing an export, or fixing an S001-S016 export diagnostic."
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
