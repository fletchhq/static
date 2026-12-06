package static

import "context"

// Invalidation is the message InvalidateOn acts on.
type Invalidation struct {
	Paths []string `json:"paths"`
}

// Subscriber delivers Invalidation messages. A pubsub.TypedTopic of
// Invalidation satisfies it, so this package needs no pubsub import:
//
//	topic := pubsub.Bind(bus, pubsub.NewTopic[static.Invalidation]("static.invalidate"))
//	cancel, err := static.InvalidateOn(ctx, topic, pre)
//	// on publish, from any node:
//	topic.Publish(ctx, static.Invalidation{Paths: []string{"/blog", "/blog/new-post"}})
type Subscriber interface {
	Subscribe(ctx context.Context, fn func(Invalidation)) (cancel func(), err error)
}

// InvalidateOn calls pre.Invalidate for every message sub delivers, so a
// publish on one node drops the snapshots on all of them. It runs until
// cancel is called or ctx is done.
func InvalidateOn(ctx context.Context, sub Subscriber, pre *Prerenderer) (cancel func(), err error) {
	return sub.Subscribe(ctx, func(m Invalidation) { pre.Invalidate(m.Paths...) })
}
