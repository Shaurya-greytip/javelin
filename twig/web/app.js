import { app, api } from './api.js';
import { h, fill, btn, iconBtn, icon, menu, dialog, field, toast, ago, fullDate, short, n, copy, splitPath, initials, hue } from './ui.js';
import { Graph } from './graph.js';
import { diffView, conflictView, code, langOf } from './diff.js';
import * as act from './actions.js';

const root = document.getElementById('app');
const isMac = /Mac/.test(navigator.platform), MOD = isMac ? '⌘' : 'Ctrl+';
let els, graph, lastState = '', lastRefs = '', timer;

// ---------------------------------------------------------------- start screen
async function welcome(msg) {
  clearTimeout(timer); app.repo = ''; app.state = null; document.title = 'Twig';
  const { recent } = await api('start');
  fill(root, h('main', { class: 'welcome' },
    h('div', { class: 'brand' }, h('img', { src: 'icon.svg', alt: '', width: '52', height: '52' }), h('div', {}, h('h1', {}, 'Twig'), h('p', { class: 'dim' }, 'Your Git history, branches and changes in one window.'))),
    msg && h('p', { class: 'pv bad' }, icon('warn'), msg),
    h('div', { class: 'cta' }, btn('Open a repository', openFolder, { kind: 'primary', icon: 'folder' }), btn('Clone from a URL', cloneRepo, { icon: 'cloud' }), btn('Create new', initRepo, { icon: 'plus' })),
    recent.length > 0 && h('h2', {}, 'Recent'),
    h('div', { class: 'recent' }, recent.map((p) => { const [d, name] = splitPath(p.replaceAll('\\', '/')); return h('div', {}, h('button', { type: 'button', onclick: () => open(p) }, icon('folder'), h('b', {}, name), h('span', { class: 'dim' }, d)), iconBtn('x', 'Remove from this list', async () => { await api('forget', { path: p }); welcome(); })); }))));
}
// The desktop app offers the system folder picker. A browser gets a simple one.
function pickFolder(title, ok) {
  const native = window.webkit?.messageHandlers?.pickFolder;
  if (native) return native.postMessage(title);
  return new Promise((res) => {
    let cur = '', done = null; const list = h('div', { class: 'browse' }), where = h('input', { spellcheck: 'false', 'aria-label': 'Folder', onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); go(where.value); } } });
    const go = async (p) => { try { const r = await api('browse', { path: p }); d.error(); cur = r.path; where.value = cur; fill(list, r.parent !== r.path && h('button', { type: 'button', onclick: () => go(r.parent) }, icon('left'), 'Up one folder'), r.dirs.map((x) => h('button', { type: 'button', onclick: () => go(x.path) }, icon(x.repo ? 'branch' : 'folder'), x.name, x.repo && h('span', { class: 'pill good' }, 'Git'))), !r.dirs.length && h('p', { class: 'empty-note' }, 'No folders here.')); } catch (e) { d.error(e.message); } };
    const d = dialog({ title, ok, body: [where, list], submit: () => { done = cur; }, closed: () => res(done) });
    go('');
  });
}
async function openFolder() { const p = await pickFolder('Open a repository', 'Open this folder'); if (p) open(p); }
async function initRepo() { const p = await pickFolder('Choose a folder for the new repository', 'Create here'); if (p) try { await api('init', { path: p }); open(p); } catch (e) { act.fail(e); } }
function cloneRepo() {
  let dir = localStorage.cloneDir || ''; const url = h('input', { autofocus: true, spellcheck: 'false', placeholder: 'https://github.com/owner/project.git' }), where = h('span', { class: 'mono' }, dir || 'Not chosen');
  dialog({ title: 'Clone a repository', ok: 'Clone', body: [field('Address', url), h('div', { class: 'field' }, h('span', {}, 'Save in'), h('div', { class: 'line' }, where, btn('Choose…', async () => { const p = await pickFolder('Save the clone in', 'Use this folder'); if (p) { dir = p; where.textContent = p; } })))],
    submit: async () => { if (!dir) throw new Error('Choose where to save it.'); const r = await api('clone', { url: url.value, path: dir }); localStorage.cloneDir = dir; open(r.root); } });
}

async function open(path) {
  try {
    const r = await api('open', { path });
    Object.assign(app, { repo: r.root, state: null, commits: [], sel: { type: 'wip' }, view: 'history', open: null, limit: 400, filter: '', query: '', scope: '', undoSeen: 0 });
    lastState = lastRefs = ''; build(); await refresh(); poll();
  } catch (e) {
    if (e.code === 'norepo') return dialog({ title: 'Not a Git repository yet', body: h('p', {}, path + ' has no Git history. Start tracking it?'), ok: 'Create repository here', submit: async () => { await api('init', { path }); open(path); } });
    if (app.repo) act.fail(e); else welcome(e.message);
  }
}

