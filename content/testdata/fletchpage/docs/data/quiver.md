---
title: "Quiver: Jobs & Schedules"
description: "Run typed Go background jobs, cron schedules, unique keys, and transactional EnqueueTx with Quiver on memory, SQLite, Postgres, or Amazon SQS."
seoTitle: "Quiver: jobs and schedules · Fletch"
ogTitle: "Quiver jobs and schedules"
ogSubtitle: "Typed Go jobs, cron schedules, and EnqueueTx on SQLite, Postgres, or SQS."
ogImageAlt: 'Fletch docs card "Quiver jobs and schedules": typed Go jobs, cron, and EnqueueTx on SQLite, Postgres, or SQS.'
badge: "quiver"
package: "github.com/fletchhq/fletch/quiver"
packages:
  - 'github.com/fletchhq/fletch/quiver'
  - 'github.com/fletchhq/fletch/quiver/postgres'
  - 'github.com/fletchhq/fletch/quiver/sqlite'
  - 'github.com/fletchhq/fletch/quiver/sqs'
offline: "quiver"
---

Quiver (`github.com/fletchhq/fletch/quiver`) is Fletch's standalone background job and scheduling system. You define typed Go payloads, enqueue work inside or outside database transactions, run recurring cron schedules, and operate queues from the CLI or Dev Dashboard.

## Introduction

HTTP requests should return quickly, while slow work like sending emails, generating reports, or calling third-party APIs belongs in the background with retries and visibility. Quiver gives you at-least-once job delivery, isolated queue lanes, unique job deduplication, automatic lease heartbeats, and DST-safe cron schedules without pulling extra runtime dependencies into the core package.

The core `quiver` module uses only the Go standard library and includes an in-memory driver (`quiver.Memory()`). Durable backends live in standalone modules (`quiver/sqlite`, `quiver/postgres`, and `quiver/sqs`), so your binary only compiles the driver you deploy.

## Configuring a driver

In a Fletch app with `fletch.WithDB` on SQLite, Fletch wires `quiver/sqlite` automatically. To configure another backend or tune worker lanes, build a queue and pass it to `fletch.WithQuiver(q)`.

```go tab="SQLite"
import (
	"database/sql"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/quiver"
	"github.com/fletchhq/fletch/quiver/sqlite"
)

q := sqlite.New(db,
	quiver.WithConcurrency(8),
)

app := fletch.New(fletch.WithQuiver(q))
```

```go tab="Postgres"
import (
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/quiver"
	"github.com/fletchhq/fletch/quiver/postgres"
)

q, err := postgres.NewQueue(pool, nil,
	quiver.WithConcurrency(8),
)
if err != nil {
	return err
}

app := fletch.New(fletch.WithQuiver(q))
```

```go tab="Amazon SQS"
import (
	awssqs "github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/quiver"
	"github.com/fletchhq/fletch/quiver/sqs"
)

driver, err := sqs.New(sqsClient, map[string]string{
	"default": cfg.DefaultQueueURL,
	"mail":    cfg.MailQueueURL,
}, sqs.WithDeadLetter(cfg.DeadLetterQueueURL))
if err != nil {
	return err
}

q := quiver.New(driver,
	quiver.WithOutbox(sqlDB),
	quiver.WithScheduleDriver(scheduleDriver),
)

app := fletch.New(fletch.WithQuiver(q))
```

`quiver/sqlite` and `quiver/postgres` create their tables automatically on first use. If you prefer to manage those tables in your own SQL migrations, call `postgres.SchemaSQL()` and pass `postgres.WithoutAutoMigrate()` when creating the Postgres driver (or call `sqlite.NewWithTables` for custom SQLite table names).

