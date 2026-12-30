// web/src/workbench.js
// The workbench page (web/workbench.html), what a bare `px0` opens. Bundled on
// its own into web/workbench.js by scripts/build-web.js. It shares the app's
// theme and status-bar metrics modules and nothing else, so it stays small.
// The server side is workbench.go and workbench_clone.go.
import { $, esc } from './state.js';
import { listThemes, currentTheme, setTheme, getStoredTheme, chooseThemePreference } from './theme.js';
import { showMetrics, initMetricsMenu } from './metricsview.js';
import { openTab, showProjects, syncTabs, initWorkbenchTabs, openTabs } from './workbenchtabs.js';
import { initRunSettings, openRunSettings } from './workbenchrun.js';
import { initServices, tickServices } from './workbenchservices.js';
import { SORTS, FILTERS, arrange, looksLikePath, marks, titleOf } from './projectlist.js';

const req = async (path, body) => {
  const opts = body === undefined ? {} : {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  };
  const r = await fetch(new URL(path, document.baseURI), opts);
  const j = await r.json();
  if (j.error) throw new Error(j.error);
  return j;
};

const ICON_DIR = '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>';
const ICON_PR = '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/><circle cx="18" cy="18" r="2.5"/><path d="M6 8.5v7M18 15.5V9a3 3 0 0 0-3-3h-4"/><polyline points="13 4 11 6 13 8"/></svg>';

const ICON_GEAR = '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h10M18 7h2M4 17h2M10 17h10"/><circle cx="16" cy="7" r="2"/><circle cx="8" cy="17" r="2"/></svg>';

let state = { items: [], cwd: '', home: '', sep: '/' };
let browsePath = '';
let lastSig = '';
let pendingPR = ''; // the PR URL waiting for its clone to be chosen

/* ---------- theme ---------- */

// The server rendered the configured theme; a theme picked in this browser wins
// the same way it does in the app (theme-preference.js).
const configuredTheme = currentTheme();
setTheme(chooseThemePreference(getStoredTheme(), configuredTheme), false);

const themeMenu = $('#wb-theme-menu');
let themeSel = 0;
let themeBefore = null;

function placeThemeMenu() {
  const r = $('#btn-theme').getBoundingClientRect();
  themeMenu.style.bottom = (innerHeight - r.top + 6) + 'px';
  themeMenu.style.right = Math.max(8, innerWidth - r.right) + 'px';
}

function renderThemeMenu() {
  themeMenu.innerHTML = listThemes().map((t, i) => `<li role="option" data-id="${esc(t.id)}" aria-selected="${i === themeSel}">
    <span>${esc(t.name)}</span><span class="wb-faint">${esc(t.id === themeBefore ? 'current' : t.scheme)}</span></li>`).join('');
  themeMenu.children[themeSel]?.scrollIntoView({ block: 'nearest' });
}

// Like the app's Select Theme palette: arrows preview, Enter or click keeps,
// Esc restores the theme from before.
function openThemeMenu() {
  themeBefore = currentTheme();
  themeSel = Math.max(0, listThemes().findIndex(t => t.id === themeBefore));
  renderThemeMenu();
  themeMenu.hidden = false;
  placeThemeMenu();
}

function closeThemeMenu(keep) {
  if (themeMenu.hidden) return;
  themeMenu.hidden = true;
  if (keep) setTheme(currentTheme());
  else if (themeBefore) setTheme(themeBefore, false);
}

function previewTheme(i) {
  const all = listThemes();
  themeSel = (i + all.length) % all.length;
  setTheme(all[themeSel].id, false);
  renderThemeMenu();
}

$('#btn-theme').addEventListener('click', e => {
  e.stopPropagation();
  if (themeMenu.hidden) openThemeMenu();
  else closeThemeMenu(true);
});
themeMenu.addEventListener('click', e => {
  const li = e.target.closest('li[data-id]');
  if (!li) return;
  setTheme(li.dataset.id, false);
  closeThemeMenu(true);
});
themeMenu.addEventListener('mousemove', e => {
  const li = e.target.closest('li[data-id]');
  if (!li) return;
  const i = [...themeMenu.children].indexOf(li);
  if (i !== themeSel) previewTheme(i);
});
addEventListener('click', e => {
  if (!e.target.closest('#wb-theme-menu, #btn-theme')) closeThemeMenu(false);
});
addEventListener('keydown', e => {
  if (themeMenu.hidden) return;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    previewTheme(themeSel + (e.key === 'ArrowDown' ? 1 : -1));
  } else if (e.key === 'Enter') {
    e.preventDefault();
    closeThemeMenu(true);
  } else if (e.key === 'Escape') {
    closeThemeMenu(false);
  }
});

