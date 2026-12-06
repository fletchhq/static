---
title: 'Ecosystem Overview'
description: 'Seven standalone Go modules under github.com/fletchhq for admin panels, billing, AI, custom domains, feature flags, search, and production telemetry.'
seoTitle: 'Fletch Ecosystem Overview — Standalone Go Modules'
ogTitle: 'Fletch Ecosystem'
ogSubtitle: 'Seven standalone Go packages for admin panels, billing, AI, domains, flags, search, and telemetry.'
ogImageAlt: 'Fletch Ecosystem documentation card listing seven standalone Go packages under github.com/fletchhq.'
packages: ['github.com/fletchhq/sight', 'github.com/fletchhq/tally', 'github.com/fletchhq/aikit']
offline: ''
---

The Fletch ecosystem ships seven standalone Go repositories under `github.com/fletchhq/*`. Every package builds with `CGO_ENABLED=0`, requires no Node toolchain, and works inside a Fletch app or any plain Go service.

## Introduction

Keeping admin panels, billing, AI, custom domains, feature flags, full-text search, and telemetry outside `github.com/fletchhq/fletch` keeps the core framework small. Each repository tags releases on its own schedule, and your `go.mod` only tracks the capabilities you import.

Six of the seven root packages depend only on the Go standard library or Fletch leaf modules. The one exception is `github.com/fletchhq/domains`, which uses `golang.org/x/net` (with `golang.org/x/text` indirectly) for public-suffix and IDNA host handling.

How optional adapters are packaged depends on the size of each library's dependency tree:

- **Multi-module repositories (`tally` and `aikit`):** Tally ships 7 Go modules and AI Kit ships 13 Go modules. Provider drivers, database stores, queue bindings, and UI adapters live in separate submodules so your binary never pulls in vendor SDKs or OpenTelemetry unless you import them.
- **Single-module repositories (`sight`, `domains`, `flags`, `search`, and `pulse`):** Storage adapters (`*/nock`), queue bindings (`*/quiver`), and companion plugins (`sight/quiversight`, `sight/richtext`, `pulse/pulsesight`) live as sub-packages inside the root module. Go only compiles and links the packages you actually import.

> [!NOTE]
> Current releases: `sight` is at **`v0.3.0`**. `tally`, `aikit`, `domains`, `flags`, `search`, and `pulse` are at **`v0.1.0`**.

## Packages at a glance

Each package is usable on its own or wired into a Fletch app's Nock database, Quiver queue, and Sight admin panel.

| Package | Version | Focus | Install | Docs |
| --- | --- | --- | --- | --- |
| **Sight** | `v0.3.0` | Typed Go admin panels, form sections, rich text editor, Quiver job controls, RBAC, audit logs, plugins | `go get github.com/fletchhq/sight@v0.3.0` | [Sight](/docs/ecosystem/sight) |
| **Tally** | `v0.1.0` | 7-module billing toolkit, pure-Go Stripe and Paddle drivers, credits ledger, PCI SAQ A portal, Sight plugin | `go get github.com/fletchhq/tally@v0.1.0` | [Tally](/docs/ecosystem/tally) |
| **AI Kit** | `v0.1.0` | 13-module Go AI SDK, streaming, tool calling, stateful agents, stdlib MCP, chat bots, 5 provider drivers | `go get github.com/fletchhq/aikit@v0.1.0` | [AI Kit](/docs/ecosystem/aikit) |
| **Domains** | `v0.1.0` | Multi-tenant custom domains, LRU host cache, `_fletch-verify` DNS verification, Caddy on-demand TLS | `go get github.com/fletchhq/domains@v0.1.0` | [Domains](/docs/ecosystem/domains) |
| **Flags** | `v0.1.0` | Typed feature flags (`Define[V]`, `DefineBool`), scoped overrides, percentage rollouts, route gates | `go get github.com/fletchhq/flags@v0.1.0` | [Flags](/docs/ecosystem/flags) |
| **Search** | `v0.1.0` | `Engine` and `Index` full-text search over SQLite FTS5, Postgres `tsvector`, and Meilisearch | `go get github.com/fletchhq/search@v0.1.0` | [Search](/docs/ecosystem/search) |
| **Pulse** | `v0.1.0` | Opt-in telemetry `Recorder`, 16-bin latency `Histogram`, `nock` rollups, `sight.Plugin` UI | `go get github.com/fletchhq/pulse@v0.1.0` | [Pulse](/docs/ecosystem/pulse) |

## Automatic docs and skills discovery

Every `github.com/fletchhq/*` module embeds its own `docs/*.md` guides and `skills/*/SKILL.md` files. After you add an ecosystem package to `go.mod`, run the CLI sync commands to make those docs available locally and to coding agents:

```sh
fletch ax sync
fletch docs
```

No extra configuration is required. `fletch ax sync` pulls embedded skills from every Fletch ecosystem dependency in `go.mod`, and `fletch docs` indexes their offline documentation alongside your app's own docs.
