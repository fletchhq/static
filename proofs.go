package static

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/router"
	"golang.org/x/net/websocket"
)

// prove runs the export-time contract proofs: real requests through the
// app's handler, as the browser would send them to the backend, before
// anything is written.
func (e *exporter) prove(ctx context.Context) {
	s := e.split
	for _, g := range s.cfg.dynamic {
		if !e.globHasRoute(g) {
			e.diags.add(diagSpec{code: CodeNotPublic, severity: ax.SeverityError, path: g,
				message: "static.Dynamic(" + quote(g) + ") matches no backend route",
				hint:    "Fix the glob, or add the route to the backend"})
		}
	}
	for _, l := range e.backendLinks {
		if e.anyRoute(l.target) == nil {
			e.diags.add(diagSpec{code: CodeNotPublic, severity: ax.SeverityError, path: l.from, meta: e.metaOf(l.from),
				message: l.from + " links to " + l.target + ", which is declared Dynamic but no backend route matches",
				hint:    "Fix the link, or add the route to the backend"})
		}
	}
	e.proveShells(ctx)
	e.proveForms(ctx)
}

func (e *exporter) reportRewrites() {
	if e.rewritten > 0 {
		e.splitError(CodeRewritten, ax.SeverityInfo,
			fmt.Sprintf("rewrote %s to the backend %s", count(e.rewritten, "link and form URL"), e.split.backendOrigin()),
			"Dynamic paths and form posts leave the static site; add static.Proxy() to keep them same-origin")
	}
}

func (e *exporter) globHasRoute(g string) bool {
	for _, r := range e.allRoutes {
		p := r.info.Path
		if strings.HasPrefix(p, "/_fletch/") {
			continue
		}
		if pre, ok := strings.CutSuffix(g, "/*"); ok {
			if p == pre || strings.HasPrefix(p, pre+"/") || (r.info.Kind == "mount" && strings.HasPrefix(pre+"/", p)) {
				return true
			}
			continue
		}
		if globMatch(g, p) || r.pat.match(g) || (r.info.Kind == "mount" && strings.HasPrefix(g, p)) {
			return true
		}
	}
	return false
}

func (e *exporter) anyRoute(p string) *route {
	for _, r := range e.allRoutes {
		if r.info.Path == p || r.pat.match(p) || (r.info.Kind == "mount" && strings.HasPrefix(p, r.info.Path)) {
			return r
		}
	}
	return nil
}

func (e *exporter) hasRoute(method, p string) bool {
	for _, r := range e.allRoutes {
		if r.info.Method == method && r.info.Path == p {
			return true
		}
	}
	return false
}

func frontendHint(origin string) string {
	return "Add fletch.WithStaticFrontend(fletch.StaticFrontend{Origins: []string{" + strconv.Quote(origin) + "}}) to the backend's fletch.New"
}

func (e *exporter) proofErr(code, p, msg, hint string) {
	e.diags.add(diagSpec{code: code, severity: ax.SeverityError, path: p, message: msg, hint: hint})
}

func (e *exporter) proveShells(ctx context.Context) {
	s := e.split
	var mounted []shellRef
	seen := map[string]bool{}
	for _, sh := range e.shells {
		if seen[sh.path] {
			continue
		}
		seen[sh.path] = true
		if !e.hasRoute(http.MethodGet, LivePrefix+sh.path) {
			e.diags.add(diagSpec{code: CodeLiveEndpoint, severity: ax.SeverityError, route: sh.route.label(), path: sh.page.url,
				message: "backend has no " + LivePrefix + sh.path + " for the Live shell on " + sh.page.url,
				hint:    frontendHint(s.origin)})
			continue
		}
		mounted = append(mounted, sh)
	}
	if len(mounted) == 0 {
		return
	}
	proto, _ := strconv.Atoi(mounted[0].root.proto)
	transports := e.proveContract(ctx, mounted, proto)
	for _, sh := range mounted {
		ep := LivePrefix + sh.path
		if transports["sse"] {
			e.proveSSE(ctx, sh, ep, proto)
		}
		e.provePreflight(ctx, ep)
		if transports["ws"] {
			e.proveWS(ctx, ep, proto)
		}
	}
}

