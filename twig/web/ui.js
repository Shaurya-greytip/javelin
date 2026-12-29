// Small DOM helpers. Repository text only ever reaches the page as text nodes.
export function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className = v;
    else if (k === 'value' || k === 'checked' || k === 'disabled' || k === 'indeterminate') el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  add(el, kids);
  return el;
}
function add(el, kids) {
  for (const c of kids) {
    if (Array.isArray(c)) add(el, c);
    else if (c != null && c !== false) el.append(c);
  }
}
export const fill = (el, ...kids) => { el.replaceChildren(); add(el, kids); return el; };

const NS = 'http://www.w3.org/2000/svg';
export function svg(tag, attrs, ...kids) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) el.setAttribute(k, v);
  el.append(...kids);
  return el;
}
const ICONS = {
  branch: 'M5 3v10M5 11c0-4 6-2 6-6M5 3.5a1.5 1.5 0 1 0 0-1M11 5a1.5 1.5 0 1 0 0-1M5 13.500a1.500 1.500 0 1 0 0-1',
  merge: 'M4 3v10M4 4c0 5 4 5 7 5M9 6.500 11.500 9 9 11.500',
  rebase: 'M4 13V3M4 3h4M12 13V7M9.500 9 12 6.500 14.500 9M8 3l-1.500-1.500M8 3 6.500 4.500',
  down: 'M8 2v10M4 8.500 8 12.500l4-4', up: 'M8 14V4M4 7.500 8 3.500l4 4',
  sync: 'M13 6A5.500 5.500 0 0 0 3 5.500M3 2.500v3h3M3 10a5.500 5.500 0 0 0 10 .5M13 13.500v-3h-3',
  stash: 'M2 9.500h3.500l1 2h3l1-2H14M2 9.500 4 3h8l2 6.500V13H2z',
  undo: 'M6 3 3 6l3 3M3 6h6.500a3.500 3.500 0 0 1 0 7H6',
  search: 'M7 12A5 5 0 1 0 7 2a5 5 0 0 0 0 10M10.500 10.500 14 14',
  folder: 'M2 12.500v-9h4l1.500 2H14v7z', file: 'M4 2h5l3 3v9H4zM9 2v3h3',
  tag: 'M2.500 2.500h5l6 6-5 5-6-6zM5 5v.01', cloud: 'M4.500 12a2.800 2.800 0 0 1 0-5.500 3.800 3.800 0 0 1 7.200.8A2.400 2.400 0 0 1 11.500 12z',
  more: 'M3.500 8v.01M8 8v.01M12.500 8v.01', plus: 'M8 3v10M3 8h10', minus: 'M3 8h10', x: 'M4 4l8 8M12 4l-8 8',
  check: 'M3 8.500 6.500 12 13 4.500', chev: 'M4 6l4 4 4-4', right: 'M6 4l4 4-4 4', left: 'M10 4 6 8l4 4',
  sun: 'M8 5a3 3 0 1 0 0 6 3 3 0 0 0 0-6M8 1.500V3M8 13v1.500M1.500 8H3M13 8h1.500M3.500 3.500l1 1M11.500 11.500l1 1M3.500 12.500l1-1M11.500 4.500l1-1',
  list: 'M5.500 4H14M5.500 8H14M5.500 12H14M2.500 4v.01M2.500 8v.01M2.500 12v.01', warn: 'M8 2.500 14.500 13.500h-13zM8 6.500V10M8 11.800v.01',
};
export const icon = (n) => svg('svg', { viewBox: '0 0 16 16', class: 'icon', 'aria-hidden': 'true' }, svg('path', { d: ICONS[n] }));

export function btn(label, onclick, o = {}) {
  return h('button', { type: 'button', class: 'btn ' + (o.kind || ''), title: o.title, disabled: o.disabled, onclick }, o.icon && icon(o.icon), label);
}
export function iconBtn(name, title, onclick, cls = '') {
  return h('button', { type: 'button', class: 'ibtn ' + cls, title, 'aria-label': title, onclick }, icon(name));
}

// --- toasts
export function toast(text, o = {}) {
  if (!text) return;
  const t = h('div', { class: 'toast ' + (o.kind || '') }, h('span', {}, text));
  const close = () => t.remove();
  if (o.action) t.append(btn(o.action, () => { close(); o.run(); }, { kind: 'link' }));
  t.append(iconBtn('x', 'Dismiss', close));
  const box = document.getElementById('toasts');
  for (const old of [...box.children]) if (!old.classList.contains('bad') || o.kind === 'bad') old.remove();
  box.append(t);
  setTimeout(close, o.kind === 'bad' ? 9000 : 5000);
}

