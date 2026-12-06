---
title: "PubSub"
description: "Use Fletch PubSub for typed broadcast, consumer groups, wildcard patterns, and transactional outbox on memory, Postgres, NATS, SNS, or Redis."
seoTitle: "PubSub messaging · Fletch"
ogTitle: "PubSub messaging"
ogSubtitle: "Typed broadcast, consumer groups, wildcards, and outbox in Go."
ogImageAlt: 'Fletch docs card "PubSub messaging": broadcast, consumer groups, wildcards, and transactional outbox backends.'
badge: "pubsub"
package: "github.com/fletchhq/fletch/pubsub"
packages:
  - 'github.com/fletchhq/fletch/pubsub'
  - 'github.com/fletchhq/fletch/pubsub/postgres'
  - 'github.com/fletchhq/fletch/pubsub/nats'
  - 'github.com/fletchhq/fletch/pubsub/redis'
  - 'github.com/fletchhq/fletch/pubsub/sns'
offline: "pubsub"
---

`github.com/fletchhq/fletch/pubsub` is Fletch's standalone publish/subscribe package. It gives you typed topics, broadcast fan-out, durable consumer groups, wildcard patterns, and transactional publishing behind one `pubsub.Broker` contract.

## Introduction

Web applications often need two different kinds of messaging: live fan-out where every server replica must hear an event (such as LiveView updates or cache invalidation), and competing work distribution where only one replica in a service group should process a domain event (such as billing or search indexing). Fletch PubSub handles both through one Go API.

The core `pubsub` package depends only on the Go standard library and includes an in-process memory broker (`pubsub.Memory()`). Distributed backends live in standalone modules (`pubsub/postgres`, `pubsub/nats`, `pubsub/sns`, and `pubsub/redis`) so your binary imports only the transport you run. Inside a Fletch app, `app.PubSub()` always returns a `*pubsub.Bus` wrapping your chosen broker.

## Wiring the bus and backends

Every backend constructor returns `*Broker` directly with no error and performs no network I/O during construction. Connections open when you call `Start` or on the first `Publish` or `Subscribe` call.

Wrap the broker in `pubsub.NewBus` to attach middleware, tracing hooks, observers, or a SQL outbox, then register the bus on your application with `fletch.WithPubSub(bus)`.

```go tab="Memory"
import (
	"log/slog"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/pubsub"
)

broker := pubsub.Memory()
bus := pubsub.NewBus(broker,
	pubsub.Use(pubsub.Recover(), pubsub.Logger(slog.Default())),
)

app := fletch.New(fletch.WithPubSub(bus))
```

```go tab="Postgres"
import (
	"time"

	"github.com/fletchhq/fletch/pubsub"
	"github.com/fletchhq/fletch/pubsub/postgres"
)

broker := postgres.New(dsnOrPool,
	postgres.WithTable("fletch_pubsub_events"),
	postgres.WithChannel("fletch_pubsub"),
	postgres.WithRetention(24*time.Hour),
	postgres.WithPollInterval(30*time.Second),
	postgres.WithMaxAttempts(10),
	postgres.WithRetryDelay(time.Second),
	postgres.WithVisibilityTimeout(30*time.Second),
)
defer broker.Close()

bus := pubsub.NewBus(broker)
```

```go tab="NATS JetStream"
import (
	"time"

	"github.com/fletchhq/fletch/pubsub"
	"github.com/fletchhq/fletch/pubsub/nats"
)

broker := nats.New(serverURL,
	nats.WithStream("FLETCH_PUBSUB"),
	nats.WithSubjectPrefix("fletch.pubsub"),
	nats.WithMaxAge(7*24*time.Hour),
	nats.WithAckWait(30*time.Second),
)
defer broker.Close()

bus := pubsub.NewBus(broker)
```

```go tab="Amazon SNS"
import (
	"github.com/fletchhq/fletch/pubsub"
	"github.com/fletchhq/fletch/pubsub/sns"
)

broker := sns.New(snsClient,
	sns.WithTopicARNs(topicARNs),
	sns.WithSQS(sqsClient),
	sns.WithGroupQueues(groupQueues),
)
defer broker.Close()

bus := pubsub.NewBus(broker)
```

```go tab="Redis"
import (
	"github.com/fletchhq/fletch/pubsub"
	"github.com/fletchhq/fletch/pubsub/redis"
)

broker := redis.New(redisURL,
	redis.WithPrefix("fletch:pubsub:"),
	redis.WithMaxLen(10000),
)
defer broker.Close()

bus := pubsub.NewBus(broker)
```

