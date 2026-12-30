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

  // ISO/IEC 18004 Fig. 25: both format-information copies must match bit-for-bit
  for (const sample of [short, longer]) {
    const s = sample.size;
    const m = sample.modules;
    const copy1: number[] = [];
    for (let c = 0; c <= 5; c++) copy1.push(m[8 * s + c]);
    copy1.push(m[8 * s + 7], m[8 * s + 8], m[7 * s + 8]);
    for (let r = 5; r >= 0; r--) copy1.push(m[r * s + 8]);

    const copy2: number[] = [];
    for (let r = s - 1; r >= s - 7; r--) copy2.push(m[r * s + 8]);
    for (let c = s - 8; c < s; c++) copy2.push(m[8 * s + c]);

    assert.deepEqual(copy1, copy2, `format info copies mismatch for v${sample.version}`);
  }
});
