package static_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/router/cors"
	"github.com/fletchhq/fletch/router/secure"
	"golang.org/x/net/websocket"
)

// fakeBackend is a router-only stand-in for a Fletch app with
// WithStaticFrontend: a Live page that renders a shell for export
// requests, its endpoint under /_fletch/live, the contract, CORS, and an
// Origin-or-token CSRF rule. The root module cannot import fletch, so this
// follows its wire behavior; examples/split runs the same proofs against
// real fletch. Each field breaks one part.
type fakeBackend struct {
	frontend    bool     // serve /_fletch/live/* and the contract
	origins     []string // what the backend allows
	credentials bool
	proto       int // the contract's and the endpoint's protocol
	contractFP  string
	build       string
	transports  []string
	leakSid     bool // shells carry a session id
	shellStatus int  // the shell answers this instead of rendering
	forms       []string
	noCORS      bool
	wsRefuse    bool
}

const (
	fakeFP    = "f00dfeedc0ffee01"
	fakeBuild = "b1"
)

func newFake() *fakeBackend {
	return &fakeBackend{frontend: true, origins: []string{"https://example.com"}, credentials: true, proto: 2,
		build: fakeBuild, transports: []string{"sse", "ws"}, forms: []string{"/contact"}}
}

func (f *fakeBackend) allows(origin string) bool { return slices.Contains(f.origins, origin) }

func (f *fakeBackend) shell(w http.ResponseWriter, r *http.Request) {
	info, ok := router.ExportFrom(r.Context())
	if f.shellStatus != 0 && ok {
		if f.shellStatus == http.StatusSeeOther {
			http.Redirect(w, r, "/login", f.shellStatus)
			return
		}
		http.Error(w, "sign in", f.shellStatus)
		return
	}
	sid, cred, body := "", "", "0"
	if !ok || f.leakSid {
		sid = "s1.signed"
	}
	if info.Credentials {
		cred = ` data-f-cred="include"`
	}
	if info.ShellEmpty {
		body = ""
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>c</title></head><body>`+
		`<div data-f-live data-f-sid="%s" data-f-endpoint="%s/counter" data-f-fp="%s" data-f-sig="{}" data-f-proto="2" data-f-build="%s"%s>%s</div>`+
		`<script nonce="%s">document.documentElement.dataset.js="1"</script></body></html>`,
		sid, info.LiveBase, fakeFP, f.build, cred, body, secure.Nonce(r.Context()))
}

// endpoint answers a join over SSE or WebSocket the way live.Handler does:
// a probe frame, or W6015 for another protocol.
func (f *fakeBackend) endpoint(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		websocket.Server{
			Handshake: func(c *websocket.Config, r *http.Request) error {
				if f.wsRefuse || !f.allows(r.Header.Get("Origin")) {
					return fmt.Errorf("origin not allowed")
				}
				return nil
			},
			Handler: func(ws *websocket.Conn) {
				var msg string
				if websocket.Message.Receive(ws, &msg) == nil {
					_ = websocket.Message.Send(ws, string(f.answer([]byte(msg))))
				}
				ws.Close()
			},
		}.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodGet {
		f.shell(w, r)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && !f.allows(o) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	b, _ := io.ReadAll(r.Body)
	frame := f.answer(b)
	w.Header().Set("Content-Type", "text/event-stream")
	if strings.Contains(string(frame), "W6015") {
		w.WriteHeader(http.StatusConflict)
	}
	fmt.Fprintf(w, "data: %s\n\n", frame)
}

func (f *fakeBackend) answer(join []byte) []byte {
	var j struct {
		V int `json:"v"`
	}
	_ = json.Unmarshal(join, &j)
	if j.V != f.proto {
		return []byte(`{"d":{"code":"W6015","msg":"runtime protocol ` + fmt.Sprint(j.V) + `, backend ` + fmt.Sprint(f.proto) + `: redeploy the static site"},"t":"err"}`)
	}
	return []byte(`{"build":"` + f.build + `","proto":` + fmt.Sprint(f.proto) + `,"t":"probe"}`)
}

func (f *fakeBackend) contract(w http.ResponseWriter, _ *http.Request) {
	fp := fakeFP
	if f.contractFP != "" {
		fp = f.contractFP
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"proto": f.proto, "build": f.build, "fletch": "test", "credentials": f.credentials,
		"transports": f.transports, "live": []map[string]string{{"name": "counter", "path": "/counter", "fp": fp}}})
}

// csrf refuses a POST without a token, except from an allowed Origin on a
// Live endpoint or a Forms path: fletch.CSRF's rule.
func (f *fakeBackend) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-CSRF-Token") != "" {
			next.ServeHTTP(w, r)
			return
		}
		covered := strings.HasPrefix(r.URL.Path, "/_fletch/live/") || slices.Contains(f.forms, r.URL.Path)
		if f.frontend && covered && f.allows(r.Header.Get("Origin")) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	})
}

// app builds the backend on a, which already has its static pages.
func (f *fakeBackend) app(a *testApp) *testApp {
	a.r.Use(f.csrf)
	ep := http.HandlerFunc(f.endpoint)
	a.r.Handle(http.MethodGet, "/counter", ep, router.WithName("counter"), router.WithKind("live"))
	a.r.Handle(http.MethodPost, "/counter", ep)
	a.r.Handle(http.MethodGet, "/readyz", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
	a.r.Handle(http.MethodPost, "/contact", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "sent") }))
	if f.frontend {
		a.r.Alias(http.MethodGet, "/counter", "/_fletch/live/counter", router.WithKind("live-endpoint"))
		a.r.Alias(http.MethodPost, "/counter", "/_fletch/live/counter", router.WithKind("live-endpoint"))
		a.r.Handle(http.MethodGet, "/_fletch/contract", http.HandlerFunc(f.contract))
	}
	inner := a.h
	c := cors.New(cors.Config{AllowedOrigins: f.origins, AllowedMethods: []string{"GET", "POST"},
		AllowedHeaders: []string{"Content-Type", "X-CSRF-Token", "Last-Event-ID"}, AllowCredentials: f.credentials})(inner)
	a.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.frontend && !f.noCORS && strings.HasPrefix(r.URL.Path, "/_fletch/") {
			c.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
	return a
}

// splitSite is a home page linking to the counter, an /app/ page and the
// contact form, on the fake backend.
func splitSite(f *fakeBackend) *testApp {
	a := newApp()
	a.html("", "/", plainDoc(`<a href="/counter">Counter</a> <a href="/app/dashboard">App</a> <a href="/contact">Contact</a>`))
	a.html("contact", "/contact", plainDoc(`<form method="post" action="/contact"><input type="hidden" name="_csrf" value="tok"><button>Send</button></form>`))
	a.r.Group("/app").Handle(http.MethodGet, "/dashboard", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "sign in", http.StatusUnauthorized)
	}))
	return f.app(a)
}