// contract is the part of a backend's /_fletch/contract the proofs and
// verify-backend read.
type contract struct {
	Proto       int    `json:"proto"`
	Build       string `json:"build"`
	Fletch      string `json:"fletch"`
	Credentials bool   `json:"credentials"`
	Live        []struct {
		Name string `json:"name"`
		Path string `json:"path"`
		FP   string `json:"fp"`
	} `json:"live"`
	Transports []string `json:"transports"`
}

func (c *contract) fp(p string) (string, bool) {
	for _, l := range c.Live {
		if l.Path == p {
			return l.FP, true
		}
	}
	return "", false
}

func (e *exporter) proveContract(ctx context.Context, shells []shellRef, proto int) map[string]bool {
	s := e.split
	all := map[string]bool{"sse": true, "ws": true}
	h := http.Header{"Origin": {s.origin}}
	res := e.backendRequest(ctx, http.MethodGet, ContractPath, h, nil, false)
	if res.status == http.StatusNotFound || res.status == http.StatusMethodNotAllowed {
		e.proofErr(CodeLiveEndpoint, ContractPath, "backend has no "+ContractPath, frontendHint(s.origin))
		return all
	}
	if res.err != nil || res.status != http.StatusOK {
		e.proofErr(CodeLiveEndpoint, ContractPath, fmt.Sprintf("GET %s answered %d: %s", ContractPath, res.status, errOr(res)), frontendHint(s.origin))
		return all
	}
	if got := res.header.Get("Access-Control-Allow-Origin"); got != s.origin {
		e.proofErr(CodeLiveEndpoint, ContractPath, "GET "+ContractPath+" from "+s.origin+" answered Access-Control-Allow-Origin "+strconv.Quote(got),
			"Add "+s.origin+" to fletch.StaticFrontend.Origins (or $FLETCH_STATIC_ORIGINS)")
	}
	var c contract
	if err := json.Unmarshal(res.body, &c); err != nil {
		e.proofErr(CodeLiveEndpoint, ContractPath, "GET "+ContractPath+" is not a contract: "+err.Error(), frontendHint(s.origin))
		return all
	}
	if c.Proto != proto {
		e.proofErr(CodeProtocol, ContractPath, fmt.Sprintf("backend speaks Live protocol %d, the exported shells protocol %d", c.Proto, proto),
			"Export the site and build the backend from the same Fletch version")
	}
	for _, sh := range shells {
		fp, ok := c.fp(sh.path)
		switch {
		case !ok:
			e.proofErr(CodeLiveEndpoint, sh.page.url, "backend contract lists no Live page "+sh.path, frontendHint(s.origin))
		case fp != sh.root.fp:
			e.proofErr(CodeLiveEndpoint, sh.page.url, "backend contract fingerprints "+sh.path+" as "+fp+", the exported shell as "+sh.root.fp,
				"The export and the contract ran in one process, so this is a bug; report it")
		}
	}
	ts := map[string]bool{}
	for _, t := range c.Transports {
		ts[t] = true
	}
	return ts
}

func errOr(r response) string {
	if r.err != nil {
		return r.err.Error()
	}
	return snippet(r.body)
}

