package static_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

var update = flag.Bool("update", false, "rewrite testdata/golden")

// diagCase builds an app that must produce code. The golden file holds every
// diagnostic with that code, so a change in what is reported, or how, shows
// up as a diff.
type diagCase struct {
	name string
	code string
	sev  ax.Severity
	// fails reports whether the export must fail.
	fails bool
	build func(t *testing.T) (*testApp, static.ExportOptions, []static.Option)
}

func site(opts ...static.Option) []static.Option {
	return append([]static.Option{static.URL("https://example.com")}, opts...)
}

var diagCases = []diagCase{
	{name: "S001_live_route", code: static.CodeLive, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			a.r.Handle(http.MethodGet, "/counter", http.NotFoundHandler(), router.WithKind("live"), router.WithName("counter"))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S001_live_markup", code: static.CodeLive, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc(`<div data-f-live="c1">0</div>`))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S002_csrf_form", code: static.CodeCSRF, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc(
				`<form method="post" action="/contact"><input type="hidden" name="_csrf" value="t"></form>`+
					`<form method="POST" action="https://formspree.io/f/abc"><input type="hidden" name="_csrf" value="t"></form>`))
			a.html("", "/contact", plainDoc("contact"))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S003_set_cookie", code: static.CodeSetCookie, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.r.Handle(http.MethodGet, "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.SetCookie(w, &http.Cookie{Name: "session", Value: "x"})
				fmt.Fprint(w, doc(r, "", "home"))
			}))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S004_status", code: static.CodeStatus, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			a.r.Handle(http.MethodGet, "/broken", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "database is down", http.StatusInternalServerError)
			}))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S004_catch_all_probe", code: static.CodeStatus, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			a.html("", "/{path...}", plainDoc("anything"))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S004_streaming_timeout", code: static.CodeStatus, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			a.r.Handle(http.MethodGet, "/events", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			return a, static.ExportOptions{PageTimeout: 50 * time.Millisecond}, site()
		}},
	{name: "S005_broken_link", code: static.CodeBrokenLink, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc(`<a href="/missing">x</a><img src="/img/none.png" alt="">`))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S005_missing_fragment", code: static.CodeBrokenLink, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc(`<a href="/about#team">ok</a><a href="/about#nope">bad</a><a href="#self">bad</a><a href="#top">top</a>`))
			a.html("", "/about", plainDoc(`<h2 id="team">Team</h2>`))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S006_nondeterministic", code: static.CodeNondeterministic, sev: ax.SeverityWarning,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			var n atomic.Int64
			a.html("", "/", func(r *http.Request) string { return doc(r, "", fmt.Sprintf("render %d", n.Add(1))) })
			return a, static.ExportOptions{Verify: true}, site()
		}},
	{name: "S007_inline_handlers", code: static.CodeInlineHandler, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc(`<button onclick="go()">Go</button><p style="color:red">x</p>`))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S008_script_origin", code: static.CodeScriptOrigin, sev: ax.SeverityInfo,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			return umamiApp(), static.ExportOptions{}, site()
		}},
	{name: "S008_script_origin_strict", code: static.CodeScriptOrigin, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			return umamiApp(), static.ExportOptions{}, site(static.CSPStrict())
		}},
	{name: "S009_private_cache", code: static.CodePrivateCache, sev: ax.SeverityWarning,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.r.Handle(http.MethodGet, "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Add("Vary", "Cookie")
				fmt.Fprint(w, doc(r, "", "home"))
			}))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S010_base_literal", code: static.CodeBaseLiteral, sev: ax.SeverityWarning,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", func(r *http.Request) string {
				return doc(r, `<script nonce="`+secure.Nonce(r.Context())+`">fetch("/api/data.json")</script>`, "home")
			})
			return a, static.ExportOptions{}, site(static.Base("/repo"))
		}},
	{name: "S011_case_collision", code: static.CodePathCollision, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			a.html("", "/About", plainDoc("upper"))
			a.html("", "/about", plainDoc("lower"))
			a.text("/guide.html", "text/html; charset=utf-8", "<p>raw</p>")
			a.html("", "/guide", plainDoc("page"))
			return a, static.ExportOptions{}, site()
		}},
	{name: "S012_redirect_limit", code: static.CodeHostLimit, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			opts := site()
			for i := range 1001 {
				opts = append(opts, static.Redirect(fmt.Sprintf("/old/%d", i), "/", http.StatusMovedPermanently))
			}
			return a, static.ExportOptions{}, opts
		}},
	{name: "S012_public_conflict", code: static.CodeHostLimit, sev: ax.SeverityWarning,
		build: func(t *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			t.Helper()
			a := newApp()
			a.html("", "/", plainDoc("home"))
			pub := writeTree(t, map[string]string{
				"_redirects": "/docs /docs/start 302\n/legacy / 301\n",
				"_headers":   "/*\n  X-Frame-Options: SAMEORIGIN\n",
			})
			return a, static.ExportOptions{}, site(static.Public(pub), static.Redirect("/docs", "/docs/intro", http.StatusFound))
		}},
	{name: "S013_nonce_reuse", code: static.CodeNonceReuse, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", func(r *http.Request) string {
				return doc(r, "", `<div data-nonce="`+secure.Nonce(r.Context())+`"></div>`)
			})
			return a, static.ExportOptions{}, site()
		}},
	{name: "S014_plain_headers", code: static.CodeHeaderLost, sev: ax.SeverityInfo,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			return a, static.ExportOptions{Target: static.Plain()}, site()
		}},
	{name: "S015_content_type", code: static.CodeContentType, sev: ax.SeverityWarning,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			a.text("/feed.xml", "text/plain; charset=utf-8", "<rss/>")
			router.GetJSON(a.r, "status", "/api/status", func(*router.Ctx, *pubIn) (map[string]bool, error) {
				return map[string]bool{"ok": true}, nil
			})
			return a, static.ExportOptions{}, site()
		}},
	{name: "S016_not_public", code: static.CodeNotPublic, sev: ax.SeverityError, fails: true,
		build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			a := newApp()
			a.html("", "/", plainDoc(`<a href="/account">Account</a><a href="/admin/users">Admin</a>`))
			router.GetHTML(a.r, "account", "/account", func(*router.Ctx, *privIn) (router.Renderer, error) {
				return htmlPage("private"), nil
			})
			a.html("", "/admin/users", plainDoc("admin"))
			router.GetHTML(a.r, "billing", "/billing", func(*router.Ctx, *privIn) (router.Renderer, error) {
				return htmlPage("private"), nil
			})
			return a, static.ExportOptions{}, site(static.Exclude("/admin/*"), static.Page("/billing"))
		}},
}

