---
title: "Security & hardening"
description: "Harden Fletch apps with CSP nonces, HSTS, CSRF, OriginProtection, signed webhooks, rate limits, sealed tokens, Live binding, and audit logging."
seoTitle: "Security and hardening · Fletch"
ogTitle: "Security and hardening"
ogSubtitle: "CSP nonces, CSRF, signed webhooks, rate limits, sealed tokens, and Live binding."
ogImageAlt: 'Fletch docs card "Security and hardening": CSP nonces, CSRF, signed webhooks, rate limits, sealed tokens, Live binding.'
package: "github.com/fletchhq/fletch/router"
packages:
  - "github.com/fletchhq/fletch/auth"
  - "github.com/fletchhq/fletch/router"
---

Fletch protects applications at two layers: runtime middleware across `router`, `auth`, `live`, `obs`, and `audit`, and static analysis in `fletch check`. Most browser defenses belong on your root router, while focused packages handle webhooks, rate limits, expiring tokens, and compliance trails.

## Introduction

Web security usually breaks at the seams between packages: a reverse proxy header gets trusted by accident, a webhook body is parsed before signature verification, or a revoked session leaves a WebSocket open. Fletch ships small, standard-library middleware for each boundary so you can assemble strict defaults in `bootstrap/app.go`.

Every control on this page is composable. You may enable only the pieces your routes need and verify the configuration statically with `fletch check`.

## Security headers and CSP nonces

The `github.com/fletchhq/fletch/router/secure` middleware writes transport and browser security headers on every response and generates a fresh 128-bit cryptographic nonce per request.

Attach the default policy to your router with `secure.New(secure.Default())`:

```go
package bootstrap

import (
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/router/secure"
)

func configureSecurity(app *fletch.App) {
	app.Use(secure.New(secure.Default()))
}
```

`secure.Default()` sets these headers:

- `Strict-Transport-Security`: two-year `max-age` with `includeSubDomains`, sent only when the request arrived over TLS or when a trusted proxy reported `https` through `router.ForwardedHeaders` or `router.WithForwarded`. Raw `X-Forwarded-Proto` headers are never trusted.
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: strict-origin-when-cross-origin`
- `Permissions-Policy: camera=(), microphone=(), geolocation=()`
- `Content-Security-Policy`: locks `default-src`, `base-uri`, and `form-action` to `'self'`, sets `object-src 'none'` and `frame-ancestors 'none'`, and replaces `secure.NonceSource` (`"{nonce}"`) in `script-src` and `style-src` with the per-request `'nonce-...'` token.

Read the current request's nonce in a `.crest` template with `secure.Nonce(ctx)` whenever you emit an inline `<script>` or `<style>` tag:

```html
<script nonce={ secure.Nonce(ctx) }>
  window.APP_BOOT = { locale: "en-US" };
</script>
```

Fletch passes `secure.Nonce(ctx)` into the Live client runtime and `<f:alpine />` automatically, so built-in scripts work under a strict CSP without manual attributes.

### Alpine CSP build vs. standard Alpine

Fletch uses `@alpinejs/csp` by default so Alpine directives execute under `script-src 'self' 'nonce-...'` without `'unsafe-eval'`. If you switch to the standard Alpine build while keeping a strict CSP that omits `'unsafe-eval'`, `fletch check` reports diagnostic `W0315`. Either switch back to the CSP build or add `'unsafe-eval'` to `script-src` explicitly.

## CSRF and origin protection

Cross-site request forgery middleware lives in `github.com/fletchhq/fletch/auth`. Use both `auth.CSRF` and `auth.OriginProtection` on browser route groups.

`auth.CSRF` implements a signed double-submit cookie (`<token>.<hmac(token)>`) and requires a secret of at least 32 bytes. Both `auth.CSRF` and `auth.OriginProtection` return an error if their configuration is invalid:

```go
csrfMW, err := auth.CSRF(csrfSecret)
if err != nil {
	return err
}

originMW, err := auth.OriginProtection(
	"https://app.example.com",
	"https://admin.example.com",
)
if err != nil {
	return err
}

app.Use(originMW, csrfMW)
```

Place `<f:csrf />` inside every state-changing HTML form in your `.crest` templates:

```html
<form method="POST" action="/settings/profile">
  <f:csrf />
  <input type="text" name="display_name" value={ user.DisplayName } />
  <button type="submit">Save</button>
