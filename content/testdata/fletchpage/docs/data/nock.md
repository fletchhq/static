---
title: "Nock Database Toolkit"
description: "Define Go schemas, generate offline SQL migrations, run typed SQLite and Postgres queries, and tune pgx pools with Nock and data/postgres."
seoTitle: "Nock database toolkit · Fletch"
ogTitle: "Nock database toolkit"
ogSubtitle: "Go schemas, offline migrations, typed SQL, and pgx pools."
ogImageAlt: "Fletch Nock docs card titled \"Nock database toolkit\" covering Go schemas, offline SQL migrations, typed queries, and pgx pools."
badge: "nock"
package: "github.com/fletchhq/fletch/nock"
packages:
  - 'github.com/fletchhq/fletch/nock'
  - 'github.com/fletchhq/fletch/nock/schema'
  - 'github.com/fletchhq/fletch/data/postgres'
offline: "data-and-migrations"
---

Nock (`github.com/fletchhq/fletch/nock`) is Fletch's standalone, pure-Go database toolkit. You declare tables in Go, generate plain SQL migrations offline, apply them with a built-in migrator, and query SQLite or Postgres through a compile-time-typed SQL builder.

## Introduction

Many Go apps split their data layer across separate tools: an external binary for schema diffs, a second tool for migrations, a code generator tied to a live database, and raw `database/sql` scanning everywhere else. Nock pulls those steps into one cohesive workflow with zero upward framework dependencies. You can use it inside a Fletch app or import it into any standalone Go project.

Nock is a SQL toolkit, not an ActiveRecord ORM. Rows are plain Go structs, queries are explicit values you can inspect with `ToSQL`, and relations load only when you ask for them. SQLite runs on pure-Go `modernc.org/sqlite` (`CGO_ENABLED=0`), and Postgres runs on a native `pgx/v5` pool.

The typical workflow has five steps:

1. Declare tables in `modules/<domain>/schema/schema.go` (or `modules/<domain>/schema.go`).
2. Run `fletch db generate [name]` to diff your schemas against `database/migrations/snapshot.json` and write a timestamped SQL migration.
3. Run `fletch db migrate` to apply pending migrations.
4. Run `fletch gen` to generate `schema_gen.go` with typed table descriptors, row structs, and input structs.
5. Query through `nock.Select`, `nock.Insert`, `nock.Update`, and `nock.Delete`.

## Opening a database

Open a Nock database with `nock/sqlite` for local development or single-node production, or `nock/postgres` for Postgres. Pass `.StdDB()` to `fletch.WithDB` so the rest of the application can reach the database through `fletch.DB(ctx)`.

```go tab="SQLite"
import (
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/nock/sqlite"
)

db, err := sqlite.Open("storage/app.db")
if err != nil {
	return err
}
defer db.Close()

app := fletch.New(fletch.WithDB(db.StdDB()))
```

```go tab="Postgres"
import (
	"context"
	"time"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/nock/postgres"
)

db, err := postgres.Open(ctx, cfg.DatabaseURL,
	postgres.WithMaxConns(25),
	postgres.WithMinConns(4),
	postgres.WithAcquireTimeout(3*time.Second),
	postgres.WithStatementTimeout(10*time.Second),
	postgres.WithReplica(cfg.ReadReplicaURL),
)
if err != nil {
	return err
}
defer db.Close()

app := fletch.New(fletch.WithDB(db.StdDB()))
```

`sqlite.Open` enables foreign keys, sets a 5-second busy timeout, uses `BEGIN IMMEDIATE` for write transactions, stores timestamps in SQLite's native format, and switches file databases to WAL mode. Any setting you pass directly in the DSN takes precedence over those defaults.

`postgres.Open` builds a `pgx/v5` pool that connects lazily unless `WithMinConns` requests warm connections. Errors returned from `Open` never include your DSN or password. When you need `pgx`-native features such as `COPY`, call `db.Pool()` (or `db.ReplicaPool()` for the replica). Passing `postgres.WithReplica(dsn)` routes plain reads outside transactions to the replica pool; wrap a query with `nock.OnPrimary` when a read must hit the primary right after a write.

## Connection pools (`data/postgres`)

