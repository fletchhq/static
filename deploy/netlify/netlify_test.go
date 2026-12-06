package netlify

import (
	"context"
	"crypto/sha1" //nolint:gosec // test mirrors Netlify's digest
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func sum(s string) string {
	h := sha1.Sum([]byte(s)) //nolint:gosec // test mirrors Netlify's digest
	return hex.EncodeToString(h[:])
}

type fake struct {
	mu        sync.Mutex
	known     map[string]bool
	createReq struct {
		Files map[string]string `json:"files"`
		Draft bool              `json:"draft"`
	}
	createQuery string
	uploads     map[string]string
	uploadCT    map[string]string
	auth        []string
	calls       []string
	states      []string
	failPrefix  string
	failCode    int
}

func newFake() *fake {
	return &fake{known: map[string]bool{}, uploads: map[string]string{}, uploadCT: map[string]string{}}
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.EscapedPath())
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if f.failPrefix != "" && strings.HasPrefix(r.Method+" "+r.URL.Path, f.failPrefix) {
		w.WriteHeader(f.failCode)
		_, _ = io.WriteString(w, `{"code":401,"message":"Access Denied"}`)
		return
	}
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/deploys"):
		_ = json.NewDecoder(r.Body).Decode(&f.createReq)
		f.createQuery = r.URL.RawQuery
		var req []string
		seen := map[string]bool{}
		for _, h := range f.createReq.Files {
			if !f.known[h] && !seen[h] {
				req = append(req, h)
				seen[h] = true
			}
		}
		state := "ready"
		if len(f.states) > 0 {
			state = "uploading"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "dep1", "state": state, "required": req,
			"ssl_url": "https://site.netlify.app", "deploy_ssl_url": "https://dep1--site.netlify.app",
		})
	case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/deploys/dep1/files/"):
		b, _ := io.ReadAll(r.Body)
		p := strings.TrimPrefix(r.URL.Path, "/api/v1/deploys/dep1/files/")
		f.uploads[p] = string(b)
		f.uploadCT[p] = r.Header.Get("Content-Type")
		f.known[sum(string(b))] = true
		_ = json.NewEncoder(w).Encode(map[string]any{})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/deploys/dep1":
		st := f.states[0]
		if len(f.states) > 1 {
			f.states = f.states[1:]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "dep1", "state": st, "error_message": "build exploded",
			"ssl_url": "https://site.netlify.app", "deploy_ssl_url": "https://dep1--site.netlify.app",
		})
	default:
		http.NotFound(w, r)
	}
}

func site() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte("home")},
		"about/index.html": {Data: []byte("about")},
		"a b/c#d.html":     {Data: []byte("odd")},
		"_redirects":       {Data: []byte("/home / 301\n")},
	}
}

func opts(srv *httptest.Server) Options {
	return Options{SiteID: "site-1", AuthToken: "tok", BaseURL: srv.URL, PollInterval: time.Millisecond}
}

func TestDigestManifestAndUploads(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	res, err := DeployFS(context.Background(), site(), opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"index.html":       sum("home"),
		"about/index.html": sum("about"),
		"a b/c#d.html":     sum("odd"),
		"_redirects":       sum("/home / 301\n"),
	}
	if len(f.createReq.Files) != len(want) {
		t.Fatalf("files = %v", f.createReq.Files)
	}
	for k, v := range want {
		if f.createReq.Files[k] != v {
			t.Fatalf("%s digest = %q want %q", k, f.createReq.Files[k], v)
		}
	}
	if res.ID != "dep1" || res.FilesUploaded != 4 || res.FilesSkipped != 0 {
		t.Fatalf("res = %+v", res)
	}
	if f.calls[0] != "POST /api/v1/sites/site-1/deploys" {
		t.Fatalf("first call = %q", f.calls[0])
	}
	for _, a := range f.auth {
		if a != "Bearer tok" {
			t.Fatalf("auth = %q", a)
		}
	}
	for p, ct := range f.uploadCT {
		if ct != "application/octet-stream" {
			t.Fatalf("%s content type = %q", p, ct)
		}
	}
	if f.uploads["about/index.html"] != "about" {
		t.Fatalf("uploads = %v", f.uploads)
	}
	if f.uploads["a b/c#d.html"] != "odd" || !strings.Contains(strings.Join(f.calls, "\n"), "files/a%20b/c%23d.html") {
		t.Fatalf("path not escaped per segment: %v", f.calls)
	}
}