Because backend constructors never dial immediately, configuration issues such as a bad URL or unreachable server surface when the broker starts or handles its first operation. Close the bus (`defer bus.Close()`) on shutdown to stop any outbox relay and close the underlying broker.

## Topics and publishing

Declare each topic once as a package-level `pubsub.Topic[T]` parameterized by its JSON payload type. Sharing that typed topic across publishers and subscribers keeps payload schemas checked at compile time.

```go
package orders

import (
	"context"

	"github.com/fletchhq/fletch/pubsub"
)

type OrderCreated struct {
	OrderID string `json:"order_id"`
	Total   int64  `json:"total"`
}

var Created = pubsub.NewTopic[OrderCreated]("orders.created")

func EmitCreated(ctx context.Context, bus *pubsub.Bus, evt OrderCreated) error {
	return pubsub.Publish(ctx, bus, Created, evt,
		pubsub.WithMeta("tenant", "acme"),
	)
}
```

`pubsub.Publish` accepts optional publish modifiers: `pubsub.WithMeta(k, v)`, `pubsub.WithID(id)`, `pubsub.WithTrace(trace)`, and FIFO ordering/deduplication hints `pubsub.WithGroupID(id)` and `pubsub.WithDedupID(id)` (used by Amazon SNS FIFO topics and ignored by other brokers). When working with raw bytes instead of JSON structs, call `pubsub.PublishRaw` and `pubsub.SubscribeRaw`.

## Subscribing

`pubsub.Subscribe` and `pubsub.SubscribePattern` both return `(func(), error)`. Call the returned cancel function to stop the subscription cleanly; it is safe to call more than once and safe to call from inside the handler. Canceling `ctx` ends the subscription as well.

### Broadcast subscriptions

By default, `pubsub.Subscribe` registers a broadcast subscription. Every running replica sees every message published on that topic after the subscription starts, which fits LiveView updates and in-process cache invalidation.

```go
unsub, err := pubsub.Subscribe(ctx, bus, orders.Created,
	func(ctx context.Context, m *pubsub.Message[orders.OrderCreated]) error {
		// Received by every running replica.
		invalidateOrderCache(m.Data.OrderID)
		return nil
	},
)
if err != nil {
	return err
}
defer unsub()
```

Each handler receives a `*pubsub.Message[T]` carrying `Data`, `ID`, `Topic`, `Meta`, `PublishedAt`, `Trace`, and `Group`. For broadcast subscriptions, returning an error reports the failure to observers and logs it, without redelivering the message.

### Consumer groups

Pass `pubsub.WithGroup(name)` to run competing durable consumers. Within a named group, only one replica handles each message at a time, while separate groups each receive their own copy.

```go
unsub, err := pubsub.Subscribe(ctx, bus, orders.Created,
	func(ctx context.Context, m *pubsub.Message[orders.OrderCreated]) error {
		// Handled by one replica in the "billing" group.
		return sendReceipt(ctx, m.Data.OrderID)
	},
	pubsub.WithGroup("billing"),
)
if err != nil {
	return err
}
defer unsub()
```

Returning `nil` acknowledges the message. Returning a non-nil error triggers redelivery with backoff up to the broker's retry limit. Because a member can crash before acknowledging a delivery or exceed the visibility timeout, group delivery is at-least-once and handlers must be idempotent. Calling `WithGroup` on a broker that lacks the `groups` capability returns `pubsub.ErrUnsupported`.

### Wildcard patterns

Use `pubsub.SubscribePattern` to match multiple dot-separated topics with two wildcard tokens:

- `*` matches exactly one segment (`"orders.*"` matches `"orders.created"`, not `"orders.eu.created"`).
- `>` at the end matches one or more trailing segments (`"orders.>"` matches both `"orders.created"` and `"orders.eu.created"`).

```go
unsub, err := pubsub.SubscribePattern(ctx, bus, "orders.*",
	func(ctx context.Context, m *pubsub.Message[any]) error {
		auditLog(m.Topic, m.ID)
		return nil
	},
)
if err != nil {
	return err
}
defer unsub()
```

Every backend validates patterns with `pubsub.ValidatePattern` and filters messages with `pubsub.MatchPattern`, so matching semantics stay identical across memory, Postgres, NATS, and Redis.

