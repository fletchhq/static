---
title: "Forms, Validation & File Uploads"
description: "Bind path, query, form, JSON, and multipart uploads to typed Go structs with FormErrors 422 responses, CSRF, presigned S3 uploads, and Precognition."
seoTitle: "Forms, validation, and file uploads · Fletch"
ogTitle: "Forms and file uploads"
ogSubtitle: "Typed Go struct binding, FormErrors 422, multipart & presigned uploads, and Precognition."
ogImageAlt: 'Fletch docs card "Forms and file uploads": typed struct binding, FormErrors 422, multipart and presigned uploads, Precognition.'
package: "github.com/fletchhq/fletch/router"
packages:
  - "github.com/fletchhq/fletch/router"
  - "github.com/fletchhq/fletch/storage"
---

Fletch binds path parameters, query strings, URL-encoded forms, JSON request bodies, and multipart file uploads directly into typed Go structs. Instead of calling `r.FormValue` by hand or assembling error maps on every route, your handlers accept a validated input struct and return a `*router.PageResult`.

## Registering page and form routes

Register HTML pages and form handlers with the typed helpers in `github.com/fletchhq/fletch/router`. Each helper takes the router, a route name (used by URL helpers and `fletch routes`; pass `""` if unnamed), a URL pattern, and a handler with the signature `func(c *router.Ctx, in *Input) (*router.PageResult, error)`.

Mount a signup form and its submission route inside a module's `routes.go`:

```go
func (m *Module) routes(a *fletch.App) {
	r := a.Router()
	router.GetPage(r, "signup.show", "/signup", m.showSignup)
	router.PostForm(r, "signup.create", "/signup", m.signup)
}
```

Use `c.Context()` inside any handler to retrieve the request context. Return responses with the `*router.PageResult` constructors:

```go
// Render a Crest component (200 OK by default)
return router.Page(views.Index{Items: items}), nil

// Redirect after a successful POST (303 See Other)
return router.SeeOther("/tasks"), nil

// Redirect with an explicit 3xx status
return router.Redirect("/login", http.StatusFound), nil

// Override the status code or attach response headers
return router.Page(views.Detail{Item: item}).
	WithStatus(http.StatusCreated).
	WithHeader("X-Task-ID", id), nil

// Return nil *router.PageResult with nil error for 204 No Content
return nil, nil
```

## Binding inputs to structs

Struct tags tell the Fletch binder where each field's value comes from and which validation rules apply after binding. When an input struct has no `form` tag on any field, the binder decodes the request body as JSON instead of form data.

### Trimming whitespace

Add `,trim` to `query` or `form` tags on `string` fields to strip leading and trailing whitespace before validation runs:

```go
type CreateProjectInput struct {
	fletch.Public
	router.FormErrors
	Name string `form:"name,trim" validate:"required,min=2,max=80"`
	Slug string `form:"slug,trim" validate:"required,min=2,max=40"`
}
```

The `,trim` option is valid on `string` fields only. Placing `,trim` on a non-string field or writing an unknown tag option fails when the binder is built rather than failing quietly at request time.

### Blank HTML inputs and checkboxes

HTML forms send empty strings for unfilled text inputs and omit unchecked checkboxes from the request payload. The Fletch binder handles both behaviors out of the box:

- Blank values (`""`) leave non-string scalar fields (`int`, `float64`, `bool`, `time.Time`) at their zero or default value without triggering a parse error.
- Blank values inside non-string slices (such as `[]int`) are skipped instead of failing the slice bind.
- `bool` fields take the last submitted value for that field name, so the hidden-input fallback for checkboxes works reliably.

Pair a hidden input with a checkbox in your Crest template:

```html
<input type="hidden" name="active" value="false" />
<input type="checkbox" name="active" value="true" checked={v.Active} />
```

When the checkbox is unchecked, the browser submits `active=false`. When checked, the browser submits `active=false` followed by `active=true`, and the binder sets the field to `true`.

Boolean parsing uses `router.ParseBool(s string) (bool, error)`, which is case-insensitive. It accepts `1`, `t`, `true`, `on`, and `yes` as truthy, and `""`, `0`, `f`, `false`, `off`, and `no` as falsy. Any other value returns a parse error.

### Composing inputs with embedded structs

The binder promotes fields from embedded structs recursively using Go's `reflect.VisibleFields` rules. When an outer struct declares a field with the same tag name as an embedded struct, the outer field shadows the embedded one.

Share pagination or authorization mixins across routes by embedding them:

