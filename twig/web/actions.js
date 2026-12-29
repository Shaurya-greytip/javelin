// Everything that changes a repository. Each action says what will happen first.
import { app, api } from './api.js';
import { h, fill, btn, iconBtn, icon, dialog, confirm, field, radios, check, toast, short, n, copy } from './ui.js';

let refresh = async () => {};
export const onRefresh = (f) => { refresh = f; };
let busy = 0;
const setBusy = (d) => { busy += d; document.body.classList.toggle('working', busy > 0); };

export async function call(op, body) {
  setBusy(1);
  try {
    const r = await api(op, body);
    if (r.conflict) { app.sel = { type: 'wip' }; app.open = null; }
    return r;
  } finally { setBusy(-1); await refresh().catch(() => {}); }
}
// Offer Undo only when this very action left something to undo.
function done(r, before) { toast(r.message, r.conflict ? { kind: 'warn' } : app.state?.undo && app.state.undoId > before ? { action: 'Undo', run: undo } : {}); return r; }
// inside a dialog: errors go to the dialog
const doIt = async (op, body) => { const before = app.undoSeen; return done(await call(op, body), before); };
// outside a dialog: errors become a message
export async function run(op, body) { try { return await doIt(op, body); } catch (e) { fail(e); } }
export function fail(e) {
  toast(e.message, { kind: 'bad', action: e.detail && e.detail !== e.message ? 'Details' : null, run: () => dialog({ title: 'What Git said', body: h('pre', { class: 'log' }, e.detail) }) });
}
export const undo = () => run('undo');

const dirty = () => app.state.staged.length + app.state.unstaged.length > 0;
const here = () => app.state.branch || short(app.state.head);
const q = (a) => /[^\w./@:=-]/.test(a) ? `'${a}'` : a;
const runs = () => h('code', { class: 'runs', title: 'The Git command this runs' });
const setRuns = (el, ...a) => { el.textContent = 'git ' + a.filter(Boolean).map(q).join(' '); };

function refSelect(value, exclude, onchange) {
  const s = app.state, opt = (r) => h('option', { value: r.name }, r.name), left = (l) => l.filter((r) => r.name !== exclude);
  const el = h('select', { onchange: () => onchange(el.value) }, h('option', { value: '' }, 'Choose a branch…'), value && ![...s.branches, ...s.remotes, ...s.tags].some((r) => r.name === value) && h('option', { value }, 'Commit ' + short(value)), h('optgroup', { label: 'Your branches' }, left(s.branches).map(opt)),
    s.remotes.length > 0 && h('optgroup', { label: 'Remote branches' }, s.remotes.map(opt)), s.tags.length > 0 && h('optgroup', { label: 'Tags' }, s.tags.slice(0, 200).map(opt)));
  el.value = value || '';
  return el;
}

// --- branches
export function createBranch(from) {
  const name = h('input', { autofocus: true, spellcheck: 'false', placeholder: 'feature/login-page', autocomplete: 'off' });
  let sw = true;
  name.addEventListener('input', () => { const p = name.selectionStart; name.value = name.value.replace(/\s/g, '-'); name.setSelectionRange(p, p); });
  dialog({ title: 'New branch', ok: 'Create branch', body: [field('Name', name), h('p', { class: 'dim' }, 'Starts from ', h('b', {}, from ? short(from) : here()), '.'), check('Switch to it now', true, (v) => { sw = v; })],
    submit: () => doIt('createBranch', { name: name.value.trim(), ref: from || '', checkout: sw }) });
}
export function renameBranch(b) {
  const name = h('input', { autofocus: true, value: b, spellcheck: 'false' });
  dialog({ title: 'Rename branch', ok: 'Rename', body: [field('New name', name, app.state.branches.find((x) => x.name === b)?.upstream && 'The copy on the remote keeps its old name.')], submit: () => doIt('renameBranch', { ref: b, name: name.value.trim() }) });
  name.select();
}
export function deleteBranch(b) {
  confirm('Delete ' + b + '?', 'This removes your local branch. Copies on a remote are not affected.', 'Delete branch', async () => {
    try { await doIt('deleteBranch', { name: b }); } catch (e) {
      if (e.code !== 'unmerged') throw e;
      setTimeout(() => confirm('Delete unmerged work?', [`${b} has commits that are not in ${here()} or on its remote.`, 'You can undo this right afterwards, but not later.'], 'Delete anyway', () => doIt('deleteBranch', { name: b, force: true })));
    }
  });
}
export function deleteRemoteBranch(full) {
  const [remote, name] = splitRemote(full);
  confirm(`Delete ${name} from ${remote}?`, 'This deletes the branch for everyone who uses this remote. Twig cannot undo it.', 'Delete for everyone', () => doIt('deleteRemoteBranch', { remote, name }));
}
export function splitRemote(full) {
  const r = app.state.remoteList.filter((x) => full.startsWith(x + '/')).sort((a, b) => b.length - a.length)[0] || full.split('/')[0];
  return [r, full.slice(r.length + 1)];
}
export async function checkout(ref, kind) {
  let body = { ref, kind };
  if (kind === 'remote') {
    const name = splitRemote(ref)[1];
    body = app.state.branches.some((b) => b.name === name) ? { ref: name } : { ref, kind, name };
  }
  if (body.ref === app.state.branch) return;
  try { return await doIt('checkout', body); } catch (e) {
    if (e.code !== 'dirty') return fail(e);
    dialog({ title: 'You have uncommitted changes', body: h('p', {}, `Switching to ${short(ref)} would overwrite some of them. Twig can stash your changes first, and you can restore them any time from Stashes.`), ok: 'Stash and switch', submit: () => doIt('checkout', { ...body, stash: true }) });
  }
}

