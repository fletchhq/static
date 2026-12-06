---
title: "Multi-node & scale"
description: "Scale Fletch horizontally across stateless replicas with Postgres or Redis sessions, shared PubSub, Quiver workers, sticky Live routing, and state plan."
seoTitle: "Multi-node deployments · Fletch"
ogTitle: "Multi-node deployments"
ogSubtitle: "Stateless replicas, shared PubSub and Quiver, sticky Live routing, and fletch state plan."
ogImageAlt: 'Fletch docs card "Multi-node deployments": stateless replicas, shared PubSub, Quiver workers, sticky routing, state plan.'
package: "github.com/fletchhq/fletch"
packages:
  - "github.com/fletchhq/fletch/pubsub"
  - "github.com/fletchhq/fletch/quiver"
  - "github.com/fletchhq/fletch/live"
---

A single-node Fletch app can run on SQLite, local disk storage, and in-memory cache, PubSub, and jobs. Scaling horizontally across stateless replicas behind a load balancer requires swapping every node-local backend for a shared one, routing Live sessions with sticky cookies, and coordinating graceful rollouts.

## Introduction

Every Fletch subsystem sits behind a small Go interface, so moving from one node to many happens in `bootstrap/app.go` through `fletch.With*` options. Your module handlers, Crest templates, Live components, and job workers stay unchanged.

| Subsystem | Single-node default | Multi-node backends |
| --- | --- | --- |
| Database | `nock/sqlite` | `nock/postgres` (with optional `WithReplica` and `nock.OnPrimary`) |
| Sessions | SQLite / memory | `auth.DBSessions(db.StdDB(), auth.WithPostgres())` or `auth/redis` |
| Cache | `cache.Memory` | `cache/postgres` or `cache/redis` |
| File storage | `storage.Disk` | `storage/s3` |
| Background jobs | `quiver/sqlite` / memory | `quiver/postgres` or `quiver/sqs` |
| PubSub | In-memory broker | `pubsub/postgres`, `pubsub/nats`, `pubsub/redis`, or `pubsub/sns` |

## Shared infrastructure

### Postgres and read replicas (`nock/postgres`)

Use `github.com/fletchhq/fletch/nock/postgres` as the shared primary database across all replicas. When read load grows, attach a read replica with `postgres.WithReplica`:

```go
db, err := nockpg.Open(
	ctx,
	cfg.DatabaseURL,
	nockpg.WithReplica(cfg.DatabaseReplicaURL),
	nockpg.WithMaxConns(32),
	nockpg.WithStatementTimeout(10*time.Second),
)
if err != nil {
	return err
}
```

Plain read queries outside transactions route to the replica automatically. For read-after-write flows where replication lag would serve stale data, such as loading a record right after inserting it, pin the context to the primary with `nock.OnPrimary(ctx)`:

```go
ctx = nock.OnPrimary(ctx)
order, err := orders.FindByID(ctx, db, orderID)
```

### Shared sessions, cache, and storage

Auth sessions, cached values, and user uploads cannot stay in one replica's memory or local disk. Wire shared stores in `bootstrap/app.go`:

```go tab="Postgres only"
sessions := auth.DBSessions(db.StdDB(), auth.WithPostgres())
appCache := pgcache.New(db.Pool(), pgcache.Prefix("myapp:"))

app := fletch.New(
	fletch.WithNock(db),
	fletch.WithSessions(sessions),
	fletch.WithCache(appCache),
	fletch.WithStorage(s3Store),
)
```

```go tab="Redis / Valkey"
sessions := authredis.New(
	authredis.URL(cfg.RedisURL),
	authredis.Prefix("myapp:"),
)
appCache := rediscache.New(
	rediscache.URL(cfg.RedisURL),
	rediscache.Prefix("myapp:"),
)

app := fletch.New(
	fletch.WithNock(db),
	fletch.WithSessions(sessions),
	fletch.WithCache(appCache),
	fletch.WithStorage(s3Store),
)
```

Pass a distinct `Prefix` when multiple applications share one Redis instance. See [Caching](/docs/data/cache) and [File storage](/docs/data/storage) for full backend options.

