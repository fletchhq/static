package static

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/cli"
)

func (s *Site) verifyCommand() cli.Command {
	return cli.Command{
		Name:    "verify-backend",
		Summary: "Check over the network that the deployed backend serves this split export",
		Usage:   "verify-backend [--dir dist] [--site URL] [--backend URL] [--require-build-match] [--site-check] [--json]",
		BuiltIn: true,
		Flags: func(fs *flag.FlagSet) {
			fs.String("dir", "dist", "the export whose _fletch/static.json to verify against")
			fs.String("site", "", "the static site's origin (default: from _fletch/static.json)")
			fs.String("backend", "", "the backend's origin (default: from _fletch/static.json)")
			fs.Bool("require-build-match", false, "a backend on another build is an error (S032), not a warning")
			fs.Bool("site-check", false, "also check the deployed site: its proxy rules (S035) and its _fletch/static.json (S033)")
			fs.Duration("timeout", 10*time.Second, "longest time for each request and the Live probe")
			fs.Bool("json", false, "print the report as JSON")
		},
		Run: func(ctx context.Context, c *cli.Context) error {
			m, err := LoadManifest(c.String("dir"))
			if err != nil {
				return fmt.Errorf("%w: %v", cli.ErrUsage, err)
			}
			rep, err := VerifyBackend(ctx, VerifyOptions{
				Manifest: m, Site: c.String("site"), Backend: c.String("backend"),
				RequireBuildMatch: c.Bool("require-build-match"), SiteCheck: c.Bool("site-check"), Timeout: c.Duration("timeout"),
			})
			if rep == nil {
				return fmt.Errorf("%w: %v", cli.ErrUsage, err)
			}
			if perr := printVerifyOut(c.Stdout, rep, c.Bool("json")); perr != nil {
				return perr
			}
			if err != nil {
				return cli.Exit(1)
			}
			return nil
		},
	}
}

func printVerifyOut(w io.Writer, rep *VerifyReport, jsonOut bool) error {
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	printVerify(w, rep)
	return nil
}

func printVerify(w io.Writer, rep *VerifyReport) {
	st := cli.StyleFor(w)
	fmt.Fprintf(w, "\n  %s %s %s %s\n", st.Bold(st.Magenta("fletch verify-backend")), st.Dim(rep.Topology), st.Dim(rep.Site+" →"), st.Dim(rep.Backend))
	printDiagnostics(w, rep.Diagnostics)
	if rep.Failed() {
		fmt.Fprintf(w, "  %s the backend does not serve this export\n", st.Red("✗"))
		return
	}
	build := ""
	if rep.Build != "" {
		build = " (build " + rep.Build + ")"
	}
	fmt.Fprintf(w, "  %s backend ready, contract and Live probe pass%s\n", st.Green("✓"), build)
}

func (s *Site) topologyCommand() cli.Command {
	return cli.Command{
		Name:    "topology",
		Summary: "Show the split-deploy topology: backend, origins, Dynamic paths, proxy rules and Live shells",
		Usage:   "topology [--target cloudflare|vercel|netlify|github-pages|plain] [--url URL] [--backend URL] [--json]",
		BuiltIn: true,
		Flags: func(fs *flag.FlagSet) {
			fs.String("target", "cloudflare", "host to resolve for: "+strings.Join(TargetNames, ", "))
			fs.String("url", "", "public site URL (default: static.URL, then APP_URL)")
			fs.String("backend", "", "the backend origin (default: static.Backend, then $FLETCH_BACKEND_URL)")
			fs.Bool("json", false, "print the topology as JSON")
		},
		Run: func(_ context.Context, c *cli.Context) error {
			t, err := TargetByName(c.String("target"))
			if err != nil {
				return fmt.Errorf("%w: %v", cli.ErrUsage, err)
			}
			top, err := s.Topology(ExportOptions{Target: t, URL: c.String("url"), Backend: c.String("backend")})
			if err != nil {
				return err
			}
			if c.Bool("json") {
				enc := json.NewEncoder(c.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(top)
			}
			printTopology(c.Stdout, top)
			return nil
		},
	}
}

func printTopology(w io.Writer, t *Topology) {
	st := cli.StyleFor(w)
	fmt.Fprintf(w, "\n  %s %s %s\n", st.Bold(st.Magenta("fletch static topology")), st.Dim(t.Target), st.Bold(t.Mode))
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(w, "  %-12s %s\n", st.Dim(k), v)
		}
	}
	row("site", t.Site)
	row("backend", t.Backend)
	row("live base", t.LiveBase)
	row("origins", strings.Join(t.Origins, ", "))
	if t.Backend != "" {
		row("credentials", strconv.FormatBool(t.Credentials))
	}
	row("dynamic", strings.Join(t.Dynamic, " "))
	row("proxy", strings.Join(t.Proxy, " "))
	for _, r := range t.Rewrites {
		row("rewrite", r.From+" → "+r.To)
	}
	for _, sh := range t.LiveShells {
		row("live shell", fmt.Sprintf("%s %s → %s (%s)", sh.Route, sh.Path, sh.Endpoint, sh.Mode))
	}
	printDiagnostics(w, t.Diagnostics)
}

