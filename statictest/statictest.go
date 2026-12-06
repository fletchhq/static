// Package statictest exports an app inside a test and asserts on the result:
// files, headers and redirects as the host's preview serves them, and
// diagnostics.
package statictest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fletchhq/static"
)

// Result is one export made by Export.
type Result struct {
	t testing.TB
	// Dir is the output directory, inside t.TempDir().
	Dir string
	// Report is the export's report.
	Report *static.Report
	// Err is the export error: nil, or one wrapping static.ErrExport when
	// error diagnostics were found (nothing is written then).
	Err error

	target  string
	preview http.Handler
}

// Export exports app with opts into a temporary directory. A configuration
// error fails the test at once; error diagnostics are left in Err and
// Report for the test to assert on.
func Export(t testing.TB, app static.App, opts ...static.Option) *Result {
	t.Helper()
	return ExportWith(t, app, static.ExportOptions{}, opts...)
}

// ExportWith is Export with explicit ExportOptions. An empty Out becomes a
// directory inside t.TempDir().
func ExportWith(t testing.TB, app static.App, o static.ExportOptions, opts ...static.Option) *Result {
	t.Helper()
	if o.Out == "" {
		o.Out = filepath.Join(t.TempDir(), "dist")
	}
	rep, err := static.New(app, opts...).Export(context.Background(), o)
	if rep == nil {
		t.Fatalf("statictest: export: %v", err)
	}
	if err != nil && !errors.Is(err, static.ErrExport) {
		t.Fatalf("statictest: export: %v", err)
	}
	target := "cloudflare"
	if o.Target != nil {
		target = o.Target.Name()
	}
	return &Result{t: t, Dir: o.Out, Report: rep, Err: err, target: target}
}

// OK fails the test when the export failed, listing the failing diagnostics.
func (r *Result) OK() *Result {
	r.t.Helper()
	if r.Err != nil {
		var lines []string
		for _, d := range r.Report.Diagnostics {
			if d.Failing() {
				lines = append(lines, d.Code+" "+d.Path+": "+d.Message)
			}
		}
		r.t.Fatalf("statictest: export failed: %v\n%s", r.Err, strings.Join(lines, "\n"))
	}
	return r
}

// File returns the contents of an output file, failing the test if it is
// missing.
func (r *Result) File(path string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(path)))
	if err != nil {
		r.t.Fatalf("statictest: %v", err)
	}
	return string(b)
}

// HasFile reports whether the export wrote path.
func (r *Result) HasFile(path string) bool {
	_, err := os.Stat(filepath.Join(r.Dir, filepath.FromSlash(path)))
	return err == nil
}

// Diagnostics returns the diagnostics with code, or all of them for "".
func (r *Result) Diagnostics(code string) []static.Diagnostic {
	var out []static.Diagnostic
	for _, d := range r.Report.Diagnostics {
		if code == "" || d.Code == code {
			out = append(out, d)
		}
	}
	return out
}

// HasDiagnostic reports whether a diagnostic with code was found on path
// ("" for any path).
func (r *Result) HasDiagnostic(code, path string) bool {
	return slices.ContainsFunc(r.Diagnostics(code), func(d static.Diagnostic) bool {
		return path == "" || d.Path == path
	})
}

// Get requests path from the target's preview of the export, so redirects,
// headers, clean URLs and the 404 page behave as on the host.
func (r *Result) Get(path string) *http.Response {
	r.t.Helper()
	if r.preview == nil {
		if r.Err != nil {
			r.t.Fatalf("statictest: export failed, nothing to preview: %v", r.Err)
		}
		h, err := static.Preview(os.DirFS(r.Dir), static.PreviewOptions{Target: r.target, Base: r.Report.Base, Slash: slashOf(r.Report)})
		if err != nil {
			r.t.Fatalf("statictest: preview: %v", err)
		}
		r.preview = h
	}
	rec := httptest.NewRecorder()
	r.preview.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Result()
}

// Header returns header name of path as the preview serves it.
func (r *Result) Header(path, name string) string {
	r.t.Helper()
	return r.Get(path).Header.Get(name)
}

// Redirect returns where the preview sends path, and the status; ok is false
// when it does not redirect.
func (r *Result) Redirect(path string) (location string, status int, ok bool) {
	r.t.Helper()
	res := r.Get(path)
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return "", res.StatusCode, false
	}
	return res.Header.Get("Location"), res.StatusCode, true
}

func slashOf(rep *static.Report) static.SlashPolicy {
	for _, p := range rep.Pages {
		if p.URL != "/" && strings.HasSuffix(p.URL, "/") {
			return static.Always
		}
	}
	return static.Never
}
