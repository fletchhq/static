---
title: "Deployment & Production"
description: "Deploy static CGO_ENABLED=0 Fletch binaries with embedded assets, graceful shutdown, /healthz and /readyz probes, locked migrations, and workers."
seoTitle: "Deployment and production · Fletch"
ogTitle: "Deployment and production"
ogSubtitle: "Static CGO_ENABLED=0 binaries, health probes, and graceful shutdown."
ogImageAlt: "Fletch docs card titled \"Deployment and production\" covering CGO_ENABLED=0 static binaries, health probes, and graceful shutdown."
package: "github.com/fletchhq/fletch"
packages:
  - "github.com/fletchhq/fletch"
offline: "deployment"
---

Fletch compiles your application into a static Go binary with `CGO_ENABLED=0` and ships with production lifecycle hooks for graceful shutdown, readiness probes, locked migrations, and background worker supervision.

## Introduction

Deploying a typical full-stack app means coordinating a language runtime, a JavaScript bundler, system libraries for database drivers, and hand-rolled signal handling so load balancers do not drop active connections. Fletch removes those moving parts. Your templates, routes, and schemas compile into one Go binary, and `fletch.Run` coordinates load-balancer draining, WebSocket shutdown, worker draining, and resource cleanup out of the box.

This guide covers building static binaries, shipping or embedding compiled assets, configuring production secrets, running database migrations, wiring health probes and reverse proxies, and splitting web and worker replicas.

## Building a production binary

Run `fletch build` to generate code, bundle frontend assets into `public/dist`, and compile your application with `CGO_ENABLED=0`.

```sh
fletch build -o dist/myapp --os linux --arch amd64 --ldflags "-s -w"
```

`fletch build` runs `fletch gen` before compilation so generated templates, binders, and Nock schema files stay in sync with your Go source. Because the build uses `CGO_ENABLED=0` and `-trimpath`, you may cross-compile Linux binaries directly from macOS or Windows with no C cross-compiler.

| Flag | Default | Purpose |
| --- | --- | --- |
| `-o`, `--out` | `bin/<app name>` | Output path for the compiled binary |
| `--os` | host `GOOS` | Target operating system (`linux`, `darwin`, `windows`) |
| `--arch` | host `GOARCH` | Target architecture (`amd64`, `arm64`) |
| `--ldflags` | unset | Extra linker flags passed to `go build -ldflags` |
| `--tags` | unset | Comma-separated Go build tags passed to `go build -tags` |
| `--skip-assets` | `false` | Skip compiling `resources/` or Vite into `public/dist` |
| `--json` | `false` | Emit build metadata (path, size, duration) as JSON |

## Shipping static assets

In a newly scaffolded app, `bootstrap/assets.go` serves compiled assets from `public/dist` on disk through `os.DirFS`. When deploying a default container image or release tarball, copy `public/dist` and `config/` alongside your binary. Include `database/migrations/` as well if you run `./myapp migrate` from the same artifact.

If you prefer a single self-contained binary with no asset files on disk, embed `public/dist` using `//go:embed`. Because Go embed directives cannot traverse parent directories, place the embed package inside `public/` and load the manifest from that `embed.FS` in `bootstrap/assets.go`.

```go tab="public/embed.go"
package public

import "embed"

//go:embed dist
var Dist embed.FS
```

```go tab="bootstrap/assets.go"
package bootstrap

import (
	"io/fs"

	"github.com/fletchhq/fletch/assets"

	"myapp/public"
)

func assetResolver() assets.Resolver {
	dist, err := fs.Sub(public.Dist, "dist")
	if err != nil {
		return nil
	}
	m, err := assets.ReadManifest(dist)
	if err != nil {
		return nil
	}
	return assets.NewFSResolver(dist, m)
}
```

Because `//go:embed dist` fails to compile when `public/dist` is missing, run `fletch build` or `fletch assets build` before running `go build` or `go test`. For a `--js vite` app, keep your `assets.Vite(...)` call and pass the embedded subtree through `assets.ViteManifest(dist)` instead of `os.DirFS("public/dist")`.

## Production configuration and secrets

Set `FLETCH_ENV=production` in your runtime environment so Fletch overlays `config/environments/production.yaml` onto your base YAML files. In scaffolded projects, `production.yaml` sets `auto_migrate: false` and requires `APP_URL` to be present at boot.

When your app uses the default local disk storage driver, also set `STORAGE_SIGNING_KEY` to 32 random hex-encoded bytes. The default `config/storage.yaml` includes a public development secret, and Fletch refuses to boot in production until you override it.

```sh
export FLETCH_ENV=production
export APP_URL=https://app.example.com
export STORAGE_SIGNING_KEY="$(openssl rand -hex 32)"
```

Leave `FLETCH_DEV` unset in production. The loopback dev dashboard and permissive development queue fallbacks remain disabled whenever `FLETCH_DEV` is not `1`.

