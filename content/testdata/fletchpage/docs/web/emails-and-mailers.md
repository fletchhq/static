---
title: "Emails & Mailers"
description: "Send transactional email with Crest HTML templates in ui/emails/, mail.RenderHTML, attachments, error classes, SMTP, SES, Postmark, and Resend."
seoTitle: "Emails and mailers · Fletch"
ogTitle: "Emails and mailers"
ogSubtitle: "Crest HTML emails, SMTP, SES, Postmark, Resend, and dev preview."
ogImageAlt: "Fletch docs card titled \"Emails and mailers\" listing Crest HTML templates, SMTP, SES, Postmark, Resend, and dev preview."
package: "github.com/fletchhq/fletch/mail"
packages:
  - "github.com/fletchhq/fletch/mail"
---

The `github.com/fletchhq/fletch/mail` package defines a provider-independent `Mailer` interface, renders Crest components into HTML email bodies, classifies transport failures for safe job retries, and ships an in-memory outbox for development and tests. Core `mail` and every official provider submodule depend only on the Go standard library.

## Configuring a mailer

Every transport implements `mail.Mailer`:

```go
type Mailer interface {
	Send(ctx context.Context, m Message) error
	Describe() Description
}
```

Constructors never perform network I/O. Wire your chosen mailer into the application in `bootstrap/app.go` with `fletch.WithMailer`:

```go
app := fletch.New(
	fletch.WithMailer(mailer),
)
```

SMTP is built directly into the core `github.com/fletchhq/fletch/mail` package via `mail.SMTP`. There is no separate `mail/smtp` submodule. Hosted HTTP API drivers live in standalone submodules (`mail/resend`, `mail/postmark`, `mail/ses`) so applications import only the transport they use.

Configure whichever driver matches your environment:

```go tab="SMTP (core mail)"
import (
	"time"

	"github.com/fletchhq/fletch/mail"
)

// Connects on Send, not in the constructor.
// Port defaults to 587 (STARTTLS), or 465 when ImplicitTLS is true.
// Timeout defaults to 30s.
m := mail.SMTP(mail.SMTPConfig{
	Host:        cfg.SMTPHost,
	Port:        587,
	Username:    cfg.SMTPUser,
	Password:    cfg.SMTPPass,
	ImplicitTLS: false,
	RequireTLS:  true,
	Timeout:     10 * time.Second,
	TLSConfig:   nil,
})
```

```go tab="Resend"
import "github.com/fletchhq/fletch/mail/resend"

// Uses https://api.resend.com/emails by default and refuses HTTP redirects.
// A Reply-To entry in Message.Headers is mapped to Resend's reply_to field.
m := resend.New(
	resend.APIKey(cfg.ResendAPIKey),
	// Optional overrides:
	// resend.Endpoint("https://api.resend.com/emails"),
	// resend.HTTPClient(customHTTPClient),
)
```

```go tab="Postmark"
import "github.com/fletchhq/fletch/mail/postmark"

// Uses https://api.postmarkapp.com/email by default and refuses HTTP redirects.
// A Reply-To entry in Message.Headers is mapped to Postmark's ReplyTo field.
m := postmark.New(
	postmark.Token(cfg.PostmarkToken),
	postmark.MessageStream("outbound"),
	// Optional overrides:
	// postmark.Endpoint("https://api.postmarkapp.com/email"),
	// postmark.HTTPClient(customHTTPClient),
)
```

```go tab="Amazon SES"
import "github.com/fletchhq/fletch/mail/ses"

// Signs SES v2 API requests with AWS Signature V4 over net/http.
// Region defaults to AWS_REGION, then AWS_DEFAULT_REGION, then us-east-1.
m := ses.New(
	ses.Region("us-east-1"),
	ses.WithCredentialsProvider(ses.DefaultCredentials()),
	ses.ConfigurationSet("transactional"),
)
```