// --- merge and rebase, with a preview of the result
function preview(kind, box, get, d) {
  let seq = 0;
  return async () => {
    const my = ++seq, ref = get();
    d().ok.disabled = true;
    if (!ref) return fill(box, h('p', { class: 'dim' }, 'Choose a branch to see what will happen.'));
    fill(box, h('p', { class: 'dim' }, 'Checking…'));
    try {
      const p = await api('preview', { kind, ref });
      if (my !== seq) return;
      const line = (ic, cls, ...t) => h('p', { class: 'pv ' + cls }, icon(ic), h('span', {}, t));
      const out = [];
      if (kind === 'merge') {
        if (!p.commits) out.push(line('check', 'good', `${here()} already has everything from ${short(ref)}.`));
        else out.push(line('merge', '', h('b', {}, n(p.commits, 'commit')), ` from ${short(ref)} will be added to ${here()}.`));
      } else if (!p.behind) out.push(line('check', 'good', `${here()} is already on top of ${short(ref)}.`));
      else if (!p.commits) out.push(line('rebase', '', `${here()} has no commits of its own. It will move forward ${n(p.behind, 'commit')}.`));
      else out.push(line('rebase', '', h('b', {}, n(p.commits, 'commit')), ` will be replayed on top of ${short(ref)}.`));
      const nothing = kind === 'merge' ? !p.commits : !p.behind;
      if (!nothing) {
        if (p.conflicts.length) out.push(line('warn', 'warn', `${n(p.conflicts.length, 'file')} ${kind === 'merge' ? 'will' : 'may'} need your help: `, h('span', { class: 'mono' }, p.conflicts.slice(0, 4).join(', ') + (p.conflicts.length > 4 ? '…' : '')), '. Twig will guide you, and you can cancel.'));
        else if (p.known) out.push(line('check', 'good', 'No conflicts expected.'));
        if (p.pushed > 0) out.push(line('warn', 'warn', `Already pushed: ${n(p.pushed, 'commit')}. Rebasing rewrites them, so you will need to force push. Avoid this if others use the branch.`));
        if (p.merges) out.push(line('warn', 'warn', `${n(p.merges, 'merge commit')} will be flattened.`));
      }
      fill(box, out);
      d().ok.disabled = nothing;
    } catch (e) { if (my === seq) fill(box, h('p', { class: 'pv bad' }, e.message)); }
  };
}
export async function merge(ref, into) {
  if (into && into !== app.state.branch && !await checkout(into)) return;
  let mode = '', stash = dirty(), d; const box = h('div', { class: 'preview' }), cmd = runs(), msg = h('input', { placeholder: 'Message for the single commit' }), msgField = field('Commit message', msg);
  const look = preview('merge', box, () => ref, () => d);
  const sync = () => { msgField.hidden = mode !== 'squash'; stashBox.hidden = !dirty() || mode === 'squash'; setRuns(cmd, 'merge', mode && '--' + mode, stash && dirty() && mode !== 'squash' && '--autostash', short(ref || '…')); };
  const stashBox = check('Set my uncommitted changes aside, then restore them', true, (v) => { stash = v; sync(); });
  d = dialog({ title: 'Merge into ' + here(), ok: 'Merge', left: cmd, body: [field('Bring in changes from', refSelect(ref, app.state.branch, (v) => { ref = v; look(); sync(); })), box,
    radios('mode', [['', 'Standard', 'Adds a merge commit only when one is needed.'], ['no-ff', 'Always add a merge commit', 'Keeps a visible record that a branch was merged.'], ['squash', 'Squash into one commit', 'Combines all incoming commits into a single new one.']], '', (v) => { mode = v; sync(); }), msgField, stashBox],
    submit: () => doIt('merge', { ref, mode, autostash: stash && dirty(), message: msg.value }) });
  sync(); look();
}
export async function rebase(ref, branch) {
  if (branch && branch !== app.state.branch && !await checkout(branch)) return;
  let stash = dirty(), d; const box = h('div', { class: 'preview' }), cmd = runs();
  const look = preview('rebase', box, () => ref, () => d), sync = () => setRuns(cmd, 'rebase', stash && '--autostash', short(ref || '…'));
  d = dialog({ title: 'Rebase ' + here(), ok: 'Rebase', left: cmd, body: [h('p', { class: 'dim' }, `Moves the commits of ${here()} so they start from the latest commit of another branch. The history stays a straight line.`),
    field('Move on top of', refSelect(ref, app.state.branch, (v) => { ref = v; look(); sync(); })), box, dirty() && check('Set my uncommitted changes aside, then restore them', true, (v) => { stash = v; sync(); })],
    submit: () => doIt('rebase', { ref, autostash: stash }) });
  sync(); look();
}

