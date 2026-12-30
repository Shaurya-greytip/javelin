// The Agent menu in the status bar: choose the coding agent, or set one up.

import { $, esc, S, api, apiPost } from './state.js';
import { copyToClipboard, showToast } from './ui.js';
import { on } from './bus.js';
import { selectAgent, loadAgentAsync, modelOptionsHtml } from './agent.js';

const agentChip = $('#st-agent');
const agentMenuEl = $('#agent-menu');
const AGENT_LABELS = { claude: 'Claude', grok: 'Grok Build', agy: 'Gemini' };
let agentRows = null;       // the last answer, shown while asking again
let agentTerminal = false;  // whether Javelin can open a Terminal window here
let agentAwaited = '';      // being set up in Terminal; chosen once it is ready
let agentAwaitedAt = 0;
let agentTimer = 0;
let agentAsking = false;
let modelTyping = false;    // the model's name is being typed in

const agentReady = a => a.installed && a.signedIn !== false;

function drawAgentChip() {
  if (!agentChip) return;
  const name = S.meta?.agent || '';
  agentChip.textContent = name ? AGENT_LABELS[name] || name : 'Agent';
  agentChip.dataset.state = name ? 'ready' : 'off';
  agentChip.title = name ? 'Coding agent for edits (Click to change)' : 'No coding agent chosen (Click to set one up)';
}

function agentRowHtml(a) {
  const mine = a.name === S.meta?.agent;
  const pinned = !!S.meta?.agentPinned;
  let dot = 'missing', meta = 'Not installed', act = '';
  const button = (kind, label, cls) => `<button class="lsp-btn ${cls}" data-act="${kind}" data-name="${esc(a.name)}">${label}</button>`;
  if (a.name === agentAwaited && !agentReady(a)) {
    dot = 'starting'; meta = 'Finish in Terminal'; act = button('setup', 'Try again', 'lsp-btn-copy');
  } else if (!a.installed) {
    act = agentTerminal ? button('setup', 'Set up', 'lsp-btn-install') : button('copy', 'Copy command', 'lsp-btn-copy');
  } else if (a.signedIn === false) {
    dot = 'stopped'; meta = 'Not signed in';
    act = agentTerminal ? button('setup', 'Sign in', 'lsp-btn-install') : '';
  } else {
    dot = 'ready'; meta = a.signedIn ? 'Signed in' : 'Installed';
    act = mine ? '<span class="lsp-meta-dim">In use</span>' : pinned ? '' : button('use', 'Use', 'lsp-btn-start');
    if (a.signedIn == null && agentTerminal && AGENT_LABELS[a.name]) act = button('setup', 'Sign in', 'lsp-btn-copy') + act;
  }
  return `<div class="lsp-server-row"><div class="lsp-server-info"><span class="lsp-dot ${dot}"></span>` +
    `<span class="lsp-server-name">${esc(a.label)}</span><span class="lsp-server-lang">${esc(a.by || '')}</span></div>` +
    `<span class="lsp-server-meta">${meta}</span>${act}</div>`;
}

const OTHER = '\n'; // no model is called this

function modelRowHtml(h) {
  const label = `<span class="agent-model-label">Model for ${esc(AGENT_LABELS[h.name] || h.name)}</span>`;
  if (modelTyping) {
    return `<div class="agent-model-row">${label}<input class="agent-model-select" aria-label="Model name" placeholder="Name, then Enter" spellcheck="false" autocomplete="off"></div>`;
  }
  const models = h.models || [];
  return `<div class="agent-model-row">${label}<select class="agent-model-select" aria-label="Model">` +
    modelOptionsHtml(models, S.meta.agentModel) + `<option value="${OTHER}">Other…</option></select></div>` +
    (models.length ? '' : '<div class="agent-menu-note">This agent did not list its models. Choose Other… to type a name.</div>');
}

function drawAgentMenu() {
  if (!agentMenuEl || agentMenuEl.hidden) return;
  const current = (S.meta?.agents || []).find(h => h.name === S.meta?.agent);
  agentMenuEl.innerHTML = '<div class="lsp-menu-head"><span>Coding Agent</span></div><div class="lsp-server-list">' +
    (agentRows ? agentRows.map(agentRowHtml).join('') : '<div class="lsp-empty-note">Looking for agents…</div>') + '</div>' + (current ? modelRowHtml(current) : '') +
    '<div class="agent-menu-note">' + (S.meta?.agentPinned ? 'Fixed for this run by -agent.' :
      'Each agent has its own sign-in, so you can use a different account for each. The one in use can edit files in this project.') + '</div>';
  const r = agentChip.getBoundingClientRect();
  agentMenuEl.style.bottom = (innerHeight - r.top + 6) + 'px';
  agentMenuEl.style.right = Math.max(8, innerWidth - Math.max(r.right, 396)) + 'px';
}