/* ---------- status bar ---------- */

async function refreshMetrics() {
  try {
    showMetrics(await req('api/metrics'));
  } catch {}
}
initMetricsMenu(refreshMetrics);

/* ---------- helpers ---------- */

// It floats: a line in the page would move the rows from under the pointer.
let msgTimer = 0;
const msg = (text, ok = false) => {
  const el = $('#wb-msg');
  el.classList.toggle('ok', ok);
  el.textContent = text || '';
  el.hidden = !text;
  clearTimeout(msgTimer);
  if (ok && text) msgTimer = setTimeout(() => { el.hidden = true; }, 10000);
};
$('#wb-msg').addEventListener('click', () => msg(''));

const ago = ms => {
  const s = Math.max(0, (Date.now() - ms) / 1000);
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + 'm ago';
  if (s < 86400) return Math.floor(s / 3600) + 'h ago';
  if (s < 86400 * 30) return Math.floor(s / 86400) + 'd ago';
  return new Date(ms).toLocaleDateString();
};

const tildify = p => (state.home && (p === state.home || p.startsWith(state.home + state.sep)) ? '~' + p.slice(state.home.length) : p);
const looksLikeURL = v => /^[a-z]+:\/\//i.test(v.trim());
const mark = (text, q) => {
  let html = '', at = 0;
  for (const [s, e] of marks(text, q)) {
    html += esc(text.slice(at, s)) + '<mark>' + esc(text.slice(s, e)) + '</mark>';
    at = e;
  }
  return html + esc(text.slice(at));
};

/* ---------- folder completion ---------- */

// attachComplete turns a text input into a folder path field: as you type, it
// lists folders whose names start with the last path element. Tab (or a
// click) completes into the highlighted folder and lists its subfolders;
// Enter submits the highlighted folder if one was picked with the arrows.
function attachComplete(input, list, onFolder, wanted = () => true) {
  let items = [];
  let sel = -1;
  let seq = 0;
  let timer = 0;

  const close = () => { list.hidden = true; items = []; sel = -1; input.setAttribute('aria-expanded', 'false'); };
  const render = () => {
    const prefix = (input.value.match(/[^/\\]*$/) || [''])[0];
    list.innerHTML = items.map((e, i) => `<li role="option" data-i="${i}" aria-selected="${i === sel}">
      <span class="wb-ico">${ICON_DIR}</span>
      <span class="wb-sg-name"><b>${esc(e.name.slice(0, prefix.length))}</b>${esc(e.name.slice(prefix.length))}</span>
      ${e.git ? '<span class="wb-git">git</span>' : ''}
      <span class="wb-sg-path">${esc(e.path)}</span></li>`).join('');
    list.hidden = !items.length;
    input.setAttribute('aria-expanded', String(!list.hidden));
    list.children[sel]?.scrollIntoView({ block: 'nearest' });
  };
  const fetchNow = async () => {
    const q = input.value;
    if (!q.trim() || looksLikeURL(q) || !wanted(q)) { seq++; close(); return; }
    const my = ++seq;
    let r;
    try {
      r = await req('api/wb/complete?' + new URLSearchParams({ q }));
    } catch { return; }
    if (my !== seq || document.activeElement !== input) return;
    items = r.entries || [];
    sel = -1;
    render();
  };
  const refresh = () => { clearTimeout(timer); timer = setTimeout(fetchNow, 60); };
  const accept = i => {
    const e = items[i];
    if (!e) return;
    input.value = e.path;
    onFolder?.(e.path);
    input.focus();
    fetchNow();
  };

  input.addEventListener('input', refresh);
  input.addEventListener('focus', () => { if (input.value) refresh(); });
  input.addEventListener('blur', () => setTimeout(close, 150));
  input.addEventListener('keydown', e => {
    if (list.hidden || !items.length) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + items.length + 1) % (items.length + 1);
      if (sel === items.length) sel = -1;
      render();
    } else if (e.key === 'Tab' && !e.shiftKey) {
      e.preventDefault();
      accept(sel >= 0 ? sel : 0);
    } else if (e.key === 'Enter' && sel >= 0) {
      input.value = items[sel].path;
      close();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      close();
    }
  });
  list.addEventListener('mousedown', e => {
    const li = e.target.closest('li[data-i]');
    if (!li) return;
    e.preventDefault(); // keep focus in the input
    accept(Number(li.dataset.i));
  });
  return { close };
}