// --- edit several commits (interactive rebase), newest first like the graph
export async function editCommits(from) {
  let commits;
  try {
    const list = await api('log', { ref: 'HEAD', limit: 300 }), i = list.findIndex((c) => c.sha === from);
    if (i < 0) return toast(list.length >= 300 ? 'That commit is too far back to edit here.' : `That commit is not part of ${here()}.`, { kind: 'warn' });
    commits = list.slice(0, i + 1);
  } catch (e) { return fail(e); }
  if (commits.some((c) => c.parents.length > 1)) return toast('There is a merge between here and that commit. Start from a commit after the merge.', { kind: 'warn' });
  const head = commits[0].sha, base = commits.at(-1).parents[0] || '';
  let steps = commits.map((c) => ({ c, action: 'pick', message: '' })), drag = null, stash = dirty();
  const list = h('div', { class: 'steps' });
  const load = async (s) => { try { const d = await api('detail', { ref: s.c.sha }); s.message = d.subject + (d.body ? '\n\n' + d.body : ''); draw(); } catch (e) { fail(e); } };
  const draw = () => fill(list, steps.map((s, i) => {
    const move = (d) => { [steps[i], steps[i + d]] = [steps[i + d], steps[i]]; draw(); list.children[i + d].querySelector(d < 0 ? '.mv-up' : '.mv-down')?.focus(); };
    const sel = h('select', { 'aria-label': 'What to do with ' + s.c.subject, onchange: () => { s.action = sel.value; if (s.action === 'reword' && !s.message) load(s); draw(); } },
      [['pick', 'Keep'], ['reword', 'Change message'], ['squash', 'Combine, keep message'], ['fixup', 'Combine, drop message'], ['drop', 'Remove']].map(([v, l]) => h('option', { value: v }, l)));
    sel.value = s.action;
    const up = iconBtn('up', 'Move up', () => move(-1), 'mv-up'), dn = iconBtn('down', 'Move down', () => move(1), 'mv-down');
    up.disabled = !i; dn.disabled = i === steps.length - 1;
    const el = h('div', { class: 'step ' + s.action, draggable: 'true', ondragstart: (e) => { if (e.target !== el) return; drag = i; e.dataTransfer.setData('text/plain', ''); e.dataTransfer.effectAllowed = 'move'; }, ondragover: (e) => { if (drag != null) { e.preventDefault(); el.classList.add('over'); } }, ondragleave: () => el.classList.remove('over'),
      ondrop: (e) => { e.preventDefault(); if (drag == null) return; const [x] = steps.splice(drag, 1); steps.splice(i, 0, x); drag = null; draw(); }, ondragend: () => { drag = null; } },
    h('div', { class: 'step-row' }, up, dn, h('span', { class: 'text', title: s.c.subject }, s.c.subject), h('code', {}, short(s.c.sha)), sel),
    s.action === 'reword' && h('textarea', { rows: '3', value: s.message, 'aria-label': 'New message', oninput: (e) => { s.message = e.target.value; } }));
    return el;
  }));
  draw();
  dialog({ title: 'Edit commits', wide: true, ok: 'Apply', body: [h('p', { class: 'dim' }, `Newest first. Reorder, reword, remove, or combine a commit with the one below it, on ${here()}. Commits that were already pushed will need a force push.`), list, dirty() && check('Set my uncommitted changes aside, then restore them', true, (v) => { stash = v; })],
    submit: () => doIt('rebaseInteractive', { ref: base, head, autostash: stash, steps: steps.slice().reverse().map((s) => ({ action: s.action, sha: s.c.sha, message: s.message })) }) });
}

