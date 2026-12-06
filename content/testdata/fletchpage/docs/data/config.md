---
title: "Configuration & Secrets"
description: "Load 7-layer typed Go config from YAML, environment overlays, AES-256-GCM credentials, dotenv, and AWS SSM or Secrets Manager with redaction."
seoTitle: "Configuration and secrets · Fletch"
ogTitle: "Configuration and secrets"
ogSubtitle: "7-layer typed YAML config, AES-256-GCM credentials, and AWS SSM."
ogImageAlt: 'Fletch docs card "Configuration and secrets": 7-layer typed YAML config, AES-256-GCM credentials, and AWS SSM.'
package: "github.com/fletchhq/fletch/config"
packages:
  - 'github.com/fletchhq/fletch/config'
  - 'github.com/fletchhq/fletch/config/aws'
offline: "config"
---

`github.com/fletchhq/fletch/config` loads typed Go configuration structs from layered YAML files, AES-256-GCM encrypted credentials, `.env` files, pluggable remote providers, and OS environment variables. It validates every field in one pass and redacts secrets before exposing provenance reports to logs, CLI commands, or the Dev Dashboard.

## Introduction

Configuration tends to scatter across ad-hoc `os.Getenv` calls, unvalidated YAML files, and `.env` parsers that mutate process state. Fletch's standalone `config` module replaces that patchwork with one typed struct, deterministic 7-layer precedence, encrypted credentials you can commit to Git, and a provenance `*config.Report` showing where every field value originated.

Core `config` depends only on the Go standard library and `gopkg.in/yaml.v3`, so you can import it in standalone Go services outside Fletch. Cloud adapters live in separate modules such as `github.com/fletchhq/fletch/config/aws`.

## 7-layer precedence

Layers merge from lowest to highest priority. A higher layer overrides any field set by a lower layer, value by value:

| Layer | Source |
| --- | --- |
| 1 (lowest) | Struct `default:"..."` tags on your Go config type |
| 2 | Base YAML files: split `config/*.yaml` or a single `config/app.yaml` (`--single-config`) |
| 3 | Environment overlays: `config/environments/<env>.yaml` or Rails-style `<env>:` blocks |
| 4 | AES-256-GCM encrypted credentials (`config/credentials.yaml.enc` and `config/credentials/<env>.yaml.enc`) |
| 5 | Dotenv files (`.env`, `.env.<env>`, `.env.local`, `.env.<env>.local`) |
| 6 | Pluggable `config.Provider` adapters (such as AWS SSM Parameter Store or Secrets Manager) |
| 7 (highest) | OS environment variables |

The active environment name resolves from `config.WithEnv`, then `FLETCH_ENV`, then `APP_ENV` (checking OS environment first, then `.env`), falling back to `development`.

Dotenv files are parsed in memory without modifying your process environment. Dotenv and OS variables populate a field either through its explicit `env:"NAME"` tag or via `PREFIX_<PATH>` when you pass `config.WithEnvPrefix("APP")` (so `APP_DATABASE_URL` sets `database.url`). An empty environment variable such as `DATABASE_URL=` counts as explicitly set and overrides lower layers; unset the variable instead to fall back to YAML.

## Loading typed configuration

Define a Go struct with `yaml`, `env`, `default`, `required`, and `secret` tags, then call `config.Load[T]` or `config.LoadWithReport[T]`. Implement `config.Validator` (`Validate() error`) on your root struct or any nested struct to run custom checks after all seven layers merge.

```go
package main

import (
	"errors"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/config"
)

type AppConfig struct {
	Addr     string          `yaml:"addr" env:"FLETCH_ADDR" default:":8080"`
	Timeout  config.Duration `yaml:"timeout" env:"REQUEST_TIMEOUT" default:"15s"`
	MaxBody  config.Bytes    `yaml:"max_body" env:"MAX_BODY" default:"10MB"`
	Database config.URL      `yaml:"database_url" env:"DATABASE_URL" required:"prod"`
	APIKey   config.Secret   `yaml:"api_key" env:"API_KEY"`
}

func (c *AppConfig) Validate() error {
	if c.APIKey.IsEmpty() {
		return errors.New("api_key is required")
	}
	return nil
}

func loadApp() (*fletch.App, error) {
	cfg, report, err := config.LoadWithReport[AppConfig](
		config.WithDir("config"),
		config.WithEnv("production"),
		config.WithEnvPrefix("APP"),
	)
	if err != nil {
		return nil, err
	}

	_ = cfg // pass cfg fields to DB, mailer, and modules
	return fletch.New(
		fletch.WithConfigReport(report),
	), nil
}
```

`fletch new` scaffolds your config struct and a thin `Load()` helper in `config/config.go`, then passes the returned `*config.Report` to `fletch.WithConfigReport(report)` in `bootstrap/app.go`.

When validation fails, `Load` and `LoadWithReport` collect every issue (invalid YAML, failed `${VAR:?msg}` interpolation, undecryptable credentials, parse errors, missing `required` fields, and `Validate()` errors) into a single `*config.ValidationError`. Even on error, `LoadWithReport` returns the partially populated report so CLI tools can show what loaded.

