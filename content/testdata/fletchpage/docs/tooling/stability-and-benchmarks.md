---
title: "Stability & benchmarks"
description: "Fletch v0.3.0 TechEmpower throughput and latency benchmarks against net/http, fasthttp, and silverlining, plus frozen interfaces and semver guarantees."
seoTitle: "Stability and benchmarks · Fletch"
ogTitle: "Stability and benchmarks"
ogSubtitle: "v0.3.0 TechEmpower benchmarks, latency percentiles, and frozen API contracts."
ogImageAlt: 'Fletch docs card "Stability and benchmarks": v0.3.0 TechEmpower throughput, latency percentiles, and API stability.'
package: "github.com/fletchhq/fletch"
packages:
  - "github.com/fletchhq/fletch"
  - "github.com/fletchhq/fletch/httpengine"
---

Fletch `v0.3.0` pairs zero-CGO pure-Go portability with high-throughput HTTP/1.1, JSON, and PostgreSQL performance, backed by frozen plugin and subsystem contracts. This page reports current TechEmpower benchmark numbers against standard Go HTTP servers, explains how to reproduce them locally, and defines Fletch's API stability guarantees.

## TechEmpower benchmarks (`v0.3.0`)

Across the seven TechEmpower Framework Benchmarks workloads, Fletch `v0.3.0` is compared against `fasthttp`, Go's standard `net/http`, `silverlining`, and `silverlining-prefork`. All measurements use `fletch.WithFastServer` with `CGO_ENABLED=0`.

### Throughput (req/s)

Each cell shows the median requests per second across 3 rounds (256 connections, 2s warmup, 5s measured, 0 errors across all 126 runs). Percentages show Fletch relative to each server.

| Workload | Fletch | `fasthttp` | `net/http` | `silverlining` | `silverlining-prefork` |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plaintext (pipelined 16 deep) | `2,193,866` | `1,946,621` (`113%`) | `314,164` (`698%`) | `2,038,038` (`108%`) | `2,365,413` (`93%`) |
| JSON | `152,819` | `129,917` (`118%`) | `121,578` (`126%`) | `131,270` (`116%`) | `180,391` (`85%`) |
| Single DB query | `78,206` | `78,621` (`99%`) | `77,187` (`101%`) | `78,617` (`99%`) | `13,985` (`559%`) |
| Multiple queries (20) | `20,074` | `4,148` (`484%`) | `4,183` (`480%`) | `4,154` (`483%`) | `768` (`2,614%`) |
| Fortunes | `76,327` | `76,841` (`99%`) | `75,252` (`101%`) | `77,722` (`98%`) | `12,715` (`600%`) |
| Updates (20) | `14,992` | `4,000` (`375%`) | `3,998` (`375%`) | `3,986` (`376%`) | `717` (`2,092%`) |
| Cached queries (100) | `117,063` | `124,185` (`94%`) | `117,286` (`100%`) | `124,490` (`94%`) | `86,032` (`136%`) |

### Latency (p50 / p99, ms)

Median-round p50 and p99 latencies in milliseconds for Fletch, `fasthttp`, and `net/http`:

| Workload | Fletch (p50 / p99) | `fasthttp` (p50 / p99) | `net/http` (p50 / p99) |
| --- | ---: | ---: | ---: |
| Plaintext | `1.80 / 2.42` | `2.08 / 2.52` | `12.71 / 14.94` |
| JSON | `1.62 / 2.20` | `1.93 / 2.46` | `2.06 / 2.59` |
| Single DB query | `2.98 / 4.33` | `2.95 / 4.03` | `2.95 / 4.00` |
| Multiple queries (20) | `10.49 / 112.20` | `53.48 / 157.29` | `52.43 / 157.29` |
| Fortunes | `3.11 / 4.52` | `2.98 / 4.65` | `3.01 / 4.78` |
| Updates (20) | `14.42 / 116.39` | `55.57 / 159.38` | `55.05 / 159.38` |
| Cached queries (100) | `2.13 / 2.85` | `2.02 / 2.59` | `2.13 / 2.75` |

### What drives the throughput

Three features combine to produce these numbers without leaving typed Go handlers:

- **Opt-in fast HTTP engine (`fletch.WithFastServer`)**: parses HTTP/1.1 requests directly from connection buffers on `epoll`/`kqueue` event loops and flushes pipelined responses in batched writes, falling back to `net/http` for Live sockets, SSE, HTTP/2, and standard middleware.
- **Inline non-blocking routes (`(*router.Router).Inline()`) and generated JSON (`//fletch:json`)**: non-blocking typed routes run directly on the event loop, and `fletch gen` emits reflection-free `AppendJSON` serializers that write straight into the connection buffer.
- **Pipelined database batches (`nock.SendBatch`)**: multi-query reads and updates pipeline their `SELECT` statements over a single Postgres connection instead of waiting on 20 sequential network round trips.

See [Fast HTTP engine](/docs/web/fast-server) for how to enable `fletch.WithFastServer`, when to keep the default `net/http` server, and how `r.Inline()` and `//fletch:json` work.

### Methodology and hardware

