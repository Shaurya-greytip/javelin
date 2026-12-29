import { h, svg, icon, ago, fullDate, initials, hue } from './ui.js';

export const ROW = 34;
const LANE = 14, PAD = 12, MAX = 16;

// Gives every commit a lane, and every row the line segments that cross it.
export function layout(commits) {
  let lanes = [], color = 0, width = 1;
  const rows = commits.map((c) => {
    const before = lanes.slice(), segs = [];
    let col = lanes.findIndex((l) => l?.sha === c.sha);
    if (col < 0) {
      col = lanes.findIndex((l) => !l);
      if (col < 0) col = lanes.length;
      lanes[col] = { sha: c.sha, c: color++ % 8 };
    }
    const mine = lanes[col];
    before.forEach((l, i) => {
      if (!l) return;
      if (l.sha === c.sha) { segs.push(['in', i, col, l.c]); lanes[i] = null; } else segs.push(['pass', i, i, l.c]);
    });
    lanes[col] = null;
    c.parents.forEach((p, k) => {
      let j = lanes.findIndex((l) => l?.sha === p);
      if (j < 0) {
        if (k === 0) j = col;
        else { j = lanes.findIndex((l, i) => !l && i !== col); if (j < 0) j = Math.max(lanes.length, col + 1); }
        lanes[j] = { sha: p, c: k === 0 ? mine.c : color++ % 8 };
      }
      segs.push(['out', col, j, k === 0 ? mine.c : lanes[j].c]);
    });
    while (lanes.length && !lanes.at(-1)) lanes.pop();
    width = Math.max(width, before.length, lanes.length, col + 1);
    return { col, c: mine.c, segs };
  });
  return { rows, width: Math.min(width, MAX) * LANE + PAD };
}

const X = (i) => PAD + Math.min(i, MAX) * LANE;
function drawRow(row, w, c) {
  const mid = ROW / 2, wip = c.sha === 'WIP', g = svg('svg', { width: w, height: ROW, class: 'lanes', 'aria-hidden': 'true' });
  // Lanes that only pass by go on top, so a joining line never paints over them.
  for (const [k, a, b, col] of row.segs.toSorted((p, q) => (p[0] === 'pass') - (q[0] === 'pass') || Math.abs(q[1] - q[2]) - Math.abs(p[1] - p[2]))) {
    const x = X(a), y = X(b);
    const d = k === 'pass' ? `M${x} 0V${ROW}` : k === 'in' ? (x === y ? `M${x} 0V${mid}` : `M${x} 0C${x} ${mid} ${x} ${mid} ${y} ${mid}`)
      : x === y ? `M${x} ${mid}V${ROW}` : `M${x} ${mid}C${y} ${mid} ${y} ${mid} ${y} ${ROW}`;
    g.append(svg('path', { d, class: `lane l${col}` + (wip && k === 'out' ? ' dash' : '') }));
  }
  g.append(svg('circle', { cx: X(row.col), cy: mid, r: wip ? 5 : c.parents.length > 1 ? 3.5 : 4.5, class: `dot l${row.c}` + (wip ? ' wip' : '') }));
  return g;
}

export function badge(r) {
  return h('span', { class: `badge ${r.type}` + (r.current ? ' current' : ''), title: r.title || r.name, 'data-ref': r.name }, icon({ local: 'branch', remote: 'cloud', tag: 'tag' }[r.type]), h('span', {}, r.name));
}

// Only the rows on screen exist in the page, so long histories stay fast.
export class Graph {
  constructor(o) {
    this.o = o; this.items = []; this.sel = '';
    this.inner = h('div', { class: 'graph-inner' });
    this.el = h('div', { class: 'graph', tabindex: '0', role: 'listbox', 'aria-label': 'Commit history', onscroll: () => this.paint(), onkeydown: (e) => this.key(e) }, this.inner);
    new ResizeObserver(() => this.paint(true)).observe(this.el);
  }
  set(items, refs, flat, more) {
    this.items = items; this.refs = refs; this.flat = flat; this.more = more;
    this.lay = flat ? null : layout(items);
    this.inner.style.height = items.length * ROW + 'px';
    this.paint(true);
  }
  select(sha, scroll) {
    this.sel = sha;
    const i = this.items.findIndex((c) => c.sha === sha);
    if (scroll && i >= 0) {
      const y = i * ROW, e = this.el;
      if (y < e.scrollTop || y + ROW > e.scrollTop + e.clientHeight) e.scrollTop = y - e.clientHeight / 3;
    }
    this.paint(true);
    return i >= 0;
  }
  key(e) {
    const d = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (!d) return;
    e.preventDefault();
    const c = this.items[Math.max(0, Math.min(this.items.length - 1, this.items.findIndex((c) => c.sha === this.sel) + d))];
    if (c) { this.select(c.sha, true); this.o.pick(c); }
  }
  paint(force) {
    const top = this.el.scrollTop, height = this.el.clientHeight;
    const a = Math.max(0, Math.floor(top / ROW) - 8), b = Math.min(this.items.length, Math.ceil((top + height) / ROW) + 8);
    if (this.more && b >= this.items.length - 20 && height) { const m = this.more; this.more = null; m(); }
    if (!force && a === this.a && b === this.b) return;
    this.a = a; this.b = b;
    this.inner.replaceChildren(...this.items.slice(a, b).map((c, k) => this.row(c, a + k)));
  }
  row(c, i) {
    const wip = c.sha === 'WIP', refs = this.refs.get(c.sha) || [];
    const el = h('div', { class: 'row' + (c.sha === this.sel ? ' sel' : '') + (wip ? ' wip' : ''), role: 'option', 'aria-selected': String(c.sha === this.sel),
      onclick: () => { this.select(c.sha); this.o.pick(c); }, oncontextmenu: (e) => { if (!wip) { e.preventDefault(); this.select(c.sha); this.o.pick(c); this.o.menu(e, c); } } },
    this.lay && drawRow(this.lay.rows[i], this.lay.width, c),
    h('div', { class: 'subject' }, refs.slice(0, 3).map(badge), refs.length > 3 && h('span', { class: 'badge', title: refs.slice(3).map((r) => r.name).join('\n') }, '+' + (refs.length - 3)), h('span', { class: 'text' }, c.subject || '(no message)')),
    !wip && h('span', { class: 'who', title: `${c.author} <${c.email}>` }, h('i', { class: 'av h' + hue(c.email) }, initials(c.author)), h('span', {}, c.author)),
    !wip && h('time', { title: fullDate(c.time) }, ago(c.time)));
    el.style.top = i * ROW + 'px';
    return el;
  }
}
