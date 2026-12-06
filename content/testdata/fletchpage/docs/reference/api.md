---
title: "API Reference"
description: "Complete Go API reference for Fletch v0.3.0 core packages and all seven Fletch ecosystem modules, with direct pkg.go.dev links and package summaries."
seoTitle: "API reference · Fletch"
ogTitle: "API reference"
ogSubtitle: "Every core Fletch v0.3.0 package and ecosystem module on pkg.go.dev."
ogImageAlt: "Fletch docs card titled \"API reference\" linking core Fletch v0.3.0 packages and ecosystem modules to pkg.go.dev."
package: "github.com/fletchhq/fletch"
packages: ['github.com/fletchhq/fletch', 'github.com/fletchhq/sight', 'github.com/fletchhq/tally', 'github.com/fletchhq/aikit']
---

Every Fletch subsystem ships as a standalone Go module under `github.com/fletchhq/fletch`, alongside seven optional ecosystem repositories under `github.com/fletchhq/*`. You may wire them together through the root `fletch` package or import individual leaf modules such as `router`, `crest`, `nock`, or `quiver` in any Go service.

## Introduction

Generated Go API documentation for every public Fletch package lives on `pkg.go.dev`. Keeping symbol references there gives you clickable types, method sets, source links, and versioned snapshots that update automatically whenever a new release tag is published. The tables below map each public import path to its `pkg.go.dev` reference and its narrative guide on this site.

When you are working offline or prefer staying in the terminal, Go's built-in `go doc` prints the same package and symbol documentation directly from your local module cache. See [Offline `go doc` and `fletch docs`](#offline-go-doc-and-fletch-docs) below for quick lookup commands.

## Core Fletch (`github.com/fletchhq/fletch`, `v0.3.0`)

The `github.com/fletchhq/fletch` repository contains the framework root and its standalone subsystem modules, all tagged at `v0.3.0`. Each link below opens the package's full API documentation on `pkg.go.dev`.

### App & HTTP