// ---------------------------------------------------------------- main window
function build() {
  graph = new Graph({ pick: (c) => select(c.sha === 'WIP' ? { type: 'wip' } : { type: 'commit', sha: c.sha }), menu: commitMenu });
  const tool = (label, ic, fn, title) => h('button', { type: 'button', class: 'tool', onclick: fn, title: title || label }, icon(ic), h('span', {}, label));
  els = {
    repo: h('button', { type: 'button', class: 'pick', title: 'Switch repository', onclick: repoMenu }), branch: h('button', { type: 'button', class: 'pick', title: 'Switch branch', onclick: branchMenu }),
    pull: tool('Pull', 'down', act.pull, 'Get new commits from the remote'), push: tool('Push', 'up', act.push, 'Send your commits to the remote'),
    undo: tool('Undo', 'undo', act.undo), banner: h('div', { class: 'banner', hidden: true }),
    side: h('div', { class: 'side-list' }), center: h('div', { class: 'center' }), right: h('aside', { class: 'right', 'aria-label': 'Details' }), foot: h('footer', { class: 'status' }),
    search: h('input', { type: 'search', placeholder: 'Search message, author or ID', 'aria-label': 'Search commits', oninput: () => { clearTimeout(els.st); els.st = setTimeout(() => { app.query = els.search.value.trim(); loadLog(); }, 250); } }),
    scope: h('select', { 'aria-label': 'Branches shown', onchange: () => { app.scope = els.scope.value; loadLog(); } }, h('option', { value: '' }, 'All branches'), h('option', { value: 'HEAD' }, 'Current branch only')),
    tabs: h('div', { class: 'tabs' }), files: h('div', { class: 'files' }),
  };
  els.filter = h('input', { type: 'search', placeholder: 'Filter branches', 'aria-label': 'Filter branches', oninput: () => { app.filter = els.filter.value.toLowerCase(); sidebar(); } });
  commitBox();
  fill(root, h('div', { class: 'app' },
    h('header', { class: 'top' }, els.repo, els.branch, h('span', { class: 'grow' }), h('nav', { class: 'tools', 'aria-label': 'Git actions' }, els.pull, els.push, tool('Fetch', 'sync', act.fetchAll, 'Check the remote for news without changing your files'), h('i'), tool('Branch', 'branch', () => act.createBranch()), tool('Merge', 'merge', () => act.merge()), tool('Rebase', 'rebase', () => act.rebase()), tool('Stash', 'stash', act.stash), h('i'), els.undo),
      h('span', { class: 'grow' }), h('button', { type: 'button', class: 'kbar', onclick: palette }, icon('search'), h('span', {}, 'Do anything'), h('kbd', {}, MOD + 'K')), iconBtn('sun', 'Light or dark', () => window.toggleTheme())),
    els.banner,
    h('div', { class: 'cols' }, h('aside', { class: 'left', 'aria-label': 'Branches' }, h('div', { class: 'pad' }, els.filter), els.side), h('main', {}, els.center), els.right),
    els.foot));
  fill(els.side, h('p', { class: 'empty-note' }, 'Loading…'));
}

let refreshing = null, again = false;
function refresh() { // one at a time: a request made meanwhile triggers one more pass
  if (refreshing) { again = true; return refreshing; }
  refreshing = (async () => { try { do { again = false; await refreshOnce(); } while (again); } finally { refreshing = null; } })();
  return refreshing;
}
async function refreshOnce() {
  const repo = app.repo; if (!repo) return;
  const s = await api('state');
  if (repo !== app.repo) return;
  const js = JSON.stringify(s);
  if (js !== lastState) {
    lastState = js; app.state = s; app.undoSeen = Math.max(app.undoSeen, s.undoId); document.title = `${s.name} – Twig`;
    const refs = JSON.stringify([s.head, s.branch, s.branches, s.remotes, s.tags]);
    if (refs !== lastRefs) { lastRefs = refs; await loadLog(false); if (app.view === 'files') filesView(); }
    render();
  }
  if (app.open && ['unstaged', 'staged', 'untracked', 'conflict'].includes(app.open.kind)) await showFile(app.open, true);
}
act.onRefresh(refresh);
function poll() {
  clearTimeout(timer);
  timer = setTimeout(async () => {
    const t = performance.now();
    if (app.repo && !document.hidden) try { await refresh(); els.off?.(); els.off = null; } catch (e) { if (['offline', 'auth'].includes(e.code)) { fill(els.foot, h('span', { class: 'bad' }, e.message)); } }
    timer = setTimeout(poll, Math.min(20000, 10 * (performance.now() - t))); // be gentle with huge repositories
  }, 2500);
}
addEventListener('focus', () => { if (app.repo) refresh().catch(() => {}); });

async function loadLog(draw = true) {
  const repo = app.repo, query = app.query, my = els.logSeq = (els.logSeq || 0) + 1;
  try {
    const c = await api('log', { limit: app.limit, query, ref: app.scope });
    if (repo !== app.repo || my !== els.logSeq) return;
    app.commits = c; app.flat = !!query;
    if (draw) center();
  } catch (e) { if (app.state?.head) act.fail(e); else app.commits = []; }
}
const changed = () => { const s = app.state; return new Set([...s.staged, ...s.unstaged, ...s.conflicts].map((f) => f.path)).size; };

function render() {
  const s = app.state;
  fill(els.repo, h('small', {}, 'Repository'), h('b', {}, s.name), icon('chev'));
  fill(els.branch, h('small', {}, s.detached ? 'Viewing a commit' : 'Branch'), h('b', {}, s.branch || short(s.head)), icon('chev'));
  const count = (el, c) => { el.querySelector('em')?.remove(); if (c) el.append(h('em', {}, String(c))); };
  count(els.pull, s.behind); count(els.push, s.ahead);
  els.undo.disabled = !s.undo; els.undo.title = s.undo ? 'Undo: ' + s.undo : 'Nothing to undo';
  banner(); sidebar(); center(); right();
  fill(els.foot, h('span', {}, changed() ? n(changed(), 'changed file') : 'No changes'), h('span', {}, s.upstream ? (s.ahead || s.behind ? [s.ahead && n(s.ahead, 'commit') + ' to push', s.behind && n(s.behind, 'commit') + ' to pull'].filter(Boolean).join(', ') : 'In sync with ' + s.upstream) : s.branch && s.head ? 'Not on a remote yet' : ''), h('span', { class: 'grow' }), h('button', { type: 'button', onclick: act.activity }, 'Activity'), h('span', { class: 'dim', title: s.root }, s.root));
}

function banner() {
  const { op, conflicts } = app.state;
  els.banner.hidden = !op && !app.state.detached;
  if (!op) { if (app.state.detached) fill(els.banner, icon('warn'), h('span', {}, 'You are viewing an older commit, not a branch. New commits here are easy to lose.'), h('span', { class: 'grow' }), btn('Create a branch here', () => act.createBranch())); return; }
  const text = { merge: `Merging ${op.theirs} into ${op.ours}`, rebase: `Rebasing ${op.theirs} onto ${op.ours}` + (op.total > 1 ? ` (${op.step} of ${op.total})` : ''), 'cherry-pick': `Copying ${op.theirs} onto ${op.ours}`, revert: `Reverting on ${op.ours}`, conflicts: 'Some changes conflict with your files' }[op.kind];
  fill(els.banner, icon(conflicts.length ? 'warn' : 'check'), h('b', {}, text), h('span', {}, conflicts.length ? `${n(conflicts.length, 'file')} left to resolve` : 'All conflicts resolved'), h('span', { class: 'grow' }),
    conflicts.length > 0 && !app.open && btn('Resolve next', () => openConflict(conflicts[0])),
    op.kind !== 'conflicts' && btn(op.kind === 'merge' ? 'Finish merge' : 'Continue', () => act.run('op', { mode: 'continue' }), { kind: conflicts.length ? '' : 'primary', disabled: conflicts.length > 0 }),
    ['rebase', 'cherry-pick'].includes(op.kind) && btn('Skip this commit', () => act.run('op', { mode: 'skip' })), btn('Cancel', () => act.cancelOp(op)));
}

