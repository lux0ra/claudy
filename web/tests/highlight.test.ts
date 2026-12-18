import { test } from 'node:test';
import assert from 'node:assert/strict';
import { highlightCode } from '../src/lib/highlight.ts';

test('multiline tokens have self-contained spans and escaped contents on each viewer line', () => {
  for (const text of ['/* a\n<script>\nb */', '`a\n\n& b`', '"a\nb"']) {
    const lines = highlightCode(text, 'javascript').split('\n');
    assert.equal(lines.length, text.split('\n').length);
    for (const line of lines) {
      assert.match(line, /^<span class="[^"]+">[^<]*<\/span>$/);
    }
  }
  assert.equal(highlightCode('<x>\n&', 'plaintext'), '&lt;x&gt;\n&amp;');
});
