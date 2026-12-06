// Package netlify uploads an exported static site to Netlify with the
// file-digest Deploy API, using only the standard library.
package netlify

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // Netlify's deploy API identifies files by SHA-1.
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	defaultBaseURL  = "https://api.netlify.com"
	defaultPollWait = 2 * time.Second
)

// Options configures a deployment.
type Options struct {
	// SiteID defaults to $NETLIFY_SITE_ID.
	SiteID string
	// AuthToken defaults to $NETLIFY_AUTH_TOKEN.
	AuthToken string
	// Title is the deploy message shown in the Netlify UI.
	Title string
	// Draft creates a deploy preview instead of publishing to production.
	Draft bool
	// BaseURL overrides the API endpoint, for tests.
	BaseURL string
	// HTTPClient defaults to http.DefaultClient.
	HTTPClient *http.Client
	// PollInterval is the wait between deploy state checks. Default 2s.
	PollInterval time.Duration
}

// Result describes a finished deployment.
type Result struct {
	// ID is the Netlify deploy ID.
	ID string
	// URL is the site address: the production URL, or DeployURL for drafts.
	URL string
	// DeployURL is the permanent address of this deploy.
	DeployURL string
	// FilesUploaded counts files whose content was sent.
	FilesUploaded int
	// FilesSkipped counts files Netlify already had.
	FilesSkipped int
}

// APIError is a non-2xx API response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("netlify: HTTP %d: %s", e.Status, e.Message)
}

type fileEntry struct {
	rel  string
	sha1 string
	body []byte
}

// Deploy uploads the directory dir.
func Deploy(ctx context.Context, dir string, opts Options) (*Result, error) {
	return DeployFS(ctx, os.DirFS(dir), opts)
}

// DeployFS uploads the files in fsys.
func DeployFS(ctx context.Context, fsys fs.FS, opts Options) (*Result, error) {
	if opts.SiteID == "" {
		opts.SiteID = os.Getenv("NETLIFY_SITE_ID")
	}
	if opts.AuthToken == "" {
		opts.AuthToken = os.Getenv("NETLIFY_AUTH_TOKEN")
	}
	switch {
	case opts.SiteID == "":
		return nil, errors.New("netlify: site ID is required (Options.SiteID or NETLIFY_SITE_ID)")
	case opts.AuthToken == "":
		return nil, errors.New("netlify: auth token is required (Options.AuthToken or NETLIFY_AUTH_TOKEN)")
	}
	if opts.BaseURL == "" {
		opts.BaseURL = defaultBaseURL
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = http.DefaultClient
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollWait
	}
	c := &client{opts: opts, base: strings.TrimRight(opts.BaseURL, "/")}

	files, err := collect(fsys)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("netlify: no files to deploy")
	}

	d, err := c.create(ctx, files)
	if err != nil {
		return nil, err
	}
	required := make(map[string]bool, len(d.Required))
	for _, r := range d.Required {
		required[strings.TrimPrefix(r, "/")] = true
	}
	res := &Result{ID: d.ID}
	for _, f := range files {
		if !required[f.sha1] && !required[f.rel] {
			res.FilesSkipped++
			continue
		}
		if err := c.upload(ctx, d.ID, f); err != nil {
			return nil, err
		}
		res.FilesUploaded++
	}
	if d, err = c.waitReady(ctx, d); err != nil {
		return nil, err
	}
	res.DeployURL = firstNonEmpty(d.DeploySSLURL, d.DeployURL)
	res.URL = firstNonEmpty(d.SSLURL, d.URL)
	if opts.Draft || res.URL == "" {
		res.URL = res.DeployURL
	}
	return res, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func collect(fsys fs.FS) ([]*fileEntry, error) {
	var files []*fileEntry
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha1.Sum(b) //nolint:gosec // see import comment
		files = append(files, &fileEntry{rel: p, sha1: hex.EncodeToString(sum[:]), body: b})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, err
}

type client struct {
	opts Options
	base string
}

type deploy struct {
	ID           string   `json:"id"`
	State        string   `json:"state"`
	ErrorMessage string   `json:"error_message"`
	Required     []string `json:"required"`
	URL          string   `json:"url"`
	SSLURL       string   `json:"ssl_url"`
	DeployURL    string   `json:"deploy_url"`
	DeploySSLURL string   `json:"deploy_ssl_url"`
}

func (c *client) do(ctx context.Context, method, endpoint, ctype string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.opts.AuthToken)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.opts.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("netlify: %s %s: %w", method, endpoint, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("netlify: reading %s response: %w", endpoint, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &APIError{Status: resp.StatusCode, Message: errorMessage(raw)}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("netlify: %s %s: decoding response: %w", method, endpoint, err)
		}
	}
	return nil
}

func errorMessage(raw []byte) string {
	var e struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.Message != "" {
			return e.Message
		}
		if e.Error != "" {
			return e.Error
		}
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func (c *client) create(ctx context.Context, files []*fileEntry) (*deploy, error) {
	digests := make(map[string]string, len(files))
	for _, f := range files {
		digests[f.rel] = f.sha1
	}
	body, err := json.Marshal(map[string]any{"files": digests, "draft": c.opts.Draft})
	if err != nil {
		return nil, err
	}
	endpoint := "/api/v1/sites/" + url.PathEscape(c.opts.SiteID) + "/deploys"
	if c.opts.Title != "" {
		endpoint += "?title=" + url.QueryEscape(c.opts.Title)
	}
	var d deploy
	if err := c.do(ctx, http.MethodPost, endpoint, "application/json", body, &d); err != nil {
		return nil, err
	}
	if d.ID == "" {
		return nil, errors.New("netlify: create deploy response has no ID")
	}
	return &d, nil
}

func (c *client) upload(ctx context.Context, id string, f *fileEntry) error {
	segs := strings.Split(f.rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	endpoint := "/api/v1/deploys/" + url.PathEscape(id) + "/files/" + strings.Join(segs, "/")
	return c.do(ctx, http.MethodPut, endpoint, "application/octet-stream", f.body, nil)
}

func (c *client) waitReady(ctx context.Context, d *deploy) (*deploy, error) {
	for {
		switch d.State {
		case "ready", "":
			return d, nil
		case "error":
			return nil, fmt.Errorf("netlify: deploy %s failed: %s", d.ID, firstNonEmpty(d.ErrorMessage, "unknown error"))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.opts.PollInterval):
		}
		var next deploy
		if err := c.do(ctx, http.MethodGet, "/api/v1/deploys/"+url.PathEscape(d.ID), "", nil, &next); err != nil {
			return nil, err
		}
		if next.ID == "" {
			next.ID = d.ID
		}
		d = &next
	}
}
