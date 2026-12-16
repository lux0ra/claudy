<p align="center">
  <img src="docs/assets/logo.svg" alt="Claudy" width="56" height="56" />
</p>

<h1 align="center">Claudy</h1>

<p align="center">
  Minimalist self-hosted file host, media CDN, and Markdown/code pastebin in a single Go binary.
</p>

<p align="center">
  <strong>English</strong> · <a href="README.ru.md">Русский</a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-18181b?style=flat-square" alt="License: AGPL-3.0-only" />
  <img src="https://img.shields.io/badge/version-2.1.1-18181b?style=flat-square" alt="Version 2.1.1" />
  <img src="https://img.shields.io/badge/CI-GitHub%20Actions-18181b?style=flat-square" alt="CI: GitHub Actions" />
  <img src="https://img.shields.io/badge/Go-1.26+-18181b?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Svelte-5-18181b?style=flat-square" alt="Svelte 5" />
</p>

<p align="center">
  <img src="docs/assets/admin.png" alt="Claudy Admin Dashboard" width="100%" />
</p>

---

## Why Claudy

Claudy is built for personal and self-hosted use on modest hardware — including 1 GB RAM VPS instances without swap.

- **Minimal memory footprint** — measured **8.8 MiB RAM** idle (peak **29.5 MiB** during concurrent uploads and FFmpeg thumbnail generation) on an Oracle E2.1.Micro (951 MiB RAM, no swap).
- **Single static Go binary** — the Svelte 5 frontend is compiled and embedded via `go:embed`. No Docker, no Redis, no PostgreSQL, and no server-side Node.js.
- **Simple self-hosted setup** — drop the binary on any Linux AMD64 or ARM64 server, run `install.sh`, and configure via the web Setup Wizard or `.env`.
- **Flexible storage** — runs purely on local disk by default, with optional Oracle Object Storage or Hybrid mode.
- **Short links, media, and Markdown** — 12-character Base62 URLs (`/{id}` viewer, `/{id}.{ext}` direct file), HTTP Range video seeking, resumable uploads up to 2 GB, and a GFM + Mermaid + KaTeX viewer/editor.

## Features

| Category | Capabilities |
|---|---|
| **Files & Links** | Any file type up to 2 GB, 12-char Base62 short links, HTTP Range / ETag / 304, safe `attachment` + `sandbox` CSP for active formats (`.html`, `.svg`) |
| **Uploads** | Multipart `/api/upload` (MacShot, OBS, CLI), resumable chunked `/api/uploads/*`, drag-and-drop, `Cmd/Ctrl + V` paste, client & server concurrency caps |
| **Storage** | `local`, `object` (OCI), and `hybrid` modes, SHA-256 deduplication, live SSD ↔ OCI migration without changing URLs, disk free-space reserve |
| **File Management** | Rename, search, type/storage/pinned filters, sorting, pinning (excluded from auto-delete), custom retention, bulk actions, streaming ZIP (`ZIP Store`) |
| **Markdown & Notes** | Built-in Pastebin/Gist, GFM tables & checkboxes, syntax highlighting, lazy-loaded Mermaid (`strict`) & KaTeX (`trust: false`), Split live editor, TOC |
| **Media & Ops** | Single-worker thumbnails (≤25 MP guard + optional FFmpeg), batched analytics, storage fill alerts (70/85/95%), daily `VACUUM INTO` SQLite backups |
| **Security** | Scoped SHA-256 API tokens, `Argon2id` password hashing (`64 MiB`, `t=3`, `p=1`), independent 32-byte `SessionSecret`, `HttpOnly` `SameSite=Strict` sessions, CSRF double-submit + `Origin` checks, one-time Setup Token |

<details>
<summary>More screenshots (Analytics, Markdown Viewer, Setup Wizard)</summary>

<p><strong>Analytics & Server Monitoring</strong></p>
<img src="docs/assets/analytics.png" alt="Claudy Analytics" width="100%" />

