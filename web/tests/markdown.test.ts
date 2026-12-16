import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';

// Provide a real DOM window for DOMPurify in Node tests
const win = new Window({ url: 'https://files.example.com/' });
(globalThis as any).window = win;
(globalThis as any).document = win.document;

const {
  renderMarkdown,
  isSafeUrl,
  MAX_MARKDOWN_RENDER_CHARS,
  MAX_MERMAID_BLOCKS,
  MAX_MATH_BLOCKS,
} = await import('../src/lib/markdown.ts');

describe('Claudy Markdown Renderer & XSS Security', () => {
  it('renders GFM tables, checkboxes, strikethrough, and extracts TOC', () => {
    const md = `# Main Title\n\n## Details\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n- [x] Done\n- [ ] Todo\n\n~~old~~`;
    const res = renderMarkdown(md);

    assert.equal(res.truncated, false);
    assert.equal(res.toc.length, 2);
    assert.equal(res.toc[0].id, 'main-title');
    assert.equal(res.toc[1].id, 'details');
    assert.match(res.html, /<table>/);
    assert.match(res.html, /<th>A<\/th>/);
    assert.match(res.html, /<del>old<\/del>/);
    assert.match(res.html, /type="checkbox"/);
    assert.match(res.html, /disabled/);
  });

  it('highlights code blocks and exposes raw code for copy buttons', () => {
    const md = '```go\npackage main\nfunc main() {}\n```';
    const res = renderMarkdown(md);

    assert.equal(res.codeBlocks.length, 1);
    assert.equal(res.codeBlocks[0], 'package main\nfunc main() {}');
    assert.match(res.html, /class="md-code-lang">go<\/span>/);
    assert.match(res.html, /data-copy-idx="0"/);
    assert.match(res.html, /font-medium">func<\/span>/);
  });

  it('strips scripts, iframes, SVGs, forms, and event handlers (XSS defense)', () => {
    const evil = `
# Safe Heading

<script>alert('xss')</script>
<img src="https://files.example.com/a.png" onerror="alert(1)" />
<iframe src="https://evil.example.com"></iframe>
<svg onload="alert(1)"><circle r="10"/></svg>
<a href="https://example.com" onclick="alert(1)">Click</a>
<form action="https://evil.example.com"><input type="text" /></form>

[Safe External](https://example.com)
`;
    const res = renderMarkdown(evil);

    assert.doesNotMatch(res.html, /<script/i);
    assert.doesNotMatch(res.html, /<iframe/i);
    assert.doesNotMatch(res.html, /<svg/i);
    assert.doesNotMatch(res.html, /<form/i);
    assert.doesNotMatch(res.html, /onerror/i);
    assert.doesNotMatch(res.html, /onload/i);
    assert.doesNotMatch(res.html, /onclick/i);
    assert.doesNotMatch(res.html, /type="text"/i);
    assert.match(res.html, /rel="noopener noreferrer nofollow"/);
    assert.match(res.html, /target="_blank"/);
  });

  it('blocks dangerous URL schemes (javascript:, data:, vbscript:, //)', () => {
    assert.equal(isSafeUrl('https://files.example.com/x.png'), true);
    assert.equal(isSafeUrl('/K8xT2mQp4nWs.png'), true);
    assert.equal(isSafeUrl('#section'), true);
    assert.equal(isSafeUrl('javascript:alert(1)'), false);
    assert.equal(isSafeUrl('JAVASCRIPT:alert(1)'), false);
    assert.equal(isSafeUrl('data:text/html,<script>alert(1)</script>'), false);
    assert.equal(isSafeUrl('vbscript:msgbox(1)'), false);
    assert.equal(isSafeUrl('//evil.example.com/x.js'), false);

    const md = `[bad](javascript:alert(1)) [bad2](data:text/html,hi) ![badimg](javascript:alert(1))`;
    const res = renderMarkdown(md);
    assert.doesNotMatch(res.html, /javascript:/i);
    assert.doesNotMatch(res.html, /data:text\/html/i);
  });

  it('safely truncates huge documents above 300 KB without hanging', () => {
    const huge = '# Section\n\nHello **world**.\n\n'.repeat(15_000); // > 400 KB
    assert.ok(huge.length > MAX_MARKDOWN_RENDER_CHARS);
    const t0 = performance.now();
    const res = renderMarkdown(huge);
    const elapsed = performance.now() - t0;

    assert.equal(res.truncated, true);
    assert.ok(elapsed < 2000, `Expected fast render, took ${elapsed}ms`);
  });

  it('extracts Mermaid diagrams and enforces diagram complexity limits', () => {
    const md = '# Architecture\n\n```mermaid\ngraph LR\n  A[Client] --> B[Claudy]\n```';
    const res = renderMarkdown(md);
    assert.equal(res.mermaidBlocks.length, 1);
    assert.match(res.mermaidBlocks[0], /A\[Client\] --> B\[Claudy\]/);
    assert.match(res.html, /data-mermaid-idx="0"/);

    // Exceeding MAX_MERMAID_BLOCKS caps diagrams safely
    const tooMany = Array.from({ length: MAX_MERMAID_BLOCKS + 5 }, () => '```mermaid\ngraph TD\nA-->B\n```').join('\n\n');
    const capped = renderMarkdown(tooMany);
    assert.equal(capped.mermaidBlocks.length, MAX_MERMAID_BLOCKS);
    assert.match(capped.html, /md-error/);
  });

  it('extracts inline & block KaTeX math without mangling code or currency', () => {
    const md = `Inline $E = mc^2$ and price $50 or $20.\n\n$$\n\\int_0^\\infty e^{-x^2} dx = \\frac{\\sqrt{\\pi}}{2}\n$$\n\n\`$not_math$\``;
    const res = renderMarkdown(md);
    assert.equal(res.mathBlocks.length, 2);
    assert.deepEqual(res.mathBlocks[0], { tex: 'E = mc^2', display: false });
    assert.equal(res.mathBlocks[1].display, true);
    assert.match(res.html, /data-math-idx="0"/);
    assert.match(res.html, /data-math-idx="1"/);
    assert.match(res.html, /\$50 or \$20/);
    assert.match(res.html, /<code>\$not_math\$<\/code>/);

    // Exceeding MAX_MATH_BLOCKS caps formulas safely
    const manyMath = Array.from({ length: MAX_MATH_BLOCKS + 5 }, (_, i) => `$$x_${i}^2$$`).join('\n\n');
    const capped = renderMarkdown(manyMath);
    assert.equal(capped.mathBlocks.length, MAX_MATH_BLOCKS);
    assert.match(capped.html, /md-error/);
  });
});
