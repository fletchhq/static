---
title: "Testing with Testkit"
description: "Write deterministic Go tests with testkit, in-memory SQLite templates, isolated Postgres DBs, fletch test --evals, and provider contract suites."
seoTitle: "Testing with Testkit · Fletch"
ogTitle: "Testing with Testkit"
ogSubtitle: "Deterministic HTTP, Live, SQLite, Postgres, eval, and contract tests."
ogImageAlt: "Fletch docs card titled \"Testing with Testkit\" covering deterministic HTTP, Live, SQLite, Postgres, eval, and contract tests."
package: "github.com/fletchhq/fletch/testkit"
packages:
  - "github.com/fletchhq/fletch/testkit"
offline: "testing"
---

`github.com/fletchhq/fletch/testkit` runs your Fletch application in process on deterministic fakes and a single virtual clock, with no open OS sockets, no Docker, no Node, and no `time.Sleep`.

## Introduction

Integration tests get slow and flaky when they depend on wall-clock timers, background worker goroutines, shared test databases, or headless browsers. `testkit` replaces those external dependencies with fast in-memory fakes (outbox mail, storage, cache, PubSub, Quiver, sessions, images, and cloned in-memory SQLite databases) wired to one controllable clock.

This page covers building test harnesses with `testkit.New` and `testkit.NewFor`, testing repositories against `sqlite.Memory(t)` and `testkit.Postgres(t)`, driving HTTP and Live views in process, running eval suites with `fletch test --evals`, and verifying custom adapters against Fletch's subsystem contract suites.

## Creating a test harness

Use `testkit.New(t, opts...)` for standalone route or module tests, or `testkit.NewFor(t, buildFn, opts...)` when testing your real application constructor from `bootstrap/app.go`. Both return a `*testkit.TK` whose resources close automatically via `t.Cleanup`.

`testkit.NewFor` passes a `testkit.Deps` struct containing all fakes on the test's virtual clock. Forward `d.Options()` into your app constructor so your production bootstrap uses the test fakes.

```go
func TestInvoiceFlow(t *testing.T) {
	tk := testkit.NewFor(t, func(d testkit.Deps) (*fletch.App, error) {
		cfg := config.Config{Env: "test"}
		cfg.Database = config.DatabaseConfig{
			URL:           ":memory:",
			AutoMigrate:   true,
			MigrationsDir: "../database/migrations",
		}
		return bootstrap.New(cfg, d.Options()...)
	},
		testkit.WithClockStart(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)),
	)

	if err := tk.App.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	res := tk.Get("/invoices").RequireStatus(http.StatusOK)
	_ = res
}
```

When `AutoMigrate` is enabled, migrations run in an `OnStart` hook, so call `tk.App.Start(ctx)` before sending requests. For a single-module test, skip `bootstrap` and mount only that module inside `buildFn`:

```go
tk := testkit.NewFor(t, func(d testkit.Deps) (*fletch.App, error) {
	app := fletch.New(d.Options()...)
	return app, app.Mount(billing.New(d.Nock))
}, testkit.WithMigrations(os.DirFS("../database/migrations")))
```

### Harness options and exposed fakes

| Option | Purpose |
| --- | --- |
| `testkit.WithClockStart(t)` | Set the virtual clock's starting timestamp (default `testkit.Epoch`, `2026-01-01T00:00:00Z`) |
| `testkit.WithMigrations(fsys)` | Apply SQL migrations from `fsys` (applying `-- +fletch up` sections) and attach `tk.DB` and `tk.Nock` |
| `testkit.WithTemplate(tmpl)` | Clone a pre-migrated `*sqlite.Template` instead of replaying migrations per test |
| `testkit.WithRoutes(fn)` | Register inline routes on the test app's router |
| `testkit.WithAppOptions(opts...)` | Append extra `fletch.Option` values after the fakes (overriding any fake you want to swap) |

Each `*testkit.TK` exposes `App`, `Clock`, `DB` (`*sqlite.DB`), `Nock` (`*nock.Database`), `Mail` (`*mail.OutboxMailer`), `Storage`, `Cache`, `PubSub`, `Quiver`, `Sessions`, `Images`, and `Jobs`.

## Testing with SQLite

### Direct Nock unit tests with `sqlite.Memory(t)`

When testing a store or service package directly without booting a full `fletch.App`, open a private in-memory Nock SQLite database with `sqlite.Memory(t)` from `github.com/fletchhq/fletch/nock/sqlite`.

```go
func TestOrderStore(t *testing.T) {
	db := sqlite.Memory(t)
	if _, err := db.Migrator(os.DirFS("../../database/migrations")).Up(t.Context()); err != nil {
		t.Fatal(err)
	}

	store := NewStore(db.Database)
	// exercise store queries against db...
	_ = store
}
```

`sqlite.Memory(t)` enables `foreign_keys`, sets a 5-second busy timeout, uses `BEGIN IMMEDIATE` write transactions, allows up to `sqlite.MemoryConns` (4) shared-cache connections so queries work alongside open transactions, normalizes constraint errors to `nock.ErrUniqueViolation` and `nock.ErrForeignKey`, and closes automatically in `t.Cleanup`.

