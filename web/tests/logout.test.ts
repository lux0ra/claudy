import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { api } from '../src/lib/api.ts';

const win = new Window({ url: 'https://files.example.com/' });
Object.assign(globalThis, { window: win, document: win.document });

test('logout everywhere uses the same CSRF-protected session endpoint', async () => {
  win.document.cookie = 'claudy_csrf=fixture; Path=/';
  const paths: string[] = [];
  globalThis.fetch = async (url, init) => {
    paths.push(String(url));
    assert.equal(init?.method, 'POST');
    assert.equal(new Headers(init?.headers).get('X-CSRF-Token'), 'fixture');
    return Response.json({ authenticated: false });
  };
  await api.logout();
  await api.logout(true);
  assert.deepEqual(paths, ['/api/auth/logout', '/api/auth/logout?everywhere=1']);
});

test('update polling can distinguish an expired session from a restarting server', async () => {
  for (const status of [401, 403, 503]) {
    globalThis.fetch = async () => Response.json({}, { status });
    await assert.rejects(api.getUpdateStatus(), { status });
  }
});