Supply secrets through whichever mechanism matches your infrastructure:

- Set `FLETCH_MASTER_KEY` in the runtime environment to decrypt your checked-in `config/credentials.yaml.enc` file.
- Wire the `config/aws` provider to read values from AWS Systems Manager Parameter Store or Secrets Manager.
- Inject values directly as OS environment variables, which hold top precedence in Fletch's configuration stack.

See [Layered Configuration](/docs/data/config) for the full precedence order and credential workflow.

## Running database migrations

Local development enables `auto_migrate: true` in `config/database.yaml` so you can iterate without extra commands. Production overrides that to `auto_migrate: false`, because running schema changes during web startup slows cold boots and ties migrations to autoscaling events.

Run migrations explicitly as a pre-deploy step or release job using the compiled app binary.

```sh
./myapp migrate
./myapp migrate --status
```

The built-in `nock/migrate` runner acquires a database advisory lock on Postgres (or a transaction lock on SQLite) before applying pending SQL files. Overlapping deploy jobs or parallel release containers wait on the lock instead of applying the same migration twice.

## Graceful shutdown

Start production servers with `fletch.Run` so the process handles `SIGTERM` and `SIGINT` cleanly in ECS, Kubernetes, and systemd.

```go
err := fletch.Run(
	app,
	fletch.WithAddr(":8080"),
	fletch.WithDeregisterDelay(5*time.Second),
	fletch.WithShutdownGrace(20*time.Second),
)
```

If you omit `fletch.WithAddr`, Fletch checks `$FLETCH_ADDR`, then `:$PORT`, and falls back to `:8080`.

When the process receives `SIGTERM` or `SIGINT`, `fletch.Run` runs through a fixed shutdown sequence:

1. `/readyz` flips immediately to `503 Service Unavailable` with `{"status":"stopping"}`.
2. The deregister delay (`$FLETCH_DEREGISTER_DELAY`, default `0`) runs while the server keeps accepting requests so load balancers stop routing traffic to the replica before sockets close.
3. The shutdown grace timer starts and the HTTP server closes its listener while draining in-flight requests.
4. Active Live connections close with WebSocket status `1001` (Going Away) and active `text/event-stream` responses are cancelled alongside request draining, so long-lived connections do not block shutdown until timeout.
5. Once HTTP has drained, Quiver workers stop claiming new jobs and wait for running handlers to finish.
6. Registered `app.OnShutdown` hooks execute in registration order.
7. Providers implementing `Close` close cleanly.

Steps 3 through 7 share one timeout, configured by `fletch.WithShutdownGrace` or `$FLETCH_SHUTDOWN_GRACE` (default `10s`). Any request or job still running when that timer expires is cut off.

> [!WARNING]
> Keep `WithDeregisterDelay` plus `WithShutdownGrace` below your orchestrator's hard kill timeout (such as ECS `stopTimeout` or Kubernetes `terminationGracePeriodSeconds`), or the platform will send `SIGKILL` before providers finish closing.

## Health probes

Fletch registers two JSON health endpoints in front of your router automatically, both served with `Cache-Control: no-store` for `GET` and `HEAD` requests:

- `/healthz` reports process liveness and returns `200 OK` with `{"status":"ok"}`.
- `/readyz` reports readiness by pinging the configured database, native Postgres pool, read replica, queue, PubSub bus, cache, session store, and any custom pingers you register.

Add custom readiness checks with `fletch.WithPinger` or change the paths with `fletch.WithHealthPaths`.

```go
app := fletch.New(
	fletch.WithPinger("redis", redisClient),
	fletch.WithHealthPaths("/live", "/ready"),
)
```

When a dependency ping fails, `/readyz` returns `503 Service Unavailable` naming the failing check (`"down"`) while logging the underlying error server-side so backend details never leak in HTTP responses. If your router already registers a `GET` route at `/healthz` or `/readyz`, your handler takes precedence. To disable the built-in health endpoints altogether, pass `fletch.WithoutHealthChecks()`.

## Postgres memory-queue guard

Outside dev mode (`FLETCH_DEV != 1`), Fletch refuses to start if your app uses a Postgres database while Quiver is still on the default in-memory queue. Process-local jobs disappear on restart and are invisible to other replicas, so Fletch stops startup rather than losing background work silently.

In production on Postgres, wire a durable queue driver such as `quiver/postgres` or `quiver/sqs` via `fletch.WithQuiver`. If an application intentionally runs an ephemeral in-memory queue alongside Postgres, opt out explicitly with `fletch.WithAllowMemoryQueue()`.

## Workers and multi-node deployments

Your compiled binary ships with separate entry points for web traffic and background workers:

- `./myapp serve` starts the HTTP and Live server.
- `./myapp work` runs dedicated Quiver worker processes.

