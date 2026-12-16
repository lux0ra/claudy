import type { Plugin } from 'vite';
import type { IncomingMessage, ServerResponse } from 'node:http';

interface MockFile {
  id: string;
  bucket: string;
  filename: string;
  ext: string;
  kind: 'image' | 'video' | 'audio' | 'text' | 'code' | 'pdf' | 'archive' | 'file';
  original_name: string;
  mime_type: string;
  size: number;
  uploaded_at: string;
  expires_at?: string;
  storage_type: 'local' | 'oci';
  storage_path: string;
  pinned: boolean;
  width?: number;
  height?: number;
  duration_ms?: number;
  thumb_url?: string;
  language?: string;
  is_note: boolean;
  views: number;
  downloads: number;
  url: string;
  raw_url: string;
  view_url: string;
  accent?: string;
  textContent?: string;
}

function daysAgo(days: number): string {
  return new Date(Date.now() - days * 86400_000).toISOString();
}
function daysFromNow(days: number): string {
  return new Date(Date.now() + days * 86400_000).toISOString();
}

function makeDemoSVG(title: string, subtitle: string, bg1: string, bg2: string): string {
  return `<svg xmlns="http://www.w3.org/2000/svg" width="1280" height="720" viewBox="0 0 1280 720">
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="${bg1}"/>
      <stop offset="100%" stop-color="${bg2}"/>
    </linearGradient>
    <pattern id="grid" width="40" height="40" patternUnits="userSpaceOnUse">
      <path d="M 40 0 L 0 0 0 40" fill="none" stroke="rgba(255,255,255,0.06)" stroke-width="1"/>
    </pattern>
  </defs>
  <rect width="1280" height="720" fill="url(#g)"/>
  <rect width="1280" height="720" fill="url(#grid)"/>
  <rect x="88" y="88" width="1104" height="544" rx="18" fill="rgba(9,9,11,0.55)" stroke="rgba(255,255,255,0.14)" stroke-width="1.5"/>
  <circle cx="128" cy="128" r="7" fill="#ef4444" opacity="0.8"/>
  <circle cx="152" cy="128" r="7" fill="#eab308" opacity="0.8"/>
  <circle cx="176" cy="128" r="7" fill="#22c55e" opacity="0.8"/>
  <text x="128" y="340" fill="#fafafa" font-family="-apple-system, BlinkMacSystemFont, Inter, sans-serif" font-size="44" font-weight="600">${title}</text>
  <text x="128" y="392" fill="#a1a1aa" font-family="ui-monospace, SF Mono, Menlo, monospace" font-size="22">${subtitle}</text>
  <text x="128" y="580" fill="#71717a" font-family="ui-monospace, SF Mono, Menlo, monospace" font-size="16">Claudy 2.0 · Local Preview Mock</text>
</svg>`;
}