### Distributed PubSub

The default in-memory broker delivers events only within one process. Pass a shared `pubsub.Broker` to `fletch.WithPubSub` so Live updates, cache invalidations, and domain events fan out across every replica.

```go tab="Postgres"
broker := pgpubsub.New(
	cfg.DatabaseURL,
	pgpubsub.WithRetention(24*time.Hour),
)
app := fletch.New(fletch.WithPubSub(broker))
```

```go tab="NATS JetStream"
broker := natspubsub.New(
	cfg.NATSURL,
	natspubsub.WithStream("fletch"),
	natspubsub.WithMaxAge(time.Hour),
)
app := fletch.New(fletch.WithPubSub(broker))
```

```go tab="Redis / Valkey"
broker := redispubsub.New(
	redispubsub.URL(cfg.RedisURL),
	redispubsub.Prefix("myapp:"),
)
app := fletch.New(fletch.WithPubSub(broker))
```

```go tab="Amazon SNS"
broker := snspubsub.New(snsClient, snspubsub.WithTopicARN(cfg.TopicARN))
app := fletch.New(fletch.WithPubSub(broker))
```

Choose the broker that fits your infrastructure:

- `pubsub/postgres`: uses a Postgres backing table plus `LISTEN/NOTIFY` pointer wakeups, avoiding the 8 KB `NOTIFY` payload limit and supporting transactional `pubsub.PublishTx` alongside Nock. Good for small to medium fan-out with no extra service.
- `pubsub/nats`: uses NATS JetStream for high fan-out, durable queue groups, replay, and wildcard subjects.
- `pubsub/redis`: uses Redis Pub/Sub for live broadcast and Redis Streams for durable consumer groups.
- `pubsub/sns`: publishes to Amazon SNS with SNS-to-SQS fan-out or signed webhook delivery on AWS.

See [PubSub & events](/docs/data/pubsub) for consumer groups, wildcards, and outbox configuration.

### Distributed jobs (`quiver/postgres`, `quiver/sqs`)

Move background jobs to `github.com/fletchhq/fletch/quiver/postgres` or `github.com/fletchhq/fletch/quiver/sqs` so every replica can enqueue and work the same queue. You may run workers inside your web processes or split them into dedicated `./app work` replicas.

```go tab="Postgres"
driver, err := quiverpg.New(db.Pool())
if err != nil {
	return err
}

q := quiver.New(driver, quiver.WithConcurrency(8))
app := fletch.New(fletch.WithQuiver(q))
```

```go tab="Amazon SQS"
sqsDriver, err := quiversqs.New(
	sqsClient,
	map[string]string{"default": cfg.DefaultQueueURL, "mail": cfg.MailQueueURL},
	quiversqs.WithDeadLetter(cfg.DLQURL),
)
if err != nil {
	return err
}

pgDriver, err := quiverpg.New(db.Pool())
if err != nil {
	return err
}

q := quiver.New(
	sqsDriver,
	quiver.WithOutbox(db.StdDB()),
	quiver.WithScheduleDriver(pgDriver),
)
app := fletch.New(fletch.WithQuiver(q))
```

`quiver/postgres` claims jobs with `SELECT ... FOR UPDATE SKIP LOCKED`, wakes idle workers via `LISTEN/NOTIFY`, and coordinates periodic schedules through a `quiver_schedules` lease table so each occurrence fires once across the fleet. Because SQS does not support SQL transactions or cron leases on its own, pair `quiver/sqs` with `quiver.WithOutbox` and `quiver.WithScheduleDriver`.

> [!WARNING]
> Outside dev mode, Fletch refuses to start if Postgres is configured without `fletch.WithQuiver`, because an in-memory queue would lose jobs on restart and hide them from other replicas. If you intentionally want an ephemeral in-memory queue in a staging environment, opt in explicitly with `fletch.WithAllowMemoryQueue()`.

Write every job handler to be idempotent, because a crashed worker's lease expires and another replica runs the job again. See [Background jobs](/docs/data/quiver) for retry policies, unique keys, and queue lanes.

