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
  <img src="https://img.shields.io/badge/version-2.2.1-18181b?style=flat-square" alt="Version 2.2.1" />
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-18181b?style=flat-square" alt="License: AGPL-3.0-only" />
  <img src="https://img.shields.io/badge/Go-1.26+-18181b?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Svelte-5-18181b?style=flat-square" alt="Svelte 5" />
</p>

| `~17 MiB` RSS before login | `~20 MiB` single binary | No Docker required | No external database |
| :---: | :---: | :---: | :---: |
| Linux ARM64 memory test | Go backend + embedded Svelte 5 UI | Native systemd binary on Linux | Embedded SQLite WAL |

<p align="center">
  <img src="docs/assets/admin.png" alt="Claudy Admin Dashboard" width="100%" />
</p>

## What Claudy Does

Claudy gives you a private, self-hosted home for screenshots, screen recordings, arbitrary files, and Markdown notes — designed to run comfortably on modest Linux VPS instances without containers or external database servers.

- **Share any file with short links** — upload images, videos, archives, PDFs, or binaries up to 2 GB and get clean 12-character Base62 links (`/{id}` viewer page and `/{id}.{ext}` direct file).
- **Smooth media playback** — instant video seeking via HTTP Range requests, ETag / `304 Not Modified` caching, and optional background thumbnails (images up to 25 MP and video frames via FFmpeg).
- **Upload from anywhere** — drag-and-drop in the web dashboard, clipboard paste (`Cmd/Ctrl + V`), resumable chunked uploads for large files, or direct API uploads from MacShot, OBS Studio, ShareX, and CLI tools.
- **Built-in Markdown & code pastes** — write or upload `.md` notes with a live Split editor, GitHub Flavored Markdown tables and task lists, syntax highlighting, and lazy-loaded Mermaid diagrams and KaTeX math.
- **Organize and protect your data** — search, filter, pin important files against auto-expiry, set custom retention per file, download multiple files as a streaming ZIP, deduplicate identical uploads by SHA-256, and run daily verified SQLite backups.
- **Practical security defaults** — `Argon2id` password hashing (`32 MiB`, `t=3`, `p=1`) with concurrency and rate limits, an independent 32-byte `SessionSecret` stored outside SQLite backups, `HttpOnly` `SameSite=Strict` cookies, CSRF protection, and scoped SHA-256 API tokens.

<details>
<summary>More screenshots (Analytics, Markdown Viewer, Setup Wizard)</summary>

<p><strong>Analytics & Server Monitoring</strong></p>
<img src="docs/assets/analytics.png" alt="Claudy Analytics" width="100%" />

<p><strong>Markdown Viewer (GFM, TOC, Code Highlighting, Mermaid, KaTeX)</strong></p>
<img src="docs/assets/markdown-viewer.png" alt="Claudy Markdown Viewer" width="100%" />

<p><strong>First-Run Setup Wizard</strong></p>
<img src="docs/assets/setup-wizard.png" alt="Claudy Setup Wizard" width="100%" />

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
curl -fLO "https://raw.githubusercontent.com/lux0ra/claudy/main/install.sh"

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

The original v2.2.0 measurements in this table were collected on an **Oracle Cloud E2.1.Micro** instance (`2 vCPU AMD EPYC`, `951 MiB RAM`, `0 swap`, Ubuntu 26.04 LTS, SQLite WAL):

| Workload | Scope | Measured RAM / Latency | Notes |
|---|---|---|---|
| **Idle** | Full application (`systemd`) | **7.9 – 9.3 MiB RSS** | After startup and natural Go memory scavenging (`GOGC=50`, `GOMEMLIMIT=64 MiB`) |
| **Regular API & streaming I/O** | Full application (`systemd`) | **~9 – 25 MiB RSS** | 256 KiB pooled buffers (`sync.Pool`), `sendfile(2)` zero-copy local downloads, split SQLite WAL read/write pools |
| **Image & video thumbnails** | Full application (`systemd`) | **29.5 MiB peak RSS** | Single-worker queue, ≤25 MP image guard, fast typed resizer, optional FFmpeg |
| **Argon2id login** (`m=32 MiB, t=3, p=1`) | Isolated process benchmark | **67.5 MiB peak RSS**, **245 ms** avg | `31.3 MiB` after 5 min idle, `3.4 MiB` after 15 min idle (no forced GC); `MAX_CONCURRENT_HASHES=1` bounds concurrent login RAM |

