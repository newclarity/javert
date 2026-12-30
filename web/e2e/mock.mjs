// A MOCK of the requests that the service does not have yet. Only the tests
// use it: it sits between the test's browser and a real Javert, and answers
// what that cannot. Nothing of it is in the GUI, and it changes no site.
//
// It holds the shapes that were agreed with those who build the requests.
// Remove a request here once api/v1/openapi.yaml has it.

const REQUESTS = {
  '/sites/{site}/publications': ['post'],
  '/sites/{site}/publications/{id}': ['get'],
};

export function mockService() {
  const m = {
    /** What was asked, as { method, path, headers, body }. */
    asked: [],
    last: (method, end) => m.asked.findLast((a) => a.method === method && a.path.endsWith(end)),
    /** Makes the next request that matches fail: { method, end, status, code, more }. */
    failNext: null,
    vanishing: [],
    commits: [],
    incomplete: null,
  };
  let publication = null;
  let ids = 100;

  const json = (status, body, headers = {}) => ({ status, headers: { 'Content-Type': 'application/json', ...headers }, body: JSON.stringify(body) });
  const problem = (status, code, more = {}) => ({
    status,
    headers: { 'Content-Type': 'application/problem+json' },
    body: JSON.stringify({ type: `https://javert.app/problems/${code}`, title: `Mock: ${code}`, status, code, ...more }),
  });
  const handlers = {
    async 'POST /publications'(_, __, { confirm_removed: confirmed = [], confirm_commits: commits = [], confirm_incomplete: incomplete }) {
      if (m.vanishing.map((p) => p.path).join() !== confirmed.join() || m.commits.map((c) => c.id).join() !== commits.join() || (m.incomplete && !incomplete)) {
        return problem(409, 'needs_confirmation', { details: { pages: m.vanishing, commits: m.commits, incomplete: m.incomplete } });
      }
      publication = { id: `pub${++ids}`, state: 'running', step: 'push', reason: null, message: '', output: 'Building\n', branch: 'main', commit: 'abc', pushed: null, live: false,
        left_out: [{ path: 'notes.txt', reason: 'Javert did not change it' }], started: new Date().toISOString(), finished: null };
      return json(202, publication);
    },
    async 'GET /publications/{id}'() {
      publication.output += 'Uploading\n';
      if (publication.output.length > 40) publication.state = 'done';
      return json(200, publication);
    },
  };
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