- **Machine and runtime**: Apple M5 Pro (18 CPUs), Go 1.27.4 (`darwin/arm64`), `CGO_ENABLED=0`.
- **Database**: `postgres:17-alpine` in Docker on tmpfs, connection pool size 64 per server.
- **Concurrency and CPU split**: 256 connections, `GOMAXPROCS=8` for the server and `GOMAXPROCS=6` for the load generator, with remaining cores left for the Docker VM.
- **Rounds**: 3 rounds per server and workload (median reported), 2s warmup, 5s measured, 0 errors, 0 non-200 responses, and 0 malformed bodies across all 126 runs.
- **Batching note**: In Multiple queries (20) and Updates (20), Fletch sends the 20 `SELECT` statements as one pipelined `nock.SendBatch` (with a `Sync` after each `SELECT`), while the reference servers execute 20 sequential round trips. Those two rows reflect both server overhead and query batching.
- **Docker VM note**: On macOS, Postgres runs inside the Docker VM, so the VM network path bounds the single-query database workloads (`Single DB query` and `Fortunes`). All single-process servers plateau near ~78k req/s on those rows. `silverlining-prefork` spawns 18 processes (one per CPU), which raises CPU-bound plaintext and JSON throughput while reducing DB-backed throughput due to per-process pool contention.

### Reproducing locally

The benchmark suite lives in its own module under `bench/techempower` so third-party servers stay out of Fletch's dependency graph. You need Go, Docker (with `postgres:17-alpine`), and `curl`.

Run the full benchmark suite from the repository root:

```sh
cd bench/techempower && ./run.sh
```

Run a shorter subset comparing Fletch and `net/http`:

```sh
ROUNDS=1 DURATION=5s SERVERS="fletch nethttp" ./run.sh
```

Run the in-process microbenchmarks (no sockets, no database):

```sh
cd bench/techempower && GOWORK=off go test -run '^$' -bench . -benchmem .
```

## API stability and semantic versioning

Fletch freezes its core plugin API and subsystem contracts so third-party adapters and Crest element plugins keep compiling and running without breakage across releases.

### Frozen core contracts

The exported API of these packages is frozen against breaking changes. Additive changes (new functions, types, struct fields, or optional interfaces) are allowed; removing or changing an existing exported symbol, constant value, or interface method requires a major version bump.

| Package | Primary contracts |
| --- | --- |
| `crest/plugin` | `ElementPlugin`, `ElementSpec`, `AttrSpec`, `AttrType`, `Mode`, `BuildContext`, `Result`, `RuntimeCall`, `AssetSink`, `AssetRef`, `BuildCache`, `Key`, `Diagnostic`, `Fix`, `Severity` |
| `crest/ast` | `Node`, `Element`, `Attribute`, `TextNode`, `ExprNode`, `IfNode`, `ForNode`, `Pos`, `Error` |
| `assets` | `Resolver`, `Asset`, `Manifest`, `Description` |
| `assets/pipeline` | `Pipeline`, `Transformer`, `Input`, `Output`, `File`, `DevEvent` |
| `images` | `Service`, `Source`, `Processor`, `VariantStore`, `Authorizer`, `Prewarmer`, `Opener`, `Ref`, `Op`, `Preset`, `Picture`, `VariantKey` |
| `storage` | `Store`, `ObjectInfo`, `Description` |
| `cache` | `Cache`, `Description` |
| `quiver` | `Queue`, `Driver`, `Periodic`, `Spec`, `Observer`, `JobArgs`, `Job`, `RawJob`, `Handle`, `Enqueue`, `Schedule`, `Every` |
| `auth` | `Authenticator`, `SessionStore`, `Session`, `Description` |
| `pubsub` | `Broker`, `RawMessage`, `Message`, `Handler`, `Topic`, `TypedTopic`, `Publish`, `Subscribe`, `Bus` |
| `mail` | `Mailer`, `Message`, `Description` |
| `data` | `Describer`, `Observer`, context helpers (`WithDB`, `DB`), read-only transactions, and migrations |

The guarantee covers every exported type, field, struct tag, method, function, constant, and constructor in those packages (including built-in constructors such as `storage.Disk` and `cache.Memory`).

> [!NOTE]
> Always write struct literals of Fletch types with explicit field names (for example `mail.Message{To: to, Subject: subj}`). Additive releases may add new exported fields to structs, which breaks unkeyed positional literals.

### How frozen interfaces evolve

A frozen interface never gains a new required method, because doing so would break every external adapter implementing it. New capabilities are added as separate optional interfaces, checked with a type assertion at runtime:

```go
type Prewarmer interface {
	Prewarm(ctx context.Context, ref images.Ref, presets ...string) error
}

if pw, ok := svc.(images.Prewarmer); ok {
	err = pw.Prewarm(ctx, ref)
}
```

Core subsystems already follow this pattern:

- `images.Prewarmer` is implemented by local image services, while hosted CDNs generate variants on demand and omit it.
- `quiver.Periodic` is implemented by drivers that support recurring schedules; `quiver.Every` returns `ErrNoPeriodic` for drivers that do not.
- `data.Describer` is implemented by database handles from `data/sqlite` and `data/postgres`.

### Upgrade policy and surfaces outside the freeze

Fletch modules follow semantic versioning. Before `v1.0.0`, minor releases (`v0.x.0`) may refine higher-level APIs and CLI output while keeping the frozen subsystem contracts above compatible. Patch releases (`v0.3.x`) contain only bug and security fixes.

The following surfaces can evolve in minor releases, with changes noted in release notes:

- The Crest compiler and language server (`crest/tools`), and `fletch.plugins.go` build internals outside `crest/plugin`.
- `fletch` and `crest` CLI flags, terminal formatting, and additive fields in `fletch check --json`.
- The AX and MCP tool surface (`fletch inspect`, `fletch mcp`, generated `AGENTS.md`, and skills).
- The Live wire protocol, browser client runtime, and `/_fletch/*` internal endpoints (client and server ship together in the same module version).
- Tier 3 WASM islands (`live/wasm` and `fletch island`).
- The root `fletch` meta-module, `router`, `live`, `obs`, `testkit`, and standalone provider modules (`storage/s3`, `cache/redis`, `quiver/postgres`, `quiver/sqs`, and siblings), each versioned under its own Go module tag.