func (e *exporter) proveSSE(ctx context.Context, sh shellRef, ep string, proto int) {
	s := e.split
	h := http.Header{"Origin": {s.origin}, "Content-Type": {"application/json"}, "Accept": {"text/event-stream"}}
	res := e.backendRequest(ctx, http.MethodPost, ep, h, probeJoin(proto, s.origin+e.canonicalURL(sh.page.url)), false)
	f, ferr := readSSEFrame(bytes.NewReader(res.body))
	switch {
	case res.err == nil && res.status == http.StatusOK && ferr == nil && f.T == "probe":
		return
	case res.status == http.StatusConflict || f.protocolErr():
		e.proofErr(CodeProtocol, ep, "backend refused the shell's Live protocol "+strconv.Itoa(proto)+": "+f.D["msg"],
			"Export the site and build the backend from the same Fletch version")
	case res.status == http.StatusForbidden:
		probe := e.backendRequest(ctx, http.MethodPost, ep, h, probeJoin(proto, s.origin), true)
		if probe.header.Get(router.ProbeHeader) == "reached" {
			e.proofErr(CodeLiveEndpoint, ep, "the Live handler of "+ep+" refused Origin "+s.origin,
				"Add "+s.origin+" to fletch.StaticFrontend.Origins (or $FLETCH_STATIC_ORIGINS)")
			return
		}
		e.proofErr(CodeLiveEndpoint, ep, fmt.Sprintf("middleware on %s refused a POST from %s (%d: %s)", ep, s.origin, probe.status, snippet(probe.body)),
			"Use fletch.CSRF, which accepts StaticFrontend origins on Live endpoints, or let the middleware pass them")
	default:
		e.proofErr(CodeLiveEndpoint, ep, fmt.Sprintf("Live probe of %s over SSE answered %d: %s", ep, res.status, errOr(res)),
			frontendHint(s.origin))
	}
}

func (e *exporter) provePreflight(ctx context.Context, ep string) {
	s := e.split
	if s.liveProxied() {
		return
	}
	h := http.Header{"Origin": {s.origin}, "Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"content-type"}}
	res := e.backendRequest(ctx, http.MethodOptions, ep, h, nil, false)
	if msg := preflightProblem(res.status, res.header, s.origin, s.credentials); msg != "" {
		hint := "Add " + s.origin + " to fletch.StaticFrontend.Origins (or $FLETCH_STATIC_ORIGINS)"
		if strings.Contains(msg, "Credentials") {
			hint = "Set fletch.StaticFrontend.Credentials to true on the backend"
		}
		e.proofErr(CodeCORS, ep, "CORS preflight of "+ep+" from "+s.origin+" "+msg, hint)
	}
}

// preflightProblem describes what is wrong with a preflight answer, or
// returns "".
func preflightProblem(status int, h http.Header, origin string, creds bool) string {
	switch {
	case status != http.StatusOK && status != http.StatusNoContent:
		return fmt.Sprintf("answered %d", status)
	case h.Get("Access-Control-Allow-Origin") != origin:
		return "answered Access-Control-Allow-Origin " + strconv.Quote(h.Get("Access-Control-Allow-Origin"))
	case creds && h.Get("Access-Control-Allow-Credentials") != "true":
		return "has no Access-Control-Allow-Credentials: true, which static.Credentials() needs"
	}
	return ""
}

func (e *exporter) proveWS(ctx context.Context, ep string, proto int) {
	s := e.split
	f, err := e.inProcessWS(ctx, ep, proto)
	switch {
	case err == nil && f.T == "probe":
	case err == nil && f.protocolErr():
		e.proofErr(CodeProtocol, ep, "backend refused the shell's Live protocol "+strconv.Itoa(proto)+" over WebSocket: "+f.D["msg"],
			"Export the site and build the backend from the same Fletch version")
	default:
		msg := fmt.Sprintf("answered %q", f.T)
		if err != nil {
			msg = "failed: " + err.Error()
		}
		e.proofErr(CodeLiveEndpoint, ep, "Live probe of "+ep+" over WebSocket from "+s.origin+" "+msg,
			"Add "+s.origin+" to fletch.StaticFrontend.Origins, and let the endpoint's middleware pass WebSocket upgrades")
	}
}

// inProcessWS dials the app's handler over an in-memory listener.
func (e *exporter) inProcessWS(ctx context.Context, ep string, proto int) (probeFrame, error) {
	s := e.split
	ln := newPipeListener()
	srv := &http.Server{Handler: e.withBackendTLS(e.handler), ReadHeaderTimeout: e.timeout}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	conn, err := ln.dial()
	if err != nil {
		return probeFrame{}, err
	}
	cfg, err := websocket.NewConfig("ws://"+s.backend.Host+ep, s.origin)
	if err != nil {
		conn.Close()
		return probeFrame{}, err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(e.timeout))
	defer conn.Close()
	ws, err := websocket.NewClient(cfg, conn)
	if err != nil {
		return probeFrame{}, err
	}
	// Closing the pipe, not the WebSocket: a close handshake on an
	// unbuffered pipe waits for a read neither side makes.
	return wsProbe(ws, proto, s.origin+"/", e.timeout)
}

func (e *exporter) withBackendTLS(h http.Handler) http.Handler {
	if e.split.backend.Scheme != "https" {
		return h
	}
	host := e.split.backend.Hostname()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.TLS = &tls.ConnectionState{HandshakeComplete: true, ServerName: host}
		h.ServeHTTP(w, r)
	})
}

