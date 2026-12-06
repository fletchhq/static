---
title: "Installation"
description: "Install the Fletch v0.3.0 CLI on Go 1.27 with CGO_ENABLED=0 and no Node required. Create a project, run the dev server, and build static binaries."
seoTitle: "Installation · Fletch"
ogTitle: "Install Fletch"
ogSubtitle: "Go 1.27, no Node required, fletch new, and static builds."
ogImageAlt: "Fletch docs card titled \"Install Fletch\" covering Go 1.27 setup with no Node, fletch new, and static builds."
package: "github.com/fletchhq/fletch"
packages:
  - "github.com/fletchhq/fletch"
offline: "README"
---

Fletch is an all-Go full-stack web framework built around pure-Go defaults. You install one CLI, scaffold a modular monolith, and compile your templates, assets, and server into a single binary with `CGO_ENABLED=0`.

## Introduction

Most full-stack setups ask you to maintain a Go toolchain alongside a Node build pipeline and a separate C toolchain for local SQLite drivers. Fletch removes both from the default workflow. Every core module compiles with `CGO_ENABLED=0`, templates compile to Go code, and the default asset pipeline bundles CSS and JavaScript without Node on your `PATH`.

This page walks through installing `fletch 0.3.0`, scaffolding a project, running the local development loop, and compiling a static binary. Once your starter app is running, continue to [Quickstart: First Feature](/docs/getting-started/quickstart) to build a database-backed slice end to end.

## Requirements

Before you install Fletch, make sure your machine meets these requirements:

- Go 1.27
- `CGO_ENABLED=0` across every core module
- No Node on `PATH` for the default `esbuild` and `importmap` frontend modes (only `--js vite` requires Node or Bun)

> [!NOTE]
> The only optional Fletch module that requires CGO is `images/vips`, which links against `libvips`. If your app does not import `images/vips`, every build stays pure Go with `CGO_ENABLED=0`.

## Installing the CLI

Install Fletch `v0.3.0` with `go install`.

```sh
go install github.com/fletchhq/fletch/cmd/fletch@v0.3.0
```

Confirm that `$(go env GOPATH)/bin` is on your `PATH`, then verify the installed version.

```sh
fletch version
```

The command prints `fletch 0.3.0`.

## Creating a new project

Use `fletch new` to generate a runnable application, then fetch its Go module dependencies with `go mod tidy`.

```sh
fletch new shop
cd shop
go mod tidy
```

Run `go mod tidy` once after scaffolding, and run all later `fletch` commands from inside the `shop/` directory.

The default scaffold writes a working `modules/home` vertical slice, SQLite migrations and Nock schema files, Crest templates, `resources/css/app.css` and `resources/js/app.js`, unit and integration tests, and agent context files (`AGENTS.md`, `CLAUDE.md`, `.agents/skills/`, and `.mcp.json`). See [Project Structure](/docs/getting-started/project-structure) for a full tour of the directory tree.

### `fletch new` flags

You may customize the directory, Go module path, config layout, frontend pipeline, or starter template when creating an app.

| Flag | Default | Purpose |
| --- | --- | --- |
| `--dir <path>` | `./<name>` | Target directory for the generated project |
| `--module <path>` | `<name>` | Go module path written to `go.mod` |
| `--fletch-path <path>` | unset | Replace every Fletch module in `go.mod` with a local Fletch checkout |
| `--single-config` | `false` | Write one `config/app.yaml` with all sections instead of split `config/*.yaml` files |
| `--js <mode>` | `esbuild` | Frontend pipeline: `esbuild` (bundled by Fletch, no Node), `importmap` (unbundled ES modules, no Node), or `vite` (a Vite project in `web/`, needs Node or Bun) |
| `--pm <manager>` | `npm` (with `--js vite`) | Package manager that runs Vite (`npm`, `pnpm`, or `bun`); valid only with `--js vite` |
| `--template <name>` | `web` | Starter template: `web`, or `agent` (adds an AI assistant module with web chat, tools, approvals, chat platforms, and evals) |

## Running the dev server

Start the development server from the project root.

```sh
fletch dev
```

By default, your application listens on `http://127.0.0.1:3000` and the dev dashboard listens on `http://127.0.0.1:4000`. If port `4000` is busy, Fletch picks the next free loopback port for the dashboard and prints both URLs in the startup banner.

### How the dev loop works

`fletch dev` sits in front of your compiled application binary so your browser keeps a single stable port while you edit code:

- **Polling watcher:** Scans Go files, `.crest` templates, and files under `resources/` every `100ms` by default.
- **Reverse-proxy swap:** Rebuilds your app in `.fletch/dev/bin/` and switches traffic to the new binary only after compilation succeeds.
- **In-place CSS swap:** Updates stylesheets in the browser without triggering a full page reload.
- **Error overlay:** Renders Go and Crest compiler errors directly in the browser instead of dropping your connection, and retries on the next save.
- **Separate dev dashboard:** Serves request traces, database inspection, jobs, mail previews, config, and logs on its own loopback port so dev endpoints stay off your application port.

### `fletch dev` flags

You may adjust the listen addresses, watcher cadence, local HTTPS, or dependency sync behavior with flags.

| Flag | Default | Purpose |
| --- | --- | --- |
| `--addr` | `127.0.0.1:3000` | Address the dev proxy listens on |
| `--poll` | `100ms` | How often the watcher checks for changed files |
| `--dashboard-addr` | `--addr` port + 1000 (`127.0.0.1:4000`) | Loopback address for the dev dashboard (falls back to the next free port when busy) |
| `--no-dashboard` | `false` | Disable the dev dashboard |
| `--https` | `false` | Serve over HTTPS at `https://<app>.localhost:<port>` using the local CA (trust it once with `fletch tls trust`) |
| `--store-dir` | `$FLETCH_TLS_DIR` or `~/.fletch` | Directory holding the local CA used with `--https` |
| `--tidy` | `false` | Run `fletch mod sync` (updates local Fletch replaces and runs `go mod tidy`) before the first build |