/* ---------- projects ---------- */

const SORT_KEY = 'px0-wb-sort';
let sort = 'recent';
try { sort = localStorage.getItem(SORT_KEY) || sort; } catch {}
let filter = 'all';
let chosen = ''; // the row the arrow keys are at
const appBusy = new Map(); // project id -> what its Start or Stop button says meanwhile

// A redraw between press and release would lose the click, so it waits.
let pressed = false, redraw = false;
const release = () => {
  pressed = false;
  if (redraw) setTimeout(() => { if (redraw && !pressed) renderRecent(); }); // after the click itself
};
// Menus of the system (a select's, or the right-click one) keep the release to
// themselves, so those presses do not count, and a move with no button down ends any.
addEventListener('pointerdown', e => { pressed = e.button === 0 && !e.ctrlKey && !(/** @type {Element} */ (e.target).closest?.('select')); }, true);
addEventListener('pointermove', e => { if (pressed && !e.buttons) release(); }, true);
for (const type of ['pointerup', 'pointercancel', 'blur']) addEventListener(type, release, true);

const query = () => { const v = $('#wb-target').value; return looksLikePath(v) ? '' : v.trim(); };

// A click opens a project tab. The row is still a plain link to the workspace
// on its own, for Cmd/Ctrl-click into a browser tab; the holding page there
// starts it.
function rowHtml(it) {
  const pr = it.kind === 'pr';
  const title = titleOf(it);
  const q = query();
  const sub = it.state === 'starting' && it.progress ? it.progress : pr ? `${it.repo}#${it.number}` : tildify(it.path);
  const st = it.state === 'stopped' && !it.error ? '' :
    `<span class="wb-state ${esc(it.state)}" title="${esc(it.error || it.state)}">${esc(it.state === 'stopped' ? 'exited' : it.state)}</span>`;
  const app = it.app;
  const live = app && (app.state === 'starting' || app.state === 'running');
  const appHtml = !app ? '' : `<span class="wb-app">
      ${app.state === 'stopped' ? '' : `<span class="wb-state ${esc(app.state)}" title="${esc(app.error || 'app ' + app.state)}">${esc(live && app.port ? ':' + app.port : 'app ' + app.state)}</span>`}
      ${app.state === 'running' && app.port ? '<button type="button" class="wb-btn" data-act="app-visit" title="Open the running app in a new tab">Visit</button>' : ''}
      ${app.state === 'stopped' ? '' : '<button type="button" class="wb-btn" data-act="app-log">Log</button>'}
      ${app.setup ? '<button type="button" class="wb-btn" data-act="app-settings" title="Say which command runs this project">Set up run</button>' : `<button type="button" class="wb-btn wb-icon" data-act="app-settings" title="Run settings" aria-label="Run settings">${ICON_GEAR}</button>
      <button type="button" class="wb-btn wb-go${live ? '' : ' start'}" data-act="${live ? 'app-stop' : 'app-start'}"${appBusy.has(it.id) ? ' disabled' : ''} title="${live ? 'Stop the app' : 'Run the app without opening the project'}">${appBusy.get(it.id) || (live ? 'Stop' : 'Start')}</button>`}
    </span>`;
  return `<li><a class="wb-row${it.id === chosen ? ' chosen' : ''}" href="${esc(it.href)}" draggable="false" data-id="${esc(it.id)}">
    <span class="wb-ico${pr ? ' pr' : ''}">${pr ? ICON_PR : ICON_DIR}</span>
    <span class="wb-text"><span class="wb-title" title="${esc(title)}">${mark(title, q)}</span><span class="wb-sub" title="${esc(sub)}">${mark(sub, q)}</span></span>
    ${st}
    ${appHtml}
    <span class="wb-when">${esc(ago(it.lastOpened))}</span>
    <span class="wb-acts">
      <button type="button" data-act="pin" class="${it.pinned ? 'on' : ''}" title="${it.pinned ? 'Unpin' : 'Pin to top'}" aria-label="${it.pinned ? 'Unpin' : 'Pin'}">${it.pinned ? '★' : '☆'}</button>
      ${it.state === 'running' ? '<button type="button" data-act="stop" title="Close this workspace" aria-label="Close">■</button>' : ''}
      <button type="button" data-act="remove" title="Remove from the list" aria-label="Remove">✕</button>
    </span>
  </a></li>`;
}