// ---------------------------------------------------------------- sidebar
const folded = JSON.parse(localStorage.folded || '{"Tags":true}');
function section(name, items, row, extra) {
  const f = app.filter, shown = f ? items.filter((x) => (x.name || x.message).toLowerCase().includes(f)) : items, closed = folded[name] && !f;
  return h('section', {}, h('div', { class: 'sec' }, h('button', { type: 'button', 'aria-expanded': String(!closed), onclick: () => { folded[name] = !folded[name]; localStorage.folded = JSON.stringify(folded); sidebar(); } }, icon(closed ? 'right' : 'chev'), name, h('small', {}, String(items.length))), extra),
    !closed && shown.slice(0, 300).map(row), !closed && shown.length > 300 && h('p', { class: 'empty-note' }, `${shown.length - 300} more. Use the filter above.`));
}
function sideRow(o) {
  const el = h('div', { class: 'item' + (o.current ? ' current' : ''), title: o.title || o.name, draggable: o.drag ? 'true' : null, onclick: o.go, ondblclick: o.dbl, oncontextmenu: (e) => { e.preventDefault(); menu(e, o.menu()); } },
    icon(o.current ? 'check' : o.icon), h('span', { class: 'text', tabindex: '0', role: 'button', onkeydown: (e) => { if (e.key === 'Enter') o.go(); } }, o.name), o.meta, iconBtn('more', 'Actions for ' + o.name, (e) => { e.stopPropagation(); menu(e.currentTarget, o.menu()); }));
  if (o.drag) {
    el.addEventListener('dragstart', (e) => { app.drag = o.name; e.dataTransfer.setData('text/plain', o.name); });
    el.addEventListener('dragend', () => { app.drag = null; });
  }
  if (o.drop) {
    el.addEventListener('dragover', (e) => { if (app.drag && app.drag !== o.name) { e.preventDefault(); el.classList.add('over'); } });
    el.addEventListener('dragleave', () => el.classList.remove('over'));
    el.addEventListener('drop', (e) => { e.preventDefault(); el.classList.remove('over'); const a = app.drag, b = o.name; if (!a || a === b) return; const local = app.state.branches.some((x) => x.name === a); menu(e, [{ label: `Merge ${a} into ${b}`, icon: 'merge', run: () => act.merge(a, b) }, local && { label: `Rebase ${a} onto ${b}`, icon: 'rebase', run: () => act.rebase(b, a) }].filter(Boolean)); });
  }
  return el;
}
function jump(sha) {
  if (app.view !== 'history' || app.open || app.query) { app.view = 'history'; app.open = null; if (app.query) { app.query = ''; els.search.value = ''; loadLog().then(() => graph.select(sha, true)); } }
  select({ type: 'commit', sha }); center(); graph.select(sha, true);
}
function branchItems(b) {
  const cur = app.state.branch, me = b.name === cur;
  return [{ title: b.name }, !me && { label: 'Switch to this branch', icon: 'check', run: () => act.checkout(b.name) }, !me && cur && { label: `Merge into ${cur}…`, icon: 'merge', run: () => act.merge(b.name) }, !me && cur && { label: `Rebase ${cur} onto this…`, icon: 'rebase', run: () => act.rebase(b.name) }, !me && { label: `Compare with ${cur || 'current'}`, icon: 'list', run: () => compare(b.name) },
    me && { label: 'Merge another branch into this…', icon: 'merge', run: () => act.merge() }, me && { label: 'Rebase onto another branch…', icon: 'rebase', run: () => act.rebase() }, me && { label: 'Force push…', icon: 'up', run: act.forcePush }, null,
    { label: 'New branch from here…', icon: 'plus', run: () => act.createBranch(b.name) }, { label: 'Rename…', icon: 'file', run: () => act.renameBranch(b.name) }, { label: 'Copy name', icon: 'list', run: () => copy(b.name) }, null, { label: 'Delete…', icon: 'x', danger: true, disabled: me, run: () => act.deleteBranch(b.name) }].filter((x) => x !== false && x !== '');
}
function remoteItems(b) {
  const cur = app.state.branch;
  return [{ title: b.name }, { label: 'Check out', icon: 'check', run: () => act.checkout(b.name, 'remote') }, cur && { label: `Merge into ${cur}…`, icon: 'merge', run: () => act.merge(b.name) }, cur && { label: `Rebase ${cur} onto this…`, icon: 'rebase', run: () => act.rebase(b.name) }, { label: 'Compare with ' + (cur || 'current'), icon: 'list', run: () => compare(b.name) }, null, { label: 'New branch from here…', icon: 'plus', run: () => act.createBranch(b.name) }, { label: 'Copy name', icon: 'list', run: () => copy(b.name) }, null, { label: 'Delete from remote…', icon: 'x', danger: true, run: () => act.deleteRemoteBranch(b.name) }].filter((x) => x !== '');
}
function sidebar() {
  const s = app.state; if (!s) return;
  const y = els.side.scrollTop;
  const branches = s.branches.slice().sort((a, b) => (b.name === s.branch) - (a.name === s.branch));
  fill(els.side,
    section('Branches', branches, (b) => sideRow({ name: b.name, icon: 'branch', current: b.name === s.branch, drag: true, drop: true, title: b.name + (b.upstream ? `\nFollows ${b.upstream}${b.gone ? ' (deleted on the remote)' : ''}` : '') + '\nDouble-click to switch. Drag onto another branch to merge or rebase.',
      meta: h('small', { class: 'ab' }, b.ahead ? `↑${b.ahead}` : '', b.behind ? ` ↓${b.behind}` : '', b.gone ? 'gone' : ''), go: () => jump(b.sha), dbl: () => act.checkout(b.name), menu: () => branchItems(b) }), iconBtn('plus', 'New branch', () => act.createBranch())),
    section('Remotes', s.remotes, (b) => sideRow({ name: b.name, icon: 'cloud', drag: true, go: () => jump(b.sha), dbl: () => act.checkout(b.name, 'remote'), menu: () => remoteItems(b) }), iconBtn('more', 'Manage remotes', (e) => menu(e.currentTarget, [{ label: 'Add remote…', icon: 'plus', run: act.addRemote }, ...s.remoteList.map((r) => ({ label: `Remove ${r}…`, icon: 'x', danger: true, run: () => act.removeRemote(r) }))]))),
    section('Stashes', s.stashes, (x) => sideRow({ name: x.message, icon: 'stash', title: `${x.message}\n${fullDate(x.time)}`, go: () => select({ type: 'stash', sha: x.sha }), menu: () => stashItems(x) }), iconBtn('plus', 'Stash changes', act.stash)),
    section('Tags', s.tags, (t) => sideRow({ name: t.name, icon: 'tag', go: () => jump(t.sha), menu: () => [{ title: t.name }, { label: 'New branch from here…', icon: 'branch', run: () => act.createBranch(t.name) }, { label: 'Push tag', icon: 'up', run: () => act.pushTag(t.name) }, null, { label: 'Delete…', icon: 'x', danger: true, run: () => act.deleteTag(t.name) }] })));
  els.side.scrollTop = y;
}
const stashItems = (x) => [{ label: 'Restore and remove from list', icon: 'up', run: () => act.run('stashPop', { ref: x.sha }) }, { label: 'Restore and keep a copy', icon: 'stash', run: () => act.run('stashApply', { ref: x.sha }) }, null, { label: 'Delete…', icon: 'x', danger: true, run: () => act.stashDrop(x) }];
function commitItems(c) {
  const cur = app.state.branch || 'here';
  return [{ title: `${short(c.sha)}  ${c.subject}` }, { label: 'New branch here…', icon: 'branch', run: () => act.createBranch(c.sha) }, { label: 'View files at this commit', icon: 'folder', run: () => { app.view = 'files'; app.open = null; app.filesRef = c.sha; center(); filesView(); } }, { label: 'Check out this commit', icon: 'check', run: () => act.checkout(c.sha, 'commit') }, null,
    { label: `Cherry-pick onto ${cur}`, icon: 'plus', run: () => act.cherryPick(c.sha) }, { label: 'Revert this commit', icon: 'undo', run: () => act.revert(c.sha) }, { label: 'Edit commits from here…', icon: 'list', run: () => act.editCommits(c.sha) }, { label: `Rebase ${cur} onto this…`, icon: 'rebase', run: () => act.rebase(c.sha) }, null,
    { label: 'Add tag…', icon: 'tag', run: () => act.tag(c.sha) }, { label: 'Copy commit ID', icon: 'list', run: () => copy(c.sha) }, null, { label: `Reset ${cur} to here…`, icon: 'warn', danger: true, run: () => act.reset(c.sha) }];
}
const commitMenu = (e, c) => menu(e, commitItems(c));