The `required` struct tag accepts `always` (or `true`), `prod`, or `nondev`, and flags a field when its merged value is zero.

## YAML layout, overlays, and interpolation

Fletch supports both split and single-file YAML layouts without changing your Go struct. `config/app.yaml` merges at the root; any other `config/<section>.yaml` mounts under `<section>` unless its sole top-level key is already `<section>`.

```yaml tab="Split files (default)"
# config/app.yaml
app:
  name: shop

# config/database.yaml (mounted under "database")
url: storage/app.db
```

```yaml tab="Single file (--single-config)"
# config/app.yaml
app:
  name: shop
database:
  url: storage/app.db
```

Place environment-specific overrides in `config/environments/<env>.yaml`, or use Rails-style environment blocks (`default:`, `development:`, `test:`, `production:`) inside a single file. Every base file and `default:` section merges first, followed by the active environment overlay, so a later base file never clobbers an environment setting.

### Active-section interpolation

YAML string values expand variables from OS environment variables first, then dotenv:

- `${VAR}` expands to the value of `VAR`, or empty if unset.
- `${VAR:-default}` substitutes `default` when `VAR` is unset or empty.
- `${VAR:?message}` fails loading with `message` when `VAR` is unset or empty.
- `$$` produces a literal `$`.

```yaml
# config/environments/production.yaml
app:
  url: ${APP_URL:?set APP_URL to the public https URL}
mail:
  from: ${MAIL_FROM:-hello@example.com}
```

Only `default:` and the currently active environment section are interpolated, so a `${APP_URL:?...}` guard in `production.yaml` will not break local development.

## Helper types and automatic redaction

Four built-in helper types parse common operational settings and protect sensitive values from accidental logging:

- `config.Secret`: renders as `[REDACTED]` (or empty when unset) in `String()`, `%#v`, JSON, YAML, and `slog`. Call `.Expose()` to read the raw string and `.IsEmpty()` to check whether it is unset.
- `config.Duration`: parses standard Go durations plus `d` and `w` units (such as `7d` or `1d12h`).
- `config.Bytes`: parses human-readable byte sizes (`10MB`, `512KiB`) or plain byte counts.
- `config.URL`: parses absolute URLs and masks embedded passwords automatically in `String()`, `%#v`, JSON, YAML, `slog`, and `Redacted()`. Call `.Expose()` when passing a full DSN to a database driver.

In `*config.Report`, Fletch masks a value whenever the field uses `config.Secret`, carries `secret:"true"`, has a sensitive field name (`config.IsSensitiveName`: names containing `password`, `secret`, `token`, `apikey`, `dsn`, or ending in `key`), sits beneath a sensitive parent struct, or came from encrypted credentials or a secret provider. Parse errors on secret fields name the expected type without echoing the raw value.

Passing the report to `fletch.WithConfigReport(report)` populates the read-only **Config** tab in the Dev Dashboard (`GET /api/config`), with wire-level redaction applied before any entry leaves the server.

## Encrypted credentials

Commit production secrets to Git safely by encrypting them into `config/credentials.yaml.enc` (shared) or `config/credentials/<env>.yaml.enc` (per-environment). Each file stores a single-line versioned `FLETCHENC1:` envelope sealed with AES-256-GCM and a fresh 12-byte random nonce. Every value loaded from a credentials file is marked secret automatically.

Fletch resolves the 32-byte (64-hex-character) master key in this order via `config.ResolveKey(dir, env)`:

1. `FLETCH_MASTER_KEY_<ENV>` environment variable (per-environment credentials only)
2. `FLETCH_MASTER_KEY` environment variable
3. `config/credentials/<env>.key` (per-environment credentials only)
4. `config/master.key`

Key files are created atomically with `0600` permissions and must stay out of version control.

> [!WARNING]
> Never commit `config/master.key` or `config/credentials/*.key` to Git. Keep key files ignored in `.gitignore` and supply `FLETCH_MASTER_KEY` through your deployment platform's secret store in production.

### Managing credentials with the CLI

Initialize, edit, and inspect encrypted credentials from your project root:

```sh
fletch credentials init
fletch credentials edit
fletch credentials edit --set stripe.secret_key=sk_live_...
fletch credentials edit --from-file ./secrets.yaml
fletch credentials show
```

`fletch credentials edit` decrypts the file, opens `$EDITOR`, validates single-document YAML with no duplicate keys (`config.ValidateCredentialsYAML`), re-encrypts atomically, and zeroes and removes the temporary file. Because copy-on-write filesystems and SSD wear-leveling can retain temp-file blocks, use `--set` (repeatable dotted paths that preserve existing YAML comments) or `--from-file` when editing sensitive production credentials. `fletch credentials show` is the one command that prints decrypted secrets to stdout.

## Pluggable providers and AWS (`config/aws`)

Implement `config.Provider` (`Name() string` and `Load(ctx context.Context) (map[string]any, error)`) to inject values from an external secret store at layer 6 (above `.env` and encrypted credentials, below OS environment variables).

For AWS deployments, `github.com/fletchhq/fletch/config/aws` ships adapters for AWS Systems Manager Parameter Store and AWS Secrets Manager:

