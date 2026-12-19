import test from 'node:test';
import assert from 'node:assert/strict';
import { api } from '../src/lib/api.ts';

test('resumable upload aborts when 409 conflicts make no forward progress', async () => {
  const origFetch = globalThis.fetch;
  const origPerf = globalThis.performance;
  let patchCount = 0;

  globalThis.document = { cookie: 'claudy_csrf=test-csrf' } as unknown as Document;
  globalThis.fetch = (async (input: string | URL, init?: RequestInit) => {
    const url = String(input);
    if (url === '/api/uploads' && init?.method === 'POST') {
      return new Response(JSON.stringify({ id: 'sess1', chunk_size: 4 * 1024 * 1024, offset: 0 }), {
        status: 201,
        headers: { 'Content-Type': 'application/json' },
      });
    }
    if (url === '/api/uploads/sess1' && init?.method === 'PATCH') {
      patchCount++;
      // Server repeatedly responds 409 with offset=0 (no forward progress).
      return new Response(JSON.stringify({ error: 'offset mismatch' }), {
        status: 409,
        headers: { 'Upload-Offset': '0', 'Content-Type': 'application/json' },
      });
    }
    return new Response('{}', { status: 200 });
  }) as typeof fetch;

  try {
    const bigFile = new File([new Uint8Array(9 * 1024 * 1024)], 'big.bin');
    const handle = api.uploadSmart(bigFile, {});
    await assert.rejects(handle.promise, /Upload stalled/);
    assert.equal(patchCount, 5);
  } finally {
    globalThis.fetch = origFetch;
    globalThis.performance = origPerf;
  }
});

test('resumable upload deletes server session after terminal chunk failure (M-06)', async () => {
  const origFetch = globalThis.fetch;
  let patchCount = 0;
  let deleteCalled = false;

  globalThis.document = { cookie: 'claudy_csrf=test-csrf' } as unknown as Document;
  globalThis.fetch = (async (input: string | URL, init?: RequestInit) => {
    const url = String(input);
    if (url === '/api/uploads' && init?.method === 'POST') {
      return new Response(JSON.stringify({ id: 'sess-fail', chunk_size: 4 * 1024 * 1024, offset: 0 }), {
        status: 201,
        headers: { 'Content-Type': 'application/json' },
      });
    }
    if (url === '/api/uploads/sess-fail' && init?.method === 'PATCH') {
      patchCount++;
      return new Response(JSON.stringify({ error: 'disk error' }), {
        status: 500,
        headers: { 'Content-Type': 'application/json' },
      });
    }
    if (url === '/api/uploads/sess-fail' && init?.method === 'DELETE') {
      deleteCalled = true;
      return new Response(null, { status: 204 });
    }
    return new Response('{}', { status: 200 });
  }) as typeof fetch;

  try {
    const bigFile = new File([new Uint8Array(9 * 1024 * 1024)], 'fail.bin');
    const handle = api.uploadSmart(bigFile, {});
    await assert.rejects(handle.promise, /disk error/);
    assert.equal(patchCount, 3);
    assert.equal(deleteCalled, true);
  } finally {
    globalThis.fetch = origFetch;
  }
});

test('resumable upload cancel during init normalizes AbortError (L-03)', async () => {
  const origFetch = globalThis.fetch;

  globalThis.document = { cookie: 'claudy_csrf=test-csrf' } as unknown as Document;
  globalThis.fetch = ((_input: string | URL, init?: RequestInit) => {
    return new Promise((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => {
        const err = new Error('The operation was aborted.');
        err.name = 'AbortError';
        reject(err);
      });
    });
  }) as typeof fetch;

  try {
    const bigFile = new File([new Uint8Array(9 * 1024 * 1024)], 'abort.bin');
    const handle = api.uploadSmart(bigFile, {});
    handle.cancel();
    await assert.rejects(handle.promise, /Upload cancelled/);
  } finally {
    globalThis.fetch = origFetch;
  }
});