// ---------------------------------------------------------------- centre
function center() {
  const s = app.state; if (!s) return;
  const tab = (v, l) => h('button', { type: 'button', 'aria-pressed': String(app.view === v), onclick: () => { app.view = v; app.open = null; app.filesRef = ''; center(); if (v === 'files') filesView(); } }, l);
  fill(els.tabs, tab('history', 'History'), tab('files', 'Files'));
  if (app.open) { if (els.openEl && els.openEl.parentNode !== els.center) fill(els.center, els.openEl); return; }
  els.openEl = null;
  if (app.view === 'files') { if (els.files.parentNode !== els.center) fill(els.center, h('div', { class: 'bar' }, els.tabs), els.files); return; }
  if (graph.el.parentNode !== els.center) { const y = els.gy || 0; fill(els.center, h('div', { class: 'bar' }, els.tabs, h('span', { class: 'grow' }), els.scope, els.search), graph.el); graph.el.scrollTop = y; }
  els.scope.value = app.scope || '';
  const refs = new Map(), put = (r, type) => { const l = refs.get(r.sha) || []; l.push({ name: r.name, type, current: type === 'local' && r.name === s.branch, title: r.name }); refs.set(r.sha, l); };
  s.branches.filter((b) => b.name === s.branch).forEach((b) => put(b, 'local')); s.branches.filter((b) => b.name !== s.branch).forEach((b) => put(b, 'local'));
  s.remotes.forEach((b) => put(b, 'remote')); s.tags.forEach((t) => put(t, 'tag'));
  let items = app.commits;
  if (!app.flat && changed()) items = [{ sha: 'WIP', parents: s.head ? [s.head] : [], subject: `${n(changed(), 'uncommitted change')}` }, ...items];
  const full = !app.flat && app.commits.length >= app.limit;
  graph.sel = app.sel.type === 'wip' ? 'WIP' : app.sel.sha;
  graph.set(items, refs, app.flat, full && (() => { app.limit *= 3; loadLog(); }));
  els.center.querySelector('.none')?.remove();
  if (!items.length) els.center.append(h('p', { class: 'empty-note none' }, app.query ? `No commits match “${app.query}”.` : 'No commits yet. Add a file to this folder, then commit it here.'));
}

