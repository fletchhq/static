package static

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"fletch.page/router"
)

type capacityApp struct{ rt *router.Router }

func (a capacityApp) Router() *router.Router { return a.rt }
func (a capacityApp) Handler() http.Handler  { return a.rt }

func TestKeyedCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := capacityApp{router.New()}
		release := make(chan struct{})
		a.rt.Handle("GET", "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "busy.test" {
				<-release
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>public</html>")
		}))
		p := Prerender(a, WithHostKey())
		if err := p.Warm(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Seed all but one slot without running compression thousands of times.
		entries := map[cacheKey]*snapshot{}
		for i := range maxKeyedEntries - 1 {
			entries[cacheKey{host: fmt.Sprintf("h%d.test", i), path: "/"}] = &snapshot{live: true}
		}
		p.snaps.Store(&entries)
		lookup := func(host string) *snapshot { return p.lookup(httptest.NewRequest("GET", "http://"+host+"/", nil)) }
		var detached *snapshot
		go func() { detached = lookup("busy.test") }()
		synctest.Wait()
		if lookup("other.test") != nil {
			t.Fatal("pending flight did not reserve capacity")
		}
		if err := p.InvalidateHost("busy.test"); err != nil {
			t.Fatal(err)
		}
		if lookup("other.test") != nil {
			t.Fatal("detached render escaped the bound")
		}
		close(release)
		synctest.Wait()
		if detached != nil || lookup("other.test") == nil || lookup("new.test") != nil {
			t.Fatal("unexpected admission at capacity")
		}
		if err := p.InvalidateHost("h0.test"); err != nil {
			t.Fatal(err)
		}
		if lookup("new.test") == nil || len(*p.snaps.Load()) != maxKeyedEntries || len(p.hostPlans) != 1 || len(p.flights) != 0 {
			t.Fatal("evicted slot not reused or state leaked")
		}
	})
}
