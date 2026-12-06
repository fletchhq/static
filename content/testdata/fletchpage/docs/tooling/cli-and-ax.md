---
title: "CLI, Diagnostics & AX"
description: "Reference for fletch CLI commands (new, dev, build, make, gen, check, db, jobs, test, ax), diagnostic codes, agent skills, and the MCP server."
seoTitle: "CLI, diagnostics, and AX · Fletch"
ogTitle: "CLI, diagnostics, and AX"
ogSubtitle: "fletch CLI commands, diagnostic codes, agent skills, and MCP."
ogImageAlt: "Fletch docs card titled \"CLI, diagnostics, and AX\" covering fletch commands, diagnostic codes, agent skills, and MCP tools."
badge: "ax"
package: "github.com/fletchhq/fletch/ax"
packages:
  - "github.com/fletchhq/fletch/cli"
  - "github.com/fletchhq/fletch/ax"
offline: "cli-and-ax"
---

The `fletch` CLI drives project creation, local development, code generation, static diagnostics, database and queue management, and agent tooling from a single binary.

## Introduction

Go web projects often scatter scripts across Makefiles, shell wrappers, migration tools, and ad-hoc linters. Fletch consolidates those workflows into `fletch`, and pairs every human-readable command with `--json` output and an Agent Experience (AX) layer (`fletch ax`, `fletch mcp`, and managed `.agents/skills/`).

Run `fletch --help` for a command index, `fletch <command> --help` for usage on any subcommand, and `fletch version` (or `-v`) to check your installed release. A mistyped subcommand prints `fletch: unknown command "<name>"` with a suggestion and exits `2`.

## Project lifecycle commands

### Scaffolding with `fletch new`

Create a runnable modular monolith with `fletch new`. Passing a path such as `./shop` or `/tmp/shop` derives the app name from the final path segment; pass `--dir` when the directory name differs from the app name.

```sh
fletch new shop
cd shop
go mod tidy
fletch dev
```

`fletch new` also writes `AGENTS.md`, managed skills under `.agents/skills/`, and `.mcp.json` so coding agents can inspect the project immediately.

| Flag | Default | Purpose |
| --- | --- | --- |
| `--dir <path>` | `./<name>` | Destination directory for the scaffolded app |
| `--module <path>` | `<name>` | Go module path written to `go.mod` |
| `--fletch-path <checkout>` | unset | Replace Fletch modules in `go.mod` with a local checkout |
| `--single-config` | `false` | Write a single `config/app.yaml` instead of split `config/*.yaml` files |
| `--js <mode>` | `esbuild` | Frontend pipeline: `esbuild` (no Node), `importmap` (no Node), or `vite` (Node/Bun) |
| `--pm <manager>` | `npm` | Package manager for `--js vite` (`npm`, `pnpm`, or `bun`) |
| `--template <name>` | `web` | Starter template: `web`, or `agent` (adds an AI assistant module and evals) |

### Running the dev server with `fletch dev`

`fletch dev` runs your app behind a local dev proxy with automatic codegen, Go rebuilds, CSS hot swap, an in-browser error overlay, and the loopback dev dashboard.

```sh
fletch dev
```

On startup in an interactive terminal, `fletch dev` prints a compact banner with clickable URLs and timing:

```text
  fletch 0.3.0  dev  ready in 312 ms

  ➜  App:        http://localhost:3000
  ➜  Dashboard:  http://localhost:4000
  ➜  Database:   sqlite (local.db)
  ➜  Queue:      memory
  ➜  Mail:       outbox (view in Dashboard)
```

`fletch dev` watches `.go`, `.crest`, `go.mod`, `go.sum`, `resources/`, and asset files by polling, requiring no CGO and no external file watcher.

| Flag | Default | Purpose |
| --- | --- | --- |
| `--addr <host:port>` | `127.0.0.1:3000` | Listen address for the dev proxy |
| `--poll <duration>` | `100ms` | File polling interval for rebuild detection |
| `--dashboard-addr <host:port>` | app port + 1000 | Loopback address for the dev dashboard (moves to next free port if busy) |
| `--no-dashboard` | `false` | Disable the dev dashboard |
| `--https` | `false` | Serve over local HTTPS at `https://<app>.localhost:<port>` |
| `--store-dir <dir>` | `$FLETCH_TLS_DIR` or `~/.fletch` | Local CA directory used with `--https` |
| `--tidy` | `false` | Run `fletch mod sync` (local Fletch replaces plus `go mod tidy`) before the first build |

### Building, upgrading, and syncing modules

