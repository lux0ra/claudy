const SHARE_CACHE = 'claudy-share-target-v1';
const MAX_SHARED_FILES = 20;
const MAX_SHARED_TOTAL_BYTES = 200 * 1024 * 1024;

self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  if (
    event.request.method === 'POST' &&
    url.origin === self.location.origin &&
    url.pathname === '/share-target'
  ) {
    event.respondWith(
      (async () => {
        try {
          const formData = await event.request.formData();
          const files = formData
            .getAll('files')
            .filter((v) => v instanceof File)
            .slice(0, MAX_SHARED_FILES);
          const cache = await caches.open(SHARE_CACHE);
          let totalBytes = 0;
          for (let i = 0; i < files.length; i++) {
            const file = files[i];
            if (totalBytes + file.size > MAX_SHARED_TOTAL_BYTES) break;
            totalBytes += file.size;
            const key = `/__shared/${Date.now()}-${i}-${encodeURIComponent(file.name)}`;
            await cache.put(
              key,
              new Response(file, {
                headers: {
                  'Content-Type': file.type || 'application/octet-stream',
                  'X-File-Name': encodeURIComponent(file.name),
                },
              })
            );
          }
        } catch {
          // ignore malformed share payloads
        }
        return Response.redirect('/?shared=1', 303);
      })()
    );
  }
});
