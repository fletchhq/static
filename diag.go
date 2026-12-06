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

// sorted returns the diagnostics in a stable order with allow applied.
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