func umamiApp() *testApp {
	a := newApp()
	a.html("", "/", func(r *http.Request) string {
		return doc(r, `<script nonce="`+secure.Nonce(r.Context())+`" defer src="https://cloud.umami.is/script.js" data-website-id="x"></script>`, "home")
	})
	return a
}

type goldenDiag struct {
	Code     string      `json:"code"`
	Severity ax.Severity `json:"severity"`
	Path     string      `json:"path,omitempty"`
	Route    string      `json:"route,omitempty"`
	File     string      `json:"file,omitempty"`
	Message  string      `json:"message"`
	Hint     string      `json:"hint,omitempty"`
}

func TestDiagnosticsGolden(t *testing.T) {
	covered := map[string]bool{}
	for _, tc := range diagCases {
		t.Run(tc.name, func(t *testing.T) {
			a, o, opts := tc.build(t)
			res := statictest.ExportWith(t, a, o, opts...)
			var got []goldenDiag
			for _, d := range res.Diagnostics(tc.code) {
				got = append(got, goldenDiag{d.Code, d.Severity, d.Path, d.Route, d.File, d.Message, d.Hint})
			}
			if len(got) == 0 {
				t.Fatalf("no %s diagnostic; got %+v", tc.code, res.Report.Diagnostics)
			}
			if !slices.ContainsFunc(got, func(d goldenDiag) bool { return d.Severity == tc.sev }) {
				t.Errorf("no %s diagnostic with severity %s", tc.code, tc.sev)
			}
			if (res.Err != nil) != tc.fails {
				t.Errorf("export error = %v, want failure %v", res.Err, tc.fails)
			}
			if tc.fails && res.HasFile("index.html") {
				t.Error("a failed export wrote files")
			}
			covered[tc.code] = true
			checkGolden(t, filepath.Join("testdata", "golden", tc.name+".json"), got)
		})
	}
	for i := 1; i <= 16; i++ {
		if code := fmt.Sprintf("S%03d", i); !covered[code] {
			t.Errorf("no golden case for %s", code)
		}
	}
}

func checkGolden(t *testing.T, file string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if *update {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal(b, want) {
		t.Errorf("%s differs:\n--- got\n%s\n--- want\n%s", file, b, want)
	}
}

func TestAllowTurnsErrorIntoNonFailing(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc(`<button onclick="go()">Go</button>`))
	res := statictest.ExportWith(t, a, static.ExportOptions{Allow: []string{"S007"}}, site()...).OK()
	d := res.Diagnostics(static.CodeInlineHandler)
	if len(d) != 1 || !d[0].Allowed || d[0].Failing() {
		t.Fatalf("diagnostics = %+v", d)
	}
}

func TestDescribeSourceReachesDiagnostics(t *testing.T) {
	a := newApp()
	a.html("", "/", func(r *http.Request) string {
		static.Describe(r.Context(), static.Source("content/home.md:12"))
		return doc(r, "", `<a href="/gone">x</a>`)
	})
	res := statictest.Export(t, a, site()...)
	d := res.Diagnostics(static.CodeBrokenLink)
	if len(d) != 1 || d[0].File != "content/home.md" || d[0].Line != 12 {
		t.Fatalf("diagnostics = %+v", d)
	}
}

func TestHelpersAreNoOpsOutsideExport(t *testing.T) {
	ctx := context.Background()
	static.Describe(ctx, static.NoIndex())
	if static.Exporting(ctx) || static.BasePath(ctx) != "" || static.Drafts(ctx) {
		t.Fatal("helpers report an export outside one")
	}
	var seen struct{ exporting, drafts bool }
	a := newApp()
	a.html("", "/", func(r *http.Request) string {
		seen.exporting, seen.drafts = static.Exporting(r.Context()), static.Drafts(r.Context())
		return doc(r, "", "home")
	})
	statictest.ExportWith(t, a, static.ExportOptions{Drafts: true}, site()...).OK()
	if !seen.exporting || !seen.drafts {
		t.Fatalf("in export: %+v", seen)
	}
}

func TestErrorPrefixIsStable(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc(`<a href="/missing">x</a>`))
	res := statictest.Export(t, a, site()...)
	if res.Err == nil || !strings.HasPrefix(res.Err.Error(), "static: export has errors") {
		t.Fatalf("err = %v", res.Err)
	}
}
