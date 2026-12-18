import { Marked, type Tokens, type TokenizerAndRendererExtension } from 'marked';
import DOMPurify from 'dompurify';
import { highlightCode } from './highlight.ts';

export interface TocItem {
  id: string;
  text: string;
  level: number;
}

export interface MathBlock {
  tex: string;
  display: boolean;
}

export interface RenderedMarkdown {
  html: string;
  toc: TocItem[];
  codeBlocks: string[];
  mermaidBlocks: string[];
  mathBlocks: MathBlock[];
  truncated: boolean;
}

export const MAX_MARKDOWN_RENDER_CHARS = 300_000;
export const MAX_MERMAID_BLOCKS = 20;
export const MAX_MERMAID_CHARS = 10_000;
export const MAX_MATH_BLOCKS = 80;
export const MAX_MATH_CHARS = 1_000;

const SAFE_URL_RE = /^(?:https?:\/\/|mailto:|#|\/(?!\/))/i;

export function isSafeUrl(url: string | null | undefined): boolean {
  if (!url) return false;
  const trimmed = url.trim();
  if (!trimmed) return false;
  return SAFE_URL_RE.test(trimmed);
}

function escapeAttr(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function slugify(text: string): string {
  const base = text
    .toLowerCase()
    .replace(/<[^>]*>/g, '')
    .replace(/[^\p{L}\p{N}\s-]/gu, '')
    .trim()
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-');
  return base || 'section';
}

let purifyInstance: typeof DOMPurify | null = null;
function getPurify(): typeof DOMPurify {
  if (purifyInstance) return purifyInstance;
  const factory = DOMPurify as unknown as ((w: Window) => typeof DOMPurify) & typeof DOMPurify;
  const inst =
    typeof factory.sanitize === 'function' && factory.isSupported ? factory : factory(window);

  inst.addHook('afterSanitizeAttributes', (node) => {
    if (node.tagName === 'A') {
      const href = node.getAttribute('href') || '';
      if (!isSafeUrl(href)) {
        node.removeAttribute('href');
      } else if (/^https?:\/\//i.test(href)) {
        node.setAttribute('target', '_blank');
        node.setAttribute('rel', 'noopener noreferrer nofollow');
      }
    }
    if (node.tagName === 'IMG') {
      const src = node.getAttribute('src') || '';
      if (!isSafeUrl(src)) {
        node.removeAttribute('src');
      } else {
        node.setAttribute('loading', 'lazy');
        node.setAttribute('referrerpolicy', 'no-referrer');
      }
    }
    if (node.tagName === 'INPUT') {
      if (node.getAttribute('type') !== 'checkbox') {
        node.remove();
      } else {
        node.setAttribute('disabled', '');
      }
    }
    if (node.tagName === 'BUTTON') {
      if (!node.hasAttribute('data-copy-idx')) {
        node.remove();
      } else {
        node.setAttribute('type', 'button');
      }
    }
  });
  purifyInstance = inst;
  return inst;
}

export function renderMarkdown(source: string): RenderedMarkdown {
  const purify = getPurify();

  let truncated = false;
  let input = source || '';
  if (input.length > MAX_MARKDOWN_RENDER_CHARS) {
    input = input.slice(0, MAX_MARKDOWN_RENDER_CHARS);
    truncated = true;
  }

  const toc: TocItem[] = [];
  const codeBlocks: string[] = [];
  const mermaidBlocks: string[] = [];
  const mathBlocks: MathBlock[] = [];
  const slugCounts = new Map<string, number>();

  const blockMathExt: TokenizerAndRendererExtension = {
    name: 'blockMath',
    level: 'block',
    start(src: string) {
      return src.indexOf('$$');
    },
    tokenizer(src: string) {
      const m = /^\$\$([\s\S]+?)\$\$(?:\n|$)/.exec(src);
      if (!m) return undefined;
      return {
        type: 'blockMath',
        raw: m[0],
        text: m[1].trim(),
      };
    },
    renderer(token) {
      const tex = (token.text as string) || '';
      if (mathBlocks.length >= MAX_MATH_BLOCKS || tex.length > MAX_MATH_CHARS) {
        return `<div class="md-error">Math formula skipped (complexity limit exceeded)</div>\n`;
      }
      const idx = mathBlocks.length;
      mathBlocks.push({ tex, display: true });
      return `<div class="md-math-block" data-math-idx="${idx}"></div>\n`;
    },
  };

  const inlineMathExt: TokenizerAndRendererExtension = {
    name: 'inlineMath',
    level: 'inline',
    start(src: string) {
      return src.indexOf('$');
    },
    tokenizer(src: string) {
      // Match $expr$ without matching $$ or currency like "$5 and $10"
      const m = /^\$(?!\$|\s)([^$\n]+?)(?<!\s)\$/.exec(src);
      if (!m) return undefined;
      const body = m[1];
      // Avoid matching plain currency numbers like "$50" followed by another "$20"
      if (/^\d+(?:[.,]\d+)?\s/.test(body)) return undefined;
      return {
        type: 'inlineMath',
        raw: m[0],
        text: body.trim(),
      };
    },
    renderer(token) {
      const tex = (token.text as string) || '';
      if (mathBlocks.length >= MAX_MATH_BLOCKS || tex.length > MAX_MATH_CHARS) {
        return `<span class="md-error">[math limit]</span>`;
      }
      const idx = mathBlocks.length;
      mathBlocks.push({ tex, display: false });
      return `<span class="md-math-inline" data-math-idx="${idx}"></span>`;
    },
  };

  const marked = new Marked({
    gfm: true,
    breaks: false,
  });

  marked.use({
    extensions: [blockMathExt, inlineMathExt],
    renderer: {
      heading(this: any, token: Tokens.Heading) {
        const rendered = this.parser.parseInline(token.tokens);
        const rawText = token.text.replace(/<[^>]*>/g, '').trim();
        const base = slugify(rawText);
        const count = slugCounts.get(base) || 0;
        slugCounts.set(base, count + 1);
        const id = count === 0 ? base : `${base}-${count}`;
        toc.push({ id, text: rawText, level: token.depth });
        return `<h${token.depth} id="${escapeAttr(id)}"><a class="md-anchor" href="#${escapeAttr(id)}">${rendered}</a></h${token.depth}>\n`;
      },
      code(token: Tokens.Code) {
        const lang = (token.lang || '').trim().split(/\s+/)[0].toLowerCase();
        if (lang === 'mermaid') {
          if (mermaidBlocks.length >= MAX_MERMAID_BLOCKS || token.text.length > MAX_MERMAID_CHARS) {
            return `<div class="md-error">Mermaid diagram skipped (limit: max ${MAX_MERMAID_BLOCKS} diagrams, ${MAX_MERMAID_CHARS} chars each)</div>\n`;
          }
          const idx = mermaidBlocks.length;
          mermaidBlocks.push(token.text);
          return `<div class="md-mermaid-slot" data-mermaid-idx="${idx}"><span class="text-xs text-muted-foreground">Rendering diagram…</span></div>\n`;
        }
        const idx = codeBlocks.length;
        codeBlocks.push(token.text);
        const highlighted = highlightCode(token.text, lang || 'plaintext');
        const label = escapeAttr(lang || 'text');
        return `<div class="md-code-wrap"><div class="md-code-head"><span class="md-code-lang">${label}</span><button type="button" class="md-code-copy" data-copy-idx="${idx}">Copy</button></div><pre class="md-pre"><code>${highlighted}</code></pre></div>\n`;
      },
      link(this: any, token: Tokens.Link) {
        const text = this.parser.parseInline(token.tokens);
        if (!isSafeUrl(token.href)) {
          return `<span>${text}</span>`;
        }
        const title = token.title ? ` title="${escapeAttr(token.title)}"` : '';
        const ext = /^https?:\/\//i.test(token.href)
          ? ' target="_blank" rel="noopener noreferrer nofollow"'
          : '';
        return `<a href="${escapeAttr(token.href)}"${title}${ext}>${text}</a>`;
      },
      html() {
        return '';
      },
      image(token: Tokens.Image) {
        if (!isSafeUrl(token.href)) {
          return '';
        }
        const alt = escapeAttr(token.text || '');
        const title = token.title ? ` title="${escapeAttr(token.title)}"` : '';
        return `<img src="${escapeAttr(token.href)}" alt="${alt}"${title} loading="lazy" referrerpolicy="no-referrer" />`;
      },
    },
  });

  const rawHtml = marked.parse(input) as string;
  const cleanHtml = purify.sanitize(rawHtml, {
    ALLOWED_TAGS: [
      'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
      'p', 'br', 'hr', 'blockquote', 'pre', 'code',
      'ul', 'ol', 'li', 'dl', 'dt', 'dd',
      'strong', 'b', 'em', 'i', 'del', 's', 'mark', 'sub', 'sup', 'kbd',
      'a', 'img', 'table', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td',
      'div', 'span', 'input', 'button', 'details', 'summary',
    ],
    ALLOWED_ATTR: [
      'id', 'class', 'href', 'title', 'target', 'rel',
      'src', 'alt', 'loading', 'referrerpolicy',
      'type', 'checked', 'disabled', 'align', 'colspan', 'rowspan',
      'data-copy-idx', 'data-mermaid-idx', 'data-math-idx',
    ],
    // These attributes hold renderer-generated array indices, never URLs.
    ADD_URI_SAFE_ATTR: ['data-copy-idx', 'data-mermaid-idx', 'data-math-idx'],
    ALLOWED_URI_REGEXP: SAFE_URL_RE,
    FORBID_TAGS: ['script', 'iframe', 'object', 'embed', 'form', 'style', 'svg', 'math', 'meta', 'link', 'base'],
    ALLOW_DATA_ATTR: false,
  });

  return {
    html: cleanHtml,
    toc,
    codeBlocks,
    mermaidBlocks,
    mathBlocks,
    truncated,
  };
}