```go
import (
	"context"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/fletchhq/fletch/config"
	configaws "github.com/fletchhq/fletch/config/aws"
)

awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
if err != nil {
	return err
}

ssmProvider := configaws.NewSSMProvider(
	ssm.NewFromConfig(awsCfg),
	"/shop/prod", // /shop/prod/database/url sets database.url
)

smProvider := configaws.NewSecretsManagerProvider(
	secretsmanager.NewFromConfig(awsCfg),
	[]string{"shop/prod/db"}, // JSON object becomes nested keys
	configaws.WithSecretMount("shop/prod/db", "database"),
)

cfg, report, err := config.LoadWithReport[AppConfig](
	config.WithDir("config"),
	config.WithEnv("production"),
	config.WithContext(ctx),
	config.WithProviders(ssmProvider, smProvider),
)
```

`NewSSMProvider` recursively fetches and decrypts every parameter under the given path prefix, marking `SecureString` values as `config.Secret`. Pass `configaws.WithKeyNormalizer(fn)` if you need to transform path segments. `NewSecretsManagerProvider` loads secrets in order (later IDs override earlier ones), marks every value as `config.Secret`, and mounts JSON object secrets at root unless `configaws.WithSecretMount(secretID, path)` places them under a dotted path.

## CLI commands and diagnostics

Inspect, validate, and document your configuration without starting the HTTP server:

```sh
fletch config show --env production
fletch config show --json
fletch config check --env production
fletch config env-example --write
fletch ax inspect config
```

- `fletch config show [--env <name>] [--json]` prints every resolved key alongside its winning source (`default`, `yaml:<file>`, `credentials:<file>`, `dotenv:<file>`, `env:<VAR>`, or `provider:<name>`), with all secrets masked. When your app calls `fletch.WithConfigReport`, `show` queries the compiled app so struct defaults and `Secret` types match exactly.
- `fletch config check [--env <name>]` validates YAML syntax, interpolation, credential decryption, and struct validation, exiting non-zero on any failure.
- `fletch config env-example [--write]` scans struct tags in `config/*.go` and placeholders in `config/**/*.yaml` to emit a deduplicated `.env.example` with secrets cleared and annotated `# secret`.
- `fletch ax inspect config` outputs the same redacted report for coding agents and tooling.

> [!DIAGNOSTIC]
> `fletch check` runs configuration and credential hygiene checks, emitting `W0601` and `W0602` when tracked master key files or invalid configuration schemas are detected.

## Reference

### Core functions

| Function | Purpose |
| --- | --- |
| `config.Load[T](opts...)` | Loads, merges, interpolates, and validates config into struct `T` |
| `config.LoadWithReport[T](opts...)` | Loads `T` and returns a redacted provenance `*config.Report` |
| `config.Describe[T](opts...)` | Reflects leaf `[]config.FieldSpec` metadata without loading values |
| `config.Inspect(opts...)` | Produces a redacted `*config.Report` for CLI and tooling inspection |

### Loader options

| Option | Behavior |
| --- | --- |
| `config.WithDir(path)` | Reads YAML and credentials from `path` instead of `"config"` |
| `config.WithFile(path)` | Loads a single base YAML file; overlays and credentials resolve next to it |
| `config.WithFS(fsys)` | Reads config and credential files from an `fs.FS` (such as `embed.FS`) |
| `config.WithEnv(name)` | Selects the active environment, overriding `FLETCH_ENV` and `APP_ENV` |
| `config.WithMasterKey(hexKey)` | Supplies the 64-hex-char master key directly |
| `config.WithDotEnvDir(dir)` | Reads `.env*` files from `dir` instead of `"."` |
| `config.WithNoDotEnv()` | Disables `.env*` file loading |
| `config.WithEnvPrefix(prefix)` | Maps `PREFIX_<PATH>` env vars onto struct fields |
| `config.WithProviders(p...)` | Registers one or more `config.Provider` adapters at layer 6 |
| `config.WithContext(ctx)` | Supplies the context passed to remote providers |

### Encrypted credential primitives

| Function | Role |
| --- | --- |
| `config.GenerateKey()` | Generates a random 32-byte key as 64 hex characters |
| `config.Encrypt(plain, hexKey)` | Seals plaintext into a `FLETCHENC1:` AES-256-GCM envelope |
| `config.Decrypt(env, hexKey)` | Opens a `FLETCHENC1:` envelope (`ErrBadKey`, `ErrBadEnvelope`, `ErrDecrypt`) |
| `config.ResolveKey(dir, env)` | Resolves the master key from env vars or key files (`ErrNoKey` if missing) |
| `config.WriteKeyFile(path, hexKey)` | Atomically writes a new key file with mode `0600` (refuses to overwrite) |
| `config.WriteEncryptedFile(path, plain, hexKey)` | Encrypts and writes a credentials file atomically |
| `config.ReadEncryptedFile(path, hexKey)` | Reads and decrypts an encrypted credentials file |
| `config.ValidateCredentialsYAML(data)` | Verifies single-document mapping YAML with no duplicate keys |
