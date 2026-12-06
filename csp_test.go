package static

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

var testSite = &url.URL{Scheme: "https", Host: "example.com"}

func cspHeader(pol string) http.Header {
	h := http.Header{}
	h.Set(headerCSP, pol)
	return h
}

// The vector is the CSP spec / MDN example: <script>alert('Hello, world.');</script>
// is allowed by 'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='.
func TestCSPHashMatchesBrowserVector(t *testing.T) {
	const want = "'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='"
	if got := cspHash([]byte("alert('Hello, world.');")); got != want {
		t.Fatalf("cspHash = %s, want %s", got, want)
	}
	body := []byte(`<html><head><script nonce="N1">alert('Hello, world.');</script></head></html>`)
	out, issues := rewriteCSP(body, cspHeader("script-src 'self' 'nonce-N1'"), testSite, false)
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}
	if out.policy != "script-src 'self' "+want {
		t.Fatalf("policy = %q", out.policy)
	}
	if string(out.body) != `<html><head><script>alert('Hello, world.');</script></head></html>` {
		t.Fatalf("body = %s", out.body)
	}
}

func TestRewriteCSP(t *testing.T) {
	const n = "abc123"
	empty := cspHash(nil)
	tests := []struct {
		name       string
		policy     string
		body       string
		wantPolicy string
		wantBody   string
		wantCodes  []string
	}{
		{
			name:       "script and style hashes, sorted and deduped, attributes otherwise untouched",
			policy:     "default-src 'self'; script-src 'self' 'nonce-" + n + "'; style-src 'self' 'nonce-" + n + "'",
			body:       `<script nonce="abc123" data-x='1'>b()</script><script nonce=abc123>a()</script><script nonce="abc123">a()</script><STYLE nonce="abc123">p{}</STYLE>`,
			wantPolicy: "default-src 'self'; script-src 'self' " + sortedHashes("a()", "b()") + "; style-src 'self' " + cspHash([]byte("p{}")),
			wantBody:   `<script data-x='1'>b()</script><script>a()</script><script>a()</script><STYLE>p{}</STYLE>`,
		},
		{
			name:       "strict-dynamic is kept and an empty script hashes the empty string",
			policy:     "script-src 'nonce-" + n + "' 'strict-dynamic'",
			body:       `<script nonce="abc123"></script>`,
			wantPolicy: "script-src " + empty + " 'strict-dynamic'",
			wantBody:   `<script></script>`,
		},
		{
			name:       "default-src carries both families when no specific directive exists",
			policy:     "default-src 'self' 'nonce-" + n + "'",
			body:       `<script nonce="abc123">x</script><style nonce="abc123">y</style>`,
			wantPolicy: "default-src 'self' " + sortedHashes("x", "y"),
			wantBody:   `<script>x</script><style>y</style>`,
		},
		{
			name:       "-elem variants get the hashes too",
			policy:     "script-src 'self' 'nonce-" + n + "'; script-src-elem 'self' 'nonce-" + n + "'",
			body:       `<script nonce="abc123">x</script>`,
			wantPolicy: "script-src 'self' " + cspHash([]byte("x")) + "; script-src-elem 'self' " + cspHash([]byte("x")),
			wantBody:   `<script>x</script>`,
		},
		{
			name:       "data blocks lose the nonce but are not hashed",
			policy:     "script-src 'self' 'nonce-" + n + "'",
			body:       `<script type="application/ld+json" nonce="abc123">{"a":1}</script>`,
			wantPolicy: "script-src 'self'",
			wantBody:   `<script type="application/ld+json">{"a":1}</script>`,
		},
		{
			name:       "a directive left with no sources becomes 'none'",
			policy:     "script-src 'nonce-" + n + "'",
			body:       `<p>no scripts</p>`,
			wantPolicy: "script-src 'none'",
			wantBody:   `<p>no scripts</p>`,
		},
		{
			name:       "same-origin external script is covered by 'self'",
			policy:     "script-src 'nonce-" + n + "'",
			body:       `<script nonce="abc123" src="/app.js"></script>`,
			wantPolicy: "script-src 'self'",
			wantBody:   `<script src="/app.js"></script>`,
		},
		{
			name:       "cross-origin external script origin is allowlisted with S008",
			policy:     "script-src 'self' 'nonce-" + n + "'; connect-src 'self'",
			body:       `<script nonce="abc123" defer src="https://cloud.umami.is/script.js"></script>`,
			wantPolicy: "script-src 'self' https://cloud.umami.is; connect-src 'self'",
			wantBody:   `<script defer src="https://cloud.umami.is/script.js"></script>`,
			wantCodes:  []string{CodeScriptOrigin},
		},
		{
			name:       "an origin already in the policy needs no diagnostic",
			policy:     "script-src 'self' https://cloud.umami.is 'nonce-" + n + "'",
			body:       `<script nonce="abc123" src="https://cloud.umami.is/script.js"></script>`,
			wantPolicy: "script-src 'self' https://cloud.umami.is",
			wantBody:   `<script src="https://cloud.umami.is/script.js"></script>`,
		},
		{
			name:       "inline handlers and style attributes are S007; the nonce in text is S013",
			policy:     "script-src 'nonce-" + n + "'; style-src 'nonce-" + n + "'",
			body:       `<a onclick="x()" style="color:red">abc123</a>`,
			wantPolicy: "script-src 'none'; style-src 'none'",
			wantBody:   `<a onclick="x()" style="color:red">abc123</a>`,
			wantCodes:  []string{CodeInlineHandler, CodeInlineHandler, CodeNonceReuse},
		},
		{
			name:       "a different nonce value is not stripped",
			policy:     "script-src 'nonce-" + n + "'",
			body:       `<script nonce="other">x</script>`,
			wantPolicy: "script-src 'none'",
			wantBody:   `<script nonce="other">x</script>`,
		},
		{
			name:       "no nonce in the policy leaves everything alone",
			policy:     "script-src 'self'",
			body:       `<script nonce="abc123">x</script>`,
			wantPolicy: "script-src 'self'",
			wantBody:   `<script nonce="abc123">x</script>`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, issues := rewriteCSP([]byte(tc.body), cspHeader(tc.policy), testSite, false)
			if out.policy != tc.wantPolicy {
				t.Errorf("policy\n got %s\nwant %s", out.policy, tc.wantPolicy)
			}
			if string(out.body) != tc.wantBody {
				t.Errorf("body\n got %s\nwant %s", out.body, tc.wantBody)
			}
			var codes []string
			for _, is := range issues {
				codes = append(codes, is.code)
			}
			if strings.Join(codes, ",") != strings.Join(tc.wantCodes, ",") {
				t.Errorf("codes = %v, want %v", codes, tc.wantCodes)
			}
		})
	}
}