Use `fletch build` to produce a `CGO_ENABLED=0` production binary, `fletch upgrade` to 3-way merge scaffold updates against `.fletch/scaffold.json`, and `fletch mod sync` to align local Fletch checkout replaces.

```sh
fletch build --os linux --arch amd64 -o bin/shop
fletch upgrade --dry-run
fletch mod sync --dry-run
```

See [Deployment & Production](/docs/tooling/deployment) for all `fletch build` flags and [Installation](/docs/getting-started/installation) for `fletch upgrade` flags.

## Code generation and scaffolding

### `fletch gen` and `fletch gen openapi`

Run `fletch gen` to compile `.crest` templates, refresh Nock `schema_gen.go` files, emit typed router binders and JSON encoders, and wire custom app commands in `commands/`.

```sh
fletch gen
fletch gen openapi --out openapi.json
```

`fletch gen` defaults to `./...` when no package paths are given. `fletch gen openapi` inspects your routes and typed input/output structs statically to write an OpenAPI 3.1 document.

### Scaffolding parts with `fletch make`

`fletch make` generates a module or individual component and registers it in the right place (such as `routes.go`, `jobs.go`, or `bootstrap/app.go`). Pass `--json` for structured output listing created files, updated files, and next-step hints; pass `--force` to overwrite existing files.

```sh
fletch make module billing
fletch make handler billing refund --method POST --path /billing/refund
fletch make auth --social --passkeys
```

#### Core generators

| Command | Generates |
| --- | --- |
| `fletch make module <name>` | `modules/<name>/`: module, routes, handlers, service, schema, store, views, jobs, events, policy, and test |
| `fletch make handler <module> <name> [--method GET] [--path /<m>/<n>]` | HTTP handler file registered in `modules/<module>/routes.go` |
| `fletch make live <module> <name>` | Live component `.go` and `.crest` files mounted in `routes.go` |
| `fletch make job <module> <name>` | Quiver job type and handler registered in `modules/<module>/jobs.go` |
| `fletch make command <name>` | Custom app CLI command in `commands/<name>.go` |
| `fletch make policy <module> <name>` | Authorization policy type in `modules/<module>/policy.go` |
| `fletch make migration <name> [--sql]` | Blank SQL migration in `database/migrations/<timestamp>_<name>.sql` |
| `fletch make seeder <name>` | Database seeder in `database/seeders/<name>.go` |
| `fletch make email <name>` | `ui/emails/<name>.{go,crest}` (plus `ui/emails/layout.{go,crest}` on first run) |
| `fletch make auth [--social] [--passkeys]` | Full `modules/auth/` slice with sessions, throttling, verification, reset, magic links, TOTP, and optional OAuth/passkeys |

#### Ecosystem generators

These generators scaffold code wired to Fletch's standalone ecosystem modules (`sight`, `aikit`, and `domains`) and add the corresponding module to `go.mod` when needed.

| Command | Ecosystem module | Generates |
| --- | --- | --- |
| `fletch make resource <name> [--module m] [--table t] [--panel admin]` | `github.com/fletchhq/sight` | Sight admin resource over a Nock table, `sighttest` test, and `bootstrap/admin.go` (aliases: `sight`, `admin`) |
| `fletch make admin-page <name> [--module m] [--record <resource>]` | `github.com/fletchhq/sight` | Custom Sight Live page or per-record page (alias: `sight-page`) |
| `fletch make agent <name> [--module assistant]` | `github.com/fletchhq/aikit` | Agent constructor in `modules/<module>/agent_<name>.go` |
| `fletch make tool <name> [--module assistant]` | `github.com/fletchhq/aikit` | Typed tool with input/output structs in `modules/<module>/tool_<name>.go` |
| `fletch make eval <name> [--module assistant]` | `github.com/fletchhq/aikit` | Eval test in `modules/<module>/evals/<name>_eval_test.go` behind `//go:build eval` |
| `fletch make mcp-server <name> [--module assistant]` | `github.com/fletchhq/aikit` | MCP server handler in `modules/<module>/mcp_<name>.go` |
| `fletch make module domains` | `github.com/fletchhq/domains` | Custom domains module with table, store, verification jobs, TLS ask wiring, and admin resource |

After running an ecosystem generator that adds a dependency to `go.mod`, run `go mod tidy` followed by `fletch ax sync` to install that module's agent skills.

## Data, runtime, and utility commands

Fletch includes focused command groups for databases, queues, configuration, storage, routes, assets, tests, local TLS, and offline documentation.