func (e *exporter) proveForms(ctx context.Context) {
	s := e.split
	done := map[string]bool{}
	slices.SortStableFunc(e.forms, func(a, b formRef) int { return strings.Compare(a.path, b.path) })
	for _, f := range e.forms {
		if done[f.path] {
			continue
		}
		done[f.path] = true
		if e.backendRoute(http.MethodPost, f.path) == nil {
			e.diags.add(diagSpec{code: CodeCSRF, severity: ax.SeverityError, path: f.page,
				message: "form on " + f.page + " posts to " + f.path + ", which no backend route answers",
				hint:    "Post to a route the backend serves"})
			continue
		}
		h := http.Header{"Origin": {s.origin}, "Content-Type": {"application/x-www-form-urlencoded"}}
		res := e.backendRequest(ctx, http.MethodPost, f.path, h, nil, true)
		if res.header.Get(router.ProbeHeader) == "reached" {
			continue
		}
		e.diags.add(diagSpec{code: CodeCSRF, severity: ax.SeverityError, path: f.page,
			message: fmt.Sprintf("the backend refuses a POST to %s from %s without a CSRF token (%d: %s)", f.path, s.origin, res.status, errOr(res)),
			hint:    "Add " + quote(f.path) + " to fletch.StaticFrontend.Forms on the backend, or make it a Live form"})
	}
}

// backendRequest sends one request through the app's handler as the
// backend would receive it from the site. probe marks a router probe: the
// route's middleware runs and its handler does not.
func (e *exporter) backendRequest(ctx context.Context, method, p string, h http.Header, body []byte, probe bool) response {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	s := e.split
	if probe {
		ctx = router.WithExport(ctx, router.ExportInfo{SiteOrigin: s.origin, LiveBase: s.liveBase, Credentials: s.credentials, Probe: true})
	}
	req := httptest.NewRequest(method, s.backendOrigin()+p, bytes.NewReader(body)).WithContext(ctx)
	req.Host = s.backend.Host
	req.RemoteAddr = "127.0.0.1:0"
	for k, v := range h {
		req.Header[k] = v
	}
	rec := newRecorder()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		e.withBackendTLS(e.handler).ServeHTTP(rec, req)
	}()
	var res response
	finished := true
	select {
	case pv := <-done:
		if pv != nil {
			res.err = fmt.Errorf("handler panicked: %v", pv)
		}
	case <-ctx.Done():
		res.err = fmt.Errorf("%s %s did not finish within %s", method, p, e.timeout)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			finished = false
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.done = true
	res.status = cmpInt(rec.status, http.StatusOK)
	res.header = http.Header{}
	if finished {
		res.header = rec.header.Clone()
	}
	res.body = bytes.Clone(rec.body.Bytes())
	return res
}

func cmpInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}
