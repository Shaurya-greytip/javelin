// web/src/workbenchtabs.js
// The merged window: every project opened from the workbench is a tab, and each
// tab switches between its code (a px0 workspace), Git (Twig) and its running
// app's log. Views load when first shown, so a restored tab costs nothing until
// it is looked at.
import { $, esc } from './state.js';

const TABS_KEY = 'px0:workbench-tabs';
const VIEWS = ['code', 'git', 'app'];
const LABEL = { code: 'Code', git: 'Git', app: 'App' };

/** @type {{id: string, view: string}[]} */
let tabs = [];
let active = ''; // '' is the project list
let hooks; // { req, items }

const item = id => hooks.items().find(i => i.id === id);
const nameOf = id => { const it = item(id); return !it ? 'Project' : it.kind === 'pr' ? `${it.repo}#${it.number}` : it.title || it.path; };
const frameOf = (id, view) => /** @type {HTMLIFrameElement|null} */ (document.querySelector(`#wb-frames > [data-id="${CSS.escape(id)}"][data-view="${view}"]`));
const viewsOf = it => VIEWS.filter(v => v === 'code' || (it?.kind === 'dir' && (v === 'git' || it.app)));

// The Mac app (mac/) is one window, so its tabs can outlive it; browser windows
// each keep their own.
const DESKTOP = document.documentElement.classList.contains('px0-desktop');
const tabStore = () => (DESKTOP ? localStorage : sessionStorage);

function save() {
  try { tabStore().setItem(TABS_KEY, JSON.stringify({ tabs, active })); } catch {}
}

export function openTab(id, view) {
  let t = tabs.find(x => x.id === id);
  if (!t) { t = { id, view: 'code' }; tabs.push(t); }
  if (view) t.view = view;
  activate(id);
}

// Said with every state request, so that the server keeps the workspaces of
// tabs that are not on show, and with them what is not saved yet.
const WINDOW = Math.random().toString(36).slice(2);
export const openTabs = () => new URLSearchParams([['window', WINDOW], ...tabs.filter(t => frameOf(t.id, 'code')).map(t => ['open', t.id])]).toString();

export const showProjects = () => activate('');

function activate(id) {
  active = tabs.some(t => t.id === id) ? id : '';
  save();
  drawTabs();
  const t = tabs.find(x => x.id === active);
  $('#wb-app').hidden = !!t;
  document.title = t ? nameOf(t.id) + ' - Javelin' : 'Javelin';
  const turned = [];
  for (const el of /** @type {HTMLCollectionOf<HTMLElement>} */ ($('#wb-frames').children)) {
    const hide = !t || el.dataset.id !== t.id || el.dataset.view !== t.view;
    if (hide !== el.hidden) turned.push(el);
    el.hidden = hide;
  }
  // Hidden ones first: they free the connection that the one on show needs.
  turned.sort((a, b) => Number(b.hidden) - Number(a.hidden));
  for (const el of turned) if (el.dataset.view === 'code') try { /** @type {HTMLIFrameElement} */ (el).contentWindow.dispatchEvent(new Event('px0:shown')); } catch {}
  showLog(t && t.view === 'app' ? t.id : '');
  if (!t || t.view === 'app') return;
  if (!frameOf(t.id, t.view)) (t.view === 'git' ? loadGit : loadCode)(t.id);
  focusFrame(t);
}

function focusFrame(t) {
  const f = frameOf(t.id, t.view);
  if (f instanceof HTMLIFrameElement) f.focus();
}

function addFrame(id, view, src) {
  const f = document.createElement('iframe');
  f.dataset.id = id;
  f.dataset.view = view;
  f.title = `${nameOf(id)}: ${LABEL[view]}`;
  f.allow = 'clipboard-read; clipboard-write';
  f.src = src;
  $('#wb-frames').append(f);
  return f;
}

function loadCode(id) {
  const it = item(id);
  if (!it) return;
  const f = addFrame(id, 'code', new URL(it.href, document.baseURI).href);
  // Same origin, so the tab shortcuts can work while the editor has the focus.
  f.addEventListener('load', () => { try { f.contentWindow.addEventListener('keydown', onKey, true); } catch {} });
}