</form>
```

The CSRF cookie defaults to `fletch_csrf` with `HttpOnly`, `SameSite=Lax`, and `Secure: true`. Pass `auth.WithCSRFSecure(false)` only for plain-HTTP local development.

For multipart uploads larger than 1 MiB (`auth.DefaultCSRFMaxBodyBytes`), either raise the cap with `auth.WithCSRFMaxBodyBytes` or send the token in the `X-CSRF-Token` request header so the middleware validates the header without parsing the multipart body.

When your app serves tenant custom domains that are not known at startup, use `auth.OriginProtectionFunc` to check dynamic `Origin` headers at request time. Live WebSocket upgrades apply origin checks at handshake time before mounting component state.

## Trusted proxies and forwarded headers

Behind a load balancer or reverse proxy, `r.RemoteAddr` holds the proxy's address rather than the client's. Never read `X-Forwarded-For` or `X-Forwarded-Proto` directly from incoming requests, because any client can forge them.

Use `router.TrustedProxies` to rewrite `r.RemoteAddr` only when the TCP peer belongs to a trusted CIDR or IP, and `router.ForwardedHeaders` to honor `X-Forwarded-Proto` from those same proxies:

```go
app.Use(
	router.TrustedProxies(router.PrivateRanges...),
	router.ForwardedHeaders(router.PrivateRanges, router.WithForwardedProto()),
	secure.New(secure.Default()),
)
```

`router.TrustedProxies` walks `X-Forwarded-For` from right to left, skipping trusted proxy addresses and stopping at the first untrusted address. A client-injected IP on the left side of the header is ignored.

Run `router.TrustedProxies` ahead of rate limiting and audit middleware so both record the real client IP. When your app uses `Router.Host` groups and a proxy rewrites `Host`, pass `router.WithForwarded(cidrs, router.WithForwardedProto(), router.WithForwardedHost())` as a router option so the host is rewritten before route matching.

## CORS and signed webhooks

### Cross-Origin Resource Sharing (`router/cors`)

Attach `github.com/fletchhq/fletch/router/cors` only to API route groups that accept browser calls from another origin. Avoid mounting wildcard CORS rules across cookie-authenticated HTML routes.

```go
api := r.Group("/api", cors.New(cors.Config{
	AllowedOrigins:   []string{"https://app.example.com", "https://*.partner.example"},
	AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE"},
	AllowedHeaders:   []string{"Authorization", "Content-Type"},
	AllowCredentials: true,
	MaxAge:           10 * time.Minute,
}))
```

`cors.New` always sets `Vary: Origin`, rejects disallowed preflight requests with `403`, and panics at startup if `AllowCredentials` is combined with `"*"`.

### Signed webhooks (`router/webhook`)

Webhook endpoints accept unauthenticated `POST` requests from external services, so they must verify a signature over the raw wire bytes before decoding JSON.

`github.com/fletchhq/fletch/router/webhook` is a standard-library package that reads the raw body with a size cap (`webhook.DefaultMaxBody`, 1 MiB), verifies the signature, deduplicates redeliveries, and unmarshals the payload into a typed struct:

```go
verifier := &webhook.HMACVerifier{
	Secrets:         [][]byte{[]byte(cfg.WebhookSecret), []byte(cfg.PreviousWebhookSecret)},
	SignatureHeader: "X-Webhook-Signature",
	Prefix:          "sha256=",
	TimestampHeader: "X-Webhook-Timestamp",
	Tolerance:       5 * time.Minute,
}

store := webhook.NewMemoryStore()

r.Handle(http.MethodPost, "/webhooks/shipping", webhook.Handle(
	verifier,
	store,
	func(ctx context.Context, ev ShippingEvent) error {
		return svc.RecordShipment(ctx, ev)
	},
	webhook.MaxBody(512<<10),
	webhook.DedupeTTL(24*time.Hour),
))
```

Listing multiple secrets in `HMACVerifier.Secrets` allows zero-downtime secret rotation. When `fn` returns an error, `webhook.Handle` releases the event ID from `store` and responds `500` so the sender's retry runs again; already-processed deliveries answer `200` without invoking `fn`. For multi-node deployments, replace `webhook.NewMemoryStore()` with a shared implementation of `webhook.Store`.

> [!TIP]
> For Stripe or Paddle billing webhooks, checkout flows, and subscription sync, use the [Tally billing](/docs/ecosystem/tally) ecosystem module (`github.com/fletchhq/tally`), which builds on these verification patterns with provider-specific signature headers.

## Rate limiting (`router/ratelimit`)

`github.com/fletchhq/fletch/router/ratelimit` provides fixed-window rate limiting middleware with pluggable storage. It writes `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset` on every counted request, and returns `429 Too Many Requests` with `Retry-After` once a key hits its limit.

If the backing store returns an error, the middleware fails closed with `500` rather than allowing unbounded traffic through.

```go tab="Memory (default)"
loginLimit := ratelimit.New(
	10,
	time.Minute,
	ratelimit.WithMethods(http.MethodPost),
)
```

```go tab="Postgres"
// Run rlpg.SchemaSQL() in a migration first.
store := rlpg.New(db.Pool())

