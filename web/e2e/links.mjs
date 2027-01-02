// Uses the list of dead links to other sites in a real Chrome.
//   node e2e/links.mjs [folder for screenshots]
// No other site is asked. Javert itself refuses to ask this computer, so a
// server here cannot stand in for one: the Go tests of deadlinks and localapi
// do that. Here the service checks a site whose only links are to this
// computer, and the rest of the screen is tested with MADE UP replies.
import { mkdirSync } from 'node:fs';
import http from 'node:http';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, tempFolder, until } from './lib.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
const asked = [];
const here = http.createServer((request, reply) => { asked.push(request.url); reply.writeHead(404).end(); });
try {
  await new Promise((r) => here.listen(0, '127.0.0.1', r));
  j.run('site', 'add', makeSite(join(temp.dir, 'sites/made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'layouts/all.html': '{{ .Title }}{{ .Content }}',
    'content/one.md': `---\ntitle: One\n---\n[a](http://127.0.0.1:${here.address().port}/a) and [b](http://localhost:${here.address().port}/b)\n`,
  }), '--name', 'made');
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  await until('the site to load', async () => (await j.send('GET', '/sites/made', { token })).body.state === 'ready');
  const id = (await j.send('GET', '/sites/made/pages?q=One', { token })).body.items[0].id;
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const open = async () => {
    const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
    const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: '/sites/made/about' })}`);
    await tab.see('Links to other sites');
    return tab;
  };
  const press = (tab, text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('section button')].find((b) => b.innerText === ${JSON.stringify(text)} && !b.disabled); b?.click(); return !!b; })()`);
  const tab = await open();
  await tab.see('Not checked yet');
  check('nothing is checked before the user asks', (await j.send('GET', '/sites/made/dead-links', { token })).body.state === 'never');
  await press(tab, 'Check now');
  await tab.see('Last checked');
  await tab.see('All of them work, or their sites do not say.');
  check('a real check runs to its end, and asks nothing on this computer', asked.length === 0, asked);
  await tab.run('location.reload()');
  await tab.see('Last checked');
  check('its result is still there after reloading', true);

  // MADE UP from here on.
  const made = await open();
  let now = { state: 'never', finished: null, error: null, links_total: 0, links_checked: 0, total: 0, items: [] };
  const posts = [];
  const json = (status, body) => ({ status, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  await made.intercept('*/made/*-links*', ({ method, url }) => {
    if (method === 'POST') { posts.push(url.pathname); now = { ...now, state: 'running' }; return json(202, now); }
    const from = Number(url.searchParams.get('offset'));
    return json(200, { ...now, items: now.items.slice(from, from + Number(url.searchParams.get('limit'))) });
  });
  await press(made, 'Check now');
  await made.see('Starting…');
  check('made up: it says that it starts, and not that there are 0 links', !(await made.run('document.querySelector("section[aria-label*=other]").innerText')).includes('0 link') && posts.length === 1);
  now = { ...now, links_total: 210, links_checked: 40 };
  await made.see('40 of 210 links checked');
  check('made up: it shows how far it is', await made.run('[...document.querySelectorAll("section button")].some((b) => b.innerText === "Checking…" && b.disabled)'));
  const page = { id, path: 'content/one.md', url: '/one/', title: 'One' };
  now = { state: 'done', finished: '2026-01-02T03:04:05Z', error: null, links_total: 210, links_checked: 210, total: 60, items: Array.from({ length: 60 }, (_, i) => ({
    url: `https://example.org/gone/${i}`, reason: '404 Not Found', since: '2026-01-01T03:04:05Z', pages: i ? [page] : [page, { id: null, path: null, url: '/tags/<b>x</b>/', title: null }], pages_total: i ? 1 : 130 })) };
  await made.see('60 links that do not work');
  const text = await made.run('document.querySelector("section[aria-label*=other]").innerText');
  check('made up: each link has its reason and its posts', ['https://example.org/gone/0', '404 Not Found', 'and 128 more', '/tags/<b>x</b>/'].every((t) => text.includes(t)));
  if (shots) { await made.run('document.querySelector("section[aria-label*=other]").scrollIntoView()'); await made.screenshot(join(shots, 'dead-links.png')); }
  await press(made, 'Next →');
  await made.see('https://example.org/gone/59');
  check('made up: all of them can be reached', true);
  now = { ...now, state: 'failed', error: 'Hugo could not build the site.', total: 0, items: [] };
  await press(made, 'Check now');
  now = { ...now, state: 'failed' };
  await made.see('The check did not work');
  check('made up: it says why a check failed', (await made.run('document.querySelector("section[aria-label*=other]").innerText')).includes('Hugo could not build the site.'));
  now = { ...now, state: 'done', total: 1, items: [{ url: 'https://example.org/gone', reason: '410 Gone', since: '2026-01-01T03:04:05Z', pages: [page], pages_total: 1 }] };
  await made.run('location.reload()');
  await made.see('1 link that does not work');
  await made.run('document.querySelector(".dead-links ul a").click()');
  await made.until('the editor', 'document.querySelector("[name=title]")?.value === "One"');
  check('a post with a dead link opens in the editor', true);
  const problems = [...tab.problems, ...made.problems];
  check('nothing went wrong in the pages', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 900))}`);
  }
  console.log(j.log().split('\n').slice(-5).join('\n'));
}
await browser?.close();
here.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