async function loadGit(id) {
  const box = document.createElement('div');
  box.className = 'wb-note';
  box.dataset.id = id;
  box.dataset.view = 'git';
  box.textContent = 'Starting Git…';
  $('#wb-frames').append(box);
  try {
    const r = await hooks.req('api/wb/git', { id });
    if (!box.isConnected) return;
    const f = addFrame(id, 'git', `http://${location.hostname}:${r.port}/#${r.token}`);
    f.hidden = box.hidden;
    box.remove();
  } catch (e) {
    box.innerHTML = `<p>${esc(e.message)}</p><button type="button" class="wb-btn">Try again</button>`;
    box.querySelector('button').onclick = () => { box.remove(); activate(active); };
  }
}

function isUnsaved(id) {
  try { return !!(/** @type {any} */ (frameOf(id, 'code')?.contentWindow)?.px0Unsaved?.()); } catch { return false; }
}

export function closeTab(id) {
  if (isUnsaved(id) && !confirm(`${nameOf(id)} has unsaved changes. Close it anyway?`)) return;
  const i = tabs.findIndex(t => t.id === id);
  if (i < 0) return;
  tabs.splice(i, 1);
  document.querySelectorAll(`#wb-frames > [data-id="${CSS.escape(id)}"]`).forEach(el => el.remove());
  // Free its memory, unless another browser window still shows it. The app, if
  // it is running, keeps running.
  setTimeout(() => { if (!tabs.some(t => t.id === id)) hooks.req('api/wb/stop', { id, idle: true, window: WINDOW }).catch(() => {}); }, 1000);
  activate(active === id ? (tabs[i] || tabs[i - 1])?.id || '' : active);
}

let drawn = '';
export function drawTabs() {
  const t = tabs.find(x => x.id === active);
  const dot = id => { const s = item(id)?.app?.state; return s && s !== 'stopped' ? `<span class="wb-state ${esc(s)}" title="App ${esc(s)}"></span>` : ''; };
  const views = t ? viewsOf(item(t.id)) : [];
  const html = `<button type="button" class="wb-tab${t ? '' : ' on'}" data-tab="" aria-current="${!t}">Projects</button>` +
    tabs.map(x => `<span class="wb-tab${x.id === active ? ' on' : ''}" title="${esc(item(x.id)?.path || nameOf(x.id))}">
      <button type="button" data-tab="${esc(x.id)}" aria-current="${x.id === active}">${dot(x.id)}${esc(nameOf(x.id))}</button>
      <button type="button" class="wb-tab-x" data-close="${esc(x.id)}" title="Close" aria-label="Close ${esc(nameOf(x.id))}">✕</button></span>`).join('') +
    '<span class="grow"></span>' +
    (views.length > 1 ? `<span class="wb-views" role="group" aria-label="View">${views.map(v => `<button type="button" data-view="${v}" aria-pressed="${v === t.view}">${LABEL[v]}</button>`).join('')}</span>` : '');
  if (html === drawn) return;
  drawn = html;
  const nav = $('#wb-tabs');
  const at = nav.scrollLeft;
  nav.innerHTML = html;
  nav.scrollLeft = at;
  nav.hidden = !tabs.length && !DESKTOP;
  nav.querySelector('.wb-tab.on')?.scrollIntoView({ block: 'nearest', inline: 'center' });
}

/* ---------- the app view ---------- */

let log = null; // { id, next, run, timer } of the log on show

function showLog(id) {
  if (log?.id === id) return;
  clearTimeout(log?.timer);
  log = id ? { id, next: 0, run: '', timer: 0 } : null;
  $('#wb-log').hidden = !id;
  $('#wb-log-text').textContent = '';
  if (log) { drawAppBar(); pollLog(log); }
}

export function drawAppBar() {
  if (!log) return;
  const app = item(log.id)?.app;
  const live = app && (app.state === 'starting' || app.state === 'running');
  $('#wb-log-h').textContent = !app ? '' : app.error || (app.port ? `Running on port ${app.port}` : { stopped: 'Not running', starting: 'Starting…', running: 'Running', failed: 'Failed' }[app.state]);
  $('#wb-log-visit').hidden = !(app?.state === 'running' && app.port);
  $('#wb-log-visit').href = app?.port ? `http://localhost:${app.port}/` : '#';
  const b = $('#wb-log-run');
  b.textContent = live ? 'Stop' : 'Start';
  b.dataset.act = live ? 'stop' : 'start';
  b.hidden = !!app?.setup;
  $('#wb-log-settings').textContent = app?.setup ? 'Set up run…' : 'Run settings…';
}