function renderRecent() {
  if (pressed) { redraw = true; return; }
  redraw = false;
  const q = query();
  const projects = state.items.filter(i => i.kind !== 'pr');
  const allPRs = state.items.filter(i => i.kind === 'pr');
  const groups = arrange(projects, { query: q, sort, filter });
  const shown = groups.flatMap(g => g.items);
  const prs = arrange(allPRs, { query: q, sort }).flatMap(g => g.items);
  const all = [...shown, ...prs];
  if (!all.some(i => i.id === chosen)) chosen = q && all.length ? all[0].id : '';
  $('#wb-prs-panel').hidden = !prs.length;
  $('#wb-prs-n').textContent = String(prs.length);
  $('#wb-prs').innerHTML = prs.map(rowHtml).join('');
  $('#wb-recent').innerHTML = groups.map(g =>
    (g.title ? `<li class="wb-group">${esc(tildify(g.title))} <span>${g.items.length}</span></li>` : '') + g.items.map(rowHtml).join('')).join('');
  $('#wb-recent-empty').hidden = projects.length > 0;
  $('#wb-none').hidden = !projects.length || shown.length > 0;
  const f = FILTERS.find(x => x.id === filter) || FILTERS[0];
  $('#wb-none-text').textContent = q ? `No ${filter === 'all' ? '' : f.label.toLowerCase() + ' '}projects match “${q}”.` : `Nothing under ${f.label} right now.`;
  // The numbers are for what is searched for, so they say where the matches are.
  $('#wb-filters').innerHTML = FILTERS.map(x => {
    const n = arrange(projects, { query: q, filter: x.id }).reduce((sum, g) => sum + g.items.length, 0);
    return `<button type="button" data-filter="${x.id}" aria-pressed="${x.id === filter}">${x.label} <span>${n}</span></button>`;
  }).join('');
  $('#wb-clear').hidden = !$('#wb-target').value;
  const n = state.items.filter(i => i.state === 'running').length;
  const apps = state.items.filter(i => i.app?.state === 'running').length;
  $('#st-running').textContent = [n && `${n} open`, apps && `${apps} ${apps === 1 ? 'app' : 'apps'} running`].filter(Boolean).join(' · ');
}

async function refresh() {
  try {
    state = await req('api/wb/state?' + openTabs());
  } catch (e) {
    msg(e.message);
    return;
  }
  // Re-render only on change, so a periodic refresh cannot swallow a click mid-press.
  const sig = JSON.stringify(state.items);
  if (sig !== lastSig) {
    lastSig = sig;
    renderRecent();
  }
  if (tabsReady) syncTabs();
  else {
    tabsReady = true;
    initWorkbenchTabs({ req, items: () => state.items, runApp, refresh, runSettings: openRunSettings });
    initRunSettings({ req, refresh, runApp });
  }
  $('#st-ver').textContent = state.version ? 'v' + state.version : '';
  const cwd = $('#wb-cwd');
  cwd.hidden = !state.cwd || state.cwd === state.home;
  cwd.textContent = 'Open ' + state.cwd.split(state.sep).pop();
  cwd.title = 'Open the folder Javelin was started in: ' + state.cwd;
}

let tabsReady = false;