If you use plain `database/sql` or raw `pgxpool` without Nock's query builder, `github.com/fletchhq/fletch/data/postgres` gives you a configured Postgres connection pool with credential-redacted errors, read-replica routing, and query tracing.

Open a pool with `postgres.OpenPool` and pass functional options to bound pool size, connection acquisition, and server-side query execution time.

```go
import (
	"context"
	"time"

	"github.com/fletchhq/fletch/data/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

replicaPool, err := pgxpool.New(ctx, cfg.ReadReplicaURL)
if err != nil {
	return err
}
defer replicaPool.Close()

pool, err := postgres.OpenPool(ctx, cfg.DatabaseURL,
	postgres.WithMaxConns(25),
	postgres.WithMinConns(4),
	postgres.WithMaxConnLifetime(30*time.Minute),
	postgres.WithAcquireTimeout(3*time.Second),
	postgres.WithStatementTimeout(10*time.Second),
	postgres.WithReplica(replicaPool),
	postgres.WithObserver(obsProvider.DataObserver()),
)
if err != nil {
	return err
}
defer pool.Close()
```

`*postgres.Pool` embeds `*sql.DB` backed by the same underlying `pgxpool.Pool`, so you can pass `pool` directly to `fletch.WithDB(pool)` or any `database/sql` caller. Use these methods to access the underlying pools:

- `pool.Pool()` returns the primary `*pgxpool.Pool` for `pgx`-native operations such as `COPY` or batches.
- `pool.Replica()` returns a `*sql.DB` view of the read replica set via `WithReplica`, or falls back to the primary `*sql.DB` when no replica is configured. Read paths can always call `pool.Replica()` unconditionally.
- `pool.ReplicaPool()` returns the replica's `*pgxpool.Pool`, or `nil` if none was passed.
- `pool.Describe()` returns a `data.Description` with pool settings and connection metadata, with credentials redacted for `fletch ax inspect`.
- `pool.Close()` closes the `*sql.DB` views and the primary pool. A replica pool passed to `WithReplica` remains owned by the caller, so close it separately.

`WithAcquireTimeout` bounds how long the `*sql.DB` view waits for a free pool slot before failing. `WithStatementTimeout` sets Postgres's `statement_timeout` runtime parameter on every connection; for a single call, pass a `context.Context` with a deadline so `pgx` sends a cancel request when the deadline expires.

If you only need a single `*sql.DB` without native pool access, `postgres.Open(dsn)` returns a `*postgres.DB` wrapping `*sql.DB` with redacted `Describe()` output and no initial I/O.

> [!TIP]
> For read-heavy endpoints that still hit the database repeatedly even with a read replica, pair `Replica()` with Fletch's [Caching](/docs/data/cache) package to keep hot lookups in memory, Postgres, or Redis.

## Declarative schemas (`nock/schema`)

Define tables in Go with `schema.Table(name, parts...)` and `schema.Col(name)`. In a Fletch app, place each module's tables in `modules/<domain>/schema/schema.go` or `modules/<domain>/schema.go`. Both `fletch db generate` and `fletch gen` read these files via the Go AST without compiling or booting your application.

```go
package billing

import "github.com/fletchhq/fletch/nock/schema"

var Tables = []*schema.TableDef{
	schema.Table("invoices",
		schema.Col("id").UUID().PrimaryKey(),
		schema.Col("org_id").UUID().NotNull().References("orgs.id").OnDelete(schema.Cascade),
		schema.Col("number").VarChar(64).NotNull().Unique(),
		schema.Col("status").Text().NotNull().Default("'draft'").Check("status IN ('draft','open','paid','void')"),
		schema.Col("amount_cents").BigInt().NotNull().Check("amount_cents >= 0"),
		schema.Col("tax_rate").Numeric(5, 4).NotNull().Default("0"),
		schema.Col("metadata").JSONB().Null(),
		schema.Col("issued_at").Timestamptz().Null(),
		schema.Timestamps(),
	).
		Index("org_id", "status").
		UniqueNamed("invoices_org_number_uniq", "org_id", "number").
		PartialIndex("invoices_open_org_idx", "status = 'open'", "org_id"),
}
```