```go
type PageParams struct {
	Page    int    `query:"page"`
	PerPage int    `query:"per_page"`
	Sort    string `query:"sort,trim"`
}

type SearchInvoicesInput struct {
	RequireBillingRole
	PageParams
	Status string `query:"status,trim"`
	Sort   string `query:"sort,trim" validate:"omitempty,oneof=created_at amount"`
}
```

In this example, `SearchInvoicesInput.Sort` overrides `PageParams.Sort` with a constrained `oneof` rule while keeping `Page` and `PerPage`.

## Validation and `router.FormErrors`

On an HTML form, users expect a validation failure to re-render the page with their submitted values intact and errors displayed next to the fields. Embed `router.FormErrors` in your input struct to enable that flow.

Declare the built-in `validate` rules on your struct tags and check domain-specific rules, such as email format or uniqueness, inside the handler with `in.AddError`:

```go
type SignupInput struct {
	fletch.Public
	router.FormErrors
	Email string `form:"email,trim" validate:"required,max=254"`
	Name  string `form:"name,trim" validate:"required,min=2,max=100"`
}

func (m *Module) signup(c *router.Ctx, in *SignupInput) (*router.PageResult, error) {
	if in.Email != "" && !strings.Contains(in.Email, "@") {
		in.AddError("email", "Enter a valid email address.")
	}

	if !in.Valid() {
		return router.Page(views.Signup{
			Email:  in.Email,
			Name:   in.Name,
			Errors: in.FormErrors,
		}), nil
	}

	if err := m.users.Create(c.Context(), in.Email, in.Name); err != nil {
		return nil, err
	}

	return router.SeeOther("/dashboard"), nil
}
```

When `router.FormErrors` is embedded, binding and validation errors do not short-circuit the route. Fletch collects every field error, runs `Authorize`, and invokes your handler. If you return `router.Page(...)` without setting an explicit status or redirect `Location` while `!in.Valid()`, Fletch automatically responds with `422 Unprocessable Entity` and `Cache-Control: no-store`.

Display field errors in your Crest template using `FieldError`:

```html
<form method="post" action="/signup">
  <f:csrf />
  <label for="email">Email</label>
  <input id="email" name="email" type="email" value={s.Email} />
  {if msg := s.Errors.FieldError("email"); msg != ""}
    <p class="field-error">{msg}</p>
  {/if}
  <button type="submit">Create account</button>
</form>
```

Without `router.FormErrors` embedded, generated `Bind` stops at the first binding error and answers before the handler runs.

## CSRF protection

Attach Fletch's CSRF middleware in your router setup and include `<f:csrf />` inside every unsafe HTML form (`POST`, `PUT`, `PATCH`, `DELETE`). The `<f:csrf />` built-in element renders `<input type="hidden" name="_csrf" value="...">` with the request's token.

Configure CSRF middleware with a secret key:

```go
csrf, err := fletch.CSRF(cfg.CSRFSecret)
if err != nil {
	return nil, err
}
r.Use(csrf)
```

If you rename the form field with `auth.WithCSRFField("authenticity_token")`, pass the matching name attribute to the tag: `<f:csrf name="authenticity_token" />`.

> [!WARNING]
> CSRF middleware parses form bodies before your route handler runs, using a default cap of 1 MiB. If a route accepts a 5 MiB multipart upload, raise the CSRF cap with `auth.WithCSRFMaxBodyBytes(maxAvatarRequestBytes)` or send the token in the `X-CSRF-Token` header. For multipart forms, that CSRF cap applies to the parsed request body, so keep your per-field file size checks in the handler.

Raise the CSRF body cap to match your largest multipart upload route:

```go
csrf, err := fletch.CSRF(secret, auth.WithCSRFMaxBodyBytes(maxAvatarRequestBytes))
if err != nil {
	return nil, err
}
r.Use(csrf)
```

## Multipart file uploads

Set `enctype="multipart/form-data"` on any `<form>` that sends files, and bind the input field to `*multipart.FileHeader` for a single file or `[]*multipart.FileHeader` for multiple files.

```html
<form method="post" action="/profile/avatar" enctype="multipart/form-data">
  <f:csrf />
  <input type="file" name="avatar" accept="image/png,image/jpeg,image/webp" />
  {if msg := a.Errors.FieldError("avatar"); msg != ""}
    <p class="field-error">{msg}</p>
  {/if}
  <button type="submit">Upload avatar</button>
</form>
```

### Controlling the upload size limit

The default form body limit is 1 MiB. To raise or lower the cap on a specific route, implement `router.FormLimiter` on the input struct:

```go
type FormLimiter interface {
	MaxFormBytes() int64
}
```

When an input implements `router.FormLimiter`, the binder calls `c.ParseFormLimit(in.MaxFormBytes())` before reading the body. Leave headroom above your file limit for other form fields and multipart boundary framing.

