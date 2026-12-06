package static

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Report describes one export: what was written, the rules, the CSP
// strategy, every diagnostic, and timings. --json prints it.
type Report struct {
	Target      string         `json:"target"`
	URL         string         `json:"url"`
	Base        string         `json:"base,omitempty"`
	Out         string         `json:"out"`
	DryRun      bool           `json:"dry_run,omitempty"`
	Pages       []PageReport   `json:"pages"`
	Files       []FileReport   `json:"files"`
	Redirects   []RedirectRule `json:"redirects"`
	Headers     []HeaderRule   `json:"headers"`
	CSP         string         `json:"csp"`
	Rewrites    []RedirectRule `json:"rewrites,omitempty"`
	Split       *Manifest      `json:"split,omitempty"`
	Diagnostics []Diagnostic   `json:"diagnostics"`
	Notes       []string       `json:"notes,omitempty"`
	Timings     Timings        `json:"timings"`
}

// PageReport is one exported HTML page.
type PageReport struct {
	URL    string `json:"url"`
	File   string `json:"file"`
	Route  string `json:"route,omitempty"`
	Source string `json:"source"`
}

// FileReport is one written file.
type FileReport struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Timings are in milliseconds.
type Timings struct {
	PlanMS   float64 `json:"plan_ms"`
	RenderMS float64 `json:"render_ms"`
	WriteMS  float64 `json:"write_ms"`
	TotalMS  float64 `json:"total_ms"`
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// Failed reports whether an error diagnostic fails the export.
func (r *Report) Failed() bool { return r.errorCount() > 0 }

func (r *Report) errorCount() int {
	n := 0
	for _, d := range r.Diagnostics {
		if d.Failing() {
			n++
		}
	}
	return n
}

func (e *exporter) report(b *Built, out string, tm timings) *Report {
	r := &Report{
		Target: e.target.Name(), URL: b.URL, Base: b.Base, Out: out, DryRun: e.opts.DryRun,
		Pages: []PageReport{}, Files: []FileReport{}, Redirects: b.Redirects, Headers: b.Headers,
		CSP: e.csp, Diagnostics: e.diags.sorted(e.opts.Allow), Notes: e.notes,
		Timings:  Timings{PlanMS: ms(tm.plan), RenderMS: ms(tm.render)},
		Rewrites: b.Rewrites, Split: b.Split,
	}
	if r.Redirects == nil {
		r.Redirects = []RedirectRule{}
	}
	if r.Headers == nil {
		r.Headers = []HeaderRule{}
	}
	if r.Diagnostics == nil {
		r.Diagnostics = []Diagnostic{}
	}
	sources := make(map[string]string, len(e.pages))
	for _, pg := range e.pages {
		sources[pg.file] = pg.source
	}
	for _, f := range b.Files {
		sum := sha256.Sum256(f.Data)
		r.Files = append(r.Files, FileReport{Path: f.Path, Kind: f.Kind, Bytes: len(f.Data), SHA256: hex.EncodeToString(sum[:])})
		if f.Kind == "page" {
			r.Pages = append(r.Pages, PageReport{URL: f.URL, File: f.Path, Route: f.Route, Source: sources[f.Path]})
		}
	}
	return r
}