`quiver/postgres` claims jobs with `SELECT ... FOR UPDATE SKIP LOCKED` and wakes workers with `LISTEN/NOTIFY`, falling back to polling when no notification arrives. `quiver/sqlite` uses a single-table `UPDATE ... RETURNING` claim over your existing pure-Go SQLite `*sql.DB`. `quiver/sqs` maps each Quiver queue name to an SQS queue URL, uses long polling (default 20s), renews visibility timeouts on every heartbeat (up to SQS's 12-hour limit), and batches `EnqueueMany` calls into groups of ten via `SendMessageBatch`.

> [!NOTE]
> `quiver/goqite` is deprecated and delegates directly to `quiver/sqlite`. Import `github.com/fletchhq/fletch/quiver/sqlite` for new code; existing SQLite job tables upgrade in place.

## Defining jobs and handlers

Every job payload is a Go struct implementing `quiver.JobArgs` with a single `Kind() string` method. Implement `Kind()` on a value receiver so every instance of the type produces the same string. When a job type should carry its own defaults for queue, priority, retry limit, timeout, backoff, or uniqueness window, implement `quiver.JobArgsWithDefaults`.

```go
package mail

import (
	"fmt"
	"time"

	"github.com/fletchhq/fletch/quiver"
)

type SendDigest struct {
	UserID int64 `json:"user_id"`
}

func (SendDigest) Kind() string { return "send_digest" }

func (d SendDigest) Defaults() quiver.JobDefaults {
	return quiver.JobDefaults{
		Queue:       "mail",
		Priority:    2,
		MaxAttempts: 5,
		Timeout:     time.Minute,
		UniqueKey:   fmt.Sprintf("digest:%d", d.UserID),
	}
}
```

You can scaffold a job type and handler registration inside a module with the CLI:

```sh
fletch make job mail send_digest
```

Register a handler either as a function with `quiver.Handle` or as a struct implementing `quiver.Worker[T]` (`Work(ctx context.Context, job *quiver.Job[T]) error`) with `quiver.HandleWorker`.

```go tab="Function handler"
quiver.Handle(q, func(ctx context.Context, job *quiver.Job[SendDigest]) error {
	return mailer.SendWeeklyDigest(ctx, job.Args.UserID)
})
```

```go tab="Worker struct"
type DigestWorker struct {
	Mailer *Mailer
}

func (w *DigestWorker) Work(ctx context.Context, job *quiver.Job[SendDigest]) error {
	return w.Mailer.SendWeeklyDigest(ctx, job.Args.UserID)
}

quiver.HandleWorker[SendDigest](q, &DigestWorker{Mailer: mailer})
```

Each handler receives `*quiver.Job[T]`, which exposes the decoded `Args` along with `ID`, `Queue`, `Priority`, `Attempt`, `MaxAttempts`, `Tags`, and `Meta`. If a stored payload fails to decode into `T`, Quiver discards the job immediately rather than retrying a permanent schema mismatch.

## Enqueueing jobs

Call `quiver.Enqueue` to add a single job, `quiver.EnqueueTx` to enqueue atomically inside an open database transaction, or `quiver.EnqueueMany` to store a batch in one round trip. Both `quiver.Enqueue` and `quiver.EnqueueTx` return `(string, error)` containing the job ID.

```go tab="Standard"
id, err := quiver.Enqueue(ctx, q, SendDigest{UserID: userID},
	quiver.OnQueue("mail"),
	quiver.Priority(1),
	quiver.In(5*time.Minute),
	quiver.Tags("digest", "weekly"),
	quiver.Meta("source", "signup"),
)
if err != nil {
	return err
}
```

```go tab="Transactional"
id, err := quiver.EnqueueTx(ctx, q, tx, SendDigest{UserID: userID},
	quiver.Unique("digest:42", quiver.UniqueFor(time.Hour)),
)
if err != nil {
	return err
}
```

```go tab="Batch"
ids, err := quiver.EnqueueMany(ctx, q,
	quiver.NewEnqueueItem(SendDigest{UserID: 1}),
	quiver.NewEnqueueItem(SendDigest{UserID: 2}, quiver.OnQueue("mail")),
)
if err != nil {
	return err
}
```

Options passed to `Enqueue`, `EnqueueTx`, or `NewEnqueueItem` override any defaults returned by `Defaults()`.

### Unique jobs and deduplication

Pass `quiver.Unique(key)` to prevent duplicate enqueues when a webhook or HTTP request is retried. While a job with the same `key` is pending or running, `quiver.Enqueue` becomes a no-op and returns the existing job's ID.

Add `quiver.UniqueFor(d)` to hold the key for duration `d` after the job completes, guaranteeing at most one run per window counted from completion time. On Amazon SQS, uniqueness works only on FIFO queues via SQS's 5-minute `MessageDeduplicationId` window, and `UniqueFor` is ignored. On a driver that does not implement `UniqueDriver`, `Unique` returns `quiver.ErrNoUnique`.

### Transactional enqueue and the SQL outbox

`quiver.EnqueueTx` ensures a job becomes visible to workers only if the surrounding database transaction commits. It accepts a `*nock.Transaction` (or any type with `StdTx() *sql.Tx`), a `*sql.Tx`, or a `pgx.Tx` when using `quiver/postgres`.

Drivers without native SQL transactions, such as `quiver/sqs`, gain `EnqueueTx` support when you pass `quiver.WithOutbox(sqlDB)` to `quiver.New`. Jobs are written into a `quiver_outbox` table inside your transaction and relayed asynchronously to the driver in batches of 100 after commit. A row that fails to decode or fails relay 10 times is dead-lettered (`dead_lettered_at`, `last_error`) and logged at error level so later rows continue relaying. Calling `EnqueueTx` without native transaction support or `WithOutbox` returns `quiver.ErrNoTx`.

## Outcomes, retries, and idempotency

The value returned from a handler determines how Quiver transitions the job:

- Returning `nil` marks the job completed.
- Returning any regular error, or panicking inside the handler, schedules a retry with backoff (`JobDefaults.Backoff`, `quiver.Backoff[T]`, or `quiver.WithBackoff`) up to `MaxAttempts`, after which the job moves to `failed`.
- Returning `quiver.Discard(err)` marks the job `failed` immediately without consuming remaining attempts.
- Returning `quiver.Snooze(d)` reschedules the job to run again after `d` without incrementing the attempt count.

> [!WARNING]
> Quiver guarantees at-least-once delivery. A worker crash, network interruption, or expired visibility timeout can cause a handler to run more than once, so write every handler to be idempotent.

When sending transactional email inside a Quiver worker, check `errors.Is(err, mail.ErrNotSent)` before retrying so uncertain network drops do not trigger duplicate messages. See [Emails & Mailers](/docs/web/emails-and-mailers) for the retry pattern.

## Queues, leases, and middleware

Configure separate concurrency lanes with `quiver.Queues` so a backlog of low-priority jobs cannot starve critical work. Attach lease heartbeats, retention limits, middleware, and observability through functional options on `quiver.New` (or `sqlite.New` / `postgres.NewQueue`).

```go
q := quiver.New(driver,
	quiver.Queues(
		quiver.QueueConfig{Name: "critical", Concurrency: 4},
		quiver.QueueConfig{Name: "mail", Concurrency: 2},
	),
	quiver.WithVisibilityTimeout(2*time.Minute),
	quiver.WithHeartbeat(30*time.Second),
	quiver.WithRetention(72*time.Hour),
	quiver.Use(quiver.Recover(), quiver.Logger(slog.Default())),
	quiver.WithObserver(obsProvider.QuiverObserver()),
)
```

While a handler runs, Quiver renews the job's lease every heartbeat interval (defaulting to one third of the visibility timeout). If a worker loses its lease, it cannot acknowledge the job later. Completed, failed, and cancelled jobs remain stored and inspectable until `WithRetention` expires (default 24 hours).

## Schedules and cron expressions

Recurring schedules are built directly into core `github.com/fletchhq/fletch/quiver`, with no separate cron submodule required. Across multiple worker processes sharing the same `ScheduleDriver`, each occurrence fires once and missed occurrences are skipped rather than replayed.

Quiver provides two registration functions:

- `quiver.Schedule[T](q, name, spec, fn, opts...)` enqueues a real typed `JobArgs` job on each tick, so every occurrence inherits queues, retries, timeouts, and job history.
- `quiver.Every(q, name, spec, fn)` runs a `func(context.Context) error` once per occurrence without retries.

Build a `quiver.Spec` with `quiver.Interval(d)`, `quiver.Cron(expr)` (UTC), or `quiver.CronIn(expr, loc)` (DST-safe in the given `*time.Location`). Both `Cron` and `CronIn` validate the 5-field cron expression and return `(quiver.Spec, error)`.

```go
denver, err := time.LoadLocation("America/Denver")
if err != nil {
	return err
}

daily, err := quiver.CronIn("0 8 * * *", denver)
if err != nil {
	return err
}

if err := quiver.Schedule(q, "daily-digest", daily, func() SendDigest {
	return SendDigest{UserID: 0}
}); err != nil {
	return err
}

if err := quiver.Every(q, "prune-temp", quiver.Interval(15*time.Minute), func(ctx context.Context) error {
	return pruneTempFiles(ctx)
}); err != nil {
	return err
}
```

When daylight saving time transitions occur, `quiver.CronIn` skips non-existent spring-forward hours and avoids firing twice during fall-back repeated wall-clock hours. Calling `Schedule` or `Every` on a queue without a `ScheduleDriver` returns `quiver.ErrNoPeriodic`. On Amazon SQS, pair the queue with `quiver.WithScheduleDriver(...)` backed by Postgres or SQLite to coordinate schedules across replicas.

## Operating queues, CLI, and Dev Dashboard

Start a dedicated worker process from your compiled application binary, or proxy the same command through `fletch work` during development. Pass `--queues` to drain only specific lanes.

```sh
./my-app work --queues=critical,mail
```

Each listed queue keeps its configured lane concurrency, or uses the default concurrency when no lane was declared. `work` refuses to start against the in-memory driver because a separate process cannot see jobs enqueued in another process's memory.

### `fletch jobs` CLI

Inspect and manage shared queues (`quiver/sqlite` or `quiver/postgres`) from the terminal with `fletch jobs` inside an app directory, or directly via your compiled binary (`./my-app jobs ...`).

```sh
fletch jobs list --queue mail --state failed --limit 50
fletch jobs stats --json
fletch jobs retry <job-id>
fletch jobs cancel <job-id>
fletch jobs pause mail
fletch jobs resume mail
```

From Go code, every queue also implements `quiver.Manager` (`Jobs`, `Job`, `JobCounts`, `QueueStats`, `Retry`, `Cancel`, `Delete`, `Purge`, `PauseQueue`, `ResumeQueue`, `ScheduleStates`, `RunScheduleNow`). Drivers without the `admin` capability return `quiver.ErrNotManaged`.

### Dev Dashboard Jobs panel

When you run `fletch dev`, open the **Jobs** tab in the Dev Dashboard (`http://127.0.0.1:4000`) to inspect queues live. The header shows a chip per queue with pending, running, and failed counts alongside a **Pause/Resume** toggle. You can filter by state (`All`, `Pending`, `Running`, `Dead`, `Completed`, `Cancelled`, `Scheduled`), open a drawer to inspect payloads, tags, metadata, and error traces, trigger **Retry**, **Cancel**, **Delete**, or **Purge**, and click **Run now** on any registered schedule.

### Testing with a virtual clock

In tests built with `testkit`, advance the virtual clock and flush due jobs synchronously on the test goroutine instead of sleeping:

```go
tk.Clock.Advance(25 * time.Hour)
n, err := tk.Jobs.RunDue(ctx)
```

This exercises delayed jobs (`quiver.In`, `quiver.At`), retry backoffs, `quiver.Snooze`, and recurring schedules deterministically. If you write a custom `quiver.Driver`, validate it against the conformance suite with `quivertest.RunDriverSuite`.

## Reference

### Drivers and capabilities

Every backend implements `quiver.Driver` and opts into additional behavior through capability interfaces (`TxDriver`, `UniqueDriver`, `ScheduleDriver`, `AdminDriver`, `Waker`). Inspect active capabilities at runtime via `q.Describe().Capabilities`.

| Module | Storage | `tx` | `unique` | `schedule` | `admin` |
| --- | --- | --- | --- | --- | --- |
| `quiver` | In-memory (`quiver.Memory()`) | Native | Native | Native | Native |
| `quiver/sqlite` | Pure-Go SQLite (`*sql.DB`) | Native | Native | Native | Native |
| `quiver/postgres` | Postgres (`*pgxpool.Pool`) | Native | Native | Native | Native |
| `quiver/sqs` | Amazon SQS (`aws-sdk-go-v2`) | Via `WithOutbox(db)` | FIFO queues only | Via `WithScheduleDriver` | No (`ErrNotManaged`) |

### Enqueue options

| Option | Effect |
| --- | --- |
| `quiver.OnQueue(name)` | Routes the job to `name`, overriding `Defaults().Queue` |
| `quiver.Priority(p)` | Sets priority from `1` (most urgent) to `4` (default `2`) |
| `quiver.In(delay)` | Delays first execution by `delay` from the queue's clock |
| `quiver.At(t)` | Delivers the job no earlier than `t` |
| `quiver.MaxAttempts(n)` | Caps total delivery attempts before marking the job failed |
| `quiver.Timeout(d)` | Cancels the handler context after `d` on each attempt |
| `quiver.Unique(key, opts...)` | Deduplicates pending/running jobs; add `quiver.UniqueFor(d)` for a post-completion window |
| `quiver.Tags(tags...)` | Attaches string tags for filtering in CLI and dashboard tools |
| `quiver.Meta(key, value)` | Attaches a metadata key-value pair to the job |

### Queue options

| Option | Effect |
| --- | --- |
| `quiver.Queues(configs...)` | Configures per-queue worker pools via `quiver.QueueConfig{Name, Concurrency}` |
| `quiver.WithConcurrency(n)` | Sets default concurrency for queues without an explicit lane |
| `quiver.WithVisibilityTimeout(d)` | Sets lease duration before a stalled job becomes claimable again |
| `quiver.WithHeartbeat(d)` | Sets lease renewal interval for running jobs |
| `quiver.WithRetention(d)` | Sets how long finished jobs remain stored (default `24h`) |
| `quiver.WithBackoff(fn)` | Overrides the queue's default retry backoff curve |
| `quiver.WithOutbox(db)` | Enables `EnqueueTx` via a SQL `quiver_outbox` relay table |
| `quiver.WithScheduleDriver(sd)` | Supplies a schedule store for drivers without native schedules |
| `quiver.Use(mw...)` | Wraps handlers with middleware such as `quiver.Recover()` and `quiver.Logger(...)` |
| `quiver.WithObserver(o)` | Reports queue and job lifecycle telemetry |
