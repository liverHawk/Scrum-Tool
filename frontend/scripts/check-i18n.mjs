// Fails when a string used with the translate pipe / I18n.t() has no Japanese entry, or when a translation
// drops or renames a {placeholder}. Run via `npm run i18n:check` (also part of `make test`).
//
// Limitation: it is regex-based and only sees string-literal keys (`'…' | t`, `t('…')`, and the label tables
// listed below). Keys built by concatenation or template literals are not checked.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

// fileURLToPath (not .pathname) so repo paths with spaces or non-ASCII characters work.
const root = fileURLToPath(new URL('../src/app/', import.meta.url));
const files = [];
(function walk(dir) {
  for (const f of readdirSync(dir)) {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) walk(p);
    else if ((p.endsWith('.ts') || p.endsWith('.html')) && !p.endsWith('.spec.ts') && !/core\/i18n/.test(p)) files.push(p);
  }
})(root);

const Q = String.raw`'((?:[^'\\]|\\.)*)'`;
const used = new Map(); // key -> file
const add = (k, f) => k && !used.has(k.replaceAll("\\'", "'")) && used.set(k.replaceAll("\\'", "'"), f);
for (const f of files) {
  const s = readFileSync(f, 'utf8');
  for (const rx of [new RegExp(Q + String.raw`\s*\|\s*t\b`, 'g'), new RegExp(String.raw`\bt\(\s*` + Q, 'g'),
                    new RegExp(String.raw`\?\s*` + Q + String.raw`\s*:\s*` + Q + String.raw`\s*\)\s*\|\s*t\b`, 'g')]) {
    for (const m of s.matchAll(rx)) { add(m[1], f); add(m[2], f); }
  }
  // label tables whose values are piped in templates
  for (const m of s.matchAll(new RegExp(String.raw`\b(?:label|title)\s*:\s*` + Q, 'g'))) add(m[1], f);
  for (const name of ['ERRORS', 'LINK_LABEL']) {
    const blk = s.match(new RegExp(`const ${name}[\\s\\S]*?\\};`));
    if (blk) for (const m of blk[0].matchAll(new RegExp(String.raw`:\s*` + Q, 'g'))) add(m[1], f);
  }
  const t = s.match(/titleKey = \(\{([\s\S]*?)\}\)/);
  if (t) for (const m of t[1].matchAll(new RegExp(String.raw`:\s*` + Q, 'g'))) add(m[1], f);
}

const ja = readFileSync(join(root, 'core/i18n.ja.ts'), 'utf8');
const dict = new Map();
for (const m of ja.matchAll(/^\s*(?:'((?:[^'\\]|\\.)*)'|([A-Za-z_]+)):\s*\n?\s*'((?:[^'\\]|\\.)*)',?\s*$/gm)) {
  dict.set((m[1] ?? m[2]).replaceAll("\\'", "'"), m[3].replaceAll("\\'", "'"));
}

const ph = (s) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join(',');
const problems = [];
// "EN" / "日本語" are language names, shown as-is.
for (const [k, f] of used) if (!dict.has(k) && !['EN', '日本語'].includes(k)) problems.push(`missing ja: "${k}"  (${f.replace(root, '')})`);
for (const [k, v] of dict) if (ph(k) !== ph(v)) problems.push(`placeholder mismatch: "${k}" -> "${v}"`);
const unused = [...dict.keys()].filter((k) => !used.has(k));

console.log(`i18n: ${used.size} keys used, ${dict.size} translations${unused.length ? `, ${unused.length} unused` : ''}`);
if (unused.length) console.log('  unused (ok if built dynamically):', unused.join(' | '));
if (problems.length) { console.error(problems.join('\n')); process.exit(1); }
