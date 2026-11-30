#!/usr/bin/env node
// WCAG 2.x contrast matrix for the Cully UI. Reads the colour tokens from the stylesheets in
// internal/cully/ui_static (the cascade is emulated: specificity, then file order, like the page), evaluates
// the OKLCH scales (var() and calc() included) and checks every text, icon, border, focus-ring and status pair
// in every theme: Cully light, Cully dark (system dark), Harbor and Graphite, each also with the
// prefers-contrast: more variant. Text pairs need 4.5:1, icons, borders of controls and focus rings 3:1,
// and the surface and border steps must stay visibly apart (separation floors below).
// Usage: node scripts/ui-contrast.js [--all] [--json]
//   exit status 0 when every pair passes, 1 when any fails (so CI can run it); --all prints passes too.
'use strict';
const fs = require('fs');
const path = require('path');
const dir = path.join(__dirname, '..', 'internal', 'cully', 'ui_static');
const FILES = ['style.css', 'polish.css', 'ui-shell.css', 'ui-tasks.css', 'ui-boards.css', 'ui-insight.css'];

// ---- parse: rules { cond, sel, vars, idx } for :root selectors, inside the media queries that matter
let idx = 0;
function parse(css) {
  css = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const out = [];
  function rules(text, cond) {
    let k = 0;
    while (k < text.length) {
      const o = text.indexOf('{', k); if (o < 0) break;
      const sel = text.slice(k, o).trim();
      let d = 0, e = o;
      for (; e < text.length; e++) { if (text[e] === '{') d++; else if (text[e] === '}') { d--; if (d === 0) break; } }
      const body = text.slice(o + 1, e);
      if (sel.startsWith('@media')) {
        if (/prefers-color-scheme:\s*dark/.test(sel)) rules(body, 'dark');
        else if (/prefers-contrast:\s*more/.test(sel)) rules(body, 'hc');
      } else if (!sel.startsWith('@')) {
        for (const one of sel.split(',').map((x) => x.trim())) {
          if (!/^:root(\[data-theme(="\w+")?\]|:not\(\[data-theme="\w+"\]\))?$/.test(one)) continue;
          const vars = {};
          for (const d2 of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);?/g)) vars[d2[1]] = d2[2].trim();
          out.push({ cond, sel: one, vars, idx: idx++ });
        }
      }
      k = e + 1;
    }
  }
  rules(css, '');
  return out;
}
const all = [];
for (const f of FILES) all.push(...parse(fs.readFileSync(path.join(dir, f), 'utf8')));

// the computed custom properties of :root for a theme ('' = Cully), system scheme and contrast preference
function tokens(theme, scheme, hc) {
  const hit = [];
  for (const r of all) {
    if (r.cond === 'dark' && scheme !== 'dark') continue;
    if (r.cond === 'hc' && !hc) continue;
    let spec;
    const m = r.sel.match(/^:root(?:\[data-theme(?:="(\w+)")?\]|:not\(\[data-theme="(\w+)"\]\))?$/);
    if (r.sel === ':root') spec = 1;
    else if (m[2]) { if (theme === m[2]) continue; spec = 2; }
    else if (m[1]) { if (theme !== m[1]) continue; spec = 2; }
    else { if (!theme) continue; spec = 2; }
    hit.push([spec, r.idx, r.vars]);
  }
  hit.sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  const v = {};
  for (const [, , vars] of hit) Object.assign(v, vars);
  return v;
}