async function runApp(id, start, btn = null) {
  msg('');
  appBusy.set(id, start ? 'Starting…' : 'Stopping…');
  if (btn) {
    btn.disabled = true;
    btn.textContent = appBusy.get(id);
  }
  try {
    const r = await req('api/wb/app/' + (start ? 'start' : 'stop'), { id });
    if (r.needCommand) await openRunSettings(id, r.why);
  } catch (e) {
    msg(e.message);
    if ($('#wb-app').hidden) alert(e.message);
  }
  appBusy.delete(id);
  if (btn) btn.disabled = false;
  lastSig = ''; // redraw the button even when nothing changed
  await refresh();
}

/* ---------- opening ---------- */

async function open(target, clone) {
  msg('');
  try {
    const r = await req('api/wb/open', clone ? { target, clone } : { target });
    if (r.needClone) {
      askForClone(target, r.repo, r.managed);
      return;
    }
    cancelClone();
    clearSearch();
    await refresh(); // the tab needs the new item
    openTab(r.id, 'code');
  } catch (e) {
    msg(e.message);
  }
}

function askForClone(prURL, repo, managed) {
  pendingPR = prURL;
  $('#wb-clone-repo').textContent = repo;
  $('#wb-clone-dest').textContent = `into ${managed}, once; later pull requests reuse it`;
  $('#wb-clone-dest').title = managed;
  $('#wb-clone').hidden = false;
  $('#wb-open-here').textContent = 'Use as clone';
  document.body.classList.add('wb-clone-mode');
  $('#wb-clone-path').value = '';
  $('#wb-clone-path').focus();
}

function cancelClone() {
  pendingPR = '';
  $('#wb-clone').hidden = true;
  $('#wb-open-here').textContent = 'Open this folder';
  document.body.classList.remove('wb-clone-mode');
}

/* ---------- picking a folder ---------- */

// Nothing is listed until the user asks: the Mac app shows the system's folder
// picker, a browser the Browse panel.
function pick(what) {
  const native = /** @type {any} */ (window).webkit?.messageHandlers?.pick;
  if (native) { native.postMessage(what); return; }
  $('#wb-browse').hidden = false;
  if (!browsePath) browse(state.cwd);
  $('#wb-browse').scrollIntoView({ block: 'nearest' });
}

async function addProjects(path) {
  msg('');
  try {
    const r = await req('api/wb/add', { path });
    msg(r.added ? `Added ${r.added} ${r.added === 1 ? 'project' : 'projects'}.` : 'Those projects are already listed.', true);
  } catch (e) { msg(e.message); }
  refresh();
}

// The Mac app's answer, also to its File menu, which works from any tab.
/** @type {any} */ (window).px0Picked = async (what, path) => {
  showProjects(); // where a problem would be shown
  if (what === 'add') await addProjects(path);
  else if (what === 'clone' && pendingPR) open(pendingPR, path);
  else { cancelClone(); open(path); }
};

/* ---------- one file with every project ---------- */

const count = n => `${n} ${n === 1 ? 'project' : 'projects'}`;

$('#wb-export').addEventListener('click', async () => {
  msg('');
  try {
    const all = await req('api/wb/export');
    const text = JSON.stringify(all, null, 2) + '\n', name = 'javelin-projects.json';
    const native = /** @type {any} */ (window).webkit?.messageHandlers?.save;
    if (native) { native.postMessage({ name, text }); return; }
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([text], { type: 'application/json' }));
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 10000);
    msg(`Exported ${count(all.projects.length)} to ${name}. Run commands are in it as you typed them, so check for passwords before you share it.`, true);
  } catch (e) { msg(e.message); }
});
$('#wb-import').addEventListener('click', () => $('#wb-import-file').click());
$('#wb-import-file').addEventListener('change', async e => {
  const file = e.target.files[0];
  if (!file) return;
  msg('');
  try {
    let all;
    try { all = JSON.parse(await file.text()); } catch {}
    if (!all?.javelinProjects || !Array.isArray(all.projects)) throw new Error(`${file.name} is not a Javelin projects file.`);
    if (!confirm(`Import ${count(all.projects.length)} from ${file.name}?\n\nProjects already listed get the run settings in the file. Nothing is started.`)) return;
    const r = await req('api/wb/import', all);
    const done = [r.added && `Added ${count(r.added)}.`, r.updated && `Updated ${count(r.updated)}.`].filter(Boolean).join(' ') || 'Nothing new to import.';
    msg(done + (r.missing.length ? ` Not on this computer: ${r.missing.join(', ')}` : ''), !r.missing.length);
  } catch (err) { msg(err.message); }
  finally { e.target.value = ''; } // so that the same file can be chosen again
  refresh();
});

