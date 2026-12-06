package static

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const (
	vercelOutputDir    = ".vercel/output"
	vercelStaticDir    = vercelOutputDir + "/static"
	vercelConfigFile   = vercelOutputDir + "/config.json"
	vercelJSONFileName = "vercel.json"
)

// Vercel returns the target for Vercel. It writes the Build Output API v3
// layout, .vercel/output/static and .vercel/output/config.json, which
// `vercel deploy --prebuilt` uploads without framework detection. Set
// ExportOptions.VercelJSON to write plain files and a vercel.json instead,
// for projects that Vercel builds from Git.
func Vercel() Target { return vercelTarget{} }

type vercelTarget struct{ json bool }

func (vercelTarget) Name() string { return "vercel" }

// Limits are Vercel's 2,048 routes per deployment, shared by redirects and
// header rules.
func (vercelTarget) Limits() Limits {
	return Limits{Headers: true, Redirects: true, MaxTotalRules: 2048}
}

func (t vercelTarget) ruleCount(b *Built) int {
	if t.json {
		return len(vercelRedirectsJSON(b)) + len(vercelHeadersJSON(b)) + len(vercelRewritesJSON(b))
	}
	return len(vercelRoutes(b))
}

func (t vercelTarget) Write(_ context.Context, s *Built, out *os.Root) error {
	if t.json {
		if err := writeFiles(out, s.Files); err != nil {
			return err
		}
		for _, name := range sortedKeys(s.HostFiles) {
			if err := out.WriteFile(name, s.HostFiles[name], 0o644); err != nil {
				return err
			}
		}
		return writeJSON(out, vercelJSONFileName, vercelJSON(s))
	}
	static := make([]File, len(s.Files))
	for i, f := range s.Files {
		f.Path = vercelStaticDir + "/" + f.Path
		static[i] = f
	}
	if err := writeFiles(out, static); err != nil {
		return err
	}
	for _, name := range sortedKeys(s.HostFiles) {
		if err := out.WriteFile(vercelStaticDir+"/"+name, s.HostFiles[name], 0o644); err != nil {
			return err
		}
	}
	return writeJSON(out, vercelConfigFile, vercelBuildOutput(s))
}