### Validating and storing uploads with `storage.Store`

Be careful never to trust the client-supplied `Content-Type` header or filename. Always check the file size, sniff the MIME type from the leading bytes with `http.DetectContentType`, rewind the reader, validate the destination key with `storage.ValidateKey`, and write the file through `storage.Store`.

In the handler below, `RequireUser` represents your app's authorization mixin implementing `Authorize(context.Context) error` and exposing `UserID()`:

```go
package profile

import (
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/storage"
	"myapp/modules/profile/views"
)

const maxAvatarBytes = 5 << 20 // 5 MiB

// Leave room for extra form fields and multipart boundary framing.
const maxAvatarRequestBytes = maxAvatarBytes + 1<<20

type UploadAvatarInput struct {
	RequireUser
	router.FormErrors
	Avatar *multipart.FileHeader `form:"avatar"`
}

func (*UploadAvatarInput) MaxFormBytes() int64 {
	return maxAvatarRequestBytes
}

func (m *Module) uploadAvatar(c *router.Ctx, in *UploadAvatarInput) (*router.PageResult, error) {
	if in.Avatar == nil {
		in.AddError("avatar", "Choose an image file to upload.")
	} else if in.Avatar.Size > maxAvatarBytes {
		in.AddError("avatar", "Avatar must be 5 MiB or smaller.")
	}

	if !in.Valid() {
		return router.Page(views.AvatarForm{Errors: in.FormErrors}), nil
	}

	f, err := in.Avatar.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var head [512]byte
	n, err := io.ReadFull(f, head[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}

	mimeType := http.DetectContentType(head[:n])
	var ext string
	switch mimeType {
	case "image/png":
		ext = ".png"
	case "image/jpeg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	default:
		in.AddError("avatar", "Avatar must be a PNG, JPEG, or WebP image.")
		return router.Page(views.AvatarForm{Errors: in.FormErrors}), nil
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	key := filepath.ToSlash(fmt.Sprintf("avatars/%s%s", in.UserID(), ext))
	key, err = storage.ValidateKey(key)
	if err != nil {
		return nil, err
	}

	if _, err := storage.PutWithOptions(c.Context(), m.store, key, f, storage.PutOptions{ContentType: mimeType}); err != nil {
		return nil, err
	}

	return router.SeeOther("/profile"), nil
}
```

For multi-file inputs (`<input type="file" name="attachments" multiple />`), declare ``Attachments []*multipart.FileHeader `form:"attachments"` `` on your input struct and apply the same size and content-type checks in a loop.

## Direct browser uploads with presigned S3 URLs

For large uploads such as videos or multi-megabyte archives, you may let the browser upload straight to object storage instead of buffering the file through your Go process. Object stores that support direct uploads, including `github.com/fletchhq/fletch/storage/s3` (Amazon S3, Cloudflare R2, MinIO, and DigitalOcean Spaces), implement `storage.UploadSigner`.

Type-assert your `storage.Store` to `storage.UploadSigner` and call either `PresignPut` (for `fetch` / XHR uploads) or `PresignPost` (for direct HTML multipart form posts):

```go tab="PresignPut (fetch / XHR)"
signer, ok := m.store.(storage.UploadSigner)
if !ok {
	return nil, storage.ErrUnsupported
}

key, err := storage.ValidateKey(fmt.Sprintf("uploads/%s/%s.pdf", in.UserID(), uploadID))
if err != nil {
	return nil, err
}

put, err := signer.PresignPut(c.Context(), key, storage.UploadSignOptions{
	Expires:     10 * time.Minute,
	ContentType: "application/pdf",
	MinSize:     1,
	MaxSize:     25 << 20, // 25 MiB
})
if err != nil {
	return nil, err
}
// Return put.URL, put.Method, and put.Headers to the browser.
// The client must send put.Headers unchanged on the PUT request.
```

```go tab="PresignPost (multipart form)"
signer, ok := m.store.(storage.UploadSigner)
if !ok {
	return nil, storage.ErrUnsupported
}

key, err := storage.ValidateKey(fmt.Sprintf("uploads/%s/%s.pdf", in.UserID(), uploadID))
if err != nil {
	return nil, err
}

post, err := signer.PresignPost(c.Context(), key, storage.UploadSignOptions{
	Expires:     10 * time.Minute,
	ContentType: "application/pdf",
	MinSize:     1,
	MaxSize:     25 << 20, // 25 MiB
	SSEKMSKeyID: cfg.KMSKeyID,
})
if err != nil {
	return nil, err
}
// Browser posts multipart/form-data to post.URL with every key/value
// in post.Fields first and the file last under field name "file".
```