## Live components across replicas

### Sticky sessions and failover recovery

A Live session holds its component state in the memory of the process that mounted it. Configure your load balancer with sticky routing so every request for a session lands on the same replica:

- **Cookie affinity (preferred)**: the load balancer sets its own affinity cookie on the first response and routes the initial page load, the WebSocket upgrade, and SSE+POST traffic together.
- **IP affinity**: routes all users behind the same corporate NAT to one node. Use it only when cookie affinity is unavailable.

Pass the same 32-byte `live.WithSecret` to every replica so signed Live session IDs remain valid across the fleet. Bound per-replica memory with `live.WithMaxSessions`, `live.WithMaxDetached`, and `live.WithGrace`.

Affinity is a placement hint, not a correctness requirement. When a replica restarts or fails, open browser tabs reconnect to a healthy replica. Because that replica has no in-memory session for the tab, it runs `Mount` and then `Recover(*live.Ctx, live.Recovery) error`, passing the client's last signals and form values so the page can rebuild its view state. Pages without `Recover` mount fresh.

Treat everything inside `live.Recovery` as untrusted client input: validate fields and keep authoritative state in the database.

### SSE+POST fallback

When a corporate proxy blocks WebSocket upgrades, the Live client falls back to server-sent events for server patches and `POST` requests for client events. The stream opens via a `POST` to the page path with `Accept: text/event-stream` and carries the signed session ID, signals, and form values in the JSON body so none of it enters URLs or access logs.

To run the SSE+POST fallback reliably behind a load balancer:

1. Enable **HTTP/2** end to end. Over HTTP/1.1, browsers allow roughly six connections per host, and one open SSE stream per tab exhausts that pool quickly.
2. Disable proxy response buffering for `text/event-stream` responses.
3. Apply the same cookie affinity rule to `POST` requests as to `GET` and WebSocket upgrades.

If an event `POST` lands on a replica that does not hold the stream, Fletch answers `410` (`W6011`), and the client rejoins cleanly through `Recover`.

## Deploy gating with `fletch state plan`

Restarting a replica always drops its in-memory Live sessions; open tabs rejoin on a new replica and pass their last client state to `Recover`. `fletch state plan` checks whether the new build's component state shapes and templates remain compatible with the build currently in production.

| Class | Meaning |
| --- | --- |
| `resume` | State shape and template are unchanged. `Recover` receives client state from an identical page. |
| `rerender` | State shape is unchanged while markup changed. `Recover` receives compatible state and renders the new template. |
| `remount` | State struct shape changed (or component was added/removed). Recovered values may not match the new struct; treat open sessions as reset unless `Recover` handles the old shape. |

State shape hashes each component struct's field names, types, tags, and embedded types (comments, formatting, and method bodies do not trigger a remount).

Record a baseline manifest from the live build and commit it to version control (add `!.fletch/state-manifest.json` after `.fletch/` in `.gitignore`):

```sh
fletch state plan --write-manifest
```

Run the check in CI before rolling out a new build:

```sh
fletch gen && fletch state plan --fail-on-remount
```

```text
state plan: 3 components: 1 resume, 1 rerender, 1 remount
  resume    pages.Counter  state and template unchanged
  rerender  pages.TaskBoard  template changed, state unchanged
  remount   pages.Profile  state shape changed
```

`--fail-on-remount` exits with status `1` when any component would remount. Use `--baseline <file>` to compare against an alternate manifest and `--json` for machine-readable output. Remounts are not forbidden: ship them during a quiet window or handle the previous field shape inside `Recover`, then write a fresh baseline after deploy.

## Load balancers, probes, and graceful rollouts

### Reverse proxies and `TrustedProxies`

Behind an ALB, NGINX, Caddy, or Envoy ingress, configure `router.TrustedProxies` and `router.ForwardedHeaders` with the proxy's CIDR blocks so client IPs, rate limits, audit logs, and HSTS behave accurately:

```go
app.Use(
	router.TrustedProxies(router.PrivateRanges...),
	router.ForwardedHeaders(router.PrivateRanges, router.WithForwardedProto()),
)
```