async function showFile(o, quiet) {
  if (!quiet) { if (graph.el.isConnected) els.gy = graph.el.scrollTop; app.open = o; right(true); banner(); }
  const s = app.state, my = els.fseq = (els.fseq || 0) + 1; let data;
  try {
    if (o.kind === 'conflict') {
      if (!s.conflicts.some((c) => c.path === o.path)) { closeFile(); return; }
      data = await api('file', { path: o.path }).catch(() => ({ binary: true }));
    } else {
      if (quiet) { // it may have moved between staged and unstaged, or gone
        const has = (l) => l.some((f) => f.path === o.path);
        if (!has(o.kind === 'staged' ? s.staged : s.unstaged)) { if (o.kind !== 'staged' && has(s.staged)) o.kind = 'staged'; else if (o.kind === 'staged' && has(s.unstaged)) o.kind = s.unstaged.find((f) => f.path === o.path).status === '?' ? 'untracked' : 'unstaged'; else { closeFile(); return; } right(true); }
      }
      data = await api('diff', o);
    }
  } catch (e) { if (!quiet) { closeFile(); act.fail(e); } return; }
  if (app.open !== o || my !== els.fseq) return;
  const sig = JSON.stringify([data, o.kind]);
  if (quiet && sig === els.fsig) return;
  els.fsig = sig;
  const y = quiet ? els.openEl?.querySelector('.diff-body')?.scrollTop : 0;
  const draw = () => {
    let el;
    if (o.kind === 'conflict') {
      const op = s.op || { ours: 'current', theirs: 'incoming' }, fin = async (body) => { app.open = null; const r = await act.run('resolve', { path: o.path, ...body }); if (r && app.state.conflicts.length) openConflict(app.state.conflicts[0]); else center(); };
      el = conflictView(data.binary || data.tooLarge ? null : data.text, { path: o.path, kind: o.code, ours: op.ours, theirs: op.theirs, onClose: closeFile, save: (t) => fin({ mode: 'content', message: t }), side: (w) => fin({ mode: w }) });
    } else {
      const hunk = (mode) => (id) => act.run('hunk', { ...o, hunk: id, mode });
      const f = { path: o.path, orig: o.orig, status: o.kind === 'untracked' ? '?' : 'M' };
      el = diffView(data, { path: o.path, orig: o.orig, onClose: closeFile, redraw: draw,
        actions: { unstaged: [btn('Stage file', () => act.run('stage', { paths: [o.path] })), btn('Discard…', () => act.discard([f]))], untracked: [btn('Stage file', () => act.run('stage', { paths: [o.path] })), btn('Delete…', () => act.discard([f]))], staged: [btn('Unstage file', () => act.run('unstage', { paths: [o.path, o.orig].filter(Boolean) }))] }[o.kind] || [btn('File history', () => fileHistory(o.path, o.kind === 'commit' ? o.ref : ''))],
        hunkActions: { unstaged: (id) => [btn('Stage', () => hunk('stage')(id)), btn('Discard…', () => dialog({ title: 'Discard this part?', danger: true, body: h('p', {}, 'These lines go back to how they were. This cannot be undone.'), ok: 'Discard', submit: () => act.call('hunk', { ...o, hunk: id, mode: 'discard' }) }))], staged: (id) => [btn('Unstage', () => hunk('unstage')(id))] }[o.kind] });
    }
    els.openEl = el; fill(els.center, el);
    if (y) el.querySelector('.diff-body').scrollTop = y;
  };
  draw();
}
function closeFile() { app.open = null; els.openEl = null; center(); right(true); banner(); }
const openConflict = (c) => showFile({ path: c.path, kind: 'conflict', code: c.conflict });

