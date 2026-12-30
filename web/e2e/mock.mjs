// A MOCK of the requests that the service does not have yet. Only the tests
// use it: it sits between the test's browser and a real Javert, and answers
// what that cannot. Nothing of it is in the GUI, and it changes no site.
//
// It holds the shapes that were agreed with those who build the requests.
// Remove a request here once api/v1/openapi.yaml has it.
import http from 'node:http';

const REQUESTS = {
  '/sites/{site}/pages/{id}/draft': ['put', 'get', 'delete'],
  '/sites/{site}/plans': ['post'],
  '/sites/{site}/plans/{id}': ['get'],
  '/sites/{site}/changes': ['get', 'post'],
  '/sites/{site}/publications': ['post'],
  '/sites/{site}/publications/{id}': ['get'],
};

export async function mockService() {
  const plans = new Map();
  const changes = [];
  const m = {
    /** What was asked, as { method, path, headers, body }. */
    asked: [],
    last: (method, end) => m.asked.findLast((a) => a.method === method && a.path.endsWith(end)),
    /** Makes the next request that matches fail: { method, end, status, code, more }. */
    failNext: null,
    /** What Hugo says is wrong, and how long it takes. */
    hugoError: null,
    hugoTakes: 60,
    vanishing: [],
    commits: [],
    changes,
    plans,
    preview: http.createServer((_, reply) => reply.end(`<!doctype html><title>Preview</title><h1>Preview of ${draft?.shown ?? 'nothing'}</h1>`)),
  };
  await new Promise((r) => m.preview.listen(0, 'localhost', r));
  let draft = null;
  let publication = null;
  let ids = 100;

  const json = (status, body, headers = {}) => ({ status, headers: { 'Content-Type': 'application/json', ...headers }, body: JSON.stringify(body) });
  const problem = (status, code, more = {}) => ({
    status,
    headers: { 'Content-Type': 'application/problem+json' },
    body: JSON.stringify({ type: `https://javert.app/problems/${code}`, title: `Mock: ${code}`, status, code, ...more }),
  });
  const change = (message, count = 1) => {
    changes.unshift({ id: ++ids, author: 'Mock', source: 'gui', message, time: new Date().toISOString(), files: count, undoes: null, undone: false });
    return ids;
  };
  const draftReply = () => json(200, {
    url: draft.shown === null ? null : `http://localhost:${m.preview.address().port}/`,
    revision: draft.revision, shown_revision: draft.shown, up_to_date: draft.shown === draft.revision, error: draft.error,
  });

  const handlers = {
    async 'PUT /pages/{id}/draft'() {
      draft = { shown: draft?.shown ?? null, revision: (draft?.revision ?? 0) + 1, error: null };
      const { revision } = draft;
      setTimeout(() => {
        if (draft?.revision !== revision) return;
        if (m.hugoError) draft.error = m.hugoError;
        else draft.shown = revision;
      }, m.hugoTakes);
      return { ...draftReply(), status: 202 };
    },
    'GET /pages/{id}/draft': async () => (draft ? draftReply() : problem(404, 'not_found')),
    async 'DELETE /pages/{id}/draft'() {
      draft = null;
      return { status: 204 };
    },
    async 'POST /plans'(_, __, body) {
      if (body.kind === 'move_terms' && body.to === 'missing') return problem(400, 'taxonomy_not_configured', { details: { taxonomy: 'missing' } });
      const id = `plan${++ids}`;
      const items = Array.from({ length: 120 }, (_, i) => ({ path: `content/news/p${i}.md`, action: 'changed', page: i + 1, text_changed: i === 0,
        keys: [{ key: 'categories', before: ['Even'], after: ['Level'] }] }));
      items[1] = { path: 'content/categories/level/_index.md', action: 'created', text_changed: false, keys: [{ key: 'title', after: 'Level' }] };
      plans.set(id, { id, kind: body.kind, summary: `Mock plan: ${body.kind}`, created: new Date().toISOString(), expires: new Date(Date.now() + 864e5).toISOString(), change: null,
        redirects: [{ from: '/categories/even/', to: '/categories/level/' }], warnings: [{ code: 'link', message: 'A link stays as it is', path: 'content/news/p7.md' }], items });
      return planReply(id, 100, 0, 201);
    },
    'GET /plans/{id}': async (_, [id], __, ___, query) => (plans.has(id) ? planReply(id, Number(query.get('limit') ?? 100), Number(query.get('offset') ?? 0)) : problem(404, 'not_found')),
    async 'POST /changes'(_, __, { plan }) {
      const p = plans.get(plan);
      if (!p) return problem(404, 'not_found');
      p.change ??= change(p.summary, p.items.length);
      return json(201, changes.find((c) => c.id === p.change));
    },
    'GET /changes': async (_, __, ___, ____, query) => json(200, { total: changes.length, items: changes.slice(Number(query.get('offset') ?? 0)).slice(0, Number(query.get('limit') ?? 50)) }),
    async 'POST /publications'(_, __, { confirm_removed: confirmed = [], confirm_commits: commits = [] }) {
      if (m.vanishing.map((p) => p.path).join() !== confirmed.join()) return problem(409, 'pages_would_disappear', { details: { pages: m.vanishing } });
      if (m.commits.map((c) => c.id).join() !== commits.join()) return problem(409, 'other_commits', { details: { commits: m.commits } });
      publication = { id: `pub${++ids}`, state: 'running', output: 'Building\n' };
      return json(202, publication);
    },
    async 'GET /publications/{id}'() {
      publication.output += 'Uploading\n';
      if (publication.output.length > 40) publication.state = 'done';
      return json(200, publication);
    },
  };
  function planReply(id, limit, offset, status = 200) {
    const { items, ...plan } = plans.get(id);
    return json(status, { ...plan, files: { total: items.length, items: items.slice(offset, offset + limit) } });
  }

  m.answer = async ({ method, url, headers, data }) => {
    const path = url.pathname.replace('/api/v1', '');
    if (path === '/openapi.yaml') {
      const text = await (await fetch(url)).text();
      const more = Object.entries(REQUESTS).map(([p, methods]) => `  ${p}:\n${methods.map((name) => `    ${name}:\n`).join('')}`).join('');
      return { status: 200, headers: { 'Content-Type': 'application/yaml' }, body: text.replace(/^components:/m, `${more}\ncomponents:`) };
    }
    const [, site, rest] = /^\/sites\/([^/]+)(\/.*)$/.exec(path) ?? [];
    if (!site) return null;
    let body = null;
    if (data.length > 0) body = /json/.test(headers['Content-Type']) ? JSON.parse(data.toString()) : data;
    for (const [name, handler] of Object.entries(handlers)) {
      const [wanted, pattern] = name.split(' ');
      const match = new RegExp(`^${pattern.replaceAll(/\{\w+\}/g, '([^/]+)')}$`).exec(rest);
      if (wanted !== method || !match) continue;
      if (method !== 'GET') m.asked.push({ method, path: rest, headers, body });
      const f = m.failNext;
      if (f && f.method === method && rest.endsWith(f.end)) {
        m.failNext = null;
        return problem(f.status, f.code, f.more);
      }
      return handler(site, match.slice(1).map(decodeURIComponent), body, headers, url.searchParams);
    }
    return null;
  };
  return m;
}
