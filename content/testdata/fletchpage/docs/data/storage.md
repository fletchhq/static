---
title: "Storage & Uploads"
description: "Store files with multi-disk storage.Store, S3 streaming and presigned uploads, blob cleanup, image variants, CLI tools, and mail attachments."
seoTitle: "Storage and uploads · Fletch"
ogTitle: "Storage and uploads"
ogSubtitle: "Multi-disk storage.Store, S3 presigned uploads, variants, and CLI."
ogImageAlt: 'Fletch docs card "Storage and uploads": multi-disk storage.Store, S3 presigned uploads, image variants, and CLI tools.'
package: "github.com/fletchhq/fletch/storage"
packages:
  - 'github.com/fletchhq/fletch/storage'
  - 'github.com/fletchhq/fletch/storage/s3'
  - 'github.com/fletchhq/fletch/mail'
offline: "storage"
---

`github.com/fletchhq/fletch/storage` is Fletch's driver-agnostic object storage layer. You work against one `storage.Store` interface across local disks, in-memory stores, and S3-compatible buckets, with multi-disk routing, presigned browser uploads, orphan cleanup, and on-demand image variants.

## Introduction

Applications rarely stay on one storage backend forever. Local uploads work in development and single-server deployments, while production often needs S3, Cloudflare R2, or MinIO with direct browser uploads and expiring download links. Fletch's core `storage` package keeps the base contract minimal and stdlib-only, while cloud providers (`storage/s3`), SQL blob tracking (`storage/blob`), and pure-Go image resizing (`storage/variants`) live in standalone submodules so your binary imports only what you use.

For multipart HTML form uploads and validation, see [Forms & Uploads](/docs/web/forms-and-uploads). For full email templates and transport configuration, see [Emails & Mailers](/docs/web/emails-and-mailers).

## Configuring disks and the manager

Attach a single store with `fletch.WithStorage(s)`, or register multiple named disks in a `*storage.Manager` and pass it to `fletch.WithStorageManager(mgr)`.

```go
import (
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/storage"
)

local := storage.Disk("storage/uploads")
mem := storage.Memory()

mgr := storage.NewManager("local", local)
mgr.Register("scratch", mem)

app := fletch.New(
	fletch.WithStorageManager(mgr),
)
```

`storage.Disk(root)` stores objects on the local filesystem rooted at `root`. `storage.Memory()` holds objects in RAM for tests and temporary scratch spaces. `*storage.Manager` implements `storage.Store` itself by delegating to its default disk, so `app.Storage()` continues to work alongside `app.StorageManager().MustDisk("scratch")`.

### Declarative disk config (`config/storage.yaml`)

`fletch new` writes a `config/storage.yaml` file (or a `storage:` block in `config/app.yaml` with `--single-config`) that both `bootstrap/storage.go` and the `fletch storage` CLI read:

```yaml
default: local
disks:
  local:
    driver: local            # local (alias disk), memory, s3, r2, minio, spaces
    root: storage/uploads
    url: /_fletch/storage/local
    signing_secret: ${STORAGE_SIGNING_KEY:-dev-local-storage-secret}
```

Keep local uploads in a dedicated subdirectory such as `storage/uploads` rather than `storage/`, because `storage/app.db` holds your SQLite database and should never be listable or signable as a stored object.

### Key validation

Every store validates object keys through `storage.ValidateKey(key)`, which returns `(string, error)` and rejects empty keys, leading slashes, backslashes, null bytes, drive prefixes, and `.` or `..` path segments with `storage.ErrInvalidKey`. Call `storage.ValidateKey` at your API boundary whenever a request influences an object key.

## Capabilities and helper functions

`storage.Store` defines six core methods: `Put`, `Open`, `Stat`, `Delete`, `SignedURL`, and `Describe`. Providers add richer behavior by implementing optional capability interfaces, which you can inspect at runtime with `storage.Capabilities(store)`.

Package-level helpers use a store's native capability when available and fall back to portable implementations where possible:

```go
page, err := storage.List(ctx, disk, "avatars/", storage.ListOptions{
	Delimiter: "/",
	Limit:     100,
})
if err != nil {
	return err
}

meta, err := storage.PutWithOptions(ctx, disk, "reports/q1.pdf", body, storage.PutOptions{
	ContentType:  "application/pdf",
	CacheControl: "private, max-age=0",
	Visibility:   storage.VisibilityPrivate,
})
if err != nil {
	return err
}

if err := storage.Move(ctx, disk, "tmp/draft.pdf", "reports/final.pdf"); err != nil {
	return err
}

deleted, err := storage.DeletePrefix(ctx, disk, "tmp/")
```

