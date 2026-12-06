# fletch.page docs corpus

`docs/` is `src/content/docs/**/*.md` from `fletch-website` at commit `752e312`, copied unchanged. The M2 gate tests load it with the site's `DocMeta` schema.

`astro-heading-ids.json` lists, per doc ID, the `id` of every `<h1>` to `<h6>` inside `<div class="prose">` of the matching `dist/docs/<id>/index.html` that `astro build` wrote at that commit. `TestHeadingIDParity` compares it with `Entry.Headings`.

To refresh both after the site changes: copy the Markdown files again, run `astro build` in `fletch-website`, and extract the IDs from `dist/` the same way.