async function refreshAgentRows() {
  if (agentAsking) return;
  agentAsking = true;
  try {
    const j = await api('/api/agent/setup');
    agentRows = j.agents || [];
    agentTerminal = !!j.terminal;
    const done = agentRows.find(a => a.name === agentAwaited && agentReady(a));
    if (done && done.signedIn) {
      agentAwaited = '';
      await useAgent(done.name);
    }
  } catch (e) {
    if (agentMenuEl && !agentMenuEl.hidden) showToast('!', e.message || 'Could not look for agents');
    closeAgentMenu();
  } finally {
    agentAsking = false;
  }
  // Never redraw under an open model list or a name being typed.
  if (!agentMenuEl?.contains(document.activeElement) || !/SELECT|INPUT/.test(document.activeElement?.tagName || '')) drawAgentMenu();
}

async function useAgent(name) {
  if (await selectAgent(name, m => showToast('!', m))) {
    showToast('✓', `${AGENT_LABELS[name] || name} will make your edits. Select code and click Edit Inline.`);
  }
}

function openAgentMenu() {
  if (!agentMenuEl) return;
  agentMenuEl.hidden = false;
  drawAgentMenu();
  refreshAgentRows();
  clearInterval(agentTimer);
  // Setup happens in another window; notice when it is done.
  agentTimer = setInterval(() => {
    if (agentAwaited && Date.now() - agentAwaitedAt > 10 * 60_000) agentAwaited = '';
    if (agentAwaited) refreshAgentRows();
    else if (agentMenuEl.hidden) clearInterval(agentTimer);
  }, 3000);
}

function closeAgentMenu() {
  if (!agentMenuEl || agentMenuEl.hidden) return;
  agentMenuEl.hidden = true;
  modelTyping = false;
  if (!agentAwaited) clearInterval(agentTimer);
}

export function initAgentMenu() {
  if (!agentChip || !agentMenuEl) return;
  drawAgentChip();
  on('agent:meta', () => { drawAgentChip(); drawAgentMenu(); });
  on('agent:setup', () => setTimeout(openAgentMenu)); // after the click that asked for it
  const toggle = () => (agentMenuEl.hidden ? openAgentMenu() : closeAgentMenu());
  agentChip.addEventListener('click', toggle);
  agentChip.addEventListener('keydown', e => {
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); toggle(); }
  });
  agentMenuEl.addEventListener('click', async e => {
    e.stopPropagation(); // a redraw detaches the button, which would look like a click outside
    const b = /** @type {HTMLElement} */ (e.target).closest('button');
    if (!b) return;
    const { act, name } = b.dataset;
    if (act === 'copy') return copyToClipboard(agentRows.find(a => a.name === name).install, 'Copied the install command', b);
    if (act === 'use') { await useAgent(name); return; }
    /** @type {HTMLButtonElement} */ (b).disabled = true;
    try {
      await apiPost('/api/agent/setup', { name });
      agentAwaited = name;
      agentAwaitedAt = Date.now();
    } catch (err) { showToast('!', err.message); }
    drawAgentMenu();
  });
  agentMenuEl.addEventListener('change', async e => {
    const el = /** @type {HTMLSelectElement} */ (e.target);
    if (el.tagName !== 'SELECT') return;
    if (el.value === OTHER) {
      modelTyping = true;
      drawAgentMenu();
      agentMenuEl.querySelector('input')?.focus();
      return;
    }
    await selectAgent(S.meta.agent, el.value, m => showToast('!', m));
    el.blur();
  });
  agentMenuEl.addEventListener('keydown', async e => {
    const el = /** @type {HTMLInputElement} */ (e.target);
    if (el.tagName !== 'INPUT') return;
    e.stopPropagation(); // typing is not a shortcut
    if (e.key !== 'Enter' && e.key !== 'Escape') return;
    const name = el.value.trim();
    modelTyping = false;
    if (e.key === 'Enter' && name) await selectAgent(S.meta.agent, name, m => showToast('!', m));
    drawAgentMenu();
  });
  addEventListener('click', e => {
    if (!(/** @type {HTMLElement|null} */ (e.target))?.closest('#st-agent')) closeAgentMenu();
  });
  addEventListener('keydown', e => { if (e.key === 'Escape') closeAgentMenu(); });
  addEventListener('focus', () => { if (!S.meta?.agent) loadAgentAsync(); }); // chosen in another project
}