> [!NOTE]
> Wildcard subscriptions are broadcast-only. Combining `pubsub.SubscribePattern` with `pubsub.WithGroup` returns `pubsub.ErrUnsupported`.

### Binding a topic for LiveView

To bind a `Topic[T]` to a broker for packages such as `live` that expect a structural `Publish`/`Subscribe` source without importing `pubsub`, call `pubsub.Bind(bus, orders.Created)`. The returned `pubsub.TypedTopic[T]` exposes `Publish(ctx, msg)`, `Subscribe(ctx, func(T))`, and `Watch(ctx, fn, opts...)`.

## Transactional publishing and the SQL outbox

Use `pubsub.PublishTx` when an event must commit atomically with a database write. It accepts a `*sql.Tx`, a `*nock.Transaction` (or any value implementing `StdTx() *sql.Tx`), or a `pgx.Tx` on `pubsub/postgres`.

```go
if err := pubsub.PublishTx(ctx, bus, tx, orders.Created, evt); err != nil {
	return err
}
```

`pubsub/postgres` inserts the event row directly inside your Postgres transaction. For any other broker (memory, NATS, SNS, or Redis), attach the built-in SQL outbox to your `*pubsub.Bus`:

```go
bus := pubsub.NewBus(broker,
	pubsub.WithOutbox(sqlDB,
		pubsub.WithOutboxInterval(500*time.Millisecond),
		pubsub.WithOutboxMaxAttempts(10),
	),
)
bus.Start()
```

The bus creates the `fletch_pubsub_outbox` table automatically on first use, or you can include `pubsub.OutboxSchemaSQL("postgres")` (or `"sqlite"`) in your migrations ahead of time. A background relay polls committed rows and publishes them to the underlying broker in commit order. Calling `bus.Start()` starts the relay immediately on boot so rows left by a previous process are flushed right away. Rows that fail to decode or exceed `WithOutboxMaxAttempts` (default `10`) are dead-lettered (`dead_lettered_at`, `last_error`) so newer events keep flowing.

> [!WARNING]
> Calling `pubsub.PublishTx` on a bus whose broker lacks native transaction support and has no `WithOutbox` configured returns `pubsub.ErrNoTx`.

## Middleware, decode errors, and observability

Attach middleware across the entire bus with `pubsub.Use(...)` or per subscription with `pubsub.WithMiddleware(...)`. Core `pubsub` ships `pubsub.Recover()` and `pubsub.Logger(slog.Default())`.

Undecodable payloads are never dropped silently. When JSON decoding into `T` fails, PubSub reports a `*pubsub.DecodeError` to bus observers and invokes the callback passed to `pubsub.WithOnDecodeError(fn)` (or logs the error when no hook is set).

To inspect live traffic or wire metrics, call `bus.Observe(func(pubsub.EventRecord))` or pass `pubsub.WithObserver(fn)` to `pubsub.NewBus`. In development (`fletch dev`), the Dev Dashboard's **Events** panel uses `bus.Observe` and `bus.Subscriptions()` to display the last 500 publish, deliver, and decode-error events live, inspect pretty-printed JSON payloads and headers, and publish test events directly through your app's bus.

## Backend notes

### Postgres (`pubsub/postgres` and `pubsub/pgnotify`)

`pubsub/postgres` stores messages in a backing table (default `fletch_pubsub_events`, plus `_groups` and `_deliveries` tables for consumer groups) and uses `LISTEN/NOTIFY` to wake subscribers. Each notification carries a compact pointer rather than the full body, avoiding Postgres's 8000-byte `NOTIFY` payload limit, and any disconnected listener catches up from the table by sequence number. Consumer groups claim deliveries with `FOR UPDATE SKIP LOCKED`, and `PublishTx` writes inside the caller's transaction natively.

`github.com/fletchhq/fletch/pubsub/pgnotify` is a deprecated compatibility alias for `pubsub/postgres`. Its `Broker`, `Option`, `New`, `WithTable`, `WithChannel`, `WithRetention`, `WithReconnectDelay`, and `WithPollInterval` symbols alias `pubsub/postgres` directly and upgrade existing `pgnotify` tables in place on `Start`. New code should import `pubsub/postgres`.

### NATS JetStream (`pubsub/nats`)

