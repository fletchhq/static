---
title: "Assets, Images & JS Pipelines"
description: "Bundle CSS and JS with zero-Node esbuild and Tailwind v4, import maps, or opt-in Vite, set per-host SiteAssets, and process images in pure Go."
seoTitle: "Assets, images, and JS pipelines · Fletch"
ogTitle: "Assets, images, and JS"
ogSubtitle: "Zero-Node esbuild, Tailwind v4, import maps, Vite, SiteAssets, and <f:img>."
ogImageAlt: 'Fletch docs card "Assets, images, and JS": zero-Node esbuild, Tailwind v4, import maps, Vite, SiteAssets, and <f:img>.'
package: "github.com/fletchhq/fletch/assets"
packages:
  - "github.com/fletchhq/fletch/assets"
  - "github.com/fletchhq/fletch/images"
offline: "assets-and-images"
---

Fletch ships three front-end asset modes alongside a pure-Go image processing pipeline. New applications default to zero-Node esbuild and Tailwind v4 with `CGO_ENABLED=0`, while giving you clean paths to native ES module import maps, opt-in Vite, multi-host asset bundles (`fletch.SiteAssets`), background image prewarming (`images/prewarm`), and native libvips throughput (`images/vips`).

## Choosing a JavaScript pipeline

Select your front-end mode when scaffolding an application:

| Tier | Scaffold command | Runtime dependency | Output style |
| :--- | :--- | :--- | :--- |
| Tier 1: esbuild + Tailwind v4 (default) | `fletch new myapp` or `--js esbuild` | None (pure Go) | Fingerprinted bundles + `manifest.json` |
| Tier 2: Native ES module import maps | `fletch new myapp --js importmap` | None (pure Go) | Unbundled ES modules + `<script type="importmap">` |
| Tier 3: Opt-in Vite | `fletch new myapp --js vite --pm npm\|pnpm\|bun` | Node / pnpm / Bun | Vite 8 + TypeScript app in `web/` |

`.fletch/scaffold.json` records `js` and `package_manager` so `fletch upgrade` and `fletch upgrade --adopt` preserve your chosen front-end mode across framework updates.

## Tier 1: Zero-Node `assets/pipeline` and Tailwind v4

The default pipeline runs without Node, Bun, or npm. Source files live under `resources/` (`resources/css/app.css` starting with `@import "tailwindcss";`, plus JS/TS entrypoints in `resources/js/`). Tailwind v4 runs through a pinned standalone CLI verified with per-OS/arch SHA-256 checksums and scans your `.crest` templates directly, so avoid piecing Tailwind class names together dynamically in strings.

### Building assets with the CLI

Run the asset builder to compile Tailwind and JS/TS entrypoints, rewrite CSS `url()` references, fingerprint outputs, compute SRI hashes, write `.br` and `.gz` siblings, and emit `manifest.json`:

```bash
fletch assets build --src resources --out public/dist
```

Both flags default to `--src resources` and `--out public/dist` (add `--json` for machine-readable output). During development, `fletch dev` serves `/assets/*` with live CSS swaps. Run `fletch check` to catch missing `asset("...")` references in templates (`W0401`).

### Configuring `assets/pipeline` in Go

Construct a custom build pipeline with `pipeline.New(root, opts...)` from `github.com/fletchhq/fletch/assets/pipeline`:

```go
p := pipeline.New(".",
	pipeline.WithTransformers(
		pipeline.ESBuild("."),
		pipeline.CSSImports(),
		pipeline.Copy(),
	),
)
```

Use `pipeline.ESBuild(root)` from `assets/pipeline` (there is no `assets.Esbuild` helper in package `assets`). Load the generated manifest at runtime into an `assets.Resolver` and attach it to request contexts:

```go
manifest, err := assets.ReadManifest(distFS)
if err != nil {
	return err
}

resolver := assets.NewFSResolver(distFS, manifest, assets.WithCDN("https://cdn.example.com"))

// Attach to each request context in middleware
ctx = assets.NewContext(ctx, resolver)

// Retrieve inside handlers or Crest helpers
r, ok := assets.FromContext(ctx) // ok is false when no resolver is attached
```