apiLimit := ratelimit.New(
	120,
	time.Minute,
	ratelimit.WithStore(store),
	ratelimit.WithKeyFunc(func(r *http.Request) string {
		if user, ok := auth.User(r.Context()); ok {
			return "api:user:" + user
		}
		return "api:ip:" + ratelimit.ClientIP(r)
	}),
)
```

```go tab="Redis / Valkey"
store := rlredis.New(redisClient, rlredis.Prefix("myapp:rl:"))

apiLimit := ratelimit.New(
	120,
	time.Minute,
	ratelimit.WithStore(store),
)
```

Choose the store that matches your deployment:

- `ratelimit.NewMemoryStore`: bounded in-process store (default `65,536` keys via `ratelimit.WithMaxKeys`). Suitable for a single instance.
- `github.com/fletchhq/fletch/router/ratelimit/postgres`: counts requests with one atomic upsert against the `fletch_ratelimits` table using Postgres `now()` so clock skew across replicas does not affect windows. Call `store.Sweep(ctx)` periodically to remove expired rows.
- `github.com/fletchhq/fletch/router/ratelimit/redis`: executes one atomic Lua script per request against Redis or Valkey.

When multiple limiters share a single store, prefix keys inside `ratelimit.WithKeyFunc` so counters from different endpoints do not collide. Returning an empty string from `WithKeyFunc` skips limiting for that request.

## Sealed tokens and signed URLs

### Purpose-bound encrypted tokens (`auth/seal`)

`github.com/fletchhq/fletch/auth/seal` creates URL-safe, expiring, AES-256-GCM encrypted tokens for password resets, invitations, and email verification. Keys must be exactly 32 bytes (`seal.KeyLen`).

```go
sealer, err := seal.New(
	currentKey,
	seal.WithPreviousKeys(previousKey),
)
if err != nil {
	return err
}

token, err := sealer.Seal("email-verify", VerifyPayload{UserID: id}, 24*time.Hour)
```

Every token binds its purpose string into the AEAD additional authenticated data. A token created for `"email-verify"` fails with `seal.ErrInvalidToken` if presented to `"password-reset"`. Pass `seal.WithPreviousKeys` during key rotation so `Seal` encrypts with the new key while `Open` still accepts older unexpired tokens.

For asymmetric issuance where the emitter should not hold the decryption key, `auth/seal` also provides `seal.NewKEMEncryptor` and `seal.NewKEMDecryptor` backed by ML-KEM-768.

### Expiring signed URLs (`auth/signedurl`)

`github.com/fletchhq/fletch/auth/signedurl` appends an HMAC-SHA256 `sig` and `expires` query parameter for one-click unsubscribe links and temporary download routes. The secret must be at least 32 bytes (`signedurl.MinSecretLen`).

```go
signer, err := signedurl.New(secret)
if err != nil {
	return err
}

link, err := signer.Sign("https://app.example.com/downloads/report?id=42", time.Hour)