Replace `router.PrivateRanges` with your VPC or load-balancer CIDRs when you want tighter peer matching. See [Security & hardening](/docs/tooling/security#trusted-proxies-and-forwarded-headers) for details on `WithForwardedHost`.

### Health probes (`/healthz` and `/readyz`)

Fletch registers two probe routes automatically:

- `GET /healthz`: liveness probe. Returns `200 OK` (`{"status":"ok"}`) while the HTTP server process responds.
- `GET /readyz`: readiness probe. Pings the primary database, native pool, read replica, job queue, PubSub broker, cache, session store, and any custom pingers, returning `503 Service Unavailable` when a dependency is down or the process is draining.

Register additional dependencies with `fletch.WithPinger`:

```go
app := fletch.New(
	fletch.WithPinger("redis", redisClient),
)
```

You may rename the probe endpoints with `fletch.WithHealthPaths(live, ready)` or disable the built-in routes with `fletch.WithoutHealthChecks()`. Point your orchestrator's liveness check at `/healthz` and your load-balancer target group or Kubernetes readiness probe at `/readyz`. Never check databases in a liveness probe, or a short database blip will restart every replica at once.

### Graceful draining (`fletch.Run`)

`fletch.Run` handles `SIGTERM` and `SIGINT` so rolling deploys finish in-flight work and move Live clients to healthy replicas without dropped responses:

1. Marks the app as stopping so `/readyz` immediately answers `503`.
2. Keeps serving requests for the deregister delay while the load balancer drains the replica from its target group.
3. Stops accepting new connections, sends WebSocket `1001` (Going Away) close frames to every active Live connection so browsers reconnect immediately to another replica, and cancels active SSE streams.
4. Waits up to the shutdown grace period for in-flight HTTP requests and Quiver workers to finish, runs `OnShutdown` hooks, and closes database pools and providers.

On Kubernetes or AWS ECS, set `$FLETCH_DEREGISTER_DELAY` to cover target-group propagation (typically `5s` to `15s`) and set your container stop timeout higher than `FLETCH_DEREGISTER_DELAY + FLETCH_SHUTDOWN_GRACE`.

### Migrations across replicas

Disable automatic migrations on web-container boot in `config/environments/production.yaml`:

```yaml
database:
  auto_migrate: false
```

Run `./app migrate` once per deploy as a release command, Kubernetes Job, or ECS one-off task before shifting traffic. `nock/migrate` acquires a Postgres advisory lock and checks migration SHA-256 checksums, so overlapping invocations wait cleanly instead of racing.

For distributed traces, Prometheus scraping across replicas, and append-only compliance logs, see [Observability & audit](/docs/tooling/observability).

## Reference

| Option / Flag | Environment variable | Default | Purpose |
| --- | --- | --- | --- |
| `fletch.WithDeregisterDelay(d)` | `$FLETCH_DEREGISTER_DELAY` | `0s` | Wait time after failing `/readyz` before stopping accept loops |
| `fletch.WithShutdownGrace(d)` | `$FLETCH_SHUTDOWN_GRACE` | `10s` | Maximum wait for in-flight HTTP requests, Live closes, and Quiver workers |
| `fletch.WithPinger(name, p)` | — | none | Adds a named readiness check to `/readyz` |
| `fletch.WithHealthPaths(live, ready)` | — | `/healthz`, `/readyz` | Customizes liveness and readiness probe paths |
| `fletch.WithoutHealthChecks()` | — | enabled | Disables built-in `/healthz` and `/readyz` routes |
| `fletch.WithAllowMemoryQueue()` | — | refused on Postgres | Permits in-memory Quiver queue with Postgres outside dev mode |
| `live.WithSecret(key)` | — | random per process | Shared 32+ byte secret for Live session IDs across replicas |
| `live.WithMaxSessions(n)` | — | unbounded | Caps active Live sessions per replica |
| `live.WithMaxDetached(n)` | — | unbounded | Caps detached Live sessions waiting for reconnect per replica |
| `live.WithGrace(d)` | — | `30s` | How long a detached Live session stays in memory before eviction |
