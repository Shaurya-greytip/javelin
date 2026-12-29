// web/src/markers.js
// Gutter icons on Java declarations: ↑ goes to what a method overrides or
// implements, ↓ to what implements or overrides it. The server side is
// java_markers.go; renderer.js draws d.markers with markerHTML.
import { S, doc_, api } from './state.js';
import { render } from './renderer.js';
import { gotoImplementation, gotoSuper } from './lsp.js';

const STALE_MS = 5000; // an edit in another file can add or remove an implementation

export async function loadMarkers(d) {
  if (!d.path.endsWith('.java') || d.markersBusy || Date.now() - (d.markersAt || 0) < STALE_MS) return;
  d.markersBusy = true;
  try {
    const j = await api('/api/lsp/markers', { path: d.path, line: 1, col: 0, wait: 20000 });
    if (!j.markers) return; // no answer: keep what is shown
    d.markersAt = Date.now();
    d.markers = new Map(j.markers.map(m => [m.line, m]));
    d.markersKey = JSON.stringify(j.markers);
    if (doc_() === d) render();
  } catch {} finally {
    d.markersBusy = false;
  }
}

export function initMarkers() {
  const icon = e => /** @type {HTMLElement|null} */ (e.target)?.closest?.('.gut-nav');
  // A press on an icon must not also select the line under it.
  document.addEventListener('mousedown', e => {
    if (icon(e)) { e.preventDefault(); e.stopPropagation(); }
  }, true);
  document.addEventListener('click', e => {
    const el = icon(e);
    if (!el) return;
    e.preventDefault();
    e.stopPropagation();
    const d = doc_();
    const m = d?.markers?.get(+el.dataset.l);
    if (!m) return;
    const at = { word: m.word, line: m.line, col: m.col, path: d.path };
    S.at = at;
    (el.dataset.dir === 'up' ? gotoSuper : gotoImplementation)(at);
  }, true);
}