func writeJSON(out *os.Root, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if dir := path.Dir(name); dir != "." {
		if err := out.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return out.WriteFile(name, append(b, '\n'), 0o644)
}

type vercelRoute struct {
	Handle   string            `json:"handle,omitempty"`
	Src      string            `json:"src,omitempty"`
	Dest     string            `json:"dest,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Status   int               `json:"status,omitempty"`
	Continue bool              `json:"continue,omitempty"`
}

type vercelOverride struct {
	Path string `json:"path"`
}

type vercelOutput struct {
	Version   int                       `json:"version"`
	Routes    []vercelRoute             `json:"routes"`
	Overrides map[string]vercelOverride `json:"overrides,omitempty"`
}

func vercelBuildOutput(b *Built) vercelOutput {
	o := vercelOutput{Version: 3, Routes: vercelRoutes(b)}
	for _, f := range b.Files {
		if f.Kind != "page" || !strings.HasSuffix(f.Path, ".html") || path.Base(f.Path) == "index.html" {
			continue
		}
		if o.Overrides == nil {
			o.Overrides = map[string]vercelOverride{}
		}
		o.Overrides[f.Path] = vercelOverride{Path: strings.TrimSuffix(f.Path, ".html")}
	}
	return o
}

// vercelRoutes lists redirects, slash redirects, header rules, the
// filesystem handler and the 404 route, in the order Vercel runs them.
func vercelRoutes(b *Built) []vercelRoute {
	var routes []vercelRoute
	for _, r := range b.Redirects {
		src, to := vercelRedirectRegexp(withBase(b.Base, r.From), withBase(b.Base, r.To))
		routes = append(routes, vercelRoute{Src: src, Status: r.Status, Headers: map[string]string{"Location": to}})
	}
	if b.Slash == Always {
		for _, f := range b.Files {
			if f.Kind != "page" || f.URL == "/" {
				continue
			}
			u := withBase(b.Base, strings.TrimSuffix(f.URL, "/"))
			routes = append(routes, vercelRoute{Src: "^" + regexp.QuoteMeta(u) + "$", Status: 308, Headers: map[string]string{"Location": u + "/"}})
		}
	}
	for _, r := range b.Headers {
		routes = append(routes, vercelRoute{Src: vercelHeaderRegexp(withBase(b.Base, r.Path)), Headers: joinHeaders(r.Headers), Continue: true})
	}
	routes = append(routes, vercelProxyRoutes(b)...)
	routes = append(routes, vercelRoute{Handle: "filesystem"})
	routes = append(routes, vercelRewriteRoutes(b)...)
	if _, ok := b.File("404.html"); ok {
		routes = append(routes, vercelRoute{Src: "/(.*)", Dest: "/404.html", Status: 404})
	}
	return routes
}

// joinHeaders folds repeated names into one comma-joined value, which is
// all a map of headers can hold.
func joinHeaders(hs []Header) map[string]string {
	m := map[string]string{}
	for _, h := range hs {
		if prev, ok := m[h.Name]; ok {
			m[h.Name] = prev + ", " + h.Value
			continue
		}
		m[h.Name] = h.Value
	}
	return m
}

var placeholder = regexp.MustCompile(`:[A-Za-z]\w*`)

// vercelRedirectRegexp turns a redirect's from and to into a route src
// regexp and a Location with $1-style references.
func vercelRedirectRegexp(from, to string) (src, location string) {
	if pre, ok := strings.CutSuffix(from, "*"); ok {
		return "^" + regexp.QuoteMeta(pre) + "(.*)$", strings.ReplaceAll(strings.TrimSuffix(to, "*")+"$1", ":splat", "$1")
	}
	names := placeholder.FindAllString(from, -1)
	if len(names) == 0 {
		t := strings.TrimSuffix(from, "/")
		if from == "/" || hasExt(t) {
			return "^" + regexp.QuoteMeta(from) + "$", to
		}
		return "^" + regexp.QuoteMeta(t) + "/?$", to
	}
	parts := placeholder.Split(from, -1)
	var re strings.Builder
	re.WriteByte('^')
	for i, p := range parts {
		re.WriteString(regexp.QuoteMeta(p))
		if i < len(names) {
			re.WriteString("([^/]+)")
		}
	}
	re.WriteByte('$')
	for i, n := range names {
		to = strings.ReplaceAll(to, n, "$"+strconv.Itoa(i+1))
	}
	return re.String(), to
}

// vercelHeaderRegexp matches the URLs of a header rule path: * is any run of
// characters and :name is one segment.
func vercelHeaderRegexp(p string) string {
	var re strings.Builder
	re.WriteByte('^')
	for len(p) > 0 {
		switch loc := placeholder.FindStringIndex(p); {
		case strings.HasPrefix(p, "*"):
			re.WriteString(".*")
			p = p[1:]
		case loc != nil && loc[0] == 0:
			re.WriteString("[^/]+")
			p = p[loc[1]:]
		default:
			n := strings.IndexAny(p, "*:")
			if n <= 0 {
				n = len(p)
			}
			re.WriteString(regexp.QuoteMeta(p[:n]))
			p = p[n:]
		}
	}
	re.WriteByte('$')
	return re.String()
}

type vercelJSONRedirect struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	StatusCode  int    `json:"statusCode"`
}

type vercelJSONHeader struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type vercelJSONHeaders struct {
	Source  string             `json:"source"`
	Headers []vercelJSONHeader `json:"headers"`
}

type vercelJSONDoc struct {
	Schema        string               `json:"$schema"`
	CleanURLs     bool                 `json:"cleanUrls"`
	TrailingSlash bool                 `json:"trailingSlash"`
	Redirects     []vercelJSONRedirect `json:"redirects,omitempty"`
	Headers       []vercelJSONHeaders  `json:"headers,omitempty"`
	Rewrites      []vercelJSONRewrite  `json:"rewrites,omitempty"`
}

func vercelJSON(b *Built) vercelJSONDoc {
	return vercelJSONDoc{
		Schema:        "https://openapi.vercel.sh/vercel.json",
		CleanURLs:     true,
		TrailingSlash: b.Slash == Always,
		Redirects:     vercelRedirectsJSON(b),
		Headers:       vercelHeadersJSON(b),
		Rewrites:      vercelRewritesJSON(b),
	}
}

func vercelRedirectsJSON(b *Built) []vercelJSONRedirect {
	var out []vercelJSONRedirect
	for _, r := range b.Redirects {
		from, to := withBase(b.Base, r.From), withBase(b.Base, r.To)
		if pre, ok := strings.CutSuffix(from, "/*"); ok {
			from = pre + "/:path*"
			to = strings.TrimSuffix(to, "*") + ":path*"
			to = strings.ReplaceAll(to, ":splat", ":path*")
		}
		out = append(out, vercelJSONRedirect{Source: from, Destination: to, StatusCode: r.Status})
	}
	return out
}

func vercelHeadersJSON(b *Built) []vercelJSONHeaders {
	var out []vercelJSONHeaders
	for _, r := range b.Headers {
		src := withBase(b.Base, r.Path)
		if pre, ok := strings.CutSuffix(src, "*"); ok {
			src = pre + "(.*)"
		}
		h := vercelJSONHeaders{Source: src}
		m := joinHeaders(r.Headers)
		for _, k := range sortedKeys(m) {
			h.Headers = append(h.Headers, vercelJSONHeader{Key: k, Value: m[k]})
		}
		out = append(out, h)
	}
	return out
}
