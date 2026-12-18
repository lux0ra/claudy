# Changelog

All notable changes to Claudy are documented in this file.

## [2.2.1-hotfix.1] — 2026-12-18

- Moved S3 credentials to a mode-0600 file beside SQLite, with migration, WAL cleanup and documented backup and restore.
- Added persistent session revocation on logout and an option to sign out all admin sessions.
- Tightened outbound address and OCI credential path checks, systemd and FFmpeg isolation, and API error handling. Added CSP and HSTS.
- Bounded resumable sessions, enforced content-based size limits at completion, batched expired-file cleanup and protected streaming transfers from idle connections.
- Corrected SQLite paths, rate-limiter capacity handling, multiline highlighting and deployment rollback after a restart failure.

## [2.2.1] — 2026-12-17

- Fixed revocation of the initial upload token and applied environment password rotation before accepting requests. A changed stored credential invalidates previous sessions. API tokens require exact scopes and a valid expiration when set.
- Serialized conflicting resumable writes, enforced disk reservations and file type limits, and confined storage and thumbnail operations to the storage root.
- SQLite migrations 4 and 5 queue failed deletions with their storage destination and size. Pending local files count toward quota. Unbound v4 entries stay suspended for manual review.
- Shared bucket aliases now use the same reference and pending-delete checks. Moves verify exact length and SHA-256 before releasing the source. Ambiguous multipart responses require a matching upload marker.
- File references and upload sessions now commit together. Setup and storage changes use transactions.
- Fixed S3 backup bucket selection and multipart completion validation. Added network deadlines and unified SigV4 query encoding.
- Restricted forwarded client addresses to loopback proxies, preserved analytics on failed flushes and limited backup pruning to Claudy snapshots.
- Isolated concurrent storage operations by content and filename. Destination changes return 409 during transfers.
- ZIP downloads stream to disk, report request errors and abort interrupted archives. The JSON endpoint remains compatible.
- Protected publication against overwrites, validated S3 listings and included distinct file buckets during recovery.
- Made WAL commits durable before physical cleanup and published verified SQLite snapshots atomically.

## [2.2.0] — 2026-12-17

### Added
- **Universal S3-Compatible Object Storage**: Added pure-stdlib SigV4 S3 backend with presets for AWS S3, Cloudflare R2, Oracle S3-compatible, Backblaze B2, MinIO, Wasabi, DigitalOcean Spaces, Hetzner, and custom endpoints (streaming multipart uploads >64 MiB, bucket discovery, read/write probe testing, and UI support in Setup Wizard and Settings) — zero new external dependencies in `go.mod`, while preserving official `oci-go-sdk/v65` and Instance Principal.
- **Runtime Tuning Flags**: Added `SYNC_UPLOADS` (default `true` for crash-safe `fsync` on uploads) and `LOG_REQUESTS` (default `false` to skip verbose 200 GET/HEAD logs).

### Changed
- **SQLite & Analytics Performance**: Split SQLite WAL into dedicated writer (`MaxOpenConns=1`) and reader (`MaxOpenConns=4`, `query_only=ON`) pools with prepared statements, additive indexes (`idx_files_pinned_uploaded`, `idx_files_storage_path`), single-scan `StorageUsage` with 2-second generation-invalidated caching, atomic `DeleteFileAndReleaseBlob`, and dirty-tracked analytics flushing.
- **Zero-Copy Streaming & HTTP**: Enabled `sendfile(2)` via `ReadFrom`/`Unwrap` on response wrappers, skipped gzip on binary media/thumbnails/health/Range requests, increased streaming buffer pools to `256 KiB`, pre-serialized `/api/health`, and replaced stop-the-world `runtime.ReadMemStats` with lock-free `runtime/metrics`.
- **Thumbnail Resizer & Go Runtime**: Added typed fast paths (`RGBA`, `NRGBA`, `YCbCr`, `Paletted`) to `resizeAreaFast` (cutting allocations from 172k to 42 per 1600×1200 image), 64 KiB buffered I/O, and safe default `GOGC=50` + `GOMEMLIMIT=64 MiB` (without forced per-login GC).

### Security
- **S3 & Webhook SSRF Hardening**: Enforced DNS-resolved IP checks (no fallback on DNS failure), blocked IMDSv1/v2 (`169.254.0.0/16`, `fe80::/10`, `fd00:ec2::254`, `100.100.100.200`, `metadata.google.internal`, `instance-data`), required HTTPS for managed cloud S3 presets, validated S3 object keys against traversal/control chars, and disabled redirects on S3 and webhook requests.
- **Filesystem & Upload Hardening**: Rejected symlinks in local storage paths, OCI key files (with 64 KiB cap), and session secret files; added rate limiting on `POST /api/uploads` and temp-path confinement; enforced `expires_at` cleanup even when `RETENTION_DAYS=0`.

## [2.1.2] — 2026-12-16

