import test from 'node:test';
import assert from 'node:assert/strict';
import { OLED_DARK_PALETTE, loadAppearance } from '../src/lib/appearance.ts';

test('OLED dark palette matches specification', () => {
  assert.deepEqual(OLED_DARK_PALETTE, {
    bg: '#000000',
    card: '#090909',
    border: '#1B1B1B',
  });
});

test('loadAppearance defaults safely when localStorage is unavailable', () => {
  assert.deepEqual(loadAppearance(), { mode: 'system', preset: 'default' });
});