Small deployments may run web and worker roles together on one instance, then move `./myapp work` onto separate replicas as job throughput grows.

Once you run multiple web replicas behind a load balancer, configure a shared PubSub backend (`pubsub/postgres`, `pubsub/nats`, or `pubsub/redis`) so Live updates and domain events propagate across nodes. Run `fletch state plan` in CI to detect Live state schema changes that would force connected clients to remount during a rolling deploy. See [Multi-Node Deployments](/docs/tooling/multi-node) for sticky routing, shared sessions, and rolling deploy checks.

## Containers and reverse proxies

Because Fletch compiles to a static binary, production images need only the binary, your runtime assets/config directories, and TLS root certificates. Behind a reverse proxy, forward WebSocket upgrade headers for Live routes and configure `router.WithForwarded` so Fletch trusts `X-Forwarded-Proto` (and `X-Forwarded-Host`, if your proxy rewrites `Host`) only from private proxy ranges.

```go
app := fletch.New(
	fletch.WithRouterOptions(
		router.WithForwarded(router.PrivateRanges, router.WithForwardedProto()),
	),
)
```

Use these templates as starting points for Docker, systemd, Caddy, or Nginx deployments.

```dockerfile tab="Dockerfile"
FROM golang:alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go install github.com/fletchhq/fletch/cmd/fletch@v0.3.0
RUN fletch build --os linux --arch amd64 --ldflags "-s -w" -o /out/myapp

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app

COPY --from=build /out/myapp /app/myapp
COPY --from=build /src/public/dist /app/public/dist
COPY --from=build /src/config /app/config
COPY --from=build /src/database/migrations /app/database/migrations

ENV FLETCH_ENV=production
EXPOSE 8080

ENTRYPOINT ["/app/myapp"]
CMD ["serve"]
```

```ini tab="systemd"
[Unit]
Description=My Fletch App
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=myapp
WorkingDirectory=/opt/myapp
EnvironmentFile=/etc/myapp/env
ExecStart=/opt/myapp/myapp serve
Restart=on-failure
RestartSec=2s
TimeoutStopSec=30s
KillSignal=SIGTERM

[Install]
WantedBy=multi-user.target
```

```text tab="Caddyfile"
app.example.com {
	reverse_proxy 127.0.0.1:8080 {
		health_uri /readyz
		health_interval 5s
	}
}
```

```nginx tab="nginx.conf"
upstream myapp {
	server 127.0.0.1:8080;
	keepalive 32;
}

server {
	listen 443 ssl http2;
	server_name app.example.com;

	location / {
		proxy_pass http://myapp;
		proxy_http_version 1.1;
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header Upgrade $http_upgrade;
		proxy_set_header Connection "upgrade";
		proxy_read_timeout 600s;
	}
}
```

To run migrations from the same Docker image as a release task, override the container command to `["migrate"]`.

> [!NOTE]
> `router/secure` emits `Strict-Transport-Security` only when `r.TLS != nil` or `router.TrustedProto(r)` returns `"https"`. Configure `router.WithForwarded` whenever TLS terminates at Caddy, Nginx, or a cloud load balancer.

## Multi-domain deployments and TLS

A single Fletch binary can serve multiple brand domains, parameterized tenant subdomains (`{site}.platform.com`), and customer-owned domains side by side.

- **Static domains and tenant subdomains:** Host groups (`r.Host(...)`), host normalization, fallthrough behavior, per-site asset resolvers (`fletch.SiteAssets`), and forwarded proxy headers are built into Fletch's core router. See [Multi-Domain Hosting](/docs/web/hosting).
- **Customer-owned domains and on-demand TLS:** Domain normalization, cached domain resolution, DNS ownership verification, and the on-demand TLS ask endpoint for reverse proxies such as Caddy live in the standalone `github.com/fletchhq/domains` ecosystem module. See [Custom Domains](/docs/ecosystem/domains).

## Reference

### Deployment environment variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `FLETCH_ENV` | `development` | Active environment overlay (`production` loads `config/environments/production.yaml`) |
| `FLETCH_ADDR` | `:8080` | Explicit HTTP listen address (takes precedence over `PORT`) |
| `PORT` | unset | Platform-injected port (`:$PORT`) when `FLETCH_ADDR` is unset |
| `FLETCH_DEREGISTER_DELAY` | `0s` | Delay after `/readyz` turns unhealthy before closing the HTTP listener |
| `FLETCH_SHUTDOWN_GRACE` | `10s` | Total timeout for draining requests, Live connections, jobs, hooks, and providers |
| `FLETCH_MASTER_KEY` | unset | Key used to decrypt `config/credentials.yaml.enc` |
| `STORAGE_SIGNING_KEY` | unset | Required 32-byte hex signing key for local signed storage disks in production |
| `APP_URL` | unset | Public base URL required by the scaffolded `production.yaml` |
