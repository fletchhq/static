package static

import (
	"cmp"
	"errors"
	"slices"
	"sync"

	"github.com/fletchhq/fletch/ax"
)

// Diagnostic codes. Each is documented in docs/static.md.
const (
	CodeLive             = "S001" // a Live route or data-f-live markup
	CodeCSRF             = "S002" // a same-origin POST form with a CSRF field
	CodeSetCookie        = "S003" // Set-Cookie on a response
	CodeStatus           = "S004" // an unexpected status or a bad 404 probe
	CodeBrokenLink       = "S005" // a broken link or a missing #fragment
	CodeNondeterministic = "S006" // two renders differ (--verify)
	CodeInlineHandler    = "S007" // on*= or style= under a hash CSP
	CodeScriptOrigin     = "S008" // a cross-origin script origin was allowlisted
	CodePrivateCache     = "S009" // private/no-store or Vary: Cookie
	CodeBaseLiteral      = "S010" // a root-relative URL in inline JS with Base set
	CodePathCollision    = "S011" // two URLs on one output file
	CodeHostLimit        = "S012" // a host limit or a host-file merge conflict
	CodeNonceReuse       = "S013" // the nonce appears outside nonce attributes
	CodeHeaderLost       = "S014" // the target cannot express a header
	CodeContentType      = "S015" // Content-Type and file extension disagree
	CodeNotPublic        = "S016" // an exported or linked page needs auth or is excluded

	// Split deploy (static.Backend): export-time proofs.
	CodeSplitConfig   = "S017" // a split-deploy option names nothing or is malformed
	CodeLiveEndpoint  = "S018" // the backend does not serve a shell's Live endpoint or contract for the site
	CodeCORS          = "S019" // the Live endpoint's CORS preflight does not allow the site
	CodeRewritten     = "S020" // links and forms were rewritten to the backend (info)
	CodeCrossSite     = "S021" // Credentials with a backend on another site
	CodeTargetSplit   = "S022" // the target cannot proxy or rewrite as asked
	CodeShellAuth     = "S023" // a Live shell's Mount needs a user or redirects
	CodeSplitCSP      = "S024" // CSP sources the backend needs (added, or missing under CSPStrict)
	CodeBackendURL    = "S025" // the backend URL is unusable
	CodeSplitConflict = "S026" // a path is both Dynamic and exported or rewritten
	CodeShellLeak     = "S027" // a shell carries a session id or CSRF token

	// Split deploy: network verification (verify-backend).
	CodeProtocol    = "S031" // the backend speaks another Live protocol
	CodeBuildSkew   = "S032" // the backend runs another build (warning; error with --require-build-match)
	CodeTemplate    = "S033" // the backend serves another template than the shell was built from
	CodeLiveProbe   = "S034" // the Live probe failed over WebSocket (and SSE)
	CodeProxyRules  = "S035" // the site does not proxy to the backend
	CodeUnreachable = "S036" // the backend is down or not ready
)

// ErrExport is wrapped by the error Export returns when an error diagnostic
// not named in ExportOptions.Allow was found. The Report lists them.
var ErrExport = errors.New("static: export has errors")

// Diagnostic is an ax.Diagnostic with the route and URL path it is about.
type Diagnostic struct {
	ax.Diagnostic
	// Route is the route name and pattern, such as "docs.show /docs/{slug...}".
	Route string `json:"route,omitempty"`
	// Path is the URL path the problem was found on.
	Path string `json:"path,omitempty"`
	// Allowed marks an error that --allow turned into a non-failing one.
	Allowed bool `json:"allowed,omitempty"`
}

// Failing reports whether d fails an export.
func (d Diagnostic) Failing() bool {
	return d.Severity == ax.SeverityError && !d.Allowed
}

type diagnostics struct {
	mu   sync.Mutex
	list []Diagnostic
	seen map[string]bool
}

type diagSpec struct {
	code     string
	severity ax.Severity
	route    string
	path     string
	message  string
	hint     string
	meta     pageMeta
}

func (ds *diagnostics) add(s diagSpec) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	key := s.code + "\x00" + s.path + "\x00" + s.message
	if ds.seen == nil {
		ds.seen = map[string]bool{}
	}
	if ds.seen[key] {
		return
	}
	ds.seen[key] = true
	ds.list = append(ds.list, Diagnostic{
		Diagnostic: ax.Diagnostic{
			Code:     s.code,
			Severity: s.severity,
			File:     s.meta.source,
			Line:     s.meta.line,
			Message:  s.message,
			Hint:     s.hint,
			Doc:      "static/" + s.code,
		},
		Route: s.route,
		Path:  s.path,
	})
}

func (ds *diagnostics) appendAll(list []Diagnostic) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	ds.list = append(ds.list, list...)
}

func (ds *diagnostics) sorted(allow []string) []Diagnostic {
	ds.mu.Lock()
	out := slices.Clone(ds.list)
	ds.mu.Unlock()
	for i := range out {
		if out[i].Severity == ax.SeverityError && slices.Contains(allow, out[i].Code) {
			out[i].Allowed = true
		}
	}
	slices.SortStableFunc(out, func(a, b Diagnostic) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Message, b.Message))
	})
	return out
}
