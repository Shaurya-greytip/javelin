// web/src/workbenchrun.js
// Run settings: the command that starts a project, the one that stops it, and
// its port. The server side is workbench_command.go.
import { $, esc } from './state.js';

let runHooks = null; // { req, refresh, runApp }
let runFor = '';     // the project whose settings are open

export function initRunSettings(h) {
  runHooks = h;
  const box = /** @type {HTMLDialogElement} */ ($('#wb-run'));
  $('#wb-run-form').addEventListener('submit', async e => {
    e.preventDefault();
    const start = e.submitter?.id === 'wb-run-start';
    const id = runFor;
    try {
      const port = $('#wb-run-port').value.trim();
      if (port && !/^\d+$/.test(port)) throw new Error('The port must be a number.');
      await h.req('api/wb/app/settings', { id, command: $('#wb-run-command').value, stop: $('#wb-run-stop').value, port: Number(port) });
    } catch (err) {
      runNote(err.message);
      return;
    }
    box.close();
    await h.refresh();
    if (start) h.runApp(id, true);
  });
  $('#wb-run-cancel').addEventListener('click', () => box.close());
  $('#wb-run-ideas').addEventListener('click', e => {
    const b = e.target.closest('button');
    if (!b) return;
    $('#wb-run-command').value = b.dataset.command;
    if (b.dataset.stop) $('#wb-run-stop').value = b.dataset.stop;
    $('#wb-run-command').focus();
  });
}

const runNote = text => {
  $('#wb-run-msg').textContent = text || '';
  $('#wb-run-msg').hidden = !text;
};

export async function openRunSettings(id, why = '') {
  const s = await runHooks.req('api/wb/app/settings?id=' + encodeURIComponent(id));
  runFor = id;
  $('#wb-run-h').textContent = 'Run settings: ' + s.title;
  $('#wb-run-path').textContent = 'Runs in ' + s.path;
  $('#wb-run-command').value = s.run.command || '';
  $('#wb-run-command').placeholder = s.auto ? s.auto + '  (automatic)' : './start.sh, sbt run, java -jar app.jar…';
  $('#wb-run-stop').value = s.run.stop || '';
  $('#wb-run-port').value = s.run.port || '';
  $('#wb-run-ideas').innerHTML = s.suggestions.map(x =>
    `<button type="button" class="wb-btn" data-command="${esc(x.command)}" data-stop="${esc(x.stop || '')}">${esc(x.command)}</button>`).join('');
  $('#wb-run-found').hidden = !s.suggestions.length;
  runNote(why);
  const box = /** @type {HTMLDialogElement} */ ($('#wb-run'));
  if (!box.open) box.showModal();
  $('#wb-run-command').focus();
}
