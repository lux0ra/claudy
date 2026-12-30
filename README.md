<p align="center">
  <img src="docs/assets/logo.svg" alt="Claudy" width="56" height="56" />
</p>

<h1 align="center">Claudy</h1>

<p align="center">
  <strong>Your files. Your server. Minimal footprint.</strong>
</p>

<p align="center">
  Lightweight self-hosted file sharing, media hosting, and Markdown paste platform in a single Go binary.
</p>

<p align="center">
  <strong>English</strong> · <a href="README.ru.md">Русский</a>
</p>

<p align="center">
  <a href="https://github.com/lux0ra/claudy/releases/latest"><strong>Download</strong></a> ·
  <a href="#quick-start"><strong>Quick Start</strong></a> ·
  <a href="docs/INSTALL.md"><strong>Documentation</strong></a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-18181b?style=flat-square" alt="License: AGPL-3.0-only" />
  <img src="https://img.shields.io/badge/Go-1.26+-18181b?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Svelte-5-18181b?style=flat-square" alt="Svelte 5" />
</p>

<table align="center">
  <tr>
    <th align="center"><code>~20 MiB</code> single binary</th>
    <th align="center">No Docker required</th>
    <th align="center">No external database</th>
  </tr>
  <tr>
    <td align="center">Go backend + embedded Svelte 5 UI</td>
    <td align="center">Native systemd binary on Linux</td>
    <td align="center">Embedded SQLite WAL</td>
  </tr>
</table>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/admin-dark.webp" />
    <img src="docs/assets/admin-light.webp" alt="Claudy Admin Dashboard" width="100%" />
  </picture>
</p>

## What Claudy Does

Claudy gives you a private, self-hosted home for screenshots, screen recordings, arbitrary files, and Markdown notes — designed to run comfortably on modest Linux VPS instances without containers or external database servers.

- **Share any file with short links** — upload images, videos, archives, PDFs, or binaries up to 2 GB and get clean 12-character Base62 links (`/{id}` viewer page and `/{id}.{ext}` direct file) with QR codes, rich previews for Discord / Telegram / iMessage (Open Graph + oEmbed 1.0), and one-click Copy Image / Copy Markdown. Keep files or folders private and share via password-protected, expiring, one-time, or custom short URLs — including a shared folder Photo Gallery with Lightbox and streaming ZIP download.
- **Smooth media playback & inspection** — instant video seeking via HTTP Range requests, playback speed & PiP controls, image zoom/pan/fit/1:1/fullscreen, native PDF preview iframe with download fallback, bounded read-only ZIP contents listing (`archive/zip`, no server extraction), optional `ffprobe` media metadata, ETag / `304 Not Modified` caching, and optional background thumbnails (images up to 25 MP and video frames via FFmpeg).
- **Storage rules & maintenance** — per-category and size-threshold hybrid routing (`explicit → size → category → default`), optional space-only automatic fallback (disabled by default), bounded in-memory bulk move queue (Local ↔ Object Storage, resets on restart without losing source files), manual streaming SHA-256 integrity checks, and explicit admin orphaned-object scan/delete.
- **Upload from anywhere** — file & recursive folder drag-and-drop, clipboard paste (`Cmd/Ctrl + V` for images, text notes, or URLs), Remote URL Upload with SSRF protection, resumable chunked uploads, opt-in **WebDAV Class 2** (`/dav/`) for mounting in macOS Finder / Windows, installable **PWA** with Share Target, and one-click presets for ShareX (`.sxcu`), MacShot, iOS Shortcuts, and OBS Studio.
- **Built-in Markdown & code pastes** — write or upload `.md` notes with a live Split editor, GitHub Flavored Markdown tables and task lists, syntax highlighting, and lazy-loaded Mermaid diagrams and KaTeX math.
- **Organize and protect your data** — `⌘K` / `Ctrl+K` Command Palette, virtual nested folders with drag-and-drop and recursive streaming ZIP downloads, colored tags, Favorites, Trash with configurable retention, lossless EXIF/GPS stripping and optional low-RAM image optimization (`Settings → Policies`), SHA-256 deduplication, daily verified SQLite backups, English & Russian UI, and Dark / Light / Pure OLED themes.
- **Optional multi-user mode** — enable isolated user accounts (`admin` / `user` roles), invite or open registration, atomic per-user storage quotas, personal API tokens & analytics, and user-to-user folder sharing (`view` / `edit`), while keeping single-user mode unchanged when disabled.
- **File manager and administration** — browse the folder tree, shared folders, and tags in the Files sidebar. Admins can open **Manage files** for a specific account from **Settings → Users** or **Analytics → Users**. The admin audit log records their actions.
- **Practical security defaults** — `Argon2id` password hashing (`32 MiB`, `t=3`, `p=1`) with concurrency and rate limits, zero-dependency **Passkeys (WebAuthn)** (Touch ID / Face ID / Windows Hello), an independent 32-byte `SessionSecret` stored outside SQLite backups, `HttpOnly` `SameSite=Strict` cookies, CSRF protection, configurable blocked upload extensions, scoped SHA-256 API tokens, and Ed25519-signed in-app updates.

