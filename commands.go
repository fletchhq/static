package static

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fletchhq/fletch/cli"
)

// LastExportFile is where the export command keeps a copy of its Report,
// outside the output directory, for the dev dashboard and agents.
const LastExportFile = ".fletch/static/last-export.json"

// Commands returns the export, preview, verify-backend and topology
// commands, for app.Command.
func (s *Site) Commands() []cli.Command {
	return []cli.Command{s.exportCommand(), s.previewCommand(), s.verifyCommand(), s.topologyCommand()}
}

func (s *Site) exportCommand() cli.Command {
	return cli.Command{
		Name:    "export",
		Summary: "Render the site to static files for a host",
		Usage:   "export [--out dist] [--target cloudflare|vercel|netlify|github-pages|plain] [--url URL] [--backend URL] [--verify-backend] [--verify] [--json]",
		BuiltIn: true,
		Flags: func(fs *flag.FlagSet) {
			fs.String("out", "dist", "output directory")
			fs.String("target", "cloudflare", "host to export for: "+strings.Join(TargetNames, ", "))
			fs.String("url", "", "public site URL (default: static.URL, then APP_URL)")
			fs.String("base", "", "path prefix the site is served under, such as /repo")
			fs.String("host", "", "also export the routes of this Host group, and send it as the Host")
			fs.Bool("drafts", false, "include drafts (static.Drafts(ctx) is true)")
			fs.Bool("noindex", false, "write Disallow robots.txt and X-Robots-Tag: noindex (preview deploys)")
			fs.Bool("verify", false, "render twice and report differences (S006)")
			fs.String("allow", "", "comma-separated codes whose errors do not fail the export, such as S007,S009")
			fs.Bool("json", false, "print the report as JSON")
			fs.Bool("dry-run", false, "render and check, but write nothing")
			fs.Duration("page-timeout", 30*time.Second, "longest time one page may render")
			fs.Bool("write-config", false, "create the host's config file if it does not exist: wrangler.jsonc (cloudflare) or netlify.toml (netlify)")
			fs.Bool("vercel-json", false, "with --target vercel, write plain files and a vercel.json instead of the Build Output API layout")
			fs.String("cname", "", "with --target github-pages, the custom domain for the CNAME file (default: the --url host, unless a github.io address)")
			fs.Bool("write-workflow", false, "with --target github-pages, create .github/workflows/pages.yml if it does not exist")
			fs.Bool("pagefind", false, "also run the pagefind binary (must be on PATH) over the export")
			fs.Bool("serve", false, "preview the export after writing it")
			fs.Int("port", 4321, "preview port (with --serve)")
			fs.String("backend", "", "split deploy: the backend origin (default: static.Backend, then $FLETCH_BACKEND_URL); with --serve, auto starts this app as the backend")
			fs.Bool("verify-backend", false, "split deploy: check the deployed backend over the network before writing (S031-S036)")
			fs.Bool("require-build-match", false, "with --verify-backend, a backend on another build is an error (S032)")
			fs.Bool("cross-site", false, "with --serve --backend auto, put the backend on another site (127.0.0.1) to reproduce S021")
		},
		Run: s.runExport,
	}
}

func (s *Site) runExport(ctx context.Context, c *cli.Context) error {
	t, err := TargetByName(c.String("target"))
	if err != nil {
		return fmt.Errorf("%w: %v", cli.ErrUsage, err)
	}
	var allow []string
	for a := range strings.SplitSeq(c.String("allow"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			allow = append(allow, strings.ToUpper(a))
		}
	}
	jsonOut := c.Bool("json")
	o := ExportOptions{
		Out: c.String("out"), Target: t, URL: c.String("url"), Base: c.String("base"), Host: c.String("host"),
		Drafts: c.Bool("drafts"), NoIndex: c.Bool("noindex"), Verify: c.Bool("verify"), Allow: allow,
		DryRun: c.Bool("dry-run"), PageTimeout: c.Duration("page-timeout"),
		VercelJSON: c.Bool("vercel-json"), CNAME: c.String("cname"), Pagefind: c.Bool("pagefind"),
		Backend: c.String("backend"), VerifyBackend: c.Bool("verify-backend"), RequireBuildMatch: c.Bool("require-build-match"),
	}
	if o.Backend == "auto" {
		if !c.Bool("serve") || o.DryRun {
			return fmt.Errorf("%w: --backend auto needs --serve", cli.ErrUsage)
		}
		return s.previewAuto(ctx, c, o, c.Int("port"), c.Bool("cross-site"), jsonOut)
	}
	rep, err := s.Export(ctx, o)
	if rep == nil {
		if err != nil && (o.VercelJSON || o.CNAME != "" || o.Pagefind || o.VerifyBackend) {
			return fmt.Errorf("%w: %v", cli.ErrUsage, err)
		}
		return err
	}
	if werr := writeLastExport(rep); werr != nil {
		rep.Notes = append(rep.Notes, "could not write "+LastExportFile+": "+werr.Error())
	}
	if jsonOut {
		enc := json.NewEncoder(c.Stdout)
		enc.SetIndent("", "  ")
		if eerr := enc.Encode(rep); eerr != nil {
			return eerr
		}
	} else {
		printReport(c.Stdout, rep)
	}
	if err != nil {
		if errors.Is(err, ErrExport) {
			return cli.Exit(1)
		}
		return err
	}

	if !o.DryRun {
		if err := s.hostStep(c, t.Name(), o.Out, jsonOut, rep); err != nil {
			return err
		}
	}
	if c.Bool("serve") && !o.DryRun {
		return servePreview(ctx, c.Stdout, o.Out, PreviewOptions{Target: t.Name(), Base: rep.Base, Slash: s.cfg.slash, Backend: o.Backend}, c.Int("port"), jsonOut)
	}
	return nil
}

