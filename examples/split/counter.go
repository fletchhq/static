package main

import (
	"context"

	"github.com/fletchhq/fletch/live"
)

// Counter is the Live page the static site ships as a shell. It joins the
// backend after load and counts clicks there.
type Counter struct {
	Count int
}

func (c *Counter) Mount(*live.Ctx) error { return nil }

func (c *Counter) Inc(context.Context) error {
	c.Count++
	return nil
}