async function pollLog(mine) {
  if (!document.hidden) {
    try {
      const r = await hooks.req('api/wb/app/log?' + new URLSearchParams({ id: mine.id, from: String(mine.next), run: mine.run }));
      if (log !== mine) return;
      const pre = $('#wb-log-text');
      const follow = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 30;
      if (r.run !== mine.run) pre.textContent = '';
      if (r.lines.length) pre.append(r.lines.join('\n') + '\n');
      mine.next = r.next;
      mine.run = r.run;
      if (follow) pre.scrollTop = pre.scrollHeight;
    } catch {}
  }
  if (log === mine) mine.timer = setTimeout(() => pollLog(mine), 1000);
}

/* ---------- wiring ---------- */

// Cmd/Ctrl+Alt+] and [ as in IntelliJ's next and previous project window.
function onKey(e) {
  if (!(e.metaKey || e.ctrlKey) || !e.altKey || (e.code !== 'BracketRight' && e.code !== 'BracketLeft')) return;
  e.preventDefault();
  e.stopPropagation();
  const ids = ['', ...tabs.map(t => t.id)];
  activate(ids[(ids.indexOf(active) + (e.code === 'BracketRight' ? 1 : -1) + ids.length) % ids.length]);
}

// Drop tabs whose project was removed from the list, and refresh what is shown.
export function syncTabs() {
  const gone = tabs.filter(t => !item(t.id));
  if (gone.length) {
    tabs = tabs.filter(t => item(t.id));
    for (const g of gone) document.querySelectorAll(`#wb-frames > [data-id="${CSS.escape(g.id)}"]`).forEach(el => el.remove());
    activate(active);
  }
  drawTabs();
  drawAppBar();
}

export function initWorkbenchTabs(h) {
  hooks = h;
  addEventListener('keydown', onKey, true);
  $('#wb-tabs').addEventListener('click', e => {
    const b = e.target.closest('button');
    if (!b) return;
    if (b.dataset.close) closeTab(b.dataset.close);
    else if (b.dataset.view) openTab(active, b.dataset.view);
    else activate(b.dataset.tab);
  });
  $('#wb-tabs').addEventListener('auxclick', e => {
    const id = e.target.closest('.wb-tab')?.querySelector('[data-close]')?.dataset.close;
    if (e.button === 1 && id) closeTab(id);
  });
  $('#wb-log-run').addEventListener('click', e => h.runApp(log.id, e.currentTarget.dataset.act === 'start', e.currentTarget));
  $('#wb-log-settings').addEventListener('click', () => h.runSettings(log.id).catch(e => alert(e.message)));
  if (DESKTOP) {
    // The tab bar is the title bar: its empty part moves the window.
    $('#wb-tabs').addEventListener('mousedown', e => {
      if (e.button === 0 && !e.target.closest('button, .wb-tab')) /** @type {any} */ (window).webkit?.messageHandlers?.drag?.postMessage('');
    });
  }
  Object.assign(window, {
    // Closes the project on show; false when there is none.
    px0CloseTab: (id = active) => { if (!id) return false; closeTab(id); return true; },
    // Shows a workspace opened from inside another one, e.g. a pull request.
    px0OpenTab: async id => { await h.refresh(); openTab(id, 'code'); },
    // What quitting would lose, or ''.
    px0QuitWarning: () => {
      const dirty = tabs.filter(t => isUnsaved(t.id)).map(t => nameOf(t.id));
      const apps = h.items().filter(i => ['starting', 'running'].includes(i.app?.state)).map(i => i.title);
      return [dirty.length && 'Unsaved changes in: ' + dirty.join(', ') + '.', apps.length && 'This stops: ' + apps.join(', ') + '.'].filter(Boolean).join('\n');
    },
  });
  try {
    const s = JSON.parse(tabStore().getItem(TABS_KEY) || '{}');
    tabs = (s.tabs || []).filter(t => item(t.id) && VIEWS.includes(t.view));
    active = s.active || '';
  } catch {}
  activate(active);
}
