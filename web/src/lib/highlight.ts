// Lightweight, zero-dependency, XSS-safe client-side syntax highlighter (lazy-loaded on demand).

function escapeHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

const KEYWORDS = new Set([
  'func', 'package', 'import', 'return', 'defer', 'go', 'select', 'case', 'switch', 'default',
  'struct', 'interface', 'type', 'var', 'const', 'for', 'range', 'if', 'else', 'break', 'continue',
  'function', 'let', 'async', 'await', 'export', 'from', 'class', 'extends', 'new', 'try', 'catch',
  'finally', 'throw', 'true', 'false', 'null', 'undefined', 'nil', 'def', 'elif', 'pass', 'with',
  'as', 'lambda', 'yield', 'fn', 'pub', 'mut', 'match', 'impl', 'trait', 'enum', 'use', 'mod',
  'SELECT', 'FROM', 'WHERE', 'INSERT', 'INTO', 'UPDATE', 'DELETE', 'CREATE', 'TABLE', 'INDEX',
  'ORDER', 'BY', 'GROUP', 'LIMIT', 'VALUES', 'SET', 'AND', 'OR', 'NOT', 'NULL', 'PRIMARY', 'KEY',
  'local', 'then', 'end', 'do', 'while', 'elseif', 'repeat', 'until',
]);

export function highlightCode(code: string, language: string): string {
  const escaped = escapeHtml(code);
  if (!language || language === 'plaintext') {
    return escaped;
  }

  // Single-pass tokenizer for comments, strings, numbers, and keywords (strictly on already-escaped text)
  const tokenRe =
    /(\/\/[^\n]*|#[^\n]*|--[^\n]*|\/\*[\s\S]*?\*\/|&quot;(?:\\(?:&quot;|[^&])|[^&\\]|&(?!quot;))*?&quot;|'(?:\\.|[^'\\])*?'|`(?:\\.|[^`\\])*?`|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b)/g;

  return escaped.replace(tokenRe, (tok) => {
    if (tok.startsWith('//') || tok.startsWith('#') || tok.startsWith('--') || tok.startsWith('/*')) {
      return tok.split('\n').map(line => `<span class="text-muted-foreground italic">${line}</span>`).join('\n');
    }
    if (tok.startsWith('&quot;') || tok.startsWith("'") || tok.startsWith('`')) {
      return tok.split('\n').map(line => `<span class="text-emerald-600 dark:text-emerald-400">${line}</span>`).join('\n');
    }
    if (/^\d/.test(tok)) {
      return `<span class="text-amber-600 dark:text-amber-400">${tok}</span>`;
    }
    if (KEYWORDS.has(tok)) {
      return `<span class="text-sky-600 dark:text-sky-400 font-medium">${tok}</span>`;
    }
    return tok;
  });
}

export function detectLanguageFromContent(content: string): string {
  const s = content.trim();
  if (!s) return 'plaintext';
  if ((s.startsWith('{') && s.endsWith('}')) || (s.startsWith('[') && s.endsWith(']'))) {
    try {
      JSON.parse(s);
      return 'json';
    } catch {
      // not json
    }
  }
  if (/^package\s+\w+/m.test(s) && /\bfunc\s+/.test(s)) return 'go';
  if (/^#!\/.*(?:bash|sh|zsh)/m.test(s)) return 'bash';
  if (/\b(?:import|export)\s+.*\bfrom\b|\binterface\s+\w+/.test(s)) return 'typescript';
  if (/\bdef\s+\w+\s*\(|\bimport\s+\w+/.test(s) && /:\s*$/m.test(s)) return 'python';
  if (/\bSELECT\b[\s\S]+\bFROM\b/i.test(s)) return 'sql';
  if (/^\s*<[a-zA-Z!][^>]*>/.test(s)) return 'html';
  if (/\bfn\s+\w+\s*\(|\blet\s+mut\b/.test(s)) return 'rust';
  return 'plaintext';
}