## Tier 2: Native ES module import maps

If you prefer unbundled browser ES modules with zero Node tooling, scaffold with `--js importmap`:

```bash
fletch new myapp --js importmap
```

The scaffold places browser modules under `resources/app/` (for example, `resources/app/main.js` and `resources/app/greet.js`), outside `resources/js/` so the default esbuild bundler leaves them as individual ES modules. Wire the resolver with `assets.ImportMap(fsys, opts...)`, which returns an `*assets.ImportMapResolver` exposing `ImportMapTag(ctx)` and `ImportMapHTML()`.

Render the import map and entrypoint module tag in `ui/layouts/app.crest`:

```html
<assets.ImportMapTags entry="app/main" />
```

When `FLETCH_DEV=1` is set, the scaffold resolver serves live files directly from `resources/` so edits take effect on refresh without rebuilding `public/dist`.

## Tier 3: Opt-in Vite

Teams that want a TypeScript front-end, npm packages, or JS framework islands can opt into Vite during scaffolding:

```bash
fletch new myapp --js vite --pm bun
# Also supported: --pm npm (default), --pm pnpm
```

Passing `--pm` requires `--js vite`. The scaffold performs four wiring steps:

1. Creates `web/` with `package.json` (Vite 8 + TypeScript), `vite.config.ts`, `tsconfig.json`, `src/main.ts`, and `src/style.css`.
2. Adds `web/node_modules/` and `web/dist/` to `.gitignore`.
3. Configures `bootstrap/assets.go` with `assets.Vite(assets.ViteRoot("web"), assets.ViteRuntime("bun"), ...)`.
4. Renders `<assets.ViteTags entry="src/main.ts" />` inside `ui/layouts/app.crest`.

`assets.ViteRuntime` accepts `"npm"`, `"pnpm"`, or `"bun"`. If you omit it (or pass an empty string), Fletch checks `web/` for lockfiles in order: `bun.lock` or `bun.lockb` selects `bun`, `pnpm-lock.yaml` selects `pnpm`, and `package-lock.json` selects `npm`.

Production Vite builds compile into a temporary staging directory and swap into `public/dist` atomically only when the build succeeds. A broken TypeScript or bundler build leaves the previous working `public/dist` untouched.

## Per-host asset bundles with `fletch.SiteAssets`

When a single Fletch binary serves multiple brands or sites on different domains, use `fletch.SiteAssets` middleware to pick the `assets.Resolver` for each request by its host:

```go
siteAssets := fletch.SiteAssets(
	map[string]assets.Resolver{
		"brand-a.com": resA,
		"brand-b.com": resB,
	},
	defaultRes, // fallback when host has no dedicated bundle (or nil to leave unchanged)
)

app.Router().Use(siteAssets)
app.Router().Host("brand-a.com").Mount("/assets/", resA.Handler())
app.Router().Host("brand-b.com").Mount("/assets/", resB.Handler())
```

`fletch.SiteAssets` normalizes keys once via `router.NormalizeHost` (so `"Brand-A.com"` and `"brand-a.com:443"` both match `brand-a.com`). On each request, it replaces the app's resolver in context so `assets.FromContext`, Crest `asset(...)` calls, and Live views mounted by that request all resolve against the matched host's bundle. If no host matches and `fallback` is `nil`, the request passes through unchanged.

Because `fletch.SiteAssets` only resolves asset names, mount each resolver's file handler on its corresponding host group as shown above. `SiteAssets` panics at startup if `byHost` contains an invalid host key, two keys that normalize to the same host, or a `nil` resolver. See [Multi-domain & hosting](/docs/web/hosting) for the full host-routing setup.

## Image processing (`images` and `<f:img>`)

