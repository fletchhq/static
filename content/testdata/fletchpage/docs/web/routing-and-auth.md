---
title: "Routing & Authentication"
description: "Use router and auth for typed Go routes, Authorize checks, 5xx reporting, sessions, auth/seal tokens, OIDC, JWT, API keys, RBAC, webhooks, and rate limits."
seoTitle: "Routing and authentication · Fletch"
ogTitle: "Routing and authentication"
ogSubtitle: "Typed Go routes, Authorize mixins, sessions, OIDC, JWT, and RBAC."
ogImageAlt: "Fletch docs card titled \"Routing and authentication\" covering typed routes, Authorize mixins, sessions, OIDC, JWT, and RBAC."
package: "github.com/fletchhq/fletch/router"
packages: ['github.com/fletchhq/fletch/router', 'github.com/fletchhq/fletch/auth']
offline: "routing-and-auth"
---

Fletch separates HTTP routing and authentication into standalone Go modules (`github.com/fletchhq/fletch/router` and `github.com/fletchhq/fletch/auth` plus focused submodules). You may use them together inside a Fletch app or mount them directly on `net/http`.

## Introduction

HTTP handlers in Go often repeat the same plumbing: decoding path parameters, validating JSON or form payloads, checking whether a caller may touch a resource, and translating errors into status codes without leaking internal details. Fletch moves that work into typed route inputs and static checks (`fletch check`) so missing authorization and malformed patterns fail before your server starts.

Authentication follows the same modular split. Core cookie sessions, Argon2id password hashing, login throttling, CSRF protection, and audited impersonation live in `auth`. Federated sign-in (`auth/oauth`, `auth/oidc`), stateless tokens (`auth/jwt`, `auth/seal`, `auth/signedurl`), API keys (`auth/apikey`), MFA (`auth/totp`, `auth/passkey`), and RBAC (`auth/rbac`) ship as separate packages you import only when your app uses them.