function initialFiles(base: string): MockFile[] {
  const demoMarkdown = `# Claudy 2.0 — Markdown Guide

Minimalist personal file host & documentation viewer with **GitHub Flavored Markdown**, *italic*, ~~strikethrough~~, and \`inline code\`.

> **Tip:** Switch between **Preview** and **Source** above, or use the table of contents to jump between sections.

---

## Features & Checklist

- [x] GitHub Flavored Markdown (tables, task lists, strikethrough)
- [x] Lazy-loaded parser (\`marked\`) + \`DOMPurify\` XSS sanitization
- [x] Syntax-highlighted code blocks with one-click Copy
- [x] Nested lists & anchor table of contents
  - [x] Level 2 nested task
  - [ ] Optional future extension
- [x] Live Split Editor with \`Cmd/Ctrl + V\` image upload

## Storage Architecture

| Storage | Default For | Max Size | Retention |
| :--- | :--- | ---: | :--- |
| Oracle Object Storage | Screenshots (\`.png\`, \`.jpg\`, \`.webp\`) | 50 MB | 30 days (or Pinned) |
| Local SSD | Videos, OBS Replays, Notes, Archives | 2 GB | 30 days (or Custom) |
| SQLite WAL | Metadata, Blobs, Analytics, Tokens | — | Daily \`VACUUM INTO\` |

## Code Examples

### Go Streaming Handler

\`\`\`go
package main

import (
\t"fmt"
\t"net/http"
)

// Claudy health endpoint
func handleHealth(w http.ResponseWriter, r *http.Request) {
\tw.Header().Set("Content-Type", "application/json")
\tfmt.Fprintln(w, \`{"status":"ok","app":"claudy"}\`)
}
\`\`\`

### TypeScript Upload Client

\`\`\`typescript
export async function uploadFile(url: string, token: string, file: File) {
  const body = new FormData();
  body.append('file', file);
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'X-Upload-Token': token },
    body,
  });
  return res.json();
}
\`\`\`

### Shell Deployment

\`\`\`bash
# Build Svelte 5 locally & deploy to any Linux VPS
bash deploy.sh /path/to/ssh.key files.example.com
\`\`\`

## Architecture Diagram (Mermaid)

\`\`\`mermaid
flowchart LR
  Client[MacShot / OBS / Browser] --> Caddy[Caddy HTTPS]
  Caddy --> Claudy[Claudy Go API]
  Claudy -->|Images| OCI[Oracle Object Storage]
  Claudy -->|Videos & Files| SSD[Local SSD 30GB]
  Claudy --> DB[(SQLite WAL)]
\`\`\`

## Math Formulas (KaTeX)

Inline formula: $E = mc^2$ and complexity $\\mathcal{O}(n \\log n)$, while currency like $50 and $20 stays untouched.

$$
\\int_{-\\infty}^{\\infty} e^{-x^2}\\,dx = \\sqrt{\\pi}
$$

## Links & Media

Visit [Claudy Admin](/) or check external docs on [GitHub](https://github.com).

![Claudy Dashboard Preview](${base}/K8xT2mQp4nWs.png)
`;

  return [
    {
      id: 'Md9xK2pL4qRs',
      bucket: 'files',
      filename: 'Md9xK2pL4qRs.md',
      ext: 'md',
      kind: 'code',
      original_name: 'claudy-markdown-guide.md',
      mime_type: 'text/plain; charset=utf-8',
      size: demoMarkdown.length,
      uploaded_at: daysAgo(0.05),
      expires_at: undefined,
      storage_type: 'local',
      storage_path: 'files/Md9xK2pL4qRs.md',
      pinned: true,
      language: 'markdown',
      is_note: true,
      views: 54,
      downloads: 14,
      url: `${base}/Md9xK2pL4qRs.md`,
      raw_url: `${base}/Md9xK2pL4qRs.md`,
      view_url: `${base}/Md9xK2pL4qRs`,
      textContent: demoMarkdown,
    },
    {
      id: 'K8xT2mQp4nWs',
      bucket: 'screenshots',
      filename: 'K8xT2mQp4nWs.png',
      ext: 'png',
      kind: 'image',
      original_name: 'macshot-claudy-dashboard.png',
      mime_type: 'image/png',
      size: 1_482_910,
      uploaded_at: daysAgo(0.1),
      expires_at: undefined,
      storage_type: 'oci',
      storage_path: 'screenshots/K8xT2mQp4nWs.png',
      pinned: true,
      width: 2560,
      height: 1440,
      is_note: false,
      views: 42,
      downloads: 18,
      url: `${base}/K8xT2mQp4nWs.png`,
      raw_url: `${base}/K8xT2mQp4nWs.png`,
      view_url: `${base}/K8xT2mQp4nWs`,
      accent: '#18181b|#27272a',
    },
    {
      id: 'b7Nk9wRp2xFv',
      bucket: 'videos',
      filename: 'b7Nk9wRp2xFv.mp4',
      ext: 'mp4',
      kind: 'video',
      original_name: 'obs-replay-clutch-60fps.mp4',
      mime_type: 'video/mp4',
      size: 184_520_112,
      uploaded_at: daysAgo(0.5),
      expires_at: daysFromNow(29),
      storage_type: 'local',
      storage_path: 'videos/b7Nk9wRp2xFv.mp4',
      pinned: false,
      duration_ms: 42000,
      is_note: false,
      views: 31,
      downloads: 9,
      url: `${base}/b7Nk9wRp2xFv.mp4`,
      raw_url: `${base}/b7Nk9wRp2xFv.mp4`,
      view_url: `${base}/b7Nk9wRp2xFv`,
      accent: '#09090b|#1e1b4b',
    },
    {
      id: 'f9Kd3xWq7mAb',
      bucket: 'files',
      filename: 'f9Kd3xWq7mAb.go',
      ext: 'go',
      kind: 'code',
      original_name: 'stream_handler.go',
      mime_type: 'text/plain; charset=utf-8',
      size: 612,
      uploaded_at: daysAgo(1),
      expires_at: daysFromNow(29),
      storage_type: 'local',
      storage_path: 'files/f9Kd3xWq7mAb.go',
      pinned: true,
      language: 'go',
      is_note: true,
      views: 19,
      downloads: 5,
      url: `${base}/f9Kd3xWq7mAb.go`,
      raw_url: `${base}/f9Kd3xWq7mAb.go`,
      view_url: `${base}/f9Kd3xWq7mAb`,
      textContent: `package main\n\nimport (\n\t"fmt"\n\t"net/http"\n)\n\n// Claudy 2.0 minimal health endpoint\nfunc healthHandler(w http.ResponseWriter, r *http.Request) {\n\tw.Header().Set("Content-Type", "application/json")\n\tfmt.Fprintln(w, \`{"status":"ok","app":"claudy"}\`)\n}\n`,
    },
    {
      id: 'a4Xm2jTz8kLp',
      bucket: 'files',
      filename: 'a4Xm2jTz8kLp.zip',
      ext: 'zip',
      kind: 'archive',
      original_name: 'release-bundle-v2.zip',
      mime_type: 'application/zip',
      size: 48_920_000,
      uploaded_at: daysAgo(3),
      expires_at: daysFromNow(27),
      storage_type: 'local',
      storage_path: 'files/a4Xm2jTz8kLp.zip',
      pinned: false,
      is_note: false,
      views: 11,
      downloads: 7,
      url: `${base}/a4Xm2jTz8kLp.zip`,
      raw_url: `${base}/a4Xm2jTz8kLp.zip`,
      view_url: `${base}/a4Xm2jTz8kLp`,
    },
    {
      id: 'c3D4e5F6g7H8',
      bucket: 'screenshots',
      filename: 'c3D4e5F6g7H8.webp',
      ext: 'webp',
      kind: 'image',
      original_name: 'architecture-diagram-claudy.webp',
      mime_type: 'image/webp',
      size: 628_400,
      uploaded_at: daysAgo(6),
      expires_at: daysFromNow(24),
      storage_type: 'oci',
      storage_path: 'screenshots/c3D4e5F6g7H8.webp',
      pinned: false,
      width: 1920,
      height: 1080,
      is_note: false,
      views: 25,
      downloads: 12,
      url: `${base}/c3D4e5F6g7H8.webp`,
      raw_url: `${base}/c3D4e5F6g7H8.webp`,
      view_url: `${base}/c3D4e5F6g7H8`,
      accent: '#0f172a|#1e293b',
    },
    {
      id: 'm9N8p7Q6r5S4',
      bucket: 'files',
      filename: 'm9N8p7Q6r5S4.pdf',
      ext: 'pdf',
      kind: 'pdf',
      original_name: 'server-architecture-notes.pdf',
      mime_type: 'application/pdf',
      size: 2_840_120,
      uploaded_at: daysAgo(12),
      expires_at: daysFromNow(18),
      storage_type: 'local',
      storage_path: 'files/m9N8p7Q6r5S4.pdf',
      pinned: false,
      is_note: false,
      views: 8,
      downloads: 4,
      url: `${base}/m9N8p7Q6r5S4.pdf`,
      raw_url: `${base}/m9N8p7Q6r5S4.pdf`,
      view_url: `${base}/m9N8p7Q6r5S4`,
    },
  ];
}

