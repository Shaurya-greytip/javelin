import { h, fill, btn, iconBtn, splitPath, n } from './ui.js';

// --- light syntax colouring: one regular expression per language family
const WORDS = {
  c: 'abstract async await boolean break byte case catch char class const continue default delete do double else enum export extends extern final finally float for from func function go goto if implements import in instanceof int interface let long match namespace new null nil of operator override package private protected public record return sealed short static struct super switch this throw throws trait true false try type typeof var void volatile while with yield fn impl mut pub use mod defer chan map range select string bool val when object fun',
  py: 'and as assert async await break case class continue def del elif else except False finally for from global if import in is lambda match None nonlocal not or pass raise return self True try while with yield begin end do then module require unless until puts nil fi done esac echo local export function',
  sql: 'select from where insert into values update set delete create table alter drop index join left right inner outer on group by order having limit and or not null primary key references default as distinct union all case when then else end',
};
const rx = (words, comment, flags = '') => new RegExp(`(${comment})|("(?:\\\\.|[^"\\\\])*"|'(?:\\\\.|[^'\\\\])*'|\`(?:\\\\.|[^\`\\\\])*\`)|\\b(${words.replaceAll(' ', '|')})\\b|\\b(0x[\\da-f]+|\\d[\\d_.]*)\\b|(@\\w+)`, 'g' + flags);
const C = rx(WORDS.c, '//.*|/\\*.*?(?:\\*/|$)|^\\s*\\*(?:\\s.*|/|$)'), P = rx(WORDS.py, '#.*'), S = rx(WORDS.sql, '--.*', 'i');
const D = rx('true false null yes no', '#.*|<!--.*?-->');
const LANG = {};
for (const e of 'js jsx ts tsx mjs cjs java kt kts go rs c h cc cpp hpp cs swift scala php dart groovy gradle css scss less vue svelte proto json jsonc'.split(' ')) LANG[e] = C;
for (const e of 'py rb sh bash zsh fish pl r ex exs lua'.split(' ')) LANG[e] = P;
for (const e of 'yml yaml toml ini conf properties xml html svg env'.split(' ')) LANG[e] = D;
LANG.sql = S;
const CLS = ['', 'c-com', 'c-str', 'c-key', 'c-num', 'c-ann'];
export const langOf = (path) => /(^|\/)(Dockerfile|Makefile)/.test(path) ? P : LANG[path.split('.').pop().toLowerCase()];

export function code(text, re, mark) {
  const out = [], put = (s, cls, at) => { // split around the changed part so it can be highlighted
    if (!mark) { out.push(cls ? h('span', { class: cls }, s) : s); return; }
    const [a, b] = mark, end = at + s.length;
    for (const [x, y, m] of [[at, Math.min(end, a)], [Math.max(at, a), Math.min(end, b), 1], [Math.max(at, b), end]]) {
      if (x < y) { const t = text.slice(x, y), c = [cls, m && 'mark'].filter(Boolean).join(' '); out.push(c ? h('span', { class: c }, t) : t); }
    }
  };
  if (!re || text.length > 1000) { put(text, '', 0); return out; }
  let last = 0;
  for (const m of text.matchAll(re)) {
    if (m.index > last) put(text.slice(last, m.index), '', last);
    put(m[0], CLS[m.slice(1).findIndex((x) => x !== undefined) + 1], m.index);
    last = m.index + m[0].length;
  }
  if (last < text.length) put(text.slice(last), '', last);
  return out;
}

function parse(text) {
  const all = text.split('\n');
  if (all.at(-1) === '') all.pop();
  const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@ ?(.*)/.exec(all[0]);
  let a = +m[1], b = +m[2];
  const lines = [];
  for (const l of all.slice(1)) {
    const t = l[0], s = l.slice(1).replace(/\r$/, '');
    if (t === '\\') lines.push({ t: 'n', s: 'No newline at end of file' });
    else if (t === '-') lines.push({ t, a: a++, s }); else if (t === '+') lines.push({ t, b: b++, s });
    else lines.push({ t: ' ', a: a++, b: b++, s });
  }
  // Pair removed and added lines to point at the part that changed.
  for (let i = 0; i < lines.length;) {
    if (lines[i].t !== '-') { i++; continue; }
    let j = i; while (lines[j]?.t === '-') j++;
    let k = j; while (lines[k]?.t === '+') k++;
    if (j - i === k - j) for (let q = 0; q < j - i; q++) {
      const x = lines[i + q], y = lines[j + q];
      let p = 0, e = 0;
      const min = Math.min(x.s.length, y.s.length);
      while (p < min && x.s[p] === y.s[p]) p++;
      while (e < min - p && x.s.at(-1 - e) === y.s.at(-1 - e)) e++;
      const w = /\w/; // widen to whole words, which are easier to read than letters
      while (p > 0 && w.test(x.s[p - 1])) p--;
      while (e > 0 && w.test(x.s.at(-e))) e--;
      if (p + e > min * 0.3) { x.mark = [p, x.s.length - e]; y.mark = [p, y.s.length - e]; }
    }
    i = Math.max(k, i + 1);
  }
  return { title: m[3], from: +m[2], lines };
}

