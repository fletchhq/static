---
title: "Quickstart: First Feature"
description: "Build a tasks feature in a fresh Fletch v0.3.0 app with a Nock table, typed SQL queries, a validated HTML form route, a Crest view, and a module test."
seoTitle: "Quickstart: first feature · Fletch"
ogTitle: "Quickstart: first feature"
ogSubtitle: "Build a tasks slice with Nock, typed routes, Crest, and tests."
ogImageAlt: "Fletch docs card titled \"Quickstart: first feature\" on building a tasks slice with Nock, typed routes, Crest, and tests."
package: "github.com/fletchhq/fletch"
packages:
  - "github.com/fletchhq/fletch"
  - "github.com/fletchhq/fletch/nock"
  - "github.com/fletchhq/fletch/router"
  - "github.com/fletchhq/fletch/crest"
  - "github.com/fletchhq/fletch/testkit"
offline: "quickstart"
---

This walkthrough builds a complete `tasks` feature in a fresh Fletch application. By the end, you will have a Nock table and SQL migration, compile-time-typed queries, a validated HTML form route, a Crest view, and an isolated module test.

## Introduction

Fletch organizes features as vertical slices under `modules/`. Instead of scattering one feature across global `models/`, `controllers/`, and `views/` trees, a module holds its own schema, queries, service methods, routes, templates, and tests together.

If you have not installed `fletch 0.3.0` yet, follow [Installation](/docs/getting-started/installation) first.

## Creating the application

Scaffold a new project and fetch its Go dependencies.

```sh
fletch new myapp
cd myapp
go mod tidy
```

Run `fletch dev`, `fletch build`, and the rest of the commands in this guide from inside `myapp/`. If you are testing against an unreleased local checkout of Fletch, pass `--fletch-path /path/to/fletch` to `fletch new`.

A default app compiles as pure Go with `CGO_ENABLED=0` and needs no Node on `PATH`. In development, it uses an embedded SQLite database at `storage/app.db` with `auto_migrate: true`. Production config in `config/environments/production.yaml` sets `auto_migrate: false` so migrations run explicitly during deploys.

If your frontend needs an import map or a Vite setup, pass `--js esbuild|importmap|vite` (and `--pm npm|pnpm|bun` with `--js vite`) to `fletch new`. See [Assets & Images](/docs/web/assets-and-images) for frontend pipeline options.

`fletch new` writes the modular monolith layout below.

```text
myapp/
  main.go                # calls bootstrap.App().Main(context.Background())
  bootstrap/
    app.go               # wires config, database, and app.Mount(...)
    assets.go            # asset embedding and manifest wiring
    storage.go           # storage backend setup
  config/                # base YAML and config/environments/*.yaml
  modules/
    home/                # starter vertical slice
  ui/
    layouts/
      app.crest          # shared HTML page layout
    components/          # shared Crest primitives
    partials/            # shared fragments (nav, header, flash)
  database/
    migrations/          # SQL migrations and snapshot.json
  resources/             # source CSS and JS
  public/                # static files served as-is
  storage/               # local SQLite file (storage/app.db) and uploads
  tests/                 # cross-module integration tests
```

## Scaffolding the tasks module

Generate a new vertical slice for tasks with `fletch make module`.

```sh
fletch make module tasks
```

This writes `modules/tasks/` containing `module.go`, `routes.go`, `handlers.go`, `service.go`, `store.go`, `schema/schema.go`, `views/`, `jobs.go`, `events.go`, `policy.go`, and `module_test.go`. Putting table declarations inside `modules/tasks/schema/` keeps generated table types in their own package namespace so any package inside the module can import them.

The generator also registers the module in `bootstrap/app.go` next to the starter `home` module.

```go
if err := app.Mount(
	home.New(db, "myapp"),
	tasks.New(db),
); err != nil {
	return nil, fmt.Errorf("mount modules: %w", err)
}
```

If a directory exists under `modules/` without a matching `app.Mount(...)` call, `fletch check` reports diagnostic `W0512`.

## Defining the table schema

Replace the generated table definition in `modules/tasks/schema/schema.go` with a `tasks` table.

```go
package schema

import "github.com/fletchhq/fletch/nock/schema"

var Tables = []*schema.TableDef{
	schema.Table("tasks",
		schema.Col("id").BigInt().PrimaryKey(),
		schema.Col("title").Text().NotNull(),
		schema.Col("done").Bool().NotNull().Default("false"),
		schema.Timestamps(),
	),
}
```

`schema.Timestamps()` appends `created_at` and `updated_at` columns. Every table declared in `modules/tasks/schema/` belongs exclusively to the `tasks` module; other modules cannot import it or query the `tasks` table directly.

## Generating migrations and typed query code