// ---------------------------------------------------------------- files
async function filesView() {
  const ref = app.filesRef || ''; let list;
  const wrap = els.files;
  if (wrap.dataset.key !== app.repo + ref) { app.file = null; app.dirs = new Set(); wrap.dataset.key = app.repo + ref; }
  try { list = await api('files', { ref }); } catch (e) { return fill(wrap, h('p', { class: 'empty-note' }, e.message)); }
  if (ref !== (app.filesRef || '')) return;
  const tree = {}; // folders are objects, files are strings
  for (const p of list) { let t = tree; const s = p.split('/'), f = s.pop(); for (const d of s) t = t['/' + d] ||= {}; t[f] = p; }
  const status = new Map([...app.state.staged, ...app.state.unstaged, ...app.state.conflicts].map((f) => [f.path, f.status]));
  const box = h('div', { class: 'tree', role: 'tree' }), view = wrap.querySelector('.file-view') || h('div', { class: 'file-view' }), q = h('input', { type: 'search', placeholder: 'Find a file', 'aria-label': 'Find a file', oninput: () => draw() });
  const file = (p, label, d) => { const b = h('button', { type: 'button', role: 'treeitem', class: app.file === p ? 'sel' : '', title: p, onclick: () => { app.file = p; draw(); showBlob(p, ref, view); } }, icon('file'), h('span', { class: 'text' }, label), !ref && status.has(p) && h('i', { class: 'st s-' + (status.get(p) === '?' ? 'N' : status.get(p)) })); b.style.paddingLeft = 10 + d * 14 + 'px'; return b; };
  const nodes = (t, d, pre) => Object.keys(t).sort((a, b) => (b[0] === '/') - (a[0] === '/') || a.localeCompare(b)).map((k) => {
    if (typeof t[k] === 'string') return file(t[k], k, d);
    let key = pre + k, x = t[k], label = k.slice(1); // join chains of single folders, as in src/main/java
    for (let ks = Object.keys(x); ks.length === 1 && ks[0][0] === '/'; ks = Object.keys(x)) { label += ks[0]; key += ks[0]; x = x[ks[0]]; }
    const on = app.dirs.has(key), b = h('button', { type: 'button', role: 'treeitem', 'aria-expanded': String(on), onclick: () => { on ? app.dirs.delete(key) : app.dirs.add(key); draw(); } }, icon(on ? 'chev' : 'right'), h('span', { class: 'text' }, label));
    b.style.paddingLeft = 10 + d * 14 + 'px';
    return [b, on && nodes(x, d + 1, key)];
  });
  const draw = () => { const y = box.scrollTop, s = q.value.toLowerCase(); if (s) { const m = list.filter((p) => p.toLowerCase().includes(s)); fill(box, m.slice(0, 200).map((p) => file(p, p, 0)), !m.length && h('p', { class: 'empty-note' }, 'No files match.')); } else fill(box, nodes(tree, 0, ''), !list.length && h('p', { class: 'empty-note' }, 'No files yet.')); box.scrollTop = y; };
  draw();
  fill(wrap, h('div', { class: 'tree-col' }, h('div', { class: 'pad' }, q, h('p', { class: 'dim' }, ref ? ['At commit ', h('b', {}, short(ref)), ' ', btn('Show current files', () => { app.filesRef = ''; filesView(); }, { kind: 'link' })] : 'Your working folder')), box), view);
  if (!app.file) fill(view, h('p', { class: 'empty-note' }, 'Choose a file to read it, see its history, or find who last changed each line.'));
}
async function showBlob(path, ref, view, mode = 'text') {
  const tab = (m, l) => h('button', { type: 'button', 'aria-pressed': String(mode === m), onclick: () => showBlob(path, ref, view, m) }, l), body = h('div', { class: 'diff-body' }, h('p', { class: 'empty-note' }, 'Loading…')), re = langOf(path), [d, f] = splitPath(path);
  fill(view, h('div', { class: 'bar' }, h('div', { class: 'path', title: path }, h('span', { class: 'dim' }, d), h('b', {}, f)), h('span', { class: 'grow' }), h('div', { class: 'seg' }, tab('text', 'Content'), tab('blame', 'Who changed it'), tab('log', 'History'))), body);
  const cap = (rows, make) => { const t = h('tbody', {}, rows.slice(0, 4000).map(make)); fill(body, h('table', { class: 'blob' }, t), rows.length > 4000 && btn(`Show ${n(rows.length - 4000, 'more line')}`, (e) => { e.currentTarget.remove(); t.append(...rows.slice(4000).map((r, i) => make(r, i + 4000))); })); };
  try {
    if (mode === 'text') {
      const r = await api('file', { path, ref });
      if (r.text == null) return fill(body, h('p', { class: 'empty-note' }, r.tooLarge ? 'This file is too large to show here.' : 'This is a binary file.'));
      const l = r.text.split('\n'); if (l.at(-1) === '') l.pop();
      cap(l, (x, i) => h('tr', {}, h('td', { class: 'ln' }, String(i + 1)), h('td', { class: 'code' }, code(x.replace(/\r$/, ''), re))));
    } else if (mode === 'blame') {
      const r = await api('blame', { path, ref });
      cap(r.lines, (x, i) => { const c = r.commits[x.sha], first = i === 0 || r.lines[i - 1].sha !== x.sha, none = /^0+$/.test(x.sha); return h('tr', { class: first ? 'first' : '' }, h('td', { class: 'by' }, first && h('button', { type: 'button', disabled: none, title: none ? '' : `${c.subject}\n${c.author}, ${fullDate(c.time)}`, onclick: () => jump(x.sha) }, h('b', {}, none ? 'Not committed yet' : c.author), !none && h('span', {}, ago(c.time)))), h('td', { class: 'ln' }, String(i + 1)), h('td', { class: 'code' }, code(x.text.replace(/\r$/, ''), re))); });
    } else fill(body, historyList(await api('log', { path, ref, limit: 300 }), path));
  } catch (e) { fill(body, h('p', { class: 'empty-note' }, e.message)); }
}
const historyList = (cs, path) => cs.length ? h('div', { class: 'mini-log' }, cs.map((c) => h('button', { type: 'button', onclick: () => { select({ type: 'commit', sha: c.sha }, path); } }, h('b', {}, c.subject), h('span', { class: 'dim' }, `${c.author}, ${ago(c.time)}`), h('code', {}, short(c.sha))))) : h('p', { class: 'empty-note' }, 'This file has not been committed yet.');
async function fileHistory(path, ref) { try { const cs = await api('log', { path, ref, limit: 300 }); const d = dialog({ title: 'History of ' + splitPath(path)[1], wide: true, body: historyList(cs, path) }); d.el.addEventListener('click', (e) => { if (e.target.closest('.mini-log button')) d.close(); }); } catch (e) { act.fail(e); } }

// ---------------------------------------------------------------- right side
function select(sel, path) { app.sel = sel; if (app.open) { app.open = null; center(); } else graph.select(sel.type === 'wip' ? 'WIP' : sel.sha); right(false, path); }
async function compare(ref) { select({ type: 'compare', ref, sha: '' }); }

const LETTER = { M: 'Modified', A: 'Added', D: 'Deleted', R: 'Renamed', C: 'Copied', T: 'Type changed', '?': 'New', U: 'Conflict' };
function fileRow(f, onclick, actions) {
  const [d, name] = splitPath(f.path), st = f.status === '?' ? 'N' : f.status;
  const el = h('div', { class: 'file' + (app.open?.path === f.path && app.open.group === f.group ? ' sel' : ''), title: (f.orig ? f.orig + ' → ' : '') + f.path, onclick },
    h('i', { class: 'st s-' + st, title: LETTER[f.status] }, st === 'U' ? '!' : st), h('span', { class: 'text', tabindex: '0', role: 'button', onkeydown: (e) => { if (e.key === 'Enter') onclick(); } }, h('b', {}, name), h('span', { class: 'dim' }, d.slice(0, -1))),
    h('span', { class: 'nums' }, f.add > 0 && h('span', { class: 'good' }, '+' + f.add), f.del > 0 && h('span', { class: 'bad' }, '−' + f.del)), actions && h('span', { class: 'acts' }, actions));
  return el;
}
const stop = (fn) => (e) => { e.stopPropagation(); fn(); };
const MAXF = 500;
function group(title, files, row, action) {
  return files.length > 0 && h('section', { class: 'group' }, h('div', { class: 'sec' }, h('b', {}, title), h('small', {}, String(files.length)), h('span', { class: 'grow' }), action), files.slice(0, MAXF).map(row), files.length > MAXF && h('p', { class: 'empty-note' }, `${files.length - MAXF} more files are not listed.`));
}