| Command group | Subcommands and common usage |
| --- | --- |
| `fletch db` | `generate [name]`, `migrate`, `rollback`, `status`, `fresh`, `seed` — see [Nock Database Toolkit](/docs/data/nock) |
| `fletch jobs` | `list`, `stats`, `retry`, `cancel`, `pause`, `resume` — see [Background Jobs & Schedules](/docs/data/quiver) |
| `fletch config` | `show`, `check`, `env-example` — see [Layered Configuration](/docs/data/config) |
| `fletch credentials` | `init`, `edit`, `show` — manage encrypted `config/credentials.yaml.enc` |
| `fletch storage` | Inspect disks, list objects, verify signed URLs — see [File Storage](/docs/data/storage) |
| `fletch assets build` | `[--src resources] [--out public/dist]` — fingerprint, minify, compress, and write asset manifest |
| `fletch routes` | List registered routes; prints a `HOST` column when host groups exist (`--host <h>` filters through the matcher) |
| `fletch test` | `[--evals] [--baseline <file>] [--tolerance 0.05] [--json]` — see [Testing with Testkit](/docs/tooling/testing) |
| `fletch state plan` | Compare Live component state schemas before rolling deploys — see [Multi-Node Deployments](/docs/tooling/multi-node) |
| `fletch tls` | `trust`, `untrust`, `status`, `cert <host...>` — manage local dev CA and certificates |
| `fletch dns` / `link` / `proxy` | `dns setup\|teardown\|status`, `link`, `unlink`, `sites`, `proxy` — see [Dev Dashboard & Local HTTPS](/docs/tooling/dev-dashboard) |
| `fletch docs` | `list`, `show <topic>`, `search <query>`, `path` — offline docs pinned to your `go.mod` version |

## App CLI runner

Every compiled Fletch binary includes a built-in CLI powered by the stdlib-only `github.com/fletchhq/fletch/cli` package. Running `./myapp --help` exposes the built-in commands (`serve`, `migrate`, `work`, `routes`, `help`) along with any custom commands you register with `app.Command(...)` or place in `commands/`.

During development, the global `fletch` CLI proxies your app's custom commands transparently through a cached binary in `.fletch/bin/app` using its `--fletch-commands --json` manifest, so `./myapp my-task` and `fletch my-task` work the same way. Terminal styling respects `NO_COLOR` and non-TTY streams, and `--json` always emits unstyled machine-readable output.

## Static checks and diagnostic codes

Run `fletch check` locally and in CI to verify routes, authorization, templates, module boundaries, schema drift, OpenAPI freshness, host groups, and agent skills without booting the app.

```sh
fletch check
fletch check --json
fletch check --cold-plugins
```

Pass `--go=false` to skip `go vet` and generated template type-checks when you want only Fletch's fast AST checks. `fletch check` exits `1` when any `error`-severity diagnostic is reported and `0` when only warnings or zero diagnostics are found.

### Diagnostic code reference

| Code | Severity | Meaning |
| --- | --- | --- |
| `W0101` | error | Duplicate route name registered via `router.WithName` |
| `W0102` | error | Duplicate HTTP method and path pattern (per host group) |
| `W0103` | error | Invalid route pattern syntax |
| `W0104` | error | Overlapping route patterns the router cannot disambiguate |
| `W0201` | error | Typed input struct (binding tags or `Bind`) neither implements `Authorize` nor embeds `Public` |
| `W0207` | error | `Authorize` method unconditionally returns `nil` |
| `W0314` | warning | `.crest` form input with a `name` attribute matches payment card fields (PCI scope risk) |
| `W0343` | error | Crest element plugin output is non-deterministic across cold builds (`--cold-plugins`) |
| `W0401` | warning | Template or handler references an asset missing from `resources/` or manifest |
| `W0510` | error | Module boundary violation: one module imports another module's private schema or store symbols |
| `W0511` | error | Table ownership violation: a module queries a database table owned by another module |
| `W0512` | warning | Directory under `modules/` defines `module.go` but is not mounted in `bootstrap/` |
| `W0513` | warning | `schema.go` declares changes not yet captured in `database/migrations/snapshot.json` |
| `W0514` | warning | Checked-in `openapi.json` is out of date with route handlers and types |
| `W0515` | error | Invalid Nock `schema.go` declaration or unreadable `snapshot.json` |
| `W0516` | warning | Fletch-managed agent skill under `.agents/skills/` is stale, missing, or retired |
| `W0800` | error | Invalid or ambiguous `Host(...)` pattern |
| `W0801` | warning | Non-infrastructure route registered on the root router while host fallthrough is enabled |
| `W0802` | error | `/_fletch/tls/ask` (or `domains.AskHandler` from `github.com/fletchhq/domains`) registered inside a `Host(...)` group |
| `W0803` | error | `domains.AskHandler` (from `github.com/fletchhq/domains`) called without `WithAskToken` or `WithAskPeers` |
| `W0804` | warning | Live handler in a multi-host app created without `live.WithHostBinding()` |