To stream a stored object in an HTTP handler, call `storage.ServeObject(w, r, store, key)`. It sends content type and metadata headers, handles `HEAD`, supports `ETag` / `If-None-Match` (`304 Not Modified`), serves byte ranges (`206` / `416`) when the store implements `RangeReader`, and applies a sandbox Content-Security-Policy header to active document types such as HTML, SVG, and XML.

## Signed disks and expiring downloads

Private objects on a local disk should never be exposed through static file serving. Wrap a local disk with `storage.NewSignedDisk(inner, cfg)` so `SignedURL` and `UploadSigner` work locally, or sign download routes with `github.com/fletchhq/fletch/auth/signedurl`.

```go
import (
	"time"

	"github.com/fletchhq/fletch/auth/signedurl"
)

signer, err := signedurl.New(signingSecret) // []byte, at least 32 bytes
if err != nil {
	return err
}

downloadURL, err := signer.Sign("/files/"+objectKey, 15*time.Minute)
if err != nil {
	return err
}
```

Protect the download route with `signer.RequireSignature()` middleware, or verify the request manually inside your handler with `signer.Verify(r)` before calling `storage.ServeObject`.

## Amazon S3 and S3-compatible stores (`storage/s3`)

`github.com/fletchhq/fletch/storage/s3` signs requests with AWS Signature V4 directly over `net/http` with no AWS SDK dependency. It works with Amazon S3, Cloudflare R2, MinIO, and DigitalOcean Spaces, and implements `Store` plus every optional capability (`Lister`, `Copier`, `BatchDeleter`, `RangeReader`, `OptionPutter`, `MetaStatter`, and `UploadSigner`).

```go tab="Amazon S3 (AWS cred chain)"
import "github.com/fletchhq/fletch/storage/s3"

store := s3.New(
	s3.Bucket(cfg.Bucket),
	s3.Region("us-east-1"),
	s3.WithSSEKMS(cfg.KMSKeyARN),
	s3.PartSize(8<<20), // 8 MiB multipart streaming chunks
)
```

```go tab="Cloudflare R2 / MinIO"
import "github.com/fletchhq/fletch/storage/s3"

store := s3.New(
	s3.Bucket(cfg.Bucket),
	s3.Endpoint(cfg.Endpoint), // R2 endpoints default Region to "auto"
	s3.Credentials(cfg.AccessKey, cfg.SecretKey),
	s3.PathStyle(true),
)
```

`s3.New` performs no network I/O during construction. Look at how credentials, streaming, and encryption work by default:

- **AWS credential chain**: When you omit `s3.Credentials` and `s3.WithCredentialsProvider`, `s3.New` uses `s3.CachedCredentials(s3.DefaultCredentials())`. The chain checks environment variables (`AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` / `AWS_SESSION_TOKEN`), ECS container credentials (`AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` or `AWS_CONTAINER_CREDENTIALS_FULL_URI`), and EC2 IMDSv2 in order, caching temporary credentials until 5 minutes before expiry. You may also compose a custom chain with `s3.ChainCredentials`, `s3.EnvCredentials`, `s3.ContainerCredentials`, `s3.IMDSCredentials`, and `s3.StaticCredentials`.
- **Streaming multipart uploads**: Objects larger than `s3.PartSize` (default 8 MiB) stream through S3 multipart uploads without buffering the whole payload in memory. Amazon S3 requires every part except the last to be at least 5 MiB.
- **Server-side KMS encryption**: Pass `s3.WithSSEKMS(keyID)` (key ID, alias, or ARN) to encrypt uploaded objects with `x-amz-server-side-encryption: aws:kms`.
- **Expiring GET links**: `store.SignedURL(ctx, key, ttl)` returns a presigned GET URL valid for up to 7 days.

### Direct browser uploads via `UploadSigner`

To let browsers upload large files directly to S3 or a signed disk without proxying bytes through your Go server, check for `storage.UploadSigner` and call `PresignPut` or `PresignPost`.

```go
signer, ok := store.(storage.UploadSigner)
if !ok {
	return storage.ErrUnsupported
}

putReq, err := signer.PresignPut(ctx, key, storage.UploadSignOptions{
	ContentType: "application/pdf",
	MinSize:     size, // exact size for PresignPut
	MaxSize:     size,
	Expires:     10 * time.Minute,
	SSEKMSKeyID: cfg.KMSKeyARN,
})
if err != nil {
	return err
}

postReq, err := signer.PresignPost(ctx, key, storage.UploadSignOptions{
	ContentType: "image/png",
	MinSize:     1,
	MaxSize:     10 << 20, // accepts 1 B to 10 MiB
	Expires:     10 * time.Minute,
})
if err != nil {
	return err
}
```