func sortedHashes(texts ...string) string {
	var hs []string
	for _, s := range texts {
		hs = append(hs, cspHash([]byte(s)))
	}
	for i := range hs {
		for j := i + 1; j < len(hs); j++ {
			if hs[j] < hs[i] {
				hs[i], hs[j] = hs[j], hs[i]
			}
		}
	}
	return strings.Join(hs, " ")
}

func TestRewriteCSPStrictMakesOriginAnError(t *testing.T) {
	_, issues := rewriteCSP([]byte(`<script nonce="Zk3qN7xY2wPq" src="https://cdn.example.net/x.js"></script>`),
		cspHeader("script-src 'nonce-Zk3qN7xY2wPq'"), testSite, true)
	if len(issues) != 1 || issues[0].code != CodeScriptOrigin || issues[0].severity != "error" {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestRewriteCSPReportOnly(t *testing.T) {
	h := http.Header{}
	h.Set(headerCSPReportOnly, "script-src 'nonce-Zk3qN7xY2wPq'")
	out, _ := rewriteCSP([]byte(`<script nonce="Zk3qN7xY2wPq">x</script>`), h, testSite, false)
	if out.headerName != headerCSPReportOnly || out.policy != "script-src "+cspHash([]byte("x")) {
		t.Fatalf("out = %+v", out)
	}
}

func TestInsertMetaCSP(t *testing.T) {
	tests := []struct{ in, want string }{
		{`<!doctype html><html><head><title>x</title></head></html>`,
			`<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="script-src &#39;self&#39;"><title>x</title></head></html>`},
		{`<!doctype html><p>no head</p>`,
			`<!doctype html><meta http-equiv="Content-Security-Policy" content="script-src &#39;self&#39;"><p>no head</p>`},
	}
	for _, tc := range tests {
		if got := string(insertMetaCSP([]byte(tc.in), "script-src 'self'")); got != tc.want {
			t.Errorf("got  %s\nwant %s", got, tc.want)
		}
	}
	meta, header := splitForMeta("default-src 'self'; frame-ancestors 'none'; report-uri /r; script-src 'self'")
	if meta != "default-src 'self'; script-src 'self'" || header != "frame-ancestors 'none'; report-uri /r" {
		t.Fatalf("split = %q | %q", meta, header)
	}
}

func TestUnionPolicy(t *testing.T) {
	got := unionPolicy("script-src 'self' 'sha256-a'; style-src 'none'", "script-src 'self' 'sha256-b'; style-src 'sha256-c'")
	if got != "script-src 'self' 'sha256-a' 'sha256-b'; style-src 'sha256-c'" {
		t.Fatalf("union = %q", got)
	}
}