### Fast SQLite template cloning

Replaying a large migration directory inside every subtest adds overhead. Build a migrated in-memory template once in `TestMain` with `testkit.NewTemplate` (or `sqlite.NewTemplate` for direct Nock tests), then clone that serialized image for each test.

```go
var dbTemplate *sqlite.Template

func TestMain(m *testing.M) {
	var err error
	dbTemplate, err = testkit.NewTemplate(context.Background(), os.DirFS("../database/migrations"))
	if err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestOrders(t *testing.T) {
	tk := testkit.New(t, testkit.WithTemplate(dbTemplate))
	_ = tk.Nock
}
```

Each test receives an isolated in-memory copy restored via SQLite's backup API, keeping parallel tests independent without touching disk.

## Isolated Postgres tests

When you need to test Postgres-specific SQL, advisory locks, partial indexes, or `quiver/postgres` against a real Postgres server, use `testkit.Postgres(t)`.

```go
func TestPostgresLedger(t *testing.T) {
	db := testkit.Postgres(t, testkit.WithPostgresMigrations(os.DirFS("../database/migrations")))
	// db is an isolated *sql.DB dropped automatically in t.Cleanup.
	_ = db
}
```

Set `FLETCH_TEST_POSTGRES_URL` (`testkit.PostgresEnv`) to an admin Postgres connection URL (for example `postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable`). If the variable is unset, `testkit.Postgres` calls `t.Skip` automatically so unit test runs stay green without Postgres running.

Under the hood, `testkit.Postgres` hashes the migration files to name a template database (`fletch_tpl_<hash>`), coordinates template creation across parallel test processes with `pg_advisory_lock`, clones a fresh `fletch_test_<rand>` database per test with `CREATE DATABASE ... TEMPLATE`, and drops it with `DROP DATABASE IF EXISTS ... WITH (FORCE)` when the test finishes.

## HTTP requests, uploads, and browser flows

Send in-process HTTP requests through `*testkit.TK` helpers or directly against any `http.Handler` with `testkit.Do`.

```go
res := tk.PostJSON("/api/orders", map[string]any{"sku": "arrow-12"}).RequireStatus(http.StatusCreated)

var created struct {
	ID string `json:"id"`
}
res.JSON(&created)
```

Available HTTP helpers:

- `tk.Get(path, hdr...)` sends a `GET` request with optional header `name, value` pairs.
- `tk.PostJSON(path, v, hdr...)` marshals `v` as JSON and sends `POST`.
- `tk.PostForm(path, form, hdr...)` sends `application/x-www-form-urlencoded` fields.
- `tk.PostMultipart(path, fields, files...)` builds a `multipart/form-data` upload from `testkit.FilePart{Field, Filename, ContentType, Body}` without writing temporary files.
- `testkit.Do(t, handler, req)` executes any `*http.Request` against any `http.Handler`.
- `*testkit.Response` exposes `Status`, `Header`, `Body`, `Text()`, `JSON(&v)`, and `RequireStatus(want)`.

For multi-step flows involving session cookies, CSRF tokens, or redirects, create an in-process browser client with `tk.Browser()`.

```go
b := tk.Browser()
b.PostForm("/login", map[string]string{
	"email":    "ada@example.com",
	"password": "correct-horse-battery-staple",
}).RequireStatus(http.StatusOK)

if b.Cookie("fletch_session") == "" {
	t.Fatal("expected session cookie")
}
```

`Browser` maintains a cookie jar and follows up to 10 same-host redirects by default (`b.FollowRedirects(false)` disables redirect following).

## Testing Live components without a browser

Drive Live components end to end over an in-process WebSocket transport (`testkit.MemServer`) with `tk.Live(path, opts...)` or standalone `testkit.OpenLive(t, handler, path, opts...)`.

```go
lv := tk.Live("/orders/42", testkit.WithHeader("Cookie", authCookie))
lv.Fill("note", "Leave at front porch")
lv.Submit("form", map[string]string{"note": "Leave at front porch"})
lv.Expect().Text("Leave at front porch")
lv.LastDiff().BytesAtMost(512)
```

`*testkit.LiveSession` fetches the initial dead render (`DeadRender()`), upgrades over the real Live WebSocket protocol, and mirrors every server diff into an in-memory DOM so `HTML()`, `Text()`, `Signal(name)`, and `Signals()` reflect what the server sent. You may also inspect rejected actions through `LastError()` (`*testkit.LiveError`), assert wire payload budgets with `LastDiff().BytesAtMost(n)`, and test reconnects with `Reconnect` and `Recovery`.

> [!NOTE]
> `LiveSession` applies server diffs without executing browser JavaScript, so client-side `data-f-show`, `data-f-text`, `data-f-attr`, and `data-f-bind` expressions are not evaluated in process.

## Virtual clocks, background jobs, and mail

Every time-sensitive fake in `testkit` shares `tk.Clock` (created with `testkit.NewClock(start)`):

