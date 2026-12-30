import test from 'node:test';
import assert from 'node:assert/strict';
import { arrange, looksLikePath, marks } from './projectlist.js';

const dir = (path, lastOpened, more = {}) => ({ id: path, kind: 'dir', path, title: path.split('/').pop(), lastOpened, state: 'stopped', ...more });
const items = [
  dir('/w/pay/order-api', 5),
  dir('/w/shop/orders', 9, { app: { state: 'running', port: 8080 } }),
  dir('/w/shop/billing-10', 1),
  dir('/w/shop/Billing-9', 2),
  dir('/w/pay/reorder', 7, { pinned: true, state: 'running' }),
  { id: 'pr', kind: 'pr', repo: 'acme/web', number: 12, title: 'Fix login', lastOpened: 3, state: 'stopped' },
];
const names = groups => groups.map(g => [g.title, g.items.map(i => i.title)]);

test('sorts by last opened, name and folder, with pinned first', () => {
  assert.deepEqual(names(arrange(items)), [['Pinned', ['reorder']], ['Other projects', ['orders', 'order-api', 'Fix login', 'Billing-9', 'billing-10']]]);
  assert.deepEqual(names(arrange(items, { sort: 'name' }))[1][1], ['Billing-9', 'billing-10', 'Fix login', 'order-api', 'orders']);
  assert.deepEqual(names(arrange(items, { sort: 'folder' })), [['Pinned', ['reorder']], ['/w/pay', ['order-api']], ['/w/shop', ['Billing-9', 'billing-10', 'orders']], ['acme/web', ['Fix login']]]);
});

test('search puts the best match first and looks at paths too', () => {
  const find = query => (arrange(items, { query })[0]?.items || []).map(i => i.title);
  assert.deepEqual(find('order'), ['orders', 'order-api', 'reorder']);
  assert.deepEqual(find('ORDERAPI'), ['order-api']);
  assert.deepEqual(find('shop bill'), ['Billing-9', 'billing-10']);
  assert.deepEqual(find('acme'), ['Fix login']);
  assert.deepEqual(find('nothing'), []);
});

test('filters', () => {
  assert.deepEqual(names(arrange(items, { filter: 'running' })), [['', ['orders']]]);
  assert.deepEqual(names(arrange(items, { filter: 'pinned' })), [['', ['reorder']]]);
  assert.deepEqual(arrange(items, { filter: 'running', query: 'bill' }), []);
});

test('paths and URLs are opened, not searched', () => {
  for (const v of ['/w', '~/x', './x', '..', 'C:\\x', 'https://github.com/a/b/pull/1']) assert.ok(looksLikePath(v), v);
  for (const v of ['orders', 'shop/orders', 'a:b', '.net-app']) assert.ok(!looksLikePath(v), v);
});

test('marks overlapping words once', () => {
  assert.deepEqual(marks('order-api', 'order ord api'), [[0, 5], [6, 9]]);
});
