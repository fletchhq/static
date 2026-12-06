package static

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fletchhq/fletch/ax"
	"golang.org/x/net/websocket"
)

// ErrVerify is wrapped by the error VerifyBackend returns when an error
// diagnostic was found.
var ErrVerify = errors.New("static: backend verification failed")

// VerifyOptions configure VerifyBackend.
type VerifyOptions struct {
	// Manifest is the export's _fletch/static.json. Required.
	Manifest *Manifest
	// Site and Backend override the manifest's origins.
	Site, Backend string
	// RequireBuildMatch makes a backend on another build an error (S032).
	RequireBuildMatch bool
	// SiteCheck also checks the deployed site: that it proxies to the
	// backend (S035, proxy topologies) and serves this export's manifest
	// (S033). Run it after the static deploy.
	SiteCheck bool
	// Timeout bounds each request and the Live probe. Default 10s.
	Timeout time.Duration
	// Client sends the HTTP requests. Default: a client with Timeout that
	// does not follow redirects.
	Client *http.Client
}

// VerifyReport is the outcome of VerifyBackend.
type VerifyReport struct {
	Site        string       `json:"site"`
	Backend     string       `json:"backend"`
	Topology    string       `json:"topology"`
	Build       string       `json:"build,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// Failed reports whether an error diagnostic was found.
func (r *VerifyReport) Failed() bool {
	for _, d := range r.Diagnostics {
		if d.Failing() {
			return true
		}
	}
	return false
}

// LoadManifest reads _fletch/static.json from an export directory, for any
// target layout.
func LoadManifest(dir string) (*Manifest, error) {
	for _, root := range []string{".", vercelStaticDir} {
		m, err := ReadManifest(os.DirFS(filepath.Join(dir, filepath.FromSlash(root))))
		if err == nil {
			return m, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("static: %s has no %s; export with static.Backend first", dir, ManifestFile)
}

type verifier struct {
	o       VerifyOptions
	m       *Manifest
	site    string
	backend string
	client  *http.Client
	diags   diagnostics
}

// VerifyBackend checks over the network that a deployed backend serves
// what the export expects: it is ready (S036), its contract allows the
// site with the same protocol (S018, S031), build (S032) and templates
// (S033), CORS preflights pass (S019), and a Live probe joins over
// WebSocket or SSE (S034). The error wraps ErrVerify when it failed.
func VerifyBackend(ctx context.Context, o VerifyOptions) (*VerifyReport, error) {
	if o.Manifest == nil {
		return nil, errors.New("static: VerifyBackend needs the export's Manifest")
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	v := &verifier{o: o, m: o.Manifest, client: o.Client}
	v.site = strings.TrimRight(cmpOr(o.Site, v.m.Site), "/")
	v.backend = strings.TrimRight(cmpOr(o.Backend, v.m.Backend), "/")
	for _, u := range []string{v.site, v.backend} {
		if p, err := url.Parse(u); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
			return nil, fmt.Errorf("static: verify: %q is not an absolute http(s) URL", u)
		}
	}
	if v.client == nil {
		v.client = &http.Client{Timeout: o.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	rep := &VerifyReport{Site: v.site, Backend: v.backend, Topology: v.m.Topology}
	if c := v.run(ctx); c != nil {
		rep.Build = c.Build
	}
	rep.Diagnostics = v.diags.sorted(nil)
	if rep.Diagnostics == nil {
		rep.Diagnostics = []Diagnostic{}
	}
	if rep.Failed() {
		return rep, ErrVerify
	}
	return rep, nil
}

func (v *verifier) add(code string, sev ax.Severity, p, msg, hint string) {
	v.diags.add(diagSpec{code: code, severity: sev, path: p, message: msg, hint: hint})
}

func (v *verifier) get(ctx context.Context, u string, h http.Header) (*http.Response, []byte, error) {
	return v.do(ctx, http.MethodGet, u, h, nil)
}

func (v *verifier) do(ctx context.Context, method, u string, h http.Header, body []byte) (*http.Response, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, v.o.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	for k, vals := range h {
		req.Header[k] = vals
	}
	res, err := v.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res, b, err
}

func (v *verifier) run(ctx context.Context) *contract {
	res, _, err := v.get(ctx, v.backend+"/readyz", nil)
	switch {
	case err != nil:
		v.add(CodeUnreachable, ax.SeverityError, "/readyz", "backend "+v.backend+" is unreachable: "+shortErr(err),
			"Deploy or start the backend, then verify again")
		return nil
	case res.StatusCode != http.StatusOK:
		v.add(CodeUnreachable, ax.SeverityError, "/readyz", fmt.Sprintf("backend %s is not ready: GET /readyz answered %d", v.backend, res.StatusCode),
			"Wait for the deploy to finish, or check the backend's readiness checks")
		return nil
	}
	c := v.checkContract(ctx)
	if c == nil {
		return nil
	}
	if len(v.m.Live) > 0 {
		v.checkLive(ctx, c)
	}
	if v.o.SiteCheck {
		v.checkSite(ctx, c)
	}
	return c
}

func (v *verifier) checkContract(ctx context.Context) *contract {
	res, body, err := v.get(ctx, v.backend+ContractPath, http.Header{"Origin": {v.site}})
	switch {
	case err != nil:
		v.add(CodeUnreachable, ax.SeverityError, ContractPath, "GET "+v.backend+ContractPath+": "+shortErr(err), "")
		return nil
	case res.StatusCode == http.StatusNotFound:
		v.add(CodeLiveEndpoint, ax.SeverityError, ContractPath, "backend "+v.backend+" has no "+ContractPath, frontendHint(v.site))
		return nil
	case res.StatusCode != http.StatusOK:
		v.add(CodeLiveEndpoint, ax.SeverityError, ContractPath, fmt.Sprintf("GET %s answered %d: %s", ContractPath, res.StatusCode, snippet(body)), frontendHint(v.site))
		return nil
	}
	var c contract
	if err := json.Unmarshal(body, &c); err != nil {
		v.add(CodeLiveEndpoint, ax.SeverityError, ContractPath, "GET "+ContractPath+" is not a contract: "+err.Error(), frontendHint(v.site))
		return nil
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != v.site {
		v.add(CodeLiveEndpoint, ax.SeverityError, ContractPath,
			"backend does not allow the site: GET "+ContractPath+" from "+v.site+" answered Access-Control-Allow-Origin "+strconv.Quote(got),
			"Add "+v.site+" to fletch.StaticFrontend.Origins (or $FLETCH_STATIC_ORIGINS) and redeploy the backend")
	}
	if v.m.Proto != 0 && c.Proto != v.m.Proto {
		v.add(CodeProtocol, ax.SeverityError, ContractPath, fmt.Sprintf("backend speaks Live protocol %d, the static site's shells protocol %d", c.Proto, v.m.Proto),
			"Deploy the backend and the static site from the same Fletch version")
	}
	switch {
	case v.m.Build == "" || v.m.Build == "unknown" || c.Build == "unknown" || c.Build == "":
		v.add(CodeBuildSkew, ax.SeverityInfo, ContractPath, "build ids unknown (static "+strconv.Quote(v.m.Build)+", backend "+strconv.Quote(c.Build)+"); build check skipped",
			"Set FLETCH_BUILD_ID to the same value for the export and the backend")
	case c.Build != v.m.Build:
		sev := ax.SeverityWarning
		if v.o.RequireBuildMatch {
			sev = ax.SeverityError
		}
		v.add(CodeBuildSkew, sev, ContractPath, "backend runs build "+c.Build+", the static site was exported from build "+v.m.Build,
			"Deploy the backend and the static site from the same commit")
	}
	for _, l := range v.m.Live {
		fp, ok := c.fp(l.Path)
		name := cmpOr(l.Name, l.Path)
		switch {
		case !ok:
			v.add(CodeTemplate, ax.SeverityError, l.Page, "backend serves no Live page "+l.Path+" for the shell on "+l.Page,
				"Deploy backend and static from the same build")
		case fp != l.FP:
			v.add(CodeTemplate, ax.SeverityError, l.Page, "backend serves a different "+name+" template (fp "+fp+") than the shell on "+l.Page+" was built from (fp "+l.FP+")",
				"Deploy backend and static from the same build")
		}
	}
	if v.m.Credentials && !c.Credentials {
		v.add(CodeCORS, ax.SeverityError, ContractPath, "the site sends credentials, but the backend does not allow them",
			"Set fletch.StaticFrontend.Credentials to true on the backend")
	}
	return &c
}

// endpointURL is where the browser joins l: the shell's absolute endpoint,
// or under a proxied Live the site's path, which before the static deploy
// (no SiteCheck) is checked on the backend directly.
func (v *verifier) endpointURL(l ManifestLive) string {
	if strings.HasPrefix(l.Endpoint, "/") {
		if v.o.SiteCheck {
			return v.site + l.Endpoint
		}
		return v.backend + l.Endpoint
	}
	u, err := url.Parse(l.Endpoint)
	if err != nil {
		return l.Endpoint
	}
	return v.backend + u.EscapedPath()
}

func (v *verifier) checkLive(ctx context.Context, c *contract) {
	ts := map[string]bool{}
	for _, t := range c.Transports {
		ts[t] = true
	}
	if len(ts) == 0 {
		ts = map[string]bool{"ws": true, "sse": true}
	}
	seen := map[string]bool{}
	for _, l := range v.m.Live {
		ep := v.endpointURL(l)
		if seen[ep] {
			continue
		}
		seen[ep] = true
		if v.m.Topology != TopologyProxy {
			v.preflight(ctx, ep, l.Page)
		}
		var wsErr, sseErr error
		var wsF, sseF probeFrame
		if ts["ws"] {
			wsF, wsErr = v.wsProbe(ep)
		}
		if ts["sse"] {
			sseF, sseErr = v.sseProbe(ctx, ep)
		}
		wsOK := ts["ws"] && wsErr == nil && wsF.T == "probe"
		sseOK := ts["sse"] && sseErr == nil && sseF.T == "probe"
		switch {
		case wsF.protocolErr() || sseF.protocolErr():
			v.add(CodeProtocol, ax.SeverityError, l.Page, "backend refused the shell's Live protocol "+strconv.Itoa(v.m.Proto)+" at "+ep,
				"Deploy the backend and the static site from the same Fletch version")
		case wsOK && (sseOK || !ts["sse"]), sseOK && !ts["ws"]:
		case wsOK:
			v.add(CodeLiveProbe, ax.SeverityWarning, l.Page, "Live probe of "+ep+" over SSE failed ("+probeErr(sseF, sseErr)+"); WebSocket works",
				"Let the host pass streaming POST responses if browsers that block WebSockets must work")
		case sseOK:
			v.add(CodeLiveProbe, ax.SeverityWarning, l.Page, "Live probe of "+ep+" over WebSocket failed ("+probeErr(wsF, wsErr)+"); SSE works, so Live falls back to it",
				"Let the host and any proxy in front of the backend pass WebSocket upgrades")
		case errors.Is(sseErr, errForbidden):
			v.add(CodeLiveEndpoint, ax.SeverityError, l.Page, "backend refused a Live join from "+v.site+" at "+ep,
				"Add "+v.site+" to fletch.StaticFrontend.Origins (or $FLETCH_STATIC_ORIGINS) and redeploy the backend")
		default:
			msg := "Live probe of " + ep + " failed"
			if ts["ws"] {
				msg += " over WebSocket (" + probeErr(wsF, wsErr) + ")"
			}
			if ts["sse"] {
				msg += " over SSE (" + probeErr(sseF, sseErr) + ")"
			}
			v.add(CodeLiveProbe, ax.SeverityError, l.Page, msg, "Check that the backend serves "+LivePrefix+"/* and that nothing in front of it blocks the join")
		}
	}
}

var errForbidden = errors.New("403 Forbidden")

func probeErr(f probeFrame, err error) string {
	if err != nil {
		return shortErr(err)
	}
	if f.T == "err" {
		return f.D["code"] + " " + f.D["msg"]
	}
	return "answered " + strconv.Quote(f.T)
}

func shortErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var de *websocket.DialError
	if errors.As(err, &de) {
		err = de.Err
	}
	return err.Error()
}

func (v *verifier) preflight(ctx context.Context, ep, page string) {
	h := http.Header{"Origin": {v.site}, "Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"content-type"}}
	res, _, err := v.do(ctx, http.MethodOptions, ep, h, nil)
	if err != nil {
		v.add(CodeCORS, ax.SeverityError, page, "CORS preflight of "+ep+": "+shortErr(err), "")
		return
	}
	if msg := preflightProblem(res.StatusCode, res.Header, v.site, v.m.Credentials); msg != "" {
		hint := "Add " + v.site + " to fletch.StaticFrontend.Origins (or $FLETCH_STATIC_ORIGINS) and redeploy the backend"
		if strings.Contains(msg, "Credentials") {
			hint = "Set fletch.StaticFrontend.Credentials to true on the backend"
		}
		v.add(CodeCORS, ax.SeverityError, page, "CORS preflight of "+ep+" from "+v.site+" "+msg, hint)
	}
}

func (v *verifier) wsProbe(ep string) (probeFrame, error) {
	u, err := url.Parse(ep)
	if err != nil {
		return probeFrame{}, err
	}
	u.Scheme = wsScheme(u.Scheme)
	cfg, err := websocket.NewConfig(u.String(), v.site)
	if err != nil {
		return probeFrame{}, err
	}
	cfg.Dialer = &net.Dialer{Timeout: v.o.Timeout}
	if u.Scheme == "wss" {
		cfg.TlsConfig = &tls.Config{ServerName: u.Hostname()}
	}
	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		return probeFrame{}, err
	}
	defer ws.Close()
	return wsProbe(ws, v.m.Proto, v.site+"/", v.o.Timeout)
}

func (v *verifier) sseProbe(ctx context.Context, ep string) (probeFrame, error) {
	ctx, cancel := context.WithTimeout(ctx, v.o.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(probeJoin(v.m.Proto, v.site+"/")))
	if err != nil {
		return probeFrame{}, err
	}
	req.Header.Set("Origin", v.site)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := v.client.Do(req)
	if err != nil {
		return probeFrame{}, err
	}
	defer res.Body.Close()
	f, ferr := readSSEFrame(res.Body)
	switch {
	case res.StatusCode == http.StatusForbidden:
		return f, errForbidden
	case res.StatusCode != http.StatusOK && res.StatusCode != http.StatusConflict:
		return f, fmt.Errorf("answered %d", res.StatusCode)
	}
	return f, ferr
}

func (v *verifier) checkSite(ctx context.Context, c *contract) {
	if v.m.Topology != TopologySeparate {
		res, body, err := v.get(ctx, v.site+ContractPath, http.Header{"Origin": {v.site}})
		var sc contract
		switch {
		case err != nil:
			v.add(CodeProxyRules, ax.SeverityError, ContractPath, "GET "+v.site+ContractPath+": "+shortErr(err),
				"Deploy the static site with its generated proxy rules")
		case res.StatusCode != http.StatusOK || json.Unmarshal(body, &sc) != nil:
			v.add(CodeProxyRules, ax.SeverityError, ContractPath, fmt.Sprintf("%s%s answered %d, not the backend's contract; the host's proxy rules are not live", v.site, ContractPath, res.StatusCode),
				"Deploy the static site with its generated proxy rules (fletch-proxy.js, _redirects or Vercel routes)")
		case sc.Proto != c.Proto || sc.Build != c.Build || !sameLive(sc, *c):
			v.add(CodeProxyRules, ax.SeverityError, ContractPath, v.site+ContractPath+" answers another backend's contract (build "+sc.Build+", not "+c.Build+")",
				"Point the proxy rules at "+v.backend+" and export again")
		}
	}
	res, body, err := v.get(ctx, v.site+"/"+ManifestFile, nil)
	var dm Manifest
	switch {
	case err != nil:
		v.add(CodeTemplate, ax.SeverityError, "/"+ManifestFile, "GET "+v.site+"/"+ManifestFile+": "+shortErr(err), "Deploy the static site, then verify with --site-check")
	case res.StatusCode != http.StatusOK || json.Unmarshal(body, &dm) != nil:
		v.add(CodeTemplate, ax.SeverityError, "/"+ManifestFile, fmt.Sprintf("the deployed site has no %s (GET answered %d)", "/"+ManifestFile, res.StatusCode),
			"Deploy this export of the static site, then verify with --site-check")
	case dm.Build != v.m.Build || !slices.EqualFunc(dm.Live, v.m.Live, func(a, b ManifestLive) bool { return a.Path == b.Path && a.FP == b.FP }):
		v.add(CodeTemplate, ax.SeverityError, "/"+ManifestFile, "the deployed static site at "+v.site+" was exported from build "+dm.Build+", not this export's "+v.m.Build,
			"Deploy the static export you verified")
	}
}

func sameLive(a, b contract) bool {
	return slices.EqualFunc(a.Live, b.Live, func(x, y struct {
		Name string `json:"name"`
		Path string `json:"path"`
		FP   string `json:"fp"`
	}) bool {
		return x == y
	})
}