<p><strong>Markdown Viewer (GFM, TOC, Code Highlighting, Mermaid, KaTeX)</strong></p>
<img src="docs/assets/markdown-viewer.png" alt="Claudy Markdown Viewer" width="100%" />

<p><strong>First-Run Setup Wizard</strong></p>
<img src="docs/assets/setup-wizard.png" alt="Claudy Setup Wizard" width="100%" />

</details>

## System Requirements

- **OS**: Linux (Ubuntu, Debian, Rocky, Alma, Fedora) — `amd64` or `arm64`.
- **RAM**: 256 MiB+ available (tested on 951 MiB RAM without swap).
- **Reverse Proxy**: Caddy (recommended for automatic HTTPS) or Nginx.
- **Optional**: `ffmpeg` + `ffprobe` for video thumbnails and duration metadata.
- **Build from source** (local machine only): Go 1.26+ and Node.js 22+.

## ⚡ Quick Start

Build a static binary locally (no Node.js required on the server):

```bash
cd web && npm ci && npm run build && cd ..
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o claudy .
```

Copy `claudy` and `install.sh` to your Linux server and install:

```bash
sudo bash install.sh ./claudy
sudo journalctl -u claudy -n 20 --no-pager
```

> [!TIP]
> On first launch without `.env` credentials, Claudy prints a one-time **Setup Token** to the systemd journal. Open `https://your-domain/setup` behind Caddy to finish setup, or configure `.env` directly for headless installation.

## Storage Modes

Claudy supports three storage modes controlled via `STORAGE_MODE` or the Setup Wizard:

| Mode | Where Files Live | Cloud Account Required | Best For |
|---|---|---|---|
| `local` *(default)* | Local SSD / HDD / mounted volume | No (OCI SDK not initialized) | Standard Linux VPS |
| `object` | Oracle Cloud Object Storage | Yes (Instance Principal or OCI Config) | Small-disk instances |
| `hybrid` | Local SSD + Oracle Object Storage | Yes | Fast local video streaming + OCI for images |

> [!NOTE]
> Even in `object` mode, local disk is still used for the SQLite WAL database, temporary resumable upload buffers, and thumbnails.

## Architecture

```mermaid
flowchart LR
  Clients["Browser / MacShot / OBS / CLI"] --> Caddy["Caddy (HTTPS)"]
  Caddy --> Claudy["Claudy Go Binary (127.0.0.1:8081)"]
  Claudy --> UI["Embedded Svelte 5 SPA (go:embed)"]
  Claudy --> DB[("SQLite WAL")]
  Claudy --> Local["Local Disk (SSD/HDD)"]
  Claudy -. "object / hybrid" .-> OCI["Oracle Object Storage"]
```

- **Streaming I/O**: Large uploads (up to 2 GB) stream directly to disk temp files via pooled 64 KB buffers (`sync.Pool`) while computing SHA-256 on the fly — never buffered in RAM or `/tmp` (`tmpfs`).
- **Measured Production Footprint**: `8.8 MiB` idle RAM (`9.1 MiB` peak during normal API activity; `29.5 MiB` peak during image + FFmpeg video thumbnailing), `20 MB` self-contained Linux binary (`CGO_ENABLED=0`), `51 KB` gzipped main frontend bundle with lazy-loaded Markdown, Mermaid, KaTeX, Analytics, Settings, and Setup chunks.

## Documentation

- [Installation Guide (Linux, systemd, Caddy)](docs/INSTALL.md)
- [Oracle Object Storage Setup](docs/ORACLE.md)
- [API Reference](docs/API.md)
- [Upgrade, Backup & Rollback Guide](docs/UPGRADE.md)
- [Changelog](CHANGELOG.md)
- [Security Policy](SECURITY.md)

## Contributing

Contributions focused on reliability, security, and low resource usage are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## License

Claudy Server is licensed under the **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**. See [LICENSE](LICENSE) for the full text.

If you run a modified version of Claudy over a network, you must make the corresponding source code available under Section 13 of the AGPL-3.0. Set `SOURCE_URL` in `.env` to display a link to your source repository in the web footer.