`pubsub/nats` maps dot-separated topics onto JetStream subjects under a configurable prefix (default `fletch.pubsub` in stream `FLETCH_PUBSUB`). Wildcard patterns map straight onto NATS `*` and `>` subjects. Broadcast subscriptions use ordered ephemeral consumers, while consumer groups use durable explicit-ack consumers with exponential backoff (`WithRetryDelay`, `WithMaxAttempts`, `WithAckWait`). Pass `nats.WithMemoryStorage()` for ephemeral streams and `nats.WithNATSOptions(...)` for TLS, credentials, or NKeys.

### Amazon SNS (`pubsub/sns`)

`pubsub/sns` publishes payloads to SNS topic ARNs mapped via `sns.WithTopicARNs` or `sns.WithTopicResolver`, placing the envelope in a `"fletch"` message attribute and user metadata in plain string attributes so SNS filter policies can match them. It splits incoming delivery by subscription mode:

- **Consumer groups** read from one SQS queue per group subscribed to the SNS topic, configured with `sns.WithSQS`, `sns.WithGroupQueues`, or `sns.WithQueueResolver`. Both SNS envelope delivery and raw message delivery are supported.
- **Broadcast subscriptions** are fed by `broker.WebhookHandler()`, an `http.Handler` you mount on a route SNS can reach. It verifies AWS X.509 request signatures, confirms subscriptions automatically (disable with `sns.WithAutoConfirm(false)`), and verifies the signed `Subject` SHA-256 attribute digest before trusting message attributes.

### Redis (`pubsub/redis`)

`pubsub/redis` uses Redis Pub/Sub (`PUBLISH`, `SUBSCRIBE`, and `PSUBSCRIBE` on `<prefix>t:<topic>`) for broadcast and wildcard subscriptions, and appends every published message to a capped Redis Stream (`<prefix>s:<topic>`, default cap `10000` via `WithMaxLen`) for durable consumer groups using `XREADGROUP`. Unacknowledged group deliveries are reclaimed after `WithAckWait` (default `30s`) and dropped after `WithMaxAttempts` (default `10`). Pass `redis.WithClient(c)` to reuse an existing cluster or sentinel `UniversalClient`, or `redis.WithRedisOptions(fn)` to adjust parsed URL options.

### Testing custom brokers

If you implement a custom `pubsub.Broker`, verify fan-out, ordering, cancellation, decode errors, consumer groups, patterns, and transactions against the conformance suite in `pubsubtest.RunDriverSuite(t, newBroker)`.

## Reference

### Backend capabilities

| Backend | Module | Broadcast | Consumer groups | Wildcards | Native `PublishTx` |
| --- | --- | --- | --- | --- | --- |
| Memory | `pubsub` | Yes | Yes | Yes | No (use `WithOutbox`) |
| Postgres | `pubsub/postgres` | Yes | Yes | Yes | Yes |
| Postgres (alias) | `pubsub/pgnotify` | Yes | Yes | Yes | Yes (deprecated alias) |
| NATS JetStream | `pubsub/nats` | Yes | Yes | Native `*` and `>` | No (use `WithOutbox`) |
| Amazon SNS | `pubsub/sns` | Webhook (`WebhookHandler`) | SNS to SQS fan-out | No | No (use `WithOutbox`) |
| Redis | `pubsub/redis` | Redis Pub/Sub | Redis Streams (`XREADGROUP`) | Yes (`PSUBSCRIBE`) | No (use `WithOutbox`) |

### `pubsub.NewBus` options

| Option | Purpose |
| --- | --- |
| `pubsub.Use(mw...)` | Wraps every handler on the bus with middleware (`Recover`, `Logger`) |
| `pubsub.WithObserver(fn)` | Receives `pubsub.EventRecord` values for publishes, deliveries, and errors |
| `pubsub.WithTraceInjector(fn)` | Injects trace context from `ctx` into outgoing message metadata |
| `pubsub.WithTraceExtractor(fn)` | Restores trace context into the handler's `ctx` on receive |
| `pubsub.WithOutbox(db, opts...)` | Enables `PublishTx` via `fletch_pubsub_outbox` (`WithOutboxInterval`, `WithOutboxMaxAttempts`) |

### Subscribe options

| Option | Purpose |
| --- | --- |
| `pubsub.WithGroup(name)` | Joins a durable competing consumer group |
| `pubsub.WithOnDecodeError(fn)` | Handles payloads that fail to decode into `T` |
| `pubsub.WithMiddleware(mw...)` | Wraps a single subscription's handler |
