// Package cloudflare uploads an exported static site to Cloudflare Workers
// Static Assets with the direct-upload API, using only the standard library.
//
// Pages Direct Upload is not supported: it identifies files by BLAKE3 hash,
// which the standard library does not provide. Workers Static Assets serves
// the same exported directory, including _headers, _redirects and 404.html.
package cloudflare

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
)

const (
	defaultBaseURL    = "https://api.cloudflare.com/client/v4"
	defaultCompatDate = "2025-01-01"
	hashLen           = 32
)

// Options configures a deployment.
type Options struct {
	// AccountID defaults to $CLOUDFLARE_ACCOUNT_ID.
	AccountID string
	// Script is the Worker name that serves the assets.
	Script string
	// APIToken defaults to $CLOUDFLARE_API_TOKEN.
	APIToken string
	// BaseURL overrides the API endpoint, for tests.
	BaseURL string
	// HTTPClient defaults to http.DefaultClient.
	HTTPClient *http.Client
	// HTMLHandling is the assets html_handling setting. Default
	// "auto-trailing-slash".
	HTMLHandling string
	// NotFoundHandling is the assets not_found_handling setting. Default
	// "404-page".
	NotFoundHandling string
	// CompatibilityDate is the Worker compatibility date.
	CompatibilityDate string
}

// Result describes a finished deployment.
type Result struct {
	// ID is the deployment ID reported by the API, or the script name.
	ID string
	// URL is the workers.dev address, empty when it cannot be determined.
	URL string
	// FilesUploaded counts files whose content was sent.
	FilesUploaded int
	// FilesSkipped counts files Cloudflare already had.
	FilesSkipped int
}

// APIError is a non-2xx or unsuccessful API response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("cloudflare: HTTP %d: %s", e.Status, e.Message)
}

type fileEntry struct {
	rel  string
	hash string
	size int
	ctyp string
	body []byte
}

// Deploy uploads the directory dir.
func Deploy(ctx context.Context, dir string, opts Options) (*Result, error) {
	return DeployFS(ctx, os.DirFS(dir), opts)
}