If you want a working authentication slice without wiring every piece by hand, jump to [Starter auth scaffold (`fletch make auth`)](#starter-auth-scaffold-fletch-make-auth).

## Router basics

Inside a Fletch app, pass one or more `fletch.WithRoutes` callbacks to register routes; Fletch runs them in the order you pass them. Outside Fletch, create a standalone router with `router.New(opts...)`. Both expose the same registration methods.

`r.Handle` takes a method, a URL pattern, and an `http.Handler` (not a bare function), so wrap plain handler functions with `http.HandlerFunc`:

```go
r := router.New()
r.Use(router.RequestID())

r.Handle(http.MethodGet, "/health", http.HandlerFunc(healthHandler), router.WithName("health"), router.WithKind("json"))
r.Mount("/metrics", metricsHandler)

admin := r.Group("/admin", auth.RequireUser)
admin.Handle(http.MethodGet, "", http.HandlerFunc(adminIndexHandler), router.WithName("admin.index"))
admin.Handle(http.MethodGet, "/users/{id}", http.HandlerFunc(adminUserHandler), router.WithName("admin.users.show"))
```

Path patterns support named segments (`{id}`), constrained segments (`{id:[0-9]+}`), and trailing catch-all parameters (`{path...}`). Static segments always take precedence over parameterized ones.

Named routes resolve back to URLs with `r.URL(name, pairs...)`:

```go
href, err := r.URL("admin.users.show", "id", "42")
// "/admin/users/42"
```

### Group root routes

`Group("/admin")` accepts both `""` and `"/"` as root patterns without producing double slashes. Internally, the router trims any trailing `/` from the group prefix before joining `prefix + pattern`, so registering `""` or `"/"` inside `Group("/admin")` matches `/admin`.

### Multi-domain and fast-path routing

When one binary serves multiple hostnames or tenant subdomains, group routes by host with `router.Host`. See [Multi-Domain Hosting](/docs/web/hosting) for host matching, wildcard subdomains, and TLS verification.

For non-blocking endpoints such as plaintext health checks or in-memory JSON responses running on Fletch's HTTP engine, you may mark a route or group with `r.Inline()` to dispatch directly on the event loop without goroutine handoff. See [Fast HTTP Server](/docs/web/fast-server) for `router.Inline()`, generated `//fletch:json` encoders, and `httpengine` tuning.

## Typed routes

Instead of decoding requests manually in every `http.Handler`, register routes with Fletch's typed helpers. Each helper accepts the router, a route name (or `""`), a path pattern, and a handler function of the form `func(*router.Ctx, *Input) (Out, error)`.

Before your handler runs, the router binds path parameters, query values, JSON bodies, or form fields into the input struct and calls `Authorize`. Every typed input implements `router.Input`:

```go
type Input interface {
	Bind(c *router.Ctx) error
	Authorize(ctx context.Context) error
}
```

Here is a JSON route using an embedded authorization mixin and struct binding:

```go
type CreateProjectInput struct {
	RequireMember
	Name string `json:"name" validate:"required"`
}

func (in *CreateProjectInput) Bind(c *router.Ctx) error {
	return router.BindStruct(c, in)
}

func registerRoutes(r *router.Router, svc *ProjectService) {
	router.PostJSON(r, "projects.create", "/api/projects", func(c *router.Ctx, in *CreateProjectInput) (*Project, error) {
		return svc.Create(c.Context(), in.Name)
	})
}
```

Struct tags control where each field comes from (`path`, `query`, `form`, `json`, and `validate`). Running `fletch gen` emits `<file>_bind.go` with reflection-free `Bind` code, or you may call `router.BindStruct`, `router.BindRequest`, `router.BindRequestAs[T]`, or `router.ParseBool` directly.

Typed routes also handle Precognition validate-only requests (`Precognition: true`, optional `Precognition-Validate-Only`) automatically: authentication, middleware, binding, and validation run as usual, and Fletch responds `204 No Content` or `422 Unprocessable Entity` before the handler executes. See [Forms & Uploads](/docs/web/forms-and-uploads) for multipart forms, file uploads, and Precognition helpers.

### HTML pages, forms, and render context

For server-rendered Crest pages and form submissions, use `GetPage`, `PostForm`, `PutForm`, `PatchForm`, and `DeleteForm`. Each handler returns `(*router.PageResult, error)`.

Build results with `router.Page(body)` (accepting any `router.Renderer`, including generated Crest components), `router.Redirect(url, status)`, `router.SeeOther(url)` (`303 See Other` after a POST), `router.WithStatus`, `router.WithHeader`, and `router.RenderFunc`.

Embed `router.FormErrors` in a form input struct when bind or validation errors should re-render the page with field messages instead of returning a bare `400`:

```go
type CreateTaskForm struct {
	RequireMember
	router.FormErrors
	Title  string   `form:"title" validate:"required"`
	Urgent bool     `form:"urgent"`
	TagIDs []string `form:"tag_ids"`
}
```

`router.FormErrors` exposes `Valid()`, `Errors()`, `FieldError(field)`, and `AddError(field, msg)`. When an invalid input renders a page body, the router defaults to status `422` and sets `Cache-Control: no-store`. Boolean fields support the hidden `<input type="hidden" name="urgent" value="false">` pattern before checkboxes, and slice fields bind multi-selects and checkbox groups.

To share per-request data (such as a flash message or current layout navigation) with layouts and partials without threading fields through every component struct, define a typed render key:

```go
var FlashKey = router.NewRenderKey[string]("flash")
```

Use `router.WithValue`, `router.Lookup`, and `router.Get` to read and write values. For values that require work or have side effects like popping a flash message, register a lazy provider with `router.Provide(key, fn)`. `Provide` wraps `fn` in `sync.OnceValue`, so `fn` runs at most once per request on the first `Get`; JSON routes and redirects never pop HTML-only flashes.

## Authorization enforcement and mixins

Fletch checks route authorization both at runtime and statically via `fletch check`. Every binding input struct must either implement `Authorize(ctx context.Context) error` or embed `fletch.Public` (an alias for `router.Public`).

Leaving both out fails `fletch check` with diagnostic `W0201`. Writing a placeholder `Authorize` method whose body always returns `nil` triggers warning `W0207`; embed `fletch.Public` on intentionally open endpoints so public routes stay explicit in code review:

```go
type ListPublicDocsInput struct {
	fletch.Public
	Page int `query:"page"`
}

func (in *ListPublicDocsInput) Bind(c *router.Ctx) error {
	return router.BindStruct(c, in)
}
```

### Embedded `Authorize` mixins

When several routes share the same access rule, define a zero-sized struct with an `Authorize` method and embed it across your input types. Read the authenticated user ID from context with `auth.User(ctx)`:

```go
package policies

import (
	"context"
	"net/http"

	"github.com/fletchhq/fletch/auth"
	"github.com/fletchhq/fletch/router"
)

type RequireSignedIn struct{}

func (RequireSignedIn) Authorize(ctx context.Context) error {
	if _, ok := auth.User(ctx); !ok {
		return &router.StatusError{
			Status:  http.StatusUnauthorized,
			Message: "authentication required",
		}
	}
	return nil
}
```

Embed `policies.RequireSignedIn` in inputs in the same package or in other modules:

```go
type DeleteTaskInput struct {
	policies.RequireSignedIn
	ID string `path:"id"`
}

func (in *DeleteTaskInput) Bind(c *router.Ctx) error {
	return router.BindStruct(c, in)
}
```

`fletch check` promotes embedded `Authorize` methods automatically and does not flag the mixin itself for lacking a `Bind` method. Embedding two structs that both define `Authorize` makes promotion ambiguous and fails `fletch check` with `W0201`.

## Error mapping and 5xx reporting

Return `*router.StatusError` when a handler needs to control both the HTTP status code and the message sent to the client:

```go
return &router.StatusError{
	Status:  http.StatusConflict,
	Message: "email already registered",
	Err:     err,
}
```

When an error occurs, the router picks an HTTP status code in this order:

1. `*router.StatusError`
2. Registered error mappers (`router.MapError(target, status)` and `router.WithErrorMapper(fn)`), checked in registration order
3. Errors implementing `HTTPStatus() int`
4. Errors implementing `NotFound() bool` or matching `sql.ErrNoRows` (`404`)
5. Phase defaults: `400` for bind errors, `403` for `Authorize` errors, `500` for handler errors

Only `StatusError.Message` and bind error messages are sent to clients; internal error strings remain on the server. JSON routes answer with `{"error": "..."}`. Use `router.WithErrorPage(func(r, status, err) router.Renderer)` to render custom HTML error pages.

### Reporting 5xx failures

By default, any handler error that produces a `5xx` response is logged through `slog.ErrorContext` with the message `"fletch: handler error"` and structured attributes `status`, `request_id`, `error`, `method`, and `path`. Client errors in the `4xx` range never trigger the error reporter.

Attach a custom reporter (for Sentry, Honeybadger, or internal telemetry) via `fletch.WithRouterOptions`, which applies your options after Fletch's defaults. Inside the callback, call `router.ReportedStatus(ctx)` to read the HTTP status written to the client:

```go
app := fletch.New(
	fletch.WithRouterOptions(
		router.WithErrorReporter(func(ctx context.Context, err error) {
			status := router.ReportedStatus(ctx)
			errTracker.Capture(ctx, err, map[string]any{"http.status": status})
		}),
	),
)
```

## Caching, negotiation, Problem JSON, and SSE

The `router` module includes four HTTP response helpers for APIs and streaming endpoints.

- **HTTP caching:** Wrap handlers with `router.Cache(router.CachePolicy{...})` and compute entity tags with `router.ETagOf` for `ETag` and `304 Not Modified` responses.
- **Content negotiation:** Inspect `Accept` headers and pick a representation with `router.Accepts` and `router.Negotiate`.
- **RFC 9457 Problem Details:** Construct a `router.Problem` directly or with `router.NewProblem`, then write it using `router.WriteProblem` or `c.Problem(p)`.
- **Server-Sent Events:** Stream server events with `router.SSE`, configuring keep-alive heartbeats and graceful shutdown:

```go
err := router.SSE(
	c,
	func(ctx context.Context, s *router.Stream) error {
		lastID := s.LastEventID()
		_ = lastID
		if err := s.Comment("connected"); err != nil {
			return err
		}
		return s.Send(router.Event{ID: "1", Event: "ping", Data: "ok"})
	},
	router.SSEHeartbeat(15*time.Second),
	router.SSEShutdown(shutdownCtx),
)
```

## Middleware and edge protection

Fletch provides dedicated edge middleware packages for signed webhooks, rate limiting, security headers, CORS, proxies, and safe access logging.

### Signed webhooks (`router/webhook`)

`github.com/fletchhq/fletch/router/webhook` verifies incoming webhook signatures against the raw request body before decoding JSON and deduplicates replayed deliveries by event ID.

Build a verifier with `webhook.NewHMACVerifier(secret, header)` and wrap a typed handler with `webhook.Handle[T]`. Use `webhook.NewMemoryStore()` in single-node development or tests, and supply a database- or Redis-backed deduplication store in production. For custom verification flows, `webhook.ReadBody` reads and caps the raw body safely.

```go
verifier := webhook.NewHMACVerifier(cfg.WebhookSecret, "X-Signature-256")
dedupe := webhook.NewMemoryStore()

h := webhook.Handle(
	verifier,
	dedupe,
	func(ctx context.Context, evt OrderEvent) error {
		return orders.RecordWebhook(ctx, evt)
	},
	webhook.MaxBody(1<<20),
	webhook.DedupeTTL(24*time.Hour),
	webhook.EventID(func(r *http.Request, evt OrderEvent) string {
		return evt.ID
	}),
)

r.Handle(http.MethodPost, "/webhooks/orders", h, router.WithName("webhooks.orders"))
```

### Rate limiting (`router/ratelimit`)

`github.com/fletchhq/fletch/router/ratelimit` caps requests per key over a sliding or fixed window. Configure it with `ratelimit.New(limit, window, opts...)`, choosing from `WithStore`, `WithKeyFunc` (such as `ratelimit.ClientIP`), `WithMethods`, and `WithOnLimited`:

```go
limiter := ratelimit.New(
	60,
	time.Minute,
	ratelimit.WithStore(ratelimit.NewMemoryStore(
		ratelimit.WithMaxKeys(10_000),
	)),
	ratelimit.WithKeyFunc(ratelimit.ClientIP),
)

r.Use(limiter)
```

`ratelimit.NewMemoryStore` also accepts `ratelimit.WithClock` for deterministic tests. You may adapt any `cache.Cache` (in-memory or Redis) with `ratelimit.NewCacheStore(cache, WithCachePrefix, WithCacheClock)`.

> [!WARNING]
> `ratelimit.NewCacheStore` is exact within a single instance, but counters are best-effort under cache eviction or across multiple replicas. Use the dedicated `ratelimit/postgres` or `ratelimit/redis` stores when you need strict multi-node rate limits.

### Security headers, CORS, proxies, and access logs

Attach edge middleware directly to the router or a route group:

| Package / Symbol | Purpose |
| --- | --- |
| `router/secure`: `secure.New(secure.Default())` | Sets HSTS and security headers and generates a per-request CSP nonce read via `secure.Nonce(ctx)`. |
| `router/cors`: `cors.New(cfg)` | Handles CORS preflight requests and response headers. |
| `router.TrustedProxies(cidrs...)` | Restricts forwarded proxy header trust to specified CIDRs. |
| `router.RequestID()` | Attaches a correlation request ID to each request. |
| `router.AccessLog(logger)` | Logs the matched route pattern (such as `/users/{id}`), never the raw URL path or query string, so tokens and emails stay out of logs. |

## Authentication, sessions, and passwords

`github.com/fletchhq/fletch/auth` handles server-backed cookie sessions, Argon2id password hashing, login throttling, CSRF protection, and audited user impersonation.

### Reading the current user

Attach `auth.SessionMiddleware(sessions)` to load the active session into request context, and guard routes with `auth.RequireUser` (which responds `401 Unauthorized` when no user is signed in). Inside any handler or `Authorize` method, read the authenticated subject ID with `auth.User(ctx)`:

```go
subject, ok := auth.User(r.Context())
if !ok {
	http.Error(w, "unauthorized", http.StatusUnauthorized)
	return
}
```

### Sessions and device management

Construct a cookie session manager with `auth.NewSessionCookie(store, secret, opts...)`. Use `auth.MemorySessions()` in local development and tests, or `auth.DBSessions(db, auth.WithTable(...), auth.WithPostgres())` for SQLite and Postgres in staging and production:

```go
store := auth.DBSessions(db, auth.WithTable("user_sessions"), auth.WithPostgres())

sessions := auth.NewSessionCookie(
	store,
	cfg.Auth.SessionSecret,
	auth.WithCookieName("app_session"),
	auth.WithSecure(cfg.Env == "production"),
	auth.WithPath("/"),
	auth.WithTTL(24*time.Hour),
	auth.WithIdleTimeout(30*time.Minute),
	auth.WithAbsoluteTimeout(7*24*time.Hour),
	auth.WithOnSessionRevoked(func(ctx context.Context, key string) {
		app.EvictLiveBinding(key)
	}),
)
```

`WithIdleTimeout` and `WithAbsoluteTimeout` enforce sliding idle expiration with a hard lifetime cap. `WithOnSessionRevoked` pairs directly with Live session eviction so open WebSockets close immediately on logout or revocation.

Sign users in and out with `Login`, `LoginSession`, `Logout`, `RevokeUser`, `Authenticate`, `AuthenticateSession`, and `Session(r)`. Inject test clocks via `auth.WithClock` and `auth.WithCookieClock`.

Session metadata (`IP`, `UserAgent`, `LastSeenAt`) is tracked automatically when the backing store implements the optional `auth.SessionManager` capability interface (`TouchActivity`, `RevokeOthers`, extending `auth.UserSessionStore`). Build a "manage active devices" screen with three methods on `*auth.SessionCookie`:

```go
// List active sessions for a user.
active, err := sessions.ListSessions(ctx, userID)

// Keep the caller's current session and revoke all others.
err = sessions.RevokeOthers(ctx, userID, keepSessionID)

// Revoke one specific session by its opaque handle.
err = sessions.RevokeSession(ctx, userID, handle)
```

`RevokeSession` takes an opaque `handle` rather than raw session token bytes, so you may render handles in HTML forms without exposing active credentials.

### Passwords and login throttling

Hash and verify passwords with Argon2id via `auth.NewPasswordHasher()` and its `Hash(password)` and `Verify(password, encoded)` methods. Pass `auth.WithArgon2(memKiB, passes, threads)` to tune memory, passes, and parallelism.

Protect login endpoints against brute-force attempts with `auth.LoginThrottle`. By default it counts failures per normalized email and client IP pair so an attacker hammering an email from one IP cannot lock the real user out from another device. Add `auth.WithIPLimit` to cap total failures per IP against credential stuffing:

```go
throttle, err := auth.NewLoginThrottle(/* ThrottleOption... */)
if err != nil {
	return err
}

retryAfter, err := throttle.Allow(ctx, email, clientIP)
if errors.Is(err, auth.ErrTooManyAttempts) {
	w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	http.Error(w, "too many attempts", http.StatusTooManyRequests)
	return
}
if err != nil {
	return err
}

if !passwordOK {
	_ = throttle.RecordFailure(ctx, email, clientIP)
	return
}

_ = throttle.Reset(ctx, email, clientIP)
```

Call `Allow` before checking the password, `RecordFailure` on both wrong passwords and unknown users, and `Reset` once sign-in succeeds.

### CSRF and origin protection

Protect HTML forms and state-changing requests with `auth.CSRF` (or `fletch.CSRF`), configuring `WithCSRFCookie`, `WithCSRFField`, `WithCSRFHeader`, `WithCSRFMaxBodyBytes`, `WithCSRFSecure`, and `WithCSRFPath`. Read the active token in Go with `auth.CSRFToken(ctx)` or render the hidden input in Crest with `<f:csrf />`. Add `auth.OriginProtection` to validate `Origin` headers on mutating requests.

## Sealed tokens and signed URLs

### Sealed AEAD tokens (`auth/seal`)

`github.com/fletchhq/fletch/auth/seal` is a stdlib-only package for short-lived, tamper-proof tokens such as email verification links, invitations, and password resets. Tokens are encrypted with AES-256-GCM, URL-safe encoded, and bind the `purpose` string as AAD so a token minted for `"invite"` cannot be opened as `"password-reset"`:

```go
sealer, err := seal.New(
	currentKey32,
	seal.WithClock(time.Now),
	seal.WithPreviousKeys(previousKey32),
)
if err != nil {
	return err
}

type ResetPayload struct {
	UserID string `json:"uid"`
}

token, err := sealer.Seal("password-reset", ResetPayload{UserID: user.ID}, 15*time.Minute)

var payload ResetPayload
err = sealer.Open("password-reset", token, &payload)
```

Passing `seal.WithPreviousKeys` supports zero-downtime key rotation: `Seal` always encrypts with the primary key while `Open` accepts the primary key or any listed previous key. Use `SealBytes` and `OpenBytes` for raw byte payloads. Failures return `seal.ErrInvalidToken` (tampering or wrong purpose) or `seal.ErrExpired`.

When one service seals short-lived tokens with a public key and another service decrypts them with a private key, `auth/seal` also provides post-quantum asymmetric sealing built on FIPS 203 `ML-KEM-768` + HKDF-SHA-256 + AES-256-GCM via `seal.NewKEMEncryptor`, `seal.NewKEMDecryptor`, `seal.WithPreviousDecapsulationKeys`, and `seal.WithKEMClock` (using version-2 envelopes isolated from symmetric v1 tokens).

### Signed URLs (`auth/signedurl`)

`github.com/fletchhq/fletch/auth/signedurl` generates and verifies HMAC-signed expiring URLs for downloads, invitations, or callbacks:

```go
signer := signedurl.New(cfg.Auth.SigningSecret)

signed, err := signer.Sign("/downloads/report-2026.pdf", 10*time.Minute)

// Verify inside a handler:
if err := signer.Verify(r); err != nil {
	http.Error(w, "invalid or expired link", http.StatusForbidden)
	return
}

// Or protect a group with middleware:
r.Group("/downloads", signer.RequireSignature())
```

## OIDC, OAuth 2.0, JWT, API keys, and RBAC

### OIDC (`auth/oidc`)

`github.com/fletchhq/fletch/auth/oidc` supports interactive browser sign-in and API bearer token authentication.

For browser flows, configure `oidc.New` with `Issuer`, `ClientID`, `ClientSecret`, `RedirectURL`, `Scopes`, `Sessions`, `Secret`, `UserMapper`, `TrustedAudiences`, `PostLogoutURL`, and optional `WithPrompt`, `WithMaxAge`, and `WithACRValues`. Mount the four exposed handlers:

- `LoginHandler` to start authorization
- `StepUpHandler(maxAge, acr...)` to force fresh authentication before sensitive actions
- `CallbackHandler` to verify ID tokens and create a session
- `LogoutHandler` to end the session and redirect via `PostLogoutURL`

For APIs that accept OIDC bearer tokens, create a `*oidc.BearerAuthenticator` with `oidc.NewBearer(issuer, oidc.BearerAudiences(...), oidc.RequireScopes(...))`. It validates tokens against the issuer's discovery and JWKS endpoints (including post-quantum `kty: "AKP"` JWKS entries) and exposes `VerifyToken`, `AuthenticateSession`, and `Authenticate` for Fletch's request auth pipeline.

### Social OAuth 2.0 and account linking (`auth/oauth`)

`github.com/fletchhq/fletch/auth/oauth` is a stdlib-only OAuth 2.0 client with PKCE (`oauth.NewVerifier`, `oauth.Challenge`) and a multi-provider router.

Construct a client with `oauth.New(cfg oauth.Config) (*oauth.Client, error)`. Built-in provider presets return an `oauth.Preset` describing the provider's endpoints and defaults, which you combine with your client credentials and redirect URL into an `oauth.Config`:

| Preset | Notes |
| --- | --- |
| `oauth.Google()` | Google OAuth 2.0 / OIDC |
| `oauth.GitHub()` | GitHub OAuth |
| `oauth.Apple()` | Sign in with Apple (pair with `oauth.AppleConfig`) |
| `oauth.Discord()` | Discord OAuth 2.0 |
| `oauth.Microsoft(tenant)` | Defaults to `"common"`; accepts `"organizations"`, `"consumers"`, or a tenant ID |
| `oauth.Slack()` | Slack OAuth |
| `oauth.X()` / `oauth.Twitter()` | OAuth 2.0 with PKCE S256 |
| `oauth.LinkedIn()` | LinkedIn OAuth 2.0 |
| `oauth.GitLab(baseURL)` | Defaults to `https://gitlab.com`; pass a custom URL for self-hosted instances |
| `oauth.Facebook()` | Facebook OAuth 2.0 |

For Sign in with Apple, Apple requires a rotating ES256 client secret JWT signed with your `.p8` PKCS#8 P-256 private key (lifetime capped at `oauth.AppleMaxSecretTTL`, 180 days). Build the `oauth.Config` with `oauth.AppleConfig` and pass it to `oauth.New`:

```go
appleSecret := oauth.AppleSecret{
	TeamID:        cfg.AppleTeamID,
	ClientID:      cfg.AppleClientID,
	KeyID:         cfg.AppleKeyID,
	PrivateKeyPEM: cfg.ApplePrivateKeyPEM,
}

appleCfg, err := oauth.AppleConfig(appleSecret, "https://app.example.com/auth/apple/callback")
if err != nil {
	return err
}

appleClient, err := oauth.New(appleCfg)
if err != nil {
	return err
}
```

The package handles Apple's `response_mode=form_post` callback, verifies `id_token` claims and nonce, merges Apple's first-login-only `user` JSON payload with `oauth.MergeAppleUser`, and handles cross-site account linking through a 2-minute HMAC-signed `SameSite=Lax` pending-link cookie redirecting `303 See Other` to `GET <base>/<provider>/link/complete`.

Call `(*oauth.Client).Refresh(ctx, refreshToken)` to exchange a refresh token for a new `*oauth.Token` (works with both static secrets and dynamic secret sources like `oauth.NewAppleSecretSource`).

For a single provider, wire `oauth.NewLogin(client, store, secret, ...)` (`LoginHandler`, `CallbackHandler`, `LogoutHandler`). To mount multiple providers under one prefix with login, linking, and unlinking, use `oauth.Registry`:

```go
reg, err := oauth.NewRegistry(sessionStore, hmacSecret /*, RegistryOption... */)
if err != nil {
	return err
}
reg.Add(googleClient)
reg.Add(githubClient)
reg.Add(appleClient)

reg.Mount(mux) // or serve reg directly as an http.Handler
```

`Registry` binds state tokens to the originating provider and flow intent (login vs. link) and mounts five routes per provider: `GET /auth/{provider}`, `GET|POST /auth/{provider}/callback`, `POST /auth/{provider}/link`, `GET /auth/{provider}/link/complete`, and `POST /auth/{provider}/unlink`.

### JWT (`auth/jwt`)

`github.com/fletchhq/fletch/auth/jwt` signs and verifies JWTs using classical keys (`HMACKey`, `RSAKey`, `ECDSAKey`, `Ed25519Key`) as well as FIPS 204 post-quantum keys (`jwt.MLDSA44`, `jwt.MLDSA65`, `jwt.MLDSA87` via `jwt.MLDSAKey` and `jwt.MLDSAPublicKey`, published with `Key.PublicJWK()` and `jwt.MarshalJWKS(...)` under `kty: "AKP"`).

Sign tokens with `jwt.Sign`, verify with `Verifier.Verify` or a JWKS set from `jwt.NewJWKS`, protect routes with `jwt.Middleware(v, Optional, OnError)`, and read verified claims via `jwt.ClaimsFromContext` and `jwt.Subject`.

For rotating refresh token pairs, use `Issuer.Issue` and `Issuer.Refresh`. Refresh tokens are single-use; replaying an already-rotated token returns `jwt.ErrRefreshReused` so you can revoke the token family.

### API keys (`auth/apikey`)

`github.com/fletchhq/fletch/auth/apikey` manages scoped machine credentials through `Manager`:

- `Create` mints a key and stores only its hash.
- `Verify` validates a presented key and returns its metadata and scopes.
- `Revoke` permanently disables a key.
- `Authorize` checks whether a verified key holds a required scope.

Attach `apikey.Middleware(m, Optional, RequireScopes)` to API route groups, guard individual routes with `apikey.RequireScope`, and read the active key from context with `apikey.FromContext`.

### Role-based access control (`auth/rbac`)

`github.com/fletchhq/fletch/auth/rbac` defines static roles and resource policies without an external policy engine. `rbac.NewPolicy` returns `(*rbac.Policy, error)`:

```go
policy, err := rbac.NewPolicy(adminRole, memberRole)
if err != nil {
	return err
}
policy.RegisterResource("projects", projectRules)
```

Evaluate permissions in code with `policy.Authorize`, `policy.Require`, or `policy.RequireOn`, attach route middleware with `policy.Middleware(perm)`, and pass subjects on context with `rbac.WithSubject` and `rbac.SubjectFrom`.

## Multi-factor authentication

Both MFA packages are standalone, stdlib-only leaf modules.

### TOTP (`auth/totp`)

`github.com/fletchhq/fletch/auth/totp` implements RFC 6238 TOTP (`SHA1` default, with `SHA256` and `SHA512` supported; 6 or 8 digits; 30-second period; ±1 step default clock skew) and generates inline SVG QR codes in pure Go:

```go
secret, err := totp.GenerateSecret()
if err != nil {
	return err
}

t, err := totp.New(/* options */)
if err != nil {
	return err
}

uri := t.URI("MyApp", user.Email, secret)
svg, err := totp.QRCodeSVG(uri /*, options */)
```

Verify submitted codes in constant time with `t.Verify(secret, code) (int64, error)`, `t.VerifyAt(secret, code, at)`, or `t.VerifyOnce(ctx, store, key, secret, code) (int64, error)` (recording the matched time step in a `totp.ReplayStore` such as `totp.NewMemoryReplayStore()` in dev or a shared database/Redis store in production; reuse returns `totp.ErrReplayed`).

Generate and verify single-use recovery codes with the same package:

```go
codes, err := totp.GenerateRecoveryCodes(8)
hash, err := totp.HashRecoveryCode(codes[0])

norm, ok := totp.NormalizeRecoveryCode(submitted)
if !ok {
	return errors.New("invalid recovery code format")
}
matchedIdx, err := totp.VerifyRecoveryCode(norm, storedHashes)
```

Delete the stored hash at `matchedIdx` once accepted so each recovery code works once.

### Passkeys (`auth/passkey`)

`github.com/fletchhq/fletch/auth/passkey` implements WebAuthn Level 2/3 registration and login ceremonies in pure Go using a minimal CBOR decoder and COSE verification for `ES256`, `Ed25519`, and `RS256`:

```go
rp, err := passkey.New("example.com",
	passkey.WithRPName("Example"),
	passkey.WithOrigins("https://example.com"),
)
```

Pass `passkey.WithAllowedOrigin(func(origin string) bool)` for multi-domain or tenant-subdomain apps, `WithResidentKey` and `WithUserVerification` for authenticator requirements, `WithChallengeStore` for multi-node deployments (defaulting to `passkey.MemoryChallengeStore`), and `WithClock` for tests.

Run registration with `rp.BeginRegistration(ctx, user, exclude)` and `rp.FinishRegistration(ctx, userID, response)`, and login with `rp.BeginDiscoverableLogin(ctx)` (or `rp.BeginLogin(ctx, userID, creds)`) followed by `rp.FinishLogin(ctx, response, lookup)`. Sign-count clone detection rejects `newCount <= oldCount` whenever either counter is non-zero while permitting synced passkeys that report `0 -> 0`.

## Audited impersonation

`auth.Impersonation` lets support engineers inspect an account as a target user without silent session swaps:

```go
im, err := auth.NewImpersonation(sessions, authorizeFn, recordFn)
```

Calling `im.Start(w, r, target, reason)` runs `authorizeFn`. Denied attempts are rejected and logged via `recordFn`; self-impersonation and nested impersonation are rejected. When authorized, `Start` parks the actor's real session server-side under a fresh ID, writes the audit event (rolling back if `recordFn` fails), and issues an impersonation session with `Subject` set to `target` and `ImpersonatorID` set to the actor. `im.Stop(w, r)` restores the actor's parked session, rotates the session ID, and records the stop audit event.

Inspect impersonation state in downstream handlers:

```go
if actorID, ok := auth.Impersonator(r.Context()); ok {
	_ = actorID // running under impersonation
}
if auth.IsImpersonating(r.Context()) {
	// restrict destructive billing or credential actions
}
```

If you want a persistent impersonation exit banner, CSRF-protected exit endpoint, and automatic `impersonator_id` metadata in an admin UI, see the [Sight admin panel](/docs/ecosystem/sight) ecosystem package.

## Starter auth scaffold (`fletch make auth`)

Generate a self-contained `modules/auth/` vertical slice you own and edit directly:

```bash
fletch make auth
fletch make auth --social --passkeys
```

By default, `fletch make auth` scaffolds registration, Argon2id login protected by `auth.LoginThrottle`, logout, email verification (`auth/signedurl`), single-use password reset, magic-link login, rotating remember-me tokens, TOTP 2FA with recovery codes, active session management ("Log out other devices"), Crest views, and `ui/emails/` templates. Pass `--social` to wire `oauth.Registry`, `--passkeys` to wire `auth/passkey`, and `--force` to overwrite existing scaffolded files.

## Reference

### Router methods and typed helpers

| Symbol | Purpose |
| --- | --- |
| `router.New(opts...)` | Creates a standalone router with optional configuration. |
| `Use(mw...)` | Appends middleware to the router or current group. |
| `Group(prefix, mw...)` | Creates a prefixed sub-router with scoped middleware. |
| `Handle(method, pattern, h, opts...)` | Registers an `http.Handler` for a method and pattern. |
| `Mount(prefix, h)` | Delegates all requests under `prefix` to an `http.Handler`. |
| `URL(name, pairs...)` | Builds a path for a named route using key-value pairs. |
| `Routes() []RouteInfo` / `RouteTable() []Route` | Inspects registered routes. |
| `router.WithName(name)` / `router.WithKind(kind)` | Sets route name and metadata kind. |
| `GetJSON`, `PostJSON`, `PutJSON`, `PatchJSON`, `DeleteJSON` | Typed JSON endpoints. |
| `GetText`, `PostText`, `GetHTML` | Typed plain-text and raw HTML (`router.Renderer`) endpoints. |
| `GetPage`, `PostForm`, `PutForm`, `PatchForm`, `DeleteForm` | Typed Crest page and HTML form endpoints returning `*router.PageResult`. |

### Diagnostics (`fletch check`)

| Code | Cause |
| --- | --- |
| `W0101` | Duplicate route name. |
| `W0102` | Duplicate HTTP method and path combination. |
| `W0103` | Invalid route pattern syntax. |
| `W0201` | Binding input does not implement `Authorize` (or has ambiguous embedded `Authorize`) and does not embed `fletch.Public`. |
| `W0207` | Trivial `Authorize` method always returning `nil`; embed `fletch.Public` instead. |