`PresignPut` returns a `storage.PresignedUpload` value (`URL`, `Method`, `Headers`, `Expires`). `PresignPost` returns a `storage.PresignedPost` value (`URL`, `Fields`, `Expires`), where the browser must send all `Fields` before the file and name the file input `"file"`. When `UploadSignOptions.Expires` is zero, Fletch defaults to 15 minutes; when `MaxSize` is zero, no upper size bound is enforced in the signature.

For attachment tracking, confirmation endpoints, and unattached upload cleanup, see [Storage](/docs/data/storage).

## Precognition validate-only requests

Clients can validate form input live against your route's real server-side binding, authorization, and validation rules without executing the handler. Send the header `Precognition: true` on the request. To validate only a subset of fields as the user types or blurs an input, also send `Precognition-Validate-Only: email,name`.

On typed routes, Fletch runs authentication, middleware, input binding (collecting every field error), and `Authorize` as usual, then short-circuits before your handler executes:

- **Valid** (no errors remain after `Precognition-Validate-Only` filtering): responds `204 No Content` with `Precognition: true`, `Precognition-Success: true`, and `Vary: Precognition`.
- **Invalid**: responds `422 Unprocessable Entity` with `Precognition: true`, `Vary: Precognition`, `Cache-Control: no-store`, and a JSON `router.PrecognitionErrors` body (`{"message": "...", "errors": {"email": ["..."]}}`).

Field names in `Precognition-Validate-Only` match case-insensitively. Errors that name no field, such as a malformed request body, return the route's normal bind failure response.

### Using Precognition on plain `http.Handler` routes

If a route is registered as a plain `http.Handler` instead of a typed form route, opt in with the helpers in `github.com/fletchhq/fletch/router`:

```go
func handleUpdate(w http.ResponseWriter, r *http.Request) {
	var in UpdateInput
	errs, err := router.BindRequestErrors(r, &in)
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}

	if router.IsPrecognition(r) {
		_ = router.PrecognitionRespond(w, r, errs)
		return
	}

	// Normal handler logic follows...
}
```

Wrap cached routes with `router.PrecognitionVary(next)` so shared caches never serve a full response to a Precognition request or vice versa. On `ServeFast`, Precognition headers are recognized whenever the exchange implements `Header(name string) []byte` (which `httpengine` does, preserving zero-allocation dispatch).

## Reference

### Page and form route helpers

| Helper | HTTP method |
| :--- | :--- |
| `router.GetPage(r, name, pattern, h)` | `GET` |
| `router.PostForm(r, name, pattern, h)` | `POST` |
| `router.PutForm(r, name, pattern, h)` | `PUT` |
| `router.PatchForm(r, name, pattern, h)` | `PATCH` |
| `router.DeleteForm(r, name, pattern, h)` | `DELETE` |

### Binding tags and validation rules

| Tag | Purpose |
| :--- | :--- |
| `path:"id"` | URL route parameter (`/tasks/{id}`) |
| `query:"page"` | URL query parameter (`?page=2`); supports `,trim` on `string` fields |
| `form:"title"` | URL-encoded or multipart form field (including `*multipart.FileHeader`); supports `,trim` on `string` fields |
| `validate:"..."` | Built-in rules: `required`, `omitempty`, `min=N`, `max=N`, `oneof=a b` |

### `router.FormErrors` methods

| Method | Behavior |
| :--- | :--- |
| `Valid() bool` | Returns `true` when no binding, validation, or custom errors are recorded |
| `Errors() []*router.BindError` | Returns all recorded field errors in order |
| `FieldError(field string) string` | Returns the first error message for `field`, or `""` |
| `AddError(field, msg string)` | Appends a custom validation error for `field` |

### Precognition helpers

| Symbol | Role |
| :--- | :--- |
| `router.HeaderPrecognition` | `"Precognition"` header constant |
| `router.HeaderPrecognitionValidateOnly` | `"Precognition-Validate-Only"` header constant |
| `router.HeaderPrecognitionSuccess` | `"Precognition-Success"` header constant |
| `router.IsPrecognition(r)` | Reports whether `r` carries `Precognition: true` |
| `router.PrecognitionValidateOnly(r)` | Parses the comma-separated field subset, or `nil` for all fields |
| `router.BindRequestErrors(r, dst)` | Binds `r` into `dst` and collects every `*router.BindError` |
| `router.PrecognitionRespond(w, r, errs)` | Filters `errs` and writes the `204` or `422` Precognition response |
| `router.PrecognitionVary(next)` | Middleware adding `Vary: Precognition` to responses |
