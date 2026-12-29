// web/src/types.js
import { $, $$, esc, S, doc_, api, keyLabel } from './state.js';
import { updateStatus, setStatusNote, setLspState } from './status.js';
import { openFile } from './tabs.js';
import { showRightInspector } from './inspector.js';
import { positionNow, flashFind, lspProblem } from './lsp.js';

/* Type hierarchy: a class with its parents or its subtypes, grown a level at a
   time as the reader expands it. Works like the call trail in calls.js. */

let TH = null;        // { path, dir, roots: [node] }
let typeDirPref = 'sub'; // 'sub' = subtypes, 'super' = parents
let typeSeq = 0;
const typeRows = [];     // node by row index, rebuilt on every draw

const typesListEl = () => $('#right-types-list');
const typesHint = html => { const el = typesListEl(); if (el) el.innerHTML = '<div class="hint">' + html + '</div>'; };
const typeFileName = p => p.split('/').pop();
const typeNode = n => ({ n, kids: null, open: false, loading: false, err: '' });

export async function showTypes(arg) {
  const d = doc_();
  const at = (arg && arg.word) ? arg : positionNow(typeof arg === 'string' ? arg : S.lastWord);
  showRightInspector('types');
  if (!d) return;
  if (!at || at.imprecise) { typesHint('Click a class or interface name in the editor, then press <b>' + esc(keyLabel('Ctrl+H')) + '</b>.'); return; }
  const my = ++typeSeq;
  TH = null;
  $('#right-types-target').textContent = at.word;
  typesHint('Loading the hierarchy of "' + esc(at.word) + '"…');
  let j;
  try { j = await api('/api/lsp/types', { path: d.path, line: at.line, col: at.col, wait: 20000 }); }
  catch (e) { j = { error: e.message }; }
  if (my !== typeSeq) return;
  setLspState(j);
  updateStatus();
  setStatusNote('');
  if (!j.nodes || !j.nodes.length) {
    typesHint(esc(lspProblem(j) || 'No type hierarchy for "' + at.word + '".'));
    return;
  }
  TH = { path: d.path, dir: typeDirPref, roots: j.nodes.map(typeNode) };
  $('#right-types-target').textContent = j.nodes[0].name;
  for (const r of TH.roots) expandType(r);
}

async function expandType(node) {
  node.open = true;
  if (node.kids) { drawTypes(); return; }
  node.loading = true;
  drawTypes();
  const t = TH, dir = t.dir;
  let kids = [], err = '';
  try {
    const j = await api('/api/lsp/types', { path: t.path, item: node.n.item, dir, wait: 30000 });
    kids = (j.nodes || []).map(typeNode);
    err = j.error || '';
  } catch (e) { err = e.message; }
  if (t !== TH || dir !== TH.dir) return;
  Object.assign(node, { kids, err, loading: false });
  drawTypes();
}

function setTypeDir(dir) {
  typeDirPref = dir;
  $$('#types-dir [data-dir]').forEach(b => b.classList.toggle('on', b.dataset.dir === dir));
  if (!TH || TH.dir === dir) return;
  TH.dir = dir;
  for (const r of TH.roots) Object.assign(r, typeNode(r.n));
  for (const r of TH.roots) expandType(r);
}

function drawTypes() {
  const el = typesListEl();
  if (!el || !TH) return;
  typeRows.length = 0;
  let html = '';
  const walk = (node, depth) => {
    const i = typeRows.push(node) - 1, n = node.n;
    const arrow = node.loading ? '&#8230;' : node.open ? '&#9660;' : '&#9654;';
    html += '<div class="sym cnode" data-i="' + i + '" style="padding-left:' + (6 + depth * 14) + 'px" title="' +
      esc((n.detail ? n.detail + '\n' : '') + n.path + ':' + n.line) + '">' +
      '<span class="car">' + arrow + '</span>' +
      '<span class="kd" data-k="' + esc(n.kind) + '">' + esc(n.kind) + '</span>' +
      '<span class="sn">' + esc(n.name) + '</span>' +
      '<span class="sl">' + esc(typeFileName(n.path)) + ':' + n.line + '</span></div>';
    const pad = 'style="padding-left:' + (26 + (depth + 1) * 14) + 'px"';
    if (node.err) html += '<div class="cnone" ' + pad + '>' + esc(node.err) + '</div>';
    else if (depth === 0 && node.open && node.kids && !node.kids.length) {
      html += '<div class="cnone" ' + pad + '>' + (TH.dir === 'sub' ? 'no subtypes' : 'no parent types') + '</div>';
    }
    if (node.open && node.kids) for (const k of node.kids) walk(k, depth + 1);
  };
  for (const r of TH.roots) walk(r, 0);
  el.innerHTML = html;
}

export function initTypes() {
  $('#types-dir')?.addEventListener('click', e => {
    const b = e.target.closest('[data-dir]');
    if (b) setTypeDir(b.dataset.dir);
  });
  $('.inspector-tab[data-itab="types"]')?.addEventListener('click', () => { if (!TH && S.at) showTypes(S.at); });
  typesListEl()?.addEventListener('click', async e => {
    const row = e.target.closest('.cnode');
    const node = row && typeRows[+row.dataset.i];
    if (!node) return;
    if (e.target.closest('.car')) {
      if (node.open) { node.open = false; drawTypes(); } else expandType(node);
      return;
    }
    $$('#right-types-list .cnode.sel').forEach(x => x.classList.remove('sel'));
    row.classList.add('sel');
    await openFile(node.n.path, { line: node.n.line });
    flashFind(node.n.name.replace(/<.*/, ''));
  });
}