async function right(keep, path) {
  const s = app.state, sel = app.sel; if (!s) return;
  if (sel.type === 'wip') return changes();
  if (keep && els.detail?.key === JSON.stringify(sel)) { els.detail.draw(); return; }
  const key = JSON.stringify(sel);
  if (els.detail?.key === key && !path) { if (els.right.firstChild !== els.detail.el) fill(els.right, els.detail.el); els.detail.draw(); return; }
  let d;
  try { d = sel.type === 'compare' ? await api('compare', { base: 'HEAD', ref: sel.ref }) : await api('detail', { ref: sel.sha, stash: sel.type === 'stash' }); } catch (e) { act.fail(e); app.sel = { type: 'wip' }; return changes(); }
  if (app.sel !== sel) return;
  const el = h('div', { class: 'detail' }), list = h('div', { class: 'list' });
  const kind = (f) => sel.type === 'compare' ? { kind: 'compare', base: 'HEAD', ref: sel.ref } : { kind: 'commit', ref: f.sha || d.sha };
  const show = (f) => showFile({ path: f.path, orig: f.orig, ...kind(f) });
  const draw = () => fill(list, group(d.files.length === 1 ? 'Changed file' : 'Changed files', d.files, (f) => fileRow(f, () => show(f))), !d.files.length && h('p', { class: 'empty-note' }, 'No file changes.'));
  if (sel.type === 'compare') fill(el, h('div', { class: 'info' }, h('h2', {}, sel.ref), h('p', { class: 'dim' }, `What it has that ${s.branch || 'your commit'} does not: ${n(d.commits.length, 'commit')}, ${n(d.files.length, 'file')}.`), h('div', { class: 'line' }, btn('Merge…', () => act.merge(sel.ref), { icon: 'merge' })), h('details', {}, h('summary', {}, 'Commits'), historyList(d.commits))), list);
  else {
    const stashed = sel.type === 'stash' && s.stashes.find((x) => x.sha === sel.sha);
    fill(el, h('div', { class: 'info' }, h('h2', {}, stashed ? stashed.message : d.subject), d.body && !stashed && h('pre', { class: 'body' }, d.body),
      h('div', { class: 'author' }, h('i', { class: 'av h' + hue(d.email) }, initials(d.author)), h('div', {}, h('b', {}, d.author), h('span', { class: 'dim' }, fullDate(d.time) + (d.committer !== d.author ? `, committed by ${d.committer}` : '')))),
      stashed ? h('div', { class: 'line' }, btn('Restore', () => act.run('stashPop', { ref: d.sha }), { kind: 'primary' }), btn('More', (e) => menu(e.currentTarget, stashItems(stashed)), { icon: 'more' }))
        : h('div', { class: 'line' }, h('button', { type: 'button', class: 'sha', title: 'Copy the full ID', onclick: () => copy(d.sha) }, short(d.sha)), d.parents.map((p) => h('button', { type: 'button', class: 'sha dim', title: 'Go to parent commit', onclick: () => jump(p) }, '↑ ' + short(p))), h('span', { class: 'grow' }), btn('Actions', (e) => menu(e.currentTarget, commitItems(d)), { icon: 'chev' }))), list);
  }
  draw(); els.detail = { key, el, draw }; fill(els.right, el);
  if (path) { const f = d.files.find((x) => x.path === path) || (d.files.length === 1 && d.files[0]); if (f) show(f); else jump(d.sha); }
}

function commitBox() {
  const sum = h('input', { placeholder: 'What did you change?', 'aria-label': 'Commit summary', maxlength: '300', oninput: () => sync() }), desc = h('textarea', { rows: '3', placeholder: 'More detail (optional)', 'aria-label': 'Commit description' }), len = h('small', { class: 'dim' }), go = btn('Commit', () => commit(), { kind: 'primary wide-btn' });
  let old = null;
  const amend = h('input', { type: 'checkbox', onchange: async () => {
    if (amend.checked) { old = [sum.value, desc.value]; try { const d = await api('detail', { ref: 'HEAD' }); if (amend.checked) { sum.value = d.subject; desc.value = d.body; } } catch (e) { amend.checked = false; act.fail(e); } } else if (old) [sum.value, desc.value] = old;
    sync();
  } });
  const am = h('label', { class: 'check' }, amend, h('span', {}, 'Change the last commit instead'));
  const sync = () => {
    const s = app.state; if (!s) return;
    const all = !s.staged.length && s.unstaged.length > 0 && !amend.checked, pushed = amend.checked && s.upstream && !s.ahead;
    len.textContent = sum.value.length > 50 ? `${sum.value.length} characters. Short summaries read best.` : pushed ? 'This commit is already pushed. You will need to force push.' : '';
    fill(go, amend.checked ? 'Update last commit' : all ? 'Stage all and commit' : `Commit to ${s.branch || 'no branch'}`);
    go.disabled = !sum.value.trim() || s.conflicts.length > 0 || s.op?.kind === 'rebase' || (!s.staged.length && !all && !amend.checked && s.op?.kind !== 'merge'); am.hidden = !s.head || !!s.op;
  };
  const commit = async () => {
    if (go.disabled) return;
    if (!app.state.user) return act.identity(commit);
    go.disabled = true;
    try {
      const s = app.state; if (!s.staged.length && s.unstaged.length && !amend.checked) await api('stage', { all: true });
      await act.call('commit', { message: sum.value.trim() + (desc.value.trim() ? '\n\n' + desc.value.trim() : ''), amend: amend.checked });
      toast(amend.checked ? 'Last commit updated.' : 'Committed.', { action: 'Undo', run: act.undo }); sum.value = desc.value = ''; amend.checked = false; old = null;
    } catch (e) { if (e.code === 'identity') act.identity(commit); else act.fail(e); }
    sync();
  };
  const el = h('div', { class: 'commit', onkeydown: (e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) commit(); } }, sum, desc, len, am, go);
  els.commit = { el, sync, prep(m) { // offer git's own message for a merge, and take it back when the merge is over
    if (m && m !== this.last && !sum.value) { const l = m.split('\n').filter((x) => !x.startsWith('#')); this.auto = sum.value = l[0]; desc.value = l.slice(1).join('\n').trim(); } else if (!m && this.auto) { if (sum.value === this.auto) sum.value = desc.value = ''; this.auto = ''; }
    this.last = m;
  } };
}
function changes() {
  const s = app.state, c = els.commit;
  if (!els.changes) els.changes = h('div', { class: 'list' });
  if (els.changes.parentNode?.parentNode !== els.right) fill(els.right, h('div', { class: 'detail' }, els.changes, c.el));
  const y = els.changes.scrollTop, tagd = (l, g) => l.map((f) => ({ ...f, group: g })), st = tagd(s.staged, 'staged'), un = tagd(s.unstaged, 'unstaged');
  if (app.open) app.open.group = app.open.kind === 'staged' ? 'staged' : app.open.kind === 'conflict' ? 'conflict' : 'unstaged';
  fill(els.changes,
    group('Needs your decision', tagd(s.conflicts, 'conflict'), (f) => fileRow(f, () => openConflict(f))),
    group('Staged', st, (f) => fileRow(f, () => showFile({ path: f.path, orig: f.orig, kind: 'staged' }), iconBtn('minus', 'Unstage', stop(() => act.run('unstage', { paths: [f.path, f.orig].filter(Boolean) })))), btn('Unstage all', () => act.run('unstage', { all: true }), { kind: 'link' })),
    group('Changes', un, (f) => fileRow(f, () => showFile({ path: f.path, orig: f.orig, kind: f.status === '?' ? 'untracked' : 'unstaged' }), [iconBtn('undo', 'Discard…', stop(() => act.discard([f]))), iconBtn('plus', 'Stage', stop(() => act.run('stage', { paths: [f.path] })))]), [btn('Discard all…', () => act.discard(un), { kind: 'link' }), !s.conflicts.length && btn('Stage all', () => act.run('stage', { all: true }), { kind: 'link' })]),
    !changed() && h('div', { class: 'clean' }, icon('check'), h('b', {}, 'Nothing to commit'), h('p', { class: 'dim' }, 'Edit a file and it will show up here by itself.')));
  els.changes.scrollTop = y; c.prep(s.prepMsg); c.sync();
}