const cell = (l, re, side) => {
  if (!l) return [h('td', { class: 'ln' }), h('td', { class: 'code empty' })];
  const cls = { '-': ' del', '+': ' ins', n: ' note' }[l.t] || '';
  return [h('td', { class: 'ln' + cls }, String((side === 'a' ? l.a : l.b) ?? '')), h('td', { class: 'code' + cls }, code(l.s, re, l.mark))];
};
function unified(lines, re) {
  return lines.map((l) => {
    const cls = { '-': 'del', '+': 'ins', n: 'note' }[l.t] || '';
    return h('tr', {}, h('td', { class: 'ln ' + cls }, String(l.a ?? '')), h('td', { class: 'ln ' + cls }, String(l.b ?? '')), h('td', { class: 'code ' + cls, 'data-s': l.t === 'n' ? '' : l.t }, code(l.s, re, l.mark)));
  });
}
function split(lines, re) {
  const rows = [];
  for (let i = 0; i < lines.length;) {
    if (lines[i].t === ' ' || lines[i].t === 'n') { const l = lines[i++]; rows.push(h('tr', {}, cell(l, re, 'a'), cell(l, re, 'b'))); continue; }
    const d = [], a = [];
    while (lines[i]?.t === '-') d.push(lines[i++]);
    while (lines[i]?.t === '+') a.push(lines[i++]);
    for (let k = 0; k < Math.max(d.length, a.length); k++) rows.push(h('tr', {}, cell(d[k], re, 'a'), cell(a[k], re, 'b')));
  }
  return rows;
}

// o: {path, orig, onClose, hunkActions(id) -> nodes, actions, nav}
export function diffView(data, o) {
  const mode = localStorage.diff || 'unified', re = langOf(o.path), [dir, name] = splitPath(o.path);
  const body = h('div', { class: 'diff-body' });
  const set = (m) => { localStorage.diff = m; o.redraw(); };
  const el = h('section', { class: 'diff' },
    h('header', { class: 'bar' }, iconBtn('left', 'Back (Esc)', o.onClose), h('div', { class: 'path', title: o.path }, o.orig && h('span', { class: 'dim' }, o.orig + ' → '), h('span', { class: 'dim' }, dir), h('b', {}, name)),
      h('span', { class: 'grow' }), o.actions,
      h('div', { class: 'seg' }, ['unified', 'split'].map((m) => h('button', { type: 'button', 'aria-pressed': String(m === mode), onclick: () => set(m) }, m === 'split' ? 'Side by side' : 'Unified')))), body);
  const msg = (t) => body.append(h('p', { class: 'empty-note' }, t));
  if (data.tooLarge) msg('This change is too large to show here.');
  else if (data.binary) msg('This is a binary file, so there is no text to compare.');
  else if (!data.hunks.length) msg(/^(new|deleted) file/m.test(data.header) ? 'This file is empty.' : /^rename/m.test(data.header) ? 'Renamed, with no changes inside.' : /^old mode/m.test(data.header) ? 'Only the file permissions changed.' : 'No changes to show.');
  let shown = 0;
  const draw = (all) => {
    let count = 0;
    while (shown < data.hunks.length && (all || count < 3000)) {
      const hk = data.hunks[shown++], p = parse(hk.text);
      const cap = !all && p.lines.length > 5000;
      const lines = cap ? p.lines.slice(0, 5000) : p.lines;
      count += lines.length;
      const tb = h('tbody', {}, mode === 'split' ? split(lines, re) : unified(lines, re));
      const part = h('div', { class: 'hunk' }, h('div', { class: 'hunk-head' }, h('span', {}, `Line ${p.from}`), h('span', { class: 'dim ctx' }, p.title), h('span', { class: 'grow' }), o.hunkActions?.(hk.id)),
        h('div', { class: 'scroll-x' }, h('table', { class: mode }, tb)));
      if (cap) { const b = btn(`Show ${n(p.lines.length - 5000, 'more line')}`, () => { b.remove(); const rest = p.lines.slice(5000); tb.append(...(mode === 'split' ? split(rest, re) : unified(rest, re))); }); part.append(b); }
      body.append(part);
    }
    if (shown < data.hunks.length) { const b = btn(`Show ${n(data.hunks.length - shown, 'more section')}`, () => { b.remove(); draw(); }); body.append(b); }
  };
  if (!data.tooLarge) draw();
  return el;
}