/* ---------- browse ---------- */

async function browse(path) {
  const params = new URLSearchParams({ path });
  if ($('#wb-hidden').checked) params.set('hidden', '1');
  let r;
  try {
    r = await req('api/wb/browse?' + params);
  } catch (e) {
    msg(e.message);
    return;
  }
  browsePath = r.path;
  // rtl keeps the end of a long path visible; the bidi isolate keeps it reading left to right.
  $('#wb-path').innerHTML = `<bdi>${esc(tildify(r.path))}</bdi>`;
  $('#wb-path').title = r.path;
  $('#wb-up').disabled = !r.parent;
  $('#wb-up').dataset.path = r.parent || '';
  $('#wb-dirs').innerHTML = r.entries.length ? r.entries.map(e => `<li><div class="wb-row" tabindex="0" data-path="${esc(e.path)}">
    <span class="wb-ico">${ICON_DIR}</span>
    <span class="wb-text"><span class="wb-title">${esc(e.name)}</span></span>
    ${e.git ? '<span class="wb-git">git</span>' : ''}
    <span class="wb-acts"><button type="button" data-act="open" title="Open ${esc(e.name)}">${pendingPR ? 'Use' : 'Open'}</button></span>
  </div></li>`).join('') : '<li class="wb-empty">No folders here.</li>';
}

// Opening a folder, or, while a PR waits for its clone, choosing it as that clone.
const useFolder = path => (pendingPR ? open(pendingPR, path) : open(path));

/* ---------- wiring ---------- */

const follow = path => { if (!$('#wb-browse').hidden) browse(path); };
// Registered before the folder list's own keys, which close that list.
$('#wb-target').addEventListener('keydown', e => {
  if (!$('#wb-suggest').hidden || e.isComposing) return;
  if (e.key === 'Escape') { e.preventDefault(); clearSearch(); return; }
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
  const rows = [...document.querySelectorAll('.wb-items .wb-row')];
  if (!rows.length) return;
  e.preventDefault();
  const at = rows.findIndex(r => r.dataset.id === chosen);
  const to = rows[at < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, at + (e.key === 'ArrowDown' ? 1 : -1)))];
  rows[at]?.classList.remove('chosen');
  chosen = to.dataset.id;
  to.classList.add('chosen');
  to.scrollIntoView({ block: 'nearest' });
});
$('#wb-target').addEventListener('input', () => { chosen = ''; renderRecent(); });
attachComplete($('#wb-target'), $('#wb-suggest'), follow, looksLikePath);

function clearSearch() {
  $('#wb-target').value = '';
  chosen = '';
  renderRecent();
}
$('#wb-clear').addEventListener('click', () => { clearSearch(); $('#wb-target').focus(); });
$('#wb-none-all').addEventListener('click', () => { filter = 'all'; clearSearch(); });
$('#wb-filters').addEventListener('click', e => {
  const b = e.target.closest('button[data-filter]');
  if (!b) return;
  filter = b.dataset.filter;
  renderRecent();
  $(`#wb-filters [data-filter="${filter}"]`)?.focus();
});
$('#wb-sort').innerHTML = SORTS.map(([id, label]) => `<option value="${id}">${label}</option>`).join('');
$('#wb-sort').value = SORTS.some(([id]) => id === sort) ? sort : 'recent';
$('#wb-sort').addEventListener('change', e => {
  sort = e.target.value;
  try { localStorage.setItem(SORT_KEY, sort); } catch {}
  renderRecent();
});
attachComplete($('#wb-clone-path'), $('#wb-clone-suggest'), follow);
$('#wb-pick').addEventListener('click', () => pick('open'));
$('#wb-add').addEventListener('click', () => pick('add'));
$('#wb-clone-pick').addEventListener('click', () => pick('clone'));
$('#wb-browse-close').addEventListener('click', () => { $('#wb-browse').hidden = true; });