func printDiagnostics(w io.Writer, list []Diagnostic) {
	st := cli.StyleFor(w)
	for _, d := range list {
		sev := string(d.Severity)
		switch {
		case d.Allowed:
			sev = st.Yellow("allowed")
		case d.Severity == ax.SeverityError:
			sev = st.Red(sev)
		case d.Severity == ax.SeverityWarning:
			sev = st.Yellow(sev)
		default:
			sev = st.Cyan(sev)
		}
		where := d.Path
		if d.File != "" {
			where = d.File
			if d.Line > 0 {
				where += ":" + strconv.Itoa(d.Line)
			}
		}
		fmt.Fprintf(w, "  %s %s %s %s\n", sev, st.Bold(d.Code), where, d.Message)
		if d.Hint != "" {
			fmt.Fprintf(w, "      %s\n", st.Dim(d.Hint))
		}
	}
}

// previewAuto runs this app as the backend on a free loopback port,
// exports the site against it, verifies it, and serves the export with
// the target's rules: the whole split deploy on one machine.
func (s *Site) previewAuto(ctx context.Context, c *cli.Context, o ExportOptions, port int, crossSite, jsonOut bool) error {
	ln, err := cli.ListenFree("127.0.0.1:" + strconv.Itoa(port))
	if err != nil {
		return err
	}
	sitePort := ln.Addr().(*net.TCPAddr).Port
	site := "http://localhost:" + strconv.Itoa(sitePort)
	backend, stop, err := startBackend(ctx, c.Stderr, site, crossSite)
	if err != nil {
		ln.Close()
		return err
	}
	defer stop()

	o.URL, o.Backend = site, backend
	o.Out = cmpOr(o.Out, ".fletch/static/preview")
	if o.Out == "dist" {
		o.Out = ".fletch/static/preview"
	}
	rep, err := s.export(ctx, o, false)
	if rep == nil {
		ln.Close()
		return err
	}
	if !jsonOut {
		printReport(c.Stdout, rep)
	}
	if err != nil {
		ln.Close()
		if errors.Is(err, ErrExport) {
			return cli.Exit(1)
		}
		return err
	}
	vr, verr := VerifyBackend(ctx, VerifyOptions{Manifest: rep.Split})
	if vr == nil {
		ln.Close()
		return verr
	}
	if perr := printVerifyOut(c.Stdout, vr, jsonOut); perr != nil || verr != nil {
		ln.Close()
		return cli.Exit(1)
	}
	popts := PreviewOptions{Target: o.Target.Name(), Base: rep.Base, Slash: s.cfg.slash, Backend: backend}
	ready := func() {
		if vr, _ := VerifyBackend(ctx, VerifyOptions{Manifest: rep.Split, SiteCheck: true}); vr != nil && !jsonOut {
			printVerify(c.Stdout, vr)
		}
	}
	return servePreviewOn(ctx, c.Stdout, ln, o.Out, popts, jsonOut, ready)
}

// startBackend starts this executable's serve command on a free loopback
// port with the site's origin allowed, and waits until it is ready.
func startBackend(ctx context.Context, stderr io.Writer, site string, crossSite bool) (string, func(), error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	backend := "http://localhost:" + port
	if crossSite {
		backend = "http://127.0.0.1:" + port
	}
	bctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(bctx, exe, "serve")
	cmd.Env = append(os.Environ(), "FLETCH_ADDR=127.0.0.1:"+port, "FLETCH_STATIC_ORIGINS="+site)
	cmd.Stdout, cmd.Stderr = stderr, stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		cancel()
		return "", nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stop := func() {
		cancel()
		<-exited
	}
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if res, err := client.Get("http://127.0.0.1:" + port + "/readyz"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return backend, stop, nil
			}
		}
		select {
		case err := <-exited:
			cancel()
			return "", nil, fmt.Errorf("static: the backend (%s serve) exited before it was ready: %v", exe, err)
		case <-ctx.Done():
			stop()
			return "", nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			stop()
			return "", nil, errors.New("static: the backend was not ready on /readyz within 30s")
		}
	}
}