// ---------------------------------------------------------------- menus and palette
async function repoMenu() {
  const { recent } = await api('start').catch(() => ({ recent: [] }));
  menu(els.repo, [...recent.filter((p) => p !== app.repo).slice(0, 10).map((p) => ({ label: splitPath(p.replaceAll('\\', '/'))[1], hint: p, icon: 'folder', run: () => open(p) })), null, { label: 'Open another…', icon: 'plus', run: openFolder }, { label: 'Clone from a URL…', icon: 'cloud', run: cloneRepo }, { label: 'Start screen', icon: 'left', run: () => welcome() }]);
}
const branchMenu = () => palette('switch ');

function palette(start) {
  const s = app.state, need = (f) => () => f();
  const cmds = [['Commit changes', 'check', () => { select({ type: 'wip' }); center(); els.commit.el.querySelector('input').focus(); }], ['Pull', 'down', act.pull], ['Push', 'up', act.push], ['Force push…', 'up', act.forcePush], ['Fetch', 'sync', act.fetchAll], ['New branch…', 'branch', need(act.createBranch)], ['Merge a branch…', 'merge', need(act.merge)], ['Rebase…', 'rebase', need(act.rebase)], ['Stash changes…', 'stash', act.stash], ['Stage all', 'plus', () => act.run('stage', { all: true })], ['Unstage all', 'minus', () => act.run('unstage', { all: true })], s.undo && ['Undo: ' + s.undo, 'undo', act.undo], ['Browse files', 'folder', () => { app.view = 'files'; app.open = null; app.filesRef = ''; center(); filesView(); }], ['Add remote…', 'cloud', act.addRemote], ['Show activity', 'list', act.activity], ['Switch light or dark', 'sun', () => window.toggleTheme()], ['Open another repository…', 'folder', openFolder], ['Clone from a URL…', 'cloud', cloneRepo]].filter(Boolean);
  const all = [...cmds.map(([l, i, run]) => ({ l, i, run })), ...s.branches.filter((b) => b.name !== s.branch).map((b) => ({ l: 'Switch to ' + b.name, i: 'branch', run: () => act.checkout(b.name) })), ...s.remotes.map((b) => ({ l: 'Switch to ' + b.name, i: 'cloud', run: () => act.checkout(b.name, 'remote') }))];
  let hits = [], at = 0; const list = h('div', { class: 'pal-list', role: 'listbox' });
  const input = h('input', { autofocus: true, placeholder: 'Type a command, branch or commit', 'aria-label': 'Command', spellcheck: 'false', value: typeof start === 'string' ? start : '', oninput: () => { at = 0; draw(); }, onkeydown: (e) => { const d = { ArrowDown: 1, ArrowUp: -1 }[e.key]; if (d) { e.preventDefault(); at = (at + d + hits.length) % (hits.length || 1); draw(); } else if (e.key === 'Enter') { e.preventDefault(); if (hits[at]) go(hits[at]); } } });
  const go = (x) => { d.close(); x.run(); };
  const draw = () => {
    const w = input.value.toLowerCase().split(/\s+/).filter(Boolean); hits = all.filter((x) => w.every((t) => x.l.toLowerCase().includes(t))).slice(0, 60);
    const text = input.value.trim(); if (text && start !== 'switch ') hits.push({ l: `Search commits for “${text}”`, i: 'search', run: () => { app.view = 'history'; app.open = null; els.search.value = app.query = text; center(); loadLog(); } });
    if (start === 'switch ') hits.push({ l: 'New branch…', i: 'plus', run: () => act.createBranch() });
    fill(list, hits.map((x, i) => h('button', { type: 'button', role: 'option', 'aria-selected': String(i === at), class: i === at ? 'sel' : '', onclick: () => go(x) }, icon(x.i), h('span', { class: 'text' }, x.l)))); list.children[at]?.scrollIntoView({ block: 'nearest' });
  };
  const d = dialog({ title: 'Command', body: [input, list] }); d.el.classList.add('palette'); draw(); input.focus(); if (input.value) input.select();
  d.el.addEventListener('mousedown', (e) => { if (e.target === d.el) d.close(); });
}
addEventListener('keydown', (e) => {
  if (!app.state || document.querySelector('dialog[open]')) return;
  const mod = isMac ? e.metaKey : e.ctrlKey, typing = /INPUT|TEXTAREA|SELECT/.test(document.activeElement?.tagName);
  if (mod && e.key === 'k') { e.preventDefault(); palette(); } else if (mod && e.key === 'f') { e.preventDefault(); app.view = 'history'; app.open = null; center(); els.search.focus(); } else if (mod && e.key === 'z' && !typing && app.state.undo) { e.preventDefault(); act.undo(); } else if (e.key === 'Escape' && app.open && !document.querySelector('.menu')) closeFile();
});

api('start').then((r) => r.open ? open(r.open) : welcome()).catch((e) => fill(root, h('main', { class: 'welcome' }, h('p', {}, e.message))));