// --- commits
export const cherryPick = (sha) => run('cherryPick', { ref: sha });
export const revert = (sha) => run('revert', { ref: sha });
export function reset(ref) {
  let mode = 'mixed'; const cmd = runs(), sync = () => setRuns(cmd, 'reset', '--' + mode, short(ref)), warn = h('p', { class: 'pv bad', hidden: true }, icon('warn'), h('span', {}, 'Uncommitted changes will be lost for good. Undo brings back commits, not uncommitted work.'));
  dialog({ title: `Move ${here()} back to ${short(ref)}`, ok: 'Reset', danger: true, left: cmd, body: [h('p', {}, 'Commits after this point leave the branch. What should happen to their changes?'),
    radios('reset', [['soft', 'Keep them, staged', 'Ready to commit again.'], ['mixed', 'Keep them, unstaged', 'Your files stay exactly as they are.'], ['hard', 'Throw them away', 'Files go back to how they were at that commit.']], mode, (v) => { mode = v; warn.hidden = v !== 'hard' || !dirty(); sync(); }), warn],
    submit: () => doIt('reset', { ref, mode }) });
  sync();
}
export function tag(ref) {
  const name = h('input', { autofocus: true, placeholder: 'v1.0.0', spellcheck: 'false' }), msg = h('input', { placeholder: 'Optional' });
  dialog({ title: 'New tag', ok: 'Create tag', body: [field('Name', name), field('Message', msg), h('p', { class: 'dim' }, 'Marks commit ', h('b', {}, short(ref)), '.')], submit: () => doIt('createTag', { name: name.value.trim(), ref, message: msg.value }) });
}
export function identity(then) {
  const name = h('input', { autofocus: true, autocomplete: 'name' }), email = h('input', { type: 'email', autocomplete: 'email' });
  dialog({ title: 'Who is committing?', ok: 'Save', body: [h('p', { class: 'dim' }, 'Git adds a name and email to every commit. This is saved for this repository only.'), field('Name', name), field('Email', email)], submit: async () => { await doIt('setUser', { name: name.value, email: email.value }); then?.(); } });
}

