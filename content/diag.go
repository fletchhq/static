package content

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/ax"
)

// Diagnostic codes of load errors.
const (
	CodeFrontmatter = "STATIC_FRONTMATTER" // frontmatter syntax, unknown key, type, or validate rule
	CodeMarkdown    = "STATIC_MARKDOWN"    // a body that cannot be read or compiled
	CodeLink        = "STATIC_LINK"        // a relative .md link to a missing entry, or a resolver error
	CodeComponent   = "STATIC_COMPONENT"   // an unknown component or attribute, a failed rule, an unclosed tag
	CodeCollection  = "STATIC_COLLECTION"  // a duplicate slug, or a Check that failed
)

// LoadError lists every problem found while loading a collection.
type LoadError struct {
	Collection  string
	Diagnostics []ax.Diagnostic
}

func (e *LoadError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "content: collection %q has %d error(s):", e.Collection, len(e.Diagnostics))
	for _, d := range e.Diagnostics {
		b.WriteString("\n  ")
		b.WriteString(formatDiag(d))
	}
	return b.String()
}

func formatDiag(d ax.Diagnostic) string {
	loc := d.File
	if d.Line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", d.File, d.Line, max(d.Col, 1))
	}
	return fmt.Sprintf("%s: %s %s", loc, d.Code, d.Message)
}

func diag(code, file string, line, col int, format string, args ...any) ax.Diagnostic {
	return ax.Diagnostic{Code: code, Severity: ax.SeverityError, File: file, Line: line, Col: col, Message: fmt.Sprintf(format, args...)}
}

func sortDiags(ds []ax.Diagnostic) {
	slices.SortStableFunc(ds, func(a, b ax.Diagnostic) int {
		return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
}
