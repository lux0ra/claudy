# Installation Guide

**English** · [Русский](ru/INSTALL.md)

Claudy runs on any Linux VPS (Ubuntu, Debian, Rocky, Alma, Fedora) on **AMD64** or **ARM64** as a single static binary — without Docker, Go, or Node.js on the server.

## 1. Download & Verify the Prebuilt Binary

Run on your Linux server:

```bash
# Set amd64 or arm64 for your server architecture
ARCH=amd64

# Pin the release tag once so all artifacts come from the exact same release
TAG=$(curl -fsSL https://api.github.com/repos/lux0ra/claudy/releases/latest | grep -m1 '"tag_name"' | cut -d'"' -f4)
BASE="https://github.com/lux0ra/claudy/releases/download/${TAG}"

curl -fLO "${BASE}/claudy-linux-${ARCH}"
curl -fLO "${BASE}/checksums.txt"
curl -fLO "${BASE}/checksums.txt.sig"
curl -fLO "${BASE}/install.sh"

# Verify SHA-256 checksums for both binary and install.sh
sha256sum -c checksums.txt --ignore-missing
```

> [!TIP]
> `checksums.txt.sig` is a raw Ed25519 signature over `checksums.txt`. The built-in updater verifies it automatically on every subsequent update without requiring Go on the server. If you want to verify `checksums.txt.sig` manually before the first install, run `go run ./cmd/claudy-sign verify checksums.txt checksums.txt.sig <public-key-base64>` from a workstation with Go and the repository cloned.

## 2. Install as a systemd Service

```bash
sudo bash install.sh "./claudy-linux-${ARCH}"
```

`install.sh` performs the following automatically:
- Creates a dedicated system user (`claudy`).
- Installs the binary to `/opt/claudy/claudy`.
- Creates `/var/lib/claudy/{files,backups}` with `0700` permissions and a default `local`-mode `.env`.
- Registers and starts the `claudy` systemd unit on `127.0.0.1:8081`.

### Optional: Video Thumbnails (FFmpeg)

Claudy works without FFmpeg. To enable automatic video frame thumbnails and duration detection:

```bash
sudo apt-get update && sudo apt-get install -y --no-install-recommends ffmpeg
```

## 3. Configure HTTPS with Caddy

Copy `Caddyfile.example` to `/etc/caddy/Caddyfile`, replace `files.example.com` with your domain, and reload Caddy:

```caddyfile
files.example.com {
    request_body {
        # Matches backend 2 GiB max upload + multipart overhead
        max_size 2060MiB
    }

    reverse_proxy 127.0.0.1:8081 {
        flush_interval -1
    }
}
```

```bash
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
```

> [!NOTE]
> HTTPS is also required by browsers for **Passkeys (WebAuthn)**, **PWA installation**, and secure session cookies.

## 4. Complete Initial Setup

### Option A: Web Setup Wizard

Read your one-time Setup Token from the systemd journal:

```bash
sudo journalctl -u claudy -n 20 --no-pager
```

Open `https://your-domain/setup`, enter the Setup Token, choose your admin password and storage mode (`Local`, `Object`, or `Hybrid`), and complete setup. All `/api/setup/*` endpoints lock permanently once finished.

### Option B: Headless `.env` Configuration

Edit `/var/lib/claudy/.env` (see `.env.example`), set `BASE_URL`, `UPLOAD_TOKEN` (32+ chars), `ADMIN_PASSWORD` (12+ chars, different from `UPLOAD_TOKEN`), and `STORAGE_MODE` (`local`, `object`, or `hybrid`; for S3-compatible providers set `OBJECT_STORAGE_PROVIDER=s3` and `S3_*`), then restart:

```bash
sudo systemctl restart claudy
```

## 5. Client Integrations

- **ShareX / MacShot / iOS Shortcuts**: Open **Settings → API Tokens**, create an upload token, and use the built-in one-click `.sxcu` export or client preset. Manual endpoint: `POST https://your-domain/api/upload`, header `X-Upload-Token: <token>`, multipart field `file`, URL template `{json:url}`.
- **OBS Studio (macOS)**: Load `scripts/obs-luxora-cdn.lua` in **Tools → Scripts**, set URL to `https://your-domain/api/upload` and your token.
- **WebDAV Network Drive (macOS Finder / Windows / mobile)**: Enable WebDAV in **Settings → Policies**, create an API token with the `webdav` scope in **Settings → API Tokens**, then mount `https://your-domain/dav/` (in Finder: `⌘K` → Connect to Server; use any username, e.g. `claudy`, and paste the token as the password).
- **PWA (Desktop & Mobile)**: Install Claudy directly from your browser's address bar or mobile Share menu ("Add to Home Screen") for a standalone app window and Share Target uploads.

## Building from Source

Only needed for development or custom builds (requires **Go 1.26+** and **Node.js 22+** on your local build machine — never on the production server):

```bash
git clone https://github.com/lux0ra/claudy.git
cd claudy
cd web && npm ci && npm run build && cd ..

# Linux AMD64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o claudy-linux-amd64 .

# Linux ARM64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o claudy-linux-arm64 .
```