The root application composition package, HTTP router, middleware, HTTP engine, assets, image pipeline, and pure-Go PDF writer.

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/fletch`](https://pkg.go.dev/github.com/fletchhq/fletch) | [Quickstart](/docs/getting-started/quickstart) | Composes standalone Fletch modules into an app with router, Crest elements, Live, assets, images, and pluggable defaults that need no external service. |
| [`github.com/fletchhq/fletch/router`](https://pkg.go.dev/github.com/fletchhq/fletch/router) | [Routing & auth](/docs/web/routing-and-auth) | Standalone HTTP router with per-method radix tree, pooled `Ctx` parameter capture, typed routes, and named URL building. |
| [`github.com/fletchhq/fletch/router/bindgen`](https://pkg.go.dev/github.com/fletchhq/fletch/router/bindgen) | [Forms & uploads](/docs/web/forms-and-uploads) | Generates `Bind` methods for router inputs from struct tags so typed routes bind requests without reflection. |
| [`github.com/fletchhq/fletch/router/cors`](https://pkg.go.dev/github.com/fletchhq/fletch/router/cors) | [Security & hardening](/docs/tooling/security) | Cross-Origin Resource Sharing middleware. |
| [`github.com/fletchhq/fletch/router/jsongen`](https://pkg.go.dev/github.com/fletchhq/fletch/router/jsongen) | [Fast server](/docs/web/fast-server) | Generates `AppendJSON` methods for `//fletch:json` types so JSON routes respond without `encoding/json` reflection. |
| [`github.com/fletchhq/fletch/router/ratelimit`](https://pkg.go.dev/github.com/fletchhq/fletch/router/ratelimit) | [Security & hardening](/docs/tooling/security) | Fixed-window HTTP rate limiting middleware with an in-memory default and a pluggable `Store` interface for multi-node setups. |
| [`github.com/fletchhq/fletch/router/ratelimit/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/router/ratelimit/postgres) | [Security & hardening](/docs/tooling/security) | `ratelimit.Store` backed by a Postgres table so multiple app instances share rate limits without Redis. |
| [`github.com/fletchhq/fletch/router/ratelimit/redis`](https://pkg.go.dev/github.com/fletchhq/fletch/router/ratelimit/redis) | [Security & hardening](/docs/tooling/security) | `ratelimit.Store` backed by Redis or Valkey for shared multi-instance rate limits. |
| [`github.com/fletchhq/fletch/router/secure`](https://pkg.go.dev/github.com/fletchhq/fletch/router/secure) | [Security & hardening](/docs/tooling/security) | Sets browser security headers: HSTS, `nosniff`, framing, referrer, permissions policy, and Content-Security-Policy with a per-request cryptographic nonce. |
| [`github.com/fletchhq/fletch/router/webhook`](https://pkg.go.dev/github.com/fletchhq/fletch/router/webhook) | [Security & hardening](/docs/tooling/security) | Signed webhook receiver with size-capped raw body reads, signature verification over exact bytes, and idempotent event deduplication. |
| [`github.com/fletchhq/fletch/httpengine`](https://pkg.go.dev/github.com/fletchhq/fletch/httpengine) | [Fast server](/docs/web/fast-server) | HTTP/1.1 and HTTP/2 server for `net/http` handlers with an allocation-free path for handlers written against its own `Context`. |
| [`github.com/fletchhq/fletch/assets`](https://pkg.go.dev/github.com/fletchhq/fletch/assets) | [Assets & images](/docs/web/assets-and-images) | Runtime half of Fletch's asset pipeline: maps logical asset names to fingerprinted URLs and serves built files. |
| [`github.com/fletchhq/fletch/assets/pipeline`](https://pkg.go.dev/github.com/fletchhq/fletch/assets/pipeline) | [Assets & images](/docs/web/assets-and-images) | Build half of Fletch's asset pipeline: interfaces the CLI drives to turn source assets into fingerprinted, compressed output and a manifest. |
| [`github.com/fletchhq/fletch/images`](https://pkg.go.dev/github.com/fletchhq/fletch/images) | [Assets & images](/docs/web/assets-and-images) | Image pipeline interfaces: original references, presets, `Processor` and `VariantStore` behind a `Service`, and inspection metadata. |
| [`github.com/fletchhq/fletch/images/prewarm`](https://pkg.go.dev/github.com/fletchhq/fletch/images/prewarm) | [Assets & images](/docs/web/assets-and-images) | Generates image variants in a Quiver background job so the first visitor after an upload does not wait for encodes. |
| [`github.com/fletchhq/fletch/images/vips`](https://pkg.go.dev/github.com/fletchhq/fletch/images/vips) | [Assets & images](/docs/web/assets-and-images) | `images.Processor` backed by libvips. |
| [`github.com/fletchhq/fletch/pdf`](https://pkg.go.dev/github.com/fletchhq/fletch/pdf) | [PDF generation](/docs/web/pdf) | Pure-Go PDF 1.4 writer supporting flowing text with word wrap, headings, rules, multi-page tables, page numbers, and document metadata. |

### Templates & Live UI

Crest template runtime and compiler tools, built-in Crest elements, Live WebSocket views, TinyGo islands, and the Alpine.js bridge.

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/fletch/crest`](https://pkg.go.dev/github.com/fletchhq/fletch/crest) | [Crest templates](/docs/web/crest-templates) | Runtime for Crest templates: the `Component` contract, HTML escaping, and render-time asset URL hooks. |
| [`github.com/fletchhq/fletch/crest/ast`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/ast) | [Crest templates](/docs/web/crest-templates) | Syntax tree, lexer, and error-tolerant parser for `.crest` files. |
| [`github.com/fletchhq/fletch/crest/plugin`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/plugin) | [Crest plugins](/docs/web/crest-plugins) | Public extension API of the Crest compiler for custom elements. |
| [`github.com/fletchhq/fletch/crest/slot`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/slot) | [Live components](/docs/web/live-components) | Rendered-tree types produced by Crest-generated views and consumed by Live: statics tables, slot kinds, change tracking, handler refs, and signals. |
| [`github.com/fletchhq/fletch/crest/tools/cmd/crest`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/tools/cmd/crest) | [Crest templates](/docs/web/crest-templates) | Standalone `crest` command that generates Go from `.crest` templates. |
| [`github.com/fletchhq/fletch/crest/tools/compiler`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/tools/compiler) | [Crest templates](/docs/web/crest-templates) | Compiles `.crest` templates into Go (`Render` for server HTML and `RenderSlots` for Live) with statics tables, fingerprints, handler refs, and source maps. |
| [`github.com/fletchhq/fletch/crest/tools/compilerhost`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/tools/compilerhost) | [Crest plugins](/docs/web/crest-plugins) | Plugin build host `main` for a compiler binary built from a build-tagged plugin list (`crest.plugins.go` or `fletch.plugins.go`). |
| [`github.com/fletchhq/fletch/crest/tools/lsp`](https://pkg.go.dev/github.com/fletchhq/fletch/crest/tools/lsp) | [Crest templates](/docs/web/crest-templates) | Crest language server proxying `gopls`, mapping `.crest` files to `_crest.go` with completion, hover, and plugin element diagnostics. |
| [`github.com/fletchhq/fletch/elements/alpine`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/alpine) | [Alpine & Live](/docs/web/alpine-and-live) | Built-in `<f:alpine />` Crest element plugin. |
| [`github.com/fletchhq/fletch/elements/alpine/rt`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/alpine/rt) | [Alpine & Live](/docs/web/alpine-and-live) | Request-time runtime renderer for `<f:alpine />`. |
| [`github.com/fletchhq/fletch/elements/csrf`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/csrf) | [Forms & uploads](/docs/web/forms-and-uploads) | Built-in `<f:csrf />` Crest element plugin. |
| [`github.com/fletchhq/fletch/elements/csrf/rt`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/csrf/rt) | [Forms & uploads](/docs/web/forms-and-uploads) | Request-time runtime renderer for `<f:csrf />`. |
| [`github.com/fletchhq/fletch/elements/icon`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/icon) | [Crest templates](/docs/web/crest-templates) | Built-in `<f:icon>` Crest element plugin. |
| [`github.com/fletchhq/fletch/elements/icon/iconset`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/icon/iconset) | [Crest templates](/docs/web/crest-templates) | Renders `<f:icon>` SVGs from registered icon sets. |
| [`github.com/fletchhq/fletch/elements/img`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/img) | [Assets & images](/docs/web/assets-and-images) | Built-in `<f:img>` Crest element plugin. |
| [`github.com/fletchhq/fletch/elements/img/rt`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/img/rt) | [Assets & images](/docs/web/assets-and-images) | Runtime renderer for `<f:img>` elements whose attributes are only known at render time. |
| [`github.com/fletchhq/fletch/elements/markdown`](https://pkg.go.dev/github.com/fletchhq/fletch/elements/markdown) | [Crest templates](/docs/web/crest-templates) | Built-in `<f:markdown>` Crest element plugin. |
| [`github.com/fletchhq/fletch/live`](https://pkg.go.dev/github.com/fletchhq/fletch/live) | [Live components](/docs/web/live-components) | Drives Crest views over a WebSocket or SSE connection with server-managed state and diff patching. |
| [`github.com/fletchhq/fletch/live/client`](https://pkg.go.dev/github.com/fletchhq/fletch/live/client) | [Live components](/docs/web/live-components) | Embeds the Live browser runtime: socket and recovery, frame decoder, anchor patcher, and signal store with opcode interpreter. |
| [`github.com/fletchhq/fletch/live/wasm`](https://pkg.go.dev/github.com/fletchhq/fletch/live/wasm) | [Live components](/docs/web/live-components) | SDK for Tier 3 islands: Go code compiled with TinyGo that reads and writes signals through linear memory. |
| [`github.com/fletchhq/fletch/alpine`](https://pkg.go.dev/github.com/fletchhq/fletch/alpine) | [Alpine & Live](/docs/web/alpine-and-live) | Serves Alpine.js 3 and the `$fletch` plugin connecting Alpine components to the nearest Live root. |

### Data & Infrastructure

Database access, migrations, background jobs, pub/sub messaging, caching, object storage, outbound email, and layered configuration.

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/fletch/nock`](https://pkg.go.dev/github.com/fletchhq/fletch/nock) | [Nock database](/docs/data/nock) | Standalone pure-Go database toolkit: compile-time-typed SQL builder, plain-struct scanning, transactions, and explicit relation preloading over `database/sql`. |
| [`github.com/fletchhq/fletch/nock/schema`](https://pkg.go.dev/github.com/fletchhq/fletch/nock/schema) | [Nock database](/docs/data/nock) | Declarative Go table DSL for defining module schemas. |
| [`github.com/fletchhq/fletch/nock/diff`](https://pkg.go.dev/github.com/fletchhq/fletch/nock/diff) | [Nock database](/docs/data/nock) | Reads Nock schema files as Go source, orders tables by foreign key, tracks `snapshot.json`, and generates SQL migration diffs. |
| [`github.com/fletchhq/fletch/nock/gen`](https://pkg.go.dev/github.com/fletchhq/fletch/nock/gen) | [Nock database](/docs/data/nock) | Writes `schema_gen.go` per module with `Row`, `New`, and `Patch` structs, typed column descriptors, and foreign-key relations. |
| [`github.com/fletchhq/fletch/nock/migrate`](https://pkg.go.dev/github.com/fletchhq/fletch/nock/migrate) | [Nock database](/docs/data/nock) | Nock's built-in pure-Go SQL migrator. |
| [`github.com/fletchhq/fletch/nock/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/nock/postgres) | [Nock database](/docs/data/nock) | Opens PostgreSQL for Nock on a native `pgx/v5` pool with a `database/sql` view, normalized constraint errors, and query observer tracing. |
| [`github.com/fletchhq/fletch/nock/sqlite`](https://pkg.go.dev/github.com/fletchhq/fletch/nock/sqlite) | [Nock database](/docs/data/nock) | Opens SQLite for Nock with pure-Go `modernc.org/sqlite` (`CGO_ENABLED=0`), normalized constraint errors, and query observer tracing. |
| [`github.com/fletchhq/fletch/data`](https://pkg.go.dev/github.com/fletchhq/fletch/data) | [Nock database](/docs/data/nock) | Thin database helpers: carrying `*sql.DB` in context, read-only transactions, and directory migrations. |
| [`github.com/fletchhq/fletch/data/migrate`](https://pkg.go.dev/github.com/fletchhq/fletch/data/migrate) | [Nock database](/docs/data/nock) | Runs external migration and query-generation tools (Atlas and Bob) when an app delegates outside Nock. |
| [`github.com/fletchhq/fletch/data/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/data/postgres) | [Nock database](/docs/data/nock) | Opens PostgreSQL databases with the pure-Go `pgx` stdlib driver and describes connections with credentials redacted. |
| [`github.com/fletchhq/fletch/data/sqlite`](https://pkg.go.dev/github.com/fletchhq/fletch/data/sqlite) | [Nock database](/docs/data/nock) | Opens SQLite databases with pure-Go `modernc.org/sqlite` (`CGO_ENABLED=0`) and clones migrated templates per test. |
| [`github.com/fletchhq/fletch/quiver`](https://pkg.go.dev/github.com/fletchhq/fletch/quiver) | [Quiver jobs](/docs/data/quiver) | Background job system with typed jobs and workers, retries with backoff, discard and snooze, named queues, priorities, and unique or transactional enqueues. |
| [`github.com/fletchhq/fletch/quiver/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/quiver/postgres) | [Quiver jobs](/docs/data/quiver) | Native Postgres `quiver.Driver` on a `pgx/v5` pool. |
| [`github.com/fletchhq/fletch/quiver/sqlite`](https://pkg.go.dev/github.com/fletchhq/fletch/quiver/sqlite) | [Quiver jobs](/docs/data/quiver) | SQLite-backed `quiver.Driver` over an app-supplied `*sql.DB`. |
| [`github.com/fletchhq/fletch/quiver/sqs`](https://pkg.go.dev/github.com/fletchhq/fletch/quiver/sqs) | [Quiver jobs](/docs/data/quiver) | Amazon SQS `quiver.Driver` built on `aws-sdk-go-v2` so core `quiver` stays stdlib-only. |
| [`github.com/fletchhq/fletch/quiver/goqite`](https://pkg.go.dev/github.com/fletchhq/fletch/quiver/goqite) | [Quiver jobs](/docs/data/quiver) | Compatibility alias for the former name of `quiver/sqlite`. |
| [`github.com/fletchhq/fletch/pubsub`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub) | [PubSub](/docs/data/pubsub) | In-app message bus contract with a default in-process implementation. |
| [`github.com/fletchhq/fletch/pubsub/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub/postgres) | [PubSub](/docs/data/pubsub) | `pubsub.Broker` backed by Postgres. |
| [`github.com/fletchhq/fletch/pubsub/nats`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub/nats) | [PubSub](/docs/data/pubsub) | `pubsub.Broker` backed by NATS JetStream. |
| [`github.com/fletchhq/fletch/pubsub/redis`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub/redis) | [PubSub](/docs/data/pubsub) | `pubsub.Broker` backed by Redis. |
| [`github.com/fletchhq/fletch/pubsub/sns`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub/sns) | [PubSub](/docs/data/pubsub) | `pubsub.Broker` backed by Amazon SNS. |
| [`github.com/fletchhq/fletch/pubsub/pgnotify`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub/pgnotify) | [PubSub](/docs/data/pubsub) | Compatibility alias for the former name of `pubsub/postgres`. |
| [`github.com/fletchhq/fletch/cache`](https://pkg.go.dev/github.com/fletchhq/fletch/cache) | [Cache](/docs/data/cache) | Byte cache contract with a bounded in-process LRU and a table-backed store over an app-supplied `*sql.DB`. |
| [`github.com/fletchhq/fletch/cache/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/cache/postgres) | [Cache](/docs/data/cache) | `cache.Cache` backed by a Postgres table for apps that want a shared cache without Redis. |
| [`github.com/fletchhq/fletch/cache/redis`](https://pkg.go.dev/github.com/fletchhq/fletch/cache/redis) | [Cache](/docs/data/cache) | `cache.Cache` backed by Redis or Valkey. |
| [`github.com/fletchhq/fletch/storage`](https://pkg.go.dev/github.com/fletchhq/fletch/storage) | [Storage](/docs/data/storage) | Object storage contract: keyed blob store with local disk and in-memory implementations. |
| [`github.com/fletchhq/fletch/storage/s3`](https://pkg.go.dev/github.com/fletchhq/fletch/storage/s3) | [Storage](/docs/data/storage) | `storage.Store` for Amazon S3 and S3-compatible services such as Cloudflare R2 and MinIO. |
| [`github.com/fletchhq/fletch/storage/blob`](https://pkg.go.dev/github.com/fletchhq/fletch/storage/blob) | [Storage](/docs/data/storage) | Records uploaded files in a `storage.Manager` disk and links their metadata and attachments through a SQL repository. |
| [`github.com/fletchhq/fletch/storage/variants`](https://pkg.go.dev/github.com/fletchhq/fletch/storage/variants) | [Storage](/docs/data/storage) | Creates resized copies of stored images in pure Go, caches them under content-addressed keys, and serves them via HMAC-signed URLs. |
| [`github.com/fletchhq/fletch/mail`](https://pkg.go.dev/github.com/fletchhq/fletch/mail) | [Emails & mailers](/docs/web/emails-and-mailers) | Outbound email contract with an in-process outbox for development and tests and an SMTP sender. |
| [`github.com/fletchhq/fletch/mail/postmark`](https://pkg.go.dev/github.com/fletchhq/fletch/mail/postmark) | [Emails & mailers](/docs/web/emails-and-mailers) | `mail.Mailer` that sends through the Postmark HTTP API. |
| [`github.com/fletchhq/fletch/mail/resend`](https://pkg.go.dev/github.com/fletchhq/fletch/mail/resend) | [Emails & mailers](/docs/web/emails-and-mailers) | `mail.Mailer` that sends through the Resend HTTP API. |
| [`github.com/fletchhq/fletch/mail/ses`](https://pkg.go.dev/github.com/fletchhq/fletch/mail/ses) | [Emails & mailers](/docs/web/emails-and-mailers) | `mail.Mailer` that sends through the Amazon SES v2 HTTP API. |
| [`github.com/fletchhq/fletch/config`](https://pkg.go.dev/github.com/fletchhq/fletch/config) | [Configuration](/docs/data/config) | Loads layered, typed application configuration into a Go struct and records where every value came from. |
| [`github.com/fletchhq/fletch/config/aws`](https://pkg.go.dev/github.com/fletchhq/fletch/config/aws) | [Configuration](/docs/data/config) | `config.Provider` implementations backed by AWS SSM Parameter Store and AWS Secrets Manager. |

### Auth & Security

Sessions, passwords, API keys, JWTs, OAuth 2.0, OpenID Connect, passkeys, TOTP, RBAC, and signed or encrypted tokens.

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/fletch/auth`](https://pkg.go.dev/github.com/fletchhq/fletch/auth) | [Routing & auth](/docs/web/routing-and-auth) | Authentication toolkit: session stores, signed session cookies, Argon2id password hashing, cross-origin protection, and request-context helpers. |
| [`github.com/fletchhq/fletch/auth/apikey`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/apikey) | [Routing & auth](/docs/web/routing-and-auth) | Issues and verifies prefixed API keys. |
| [`github.com/fletchhq/fletch/auth/flash`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/flash) | [Routing & auth](/docs/web/routing-and-auth) | Carries one-time messages across a redirect in a short-lived, HMAC-SHA256 signed cookie. |
| [`github.com/fletchhq/fletch/auth/handoff`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/handoff) | [Hosting](/docs/web/hosting) | Moves a signed-in user from a central platform host to another host the app serves, such as a customer's custom domain. |
| [`github.com/fletchhq/fletch/auth/jwt`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/jwt) | [Routing & auth](/docs/web/routing-and-auth) | Signs and verifies JWTs (HS256, RS256, ES256, EdDSA, and post-quantum ML-DSA-44/65/87), fetches and rotates JWKS keys, and issues access and refresh tokens. |
| [`github.com/fletchhq/fletch/auth/oauth`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/oauth) | [Routing & auth](/docs/web/routing-and-auth) | OAuth 2.0 authorization code client with PKCE (S256) and built-in providers for Google, GitHub, Apple, Discord, Microsoft, Slack, X, LinkedIn, GitLab, Facebook, and OIDC issuers. |
| [`github.com/fletchhq/fletch/auth/oidc`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/oidc) | [Routing & auth](/docs/web/routing-and-auth) | OpenID Connect relying party with PKCE authorization code flow and JWKS ID-token verification (RS256, ES256, and ML-DSA-44/65/87). |
| [`github.com/fletchhq/fletch/auth/passkey`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/passkey) | [Routing & auth](/docs/web/routing-and-auth) | Server-side WebAuthn Level 3 registration and authentication ceremonies for passkeys and security keys. |
| [`github.com/fletchhq/fletch/auth/rbac`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/rbac) | [Routing & auth](/docs/web/routing-and-auth) | Role-based access control with role inheritance and optional per-resource ownership policies. |
| [`github.com/fletchhq/fletch/auth/redis`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/redis) | [Multi-node](/docs/tooling/multi-node) | `auth.SessionStore` backed by Redis or Valkey. |
| [`github.com/fletchhq/fletch/auth/seal`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/seal) | [Security & hardening](/docs/tooling/security) | Creates and opens encrypted, expiring tokens for invite, unsubscribe, and password-reset links. |
| [`github.com/fletchhq/fletch/auth/signedurl`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/signedurl) | [Security & hardening](/docs/tooling/security) | Creates and verifies HMAC-SHA256 signed, expiring URLs for email verification and one-click action links. |
| [`github.com/fletchhq/fletch/auth/totp`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/totp) | [Routing & auth](/docs/web/routing-and-auth) | RFC 6238 time-based one-time passwords for two-factor sign-in: secret generation, `otpauth://` URIs with SVG QR codes, and clock-skew verification. |
| [`github.com/fletchhq/fletch/auth/totp/qr`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/totp/qr) | [Routing & auth](/docs/web/routing-and-auth) | Encodes text as a QR Code (ISO/IEC 18004, byte mode, versions 1 to 40) and renders it as SVG. |

### Observability & Testing

OpenTelemetry tracing, Prometheus metrics, append-only audit trails, the in-process app test harness, and driver conformance suites.

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/fletch/obs`](https://pkg.go.dev/github.com/fletchhq/fletch/obs) | [Observability & audit](/docs/tooling/observability) | OpenTelemetry spans for HTTP, Live, Quiver, and SQL correlated through context, plus Prometheus metrics and PHI redaction helpers. |
| [`github.com/fletchhq/fletch/audit`](https://pkg.go.dev/github.com/fletchhq/fletch/audit) | [Observability & audit](/docs/tooling/observability) | Audit trail contract recording who performed an action on which resource and with what outcome. |
| [`github.com/fletchhq/fletch/audit/postgres`](https://pkg.go.dev/github.com/fletchhq/fletch/audit/postgres) | [Observability & audit](/docs/tooling/observability) | `audit.Recorder` backed by an append-only Postgres table. |
| [`github.com/fletchhq/fletch/testkit`](https://pkg.go.dev/github.com/fletchhq/fletch/testkit) | [Testing](/docs/tooling/testing) | In-process Fletch test harness for HTTP requests, Live components, databases, and virtual clocks. |
| [`github.com/fletchhq/fletch/auth/authtest`](https://pkg.go.dev/github.com/fletchhq/fletch/auth/authtest) | [Testing](/docs/tooling/testing) | Conformance suite every `auth.SessionStore` must pass. |
| [`github.com/fletchhq/fletch/cache/cachetest`](https://pkg.go.dev/github.com/fletchhq/fletch/cache/cachetest) | [Cache](/docs/data/cache) | Conformance suite every `cache.Cache` must pass. |
| [`github.com/fletchhq/fletch/images/imagestest`](https://pkg.go.dev/github.com/fletchhq/fletch/images/imagestest) | [Assets & images](/docs/web/assets-and-images) | Conformance suite for image providers. |
| [`github.com/fletchhq/fletch/mail/mailtest`](https://pkg.go.dev/github.com/fletchhq/fletch/mail/mailtest) | [Emails & mailers](/docs/web/emails-and-mailers) | Conformance suite every `mail.Mailer` must pass. |
| [`github.com/fletchhq/fletch/pubsub/pubsubtest`](https://pkg.go.dev/github.com/fletchhq/fletch/pubsub/pubsubtest) | [PubSub](/docs/data/pubsub) | Conformance suite every `pubsub.Broker` must pass. |
| [`github.com/fletchhq/fletch/quiver/quivertest`](https://pkg.go.dev/github.com/fletchhq/fletch/quiver/quivertest) | [Quiver jobs](/docs/data/quiver) | Contract suite every `quiver.Driver` must pass, plus a virtual clock for deterministic job tests. |
| [`github.com/fletchhq/fletch/storage/storagetest`](https://pkg.go.dev/github.com/fletchhq/fletch/storage/storagetest) | [Storage](/docs/data/storage) | Conformance suite every `storage.Store` must pass. |

### CLI & AX

The `fletch` CLI, app command runner, Agent Experience diagnostics and inspection schema, local dev HTTPS, and embedded docs and skills.

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/fletch/ax`](https://pkg.go.dev/github.com/fletchhq/fletch/ax) | [CLI, diagnostics & AX](/docs/tooling/cli-and-ax) | Agent experience layer: unified diagnostic format, `fletch ax inspect` document schema, and runtime app registry. |
| [`github.com/fletchhq/fletch/cli`](https://pkg.go.dev/github.com/fletchhq/fletch/cli) | [CLI, diagnostics & AX](/docs/tooling/cli-and-ax) | Small command runner over standard-library `flag` with per-command help and a JSON command manifest. |
| [`github.com/fletchhq/fletch/cmd/fletch`](https://pkg.go.dev/github.com/fletchhq/fletch/cmd/fletch) | [CLI, diagnostics & AX](/docs/tooling/cli-and-ax) | Main entry point for the `fletch` CLI binary. |
| [`github.com/fletchhq/fletch/cmd/fletchbuild`](https://pkg.go.dev/github.com/fletchhq/fletch/cmd/fletchbuild) | [Crest plugins](/docs/web/crest-plugins) | Main entry point for an app's custom Crest compiler binary. |
| [`github.com/fletchhq/fletch/devtls`](https://pkg.go.dev/github.com/fletchhq/fletch/devtls) | [Dev dashboard](/docs/tooling/dev-dashboard) | Local development HTTPS: on-demand root CA and leaf certificates, OS trust-store setup, and loopback DNS responder. |
| [`github.com/fletchhq/fletch/docs`](https://pkg.go.dev/github.com/fletchhq/fletch/docs) | [CLI, diagnostics & AX](/docs/tooling/cli-and-ax) | Embedded framework Markdown documentation read by `fletch docs`. |
| [`github.com/fletchhq/fletch/skills`](https://pkg.go.dev/github.com/fletchhq/fletch/skills) | [CLI, diagnostics & AX](/docs/tooling/cli-and-ax) | Embedded agent skill definitions synced by `fletch ax sync`. |

## Ecosystem Modules (`github.com/fletchhq/*`)

Seven standalone Go repositories extend Fletch with admin panels, billing, AI tooling, custom domains, feature flags, full-text search, and production telemetry. Each module builds with `CGO_ENABLED=0` and works inside a Fletch app or any plain Go service. See the [Ecosystem overview](/docs/ecosystem/overview) for installation and dependency details.

### Sight (`v0.3.0`)

Typed Go admin panels built on Crest and Live. Read the [Sight guide](/docs/ecosystem/sight).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/sight`](https://pkg.go.dev/github.com/fletchhq/sight) | [Sight](/docs/ecosystem/sight) | Builds back-office panels from typed Go definitions: index, detail, create, and edit views served as Crest and Live pages under a strict CSP. |
| [`github.com/fletchhq/sight/quiversight`](https://pkg.go.dev/github.com/fletchhq/sight/quiversight) | [Sight](/docs/ecosystem/sight) | Manages Quiver queues from a Sight panel with dashboard job counts, a filterable jobs inspector, and queue controls. |
| [`github.com/fletchhq/sight/richtext`](https://pkg.go.dev/github.com/fletchhq/sight/richtext) | [Sight](/docs/ecosystem/sight) | Renders, cleans, and measures rich text for Sight fields and public pages. |
| [`github.com/fletchhq/sight/richtext/editor`](https://pkg.go.dev/github.com/fletchhq/sight/richtext/editor) | [Sight](/docs/ecosystem/sight) | WYSIWYG rich text widget for Sight string fields. |
| [`github.com/fletchhq/sight/sighttest`](https://pkg.go.dev/github.com/fletchhq/sight/sighttest) | [Sight](/docs/ecosystem/sight) | Admin panel test harness with header auth, role-switching subject tables, a CSRF-aware HTTP client, and a Live form client. |
| [`github.com/fletchhq/sight/ui`](https://pkg.go.dev/github.com/fletchhq/sight/ui) | [Sight](/docs/ecosystem/sight) | Crest UI primitives used to build Sight views and custom admin pages. |

### Tally (`v0.1.0`)

Subscriptions, invoices, usage meters, entitlements, customer billing portal, and operator controls. Read the [Tally guide](/docs/ecosystem/tally).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/tally`](https://pkg.go.dev/github.com/fletchhq/tally) | [Tally](/docs/ecosystem/tally) | Unified billing core covering subscriptions, invoices, usage meters, entitlements, portal helpers, and operator billing workflows. |
| [`github.com/fletchhq/tally/nock`](https://pkg.go.dev/github.com/fletchhq/tally/nock) | [Tally](/docs/ecosystem/tally) | Persists Tally's billing mirror through Nock on SQLite and Postgres. |
| [`github.com/fletchhq/tally/paddle`](https://pkg.go.dev/github.com/fletchhq/tally/paddle) | [Tally](/docs/ecosystem/tally) | Pure-Go Paddle Billing v2 driver for Tally. |
| [`github.com/fletchhq/tally/portal`](https://pkg.go.dev/github.com/fletchhq/tally/portal) | [Tally](/docs/ecosystem/tally) | Self-serve customer billing portal with plan status, plan picker and proration preview, seats, cancel/resume, and invoices. |
| [`github.com/fletchhq/tally/quiver`](https://pkg.go.dev/github.com/fletchhq/tally/quiver) | [Tally](/docs/ecosystem/tally) | Runs Tally background work on Quiver: transactional webhook processing, nightly reconciliation, and usage outbox draining. |
| [`github.com/fletchhq/tally/sight`](https://pkg.go.dev/github.com/fletchhq/tally/sight) | [Tally](/docs/ecosystem/tally) | Sight operator dashboard plugin with billing KPIs, subscriptions, customers, invoices, webhook logs, and audited admin actions. |
| [`github.com/fletchhq/tally/stripe`](https://pkg.go.dev/github.com/fletchhq/tally/stripe) | [Tally](/docs/ecosystem/tally) | Pure-Go Stripe helper for Checkout and Billing Portal sessions, replay-protected webhook verification, and idempotency keys. |
| [`github.com/fletchhq/tally/tallytest`](https://pkg.go.dev/github.com/fletchhq/tally/tallytest) | [Tally](/docs/ecosystem/tally) | Test kit with a settable clock, in-memory store, `FakeProvider`, signed webhook helpers, and provider contract suites. |

### AI Kit (`v0.1.0`)

Provider-neutral AI SDK, stateful agents, stdlib MCP server and client, chat connectors, evals, and five model drivers. Read the [AI Kit guide](/docs/ecosystem/aikit).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/aikit`](https://pkg.go.dev/github.com/fletchhq/aikit) | [AI Kit](/docs/ecosystem/aikit) | Provider-neutral AI SDK core: messages, the `Model` contract, tools, structured output, failover, per-step middleware, and observers. |
| [`github.com/fletchhq/aikit/agent`](https://pkg.go.dev/github.com/fletchhq/aikit/agent) | [AI Kit](/docs/ecosystem/aikit) | Stateful agent runner with a tool loop, durable threads, restart-safe human approvals, Quiver background turns, and PubSub run events. |
| [`github.com/fletchhq/aikit/agent/web`](https://pkg.go.dev/github.com/fletchhq/aikit/agent/web) | [AI Kit](/docs/ecosystem/aikit) | Serves an agent to browser frontends over SSE using the Vercel AI SDK UI message stream (`useChat`) or the AG-UI protocol. |
| [`github.com/fletchhq/aikit/airec`](https://pkg.go.dev/github.com/fletchhq/aikit/airec) | [AI Kit](/docs/ecosystem/aikit) | Records recent AI runs in memory for the dev dashboard. |
| [`github.com/fletchhq/aikit/aitest`](https://pkg.go.dev/github.com/fletchhq/aikit/aitest) | [AI Kit](/docs/ecosystem/aikit) | Test kit with a scripted fake `Model`, prompt assertions, HTTP record/replay for drivers, and the `ModelContract` suite. |
| [`github.com/fletchhq/aikit/anthropic`](https://pkg.go.dev/github.com/fletchhq/aikit/anthropic) | [AI Kit](/docs/ecosystem/aikit) | Anthropic Messages API driver written on `net/http`. |
| [`github.com/fletchhq/aikit/bedrock`](https://pkg.go.dev/github.com/fletchhq/aikit/bedrock) | [AI Kit](/docs/ecosystem/aikit) | Amazon Bedrock driver on the AWS SDK Converse and ConverseStream APIs with SigV4 signing. |
| [`github.com/fletchhq/aikit/converse`](https://pkg.go.dev/github.com/fletchhq/aikit/converse) | [AI Kit](/docs/ecosystem/aikit) | Connects AI Kit agents to chat platforms. |
| [`github.com/fletchhq/aikit/converse/conversetest`](https://pkg.go.dev/github.com/fletchhq/aikit/converse/conversetest) | [AI Kit](/docs/ecosystem/aikit) | Fake `Connector` and helpers that deliver messages and approval decisions to a `converse.Bot` inline. |
| [`github.com/fletchhq/aikit/converse/github`](https://pkg.go.dev/github.com/fletchhq/aikit/converse/github) | [AI Kit](/docs/ecosystem/aikit) | Converse connector for GitHub issues and pull requests, starting turns on mentions and posting replies as comments. |
| [`github.com/fletchhq/aikit/converse/slack`](https://pkg.go.dev/github.com/fletchhq/aikit/converse/slack) | [AI Kit](/docs/ecosystem/aikit) | Converse connector for Slack apps using Events API messages, `chat.postMessage`, and Block Kit approval buttons. |
| [`github.com/fletchhq/aikit/converse/telegram`](https://pkg.go.dev/github.com/fletchhq/aikit/converse/telegram) | [AI Kit](/docs/ecosystem/aikit) | Converse connector for Telegram bots using webhook updates, Bot API replies, and inline keyboard approval buttons. |
| [`github.com/fletchhq/aikit/converse/web`](https://pkg.go.dev/github.com/fletchhq/aikit/converse/web) | [AI Kit](/docs/ecosystem/aikit) | Converse connector for an app's own browser chat over JSON posts and polling. |
| [`github.com/fletchhq/aikit/eval`](https://pkg.go.dev/github.com/fletchhq/aikit/eval) | [AI Kit](/docs/ecosystem/aikit) | Grades an AI target against test cases with deterministic checks or a judge model. |
| [`github.com/fletchhq/aikit/gemini`](https://pkg.go.dev/github.com/fletchhq/aikit/gemini) | [AI Kit](/docs/ecosystem/aikit) | Gemini Generative Language API driver written on `net/http`. |
| [`github.com/fletchhq/aikit/live`](https://pkg.go.dev/github.com/fletchhq/aikit/live) | [AI Kit](/docs/ecosystem/aikit) | Server-rendered Crest and Live chat UI for agents that streams answers as Live diffs and runs approvals with no custom JavaScript. |
| [`github.com/fletchhq/aikit/mcp`](https://pkg.go.dev/github.com/fletchhq/aikit/mcp) | [AI Kit](/docs/ecosystem/aikit) | Model Context Protocol server and client built on the Go standard library alone. |
| [`github.com/fletchhq/aikit/mcp/mcptest`](https://pkg.go.dev/github.com/fletchhq/aikit/mcp/mcptest) | [AI Kit](/docs/ecosystem/aikit) | Tests MCP servers with an in-memory client, chained assertions, and golden JSON-RPC transcripts. |
| [`github.com/fletchhq/aikit/nock`](https://pkg.go.dev/github.com/fletchhq/aikit/nock) | [AI Kit](/docs/ecosystem/aikit) | Stores agent threads, turns, approvals, and run events in SQLite or Postgres through Nock. |
| [`github.com/fletchhq/aikit/obs`](https://pkg.go.dev/github.com/fletchhq/aikit/obs) | [AI Kit](/docs/ecosystem/aikit) | Traces AI Kit runs with OpenTelemetry GenAI semantic conventions and exports Prometheus metrics. |
| [`github.com/fletchhq/aikit/openai`](https://pkg.go.dev/github.com/fletchhq/aikit/openai) | [AI Kit](/docs/ecosystem/aikit) | OpenAI API driver written on `net/http`. |
| [`github.com/fletchhq/aikit/schema`](https://pkg.go.dev/github.com/fletchhq/aikit/schema) | [AI Kit](/docs/ecosystem/aikit) | Builds JSON Schemas from Go types for tool inputs and structured output, validates JSON, and adapts schemas per provider. |
| [`github.com/fletchhq/aikit/stream/agui`](https://pkg.go.dev/github.com/fletchhq/aikit/stream/agui) | [AI Kit](/docs/ecosystem/aikit) | Encodes an AI Kit event stream as AG-UI protocol events over SSE for CopilotKit and AG-UI clients. |
| [`github.com/fletchhq/aikit/stream/vercel`](https://pkg.go.dev/github.com/fletchhq/aikit/stream/vercel) | [AI Kit](/docs/ecosystem/aikit) | Encodes an AI Kit event stream as the Vercel AI SDK UI message stream (v1) for `useChat` over SSE. |
| [`github.com/fletchhq/aikit/vertex`](https://pkg.go.dev/github.com/fletchhq/aikit/vertex) | [AI Kit](/docs/ecosystem/aikit) | Runs Gemini models on Google Cloud Vertex AI. |

### Domains (`v0.1.0`)

Multi-tenant custom domain routing, DNS verification, and Caddy on-demand TLS ask endpoints. Read the [Domains guide](/docs/ecosystem/domains).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/domains`](https://pkg.go.dev/github.com/fletchhq/domains) | [Domains](/docs/ecosystem/domains) | Serves runtime-attached customer domains: normalizes tenant hostnames, resolves hosts through a bounded cache, and answers Caddy on-demand TLS ask checks. |
| [`github.com/fletchhq/domains/domainstest`](https://pkg.go.dev/github.com/fletchhq/domains/domainstest) | [Domains](/docs/ecosystem/domains) | Conformance suite for `domains.Store` and `domains.Writer` implementations. |
| [`github.com/fletchhq/domains/memstore`](https://pkg.go.dev/github.com/fletchhq/domains/memstore) | [Domains](/docs/ecosystem/domains) | In-memory `domains.Store` and `domains.Writer` for tests, local dev, and single-process apps. |

### Flags (`v0.1.0`)

Code-defined typed feature flags with scoped evaluation and persistent storage. Read the [Flags guide](/docs/ecosystem/flags).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/flags`](https://pkg.go.dev/github.com/fletchhq/flags) | [Flags](/docs/ecosystem/flags) | Feature flag engine where flags are defined in code with a resolver, evaluated per scope, and persisted in a `Store`. |
| [`github.com/fletchhq/flags/flagstest`](https://pkg.go.dev/github.com/fletchhq/flags/flagstest) | [Flags](/docs/ecosystem/flags) | Testing helpers including an in-memory manager with forced values and a `Store` contract suite. |
| [`github.com/fletchhq/flags/nock`](https://pkg.go.dev/github.com/fletchhq/flags/nock) | [Flags](/docs/ecosystem/flags) | `flags.Store` backed by SQLite or Postgres through Nock. |

### Search (`v0.1.0`)

Full-text search abstraction over Nock SQL databases and Meilisearch, with background indexing on Quiver. Read the [Search guide](/docs/ecosystem/search).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/search`](https://pkg.go.dev/github.com/fletchhq/search) | [Search](/docs/ecosystem/search) | Full-text search abstraction indexing documents into named indexes and returning ranked, filtered, faceted, paginated results. |
| [`github.com/fletchhq/search/meilisearch`](https://pkg.go.dev/github.com/fletchhq/search/meilisearch) | [Search](/docs/ecosystem/search) | `search.Engine` talking to a Meilisearch server using only `net/http` and `encoding/json`. |
| [`github.com/fletchhq/search/nock`](https://pkg.go.dev/github.com/fletchhq/search/nock) | [Search](/docs/ecosystem/search) | `search.Engine` backed by a SQL database through Nock. |
| [`github.com/fletchhq/search/quiver`](https://pkg.go.dev/github.com/fletchhq/search/quiver) | [Search](/docs/ecosystem/search) | Indexes search documents in the background through a Quiver queue. |
| [`github.com/fletchhq/search/searchtest`](https://pkg.go.dev/github.com/fletchhq/search/searchtest) | [Search](/docs/ecosystem/search) | In-memory `search.Engine` and contract suite every `search.Engine` must pass. |

### Pulse (`v0.1.0`)

Opt-in production telemetry for requests, slow SQL, Quiver jobs, caches, outbound HTTP, exceptions, and runtime health. Read the [Pulse guide](/docs/ecosystem/pulse).

| Package | Guide | Description |
| --- | --- | --- |
| [`github.com/fletchhq/pulse`](https://pkg.go.dev/github.com/fletchhq/pulse) | [Pulse](/docs/ecosystem/pulse) | Records production telemetry: request latency, slow SQL, Quiver jobs, cache hit ratios, outbound HTTP calls, grouped exceptions, and runtime health. |
| [`github.com/fletchhq/pulse/nock`](https://pkg.go.dev/github.com/fletchhq/pulse/nock) | [Pulse](/docs/ecosystem/pulse) | Persists Pulse rollups in SQLite or Postgres through Nock and records Nock SQL statements. |
| [`github.com/fletchhq/pulse/pulsesight`](https://pkg.go.dev/github.com/fletchhq/pulse/pulsesight) | [Pulse](/docs/ecosystem/pulse) | Displays Pulse telemetry inside a Sight admin panel with overview, requests, queries, jobs, exceptions, and dashboard widgets. |
| [`github.com/fletchhq/pulse/pulsetest`](https://pkg.go.dev/github.com/fletchhq/pulse/pulsetest) | [Pulse](/docs/ecosystem/pulse) | Contract suite verifying that a `pulse.Store` meets the storage interface. |
| [`github.com/fletchhq/pulse/quiver`](https://pkg.go.dev/github.com/fletchhq/pulse/quiver) | [Pulse](/docs/ecosystem/pulse) | Records Quiver job executions with a Pulse recorder. |

## Offline `go doc` and `fletch docs`

You can inspect any Fletch API without leaving your terminal or opening a browser. Inside a Go module that imports Fletch, `go doc` reads the exact version pinned in your `go.mod` from the local Go module cache:

```sh
# Package overview and exported symbols
go doc github.com/fletchhq/fletch/router

# Full documentation for one type or interface
go doc github.com/fletchhq/fletch/router.Ctx
go doc -all github.com/fletchhq/fletch/quiver.Driver
```

For narrative guides alongside symbol signatures, Fletch embeds its Markdown documentation (and the documentation of every `github.com/fletchhq/*` ecosystem module in your `go.mod`) directly inside the Go modules. Use `fletch docs` to browse or search them offline:

```sh
# List embedded guides for Fletch and installed ecosystem modules
fletch docs

# Print a core guide or an ecosystem module guide
fletch docs show quiver
fletch docs show sight/sight

# Search all embedded docs offline (BM25)
fletch docs search "transactional enqueue"

# Print the local docs directory for your pinned Fletch version
fletch docs path
```

Run `fletch ax sync` after upgrading Fletch or adding an ecosystem module to rebuild `.fletch/docs.index.json` so `fletch docs search` and the `fletch mcp` server stay matched to your `go.mod`.