Indexes chain directly off the `*schema.TableDef` returned by `schema.Table`. Keep your definitions in a slice such as `Tables` rather than a package-level `var Invoices`: `fletch gen` emits `Invoices`, `InvoicesRow`, `InvoicesNew`, `InvoicesPatch`, and `InvoicesTable` into `schema_gen.go` in the same package, and a hand-written variable with the same name would collide.

A table belongs to the module that declares it. Foreign keys may reference tables in other modules, and the migration generator sorts tables topologically so referenced tables are created first.

> [!DIAGNOSTIC]
> `fletch check` enforces module schema boundaries. If one module imports another module's `schema` package directly, `fletch check` fails with `W0511`.

### Customizing generated Go names

When a table's generated identifier conflicts with another type in the same package, `fletch gen` stops and tells you which file owns the existing name. You may either rename your type or set a custom prefix with `.GoName(...)`.

```go
schema.Table("invoices",
	// ...columns...
).GoName("InvoiceRecord")
```

`GoName("InvoiceRecord")` changes the generated variable to `InvoiceRecord` and the types to `InvoiceRecordRow`, `InvoiceRecordNew`, `InvoiceRecordPatch`, and `InvoiceRecordTable`. Row field names, SQL statements, and the migration snapshot stay untouched, so changing `GoName` never triggers a migration.

### Soft deletes

Nock handles soft deletes explicitly through schema helpers and query predicates. There are no hidden global scopes that rewrite your queries behind the scenes.

Add a nullable `deleted_at` timestamp column with `schema.SoftDeletes()`, or choose a custom column name with `schema.SoftDeletesColumn("archived_at")`. Pair it with `UniquePartialIndex` when columns like `email` must remain unique among active rows while allowing soft-deleted values to be reused.

```go
var Tables = []*schema.TableDef{
	schema.Table("users",
		schema.Col("id").UUID().PrimaryKey(),
		schema.Col("email").Text().NotNull(),
		schema.Timestamps(),
		schema.SoftDeletes(),
	).UniquePartialIndex("users_email_active_uq", "deleted_at IS NULL", "email"),
}
```

Filter active or trashed records explicitly using `nock.WhereNotDeleted(col)` and `nock.WhereTrashed(col)`, or accept a `nock.TrashScope` (`nock.ActiveOnly`, `nock.WithTrashed`, or `nock.OnlyTrashed`) when callers choose visibility.

```go
cond := scope.Where(Users.DeletedAt)
q := nock.Select(Users.AllColumns()...).From(Users).Where(cond)
```

Use Nock's dedicated builders to soft-delete, restore, or permanently remove rows:

```go
// Mark matching rows as deleted.
_, err := nock.Exec(ctx, db,
	nock.SoftDelete(Users, Users.DeletedAt, time.Now().UTC()).Where(Users.ID.Eq(id)),
)

// Clear deleted_at on matching rows.
_, err = nock.Exec(ctx, db,
	nock.Restore(Users, Users.DeletedAt).Where(Users.ID.Eq(id)),
)

// Permanently remove matching rows.
_, err = nock.Exec(ctx, db,
	nock.ForceDelete(Users).Where(Users.ID.Eq(id)),
)
```

`nock.SoftDelete`, `nock.Restore`, and `nock.ForceDelete` enforce the same unscoped-mutation guard as `Update` and `Delete`, returning `nock.ErrUnscopedMutation` if you omit `Where`.

### Vector columns and custom index methods

Declare fixed-dimension vector columns with `ColumnDef.Vector(dim)` and backend-specific index methods with `TableDef.IndexUsing(name, method, opclass, cols...)`.

```go
var Tables = []*schema.TableDef{
	schema.Table("documents",
		schema.Col("id").UUID().PrimaryKey(),
		schema.Col("content").Text().NotNull(),
		schema.Col("embedding").Vector(1536).NotNull(),
	).IndexUsing("documents_embedding_idx", "hnsw", "vector_cosine_ops", "embedding"),
}
```

On Postgres, `fletch db generate` emits `CREATE EXTENSION IF NOT EXISTS vector`, maps `Vector(1536)` to `vector(1536)`, and generates `CREATE INDEX ... USING hnsw (embedding vector_cosine_ops)`. On SQLite, the column maps to a `BLOB` storing little-endian `float32` values and the `IndexUsing` statement is skipped.