// --- remotes
export const fetchAll = () => run('fetch');
export async function pull() {
  if (!app.state.upstream) return toast(app.state.remoteList.length ? 'This branch is not on a remote yet. Push it first.' : 'This repository has no remote yet. Add one in the sidebar.', { kind: 'warn' });
  try { return await doIt('pull', {}); } catch (e) {
    if (!['diverged', 'dirty'].includes(e.code)) return fail(e);
    let mode = 'merge';
    dialog({ title: e.code === 'dirty' ? 'You have uncommitted changes' : 'Both sides have new commits', ok: 'Pull', body: [h('p', {}, e.code === 'dirty' ? 'Twig will set them aside, pull, and then restore them.' : `You and ${app.state.upstream} both have commits the other does not. How should they be combined?`),
      radios('pull', [['merge', 'Merge', 'Safe choice. Adds a merge commit if one is needed.'], ['rebase', 'Rebase', 'Puts your commits on top of theirs, for a straight history.']], mode, (v) => { mode = v; })], submit: () => doIt('pull', { mode }) });
  }
}
export async function push() {
  try { return await doIt('push', {}); } catch (e) {
    if (e.code !== 'behind') return fail(e);
    dialog({ title: 'The remote is ahead of you', left: btn('Force push…', () => { document.querySelector('dialog')?.close(); forcePush(); }, { kind: 'link' }), body: [h('p', {}, e.message), h('p', { class: 'dim' }, 'If you just rebased or amended commits that were already pushed, a force push is what you need instead.')], ok: 'Pull now', submit: () => { setTimeout(pull); } });
  }
}
export function forcePush() {
  const b = app.state.branch;
  confirm('Force push ' + b + '?', ['This replaces the branch on the remote with your version.', 'Git will refuse if someone pushed commits you have not seen yet.'], 'Force push', () => doIt('push', { force: true }));
}
export function addRemote() {
  const name = h('input', { value: app.state.remoteList.length ? '' : 'origin', spellcheck: 'false' }), url = h('input', { autofocus: true, spellcheck: 'false', placeholder: 'https://github.com/you/project.git' });
  dialog({ title: 'Add remote', ok: 'Add remote', body: [field('Address', url), field('Name', name)], submit: () => doIt('addRemote', { name: name.value.trim(), url: url.value.trim() }) });
}
export const removeRemote = (name) => confirm(`Remove ${name}?`, 'This only disconnects it from this repository. Nothing on the server changes.', 'Remove', () => doIt('removeRemote', { name }));
export function pushTag(name) {
  const r = app.state.remoteList; if (!r.length) return toast('Add a remote first.', { kind: 'warn' });
  run('pushTag', { name, remote: r.includes('origin') ? 'origin' : r[0] });
}
export const deleteTag = (name) => confirm(`Delete tag ${name}?`, 'The commit stays. Copies of the tag on a remote are not affected.', 'Delete tag', () => doIt('deleteTag', { name }));

// --- stashes
export function stash() {
  if (!dirty()) return toast('There are no changes to stash.');
  const msg = h('input', { autofocus: true, placeholder: 'What were you working on? (optional)' });
  dialog({ title: 'Stash changes', ok: 'Stash', body: [h('p', { class: 'dim' }, `Sets aside ${n(new Set([...app.state.staged, ...app.state.unstaged].map((f) => f.path)).size, 'changed file')} and gives you a clean folder. Restore them any time.`), field('Label', msg)], submit: () => doIt('stash', { message: msg.value }) });
}
export const stashDrop = (s) => confirm('Delete this stash?', [s.message, 'The changes in it will be lost.'], 'Delete stash', async () => { await doIt('stashDrop', { ref: s.sha }); app.sel = { type: 'wip' }; await refresh(); });

// --- working files
export function discard(files) {
  const nw = files.filter((f) => f.status === '?'), old = files.filter((f) => f.status !== '?');
  confirm(files.length === 1 ? `Discard changes to ${files[0].path}?` : `Discard changes to ${files.length} files?`, [nw.length ? `${n(nw.length, 'new file')} will be deleted.` : 'Your uncommitted edits will be lost.', 'This cannot be undone.'], 'Discard', () => doIt('discard', { paths: old.map((f) => f.path), untracked: nw.map((f) => f.path) }));
}
export const cancelOp = (op) => confirm(op.kind === 'conflicts' ? 'Cancel these changes?' : `Cancel this ${op.kind}?`, 'Choices you made for conflicting files will be lost. ' + (op.kind === 'conflicts' ? 'Staged changes are also removed.' : 'Your branch goes back to how it was before.'), op.kind === 'conflicts' ? 'Cancel changes' : `Cancel ${op.kind}`, () => doIt('op', { mode: 'abort' }));

export async function activity() {
  const l = await api('activity');
  dialog({ title: 'Activity', wide: true, body: [h('p', { class: 'dim' }, 'Every Git command Twig ran to change this repository, newest first.'), l.length ? h('div', { class: 'activity' }, l.reverse().map((e) => h('details', {}, h('summary', {}, h('span', { class: e.ok ? 'good' : 'bad' }, icon(e.ok ? 'check' : 'x')), h('code', {}, e.cmd), h('span', { class: 'dim' }, `${e.ms} ms`)), h('pre', {}, e.out || '(no output)')))) : h('p', {}, 'Nothing yet.')] });
}
export { copy };
