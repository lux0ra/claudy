import test from 'node:test';
import assert from 'node:assert/strict';
import { generateQR, qrToSvgPath, qrToSvgString } from '../src/lib/qr.ts';

test('generateQR builds valid Version 1..10 matrices with finder patterns', () => {
  const short = generateQR('https://cdn.luxora.lol/AbCdEf123456');
  assert.equal(short.version, 3);
  assert.equal(short.size, 29);
  assert.equal(short.modules.length, 29 * 29);
  // Top-left 7x7 finder corners must be dark, separator must be light
  assert.equal(short.modules[0], 1);
  assert.equal(short.modules[6], 1);
  assert.equal(short.modules[7], 0);
  // Dark module at (size-8, 8)
  assert.equal(short.modules[(short.size - 8) * short.size + 8], 1);

  const longer = generateQR('https://cdn.luxora.lol/s/' + 'a'.repeat(120));
  assert.ok(longer.version >= 7 && longer.version <= 10);

  const { viewBox, path } = qrToSvgPath(short, 4);
  assert.equal(viewBox, '0 0 37 37');
  assert.ok(path.startsWith('M4,4h1v1h-1z'));

  const svg = qrToSvgString('https://cdn.luxora.lol/test');
  assert.ok(svg.includes('<svg') && svg.includes('#ffffff') && svg.includes('#000000'));
});