If you want a ready-made vector store and retrieval helpers built on Nock, see the [AI Kit ecosystem package](/docs/ecosystem/aikit).

## Generating and running migrations

Nock tracks your schema state in `database/migrations/snapshot.json` and emits plain SQL files into `database/migrations/` using `-- +fletch up` and `-- +fletch down` markers. You do not need Atlas, Goose, or any external binary installed.

Generate a migration after editing a `schema.go` file, then apply it and regenerate your typed table descriptors:

```sh
fletch db generate add_invoices
fletch db migrate
fletch gen
```

When you rename a column or table, pass `--rename` so the differ emits a rename rather than a drop and recreate:

```sh
fletch db generate rename_invoice_total --rename invoices.total_cents:amount_cents
```

For Postgres extensions, triggers, custom functions, or data backfills that belong in raw SQL, scaffold a hand-written migration instead:

```sh
fletch make migration backfill_invoice_numbers --sql
```

The built-in migrator (`nock/migrate`) validates SHA-256 checksums on applied migrations and takes a Postgres advisory lock (or SQLite transaction lock) while migrating, so multiple replicas booting at the same time do not race. You can also run migrations from Go code using `db.Migrator(fsys).Up(ctx)`.

## Querying with Nock

Run `fletch gen` to generate `schema_gen.go` alongside each schema file. For a table named `invoices`, Nock generates:

- `Invoices`: the table descriptor with typed column fields (`Invoices.ID`, `Invoices.Status`, `Invoices.AmountCents`) and `Invoices.AllColumns()`.
- `InvoicesRow`: the plain Go struct scanned by `nock.All` and `nock.One`.
- `InvoicesNew`: the insert struct where columns with defaults or `NULL` use `nock.Optional[T]`.
- `InvoicesPatch`: the update struct where every column is `nock.Optional[T]`, providing `.Assignments()` for partial updates.

### Selecting, inserting, updating, and deleting

Build queries as Go values and execute them with `nock.All`, `nock.One`, `nock.Scalar`, or `nock.Exec`.

```go
// Select rows with conditional filters.
rows, err := nock.All[InvoicesRow](ctx, db,
	nock.Select(Invoices.AllColumns()...).
		From(Invoices).
		Where(
			Invoices.OrgID.Eq(orgID),
			nock.When(status != "", Invoices.Status.Eq(status)),
		).
		OrderBy(Invoices.CreatedAt.Desc()).
		Limit(20),
)

// Insert a row.
_, err = nock.Exec(ctx, db,
	nock.Insert(Invoices).Row(InvoicesNew{
		ID:          invoiceID,
		OrgID:       orgID,
		Number:      "INV-1001",
		AmountCents: 4900,
	}),
)

// Patch selected columns only.
_, err = nock.Exec(ctx, db,
	nock.Update(Invoices).
		Set(InvoicesPatch{
			Status: nock.Some("paid"),
		}.Assignments()...).
		Where(Invoices.ID.Eq(invoiceID)),
)
```

`nock.When(cond, expr)` includes a predicate only when `cond` is true, keeping dynamic filter lists clean without manual `if` branches. Use `nock.Some(v)` to set a field in a `New` or `Patch` struct, `nock.Null[T]()` to write SQL `NULL`, or leave the field at its zero value to omit it from the statement.

For upserts and returning clauses, chain `.OnConflict(...)` and `.Returning(...)` onto `nock.Insert`. For CTEs, start with `nock.With(...)`. Whenever a query needs dialect-specific SQL outside the builder, drop in `nock.Raw(...)`, and inspect any generated statement with `q.ToSQL(nock.Postgres)` or `q.ToSQL(nock.SQLite)`.

> [!WARNING]
> `nock.Update` and `nock.Delete` refuse to run without a `Where` clause, returning `nock.ErrUnscopedMutation`. Call `.AllowUnscoped()` only when you intend to modify or delete every row in a table.

### Text search, pagination, and safe sorting