// ---- colour maths
function hex(c) {
  c = c.trim();
  let m = c.match(/^#([0-9a-f]{3,8})$/i);
  if (m) { let h = m[1]; if (h.length <= 4) h = [...h].map((x) => x + x).join(''); return [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16), h.length === 8 ? parseInt(h.slice(6), 16) / 255 : 1]; }
  m = c.match(/^rgba?\(([^)]+)\)$/i);
  if (m) { const p = m[1].split(',').map((x) => parseFloat(x)); return [p[0], p[1], p[2], p[3] == null ? 1 : p[3]]; }
  throw new Error('cannot parse colour ' + c);
}
function oklch(L, C, H, a) {
  const h = (H * Math.PI) / 180, A = C * Math.cos(h), B = C * Math.sin(h);
  const l = Math.pow(L + 0.3963377774 * A + 0.2158037573 * B, 3), m = Math.pow(L - 0.1055613458 * A - 0.0638541728 * B, 3), s = Math.pow(L - 0.0894841775 * A - 1.291485548 * B, 3);
  const lin = [4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s, -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s, -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s];
  const g = lin.map((x) => { x = Math.min(1, Math.max(0, x)); return 255 * (x <= 0.0031308 ? 12.92 * x : 1.055 * Math.pow(x, 1 / 2.4) - 0.055); });
  return [...g, a];
}
const over = (fg, bg) => [0, 1, 2].map((i) => fg[i] * fg[3] + bg[i] * (1 - fg[3])).concat(1);
const lum = (c) => { const f = c.slice(0, 3).map((x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); }); return 0.2126 * f[0] + 0.7152 * f[1] + 0.0722 * f[2]; };
const ratio = (a, b) => { const l1 = lum(a), l2 = lum(b); return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05); };
const mix = (a, pa, b) => [0, 1, 2].map((i) => a[i] * pa + b[i] * (1 - pa)).concat(1);
function expand(v, s, depth = 0) { // substitute var(--x) textually, recursively
  if (depth > 12) throw new Error('var loop in ' + s);
  return s.replace(/var\((--[\w-]+)\)/g, (_, n) => { if (v[n] == null) throw new Error('unresolved ' + n); return expand(v, v[n], depth + 1); });
}
function num(expr) { // a number, a percentage or a calc() of them
  expr = expr.trim().replace(/calc\(/g, '(').replace(/(\d)%/g, '($1/100)');
  if (!/^[-+*/(). \d]+$/.test(expr)) throw new Error('cannot evaluate ' + expr);
  return Function('return (' + expr + ')')();
}
function splitTop(s) { const out = []; let d = 0, cur = ''; for (const ch of s) { if (ch === '(') d++; if (ch === ')') d--; if (/\s/.test(ch) && d === 0) { if (cur) out.push(cur); cur = ''; } else cur += ch; } if (cur) out.push(cur); return out; }
function resolve(v, expr) {
  const s = expand(v, expr).trim();
  const m = s.match(/^oklch\((.*)\)$/i);
  if (m) {
    const [body, alpha] = m[1].split(/\s\/\s/);
    const p = splitTop(body);
    return oklch(num(p[0]), num(p[1]), num(p[2]), alpha == null ? 1 : num(alpha));
  }
  return hex(s);
}

// ---- pairs: [label, fg, bg, min]. fg/bg are token names or "#hex".
const T = 4.5, U = 3;
const SURF = ['bg', 'surface', 'surface2', 'raised', 'overlay'];
const PAIRS = [];
const add = (label, f, b, min) => PAIRS.push([label, f, b, min]);
for (const s of SURF) for (const t of ['ink', 'soft', 'faint', 'link']) add(`text: ${t} on ${s}`, t, s, T);
add('text: ink on code-bg', 'ink', 'code-bg', T); add('text: soft on code-bg', 'soft', 'code-bg', T);
for (const s of SURF) add(`icon: n9 muted icon on ${s}`, 'n9', s, 3);
for (const st of ['ok', 'warn', 'bad', 'info']) {
  for (const s of ['bg', 'surface', 'surface2', 'raised', st + '-bg']) add(`status: ${st}-text on ${s}`, st + '-text', s, T);
  for (const s of ['bg', 'surface', 'surface2', 'raised']) add(`status: ${st === 'warn' ? 'warn-mark' : st + '-solid'} (dot, bar) on ${s}`, st === 'warn' ? 'warn-mark' : st + '-solid', s, U);
}
add('status: warn label on warn-solid (amber)', 'warn-on', 'warn-solid', T);
// colour language (ui-shell.css): every state, phase and harness token has a mark (3:1), an ink (4.5:1, also on its own bg) and a fill
for (const st of ['working', 'waiting', 'done', 'failed', 'stopped']) {
  for (const s of ['bg', 'surface', 'surface2', 'raised']) { add(`state: ${st} mark on ${s}`, 'state-' + st, s, U); add(`state: ${st}-ink on ${s}`, 'state-' + st + '-ink', s, T); }
  add(`state: ${st}-ink on ${st}-bg`, 'state-' + st + '-ink', 'state-' + st + '-bg', T);
}
for (const st of ['helper', 'check']) {
  for (const s of ['bg', 'surface', 'raised']) { add(`phase: ${st} mark on ${s}`, 'phase-' + st, s, U); add(`phase: ${st}-ink on ${s}`, 'phase-' + st + '-ink', s, T); }
  add(`phase: ${st}-ink on ${st}-bg`, 'phase-' + st + '-ink', 'phase-' + st + '-bg', T);
}
for (const hn of ['claude', 'codex', 'cursor']) {
  for (const s of ['bg', 'surface', 'raised']) { add(`harness: ${hn} mark on ${s}`, 'harness-' + hn, s, U); add(`harness: ${hn}-ink on ${s}`, 'harness-' + hn + '-ink', s, T); }
  add(`harness: ${hn}-ink on ${hn}-bg`, 'harness-' + hn + '-ink', 'harness-' + hn + '-bg', T);
}
for (let k = 1; k <= 6; k++) for (const s of ['bg', 'surface', 'surface2', 'raised']) add(`chart: series ${k} on ${s}`, 'chart-' + k, s, U);
for (const s of ['bg', 'raised']) add(`chart: sequential top step on ${s}`, 'seq-5', s, U);
// conversation timeline (thread.js): a segment and a dot per turn use the state marks, a segment is a graphic (3:1) on the page, and the current one wears an ink ring
for (const st of ['working', 'done', 'failed', 'stopped']) for (const s of ['bg', 'surface', 'surface2', 'raised']) add(`thread: ${st} turn segment/dot on ${s}`, 'state-' + st, s, U);
for (const s of ['bg', 'surface', 'raised']) { add(`thread: unknown turn segment (faint) on ${s}`, 'faint', s, U); add(`thread: current-turn ring (ink) on ${s}`, 'ink', s, U); }
add('thread: Filter badge ink on surface2', 'ink', 'surface2', T);
for (const d of ['add', 'del', 'hunk']) { add(`diff: ${d} ink on ${d} bg`, 'diff-' + d + '-ink', 'diff-' + d + '-bg', T); add(`diff: ${d} ink on code-bg`, 'diff-' + d + '-ink', 'code-bg', T); }
add('button: on-primary on forest', 'on-primary', 'forest', T); add('button: on-primary on button top (btn-hi)', 'on-primary', 'btn-hi', T);
add('button: on-primary on forest-hi (hover, step number)', 'on-primary', 'forest-hi', U);
add('header: ink on header', 'hd-ink', 'hd-bg', T); add('header: soft on header', 'hd-soft', 'hd-bg', T);
add('header: live-down text on header', '#ffd2c6', 'hd-bg', T);
add('pill: green-ink on green', 'green-ink', 'green', T); add('pill: peach-ink on peach', 'peach-ink', 'peach', T);
add('pill: red on red-bg', 'red', 'red-bg', T); add('pill: add-ink on add-bg', 'add-ink', 'add-bg', T);
for (const t of ['tk-kw', 'tk-str', 'tk-num', 'tk-fn', 'tk-com']) for (const b of ['raised', 'surface', 'code-bg', 'diff-add-bg', 'diff-del-bg', 'wd-add', 'wd-del']) add(`review: ${t} on ${b}`, t, b, T);
add('review: diff-add-ink on wd-add', 'diff-add-ink', 'wd-add', T); add('review: diff-del-ink on wd-del', 'diff-del-ink', 'wd-del', T); add('review: ink on wd-add', 'ink', 'wd-add', T); add('review: ink on wd-del', 'ink', 'wd-del', T);
add('toast: header ink on toast', 'hd-ink', 'hd-bg', T); add('toast.bad: white on error toast', '#ffffff', 'toast-bad', T);
for (const s of SURF) add(`focus ring (forest-hi) on ${s}`, 'forest-hi', s, U);
add('focus ring on header', 'hd-ink', 'hd-bg', U);
for (const s of ['bg', 'surface', 'raised']) { add(`ui: field border on ${s}`, 'field-line', s, U); add(`ui: switch off track on ${s}`, 'track-off', s, U); }
// separation: neighbouring surface levels and hairlines stay visibly apart (ratios, not accessibility minimums)
add('sep: panel from page', 'surface', 'bg', 1.02); add('sep: raised from page', 'raised', 'bg', 1.05); add('sep: raised from panel', 'raised', 'surface', 1.02);
add('sep: overlay from raised', 'overlay', 'raised', 1.0);
add('sep: hairline (line) from panel', 'line', 'surface', 1.1); add('sep: hairline (line) from raised', 'line', 'raised', 1.1); add('sep: interactive border (line2) from raised', 'line2', 'raised', 1.25);

function col(v, x) { return x.startsWith('#') ? hex(x) : resolve(v, 'var(--' + x + ')'); }
const VARIANTS = [
  ['cully-light', '', 'light'], ['cully-dark', '', 'dark'], ['harbor', 'harbor', 'dark'], ['graphite', 'graphite', 'light'], // harbor on a dark system and graphite on a light one: the stricter leak test
];
const THEMES = [];
const rows = {};
// the accent hues Preferences offers (:root[data-accent="x"] { --ah: N } in ui-shell.css): each is checked in every theme variant, because a hue only moves --ah
const ACCENTS = [['', null]];
for (const f of FILES) for (const m of fs.readFileSync(path.join(dir, f), 'utf8').matchAll(/:root\[data-accent="(\w+)"\]\s*\{([^}]*)\}/g)) { const ah = m[2].match(/--ah:\s*([\d.]+)/); if (ah) ACCENTS.push([m[1], ah[1], (m[2].match(/--dh:\s*([\d.]+)/) || [])[1] || '0']); }
for (const hc of [false, true]) {
  for (const [name, theme, scheme] of VARIANTS) for (const [accent, ah, dh] of ACCENTS) {
    const th = name + (accent ? '~' + accent : '') + (hc ? '+hc' : ''); THEMES.push(th);
    const v = tokens(theme, scheme, hc);
    if (ah != null) { v['--ah'] = ah; v['--dh'] = dh; }
    for (const [label, f, b, min] of PAIRS) {
      let bg = col(v, b), fg = col(v, f);
      if (fg[3] < 1) fg = over(fg, bg);
      (rows[label] = rows[label] || { min, r: {} }).r[th] = ratio(fg, bg);
    }
  }
}
// ---- colour-blind report (--cvd): which mark colours become hard to tell apart under simulated protanopia, deuteranopia and tritanopia
// (Machado 2009, severity 1, applied in linear sRGB; distance is OKLab dE x100, below CVD_MIN is reported). Informational: the language never relies on colour alone.
if (process.argv.includes('--cvd')) {
  const GROUPS = { states: ['state-working', 'state-waiting', 'state-done', 'state-failed', 'state-stopped'], harness: ['harness-claude', 'harness-codex', 'harness-cursor'], 'harness vs states': ['harness-claude', 'harness-codex', 'harness-cursor', 'state-working', 'state-waiting', 'state-done', 'state-failed', 'state-stopped'], chart: ['chart-1', 'chart-2', 'chart-3', 'chart-4', 'chart-5', 'chart-6'] };
  const M = { normal: null, protan: [[0.152286, 1.052583, -0.204868], [0.114503, 0.786281, 0.099216], [-0.003882, -0.048116, 1.051998]], deutan: [[0.367322, 0.860646, -0.227968], [0.280085, 0.672501, 0.047413], [-0.011820, 0.042940, 0.968881]], tritan: [[1.255528, -0.076749, -0.178779], [-0.078411, 0.930809, 0.147602], [0.004733, 0.691367, 0.303900]] };
  const lin = (x) => { x /= 255; return x <= 0.04045 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); };
  const toOk = (r, g, b) => { const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b), m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b), s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b); return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s]; };
  const lab = (c, kind) => { let v = [lin(c[0]), lin(c[1]), lin(c[2])]; const k = M[kind]; if (k) v = k.map((row) => Math.min(1, Math.max(0, row[0] * v[0] + row[1] * v[1] + row[2] * v[2]))); return toOk(...v); };
  const CVD_MIN = 6; let any = 0;
  for (const [name, theme, scheme] of VARIANTS) {
    const v = tokens(theme, scheme, false);
    for (const [gname, marks] of Object.entries(GROUPS)) for (const kind of Object.keys(M)) {
      const cols = marks.map((m) => [m, col(v, m)]);
      const bad = [];
      for (let i = 0; i < cols.length; i++) for (let j = i + 1; j < cols.length; j++) {
        if (gname === 'harness vs states' && (i < 3) === (j < 3)) continue;
        const a = lab(cols[i][1], kind), b = lab(cols[j][1], kind), d = 100 * Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
        if (d < CVD_MIN) bad.push(`${cols[i][0]} / ${cols[j][0]} (${d.toFixed(1)})`);
      }
      if (bad.length) { any++; console.log(`${name} ${kind} [${gname}]: ${bad.join('; ')}`); }
    }
  }
  console.log(any ? '\nPairs above are hard to tell apart by colour alone; each has a word, a shape or a position as its second cue.' : '\nno hard-to-tell pairs');
  process.exit(0);
}
const showAll = process.argv.includes('--all');
const pad = (s, n) => String(s).padEnd(n);
const W = 15;
let fails = 0, cells = 0, badCells = 0;
const out = [];
out.push(pad('pair (min ratio)', 54) + THEMES.map((t) => pad(t, W)).join(''));
for (const [label, { min, r }] of Object.entries(rows)) {
  const bad = THEMES.filter((t) => r[t] + 1e-9 < min);
  cells += THEMES.length; badCells += bad.length;
  if (bad.length) fails++;
  if (bad.length || showAll) out.push(pad(label + ' (' + min + ')', 54) + THEMES.map((t) => pad(r[t].toFixed(2) + (r[t] + 1e-9 < min ? ' FAIL' : ''), W)).join(''));
}
if (process.argv.includes('--json')) { console.log(JSON.stringify({ themes: THEMES, rows, fails })); process.exit(fails ? 1 : 0); }
console.log(out.join('\n'));
console.log(fails ? `\n${fails} pair(s) fail (${badCells} of ${cells} cells)` : `\nall ${Object.keys(rows).length} pairs pass in ${THEMES.length} theme variants (${cells} cells)`);
process.exit(fails ? 1 : 0);
