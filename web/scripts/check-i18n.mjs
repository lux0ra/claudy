import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..');

function loadDict(filePath, exportName) {
  const src = fs.readFileSync(filePath, 'utf8');
  const re = new RegExp(`export\\s+const\\s+${exportName}\\s*(?::[^=]+)?=\\s*`);
  const stripped = src
    .replace(/^import[^\n]*\n/gm, '')
    .replace(re, 'return ')
    .replace(/\bas\s+const\s*;\s*$/, ';');
  // eslint-disable-next-line no-new-func
  return new Function(stripped)();
}

function extractParams(str) {
  const matches = str.match(/\{([a-zA-Z0-9_]+)\}/g) || [];
  return [...new Set(matches.map((m) => m.slice(1, -1)))].sort();
}

function walk(dir, filter) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walk(full, filter));
    } else if (filter(full)) {
      out.push(full);
    }
  }
  return out;
}

// Narrow, explicit technical exceptions for non-translatable literals.
const ALLOWED_ATTR_LITERALS = new Set([
  'https://...',
  'https://files.example.com',
  'https://s3.us-east-1.amazonaws.com',
  'auto',
  'eu-frankfurt-1',
  'AKIA...',
  'ocid1.compartment.oc1..xxxx',
  '30GB',
  'q4-report',
  'N',
  '0',
  '5',
  '∞',
]);

const ALLOWED_TEXT_LITERALS = new Set([
  'Claudy',
  'OLED',
  'MB',
  'GB',
  'SSD',
  'OCI',
  'LOCAL',
  'ZIP',
  'POST',
  'X-Upload-Token',
  'file',
  'MacShot / ShareX',
  'OBS / CLI (curl)',
  'VACUUM INTO',
  'Amazon S3',
  'Cloudflare R2',
  'Oracle S3',
  'Oracle Object Storage (S3)',
  'Oracle OCI (Instance Principal / Config)',
  'Backblaze B2',
  'MinIO',
  'Wasabi',
  'DO Spaces',
  'DigitalOcean Spaces',
  'Hetzner',
  'Hetzner Object Storage',
  'Markdown (.md)',
  'Plain text',
  'Go',
  'TypeScript',
  'JavaScript',
  'Python',
  'Rust',
  'Bash',
  'JSON',
  'YAML',
  'SQL',
  'Lua',
  'HTML',
  'CSS',
  'GitHub',
  'vCPU',
  '1h',
  '1',
  '5',
  '10',
]);