// --- conflicts
export function parseConflict(text) {
  const parts = []; let plain = [], cur = null, side = '';
  for (const l of text.split('\n')) {
    if (!cur && l.startsWith('<<<<<<<')) { if (plain.length) parts.push({ plain }); plain = []; cur = { ours: [], theirs: [] }; side = 'ours'; }
    else if (cur && side === 'ours' && l.startsWith('|||||||')) side = 'base';
    else if (cur && side !== 'theirs' && /^=======\r?$/.test(l)) side = 'theirs';
    else if (cur && side === 'theirs' && l.startsWith('>>>>>>>')) { parts.push(cur); cur = null; }
    else if (cur) { if (side !== 'base') cur[side].push(l); } else plain.push(l);
  }
  if (cur) return null;
  if (plain.length) parts.push({ plain });
  return parts;
}

// o: {path, kind, ours, theirs, onClose, save(text), side(which)}
export function conflictView(text, o) {
  const parts = text == null ? null : parseConflict(text), re = langOf(o.path), blocks = parts?.filter((p) => p.ours) || [];
  const save = btn('Save and mark resolved', () => o.save(parts.flatMap((p) => p.plain || p.result).join('\n')), { kind: 'primary' });
  const left = h('span', { class: 'pill warn' });
  const update = () => { const k = blocks.filter((b) => !b.result).length; save.disabled = !!k; left.textContent = k ? `${n(k, 'choice')} left` : 'Ready to save'; left.className = 'pill ' + (k ? 'warn' : 'good'); };
  const body = h('div', { class: 'diff-body conflict' });
  const gone = { DU: 'ours', UD: 'theirs', AU: 'theirs', UA: 'ours' }[o.kind];
  const whole = h('div', { class: 'whole' }, h('span', {}, 'Whole file:'), btn(gone === 'ours' ? `Delete it (${o.ours})` : `Keep ${o.ours}`, () => o.side('ours'), { kind: 'ours' }), btn(gone === 'theirs' ? `Delete it (${o.theirs})` : `Keep ${o.theirs}`, () => o.side('theirs'), { kind: 'theirs' }));
  const el = h('section', { class: 'diff' }, h('header', { class: 'bar' }, iconBtn('left', 'Back (Esc)', o.onClose), h('div', { class: 'path' }, h('b', {}, o.path)), blocks.length > 0 && left, h('span', { class: 'grow' }), blocks.length > 0 && save), whole, body);
  if (gone) body.append(h('p', { class: 'empty-note' }, 'One side deleted this file and the other changed it. Choose which to keep.'));
  else if (!blocks.length) body.append(h('p', { class: 'empty-note' }, 'This file cannot be combined line by line. Choose one version above.'));
  else parts.forEach((p, i) => {
    if (p.plain) {
      const l = p.plain, long = l.length > 9, box = h('pre', { class: 'plain' });
      const show = (ls) => ls.map((x) => h('div', {}, code(x, re), '\n'));
      if (long) { const b = btn(`Show ${n(l.length - 6, 'unchanged line')}`, () => fill(box, show(l)), { kind: 'link' }); fill(box, i ? show(l.slice(0, 3)) : [], b, i < parts.length - 1 ? show(l.slice(-3)) : []); } else fill(box, show(l));
      body.append(box); return;
    }
    const box = h('div', { class: 'choice' });
    const choose = (r, label) => { p.result = r; p.label = label; draw(); update(); };
    const draw = () => {
      if (p.edit) {
        const t = h('textarea', { class: 'mono', rows: String(Math.min(20, p.edit.split('\n').length + 1)), value: p.edit });
        return fill(box, t, h('div', { class: 'choice-foot' }, btn('Use this text', () => { const v = t.value; p.edit = null; choose(v === '' ? [] : v.split('\n'), 'Edited'); }, { kind: 'primary' }), btn('Cancel', () => { p.edit = null; draw(); })));
      }
      if (p.result) return fill(box, h('div', { class: 'choice-head good' }, `Using: ${p.label}`, h('span', { class: 'grow' }), btn('Change', () => { p.result = null; draw(); update(); }, { kind: 'link' })), h('pre', {}, p.result.length ? p.result.map((x) => h('div', {}, code(x, re), '\n')) : h('i', {}, '(nothing)')));
      const side = (k, name, cls) => h('div', { class: 'side ' + cls }, h('div', { class: 'choice-head' }, h('b', {}, name), h('span', { class: 'grow' }), btn('Use this', () => choose(p[k], name))), h('pre', {}, p[k].length ? p[k].map((x) => h('div', {}, code(x, re), '\n')) : h('i', {}, '(nothing)')));
      fill(box, h('div', { class: 'sides' }, side('ours', o.ours, 'ours'), side('theirs', o.theirs, 'theirs')),
        h('div', { class: 'choice-foot' }, btn('Use both', () => choose([...p.ours, ...p.theirs], 'Both')), btn('Edit by hand', () => { p.edit = [...p.ours, ...p.theirs].join('\n') || ' '; draw(); })));
    };
    draw(); body.append(box);
  });
  update();
  return el;
}