$('#wb-open').addEventListener('submit', e => {
  e.preventDefault();
  const t = $('#wb-target').value.trim();
  if (!looksLikePath(t) && chosen) {
    const id = chosen;
    clearSearch();
    openTab(id);
    return;
  }
  if (!t) return;
  cancelClone();
  open(t);
});
$('#wb-clone-form').addEventListener('submit', e => {
  e.preventDefault();
  const p = $('#wb-clone-path').value.trim();
  if (p && pendingPR) open(pendingPR, p);
});
$('#wb-clone-managed').addEventListener('click', () => pendingPR && open(pendingPR, 'managed'));
$('#wb-clone-cancel').addEventListener('click', cancelClone);
$('#wb-cwd').addEventListener('click', () => open(state.cwd));
$('#wb-open-here').addEventListener('click', () => browsePath && useFolder(browsePath));
$('#wb-add-here').addEventListener('click', () => browsePath && addProjects(browsePath));
$('#wb-up').addEventListener('click', e => { const p = e.currentTarget.dataset.path; if (p) browse(p); });
$('#wb-hidden').addEventListener('change', () => browse(browsePath));

const itemClick = async e => {
  const btn = e.target.closest('button[data-act]');
  const row = e.target.closest('.wb-row');
  if (!btn) {
    if (!row || e.metaKey || e.ctrlKey || e.shiftKey) return;
    e.preventDefault();
    openTab(row.dataset.id);
    return;
  }
  e.preventDefault();
  const id = row.dataset.id;
  const it = state.items.find(i => i.id === id);
  try {
    if (btn.dataset.act === 'pin') await req('api/wb/pin', { id, pinned: !it?.pinned });
    else if (btn.dataset.act === 'stop') await req('api/wb/stop', { id });
    else if (btn.dataset.act === 'remove') {
      if (!confirm(`Remove ${titleOf(it)} from the list?\n\nIts run settings are forgotten. No files are deleted.`)) return;
      await req('api/wb/remove', { id });
    }
    else if (btn.dataset.act === 'app-start') await runApp(id, true, btn);
    else if (btn.dataset.act === 'app-stop') await runApp(id, false, btn);
    else if (btn.dataset.act === 'app-settings') await openRunSettings(id);
    else if (btn.dataset.act === 'app-log') openTab(id, 'app');
    else if (btn.dataset.act === 'app-visit') window.open(`http://localhost:${it.app.port}/`, '_blank', 'noopener');
  } catch (err) {
    msg(err.message);
  }
  refresh();
};
$('#wb-recent').addEventListener('click', itemClick);
$('#wb-prs').addEventListener('click', itemClick);

const dirAction = (row, act) => (act === 'open' ? useFolder(row.dataset.path) : browse(row.dataset.path));
$('#wb-dirs').addEventListener('click', e => {
  const row = e.target.closest('.wb-row');
  if (!row) return;
  const btn = e.target.closest('button[data-act]');
  dirAction(row, btn ? btn.dataset.act : 'browse');
});
$('#wb-dirs').addEventListener('keydown', e => {
  const row = e.target.closest('.wb-row');
  if (row && e.key === 'Enter' && e.target === row) dirAction(row, (e.metaKey || e.ctrlKey) ? 'open' : 'browse');
});

document.addEventListener('keydown', e => {
  if ($('#wb-app').hidden || $('#wb-run').open || !themeMenu.hidden) return;
  if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'f') {
    e.preventDefault();
    $('#wb-target').select();
    return;
  }
  // Typing anywhere on the page searches.
  if (e.metaKey || e.ctrlKey || e.altKey || e.key.length !== 1 || e.key === ' ' || ['INPUT', 'TEXTAREA', 'SELECT', 'PRE'].includes(document.activeElement?.tagName)) return;
  if (e.key === '/') e.preventDefault();
  $('#wb-target').focus();
});

// Keep states and the status bar current while the page is in view.
initServices(req);
const tick = () => {
  if (document.hidden) return;
  refresh();
  refreshMetrics();
  if (!$('#wb-app').hidden) tickServices();
};
setInterval(tick, 2000);
document.addEventListener('visibilitychange', tick);
tick();

// ?open=<url> comes from a workspace's holding page when a PR has no known
// clone: ask for it here.
const openParam = new URLSearchParams(location.search).get('open');
if (openParam) {
  history.replaceState(null, '', location.pathname);
  $('#wb-target').value = openParam;
  open(openParam);
}