### Making a first edit

Open the starter home template and its paired Go view struct. Whenever you edit a `.crest` file, `fletch dev` regenerates `modules/home/views/index_crest.go` automatically. Outside `fletch dev`, run `fletch gen` to recompile templates.

```crest tab="modules/home/views/index.crest"
<layouts.App title={i.Name}>
  <slot:head><meta name="description" content={"The home page of " + i.Name}></slot:head>
  <section class="home">
    <h1>Welcome to {i.Name}</h1>
    <p>Edit modules/home/views/index.crest, then run fletch gen.</p>
    {if len(i.Notes) > 0}
    <h2>Notes <components.Badge label={i.NoteCount()} /></h2>
    <ul>
      {for _, n := range i.Notes key n.ID}
      <li>{n.Body}</li>
      {/for}
    </ul>
    {/if}
  </section>
</layouts.App>
```

```go tab="modules/home/views/index.go"
package views

import (
	"strconv"

	_ "shop/ui/components"
	_ "shop/ui/layouts"
)

type Note struct {
	ID   int64
	Body string
}

type Index struct {
	Name  string
	Notes []Note
}

func (i Index) NoteCount() string { return strconv.Itoa(len(i.Notes)) }
```

The blank imports of `shop/ui/components` and `shop/ui/layouts` tell the Crest compiler where `<components.Badge />` and `<layouts.App>` live. The template receiver `i` comes from the first letter of the `Index` struct.

## Running tests and static checks

Run Go's test suite together with `fletch check` locally and in CI.

```sh
go test ./...
fletch check
```

`go test ./...` runs module unit tests (`modules/home/module_test.go`) and full-app integration tests (`tests/app_test.go`).

`fletch check` statically verifies your routes (`W0101`–`W0104`), authorization coverage (`W0201`, `W0207`), asset references (`W0401`), module boundaries, schemas, OpenAPI output, and managed skills (`W0510`–`W0516`), multi-domain `Host` rules (`W0800`–`W0804`), and `go vet` plus generated template type-checks. Pass `--json` for structured output in CI, `--cold-plugins` to check Crest plugin determinism (`W0343`), or `--go=false` to skip the Go vet pass.

## Building a static binary

Compile templates, bundle frontend assets into `public/dist`, and build a standalone binary with `fletch build`.

```sh
fletch build
```

By default, Fletch writes the binary to `bin/<app name>` using `-trimpath` and `CGO_ENABLED=0`. To cross-compile for a Linux server from macOS or Windows without a C cross-compiler, pass `--os` and `--arch`.

```sh
fletch build --os linux --arch amd64 -o bin/shop
```

### `fletch build` flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `-o`, `--out` | `bin/<app name>` | Output path for the compiled binary |
| `--os` | host `GOOS` | Target `GOOS` (`linux`, `darwin`, `windows`, and so on) |
| `--arch` | host `GOARCH` | Target `GOARCH` (`amd64`, `arm64`, and so on) |
| `--ldflags` | unset | Extra linker flags passed to `go build` |
| `--tags` | unset | Comma-separated Go build tags |
| `--skip-assets` | `false` | Skip building `resources/` or the Vite project into `public/dist` |
| `--json` | `false` | Print build output as JSON |

## Upgrading scaffold files

When you install a newer `fletch` CLI, run `fletch upgrade` to bring scaffold-owned files up to date. Fletch records the original starter snapshot in `.fletch/scaffold.json` and runs a 3-way merge: untouched scaffold files update in place, edited files merge against the base snapshot, and conflicts are reported without overwriting your code.

Preview the upgrade plan first, then apply it.

```sh
fletch upgrade --dry-run
fletch upgrade
```

### `fletch upgrade` flags

| Flag | Purpose |
| --- | --- |
| `--dry-run` | Show planned updates, merges, and conflicts without modifying files |
| `--json` | Print the upgrade report as JSON |
| `--to <version>` | Update `github.com/fletchhq/fletch*` requirements in `go.mod` to a target version |
| `--fletch-path <checkout>` | Point local `replace` directives in `go.mod` at a local Fletch checkout |
| `--no-tidy` | Skip `go mod tidy` |
| `--skip-gen` | Skip `fletch gen` after merging |
| `--skip-ax` | Skip regenerating agent and AX files |
| `--skip-check` | Skip running `fletch check` at the end |
| `--write-conflicts` | Write conflict markers directly into conflicted files |
| `--adopt` | Record a `.fletch/scaffold.json` baseline for an existing project |

> [!WARNING]
> Review `fletch upgrade --dry-run` before passing `--write-conflicts` on a dirty working tree so you know which files will receive conflict markers.

## Offline documentation

The `fletch` CLI bundles matching Markdown documentation that works offline. Inside a Fletch app, it reads docs from the `github.com/fletchhq/fletch` version pinned in your `go.mod` (along with any `github.com/fletchhq/*` ecosystem modules you depend on). Outside an app, it falls back to the copy embedded in the CLI binary.

```sh
fletch docs list
fletch docs show modules
fletch docs search "quiver"
fletch docs path
```

- `fletch docs list` lists available topics.
- `fletch docs show <topic>` prints a topic page to stdout.
- `fletch docs search <query>` runs an offline search across bundled docs.
- `fletch docs path` prints the local directory holding the docs for your app's Fletch version.