The `github.com/fletchhq/fletch/images` module handles responsive resizing, format conversion, signed transform URLs, and variant caching in pure Go (`CGO_ENABLED=0`).

### Defining shared presets

Define `images.Preset` values in a shared package so both `bootstrap/app.go` (runtime transforms) and `fletch.plugins.go` (build-time `<f:img>` compilation) import the exact same definitions:

```go
package presets

import "github.com/fletchhq/fletch/images"

var (
	Hero = images.Preset{
		Name:   "hero",
		Widths: []int{640, 1280, 1920},
		Aspect: images.Ratio(16, 9),
		Fit:    images.Cover,
	}
	Avatar = images.Preset{
		Name:   "avatar",
		Widths: []int{64, 128},
		Aspect: images.Ratio(1, 1),
		Fit:    images.Cover,
	}
	All = []images.Preset{Hero, Avatar}
)
```

`Fit` supports `images.Cover`, `images.Contain`, and `images.Within`.

### Configuring `images.New`

Construct the image service and wire it into your app with `fletch.WithImages(imgService)` or `fletch.WithImageOptions(...)`:

```go
imgService := images.New(
	images.WithPresets(presets.All...),
	images.WithMaxPixels(25_000_000),
	images.WithMaxBytes(15<<20),
	images.WithSignedTransforms(signingKey),
	images.WithVariants(images.DiskVariants("storage/images")),
	images.WithSource(images.StaticSource(publicFS)),
	images.WithConcurrency(4),
)

app := fletch.New(
	fletch.WithImages(imgService),
)
```

### Image references and `<f:img>`

Construct typed `images.Ref` values matching your registered sources:

- `images.Static(path)` for bundled or `public/` static files
- `images.Stored(key)` for objects stored in a `storage.Store` (requires an `images.Authorizer` via `images.WithAuthorizer`)
- `images.Remote(url)` for external images (requires allowlisted origins via `images.WithRemote`)

Pass a static path or a runtime `images.Ref` to `<f:img>` in Crest templates:

```html
<f:img src={images.Stored(post.CoverKey)} preset="hero" sizes="(min-width: 1024px) 960px, 100vw" alt={post.Title} />
```

### Hosted image CDNs

If you prefer to offload resizing to an edge CDN without changing any `<f:img>` templates, swap the image service to `images.Imgproxy`, `images.CloudflareImages`, or `images.Cloudinary`. Each provider rewrites `<f:img>` URLs directly to your hosted CDN.

## Optional swap modules (`images/prewarm` and `images/vips`)

Core `images` compiles with `CGO_ENABLED=0` and imports neither `quiver` nor any C library. Two standalone swap modules extend it when your workload needs eager variant generation or native C image encoding.

### Background variant prewarming (`images/prewarm`)

The `github.com/fletchhq/fletch/images/prewarm` module bridges `images` and `quiver` so the first visitor after an upload never waits on an encode. Neither core module imports the other.

Register the `"images.prewarm"` worker on your Quiver queue at startup, then enqueue prewarm jobs after storing an upload:

```go
import (
	"github.com/fletchhq/fletch/images"
	"github.com/fletchhq/fletch/images/prewarm"
)

// At startup in bootstrap/app.go:
if err := prewarm.Register(queue, imgService); err != nil {
	return err
}

// After saving an uploaded image:
if err := prewarm.Enqueue(ctx, queue, images.Stored(key), "avatar"); err != nil {
	return err
}
```

Pass one or more preset names to `prewarm.Enqueue`, or omit preset names to prewarm every registered preset. Failed prewarm jobs retry using Quiver's configured backoff, and variants already written before a failure are kept.

> [!NOTE]
> Hosted image services (`images.Imgproxy`, `images.CloudflareImages`, `images.Cloudinary`) transform images on demand at the edge. Calling `prewarm.Register` with a hosted service returns `prewarm.ErrNotPrewarmer`.

### Optional libvips processor (`images/vips`)

