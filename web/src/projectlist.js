// Finding a project in the list: what matches, and in what order it is shown.
// Kept apart from the page (workbench.js) so that it can be tested.

export const SORTS = [['recent', 'Last opened'], ['name', 'Name'], ['folder', 'Folder']];

const appLive = it => it.app?.state === 'starting' || it.app?.state === 'running';

export const FILTERS = [
  { id: 'all', label: 'All', has: () => true },
  { id: 'running', label: 'Running', has: appLive },
  { id: 'open', label: 'Open', has: it => it.state === 'running' || it.state === 'starting' },
  { id: 'pinned', label: 'Pinned', has: it => !!it.pinned },
];

export const titleOf = it => (it.kind === 'pr' ? it.title || `#${it.number}` : it.title || it.path || '');
const placeOf = it => (it.kind === 'pr' ? `${it.repo}#${it.number}` : it.path || '');
export const parentOf = it => (it.kind === 'pr' ? it.repo : (it.path || '').replace(/[/\\][^/\\]*$/, '') || '/');

// A folder path or a URL is to be opened; anything else searches the list.
export const looksLikePath = v => /^(\/|~|\.{1,2}([/\\]|$)|[a-z]:[/\\]|[a-z]+:\/\/)/i.test(v.trim());

const termsOf = q => q.toLowerCase().split(/\s+/).filter(Boolean);
const squeeze = s => s.replace(/[-_. ]/g, '');

// How well an item fits, or -1. Every word has to be in its name or its path;
// "orderapi" also finds order-api.
export function score(it, q) {
  const title = titleOf(it).toLowerCase(), place = placeOf(it).toLowerCase();
  let total = 0;
  for (const t of termsOf(q)) {
    const bare = squeeze(t);
    if (title === t) total += 5;
    else if (title.startsWith(t)) total += 4;
    else if (title.split(/[-_. /]/).some(w => w.startsWith(t))) total += 3;
    else if (title.includes(t) || (bare && squeeze(title).includes(bare))) total += 2;
    else if (place.includes(t)) total += 0;
    else return -1;
  }
  return total;
}

const byName = (a, b) => titleOf(a).localeCompare(titleOf(b), undefined, { numeric: true, sensitivity: 'base' });
const ORDER = {
  recent: (a, b) => b.lastOpened - a.lastOpened,
  name: byName,
  folder: (a, b) => parentOf(a).localeCompare(parentOf(b), undefined, { numeric: true }) || byName(a, b),
};

// The list as groups of { title, items }. Pinned projects come first; a search
// puts the best matches first instead, whatever is pinned.
export function arrange(items, { query = '', sort = 'recent', filter = 'all' } = {}) {
  const has = (FILTERS.find(f => f.id === filter) || FILTERS[0]).has;
  const order = ORDER[sort] || ORDER.recent;
  const shown = items.filter(has);
  if (query.trim()) {
    const hits = shown.map(it => ({ it, s: score(it, query) })).filter(h => h.s >= 0);
    hits.sort((a, b) => b.s - a.s || order(a.it, b.it));
    return hits.length ? [{ title: '', items: hits.map(h => h.it) }] : [];
  }
  const sorted = [...shown].sort(order);
  const groups = [];
  const pinned = filter === 'pinned' ? [] : sorted.filter(it => it.pinned);
  if (pinned.length) groups.push({ title: 'Pinned', items: pinned });
  for (const it of pinned.length ? sorted.filter(i => !i.pinned) : sorted) {
    const title = sort === 'folder' ? parentOf(it) : pinned.length ? 'Other projects' : '';
    let g = groups[groups.length - 1];
    if (!g || g.title !== title) groups.push(g = { title, items: [] });
    g.items.push(it);
  }
  return groups;
}

// Where the words of q are in text, as [start, end) pairs in order.
export function marks(text, q) {
  const low = text.toLowerCase(), found = [];
  for (const t of termsOf(q)) {
    const i = low.indexOf(t);
    if (i >= 0) found.push([i, i + t.length]);
  }
  found.sort((a, b) => a[0] - b[0]);
  const out = [];
  for (const [s, e] of found) {
    const last = out[out.length - 1];
    if (last && s <= last[1]) last[1] = Math.max(last[1], e);
    else out.push([s, e]);
  }
  return out;
}
