// web/src/workbenchservices.js
// The Services panel of the workbench: Homebrew services and Docker containers,
// as the brew and docker commands report them (workbench_services.go).
import { $, esc } from './state.js';

const SOURCE = { brew: 'Homebrew', docker: 'Docker' };
const EVERY_MS = 30000; // brew takes a second to answer, so not with every tick

let svcReq;
let sources = [];
let loading = false;
let loadedAt = 0;
let busy = ''; // key of the row being changed
let shownLog = null; // { source, id, name }

const keyOf = (source, id) => source + '\n' + id;

function serviceRow(src, s) {
  const on = s.state === 'running';
  const wait = busy === keyOf(src, s.id);
  const btn = (act, text) => `<button type="button" class="wb-btn" data-svc="${act}" ${busy ? 'disabled' : ''}>${text}</button>`;
  return `<li><div class="wb-row" data-source="${src}" data-ids="${esc(s.id)}" data-name="${esc(s.name)}">
    <span class="wb-state ${esc(s.state)}" title="${esc(s.state)}"></span>
    <span class="wb-text"><span class="wb-title">${esc(s.name)}</span>${s.detail ? `<span class="wb-sub">${esc(s.detail)}</span>` : ''}</span>
    <span class="wb-app">${(s.ports || []).map(p => `<span class="wb-faint">:${p}</span>`).join('')}
      ${wait ? '<span class="wb-faint">Working…</span>' : btn('log', 'Log') + (on ? btn('restart', 'Restart') + btn('stop', 'Stop') : btn('start', 'Start'))}
    </span></div></li>`;
}

function groupHead(src, group, items) {
  const on = items.some(s => s.state === 'running');
  const ids = items.map(s => s.id).join(' ');
  return `<li class="wb-svc-group" data-source="${src}" data-ids="${esc(ids)}" data-name="${esc(group)}"><span class="wb-title">${esc(group)}</span>
    <button type="button" class="wb-btn" data-svc="${on ? 'stop' : 'start'}" ${busy ? 'disabled' : ''}>${on ? 'Stop all' : 'Start all'}</button></li>`;
}

function drawServices() {
  let html = '';
  for (const src of sources) {
    html += `<li class="wb-svc-source">${SOURCE[src.source]}</li>`;
    if (src.note) {
      html += `<li class="wb-svc-note" data-source="${src.source}" data-ids="">${esc(src.note)}${src.engine ? ` <button type="button" class="wb-btn" data-svc="start-engine" ${busy ? 'disabled' : ''}>Start Docker</button>` : ''}</li>`;
      continue;
    }
    if (!src.items.length) html += `<li class="wb-svc-note">${src.source === 'docker' ? 'No containers.' : 'No services.'}</li>`;
    let group = '';
    for (const s of src.items) {
      if ((s.group || '') !== group) {
        group = s.group || '';
        if (group) html += groupHead(src.source, group, src.items.filter(x => x.group === group));
      }
      html += serviceRow(src.source, s);
    }
  }
  $('#wb-services').innerHTML = html || '<li class="wb-svc-note">Loading…</li>';
}

async function loadServices() {
  if (loading) return;
  loading = true;
  try {
    sources = (await svcReq('api/wb/services')).sources;
    if (!busy) svcMsg('', true);
  } catch (e) {
    svcMsg(e.message);
  }
  loadedAt = Date.now();
  loading = false;
  drawServices();
}

let failedAction = false;
function svcMsg(text, fromList = false) {
  if (fromList && failedAction) return; // a refresh must not wipe why an action failed
  $('#wb-services-msg').textContent = text;
  $('#wb-services-msg').hidden = !text;
}

async function act(row, action) {
  const { source, ids } = row.dataset;
  const list = ids ? ids.split(' ') : [];
  busy = keyOf(source, list.length === 1 ? list[0] : '');
  failedAction = false;
  svcMsg('');
  drawServices();
  try {
    await svcReq('api/wb/services/action', { source, action, ids: list });
    if (action === 'start-engine') { svcMsg('Docker is starting. This can take a minute.'); await dockerUp(); svcMsg(''); }
  } catch (e) {
    failedAction = true;
    svcMsg(e.message);
  }
  busy = '';
  await loadServices();
  if (shownLog && list.includes(shownLog.id)) showServiceLog(shownLog);
}

async function dockerUp() {
  for (let i = 0; i < 45; i++) {
    await new Promise(r => setTimeout(r, 2000));
    const now = (await svcReq('api/wb/services')).sources;
    if (!now.find(s => s.source === 'docker')?.note) return;
  }
  throw new Error('Docker has not answered yet. Look at its own window: it may be waiting for you.');
}

async function showServiceLog(what) {
  shownLog = what;
  const pre = $('#wb-services-log');
  $('#wb-services-log-h').textContent = what.name + ' log';
  $('#wb-services-logbox').hidden = false;
  try {
    const r = await svcReq('api/wb/services/log?' + new URLSearchParams({ source: what.source, id: what.id }));
    if (shownLog !== what) return;
    pre.textContent = r.text || 'The log is empty.';
  } catch (e) {
    if (shownLog === what) pre.textContent = e.message;
  }
  pre.scrollTop = pre.scrollHeight;
}

// Called with every tick of the page while the project list is on show.
export function tickServices() {
  if (!busy && Date.now() - loadedAt > EVERY_MS) loadServices();
}

export function initServices(req) {
  svcReq = req;
  drawServices();
  $('#wb-services').addEventListener('click', e => {
    const btn = e.target.closest('button[data-svc]');
    if (!btn || busy) return;
    const row = btn.closest('[data-source]');
    if (btn.dataset.svc === 'log') showServiceLog({ source: row.dataset.source, id: row.dataset.ids, name: row.dataset.name });
    else act(row, btn.dataset.svc);
  });
  $('#wb-services-refresh').addEventListener('click', () => { failedAction = false; loadServices(); if (shownLog) showServiceLog(shownLog); });
  $('#wb-services-log-close').addEventListener('click', () => { shownLog = null; $('#wb-services-logbox').hidden = true; });
}