- **Advance time without sleeping:** Call `tk.Clock.Advance(15 * time.Minute)` or `tk.Clock.Set(t)` to test cache TTL expiry, session expiration, rate limits, and scheduled Quiver jobs deterministically.
- **Drain jobs synchronously:** Call `n := tk.Jobs.RunDue(ctx)` to execute every due job and due schedule on the test goroutine (including jobs enqueued inside Nock or `*sql.Tx` transactions via `quiver.EnqueueTx` once committed).
- **Inspect captured mail:** Read messages recorded by `tk.Mail` (`*mail.OutboxMailer`) to assert recipients, subjects, rendered HTML/plain bodies, headers, and attachments.

```go
tk.Clock.Advance(time.Hour)
if ran := tk.Jobs.RunDue(t.Context()); ran != 1 {
	t.Fatalf("ran = %d, want 1", ran)
}
```

## Running tests and evals with `fletch test`

Run standard Go tests or AI evaluation suites through `fletch test`.

```sh
fletch test
fletch test -race ./modules/billing/...
fletch test --evals
fletch test --evals --baseline .fletch/evals/20261205T180000Z.json --tolerance 0.02 --json
```

Without `--evals`, `fletch test` forwards packages and flags directly to `go test` (defaulting to `./...` when no package is named).

With `--evals`, `fletch test`:

1. Runs tests tagged with `//go:build eval` (`go test -tags eval`) and sets `FLETCH_EVAL_REPORT_DIR` so `eval.Run` writes structured case reports.
2. Saves the combined run to `.fletch/evals/<UTC-timestamp>.json` (for example `.fletch/evals/20261205T180000Z.json`).
3. Compares each case against `--baseline` (or the most recent saved run in `.fletch/evals/`). A case regresses when a previously passing case fails or its score drops by more than `--tolerance` (default `0.05`).
4. Exits `1` if `go test` fails, any case fails its threshold, or any case regresses.

| Flag | Default | Purpose |
| --- | --- | --- |
| `--evals` | `false` | Run `//go:build eval` tests, record results in `.fletch/evals/`, and diff against a baseline |
| `--baseline <file>` | latest in `.fletch/evals/` | Specific prior eval run JSON file to compare against |
| `--tolerance <float>` | `0.05` | Maximum allowed score drop before a case is flagged as `REGRESSED` |
| `--json` | `false` | Emit `{run, cases, diff, ok}` as JSON (with `--evals`) |

Use `--` to stop `fletch test` flag parsing and pass all remaining arguments straight to `go test`.

## Provider contract test suites

When you implement a custom adapter for caching, mail, PubSub, background jobs, auth sessions, or object storage, run the matching Fletch contract suite from your adapter's `*_test.go` file. Each suite checks edge cases, concurrency, context cancellation, and secret redaction in `Describe()`.

| Subsystem | Package | Entry point |
| --- | --- | --- |
| Cache | `github.com/fletchhq/fletch/cache/cachetest` | `cachetest.Run(t, func(t *testing.T, now func() time.Time) cache.Cache)` |
| Mail | `github.com/fletchhq/fletch/mail/mailtest` | `mailtest.Run(t, func(t *testing.T) mail.Mailer)` |
| PubSub | `github.com/fletchhq/fletch/pubsub/pubsubtest` | `pubsubtest.RunDriverSuite(t, func(t *testing.T) pubsub.Broker, opts...)` |
| Quiver jobs | `github.com/fletchhq/fletch/quiver/quivertest` | `quivertest.RunDriverSuite(t, func(t *testing.T, clock func() time.Time) quiver.Driver, opts...)` |
| Auth sessions | `github.com/fletchhq/fletch/auth/authtest` | `authtest.RunSessions(t, func(t *testing.T, now func() time.Time) auth.SessionStore)` and `authtest.RunSessionManager(...)` |
| Storage | `github.com/fletchhq/fletch/storage/storagetest` | `storagetest.Run(t, func(t *testing.T) storage.Store)` |

Pass a factory that builds a fresh isolated instance per subtest (wired to the suite's virtual clock for cache, session, and job suites).

```go tab="Cache"
func TestMyCacheContract(t *testing.T) {
	cachetest.Run(t, func(t *testing.T, now func() time.Time) cache.Cache {
		return NewMyCache(t, WithClock(now))
	})
}
```

```go tab="Mail"
func TestMyMailerContract(t *testing.T) {
	mailtest.Run(t, func(t *testing.T) mail.Mailer {
		return NewMyMailer(t, testSMTPServer(t))
	})
}
```

```go tab="PubSub"
func TestMyBrokerContract(t *testing.T) {
	pubsubtest.RunDriverSuite(t, func(t *testing.T) pubsub.Broker {
		b := NewMyBroker(t)
		t.Cleanup(func() { _ = b.Close() })
		return b
	})
}
```

For PubSub and Quiver drivers that support transactional publishing or enqueuing, pass `pubsubtest.WithTx(beginFn)` or `quivertest.WithTx(beginFn)` to exercise commit and rollback guarantees. Quiver drivers that cannot guarantee priority/FIFO order (such as standard SQS queues) may pass `quivertest.WithoutOrdering()`.