- **Binary & frontend**: `~20 MiB` static Linux binary (`CGO_ENABLED=0`), `51 KB` gzipped main frontend bundle (Markdown, Mermaid, KaTeX, Analytics, Settings, and Setup Wizard are lazy-loaded).
- **System requirements**: Linux `amd64` or `arm64`, reverse proxy (Caddy or Nginx) for HTTPS, optional `ffmpeg`/`ffprobe` for video thumbnails. Tested on `951 MiB` RAM without swap; `256 MiB` RAM is a preliminary estimate and has not been benchmarked directly.

### Memory after one login

The three versions were built with Go 1.27.5 and tested in separate Linux ARM64 containers with cgroup v2, the same local storage setup and a precomputed Argon2id password hash. Each instance handled one login. A local probe in the measurement builds read the metrics without authenticating. Values are in MiB and describe this test environment.

| Version | Sampling point | RSS | PSS | cgroup memory | Go heap objects |
|---|---|---:|---:|---:|---:|
| v2.1.2 | Startup, before login | 16.55 | 16.54 | 7.41 | 0.26 |
| v2.1.2 | After one login | 49.36 | 49.36 | 39.91 | 32.45 |
| v2.1.2 | 60 seconds idle | 49.43 | 49.42 | 40.16 | 32.45 |
| v2.2.0 | Startup, before login | 17.05 | 17.04 | 7.68 | 0.30 |
| v2.2.0 | After one login | 51.99 | 51.98 | 42.43 | 32.47 |
| v2.2.0 | 60 seconds idle | 52.00 | 51.99 | 42.43 | 32.47 |
| v2.2.1-hotfix.1 | Startup, before login | 17.25 | 17.24 | 7.92 | 0.28 |
| v2.2.1-hotfix.1 | After one login | 50.20 | 50.20 | 40.67 | 32.46 |
| v2.2.1-hotfix.1 | 60 seconds idle | 50.24 | 50.24 | 40.67 | 32.46 |

