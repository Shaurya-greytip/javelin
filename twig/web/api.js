let token = location.hash.slice(1);
if (token) { sessionStorage.token = token; history.replaceState(null, '', location.pathname); }
else token = sessionStorage.token || '';

export const app = { repo: '', state: null, commits: [], sel: { type: 'wip' }, view: 'history', open: null, limit: 400, filter: '', query: '', undoSeen: 0 };

export async function api(name, body = {}) {
  let res;
  try {
    res = await fetch('/api/' + name, { method: 'POST', headers: { 'X-Twig-Token': token }, body: JSON.stringify({ repo: app.repo, ...body }) });
  } catch { throw Object.assign(new Error('Twig is no longer running. Please reopen it.'), { code: 'offline' }); }
  const data = await res.json();
  if (!res.ok) throw Object.assign(new Error(data.error), { code: data.code, detail: data.detail });
  return data;
}
