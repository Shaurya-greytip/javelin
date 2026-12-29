// The page shown while a workspace starts (holdingTmpl in workbench.go).
// Served as it is, not bundled. It asks how far things are and changes the
// text in place; reloading instead would make the whole page flicker.
(() => {
  const main = document.querySelector('.wb-holding[data-id]');
  if (!main) return;
  const $ = s => document.querySelector(s);
  const base = document.baseURI;
  const began = Date.now();
  let cancelled = false;

  function show(text) {
    const m = text && text.match(/(\d+)%/);
    const bar = $('#wb-hold-bar');
    if (m) bar.value = Number(m[1]);
    else bar.removeAttribute('value'); // moves without saying how far
    $('#wb-hold-text').textContent = text ? text + (m ? '' : '…') : 'Starting…';
    const s = Math.floor((Date.now() - began) / 1000);
    $('#wb-hold-time').textContent = s < 5 ? '' : s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`;
  }

  async function poll() {
    try {
      const r = await fetch(new URL('api/wb/progress?id=' + encodeURIComponent(main.dataset.id), base));
      const j = await r.json();
      if (cancelled) return;
      if (j.state !== 'starting') { location.replace(main.dataset.self); return; }
      show(j.progress);
    } catch { /* Javelin is busy or closing: ask again */ }
    if (!cancelled) setTimeout(poll, 500);
  }

  $('#wb-hold-cancel').addEventListener('click', async e => {
    cancelled = true;
    e.target.disabled = true;
    e.target.textContent = 'Cancelling…';
    try {
      await fetch(new URL('api/wb/stop', base), {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: main.dataset.id }),
      });
    } catch { /* it stops with Javelin */ }
    const top = window.parent;
    if (top !== window && top.px0CloseTab) top.px0CloseTab(main.dataset.id);
    else location.replace(base);
  });

  poll();
})();
