package cloudflare

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

type fakeAPI struct {
	mu        sync.Mutex
	known     map[string]bool
	manifest  map[string]manifestEntry
	uploads   map[string]string
	uploadCT  map[string]string
	metadata  map[string]any
	sessions  int
	calls     []string
	authSeen  []string
	failPath  string
	failCode  int
	noSubdom  bool
	hangOnPut chan struct{}
}

func newFake() *fakeAPI {
	return &fakeAPI{known: map[string]bool{}, uploads: map[string]string{}, uploadCT: map[string]string{}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.authSeen = append(f.authSeen, r.Header.Get("Authorization"))
	if f.failPath != "" && strings.HasSuffix(r.URL.Path, f.failPath) {
		writeJSON(w, f.failCode, map[string]any{"success": false, "errors": []map[string]any{{"code": 10000, "message": "Authentication error"}}})
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/assets-upload-session"):
		f.sessions++
		var body struct {
			Manifest map[string]manifestEntry `json:"manifest"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.manifest = body.Manifest
		var missing []string
		seen := map[string]bool{}
		for _, e := range body.Manifest {
			if !f.known[e.Hash] && !seen[e.Hash] {
				missing = append(missing, e.Hash)
				seen[e.Hash] = true
			}
		}
		if len(missing) == 0 {
			writeJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"jwt": "completion-jwt", "buckets": [][]string{}}})
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"jwt": "upload-jwt", "buckets": [][]string{missing}}})
	case strings.HasSuffix(r.URL.Path, "/workers/assets/upload"):
		if r.URL.Query().Get("base64") != "true" {
			writeJSON(w, 400, map[string]any{"success": false, "errors": []map[string]any{{"message": "base64 required"}}})
			return
		}
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			dec, _ := base64.StdEncoding.DecodeString(string(b))
			f.uploads[p.FormName()] = string(dec)
			f.uploadCT[p.FormName()] = p.Header.Get("Content-Type")
			f.known[p.FormName()] = true
		}
		writeJSON(w, 201, map[string]any{"success": true, "result": map[string]any{"jwt": "completion-jwt"}})
	case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/workers/scripts/"):
		if f.hangOnPut != nil {
			f.mu.Unlock()
			<-f.hangOnPut
			f.mu.Lock()
		}
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		p, err := mr.NextPart()
		if err != nil || p.FormName() != "metadata" {
			writeJSON(w, 400, map[string]any{"success": false, "errors": []map[string]any{{"message": "no metadata"}}})
			return
		}
		_ = json.NewDecoder(p).Decode(&f.metadata)
		writeJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"id": "smoke", "deployment_id": "dep-123"}})
	case strings.HasSuffix(r.URL.Path, "/subdomain") && r.Method == http.MethodPost:
		if f.noSubdom {
			writeJSON(w, 403, map[string]any{"success": false, "errors": []map[string]any{{"message": "forbidden"}}})
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"enabled": true}})
	case strings.HasSuffix(r.URL.Path, "/workers/subdomain"):
		writeJSON(w, 200, map[string]any{"success": true, "result": map[string]any{"subdomain": "acme"}})
	default:
		http.NotFound(w, r)
	}
}

func site() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte("<h1>home</h1>")},
		"about/index.html": {Data: []byte("<h1>about</h1>")},
		"404.html":         {Data: []byte("<h1>nope</h1>")},
		"app.css":          {Data: []byte("body{}")},
		"_headers":         {Data: []byte("/*\n  X-Test: 1\n")},
		"_redirects":       {Data: []byte("/home / 301\n")},
	}
}

func opts(srv *httptest.Server) Options {
	return Options{AccountID: "acct", Script: "smoke", APIToken: "tok", BaseURL: srv.URL}
}

func TestDeployUploadsAllOnFirstRun(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()

	res, err := DeployFS(context.Background(), site(), opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 4 || res.FilesSkipped != 0 {
		t.Fatalf("uploaded=%d skipped=%d, want 4/0", res.FilesUploaded, res.FilesSkipped)
	}
	if res.ID != "dep-123" || res.URL != "https://smoke.acme.workers.dev" {
		t.Fatalf("result = %+v", res)
	}
	for _, a := range f.authSeen {
		if a != "Bearer tok" && a != "Bearer upload-jwt" && a != "Bearer completion-jwt" {
			t.Fatalf("unexpected Authorization %q", a)
		}
	}
	if f.authSeen[0] != "Bearer tok" {
		t.Fatalf("session auth = %q", f.authSeen[0])
	}
	if f.authSeen[1] != "Bearer upload-jwt" {
		t.Fatalf("upload auth = %q", f.authSeen[1])
	}
}

func TestManifestHashing(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := DeployFS(context.Background(), site(), opts(srv)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/index.html", "/about/index.html", "/404.html", "/app.css"} {
		e, ok := f.manifest[p]
		if !ok {
			t.Fatalf("manifest lacks %s: %v", p, f.manifest)
		}
		if len(e.Hash) != 32 {
			t.Fatalf("%s hash %q is not 32 hex chars", p, e.Hash)
		}
	}
	if _, ok := f.manifest["/_headers"]; ok {
		t.Fatal("_headers must not be in the manifest")
	}
	if f.manifest["/app.css"].Size != 6 {
		t.Fatalf("size = %d", f.manifest["/app.css"].Size)
	}
	want := fileHash([]byte("body{}"), ".css")
	if f.manifest["/app.css"].Hash != want {
		t.Fatalf("hash = %s want %s", f.manifest["/app.css"].Hash, want)
	}
	if fileHash([]byte("a"), ".css") == fileHash([]byte("a"), ".js") {
		t.Fatal("hash must depend on the extension")
	}
	if got := f.uploads[want]; got != "body{}" {
		t.Fatalf("uploaded body = %q", got)
	}
	if ct := f.uploadCT[want]; !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("content type = %q", ct)
	}
}

func TestHostFilesGoToAssetsConfig(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := DeployFS(context.Background(), site(), opts(srv)); err != nil {
		t.Fatal(err)
	}
	assets := f.metadata["assets"].(map[string]any)
	if assets["jwt"] != "completion-jwt" {
		t.Fatalf("jwt = %v", assets["jwt"])
	}
	cfg := assets["config"].(map[string]any)
	if cfg["_redirects"] != "/home / 301\n" || !strings.Contains(cfg["_headers"].(string), "X-Test: 1") {
		t.Fatalf("config = %v", cfg)
	}
	if cfg["html_handling"] != "auto-trailing-slash" || cfg["not_found_handling"] != "404-page" {
		t.Fatalf("config = %v", cfg)
	}
	if f.metadata["compatibility_date"] == "" {
		t.Fatal("compatibility_date missing")
	}
}

func TestCustomHandling(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	o := opts(srv)
	o.HTMLHandling = "drop-trailing-slash"
	o.NotFoundHandling = "single-page-application"
	o.CompatibilityDate = "2026-01-01"
	if _, err := DeployFS(context.Background(), site(), o); err != nil {
		t.Fatal(err)
	}
	cfg := f.metadata["assets"].(map[string]any)["config"].(map[string]any)
	if cfg["html_handling"] != "drop-trailing-slash" || cfg["not_found_handling"] != "single-page-application" || f.metadata["compatibility_date"] != "2026-01-01" {
		t.Fatalf("metadata = %v", f.metadata)
	}
}

func TestIncrementalUploadSkipsKnownHashes(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := DeployFS(context.Background(), site(), opts(srv)); err != nil {
		t.Fatal(err)
	}
	f.uploads = map[string]string{}
	f.calls = nil

	next := site()
	next["about/index.html"] = &fstest.MapFile{Data: []byte("<h1>about v2</h1>")}
	res, err := DeployFS(context.Background(), next, opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 1 || res.FilesSkipped != 3 {
		t.Fatalf("uploaded=%d skipped=%d, want 1/3", res.FilesUploaded, res.FilesSkipped)
	}
	if len(f.uploads) != 1 {
		t.Fatalf("uploads = %v", f.uploads)
	}
}

func TestNothingToUploadUsesSessionToken(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := DeployFS(context.Background(), site(), opts(srv)); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	res, err := DeployFS(context.Background(), site(), opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 0 || res.FilesSkipped != 4 {
		t.Fatalf("result = %+v", res)
	}
	for _, c := range f.calls {
		if strings.Contains(c, "/workers/assets/upload") {
			t.Fatalf("unexpected upload call: %v", f.calls)
		}
	}
	if f.metadata["assets"].(map[string]any)["jwt"] != "completion-jwt" {
		t.Fatalf("metadata = %v", f.metadata)
	}
}

func TestDuplicateContentUploadedOnce(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	fsys := fstest.MapFS{
		"a/index.html": {Data: []byte("same")},
		"b/index.html": {Data: []byte("same")},
	}
	res, err := DeployFS(context.Background(), fsys, opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 2 || res.FilesSkipped != 0 || len(f.uploads) != 1 {
		t.Fatalf("res=%+v uploads=%d", res, len(f.uploads))
	}
}

func TestEnvDefaults(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "env-acct")
	t.Setenv("CLOUDFLARE_API_TOKEN", "env-tok")
	if _, err := DeployFS(context.Background(), site(), Options{Script: "smoke", BaseURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	if f.authSeen[0] != "Bearer env-tok" || !strings.Contains(f.calls[0], "/accounts/env-acct/") {
		t.Fatalf("auth=%q call=%q", f.authSeen[0], f.calls[0])
	}
}

func TestMissingConfig(t *testing.T) {
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "")
	t.Setenv("CLOUDFLARE_API_TOKEN", "")
	cases := map[string]Options{
		"account": {Script: "s", APIToken: "t"},
		"token":   {Script: "s", AccountID: "a"},
		"script":  {AccountID: "a", APIToken: "t"},
	}
	for name, o := range cases {
		if _, err := DeployFS(context.Background(), site(), o); err == nil || !strings.Contains(strings.ToLower(err.Error()), name) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestEmptyDirectory(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := DeployFS(context.Background(), fstest.MapFS{}, opts(srv)); err == nil {
		t.Fatal("expected an error for an empty site")
	}
	if len(f.calls) != 0 {
		t.Fatalf("made calls: %v", f.calls)
	}
}

func TestDeployFromDirectory(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	dir := t.TempDir()
	if err := writeTree(dir, map[string]string{"index.html": "hi", "docs/a.html": "a"}); err != nil {
		t.Fatal(err)
	}
	res, err := Deploy(context.Background(), dir, opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesUploaded != 2 {
		t.Fatalf("res = %+v", res)
	}
	if _, ok := f.manifest["/docs/a.html"]; !ok {
		t.Fatalf("manifest = %v", f.manifest)
	}
}

func TestHTTPErrors(t *testing.T) {
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/assets-upload-session", 401},
		{"/workers/assets/upload", 500},
		{"/workers/scripts/smoke", 403},
	} {
		f := newFake()
		f.failPath, f.failCode = tc.path, tc.code
		srv := httptest.NewServer(f)
		_, err := DeployFS(context.Background(), site(), opts(srv))
		srv.Close()
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != tc.code {
			t.Fatalf("%s: err = %v", tc.path, err)
		}
		if !strings.Contains(ae.Error(), "Authentication error") {
			t.Fatalf("message lost: %v", ae)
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
	if !errors.As(err, &ae) || ae.Status != 502 || !strings.Contains(ae.Message, "bad gateway") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnsuccessfulEnvelopeOn200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"success": false, "errors": []map[string]any{{"code": 7003, "message": "no route"}}})
	}))
	defer srv.Close()
	_, err := DeployFS(context.Background(), site(), opts(srv))
	if err == nil || !strings.Contains(err.Error(), "no route") {
		t.Fatalf("err = %v", err)
	}
}

func TestSubdomainFailureIsNotFatal(t *testing.T) {
	f := newFake()
	f.noSubdom = true
	srv := httptest.NewServer(f)
	defer srv.Close()
	res, err := DeployFS(context.Background(), site(), opts(srv))
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "" || res.ID != "dep-123" {
		t.Fatalf("res = %+v", res)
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
		t.Fatalf("calls after cancel: %v", f.calls)
	}
}

func TestContextCancelledMidDeploy(t *testing.T) {
	f := newFake()
	f.hangOnPut = make(chan struct{})
	srv := httptest.NewServer(f)
	defer srv.Close()
	defer close(f.hangOnPut)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := DeployFS(ctx, site(), opts(srv))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