// hostStep prints or creates the project file a host needs next to the
// export: wrangler.jsonc, netlify.toml or the Pages workflow.
func (s *Site) hostStep(c *cli.Context, target, out string, jsonOut bool, rep *Report) error {
	var proxy []string
	if rep.Split != nil {
		proxy = rep.Split.Proxy
	}
	switch target {
	case "cloudflare":
		return s.wranglerStep(c, out, jsonOut, proxy)
	case "netlify":
		return netlifyStep(c, out, jsonOut)
	case "github-pages":
		return workflowStep(c, out, jsonOut)
	}
	return nil
}

func netlifyStep(c *cli.Context, out string, jsonOut bool) error {
	st := cli.StyleFor(c.Stdout)
	if !c.Bool("write-config") {
		if !jsonOut {
			if _, err := os.Stat("netlify.toml"); err != nil {
				fmt.Fprintf(c.Stdout, "\n  %s\n%s\n", st.Dim("netlify.toml (or run with --write-config):"), NetlifyConfig(out))
			}
		}
		return nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	file, created, err := WriteNetlifyConfig(wd, out)
	return reportCreated(c, st, file, created, err, jsonOut)
}

func workflowStep(c *cli.Context, out string, jsonOut bool) error {
	if !c.Bool("write-workflow") {
		return nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	file, created, err := WritePagesWorkflow(wd, out)
	return reportCreated(c, cli.StyleFor(c.Stdout), file, created, err, jsonOut)
}

func reportCreated(c *cli.Context, st cli.Style, file string, created bool, err error, jsonOut bool) error {
	if err != nil {
		return err
	}
	if !jsonOut {
		if created {
			fmt.Fprintf(c.Stdout, "  %s %s\n", st.Green("created"), file)
		} else {
			fmt.Fprintf(c.Stdout, "  %s %s exists; not overwritten\n", st.Dim("kept"), file)
		}
	}
	return nil
}

func (s *Site) wranglerStep(c *cli.Context, out string, jsonOut bool, proxy []string) error {
	st := cli.StyleFor(c.Stdout)
	if !c.Bool("write-config") {
		if !jsonOut {
			_, err := os.Stat("wrangler.jsonc")
			switch {
			case len(proxy) > 0:
				fmt.Fprintf(c.Stdout, "\n  %s\n%s\n", st.Dim("wrangler.jsonc main and assets for the generated "+WorkerFile+" (or run with --write-config):"), WranglerProxy(out, s.cfg.slash, proxy))
			case err != nil:
				fmt.Fprintf(c.Stdout, "\n  %s\n%s\n", st.Dim("wrangler.jsonc assets block (or run with --write-config):"), WranglerAssets(out, s.cfg.slash))
			}
		}
		return nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	file, created, err := WriteWranglerConfig(wd, workerName(filepath.Base(wd)), time.Now().Format(time.DateOnly), out, s.cfg.slash, proxy...)
	if err != nil {
		return err
	}
	if !jsonOut {
		if created {
			fmt.Fprintf(c.Stdout, "  %s %s\n", st.Green("created"), file)
		} else {
			fmt.Fprintf(c.Stdout, "  %s %s exists; not overwritten\n", st.Dim("kept"), file)
		}
	}
	return nil
}

func workerName(dir string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(dir) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return cmpOr(strings.Trim(b.String(), "-"), "site")
}

func writeLastExport(rep *Report) error {
	if err := os.MkdirAll(filepath.Dir(LastExportFile), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(LastExportFile, append(b, '\n'), 0o644)
}

func printReport(w io.Writer, rep *Report) {
	st := cli.StyleFor(w)
	pages, rules := len(rep.Pages), len(rep.Headers)
	verb := "exported"
	if rep.DryRun {
		verb = "checked"
	}
	fmt.Fprintf(w, "\n  %s %s %s\n", st.Bold(st.Magenta("fletch static")), st.Dim(rep.Target), st.Dim("→ "+rep.Out))
	fmt.Fprintf(w, "  %s %s · %s · %s · %s · CSP %s · %sms\n", verb, count(pages, "page"), count(len(rep.Files), "file"),
		count(len(rep.Redirects), "redirect"), count(rules, "header rule"), rep.CSP, strconv.FormatFloat(rep.Timings.TotalMS, 'f', 0, 64))
	printDiagnostics(w, rep.Diagnostics)
	for _, n := range rep.Notes {
		fmt.Fprintf(w, "  %s %s\n", st.Dim("note"), n)
	}
	if n := rep.errorCount(); n > 0 {
		fmt.Fprintf(w, "  %s %d error(s); %s was not changed\n", st.Red("✗"), n, rep.Out)
	}
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func (s *Site) previewCommand() cli.Command {
	return cli.Command{
		Name:    "preview",
		Summary: "Serve an export with the host's redirect, header and 404 rules",
		Usage:   "preview [--target cloudflare|vercel|netlify|github-pages|plain] [--port 4321] [--base /repo] [--backend URL|auto] [--json] [dir]",
		BuiltIn: true,
		Flags: func(fs *flag.FlagSet) {
			fs.String("target", "cloudflare", "host to emulate: "+strings.Join(TargetNames, ", "))
			fs.Int("port", 4321, "port to listen on (the next free one if taken)")
			fs.String("base", "", "path prefix the site is served under")
			fs.Bool("json", false, "print the address as JSON")
			fs.String("backend", "", "split deploy: the backend the host's proxy rules forward to (default: from _fletch/static.json); auto starts this app as the backend and exports against it")
			fs.Bool("cross-site", false, "with --backend auto, put the backend on another site (127.0.0.1) to reproduce S021")
		},
		Run: func(ctx context.Context, c *cli.Context) error {
			if c.String("backend") == "auto" {
				t, err := TargetByName(c.String("target"))
				if err != nil {
					return fmt.Errorf("%w: %v", cli.ErrUsage, err)
				}
				return s.previewAuto(ctx, c, ExportOptions{Target: t, Base: c.String("base")}, c.Int("port"), c.Bool("cross-site"), c.Bool("json"))
			}
			dir := cmpOr(c.Arg(0), "dist")
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return fmt.Errorf("static: %s is not a directory; run export first", dir)
			}
			fsys := os.DirFS(dir)
			return servePreview(ctx, c.Stdout, dir, PreviewOptions{Target: c.String("target"), Base: c.String("base"), Slash: inferSlash(fsys), Backend: c.String("backend")}, c.Int("port"), c.Bool("json"))
		},
	}
}

// inferSlash guesses the slash policy of an existing export from its layout.
func inferSlash(fsys fs.FS) SlashPolicy {
	if sub, err := fs.Sub(fsys, vercelStaticDir); err == nil {
		if _, err := fs.Stat(sub, "."); err == nil {
			fsys = sub
		}
	}
	flat, dirs := 0, 0
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") || p == "index.html" || p == "404.html" {
			return nil
		}
		if strings.HasSuffix(p, "/index.html") {
			dirs++
		} else {
			flat++
		}
		return nil
	})
	if err == nil && dirs > flat {
		return Always
	}
	return Never
}

func servePreview(ctx context.Context, w io.Writer, dir string, o PreviewOptions, port int, jsonOut bool) error {
	ln, err := cli.ListenFree("127.0.0.1:" + strconv.Itoa(port))
	if err != nil {
		return err
	}
	return servePreviewOn(ctx, w, ln, dir, o, jsonOut, nil)
}

// servePreviewOn serves dir on ln until ctx ends. ready, when set, runs
// once the server accepts connections.
func servePreviewOn(ctx context.Context, w io.Writer, ln net.Listener, dir string, o PreviewOptions, jsonOut bool, ready func()) error {
	h, err := Preview(os.DirFS(dir), o)
	if err != nil {
		ln.Close()
		return err
	}
	u, _ := cli.LocalURL(ln.Addr().String())
	u = strings.TrimSuffix(u, "/") + normalizeBase(o.Base) + "/"
	target := cmpOr(o.Target, "cloudflare")
	if jsonOut {
		info := map[string]string{"url": u, "target": target, "dir": dir}
		if o.Backend != "" {
			info["backend"] = o.Backend
		}
		if err := json.NewEncoder(w).Encode(info); err != nil {
			ln.Close()
			return err
		}
	} else {
		st := cli.StyleFor(w)
		fmt.Fprintf(w, "\n  %s %s\n\n  %s  %s  %s\n", st.Bold(st.Magenta("fletch static preview")), st.Dim(target),
			st.Green("➜"), st.Bold("Local:"), st.Cyan(u))
		if o.Backend != "" {
			fmt.Fprintf(w, "  %s  %s  %s\n", st.Green("➜"), st.Bold("Backend:"), st.Cyan(o.Backend))
		}
		fmt.Fprintf(w, "  %s  %s\n\n", " ", st.Dim("Serving "+dir+" with "+target+" rules · Ctrl+C to stop"))
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	if ready != nil {
		go ready()
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			srv.Close()
		}
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