`PresignPut` returns a `storage.PresignedUpload` (`URL`, `Method`, `Headers`, `Expires`). Because a presigned PUT signs `Content-Length`, it enforces only an exact byte length: set `MinSize == MaxSize`, or leave both zero for no size constraint. Passing a range (`MinSize != MaxSize`) to `PresignPut` returns an error. Use `PresignPost` (which returns `storage.PresignedPost` with `URL`, `Fields`, and `Expires`) whenever you need a `content-length-range` policy between `MinSize` and `MaxSize`. When `Expires` is zero, both methods default to 15 minutes.

## Blob tracking and orphan cleanup (`storage/blob`)

Direct browser uploads can leave unreferenced objects in storage if a user uploads a file and leaves the page before submitting the form. `github.com/fletchhq/fletch/storage/blob` records pending uploads in SQL and purges unattached blobs on a schedule.

```go
import "github.com/fletchhq/fletch/storage/blob"

repo, err := blob.NewSQLRepository(db, blob.DialectSQLite) // or blob.DialectPostgres
if err != nil {
	return err
}
blobs, err := blob.NewService(mgr, repo)
if err != nil {
	return err
}

upload, err := blobs.CreateDirectUpload(ctx, blob.DirectUploadRequest{
	Filename:    "report.pdf",
	ContentType: "application/pdf",
	ByteSize:    size,
})
if err != nil {
	return err
}

// Register the Quiver job ("storage.purge_unattached") to remove expired orphans.
blob.RegisterPurgeWorker(queue, blobs)
```

Include `blob.MigrationSQL(dialect)` in your migrations to create the `fletch_storage_blobs` and `fletch_storage_attachments` tables. The target disk must implement `storage.UploadSigner` (`storage/s3` or `storage.SignedDisk`). After the browser finishes uploading, call `ConfirmDirectUpload`, then `AttachOne` or `AttachMany` to link the blob to your domain record, or mount `blobs.DirectUploadHandler(...)` to expose the flow over HTTP.

## On-demand image variants (`storage/variants`)

`github.com/fletchhq/fletch/storage/variants` resizes stored images on demand in pure Go (JPEG, PNG, GIF, and WebP input; JPEG or PNG output), caches each derivative under a content-addressed key, and serves variants behind HMAC-signed URLs.

```go
import (
	"time"

	"github.com/fletchhq/fletch/storage/variants"
)

vs, err := variants.New(variants.Config{
	Sources: app.StorageManager(),
	Cache:   app.StorageManager().MustDisk("cache"),
	Secret:  signingSecret,
	BaseURL: "/_fletch/variants",
})
if err != nil {
	return err
}

app.Router().Mount("/_fletch/variants/", vs.Handler())

avatarURL, err := vs.SignedURL("local", "avatars/ada.png", variants.Transform{
	Mode:   variants.ResizeToFill,
	Width:  128,
	Height: 128,
}, time.Hour)
```

Supported resize modes are `limit` (shrink within bounds without enlarging), `fit`, and `fill` (cover and center-crop). `variants` checks input dimensions before full decoding to reject decompression bombs cheaply (`DefaultMaxInputBytes` 25 MiB, `DefaultMaxInputPixels` 25,000,000, `DefaultMaxOutputDimension` 4096). Set `AllowedTransforms` in `variants.Config` to pin the exact sizes your handler will generate even with a valid signature. Use `variants.ParseTransform` and `variants.CacheKey` when building custom pipelines.

## Transactional mail overview (`mail`)

Files stored in `storage` are often attached to outgoing emails. Fletch's core `github.com/fletchhq/fletch/mail` package defines a stdlib-only `mail.Mailer` interface with built-in SMTP (`mail.SMTP`), an in-memory development outbox (`mail.Outbox()`), and standalone HTTP provider submodules (`mail/resend`, `mail/postmark`, and `mail/ses`).

Read bytes from a `storage.Store` and attach them to `mail.Message.Attachments`:

```go
rc, err := app.Storage().Open(ctx, "reports/q1.pdf")
if err != nil {
	return err
}
defer rc.Close()

pdfBytes, err := io.ReadAll(rc)
if err != nil {
	return err
}

err = mailer.Send(ctx, mail.Message{
	From:    "reports@example.com",
	To:      []string{"team@example.com"},
	Subject: "Q1 report",
	Text:    "Your Q1 report is attached.",
	Attachments: []mail.Attachment{
		{
			Filename:    "q1.pdf",
			ContentType: "application/pdf",
			Data:        pdfBytes,
		},
	},
})
```