For Amazon SES, you may pass static credentials with `ses.Credentials(accessKey, secretKey)` (and `ses.SessionToken(token)` for temporary sessions), or compose a credential provider chain with `ses.WithCredentialsProvider(...)` using `ses.DefaultCredentials()`, `ses.ChainCredentials(...)`, `ses.EnvCredentials()`, `ses.ContainerCredentials(...)`, `ses.IMDSCredentials(...)`, `ses.CachedCredentials(...)`, and `ses.StaticCredentials(...)`. When neither option is set, `ses.New` uses `ses.CachedCredentials(ses.DefaultCredentials())`.

## Crest email templates in `ui/emails/`

Scaffold a new email template with the CLI:

```bash
fletch make email welcome
```

This creates `ui/emails/welcome.go` and `ui/emails/welcome.crest`. If `ui/emails/layout.go` and `ui/emails/layout.crest` do not exist yet, the generator creates a 600px table layout for you as well.

Every compiled Crest component satisfies `mail.Component` structurally without `mail` importing `crest`:

```go
type Component interface {
	Render(ctx context.Context, w io.Writer) error
}
```

Define the fields your email needs in `ui/emails/welcome.go`:

```go
package emails

type Welcome struct {
	Subject      string
	Name         string
	DashboardURL string
}
```

Write the template in `ui/emails/welcome.crest`. Because it shares package `emails` with the layout, it references `<Layout>` directly and reads fields through its receiver `w`:

```html
<!-- ui/emails/welcome.crest -->
<Layout title={w.Subject}>
  <h1 style="margin:0 0 16px;font-size:22px;">Welcome, {w.Name}</h1>
  <p>Your account is ready. Your starter guide is attached.</p>
  <p><a href={w.DashboardURL}>Open your dashboard</a></p>
</Layout>
```

Run `fletch gen` after editing templates to regenerate the compiled Go renderers.

## Building messages and attachments

Build outbound emails with `mail.Message` and `mail.Attachment`. At least one of `Text` or `HTML` is required; providing both emits a `multipart/alternative` body with a plain-text fallback.

```go
type Message struct {
	From        string
	To          []string
	CC          []string
	BCC         []string
	Subject     string
	Text        string
	HTML        string
	Headers     map[string]string
	Attachments []Attachment
}

type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}
```

`Attachment.MediaType()` returns `ContentType` when set, or `"application/octet-stream"` when empty. Call `msg.Validate()` to check addresses, recipient counts, body presence, CRLF header injection, and attachment metadata before sending (every transport also calls it inside `Send`). Validation errors wrap `mail.ErrInvalidMessage`.

Keep template rendering and message assembly inside an application `mailer/` package so handlers and background workers call typed methods:

```go
package mailer

import (
	"context"
	"fmt"

	"github.com/fletchhq/fletch/mail"
	"myapp/ui/emails"
)

type AppMailer struct {
	transport mail.Mailer
	from      string
}

func New(transport mail.Mailer, from string) *AppMailer {
	return &AppMailer{transport: transport, from: from}
}

func (m *AppMailer) SendWelcome(ctx context.Context, to, name, dashboardURL string, guidePDF []byte) error {
	html, err := mail.RenderHTML(ctx, emails.Welcome{
		Subject:      "Welcome to MyApp",
		Name:         name,
		DashboardURL: dashboardURL,
	})
	if err != nil {
		return err
	}

	msg := mail.Message{
		From:    m.from,
		To:      []string{to},
		Subject: "Welcome to MyApp",
		Text:    fmt.Sprintf("Welcome, %s.\n\nOpen your dashboard: %s\n", name, dashboardURL),
		HTML:    html,
		Attachments: []mail.Attachment{
			{
				Filename:    "starter-guide.pdf",
				ContentType: "application/pdf",
				Data:        guidePDF,
			},
		},
	}

	return m.transport.Send(ctx, msg)
}
```

`mail.RenderHTML(ctx, c)` renders any `mail.Component` into a string for `Message.HTML` and returns an error wrapping `mail.ErrInvalidMessage` if `c` is `nil`.

## Delivery errors and safe retries

Blindly retrying every failed email send can deliver duplicate messages to users if the network dropped after the remote provider accepted the payload. Fletch's mail transports classify failures into two outcomes wrapped in `*mail.DeliveryError`:

- **Not sent** (`mail.DeliveryNotSent`, matched by `errors.Is(err, mail.ErrNotSent)`): the transport failed before handing the message off (dial failure, TLS handshake error, SMTP auth or `RCPT TO` rejection, HTTP 4xx response, or refused redirect). Retrying will not duplicate the email.
- **Uncertain** (`mail.DeliveryUncertain`): the connection dropped or timed out after message transmission started, or an HTTP API returned `408` or a `5xx` status. The provider may already have queued the message.

Inspect the error inside a Quiver job worker so only `mail.ErrNotSent` failures trigger automatic retries:

```go
err := w.mailer.SendWelcome(ctx, job.Args.To, job.Args.Name, job.Args.DashboardURL, pdf)
if err != nil {
	if errors.Is(err, mail.ErrNotSent) {
		return err // safe for Quiver to retry with backoff
	}
	var derr *mail.DeliveryError
	if errors.As(err, &derr) {
		w.log.Warn("mail delivery outcome uncertain; skipping auto-retry", "err", derr)
		return quiver.Discard(err)
	}
	return err
}
```

> [!TIP]
> When writing a custom `mail.Mailer` adapter, wrap transport failures with `mail.NotSent(err)`, `mail.Uncertain(err)`, or `mail.HTTPError(err)` so callers and workers get the same retry contract.

## Local preview and testing

### In-memory `mail.Outbox`

In development and tests, pass `mail.Outbox()` to capture every sent email in memory without touching the network:

```go
outbox := mail.Outbox()
app := fletch.New(fletch.WithMailer(outbox))
```

`mail.Outbox()` returns an `*mail.OutboxMailer`. Each recorded message is copied on `Send` and assigned a stable string ID (`"1"`, `"2"`, and so on) that `Delete` and `Reset` never reuse.

### Dev Dashboard Mail tab

When you run `fletch dev` with `mail.Outbox()` wired into the app, the Dev Dashboard (`http://127.0.0.1:4000`) displays captured messages live in its **Mail** tab. Each entry provides:

- Sandboxed HTML preview with Desktop and Mobile (375px) viewport toggles
- Plain-text body view
- Message headers view
- Raw RFC 5322 message source (generated by `OutboxEntry.Raw()`)
- Attachments list with download links

### Contract tests for custom mailers

If you build a custom `mail.Mailer` implementation, verify it against Fletch's contract test suite in `github.com/fletchhq/fletch/mail/mailtest`:

```go
package mymailer_test

import (
	"testing"

	"github.com/fletchhq/fletch/mail"
	"github.com/fletchhq/fletch/mail/mailtest"
)

func TestMailerContract(t *testing.T) {
	mailtest.Run(t, func(t *testing.T) mail.Mailer {
		return newTestMailer(t)
	})
}
```

## Reference

### Mail providers

| Provider | Import path | Constructor |
| :--- | :--- | :--- |
| Dev outbox | `github.com/fletchhq/fletch/mail` | `mail.Outbox()` |
| SMTP | `github.com/fletchhq/fletch/mail` | `mail.SMTP(mail.SMTPConfig{...})` |
| Resend | `github.com/fletchhq/fletch/mail/resend` | `resend.New(...)` |
| Postmark | `github.com/fletchhq/fletch/mail/postmark` | `postmark.New(...)` |
| Amazon SES | `github.com/fletchhq/fletch/mail/ses` | `ses.New(...)` |

### `OutboxMailer` methods

| Method | Purpose |
| :--- | :--- |
| `Messages()` | Returns copies of captured `mail.Message` values, oldest first |
| `Entries()` | Returns copies of `mail.OutboxEntry` values with IDs and send timestamps |
| `Entry(id)` | Looks up a single captured `mail.OutboxEntry` by ID |
| `Delete(id)` | Removes one entry and reports whether it existed |
| `Reset()` | Clears all captured messages (useful between tests) |
| `Changed()` | Returns a channel closed on the next send, delete, or reset |
| `OnSend(fn)` | Registers a hook called with `(ctx, entry)` after each send; returns a `remove` func |
| `Handler()` | Returns an `http.Handler` serving the outbox UI/API (also via `mail.DevHandler(o)`) |