r.Handle(http.MethodGet, "/downloads/report", signer.RequireSignature()(downloadHandler))
```

The signature covers the escaped path and sorted query parameters, excluding scheme and host, so links continue to verify behind proxies. `RequireSignature` answers `401` when `sig` or `expires` is missing and `403` when the signature is invalid or expired.

## Authentication context and static checks

After `auth.SessionMiddleware` authenticates a request, read the caller's subject from the request context with `auth.User(ctx)`:

```go
func (h *ProfileHandler) Show(c *router.Ctx) error {
	subject, ok := auth.User(c.Context())
	if !ok {
		return router.ErrUnauthorized
	}
	return h.renderProfile(c, subject)
}
```

Use `auth.SessionFromContext(ctx)` when you need the full `auth.Session` record, and `auth.Impersonator(ctx)` to inspect whether an administrator is impersonating the caller.

`fletch check` enforces two static security rules before code reaches production:

- **Authorization coverage (`W0201`, `W0207`)**: every typed route input struct must implement `Authorize` or embed `router.Public` (`W0201`), and `Authorize` cannot be a stub that unconditionally returns `nil` (`W0207`).
- **PCI card-field lint**: `fletch check` flags `.crest` form inputs whose names match raw payment card numbers, CVVs, or expiration fields so cardholder data does not post directly to your application server. Collect card details through a payment provider's hosted elements or checkout instead (see [Tally billing](/docs/ecosystem/tally)).

## Live session hardening

Live views run over long-lived WebSocket or SSE connections, so session revocation must close active sockets rather than waiting for the next page load.

When you construct cookies through `app.SessionCookie(secret, opts...)`, Fletch wires `auth.WithOnSessionRevoked` directly to `(*fletch.App).EvictLiveBinding`. Logging out, changing a password, or revoking a user's sessions immediately closes every bound Live connection for that session.

Outside the root `fletch` package, connect revocation to `live.Handler` yourself:

```go
cookie, err := auth.NewSessionCookie(
	store,
	secret,
	auth.WithOnSessionRevoked(func(bindingKey string) {
		liveHandler.EvictBinding(bindingKey)
	}),
)
```

For apps with signed-in users, always configure `live.WithSessionBinding` using the auth session's binding key and pass a shared 32-byte `live.WithSecret` across replicas. Without binding, a leaked Live session ID could be attached by another client while the session remains alive.

Monitor these Live runtime error codes in logs and alerts:

| Code | Meaning |
| --- | --- |
| `W6002` | Client event mailbox overflowed; connection closed |
| `W6004` | Client submitted a forged or stale Live handler reference |
| `W6007` | Live join or event `POST` failed auth session binding |
| `W6012` | Live render exceeded `live.WithMaxHandlers` cap (default 10,000) |
| `W6013` | Live session closed after auth session revocation (`EvictBinding`) |

> [!WARNING]
> Runtime AX inspection endpoints (`/_fletch/ax/*`) are compiled only when building with `-tags fletchdev` (used by `fletch dev`). Even in dev builds, they refuse non-loopback peers, non-loopback `Host` headers, browser `Origin` or `Sec-Fetch-Site` headers, and any forwarded proxy headers.

## PHI redaction and audit logging

Applications handling protected health information (PHI), financial records, or regulated PII can redact sensitive values across logs, traces, and Live dev snapshots using `github.com/fletchhq/fletch/obs`, and record tamper-resistant action logs with `github.com/fletchhq/fletch/audit` and `github.com/fletchhq/fletch/audit/postgres`.

- Wrap sensitive fields in `obs.Sensitive[T]` and filter structured logs with `obs.NewRedactingHandler`.
- Tag sensitive Live component fields with `fletch:"phi"` so dev inspection masks them automatically.
- Wire `fletch.WithAudit(auditpg.New(pool))` to record authorized route calls and custom domain events into an append-only Postgres table.

See [Observability & audit](/docs/tooling/observability) for full setup, schema DDL, and option tables.

## Reference

| Package | Key symbols | Purpose |
| --- | --- | --- |
| `router/secure` | `Default`, `New`, `Nonce`, `NonceSource` | HSTS, CSP nonces, framing, nosniff, referrer, and permissions headers |
| `router` | `TrustedProxies`, `PrivateRanges`, `ForwardedHeaders`, `WithForwarded`, `TrustedProto` | Safe client IP and scheme extraction behind reverse proxies |
| `router/cors` | `New`, `Config` | Cross-origin resource sharing for API route groups |
| `router/webhook` | `Handle`, `HMACVerifier`, `ReadBody`, `Store`, `NewMemoryStore` | Raw-body signature verification and idempotent webhook delivery |
| `router/ratelimit` | `New`, `Store`, `NewMemoryStore`, `ClientIP`, `WithStore`, `WithKeyFunc` | Fixed-window HTTP rate limiting (plus `ratelimit/postgres` and `ratelimit/redis`) |
| `auth` | `CSRF`, `OriginProtection`, `OriginProtectionFunc`, `User`, `SessionFromContext` | Double-submit CSRF, cross-origin checks, and authenticated request context |
| `auth/seal` | `New`, `WithPreviousKeys`, `Sealer.Seal`, `Sealer.Open`, `NewKEMEncryptor` | Purpose-bound AES-256-GCM and ML-KEM-768 expiring tokens |
| `auth/signedurl` | `New`, `Signer.Sign`, `Signer.Verify`, `Signer.RequireSignature` | HMAC-SHA256 expiring URLs and route verification middleware |