Diff every `modules/*/schema` declaration against `database/migrations/snapshot.json` to generate a timestamped SQL migration.

```sh
fletch db generate create_tasks
```

The new `.sql` file in `database/migrations/` contains `-- +fletch up` and `-- +fletch down` sections so you can review or adjust the SQL before running it.

Apply pending migrations to `storage/app.db` and run code generation.

```sh
fletch db migrate
fletch gen
```

Because development config sets `auto_migrate: true`, `fletch dev` also applies pending migrations automatically when the server starts.

`fletch gen` produces three sets of generated Go files:

- `modules/tasks/schema/schema_gen.go` with `Tasks` (typed column descriptors), `TasksRow`, `TasksNew`, and `TasksPatch`
- `*_crest.go` compiled templates next to your `.crest` files
- `*_bind_gen.go` request binders for typed route input structs

## Writing the store and service

Keep SQL queries inside the unexported `store` in `modules/tasks/store.go`, and expose the module's public Go API through `Service` in `modules/tasks/service.go`. Other modules that need task data call `Service` rather than touching the database directly.

```go tab="modules/tasks/store.go"
package tasks

import (
	"context"

	"github.com/fletchhq/fletch/nock"

	"myapp/modules/tasks/schema"
)

type store struct {
	db nock.DB
}

func (s *store) list(ctx context.Context) ([]schema.TasksRow, error) {
	return nock.All[schema.TasksRow](ctx, s.db,
		nock.Select(schema.Tasks.AllColumns()...).
			From(schema.Tasks).
			OrderBy(schema.Tasks.ID.Desc()),
	)
}

func (s *store) create(ctx context.Context, title string) error {
	_, err := nock.Exec(ctx, s.db,
		nock.Insert(schema.Tasks).Row(schema.TasksNew{Title: title}),
	)
	return err
}
```

```go tab="modules/tasks/service.go"
package tasks

import (
	"context"

	"github.com/fletchhq/fletch/nock"

	"myapp/modules/tasks/schema"
)

type Service struct {
	store *store
}

func NewService(db nock.DB) *Service {
	return &Service{store: &store{db: db}}
}

func (s *Service) List(ctx context.Context) ([]schema.TasksRow, error) {
	return s.store.list(ctx)
}

func (s *Service) Create(ctx context.Context, title string) error {
	return s.store.create(ctx, title)
}
```

On `schema.TasksNew`, columns that have database defaults (`ID`, `Done`, `CreatedAt`, and `UpdatedAt`) are generated as `nock.Optional[T]`. Leaving them unset tells Nock to omit them from the `INSERT` so the database fills in its defaults.

## Adding typed routes and handlers

Register a page route and a form submission route in `modules/tasks/routes.go`, then implement the typed inputs and handlers in `modules/tasks/handlers.go`.

```go tab="modules/tasks/routes.go"
package tasks

import (
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/router"
)

func (m *Module) routes(a *fletch.App) {
	router.GetPage(a.Router(), "tasks.index", "/tasks", m.index)
	router.PostForm(a.Router(), "tasks.create", "/tasks", m.create)
}
```

```go tab="modules/tasks/handlers.go"
package tasks

import (
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/router"

	"myapp/modules/tasks/schema"
	"myapp/modules/tasks/views"
)

type ListTasksInput struct {
	fletch.Public
}

type CreateTaskInput struct {
	fletch.Public
	router.FormErrors
	Title string `form:"title,trim" validate:"required"`
}

func (m *Module) index(c *router.Ctx, _ *ListTasksInput) (*router.PageResult, error) {
	rows, err := m.svc.List(c.Context())
	if err != nil {
		return nil, err
	}
	return router.Page(views.Index{Tasks: toItems(rows)}), nil
}

func (m *Module) create(c *router.Ctx, in *CreateTaskInput) (*router.PageResult, error) {
	if !in.Valid() {
		rows, err := m.svc.List(c.Context())
		if err != nil {
			return nil, err
		}
		return router.Page(views.Index{
			Tasks:      toItems(rows),
			Title:      in.Title,
			TitleError: in.FieldError("title"),
		}), nil
	}
	if err := m.svc.Create(c.Context(), in.Title); err != nil {
		return nil, err
	}
	return router.SeeOther("/tasks"), nil
}

func toItems(rows []schema.TasksRow) []views.TaskItem {
	items := make([]views.TaskItem, len(rows))
	for i, r := range rows {
		items[i] = views.TaskItem{ID: r.ID, Title: r.Title}
	}
	return items
}
```

Every typed route input must either embed `fletch.Public` or define a non-empty `Authorize(context.Context) error` method; otherwise `fletch check` fails with `W0201` (or `W0207` if `Authorize` only returns `nil`).