function readJSON(req: IncomingMessage): Promise<any> {
  return new Promise((resolve) => {
    let raw = '';
    req.on('data', (c) => (raw += c));
    req.on('end', () => {
      try {
        resolve(JSON.parse(raw || '{}'));
      } catch {
        resolve({});
      }
    });
  });
}

function sendJSON(res: ServerResponse, status: number, data: unknown) {
  res.statusCode = status;
  res.setHeader('Content-Type', 'application/json; charset=utf-8');
  res.end(JSON.stringify(data));
}

function randomBase62(): string {
  const chars = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
  return Array.from({ length: 12 }, () => chars[Math.floor(Math.random() * chars.length)]).join('');
}

export function mockApiPlugin(): Plugin {
  let authenticated = true;
  const csrfToken = 'mock-claudy-csrf';
  let files = initialFiles('http://localhost:5173');
  let tokens = [
    {
      id: 'TokMacShot01',
      name: 'MacShot macOS',
      prefix: 'cld_macsho',
      scopes: 'upload',
      created_at: daysAgo(14),
      last_used_at: daysAgo(0.1),
      revoked: false,
    },
    {
      id: 'TokObsMac002',
      name: 'OBS Replay Buffer',
      prefix: 'cld_obsrep',
      scopes: 'upload',
      created_at: daysAgo(7),
      last_used_at: daysAgo(0.5),
      revoked: false,
    },
  ];
  let backups = [
    { name: 'claudy-20261216-030000.db', size: 184320, created_at: daysAgo(0.3) },
    { name: 'claudy-20261215-030000.db', size: 172032, created_at: daysAgo(1.3) },
  ];

  return {
    name: 'claudy-mock-api',
    configureServer(server) {
      server.middlewares.use(async (req: IncomingMessage, res: ServerResponse, next) => {
        const urlObj = new URL(req.url || '/', 'http://localhost:5173');
        const pathname = urlObj.pathname;
        const method = (req.method || 'GET').toUpperCase();

        // Direct short file /{id}.{ext}
        const directMatch = pathname.match(/^\/([A-Za-z0-9]{12})\.([a-z0-9]{1,12})$/);
        if (directMatch) {
          const item = files.find((f) => f.id === directMatch[1]);
          if (!item) {
            res.statusCode = 404;
            res.end('Not found');
            return;
          }
          if (item.textContent) {
            res.statusCode = 200;
            res.setHeader('Content-Type', 'text/plain; charset=utf-8');
            res.end(item.textContent);
            return;
          }
          const [bg1, bg2] = (item.accent || '#18181b|#27272a').split('|');
          res.statusCode = 200;
          res.setHeader('Content-Type', 'image/svg+xml');
          res.end(makeDemoSVG(item.original_name, `${item.mime_type} · ${item.storage_type.toUpperCase()}`, bg1, bg2));
          return;
        }

        if (!pathname.startsWith('/api')) {
          return next();
        }

        if (pathname === '/api/health') return sendJSON(res, 200, { status: 'ok', app: 'claudy', mode: 'mock' });
        if (pathname === '/api/info') {
          return sendJSON(res, 200, {
            app: 'claudy',
            version: '2.1.0',
            api_version: '2',
            max_file_size: 2 * 1024 ** 3,
            features: ['short_links', 'resumable_uploads', 'deduplication', 'markdown', 'mermaid', 'katex', 'notes'],
          });
        }
        if (pathname === '/api/setup/status') {
          const referer = req.headers.referer || '';
          const needed = referer.includes('/setup') || referer.includes('setup=1');
          return sendJSON(res, 200, { needed });
        }
        if (pathname === '/api/setup/oci/discover' && method === 'POST') {
          return sendJSON(res, 200, {
            ok: true,
            namespace: 'demo-namespace',
            region: 'eu-frankfurt-1',
            compartments: [{ id: 'ocid1.compartment.oc1..demo', name: 'root (tenancy)' }],
            buckets: [
              { name: 'screenshots', namespace: 'demo-namespace', compartment_id: 'ocid1.compartment.oc1..demo' },
              { name: 'videos', namespace: 'demo-namespace', compartment_id: 'ocid1.compartment.oc1..demo' },
            ],
            warnings: [],
          });
        }
        if (pathname === '/api/setup/oci/test' && method === 'POST') {
          return sendJSON(res, 200, { ok: true, namespace: 'demo-namespace', region: 'eu-frankfurt-1', can_read: true, can_write: true });
        }
        if (pathname === '/api/setup/complete' && method === 'POST') {
          authenticated = true;
          return sendJSON(res, 200, {
            completed: true,
            authenticated: true,
            csrf_token: csrfToken,
            upload_token: 'cld_demo_initial_upload_token_123456',
          });
        }
        if (pathname === '/api/admin/storage' && method === 'GET') {
          return sendJSON(res, 200, {
            mode: 'hybrid',
            oci_connected: true,
            oci_auth_mode: 'instance_principal',
            oci_namespace: 'demo-namespace',
            oci_region: 'eu-frankfurt-1',
            oci_compartment_ocid: '',
            oci_screenshots_bucket: 'screenshots',
            oci_videos_bucket: 'videos',
            oci_files_bucket: 'screenshots',
            oci_lifecycle_warn: false,
            local_dir: '/var/lib/claudy/files',
            local_limit_bytes: 30 * 1024 ** 3,
            min_free_disk: 5 * 1024 ** 3,
            routing: { images: 'auto', videos: 'auto', files: 'auto' },
            usage: { local_count: 4, local_physical_bytes: 236_893_000, oci_count: 2, oci_physical_bytes: 2_111_310 },
          });
        }
        if (pathname === '/api/admin/storage' && method === 'PATCH') {
          const body = await readJSON(req);
          return sendJSON(res, 200, { mode: body.mode || 'hybrid', routing: { images: body.routing_images || 'auto', videos: body.routing_videos || 'auto', files: body.routing_files || 'auto' } });
        }
        if (pathname === '/api/auth/me') return sendJSON(res, 200, { authenticated, csrf_token: authenticated ? csrfToken : undefined });
        if (pathname === '/api/auth/login' && method === 'POST') {
          authenticated = true;
          return sendJSON(res, 200, { authenticated: true, csrf_token: csrfToken });
        }
        if (pathname === '/api/auth/logout' && method === 'POST') {
          authenticated = false;
          return sendJSON(res, 200, { authenticated: false });
        }

        const pubText = pathname.match(/^\/api\/files\/([A-Za-z0-9]+)\/text$/);
        if (pubText) {
          const f = files.find((x) => x.id === pubText[1]);
          if (!f) return sendJSON(res, 404, { error: 'Not found' });
          res.statusCode = 200;
          res.setHeader('Content-Type', 'text/plain; charset=utf-8');
          res.end(f.textContent || '// Empty preview');
          return;
        }
        const pubMeta = pathname.match(/^\/api\/files\/([A-Za-z0-9]+)$/);
        if (pubMeta) {
          const f = files.find((x) => x.id === pubMeta[1]);
          return f ? sendJSON(res, 200, f) : sendJSON(res, 404, { error: 'File not found' });
        }

        if (!authenticated) return sendJSON(res, 401, { error: 'Unauthorized' });

        if (pathname === '/api/admin/files' && method === 'GET') {
          const q = (urlObj.searchParams.get('q') || '').toLowerCase();
          const kind = urlObj.searchParams.get('kind') || 'all';
          const storage = urlObj.searchParams.get('storage') || 'all';
          const pinnedOnly = urlObj.searchParams.get('pinned') === '1';
          const filtered = files.filter((f) => {
            if (q && !f.original_name.toLowerCase().includes(q) && !f.id.toLowerCase().includes(q)) return false;
            if (kind === 'note' && !f.is_note) return false;
            else if (kind !== 'all' && kind !== 'note' && f.kind !== kind) return false;
            if (storage !== 'all' && f.storage_type !== storage) return false;
            if (pinnedOnly && !f.pinned) return false;
            return true;
          });
          return sendJSON(res, 200, { files: filtered, total: filtered.length });
        }

        if (pathname === '/api/admin/notes' && method === 'POST') {
          const body = await readJSON(req);
          const id = randomBase62();
          const ext =
            body.language === 'markdown'
              ? 'md'
              : body.language === 'go'
                ? 'go'
                : body.language === 'json'
                  ? 'json'
                  : 'txt';
          const created: MockFile = {
            id,
            bucket: 'files',
            filename: `${id}.${ext}`,
            ext,
            kind: body.language && body.language !== 'plaintext' ? 'code' : 'text',
            original_name: body.title || `note.${ext}`,
            mime_type: 'text/plain; charset=utf-8',
            size: (body.content || '').length,
            uploaded_at: new Date().toISOString(),
            expires_at: body.retention_days > 0 ? daysFromNow(body.retention_days) : undefined,
            storage_type: 'local',
            storage_path: `files/${id}.${ext}`,
            pinned: !!body.pinned,
            language: body.language || 'plaintext',
            is_note: true,
            views: 0,
            downloads: 0,
            url: `http://localhost:5173/${id}.${ext}`,
            raw_url: `http://localhost:5173/${id}.${ext}`,
            view_url: `http://localhost:5173/${id}`,
            textContent: body.content || '',
          };
          files = [created, ...files];
          return sendJSON(res, 201, created);
        }

        if (pathname === '/api/admin/upload' && method === 'POST') {
          let bytes = 0;
          req.on('data', (c: Buffer) => (bytes += c.length));
          req.on('end', () => {
            const id = randomBase62();
            const created: MockFile = {
              id,
              bucket: 'screenshots',
              filename: `${id}.png`,
              ext: 'png',
              kind: 'image',
              original_name: `uploaded-${files.length + 1}.png`,
              mime_type: 'image/png',
              size: Math.max(bytes, 245_000),
              uploaded_at: new Date().toISOString(),
              expires_at: daysFromNow(30),
              storage_type: 'oci',
              storage_path: `screenshots/${id}.png`,
              pinned: false,
              is_note: false,
              views: 0,
              downloads: 0,
              url: `http://localhost:5173/${id}.png`,
              raw_url: `http://localhost:5173/${id}.png`,
              view_url: `http://localhost:5173/${id}`,
              accent: '#18181b|#27272a',
            };
            files = [created, ...files];
            sendJSON(res, 200, created);
          });
          return;
        }

        const patchFile = pathname.match(/^\/api\/admin\/files\/([A-Za-z0-9]+)$/);
        if (patchFile && method === 'PATCH') {
          const body = await readJSON(req);
          files = files.map((f) => {
            if (f.id !== patchFile[1]) return f;
            return {
              ...f,
              original_name: body.original_name ?? f.original_name,
              pinned: body.pinned ?? f.pinned,
              expires_at:
                body.retention_days === 0
                  ? undefined
                  : body.retention_days > 0
                    ? daysFromNow(body.retention_days)
                    : f.expires_at,
            };
          });
          const updated = files.find((f) => f.id === patchFile[1]);
          return updated ? sendJSON(res, 200, updated) : sendJSON(res, 404, { error: 'Not found' });
        }

        if (patchFile && method === 'DELETE') {
          files = files.filter((f) => f.id !== patchFile[1]);
          return sendJSON(res, 200, { deleted: true, id: patchFile[1] });
        }

        const moveFile = pathname.match(/^\/api\/admin\/files\/([A-Za-z0-9]+)\/move$/);
        if (moveFile && method === 'POST') {
          const body = await readJSON(req);
          files = files.map((f) => (f.id === moveFile[1] ? { ...f, storage_type: body.target } : f));
          const updated = files.find((f) => f.id === moveFile[1]);
          return updated ? sendJSON(res, 200, updated) : sendJSON(res, 404, { error: 'Not found' });
        }

        if (pathname === '/api/admin/files/bulk' && method === 'POST') {
          const body = await readJSON(req);
          const idSet = new Set(body.ids || []);
          if (body.action === 'delete') files = files.filter((f) => !idSet.has(f.id));
          if (body.action === 'pin') files = files.map((f) => (idSet.has(f.id) ? { ...f, pinned: true } : f));
          if (body.action === 'unpin') files = files.map((f) => (idSet.has(f.id) ? { ...f, pinned: false } : f));
          return sendJSON(res, 200, { affected: idSet.size });
        }

        if (pathname === '/api/admin/stats') {
          const local = files.filter((f) => f.storage_type === 'local');
          const oci = files.filter((f) => f.storage_type === 'oci');
          const localBytes = local.reduce((a, b) => a + b.size, 0);
          const ociBytes = oci.reduce((a, b) => a + b.size, 0);
          const byKind: Record<string, number> = {};
          const byKindBytes: Record<string, number> = {};
          for (const f of files) {
            byKind[f.kind] = (byKind[f.kind] || 0) + 1;
            byKindBytes[f.kind] = (byKindBytes[f.kind] || 0) + f.size;
          }
          return sendJSON(res, 200, {
            storage: {
              local_bytes: localBytes,
              local_physical_bytes: localBytes,
              local_count: local.length,
              local_limit_bytes: 30 * 1024 ** 3,
              min_free_disk: 5 * 1024 ** 3,
              oci_bytes: ociBytes,
              oci_physical_bytes: ociBytes,
              oci_count: oci.length,
              oci_enabled: true,
              oci_lifecycle_warn: false,
              total_bytes: localBytes + ociBytes,
              total_physical_bytes: localBytes + ociBytes,
              total_count: files.length,
              thumb_bytes: 185_000,
              pinned_bytes: files.filter((f) => f.pinned).reduce((a, b) => a + b.size, 0),
              pinned_count: files.filter((f) => f.pinned).length,
              expiring_soon_bytes: 0,
              expiring_soon_count: 0,
              temp_upload_bytes: 0,
              by_kind: byKind,
              by_kind_bytes: byKindBytes,
              retention_days: 30,
              max_image_bytes: 50 * 1024 ** 2,
              max_video_bytes: 2 * 1024 ** 3,
              max_file_bytes: 2 * 1024 ** 3,
              chunk_size_bytes: 8 * 1024 ** 2,
            },
            system: {
              cpu_percent: +(4.5 + Math.random() * 5).toFixed(1),
              cpu_cores: 2,
              mem_total_bytes: 951 * 1024 ** 2,
              mem_used_bytes: 388 * 1024 ** 2,
              mem_avail_bytes: 563 * 1024 ** 2,
              mem_percent: 40.8,
              go_alloc_bytes: 9.8 * 1024 ** 2,
              disk_total_bytes: 45 * 1024 ** 3,
              disk_free_bytes: 42 * 1024 ** 3,
              disk_used_bytes: 3 * 1024 ** 3,
              uptime_seconds: 172800,
            },
            alert: null,
            active_uploads: 0,
          });
        }

        if (pathname === '/api/admin/analytics') {
          const now = Math.floor(Date.now() / 1000);
          const series = Array.from({ length: 18 }, (_, i) => ({
            bucket_ts: now - (18 - i) * 3600,
            bytes_in: Math.round((8 + Math.random() * 45) * 1024 ** 2),
            bytes_out: Math.round((15 + Math.random() * 95) * 1024 ** 2),
            uploads: Math.floor(1 + Math.random() * 4),
            downloads: Math.floor(3 + Math.random() * 14),
            views: Math.floor(5 + Math.random() * 22),
            errors: 0,
            local_bytes: 236 * 1024 ** 2,
            oci_bytes: 2.1 * 1024 ** 2,
          }));
          return sendJSON(res, 200, {
            range: urlObj.searchParams.get('range') || '24h',
            series,
            top: [...files].sort((a, b) => b.views - a.views).slice(0, 5),
            storage: {
              local_physical_bytes: 236_893_000,
              oci_physical_bytes: 2_111_310,
              total_bytes: 239_004_310,
              thumb_bytes: 185_000,
              pinned_count: 2,
              pinned_bytes: 1_483_522,
              expiring_soon_count: 0,
              expiring_soon_bytes: 0,
              temp_upload_bytes: 0,
              by_kind: { image: 2, video: 1, code: 1, archive: 1, pdf: 1 },
              by_kind_bytes: { image: 2111310, video: 184520112, code: 612, archive: 48920000, pdf: 2840120 },
            },
            system: {
              cpu_percent: 5.4,
              cpu_cores: 2,
              mem_total_bytes: 951 * 1024 ** 2,
              mem_used_bytes: 388 * 1024 ** 2,
              mem_avail_bytes: 563 * 1024 ** 2,
              mem_percent: 40.8,
              go_alloc_bytes: 9.8 * 1024 ** 2,
              disk_total_bytes: 45 * 1024 ** 3,
              disk_free_bytes: 42 * 1024 ** 3,
              disk_used_bytes: 3 * 1024 ** 3,
              uptime_seconds: 172800,
            },
            note: 'Preview mock data — in production reflects bytes observed directly by Claudy Go API.',
          });
        }

        if (pathname === '/api/admin/tokens' && method === 'GET') return sendJSON(res, 200, { tokens });
        if (pathname === '/api/admin/tokens' && method === 'POST') {
          const body = await readJSON(req);
          const tok = {
            id: randomBase62(),
            name: body.name || 'New Token',
            prefix: 'cld_previe',
            scopes: body.scopes || 'upload',
            created_at: new Date().toISOString(),
            revoked: false,
          };
          tokens = [tok, ...tokens];
          return sendJSON(res, 201, { token: tok, secret: `cld_${randomBase62()}${randomBase62()}` });
        }
        const delTok = pathname.match(/^\/api\/admin\/tokens\/([A-Za-z0-9]+)$/);
        if (delTok && method === 'DELETE') {
          tokens = tokens.map((t) => (t.id === delTok[1] ? { ...t, revoked: true } : t));
          return sendJSON(res, 200, { revoked: true });
        }

        if (pathname === '/api/admin/backups' && method === 'GET') return sendJSON(res, 200, { backups });
        if (pathname === '/api/admin/backups' && method === 'POST') {
          const b = { name: `claudy-${Date.now()}.db`, size: 192512, created_at: new Date().toISOString() };
          backups = [b, ...backups];
          return sendJSON(res, 201, b);
        }
        if (pathname === '/api/admin/sync' && method === 'POST') return sendJSON(res, 200, { added: 0 });

        return sendJSON(res, 404, { error: 'API endpoint not found' });
      });
    },
  };
}