> [!DIAGNOSTIC]
> `W0201` fires when a request input struct binds user data without declaring authorization rules. Either implement `Authorize(ctx context.Context) error` on the input struct or embed `router.Public` if the endpoint is intentionally unauthenticated.

## Agent experience (AX) and MCP

Fletch exposes structured metadata about your running or compiled application so coding agents do not have to guess route paths, table columns, or configuration keys by grepping files.

### Inspecting the app with `fletch ax inspect`

Query your app's routes, host groups, mounted modules, Nock schema, OpenAPI spec, config report, or custom commands as JSON.

```sh
fletch ax inspect --json
fletch ax inspect routes --json
fletch ax inspect modules --json
fletch ax inspect hosts --json
fletch ax inspect schema --json
fletch ax inspect config --json
```

When `fletch dev` is running, runtime inspection endpoints also expose live state, queries, and job summaries without restarting your app.

### Running the MCP server

`fletch mcp` runs a stdio Model Context Protocol (MCP) server for the current app. `fletch new` and `fletch ax sync` register it automatically in `.mcp.json` under the server name `"fletch"`.

```json
{
  "mcpServers": {
    "fletch": {
      "command": "fletch",
      "args": ["mcp"]
    }
  }
}
```

Through the `"fletch"` MCP server, agents can inspect routes, modules, schemas, config, and diagnostics, and call `docs_search` against the offline BM25 index (`.fletch/docs.index.json`) covering the exact Fletch and `github.com/fletchhq/*` ecosystem module versions pinned in your `go.mod`.

## Agent skills

Fletch ships version-matched coding agent instructions and modular topic skills so agents follow the exact APIs in your `go.mod` rather than relying on stale training data.

### Initializing and syncing with `fletch ax init` and `fletch ax sync`

Run `fletch ax init` once in an interactive terminal to choose which coding agents your team uses, or run `fletch ax sync` non-interactively (including after upgrading Fletch or adding ecosystem modules).

```sh
fletch ax init
fletch ax sync --agents=claude,cursor
```

Supported `--agents` values are `claude`, `cursor`, `codex`, `gemini`, `vscode`, and `opencode`. Your selection is stored in `.fletch/ax.json`, so subsequent plain `fletch ax sync` runs repeat the same targets.

`fletch ax sync` manages these files:

- **`AGENTS.md`:** Updates only the marker-delimited block (`<!-- fletch:begin v0.3.0 -->` through `<!-- fletch:end -->`, capped at 150 lines) and preserves everything you write outside those markers. `fletch ax sync` never writes a `CLAUDE.md` file.
- **`.agents/skills/<name>/SKILL.md`:** Writes core Fletch topic skills plus skills bundled with every `github.com/fletchhq/*` ecosystem module resolved by `go.mod` (`sight`, `aikit`, `domains`, `tally`). When your app can be inspected, generated skills include your app's own Crest elements and image presets.
- **Per-agent configs:** Mirrors skills to `.claude/skills/` for `claude`, updates `.mcp.json`, and writes agent-specific config for selected tools (`.cursor/rules/fletch.mdc`, `.codex/config.toml`, `.gemini/settings.json`, `.vscode/mcp.json`, `opencode.json`).
- **Project guidelines and custom skills:** Merges `.ai/guidelines/*.md` into `AGENTS.md` (spilling overflow into an `app-guidelines` skill), copies custom `.ai/skills/`, updates the `.ai/rules` index, and rebuilds `.fletch/docs.index.json`.

Every Fletch-managed skill carries a `fletch:managed` marker. When you upgrade Fletch or add/remove an ecosystem module, `fletch ax sync` (and `fletch upgrade`) rewrites managed skills in place and prunes retired ones. Custom skill directories under `.agents/skills/` without the `fletch:managed` marker are never modified or deleted.

### Detecting skill drift (`W0516`)

`fletch check` compares installed managed skills under `.agents/skills/*/SKILL.md` against your `go.mod` Fletch version and ecosystem modules. If any managed skill is stale, missing, or left behind after removing a module, `fletch check` emits warning `W0516`:

```text
.agents/skills/nock/SKILL.md:1:1: warning W0516: Fletch-managed skill "nock" is out of date with this app's Fletch version
	hint: run fletch ax sync (or fletch upgrade) to rewrite the Fletch-managed skills
```

Apps with no managed skills under `.agents/skills/` skip the `W0516` check.