// --- menus: items are {label, icon, run, danger, hint} or null for a divider
let openMenu;
export function menu(at, items) {
  closeMenu();
  const back = document.activeElement;
  const m = h('div', { class: 'menu', role: 'menu' }, items.filter((x, i, a) => x || (i && a[i - 1])).map((it) => it
    ? it.title ? h('div', { class: 'menu-title' }, it.title)
      : h('button', { type: 'button', role: 'menuitem', class: it.danger ? 'danger' : '', disabled: it.disabled, onclick: () => { closeMenu(); it.run(); } },
        icon(it.icon || 'right'), h('span', {}, it.label), it.hint && h('small', {}, it.hint))
    : h('hr')));
  document.body.append(m);
  const r = at instanceof Element ? at.getBoundingClientRect() : { left: at.clientX, bottom: at.clientY, top: at.clientY };
  m.style.left = Math.max(6, Math.min(r.left, innerWidth - m.offsetWidth - 6)) + 'px';
  m.style.top = Math.max(6, r.bottom + 4 + m.offsetHeight > innerHeight ? Math.min(r.top - m.offsetHeight - 4, innerHeight - m.offsetHeight - 6) : r.bottom + 4) + 'px';
  m.addEventListener('keydown', (e) => {
    const b = [...m.querySelectorAll('button:not(:disabled)')], i = b.indexOf(document.activeElement);
    if (e.key === 'ArrowDown') b[(i + 1) % b.length].focus();
    else if (e.key === 'ArrowUp') b[(i - 1 + b.length) % b.length].focus();
    else if (e.key === 'Escape') { closeMenu(); back?.focus(); } else return;
    e.preventDefault(); e.stopPropagation();
  });
  openMenu = m;
  m.querySelector('button:not(:disabled)')?.focus();
}
export function closeMenu() { openMenu?.remove(); openMenu = null; }
addEventListener('mousedown', (e) => { if (openMenu && !openMenu.contains(e.target)) closeMenu(); }, true);
addEventListener('blur', closeMenu);

// --- dialogs. `submit` may throw: the message is shown and the dialog stays open.
export function dialog(o) {
  const err = h('div', { class: 'dlg-err', role: 'alert', hidden: true });
  const ok = o.submit && h('button', { class: 'btn ' + (o.danger ? 'danger' : 'primary') }, o.ok || 'OK');
  const close = () => { d.close(); };
  const form = h('form', { method: 'dialog' },
    h('header', {}, h('h2', {}, o.title), iconBtn('x', 'Close', close)),
    h('div', { class: 'dlg-body' }, o.body, err),
    h('footer', {}, o.left, h('span', { class: 'grow' }), btn(ok ? 'Cancel' : 'Close', close), ok));
  const d = h('dialog', { class: o.wide ? 'wide' : '', onclose: () => { d.remove(); o.closed?.(); } }, form);
  const api = { el: d, close, ok, error: (m, detail) => { err.hidden = !m; fill(err, m, detail && detail !== m && h('details', {}, h('summary', {}, 'What Git said'), h('pre', {}, detail))); } };
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!ok || ok.disabled) return;
    ok.disabled = true; ok.classList.add('busy'); api.error();
    try { if (await o.submit(api) !== false) close(); } catch (x) { api.error(x.message, x.detail); }
    ok.disabled = false; ok.classList.remove('busy');
  });
  document.body.append(d);
  d.showModal();
  (d.querySelector('[autofocus]') || (o.danger ? d.querySelector('footer .btn') : ok))?.focus();
  return api;
}
export function confirm(title, text, ok, submit, o = {}) {
  return dialog({ title, body: [].concat(text).map((t) => typeof t === 'string' ? h('p', {}, t) : t), ok, submit, danger: o.danger ?? true });
}
export const field = (label, input, hint) => h('label', { class: 'field' }, h('span', {}, label), input, hint && h('small', {}, hint));
export function radios(name, options, value, onchange) {
  return h('div', { class: 'radios', role: 'radiogroup' }, options.map(([v, label, hint]) => h('label', {},
    h('input', { type: 'radio', name, value: v, checked: v === value, onchange: () => onchange(v) }), h('span', {}, label, hint && h('small', {}, hint)))));
}
export function check(label, checked, onchange, hint) {
  return h('label', { class: 'check' }, h('input', { type: 'checkbox', checked, onchange: (e) => onchange(e.target.checked) }), h('span', {}, label, hint && h('small', {}, hint)));
}

// --- text
const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });
export function ago(t) {
  const s = t - Date.now() / 1000;
  for (const [u, n] of [['year', 31536000], ['month', 2592000], ['week', 604800], ['day', 86400], ['hour', 3600], ['minute', 60]]) {
    if (Math.abs(s) >= n) return rtf.format(Math.round(s / n), u);
  }
  return 'just now';
}
export const fullDate = (t) => new Date(t * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
export const n = (c, w) => `${c.toLocaleString()} ${w}${c === 1 ? '' : 's'}`;
export const short = (s) => /^[0-9a-f]{40,}$/.test(s) ? s.slice(0, 8) : s;
export const initials = (s) => (s.trim().split(/\s+/).map((w) => [...w][0]).filter(Boolean).slice(0, 2).join('') || '?').toUpperCase();
export function hue(s) { let x = 0; for (const c of s) x = (x * 31 + c.charCodeAt(0)) >>> 0; return x % 8; }
export async function copy(text) {
  try { await navigator.clipboard.writeText(text); } catch {
    const t = h('textarea', { value: text }); document.body.append(t); t.select(); document.execCommand('copy'); t.remove();
  }
  toast('Copied');
}
export const splitPath = (p) => { const i = p.lastIndexOf('/') + 1; return [p.slice(0, i), p.slice(i)]; };