export function findHardcodedStrings(src, rel) {
  const findings = [];
  const attrRe = /\b(placeholder|title|aria-label)=["']([^"'{}]+)["']/g;
  const toastRe = /\b(?:showToast|onToast)\(\s*['"`]([A-Za-z][^'"`]{2,})['"`]/g;

  // Strip <script> and <style> blocks before scanning Svelte markup text nodes.
  const lines = src.split('\n');
  let inScript = false;
  let inStyle = false;

  lines.forEach((line, idx) => {
    const lineNo = idx + 1;

    // Attribute & toast checks run across the whole file
    for (const m of line.matchAll(attrRe)) {
      const val = m[2].trim();
      if (ALLOWED_ATTR_LITERALS.has(val)) continue;
      if (!/[A-Za-z]/.test(val)) continue;
      findings.push(`Hardcoded ${m[1]} in ${rel}:${lineNo}: "${val}"`);
    }
    for (const m of line.matchAll(toastRe)) {
      findings.push(`Hardcoded toast in ${rel}:${lineNo}: "${m[1]}"`);
    }

    if (/<script[\s>]/.test(line)) inScript = true;
    if (/<style[\s>]/.test(line)) inStyle = true;
    const isScriptOrStyle = inScript || inStyle;
    if (/<\/script>/.test(line)) inScript = false;
    if (/<\/style>/.test(line)) inStyle = false;
    if (isScriptOrStyle) return;

    // Remove HTML comments, Svelte tags, and mustache expressions for plain-text detection
    const cleaned = line
      .replace(/<!--.*?-->/g, '')
      .replace(/\{[^}]*\}/g, ' ');
    for (const m of cleaned.matchAll(/>([^<>]+)</g)) {
      const text = m[1].replace(/&[a-z]+;/gi, ' ').trim();
      if (!text || text.length < 2) continue;
      if (ALLOWED_TEXT_LITERALS.has(text)) continue;
      if (/^curl\s+-H/.test(text)) continue;
      if (/github\.com\/lux0ra\/claudy/.test(text)) continue;
      if (/^\{/.test(text) || /^[@#v]\s*$/.test(text)) continue;
      // Only flag text containing Latin words (2+ consecutive letters)
      if (!/[A-Za-z]{2,}/.test(text)) continue;
      findings.push(`Hardcoded text in ${rel}:${lineNo}: "${text}"`);
    }
  });

  return findings;
}

function main() {
  const en = loadDict(path.join(root, 'src/lib/i18n/en.ts'), 'en');
  const ru = loadDict(path.join(root, 'src/lib/i18n/ru.ts'), 'ru');

  const enKeys = Object.keys(en);
  const ruKeys = Object.keys(ru);
  const enSet = new Set(enKeys);
  const ruSet = new Set(ruKeys);

  const errors = [];

  for (const k of enKeys) {
    if (!ruSet.has(k)) errors.push(`Missing key in ru.ts: ${k}`);
  }
  for (const k of ruKeys) {
    if (enSet.has(k)) continue;
    const m = k.match(/^(plural\.[a-zA-Z0-9_]+)\.(few|many)$/);
    if (m && enSet.has(`${m[1]}.one`) && enSet.has(`${m[1]}.other`)) continue;
    errors.push(`Extra key in ru.ts not present in en.ts: ${k}`);
  }
  for (const [k, v] of Object.entries(en)) {
    if (typeof v !== 'string' || v.trim() === '') errors.push(`Empty value in en.ts: ${k}`);
  }
  for (const [k, v] of Object.entries(ru)) {
    if (typeof v !== 'string' || v.trim() === '') errors.push(`Empty value in ru.ts: ${k}`);
  }
  for (const k of enKeys) {
    if (!ruSet.has(k)) continue;
    const ep = extractParams(en[k]).join(',');
    const rp = extractParams(ru[k]).join(',');
    if (ep !== rp) errors.push(`Placeholder mismatch for ${k}: en={${ep}} ru={${rp}}`);
  }

  const pluralBases = new Set();
  for (const k of enKeys) {
    const m = k.match(/^(plural\.[a-zA-Z0-9_]+)\.one$/);
    if (m) pluralBases.add(m[1]);
  }
  for (const base of pluralBases) {
    for (const form of ['one', 'few', 'many', 'other']) {
      if (!ruSet.has(`${base}.${form}`)) {
        errors.push(`Missing Russian plural form in ru.ts: ${base}.${form}`);
      }
    }
  }

  const svelteFiles = walk(path.join(root, 'src'), (f) => f.endsWith('.svelte'));
  let hardcodedCount = 0;
  for (const file of svelteFiles) {
    const rel = path.relative(root, file);
    const src = fs.readFileSync(file, 'utf8');
    const found = findHardcodedStrings(src, rel);
    hardcodedCount += found.length;
    errors.push(...found);
  }

  const srcFiles = walk(
    path.join(root, 'src'),
    (f) => /\.(svelte|ts)$/.test(f) && !f.endsWith('en.ts') && !f.endsWith('ru.ts') && !f.endsWith('core.ts')
  );
  const allSource = srcFiles.map((f) => fs.readFileSync(f, 'utf8')).join('\n');
  const unusedKeys = [];
  for (const k of enKeys) {
    if (k.startsWith('err.')) continue;
    const basePlural = k.match(/^(plural\.[a-zA-Z0-9_]+)\.(one|other)$/)?.[1];
    const needle = basePlural || k;
    if (!allSource.includes(needle)) unusedKeys.push(k);
  }

  if (errors.length > 0) {
    console.error(`i18n check FAILED with ${errors.length} error(s) (hardcoded=${hardcodedCount}, unused=${unusedKeys.length}):`);
    for (const err of errors) console.error(`  - ${err}`);
    process.exit(1);
  }

  console.log(
    `i18n check PASSED: en=${enKeys.length} keys, ru=${ruKeys.length} keys, plurals=${pluralBases.size} bases, hardcoded=${hardcodedCount}, unused=${unusedKeys.length}`
  );
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