### Changed
- **Argon2id Memory Optimization**: Reduced default Argon2id memory parameter from `64 MiB` to `32 MiB` (`m=32768`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) to match legacy `scrypt` peak RAM (~67.5 MiB on Oracle E2.1.Micro, 2× lower than 64 MiB and 21% faster than `scrypt`).
- **No Automatic Downgrade**: Existing stronger hashes (e.g. `64 MiB` Argon2id) remain fully compatible and are never automatically downgraded on login; legacy `scrypt` and weaker hashes continue to upgrade transparently.

### Added
- **Explicit Admin Password Rehash API**: Added `POST /api/admin/auth/rehash` (session + CSRF + same-origin + current password verification + rate limiting) so operators can explicitly re-hash their existing password to current Argon2id defaults without changing the password.

## [2.1.1] — 2026-12-16

### Security & Authentication
- **Argon2id Password Hashing**: Migrated admin password hashing to `golang.org/x/crypto/argon2` (`m=64 MiB`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) in standard PHC format (`$argon2id$v=19$m=65536,t=3,p=1$...`).
- **Transparent Hash Migration**: Legacy `scrypt` hashes and plaintext `.env` `ADMIN_PASSWORD` values automatically upgrade to Argon2id on successful login without resetting passwords or breaking existing sessions.
- **RAM-Exhaustion Protection**: Added a concurrency limiter for password hashing (`MAX_CONCURRENT_HASHES=1` by default for low-RAM servers) and a global authentication rate limiter alongside per-IP rate limiting, returning HTTP `429` with `Retry-After` under load.
- **Independent Session Secret**: Removed password-derived session signing keys; Claudy now uses an independent 32-byte cryptographically random `SessionSecret` stored in a dedicated `0600` file (`SESSION_SECRET_FILE`, default `./data/session.key`) outside SQLite and its backups (explicit `SESSION_SECRET` env var still takes precedence).
- **Unchanged Fast Hashes**: Kept SHA-256 for high-entropy API tokens and file deduplication.

## [2.1.0] — 2026-12-16

### Added
- **Universal Storage Modes**: `local` (default for fresh installs, without initializing OCI SDK), `object` (Oracle Object Storage), and `hybrid` (Local SSD + OCI with per-type routing).
- **OCI Config & Auto-Discovery**: Support for OCI config files / API keys alongside Instance Principal, read-only compartment & bucket discovery, and non-destructive read/write probe testing.
- **Web Setup Wizard**: Multi-step initial setup protected by a one-time cryptographic `X-Setup-Token`, permanently locked after completion; full headless `.env` support preserved.
- **Storage Settings Panel**: Mode switcher with safety checks preventing disabling a backend that still contains files, plus per-type routing controls.
- **Public Capabilities API**: `GET /api/info` returning version, API version, upload limits, license, optional `source_url`, and feature flags.
- **Markdown Enhancements**: Lazy-loaded Mermaid diagrams (`securityLevel: 'strict'`) and KaTeX inline/block math (`trust: false`) with complexity caps and light/dark theme sync.
- **Self-Hosted Packaging**: Universal `install.sh`, parameterized `deploy.sh`, GitHub Actions CI/release workflow, official `AGPL-3.0-only` `LICENSE`, English and Russian documentation.

### Changed
- Unified entire dark UI, navbar, footer, overscroll, and favicon to a crisp `#0a0a0a` monochrome palette.
- Migrated SQLite schema safely to v3 (`app_settings` table) while preserving backward compatibility with existing hybrid production installations.

## [2.0.0] — 2026-12-16

### Added
- Rebranded to **Claudy** with monochrome SVG logo and clean short URLs (`/{id}` universal viewer, `/{id}.{ext}` direct file, 12-char Base62 IDs).
- Arbitrary file type support (images, video, audio, PDF, archives, code, text, binaries) with sandboxed `attachment` serving for active formats (`.html`, `.svg`, `.js`, `.xml`).
- Resumable chunked uploads (`/api/uploads/*`), SHA-256 deduplication (`blobs` table), streaming bulk ZIP downloads (`ZIP Store`), pinning, custom retention, and live SSD ↔ OCI file migration.
- Built-in Markdown (GFM) & code Pastebin/Gist with Split live editor, `Cmd/Ctrl + V` image paste, syntax highlighting, and DOMPurify XSS sanitization.
- Single-worker background thumbnail generator (≤25 MP image guard + optional FFmpeg video thumbnails).
- Batched traffic analytics, storage threshold alerts (70/85/95% + optional webhook), scoped SHA-256 API tokens, and daily verified SQLite `VACUUM INTO` backups.

### Removed
- Removed legacy `/upload`, `/health`, and `/admin` API aliases (legacy public media links `/screenshots/*`, `/videos/*`, `/raw/*`, `/v/*` preserved).

## [1.0.0] — 2026-12-15

### Added
- Initial Go + Svelte 5 + SQLite WAL + Oracle Object Storage release with streaming uploads, HTTP Range / ETag / 304, admin panel, and macOS OBS Lua integration.
