import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { api } from '../src/lib/api.ts';

const win = new Window({ url: 'https://files.example.com/' });
Object.assign(globalThis, { window: win, document: win.document });

test('native ZIP reports JSON error without navigating or retaining a frame', async () => {
  win.HTMLFormElement.prototype.submit = function () {
    const frame = win.document.querySelector('iframe')!;
    assert.equal(this.target, frame.name);
    // happy-dom does not navigate form targets. Supply the returned document.
    Object.defineProperty(frame, 'contentDocument', { value: {
      URL: this.action, body: { textContent: '{"error":"Expired session"}' },
    } });
    frame.dispatchEvent(new win.Event('load'));
  };
  await assert.rejects(api.downloadZip(['abc']), /Expired session/);
  assert.equal(win.document.querySelector('iframe,form'), null);
});

test('native ZIP releases temporary DOM after attachment headers', async () => {
  win.HTMLFormElement.prototype.submit = function () {
    win.document.cookie = this.target + '=1; Path=/';
  };
  await api.downloadZip(['abc']);
  assert.equal(win.document.querySelector('iframe,form'), null);
  assert.equal(win.document.cookie, '');
});

test('stream errors abort the file writer and HTTP errors never open it', async () => {
  let opened = false, aborted = false;
  win.showSaveFilePicker = async () => ({
    createWritable: async () => {
      opened = true;
      return new WritableStream({ abort() { aborted = true; } });
    },
  });
  globalThis.fetch = async () => Response.json({ error: 'Offline' }, { status: 502 });
  await assert.rejects(api.downloadZip(['abc']), /Offline/);
  assert.equal(opened, false);
  globalThis.fetch = async () => new Response(new ReadableStream({
    pull(controller) { controller.error(new Error('Interrupted')); },
  }), { headers: { 'Content-Type': 'application/zip' } });
  await assert.rejects(api.downloadZip(['abc']), /Interrupted/);
  assert.equal(aborted, true);
});