// DeployFS uploads the files in fsys.
func DeployFS(ctx context.Context, fsys fs.FS, opts Options) (*Result, error) {
	c, err := newClient(opts)
	if err != nil {
		return nil, err
	}
	files, hostFiles, err := collect(fsys)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("cloudflare: no files to deploy")
	}

	jwt, buckets, err := c.session(ctx, files)
	if err != nil {
		return nil, err
	}
	byHash := make(map[string]*fileEntry, len(files))
	for _, f := range files {
		byHash[f.hash] = f
	}
	completion := ""
	if len(buckets) == 0 {
		completion = jwt
	}
	uploaded := map[string]bool{}
	for _, bucket := range buckets {
		tok, err := c.uploadBucket(ctx, jwt, bucket, byHash)
		if err != nil {
			return nil, err
		}
		for _, h := range bucket {
			uploaded[h] = true
		}
		if tok != "" {
			completion = tok
		}
	}
	if completion == "" {
		return nil, errors.New("cloudflare: upload finished without a completion token")
	}

	id, err := c.publish(ctx, completion, hostFiles)
	if err != nil {
		return nil, err
	}
	res := &Result{ID: id}
	for _, f := range files {
		if uploaded[f.hash] {
			res.FilesUploaded++
		}
	}
	res.FilesSkipped = len(files) - res.FilesUploaded
	res.URL = c.siteURL(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

type client struct {
	opts Options
	base string
	hc   *http.Client
}

func newClient(o Options) (*client, error) {
	if o.AccountID == "" {
		o.AccountID = os.Getenv("CLOUDFLARE_ACCOUNT_ID")
	}
	if o.APIToken == "" {
		o.APIToken = os.Getenv("CLOUDFLARE_API_TOKEN")
	}
	switch {
	case o.AccountID == "":
		return nil, errors.New("cloudflare: account ID is required (Options.AccountID or CLOUDFLARE_ACCOUNT_ID)")
	case o.APIToken == "":
		return nil, errors.New("cloudflare: API token is required (Options.APIToken or CLOUDFLARE_API_TOKEN)")
	case o.Script == "":
		return nil, errors.New("cloudflare: script name is required")
	}
	if o.BaseURL == "" {
		o.BaseURL = defaultBaseURL
	}
	if o.HTMLHandling == "" {
		o.HTMLHandling = "auto-trailing-slash"
	}
	if o.NotFoundHandling == "" {
		o.NotFoundHandling = "404-page"
	}
	if o.CompatibilityDate == "" {
		o.CompatibilityDate = defaultCompatDate
	}
	hc := o.HTTPClient
	if hc == nil {
		hc = http.DefaultClient
	}
	return &client{opts: o, base: strings.TrimRight(o.BaseURL, "/"), hc: hc}, nil
}

func collect(fsys fs.FS) (files []*fileEntry, hostFiles map[string]string, err error) {
	hostFiles = map[string]string{}
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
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
		if p == "_headers" || p == "_redirects" {
			hostFiles[p] = string(b)
			return nil
		}
		files = append(files, &fileEntry{
			rel:  "/" + p,
			hash: fileHash(b, path.Ext(p)),
			size: len(b),
			ctyp: contentType(p, b),
			body: b,
		})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, hostFiles, err
}

func fileHash(b []byte, ext string) string {
	sum := sha256.Sum256([]byte(base64.StdEncoding.EncodeToString(b) + strings.TrimPrefix(ext, ".")))
	return hex.EncodeToString(sum[:])[:hashLen]
}

func contentType(name string, b []byte) string {
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return http.DetectContentType(b)
}

type envelope struct {
	Success bool            `json:"success"`
	Errors  []envelopeError `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

type envelopeError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c *client) do(ctx context.Context, method, endpoint, token, ctype string, body []byte, wantStatus ...int) (*envelope, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("cloudflare: %s %s: %w", method, endpoint, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("cloudflare: reading %s response: %w", endpoint, err)
	}
	var env envelope
	jsonErr := json.Unmarshal(raw, &env)
	if resp.StatusCode < 200 || resp.StatusCode > 299 || (jsonErr == nil && !env.Success && len(env.Errors) > 0) {
		return nil, resp.StatusCode, &APIError{Status: resp.StatusCode, Message: errorMessage(&env, jsonErr, raw)}
	}
	if jsonErr != nil {
		return nil, resp.StatusCode, fmt.Errorf("cloudflare: %s %s: decoding response: %w", method, endpoint, jsonErr)
	}
	return &env, resp.StatusCode, nil
}

func errorMessage(env *envelope, jsonErr error, raw []byte) string {
	if jsonErr == nil && len(env.Errors) > 0 {
		parts := make([]string, len(env.Errors))
		for i, e := range env.Errors {
			parts[i] = fmt.Sprintf("%s (code %d)", e.Message, e.Code)
		}
		return strings.Join(parts, "; ")
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func (c *client) scriptPath() string {
	return "/accounts/" + url.PathEscape(c.opts.AccountID) + "/workers/scripts/" + url.PathEscape(c.opts.Script)
}

type manifestEntry struct {
	Hash string `json:"hash"`
	Size int    `json:"size"`
}

func (c *client) session(ctx context.Context, files []*fileEntry) (jwt string, buckets [][]string, err error) {
	manifest := make(map[string]manifestEntry, len(files))
	for _, f := range files {
		manifest[f.rel] = manifestEntry{Hash: f.hash, Size: f.size}
	}
	body, err := json.Marshal(map[string]any{"manifest": manifest})
	if err != nil {
		return "", nil, err
	}
	env, _, err := c.do(ctx, http.MethodPost, c.scriptPath()+"/assets-upload-session", c.opts.APIToken, "application/json", body)
	if err != nil {
		return "", nil, err
	}
	var r struct {
		JWT     string     `json:"jwt"`
		Buckets [][]string `json:"buckets"`
	}
	if err := json.Unmarshal(env.Result, &r); err != nil || r.JWT == "" {
		return "", nil, errors.New("cloudflare: upload session response has no token")
	}
	return r.JWT, r.Buckets, nil
}

func (c *client) uploadBucket(ctx context.Context, jwt string, bucket []string, byHash map[string]*fileEntry) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, h := range bucket {
		f, ok := byHash[h]
		if !ok {
			return "", fmt.Errorf("cloudflare: server requested unknown file hash %q", h)
		}
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, h, h))
		hdr.Set("Content-Type", f.ctyp)
		pw, err := mw.CreatePart(hdr)
		if err != nil {
			return "", err
		}
		if _, err := io.WriteString(pw, base64.StdEncoding.EncodeToString(f.body)); err != nil {
			return "", err
		}
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	env, _, err := c.do(ctx, http.MethodPost, "/accounts/"+url.PathEscape(c.opts.AccountID)+"/workers/assets/upload?base64=true", jwt, mw.FormDataContentType(), buf.Bytes())
	if err != nil {
		return "", err
	}
	var r struct {
		JWT string `json:"jwt"`
	}
	if len(env.Result) > 0 && string(env.Result) != "null" {
		_ = json.Unmarshal(env.Result, &r)
	}
	return r.JWT, nil
}

func (c *client) publish(ctx context.Context, completion string, hostFiles map[string]string) (string, error) {
	cfg := map[string]any{
		"html_handling":      c.opts.HTMLHandling,
		"not_found_handling": c.opts.NotFoundHandling,
	}
	for name, body := range hostFiles {
		cfg[name] = body
	}
	meta, err := json.Marshal(map[string]any{
		"assets":             map[string]any{"jwt": completion, "config": cfg},
		"compatibility_date": c.opts.CompatibilityDate,
	})
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="metadata"`)
	hdr.Set("Content-Type", "application/json")
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		return "", err
	}
	if _, err := pw.Write(meta); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	env, _, err := c.do(ctx, http.MethodPut, c.scriptPath(), c.opts.APIToken, mw.FormDataContentType(), buf.Bytes())
	if err != nil {
		return "", err
	}
	var r struct {
		ID           string `json:"id"`
		DeploymentID string `json:"deployment_id"`
	}
	_ = json.Unmarshal(env.Result, &r)
	switch {
	case r.DeploymentID != "":
		return r.DeploymentID, nil
	case r.ID != "":
		return r.ID, nil
	}
	return c.opts.Script, nil
}

// siteURL enables the workers.dev route and builds its address. It is best
// effort: a token without subdomain access still gets a finished deployment.
func (c *client) siteURL(ctx context.Context) string {
	acct := "/accounts/" + url.PathEscape(c.opts.AccountID)
	body := []byte(`{"enabled":true,"previews_enabled":false}`)
	if _, _, err := c.do(ctx, http.MethodPost, c.scriptPath()+"/subdomain", c.opts.APIToken, "application/json", body); err != nil {
		return ""
	}
	env, _, err := c.do(ctx, http.MethodGet, acct+"/workers/subdomain", c.opts.APIToken, "", nil)
	if err != nil {
		return ""
	}
	var r struct {
		Subdomain string `json:"subdomain"`
	}
	if json.Unmarshal(env.Result, &r) != nil || r.Subdomain == "" {
		return ""
	}
	return "https://" + c.opts.Script + "." + r.Subdomain + ".workers.dev"
}