For Crest HTML email templates in `ui/emails/`, `mail.RenderHTML`, retry-safe `*mail.DeliveryError` handling, and Dev Dashboard mail previews, see [Emails & Mailers](/docs/web/emails-and-mailers).

## CLI, Dev Dashboard, and testing

Manage objects across any disk configured in `config/storage.yaml` (or `config/app.yaml`) directly from your terminal with `fletch storage`:

```sh
fletch storage ls avatars/ --disk local --delimiter / --limit 100
fletch storage stat avatars/ada.png --json
fletch storage put avatars/ada.png ./ada.png --content-type image/png --visibility private
fletch storage get avatars/ada.png ./downloaded.png
fletch storage rm tmp/ --prefix
fletch storage sign avatars/ada.png --ttl 15m --method GET
```

Omitting `--disk` targets `storage.default`. `get` writes to stdout when no destination file is passed, and `put <key> -` reads from stdin so you can pipe streams cleanly. Pass `--json` for machine-readable output.

Run `fletch ax inspect storage` to print every configured disk, its capabilities, and redacted settings. During `fletch dev`, the Dev Dashboard's **Storage** panel lets you browse, upload, sign, and delete objects across every disk.

In unit tests, use `storagetest.Fake()` for in-memory storage with built-in assertions:

```go
fake := storagetest.Fake()
app := fletch.New(fletch.WithStorage(fake))

// ...run handler or service...

fake.AssertExists(t, "avatars/ada.png")
fake.AssertContentType(t, "avatars/ada.png", "image/png")
fake.AssertMissing(t, "tmp/draft.png")
```

If you write a custom `storage.Store`, run `storagetest.Run` and `storagetest.RunExtendedSuite` to verify contract compliance.

## Reference

### Optional capability interfaces

| Interface | Method | Package-level helper |
| --- | --- | --- |
| `Lister` | `List(ctx, prefix, ListOptions)` | `storage.List` (returns `ErrUnsupported` if unimplemented) |
| `Copier` | `Copy(ctx, src, dst)` | `storage.Copy`, `storage.Move` |
| `BatchDeleter` | `DeleteMany(ctx, keys)` | `storage.DeleteMany`, `storage.DeletePrefix` |
| `RangeReader` | `OpenRange(ctx, key, offset, length)` | `storage.OpenRange` |
| `OptionPutter` | `PutWithOptions(ctx, key, r, PutOptions)` | `storage.PutWithOptions` |
| `MetaStatter` | `StatMeta(ctx, key)` | `storage.StatMeta` |
| `UploadSigner` | `PresignPut`, `PresignPost` | None (returns `ErrUnsupported` if unimplemented) |

### `storage/s3` options

| Option | Default | Purpose |
| --- | --- | --- |
| `s3.Bucket(name)` | required | Target bucket name |
| `s3.Region(r)` | `"auto"` (R2) or `"us-east-1"` | AWS signing region |
| `s3.Endpoint(url)` | AWS S3 | Custom endpoint for R2, MinIO, or Spaces |
| `s3.PathStyle(on)` | `true` for custom endpoints | Forces path-style (`host/bucket/key`) addressing |
| `s3.Prefix(p)` | unset | Prepends `p/` to every object key |
| `s3.PartSize(n)` | `8 MiB` | Multipart chunk size and single-PUT threshold |
| `s3.WithSSEKMS(keyID)` | unset | Enables `aws:kms` server-side encryption |
| `s3.Credentials(ak, sk)` | unset | Static access key and secret key (add `s3.SessionToken` if temporary) |
| `s3.WithCredentialsProvider(p)` | `CachedCredentials(DefaultCredentials())` | Custom AWS credential provider or chain |
| `s3.HTTPClient(c)` | `5m` timeout client | Custom `*http.Client` for S3 requests |

### `fletch storage` subcommands

| Command | Flags |
| --- | --- |
| `fletch storage ls [prefix]` | `--disk`, `--delimiter`, `--limit`, `--cursor`, `--json` |
| `fletch storage stat <key>` | `--disk`, `--json` |
| `fletch storage put <key> <file\|->` | `--disk`, `--content-type`, `--cache-control`, `--visibility`, `--json` |
| `fletch storage get <key> [dest\|-]` | `--disk` |
| `fletch storage rm <key...>` | `--disk`, `--prefix`, `--json` |
| `fletch storage sign <key>` | `--disk`, `--ttl`, `--method GET\|PUT`, `--content-type`, `--max-size`, `--json` |
