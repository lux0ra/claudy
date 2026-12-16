# Contributing to Claudy

Thank you for contributing to Claudy. The project prioritizes simplicity, security, and low resource usage (~9 MiB RAM idle on a 1 GB VPS).

## Architecture Principles

- Keep the deployment model minimal: a single static Go binary (`CGO_ENABLED=0`), embedded Svelte 5 SPA, and SQLite WAL.
- Do not introduce heavy infrastructure dependencies (Docker, Redis, PostgreSQL, Kubernetes, or server-side Node.js).
- Do not buffer large uploads or downloads in RAM; keep all media I/O streaming.
- Place all backend endpoints under `/api/` and return JSON error responses.
- Never commit secrets, personal IPs, private keys, or database files.

## Local Development

```bash
# 1. Run frontend with mock API (no backend or cloud account needed)
cd web && npm install && VITE_MOCK=1 npm run dev

# 2. Or run the full stack locally in pure local mode
cd web && npm run build && cd ..
LISTEN_ADDR=127.0.0.1:8081 STORAGE_MODE=local LOG_FORMAT=text go run .
```

## Pre-PR Checklist

Run all checks before submitting a pull request:

```bash
cd web && npm test && npm run check && npm run build && cd ..
go vet ./...
go test -race ./...
```

## License

By contributing to Claudy, you agree that your contributions will be licensed under the **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**.