func TestOnlyRequiredFilesUploaded(t *testing.T) {
	f := newFake()
	f.known[sum("home")] = true
	f.known[sum("about")] = true
	srv := httptest.NewServer(f)
	defer srv.Close()
	res, err := DeployFS(context.Background(), site(), opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 2 || res.FilesSkipped != 2 {
		t.Fatalf("res = %+v", res)
	}
	if _, ok := f.uploads["index.html"]; ok {
		t.Fatal("known file was uploaded")
	}
}

func TestRequiredByPathIsHonoured(t *testing.T) {
	var puts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = io.WriteString(w, `{"id":"dep1","state":"ready","required":["/about/index.html"],"ssl_url":"https://s"}`)
			return
		}
		puts = append(puts, r.URL.Path)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	fsys := fstest.MapFS{"index.html": {Data: []byte("x")}, "about/index.html": {Data: []byte("y")}}
	res, err := DeployFS(context.Background(), fsys, opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if len(puts) != 1 || puts[0] != "/api/v1/deploys/dep1/files/about/index.html" || res.FilesUploaded != 1 || res.FilesSkipped != 1 {
		t.Fatalf("puts=%v res=%+v", puts, res)
	}
}

func TestDuplicateContentUploadedForEveryPath(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	fsys := fstest.MapFS{"a.html": {Data: []byte("same")}, "b.html": {Data: []byte("same")}}
	res, err := DeployFS(context.Background(), fsys, opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 2 || len(f.uploads) != 2 {
		t.Fatalf("res=%+v uploads=%v", res, f.uploads)
	}
}

func TestDraftAndProduction(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	o := opts(srv)
	res, err := DeployFS(context.Background(), site(), o)
	if err != nil {
		t.Fatal(err)
	}
	if f.createReq.Draft || res.URL != "https://site.netlify.app" || res.DeployURL != "https://dep1--site.netlify.app" {
		t.Fatalf("production: draft=%v res=%+v", f.createReq.Draft, res)
	}

	o.Draft = true
	o.Title = "release v1 & more"
	res, err = DeployFS(context.Background(), site(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !f.createReq.Draft || res.URL != res.DeployURL || res.URL != "https://dep1--site.netlify.app" {
		t.Fatalf("draft: draft=%v res=%+v", f.createReq.Draft, res)
	}
	if f.createQuery != "title=release+v1+%26+more" {
		t.Fatalf("query = %q", f.createQuery)
	}
}

func TestWaitsForReady(t *testing.T) {
	f := newFake()
	f.states = []string{"uploading", "processing", "ready"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	res, err := DeployFS(context.Background(), site(), opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.URL == "" {
		t.Fatalf("res = %+v", res)
	}
	polls := 0
	for _, c := range f.calls {
		if c == "GET /api/v1/deploys/dep1" {
			polls++
		}
	}
	if polls != 3 {
		t.Fatalf("polls = %d", polls)
	}
}

func TestDeployErrorState(t *testing.T) {
	f := newFake()
	f.states = []string{"error"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	_, err := DeployFS(context.Background(), site(), opts(srv))
	if err == nil || !strings.Contains(err.Error(), "build exploded") {
		t.Fatalf("err = %v", err)
	}
}

func TestEnvDefaults(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("NETLIFY_SITE_ID", "env-site")
	t.Setenv("NETLIFY_AUTH_TOKEN", "env-tok")
	if _, err := DeployFS(context.Background(), site(), Options{BaseURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	if f.auth[0] != "Bearer env-tok" || f.calls[0] != "POST /api/v1/sites/env-site/deploys" {
		t.Fatalf("auth=%q call=%q", f.auth[0], f.calls[0])
	}
}

func TestMissingConfig(t *testing.T) {
	t.Setenv("NETLIFY_SITE_ID", "")
	t.Setenv("NETLIFY_AUTH_TOKEN", "")
	if _, err := DeployFS(context.Background(), site(), Options{AuthToken: "t"}); err == nil || !strings.Contains(err.Error(), "site ID") {
		t.Fatalf("err = %v", err)
	}
	if _, err := DeployFS(context.Background(), site(), Options{SiteID: "s"}); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmptyDirectory(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := DeployFS(context.Background(), fstest.MapFS{}, opts(srv)); err == nil {
		t.Fatal("expected error")
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestDeployFromDirectory(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "a.html"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Deploy(context.Background(), dir, opts(srv)); err != nil {
		t.Fatal(err)
	}
	if f.createReq.Files["docs/a.html"] != sum("a") {
		t.Fatalf("files = %v", f.createReq.Files)
	}
}

func TestHTTPErrors(t *testing.T) {
	for _, tc := range []struct {
		prefix string
		code   int
	}{
		{"POST /api/v1/sites", 401},
		{"PUT /api/v1/deploys", 500},
	} {
		f := newFake()
		f.failPrefix, f.failCode = tc.prefix, tc.code
		srv := httptest.NewServer(f)
		_, err := DeployFS(context.Background(), site(), opts(srv))
		srv.Close()
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != tc.code || ae.Message != "Access Denied" {
			t.Fatalf("%s: err = %v", tc.prefix, err)
		}
	}
}

func TestNonJSONErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer srv.Close()
	_, err := DeployFS(context.Background(), site(), opts(srv))
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 502 || ae.Message != "bad gateway" {
		t.Fatalf("err = %v", err)
	}
}

func TestContextCancelled(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := DeployFS(ctx, site(), opts(srv))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestContextCancelledWhilePolling(t *testing.T) {
	f := newFake()
	f.states = []string{"processing"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := DeployFS(ctx, site(), opts(srv))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
