const SHARE_CACHE = 'claudy-share-target-v1';

self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  if (event.request.method === 'POST' && url.pathname === '/share-target') {
    event.respondWith(
      (async () => {
        try {
          const formData = await event.request.formData();
          const files = formData.getAll('files').filter((v) => v instanceof File);
          const cache = await caches.open(SHARE_CACHE);
          const manifest = [];
          for (let i = 0; i < files.length; i++) {
            const file = files[i];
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
            manifest.push(key);
          }
          await cache.put('/__shared/manifest.json', new Response(JSON.stringify(manifest)));
        } catch {
          // ignore malformed share payloads
        }
        return Response.redirect('/?shared=1', 303);
      })()
    );
  }
});