`github.com/fletchhq/fletch/images/vips` is the **one optional CGO module** in Fletch. For heavy media workloads where pure-Go decoding and encoding are not fast enough, swap in libvips (requires `CGO_ENABLED=1` and `libvips` 8.13 or newer, such as `libvips-dev` on Debian and Ubuntu):

```go
import (
	"github.com/fletchhq/fletch/images"
	"github.com/fletchhq/fletch/images/vips"
)

proc, err := vips.New(
	vips.WithMaxPixels(50_000_000), // default: 40,000,000
	vips.WithMaxBytes(50<<20),      // default: 50 MiB
)
if err != nil {
	return err
}

imgService := images.New(
	images.WithPresets(presets.All...),
	images.WithProcessor(proc),
)
```

Pass the same `proc` to `img.WithProcessor(proc)` inside `fletch.plugins.go` if you want build-time `<f:img>` variants encoded with libvips as well. `images/vips` still compiles cleanly when `CGO_ENABLED=0`; calling `vips.New` in a non-CGO binary returns `vips.ErrCGOUnavailable` so the rest of your app builds without CGO.

## Inspecting asset and image configuration

Inspect configured asset resolvers, manifest entries, image presets, sources, and providers as JSON:

```bash
fletch ax inspect assets --json
fletch ax inspect images --json
```

## Reference

### `assets/pipeline` options and transformers

| Function | Purpose |
| :--- | :--- |
| `pipeline.New(root, opts...)` | Constructs an asset build pipeline rooted at `root` |
| `pipeline.WithTransformers(...)` | Sets the ordered list of asset transformers |
| `pipeline.WithoutTailwind()` | Disables Tailwind v4 compilation for plain-CSS apps |
| `pipeline.WithDevDir(dir)` | Sets the working output directory used during development builds |
| `pipeline.ESBuild(root)` | Bundles and minifies JS/TS entrypoints in `resources/` |
| `pipeline.CSSImports()` | Resolves and inlines `@import` statements in CSS files |
| `pipeline.Copy()` | Copies static assets into the output tree with fingerprinting |
| `pipeline.Tailwind(root, opts...)` | Runs Tailwind v4 (`TailwindPin`, `TailwindMirror`, `TailwindCacheDir`) |

### `assets` vs. `assets/pipeline` Vite options

| Package | Functions | Role |
| :--- | :--- | :--- |
| `assets` | `assets.Vite`, `assets.ViteRoot`, `assets.ViteRuntime`, `assets.ViteDevServer(baseURL)` | Runtime manifest and dev-server resolver used by `bootstrap/assets.go` and `<assets.ViteTags />` |
| `assets/pipeline` | `pipeline.NewVite`, `pipeline.ViteDevServer(baseURL)`, `pipeline.ViteCommand`, `pipeline.ViteDevCommand`, `pipeline.ViteDevLog` | CLI and build pipeline integration for Vite production builds and dev server processes |

### `images.New` options

| Option | Purpose |
| :--- | :--- |
| `images.WithPresets(...)` | Registers named size, aspect, fit, and format presets for `<f:img>` |
| `images.WithMaxPixels(n)` | Caps decoded source image pixel count |
| `images.WithMaxBytes(n)` | Caps maximum source image byte size |
| `images.WithSignedTransforms(key)` | Signs transform URLs with HMAC to block arbitrary resize abuse |
| `images.WithProcessor(p)` | Swaps the image encoder/decoder (default pure Go; optional `images/vips`) |
| `images.WithVariants(store)` | Sets variant cache storage (`images.MemoryVariants()` or `images.DiskVariants(dir)`) |
| `images.WithSource(src)` | Registers loaders (`images.StaticSource`, `images.StorageSource`, `images.RemoteSource`) |
| `images.WithRemote(origins...)` | Allowlists remote host origins for `images.Remote` fetching |
| `images.WithConcurrency(n)` | Limits concurrent image transform workers |
| `images.WithAuthorizer(fn)` | Enforces request-level access control before serving private `Stored` images |
