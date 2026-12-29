import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  detectBrowserLocale,
  formatBytesLocalized,
  formatUptimeLocalized,
  interpolate,
  lookupPlural,
  lookupTranslation,
  resolveLocale,
} from '../src/lib/i18n/core.ts';
import { en } from '../src/lib/i18n/en.ts';
import { ru } from '../src/lib/i18n/ru.ts';
import { findHardcodedStrings } from '../scripts/check-i18n.mjs';

describe('i18n core', () => {
  it('interpolates parameters cleanly', () => {
    assert.equal(interpolate('Hello {name}, {count} files', { name: 'luxora', count: 5 }), 'Hello luxora, 5 files');
    assert.equal(interpolate('Keep {missing}', {}), 'Keep {missing}');
  });

  it('falls back to English when a key is missing in target dict', () => {
    const partial = { 'common.save': 'Сохранить' };
    assert.equal(lookupTranslation(partial, en, 'common.save'), 'Сохранить');
    assert.equal(lookupTranslation(partial, en, 'common.cancel'), 'Cancel');
  });

  it('handles Russian plural forms (1, 2, 5, 11, 21, 22, 25)', () => {
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 1), '1 файл');
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 2), '2 файла');
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 5), '5 файлов');
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 11), '11 файлов');
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 21), '21 файл');
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 22), '22 файла');
    assert.equal(lookupPlural('ru', ru, en, 'plural.file', 25), '25 файлов');
  });

  it('handles English plural forms', () => {
    assert.equal(lookupPlural('en', en, en, 'plural.file', 1), '1 file');
    assert.equal(lookupPlural('en', en, en, 'plural.file', 0), '0 files');
    assert.equal(lookupPlural('en', en, en, 'plural.file', 5), '5 files');
  });

  it('detects browser locale with fallback to en', () => {
    assert.equal(detectBrowserLocale(['ru-RU', 'en-US']), 'ru');
    assert.equal(detectBrowserLocale(['en-GB']), 'en');
    assert.equal(detectBrowserLocale(['de-DE', 'ru']), 'ru');
    assert.equal(detectBrowserLocale(['fr-FR']), 'en');
    assert.equal(detectBrowserLocale([]), 'en');
  });

  it('resolves explicit preference over browser locale', () => {
    assert.equal(resolveLocale('en', ['ru-RU']), 'en');
    assert.equal(resolveLocale('ru', ['en-US']), 'ru');
    assert.equal(resolveLocale('system', ['ru-RU']), 'ru');
  });

  it('formats bytes and uptime in both locales', () => {
    assert.match(formatBytesLocalized(1024, 'en'), /KB/);
    assert.match(formatBytesLocalized(1024, 'ru'), /КБ/);
    assert.match(formatUptimeLocalized(90061, 'en'), /d/);
    assert.match(formatUptimeLocalized(90061, 'ru'), /д/);
  });

  it('detects hardcoded Svelte markup text, attributes, and toasts', () => {
    const sample = `<script lang="ts">
      onToast('Saved successfully');
    </script>
    <button aria-label="Close dialog">{t('common.close')}</button>
    <p>Hello world</p>
    <span>vCPU</span>`;
    const hits = findHardcodedStrings(sample, 'Demo.svelte');
    assert.ok(hits.some((h) => h.includes('Hardcoded toast') && h.includes('Saved successfully')));
    assert.ok(hits.some((h) => h.includes('Hardcoded aria-label') && h.includes('Close dialog')));
    assert.ok(hits.some((h) => h.includes('Hardcoded text') && h.includes('Hello world')));
    assert.ok(!hits.some((h) => h.includes('vCPU')));
  });

  it('has EN and RU translations for all new server error codes under err.* prefix', () => {
    const codes = [
      'err.extension_blocked',
      'err.passkey_challenge_expired',
      'err.passkey_invalid',
      'err.url_blocked',
      'err.url_invalid',
      'err.url_fetch_failed',
    ] as const;
    for (const key of codes) {
      assert.ok(en[key] && en[key].length > 0, `missing en[${key}]`);
      assert.ok(ru[key] && ru[key].length > 0, `missing ru[${key}]`);
    }
  });
});