<details>
<summary>More screenshots (Analytics, Markdown Viewer, Setup Wizard)</summary>

<p><strong>Analytics & Server Monitoring</strong></p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/analytics-dark.webp" />
  <img src="docs/assets/analytics-light.webp" alt="Claudy Analytics" width="100%" />
</picture>

<p><strong>Markdown Viewer (GFM, TOC, Code Highlighting, Mermaid, KaTeX)</strong></p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/markdown-viewer-dark.webp" />
  <img src="docs/assets/markdown-viewer-light.webp" alt="Claudy Markdown Viewer" width="100%" />
</picture>

<p><strong>First-Run Setup Wizard</strong></p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/setup-wizard-dark.webp" />
  <img src="docs/assets/setup-wizard-light.webp" alt="Claudy Setup Wizard" width="100%" />
</picture>

</details>

<a id="quick-start"></a>
## ⚡ Quick Start

Install the prebuilt static binary from [GitHub Releases](https://github.com/lux0ra/claudy/releases/latest) — **Go and Node.js are not required on the server**.

```bash
# 1. Pick your server architecture: amd64 or arm64
ARCH=amd64

# 2. Download the latest release binary, checksums, and installer
curl -fLO "https://github.com/lux0ra/claudy/releases/latest/download/claudy-linux-${ARCH}"
curl -fLO "https://github.com/lux0ra/claudy/releases/latest/download/checksums.txt"
curl -fLO "https://github.com/lux0ra/claudy/releases/latest/download/install.sh"

# 3. Verify SHA-256 checksum
sha256sum -c checksums.txt --ignore-missing

# 4. Install systemd service (creates user, /opt/claudy, /var/lib/claudy)
sudo bash install.sh "./claudy-linux-${ARCH}"

# 5. View the one-time Setup Token for first-run configuration
sudo journalctl -u claudy -n 20 --no-pager
```

Put Caddy (or Nginx) in front of `127.0.0.1:8081` for HTTPS, then open `https://your-domain/setup` to finish setup in the browser — or configure `/var/lib/claudy/.env` directly for headless deployment. See the [Installation Guide](docs/INSTALL.md) for Caddy config and client integrations.

## 📦 Storage Modes

Claudy starts in `local` mode by default and does not initialize any cloud SDK unless you opt in:

| Mode | File Storage | Cloud Account | Typical Use |
|---|---|---|---|
| `local` *(default)* | Local SSD / HDD / mounted volume | Not required | Standard Linux VPS or homelab |
| `object` | Oracle Cloud Object Storage or S3-compatible (AWS, R2, B2, MinIO, etc.) | Required (OCI Instance Principal/Config or S3 keys) | Small-disk instances |
| `hybrid` | Local disk + Oracle / S3-compatible Object Storage | Required | Local video streaming + cloud storage for screenshots |

> [!NOTE]
> Even in `object` mode, local disk is used for the SQLite WAL database, temporary resumable upload chunks, and thumbnails. Files can be moved between local disk and object storage in `hybrid` mode without changing public URLs.

## Performance & Footprint

On a Linux ARM64 systemd deployment, Claudy uses ~**8–9 MiB of cgroup memory** at idle before the first admin login (measured via systemd cgroup memory, distinct from Go heap allocation and process RSS). Admin login temporarily increases memory usage because Argon2id is configured with a `32 MiB` memory parameter.

## How Claudy Compares

Key architectural differences compared with other self-hosted file hosts ([Zipline](https://github.com/diced/zipline), [Chibisafe](https://github.com/chibisafe/chibisafe), [Gokapi](https://github.com/Forceu/Gokapi), [PicoShare](https://github.com/mtlynch/picoshare)):

| Criterion | **Claudy** | Zipline | Chibisafe | Gokapi | PicoShare |
|---|---|---|---|---|---|
| **Deployment** | **Single Go binary** | Node.js / Docker | Node.js / Docker | Single Go binary | Single Go binary |
| **Database** | **Embedded SQLite WAL** | PostgreSQL / PGlite | SQLite | SQLite | SQLite |
| **Hybrid local + cloud storage** | **✅ (Local + OCI / S3)** | ❌ | ❌ | ❌ | ❌ |
| **File deduplication** | **✅ (SHA-256)** | ❌ | ❌ | ✅ | ❌ |
| **Markdown + Mermaid & KaTeX** | **✅** | ❌ | ❌ | ❌ | ❌ |
| **Built-in SQLite backups** | **✅ (`VACUUM INTO`)** | ❌ | ❌ | ❌ | ❌ |
| **Multi-user / Passkeys / OAuth** | **✅ Multi-user + Passkeys (WebAuthn; no OAuth/OIDC)** | ✅ | ✅ | ✅ | ❌ |

Claudy targets personal and small-team self-hosting in one static binary with minimal maintenance. If you need OAuth2/OIDC or enterprise SSO, Zipline, Chibisafe, or Gokapi are better suited.

## Architecture

```mermaid
flowchart LR
  Clients["Browser / PWA / WebDAV / MacShot / ShareX / OBS"] --> Caddy["Caddy (HTTPS)"]
  Caddy --> Claudy["Claudy Go Binary (127.0.0.1:8081)"]
  Claudy --> UI["Embedded Svelte 5 SPA (go:embed)"]
  Claudy --> DB[("SQLite WAL")]
  Claudy --> Local["Local Disk (SSD/HDD)"]
  Claudy -. "object / hybrid" .-> OCI["Oracle / S3-Compatible Object Storage"]
```

## Building from Source

Building from source is only needed for development or custom patches (requires **Go 1.26+** and **Node.js 22+** on your build machine):

```bash
git clone https://github.com/lux0ra/claudy.git
cd claudy
cd web && npm ci && npm run build && cd ..

# Linux AMD64 (or GOARCH=arm64)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o claudy .
```

## Documentation

- [Installation Guide (Linux, systemd, Caddy)](docs/INSTALL.md)
- [Oracle Object Storage Setup](docs/ORACLE.md)
- [API Reference](docs/API.md)
- [Upgrade, Backup & Rollback Guide](docs/UPGRADE.md)
- [Changelog](CHANGELOG.md)
- [Security Policy](SECURITY.md)
- [Contributing](CONTRIBUTING.md)

## License & Attribution

Copyright © 2026 **luxora**. Claudy Server is licensed under the **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**. See [LICENSE](LICENSE) for the full license text and [NOTICE](NOTICE) for attribution details (including the AGPL-3.0 Section 7(b) notice).

If you run a modified version of Claudy over a network, Section 13 of the AGPL-3.0 requires making the corresponding source code available. You can set `SOURCE_URL` in `.env` to show a link to your source repository in the web footer.
