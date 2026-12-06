package static

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
)

// Netlify returns the target for Netlify: _redirects, _headers and 404.html.
// Netlify documents no rule-count limit, so S012 covers only conflicts with
// public/_redirects and public/_headers.
func Netlify() Target { return netlifyTarget{} }

type netlifyTarget struct{}

func (netlifyTarget) Name() string { return "netlify" }

func (netlifyTarget) Limits() Limits { return Limits{Headers: true, Redirects: true} }

func (netlifyTarget) Write(_ context.Context, s *Built, out *os.Root) error {
	return writeRuleFiles(s, out, netlifyProxyLines(s))
}

// NetlifyConfig is the netlify.toml snippet for an export into dir.
func NetlifyConfig(dir string) string {
	return fmt.Sprintf("[build]\n  publish = %q\n", "./"+strings.TrimPrefix(path.Clean(dir), "./"))
}

// WriteNetlifyConfig creates projectDir/netlify.toml with the publish
// directory. It never overwrites a file: created is false when one exists.
func WriteNetlifyConfig(projectDir, outDir string) (file string, created bool, err error) {
	return createFile(projectDir+string(os.PathSeparator)+"netlify.toml", NetlifyConfig(outDir))
}

// createFile writes body to file unless it exists.
func createFile(file, body string) (string, bool, error) {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if os.IsExist(err) {
		return file, false, nil
	}
	if err != nil {
		return file, false, err
	}
	if _, err := f.WriteString(body); err != nil {
		f.Close()
		return file, false, err
	}
	return file, true, f.Close()
}