- **RSS** counts resident process pages, including shared pages and file-backed mappings.
- **PSS** divides shared resident pages among the processes that map them.
- **cgroup memory** is Linux `memory.current`. It counts memory charged to the cgroup, including anonymous memory, page cache and kernel memory. File pages can be charged outside the application's cgroup.
- **Go heap objects** tracks memory occupied by live objects and dead objects the collector has yet to reclaim. The separate `/gc/heap/live:bytes` metric reports objects marked live by the most recent GC. [Go runtime metrics](https://pkg.go.dev/runtime/metrics)

One Argon2id login adds about 32 MiB to the Go heap in all three versions. The heap still included that allocation at 60 seconds. At 128 seconds, after the next automatic GC in the hotfix run, live objects accounted for **0.44 MiB**, while **32.05 MiB** of free heap pages remained available for reuse and had yet to be returned to Linux. RSS was still **50.26 MiB**. GC makes memory available to Go and the runtime returns free pages to the OS separately, so a high RSS can persist after the live heap drops. [Go GC guide](https://go.dev/doc/gc-guide#A_note_about_virtual_memory)

v2.1.2 used `GOGC=100` with no configured Go memory limit. v2.2.0 and the hotfix used `GOGC=50` and `GOMEMLIMIT=64MiB`. Separate hotfix runs with `GOMEMLIMIT=48MiB` or `GOGC=25` showed no RSS savings at 60 seconds. The defaults remain `GOGC=50`, `GOMEMLIMIT=64MiB` and Argon2id with 32 MiB, three iterations and one lane. `GOMEMLIMIT` is a soft limit on Go runtime memory. [Go GC guide](https://go.dev/doc/gc-guide#Memory_limit)

In a separate production spot check on Linux AMD64 in hybrid mode, RSS reached 75.3 MiB shortly after several logins and later fell to about 55 MiB. The controlled ARM64 runs above used local storage and one login per instance.

## How Claudy Compares

Feature and deployment comparison based on official documentation:

| Criterion | **Claudy** | Zipline | Chibisafe | Gokapi | PicoShare |
|---|---|---|---|---|---|
| **Standalone binary** | **✅** | ❌ (Node.js) | ❌ (Node.js) | ✅ | ✅ |
| **No Docker required** | **✅** | ⚠️ Docker primary | ⚠️ Docker primary | ✅ | ✅ |
| **No external DB required** | **✅ (SQLite WAL)** | ⚠️ Optional (PGlite) | ✅ (SQLite) | ✅ (SQLite) | ✅ (SQLite) |
| **Built-in web dashboard** | **✅** | ✅ | ✅ | ✅ | ✅ |
| **Idle RAM (reported)** | **~8–10 MiB (historical v2.2.0)** | ~120 MB | — | 5–15 MB | ~8 MB |
| **Resumable / chunked uploads** | **✅** | ✅ (chunked) | ✅ (chunked) | ✅ (chunked) | ❌ |
| **File deduplication** | **✅ (SHA-256)** | ❌ | ❌ | ✅ | ❌ |
| **Markdown + Mermaid & KaTeX** | **✅** | ⚠️ Basic pastes | ⚠️ Snippets | ❌ | ❌ |
| **Traffic & storage analytics** | **✅** | ✅ | ⚠️ Basic stats | ⚠️ Logs | ⚠️ Download count |
| **Built-in automated backups** | **✅ (`VACUUM INTO`)** | ❌ (external) | ❌ (external) | ❌ (external) | ⚠️ Litestream |
| **Per-file retention / expiry** | **✅ (+ pinning)** | ✅ | ✅ | ✅ (+ max downloads) | ✅ |
| **Hybrid local + cloud storage** | **✅ (Local + OCI / S3)** | ❌ (single backend) | ❌ (single backend) | ❌ (single backend) | ❌ (SQLite only) |
| **Web Setup Wizard** | **✅** | ❌ | ❌ | ✅ | ❌ |
| **Multi-user accounts** | **❌** | ✅ | ✅ | ✅ | ❌ (guest links) |
| **OAuth / OIDC & 2FA** | **❌** | ✅ | ⚠️ Partial | ✅ | ❌ |
| **S3-compatible storage** | **✅ (OCI + S3/R2/B2/MinIO)** | ✅ | ✅ | ✅ | ❌ (Litestream S3) |

**Where Claudy fits best**: Claudy focuses on rich personal self-hosting — combining media hosting, resumable uploads, deduplication, Markdown/Mermaid/KaTeX pastes, analytics, hybrid local + OCI/S3 storage, and automated backups in a single binary with minimal resource usage and simple maintenance. If you need multi-tenant user accounts or OAuth2/OIDC, Zipline, Chibisafe, or Gokapi may be a better fit.

*Official documentation & public idle RAM sources: [Zipline](https://zipline.diced.sh) (idle RAM: selfhosting.sh) · [Chibisafe](https://chibisafe.app) (no verified idle benchmark) · [Gokapi](https://github.com/Forceu/Gokapi) (idle RAM: SelfHost Atlas) · [PicoShare](https://github.com/mtlynch/picoshare) (idle RAM: JustSelfHost). Idle RAM figures come from different environments and should be treated as approximate.*

## Architecture

```mermaid
flowchart LR
  Clients["Browser / MacShot / OBS / CLI"] --> Caddy["Caddy (HTTPS)"]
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

## License

Claudy Server is licensed under the **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**. See [LICENSE](LICENSE) for the full text.

If you run a modified version of Claudy over a network, Section 13 of the AGPL-3.0 requires making the corresponding source code available. You can set `SOURCE_URL` in `.env` to show a link to your source repository in the web footer.