Embedding `router.FormErrors` in `CreateTaskInput` tells `router.PostForm` to collect binding and validation errors instead of stopping with a `400 Bad Request`. When `!in.Valid()` and `create` returns `router.Page(...)` without an explicit status code, the router automatically responds with `422 Unprocessable Entity` and `Cache-Control: no-store`. On a valid submission, `router.SeeOther("/tasks")` returns a `303 See Other` redirect.

## Rendering the Crest view

Define the view props in `modules/tasks/views/index.go` and the markup in `modules/tasks/views/index.crest`. The blank import of `myapp/ui/layouts` makes `<layouts.App>` available to the template, and the template receiver `i` comes from the first letter of `Index`.

```go tab="modules/tasks/views/index.go"
package views

import _ "myapp/ui/layouts"

type TaskItem struct {
	ID    int64
	Title string
}

type Index struct {
	Tasks      []TaskItem
	Title      string
	TitleError string
}
```

```crest tab="modules/tasks/views/index.crest"
<layouts.App title="Tasks">
  <h1>Tasks</h1>

  <form method="post" action="/tasks">
    <label for="title">New task</label>
    <input id="title" name="title" type="text" value={i.Title} />
    {if i.TitleError != ""}
      <p class="error">{i.TitleError}</p>
    {/if}
    <button type="submit">Add task</button>
  </form>

  <ul>
    {for _, t := range i.Tasks key t.ID}
      <li>{t.Title}</li>
    {/for}
  </ul>
</layouts.App>
```

Run `fletch gen` to compile `index.crest` into `index_crest.go` and generate the input binders for `ListTasksInput` and `CreateTaskInput`.

```sh
fletch gen
```

Re-run `fletch gen` whenever you edit `.crest` templates or typed route inputs outside `fletch dev`.

> [!WARNING]
> A fresh scaffold does not install CSRF middleware by default. Before shipping HTML forms to production, register `csrf.Element()` in `fletch.plugins.go`, add `auth.OriginProtection` and `fletch.CSRF` middleware, and place `<f:csrf />` inside every form. See [Security](/docs/tooling/security).

## Writing a module test

Replace `modules/tasks/module_test.go` with an isolated module test. It opens an in-memory SQLite database via `sqlite.Memory(t)`, applies your real SQL migrations, mounts only the `tasks` module inside `testkit`, and exercises both validation failure and creation.

```go
package tasks_test

import (
	"os"
	"strings"
	"testing"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/nock/migrate"
	"github.com/fletchhq/fletch/nock/sqlite"
	"github.com/fletchhq/fletch/testkit"

	"myapp/modules/tasks"
)

func newModule(t *testing.T) *tasks.Module {
	t.Helper()
	db := sqlite.Memory(t)
	if _, err := migrate.New(db.Database, os.DirFS("../../database/migrations")).Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	return tasks.New(db)
}

func TestCreateTask(t *testing.T) {
	m := newModule(t)
	tk := testkit.NewFor(t, func(d testkit.Deps) (*fletch.App, error) {
		app := fletch.New(d.Options()...)
		return app, app.Mount(m)
	})

	tk.PostForm("/tasks", map[string]string{"title": ""}).RequireStatus(422)
	tk.PostForm("/tasks", map[string]string{"title": "Write docs"}).RequireStatus(303)

	if body := tk.Get("/tasks").RequireStatus(200).Text(); !strings.Contains(body, "Write docs") {
		t.Fatalf("page = %q", body)
	}
}
```

Because each module receives its database dependency through `New(db)` instead of package globals, you can test any vertical slice in milliseconds without booting the rest of the application.

## Verifying and running locally

Run static analysis and the Go test suite from the project root.

```sh
fletch check
go test ./...
```

`fletch check` validates the application before runtime across these diagnostic families:

| Codes | What is checked |
| --- | --- |
| `W0101`–`W0104` | Duplicate route names, duplicate method/path pairs, invalid patterns, and overlapping patterns |
| `W0201`, `W0207` | Authorization coverage (every typed route embeds `fletch.Public` or defines a non-empty `Authorize` method) |
| `W0401` | Missing or broken asset references |
| `W0510`–`W0516` | Module boundaries, table ownership, unmounted modules, schema drift, stale OpenAPI output, invalid schemas, and stale managed agent skills |
| `W0800`–`W0804` | Multi-domain `Host` patterns, host fallthrough leaks, on-demand TLS ask placement and guards, and Live host binding |

Start the development server and open `/tasks` in your browser.

```sh
fletch dev
```

Your application runs at `http://127.0.0.1:3000/tasks`. The dev dashboard runs at `http://127.0.0.1:4000`, where you can inspect live requests, run queries against `storage/app.db`, view jobs and mail previews, and watch structured logs.
