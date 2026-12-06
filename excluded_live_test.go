package static_test

import (
	"net/http"
	"testing"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

func TestExcludedLiveRouteIsNotS001(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.r.Handle(http.MethodGet, "/counter", http.NotFoundHandler(), router.WithKind("live"), router.WithName("counter"))
	res := statictest.ExportWith(t, a, static.ExportOptions{}, site(static.Exclude("/counter"))...)
	if d := res.Diagnostics(static.CodeLive); len(d) != 0 || res.Err != nil {
		t.Fatalf("an excluded Live route was reported: %+v", d)
	}
}