Use Nock's escaped string matchers whenever a search term comes from user input. `Contains`, `HasPrefix`, and `HasSuffix` escape `%`, `_`, and `\` automatically; `ContainsFold`, `HasPrefixFold`, and `HasSuffixFold` perform case-insensitive matching (`ILIKE` on Postgres, `LOWER(col) LIKE LOWER(?)` on SQLite). Avoid passing user input directly to raw `Like` or `ILike`.

Combine `nock.SortMap` with `nock.Paginate` to handle search, user-selected sort orders, and 1-based pagination safely:

```go
var invoiceSorts = nock.SortMap{
	"created_at": Invoices.CreatedAt,
	"amount":     Invoices.AmountCents,
	"number":     Invoices.Number,
}

q := nock.Select(Invoices.AllColumns()...).
	From(Invoices).
	Where(nock.When(term != "", Invoices.Number.ContainsFold(term))).
	OrderBy(invoiceSorts.Orders(sortParam, Invoices.CreatedAt.Desc())...)

page, err := nock.Paginate[InvoicesRow](ctx, db, q, pageNum, 25)
```

`invoiceSorts.Orders(sortParam, fallback...)` parses comma-separated keys such as `"-amount,number"` (a leading `-` means descending), ignores unknown or repeated keys, and falls back to the default ordering so client input never reaches SQL directly. `nock.Paginate` runs both the count and the page select and returns a `nock.PageResult[T]` with `Items`, `Page`, `PerPage`, `Total`, `TotalPages`, `HasPrev`, and `HasNext`. Wrap `Paginate` in `nock.ReadOnlyTx` when the count and page slice must observe the exact same snapshot.

### Aggregates and cross-dialect timestamps

Nock includes aggregate helpers for reporting queries: `nock.CountAll()`, `nock.CountCol(e)`, `nock.CountDistinct(e)`, `nock.Sum(e)`, `nock.Avg(e)`, `nock.Min(e)`, `nock.Max(e)`, and `nock.Coalesce(e, fallback)`. To count the total rows any `Select` query produces without running it manually, call `nock.Count(ctx, db, q)`.

SQLite returns expressions like `MIN(created_at)` as text, while Postgres returns native `time.Time` values. Scanning into `nock.Scalar[time.Time]`, `*time.Time`, `nock.Time`, or `nock.NullTime` handles both dialects transparently. For plain `database/sql` callers outside Nock, `data.Time` and `data.NullTime` provide the same scanning behavior.

### Explicit preloading

Nock never executes hidden queries when you read a struct field. To fetch related records in a bounded number of batch queries, call `nock.Preload` with `nock.BelongsTo` or `nock.HasMany`:

```go
err := nock.Preload(
	ctx,
	db,
	invoices,
	nock.BelongsTo(/* org relation */),
	nock.HasMany(/* line items relation */),
)
```

### Transactions, RLS hooks, and sentinel errors

Wrap multi-statement writes in `nock.Tx` and consistent multi-query reads in `nock.ReadOnlyTx` (which runs `PRAGMA query_only` on SQLite and `SET TRANSACTION READ ONLY` on Postgres).

```go
err := nock.Tx(ctx, db, func(tx nock.Executor) error {
	if _, err := nock.Exec(ctx, tx, nock.Insert(Invoices).Row(inv)); err != nil {
		return err
	}
	return nil
})
```

On Postgres, use `postgres.WithTxHook` when opening the database and `postgres.SetLocal(ctx, tx, "app.tenant_id", tenantID)` inside the hook to populate session parameters for Row-Level Security (RLS) policies on every transaction. For per-operation timeouts inside a transaction, derive a context with `postgres.StatementTimeout(ctx, 2*time.Second)`.

If you already hold a `*sql.Tx` started outside Nock, adopt it with `nock.WrapTx(tx, nock.SQLite, nock.WithErrorMapper(sqlite.NormalizeError))` (or `postgres.NormalizeError`) so sentinel error mapping still applies.

Both `nock/sqlite` and `nock/postgres` normalize driver errors to package-level sentinels you can match with `errors.Is`. `nock.ErrNotFound` implements `NotFound() bool`, so returning it directly from a typed Fletch route automatically produces an HTTP `404` response.

## Testing and inspection

In tests, `sqlite.Memory(t)` creates an isolated in-memory database that closes automatically when the test finishes. When a test package has many tests running against the same migrated schema, snapshot the migrated database once with `sqlite.NewTemplate(ctx, migrationsFS)` in `TestMain` and call `tmpl.Clone(t)` in each test for fast, isolated copies.

To inspect declared schemas, foreign keys, and indexes from the terminal or an AI coding agent, run:

```sh
fletch ax inspect schema --json
```

In development (`fletch dev`), passing `nock.WithObserver` or `postgres.WithObserver` feeds executed statements into the Dev Dashboard's **Database** panel, where you can browse tables, inspect applied migrations, and run read-only SQL queries.

## Reference

### Schema column types

| Method | SQL type |
| --- | --- |
| `UUID()` | `TEXT` on SQLite, `UUID` on Postgres |
| `Text()` | Unbounded text |
| `VarChar(n)` | Length-constrained string |
| `SmallInt()` / `Int()` / `BigInt()` | 16-bit, 32-bit, and 64-bit signed integers |
| `Bool()` | Boolean |
| `Float()` | Double-precision floating point |
| `Numeric(p, s)` | Exact decimal with precision `p` and scale `s` |
| `Timestamp()` / `Timestamptz()` | Timestamp without or with time zone |
| `Date()` | Calendar date |
| `JSONB()` | Structured JSON column |
| `Bytes()` | Binary data (`BLOB` / `BYTEA`) |
| `Vector(dim)` | `BLOB` on SQLite, `vector(dim)` on Postgres |

### Table options and index methods

| Method | Behavior |
| --- | --- |
| `Index(cols...)` | Index named `<table>_<cols>_idx` |
| `Unique(cols...)` | Unique index named `<table>_<cols>_key` |
| `IndexNamed(name, cols...)` | Index with an explicit database name |
| `UniqueNamed(name, cols...)` | Unique index with an explicit database name |
| `PartialIndex(name, where, cols...)` | Filtered index with a `WHERE` predicate |
| `UniquePartialIndex(name, where, cols...)` | Filtered unique index on both SQLite and Postgres |
| `IndexUsing(name, method, opclass, cols...)` | Postgres index with explicit access method and operator class |
| `GoName(prefix)` | Overrides the generated Go identifier prefix without affecting SQL |

### `fletch db` CLI commands

| Command | Purpose |
| --- | --- |
| `fletch db generate [name]` | Diffs module schemas against `snapshot.json` and writes a migration (`--dialect`, `--rename`, `--non-interactive`, `--dry-run`, `--json`) |
| `fletch db migrate` | Applies all pending SQL migrations |
| `fletch db rollback` | Rolls back the most recent migration |
| `fletch db status` | Shows applied and pending migrations |
| `fletch db fresh` | Drops all tables and re-runs every migration |
| `fletch db seed` | Runs seeders in `database/seeders/` |

### `data/postgres.OpenPool` options

| Option | Purpose |
| --- | --- |
| `WithMaxConns(n)` | Caps the maximum `pgxpool` connection count |
| `WithMinConns(n)` | Keeps `n` warm connections open |
| `WithMaxConnLifetime(d)` | Closes and recycles connections older than `d` |
| `WithAcquireTimeout(d)` | Bounds how long the `*sql.DB` view waits for a pool slot |
| `WithStatementTimeout(d)` | Sets Postgres `statement_timeout` on every connection |
| `WithReplica(pool)` | Attaches a caller-owned `*pgxpool.Pool` returned by `Pool.Replica()` |
| `WithObserver(o)` | Bridges `pgx` query tracing to a `data.Observer` |

### Sentinel errors

| Error | Condition |
| --- | --- |
| `nock.ErrNotFound` | `One` or `Scalar` returned zero rows (also implements `NotFound() bool`) |
| `nock.ErrUniqueViolation` | Insert or update violated a `UNIQUE` or primary key constraint |
| `nock.ErrForeignKey` | Insert, update, or delete violated a foreign key constraint |
| `nock.ErrUnscopedMutation` | `Update`, `Delete`, `SoftDelete`, `Restore`, or `ForceDelete` ran without `Where` or `AllowUnscoped()` |
