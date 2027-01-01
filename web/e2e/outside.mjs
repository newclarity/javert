// Changes a site's files behind Javert's back while the GUI shows them, in a real
// Chrome.
//   node e2e/outside.mjs [folder for screenshots]
//
// STAND-IN: as long as the service has no GET /sites/{site}/version, this test
// answers that request itself, and has the files loaded after each change, which
// the service is going to do by itself. With the real request it does neither.
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
const post = (n, body = `Text ${n}.`) => `---\ntitle: Post ${String(n).padStart(2, '0')}\ndate: 2025-01-${String((n % 28) + 1).padStart(2, '0')}\ntags: [Good]\n---\n${body}\n`;
let browser;
try {
  const dir = makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\ntaxonomies: {tag: tags}\n',
    'content/news/long.md': `---\ntitle: Long\n---\n${'A line of a long text, with some words in it.\n'.repeat(5000)}`,
    ...Object.fromEntries(Array.from({ length: 40 }, (_, n) => [`content/news/p${n}.md`, post(n)])),
  });
  j.run('site', 'add', dir, '--name', 'made');
  j.run('site', 'add', makeSite(join(temp.dir, 'aside'), { 'hugo.yaml': 'title: Aside\n', 'content/a.md': '---\ntitle: A\n---\n' }), '--name', 'aside');
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path, body) => j.send(method, path, { token, body });
  for (const s of ['made', 'aside']) await until(`${s} to load`, async () => (await api('GET', `/sites/${s}`)).body.state === 'ready');
  await api('PATCH', '/sites/aside', { archived: true });
  const document = await (await fetch(`http://127.0.0.1:${j.port}/api/v1/openapi.yaml`)).text();
  const standIn = !document.includes('/sites/{site}/version:');
  console.log(standIn ? 'With a STAND-IN for the service’s part' : 'With the real service');

  browser = await chrome(temp.dir);
  const { code } = (await api('POST', '/pairing-codes')).body;
  const tab = await browser.open('about:blank');
  const asked = [];
  let broken = false;
  await tab.intercept('*/api/v1/*', async ({ url }) => {
    if (url.pathname.endsWith('/openapi.yaml') && standIn) {
      return { status: 200, headers: { 'Content-Type': 'application/yaml' }, body: document.replace(/^paths:$/m, 'paths:\n  /sites/{site}/version:\n    get:') };
    }
    if (!url.pathname.endsWith('/version')) return undefined;
    const name = url.pathname.split('/').at(-2);
    asked.push({ name, at: Date.now() });
    if (broken) return { status: 500, headers: { 'Content-Type': 'application/problem+json' }, body: '{"code":"internal","title":"Broken","status":500}' };
    if (!standIn) return undefined;
    const { body } = await api('GET', `/sites/${name}`);
    return { status: 200, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ version: createHash('sha256').update(JSON.stringify(body)).digest('hex') }) };
  });
  await tab.send('Page.navigate', { url: `http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: '/sites/made/pages?sort=title&q=post' })}` });
  /** Changes files as another program does. */
  const outside = async (change) => {
    change();
    if (standIn) await api('POST', '/sites/made/load');
  };
  const file = (name) => join(dir, `content/news/${name}.md`);
  const edit = (name, from, to) => () => writeFileSync(file(name), readFileSync(file(name), 'utf8').replace(from, to));
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `outside-${name}.png`)); };
  const go = (hash) => tab.run(`location.hash = ${JSON.stringify(hash)}`);

  // A list.
  await tab.see('Post 39');
  await tab.run(`(() => { const box = (t) => document.querySelector('[aria-label="Tick ' + t + '"]'); box('Post 20').click(); box('Post 21').click(); box('Post 21').focus(); scrollTo(0, 700);
    window.table = document.querySelector('table.list'); window.gaps = 0;
    new MutationObserver(() => { if (!document.contains(window.table) || document.querySelectorAll('.list tbody tr').length < 39) window.gaps++; }).observe(document.body, { childList: true, subtree: true }); })()`);
  const where = () => tab.run('[scrollY, document.activeElement.ariaLabel, location.hash].join(" ")');
  const before = await where();
  const since = Date.now();
  await outside(edit('p22', 'Post 22', 'Post 22 from outside'));
  await tab.see('Post 22 from outside', 15000);
  check('a list shows a change from outside by itself', true, `${Date.now() - since} ms`);
  check('filters, scroll position and focus stay', (await where()) === before, `${before}, ${await where()}`);
  check('what was ticked stays ticked', (await tab.run('document.querySelector(".actions").innerText')).includes('2 ticked'));
  await outside(() => rmSync(file('p20')));
  await tab.until('the page to go', '!document.body.innerText.includes("Post 20")', 15000);
  await tab.until('the ticks', 'document.querySelector(".actions").innerText.includes("1 ticked")');
  check('a page that was deleted outside is no longer ticked', true);
  check('the list never went away meanwhile', (await tab.run('window.gaps')) === 0);

  // The editor, with nothing unsaved.
  const idOf = async (title) => (await api('GET', `/sites/made/pages?q=${encodeURIComponent(title)}&kind=page`)).body.items[0].id;
  const open = async (title) => {
    await go(`#/sites/made/pages/${await idOf(title)}`);
    await tab.until('the editor', `document.querySelector("[name=title]")?.value === ${JSON.stringify(title)}`);
  };
  const body = () => tab.run('document.querySelector(".body").value');
  const status = () => tab.run('document.querySelector(".editor-bar span[aria-live]").innerText');
  const problem = () => tab.run('document.querySelector(".notes").innerText');
  const press = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].find((b) => b.innerText.trim() === ${JSON.stringify(text)} && !b.disabled); b?.click(); return !!b; })()`);
  await open('Post 01');
  await tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(5, 5); })()');
  await outside(edit('p1', 'Text 1.', 'New words. Text 1.'));
  await tab.until('the new text', 'document.querySelector(".body").value.startsWith("New words.")', 15000);
  check('with nothing unsaved the editor shows the new text, and says so', (await status()) === 'Updated: the page was changed elsewhere', await status());
  check('the cursor stays at its words', await tab.run('(() => { const b = document.querySelector(".body"); return document.activeElement === b && b.value.slice(b.selectionStart).startsWith("1."); })()'));
  await tab.type('X');
  await tab.until('unsaved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Not saved"');
  await press('Save');
  await tab.until('saved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Saved"');
  await sleep(6500);
  check('a save by Javert itself is no change from elsewhere', (await status()) === 'Saved' && (await problem()) === '' && readFileSync(file('p1'), 'utf8').includes('New words. Text X1.'), [await status(), await problem()]);

  // With unsaved text.
  await tab.run('document.querySelector(".body").setSelectionRange(0, 0)');
  await tab.type('Mine. ');
  await outside(edit('p1', 'New words.', 'Theirs.'));
  await tab.see('This page was changed since you opened it', 15000);
  await shot('conflict');
  check('with unsaved text it says so, and keeps the text', (await body()).startsWith('Mine. New words.') && (await status()) === 'Not saved', (await body()).slice(0, 40));
  check('it can show the text as it is now', (await tab.run('document.querySelector(".theirs").textContent')).startsWith('Theirs.'));
  check('nothing was written over the other change', readFileSync(file('p1'), 'utf8').includes('Theirs.'));
  await press('Save mine over it');
  await until('the save', () => readFileSync(file('p1'), 'utf8').includes('Mine. New words.'));
  await tab.until('no notice', 'document.querySelector(".notes").innerText === ""');
  check('mine can be saved over it', true);

  // A page that is deleted.
  await tab.type('More. ');
  const text = await body();
  await outside(() => rmSync(file('p1')));
  await tab.see('This page was deleted elsewhere', 15000);
  await shot('deleted');
  check('a page deleted outside is not lost', (await body()) === text);
  await press('Save it as a new page');
  await until('the page again', () => existsSync(file('p1')));
  const again = readFileSync(file('p1'), 'utf8');
  await tab.until('no notice', '!document.body.innerText.includes("deleted elsewhere")');
  check('it can be saved as a new page, in its place', again.includes(text.trim()) && /title: "?Post 01/.test(again) && /Good/.test(again) && !/draft: true/.test(again), again);
  await sleep(6500);
  check('and that counts as saved', (await problem()) === '' && (await status()) !== 'Not saved', [await problem(), await status()]);

  // A plan.
  const plan = (await api('POST', '/sites/made/plans', { kind: 'edit_pages', pages: { ids: [await idOf('Post 05')] }, archived: true })).body;
  await go(`#/sites/made/plans/${plan.id}`);
  await tab.see('Nothing is changed yet');
  await sleep(300);
  check('a plan that is new has no notice', !(await tab.run('document.body.innerText')).includes('out of date'));
  await outside(edit('p6', 'Text 6.', 'Other text.'));
  await tab.see('this may be out of date', 15000);
  check('a plan says that the site was changed since', true);

  // Edits in the database that are not in the files.
  const [database] = readdirSync(join(temp.dir, 'state/databases')).filter((f) => f.endsWith('.db')).filter((f) =>
    execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state/databases', f), 'SELECT count(*) FROM pages'], { encoding: 'utf8' }) > 5);
  await go('#/sites/made/pages?q=post');
  await tab.see('Post 05');
  execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state/databases', database), '.timeout 5000', "UPDATE pages SET body = 'From SQL.' WHERE path LIKE '%p9.md'"]);
  await outside(edit('p10', 'Post 10', 'Post 10 from outside'));
  await tab.see('Changes in the site’s files are not shown yet', 15000);
  await shot('unsaved-edits');
  check('it says why a change is not shown, with a way to the edits', await tab.run('document.querySelector(".outdated a").hash === "#/sites/made/history"') && !(await tab.run('document.body.innerText')).includes('Post 10 from outside'));
  execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state/databases', database), '.timeout 5000', "UPDATE pages SET body = 'Text 9.\n' WHERE path LIKE '%p9.md'"]);
  await outside(() => {});
  await tab.see('Post 10 from outside', 15000);
  await tab.until('the notice to go', '!document.querySelector(".outdated")');
  check('the notice goes away with its reason, and the change is shown', true);

  // Typing. The same is measured while nothing is asked, and while every answer is another one.
  await open('Long');
  const typing = (seconds) => tab.run(`(async () => {
    const b = document.querySelector('.body'); b.focus(); b.setSelectionRange(9, 9);
    const long = []; const o = new PerformanceObserver((l) => long.push(...l.getEntries().map((e) => e.duration))); o.observe({ type: 'longtask' });
    const took = []; const end = performance.now() + ${seconds * 1000};
    while (performance.now() < end) {
      const t = performance.now(); document.execCommand('insertText', false, 'x'); await new Promise((r) => setTimeout(r)); took.push(performance.now() - t);
      await new Promise((r) => setTimeout(r, 60));
    }
    o.disconnect(); took.sort((a, b) => a - b);
    return { keys: took.length, median: took[took.length >> 1], p95: took[Math.floor(took.length * 0.95)], max: took.at(-1), long: long.length };
  })()`);
  const visible = (yes) => tab.run(`Object.defineProperty(document, 'hidden', { configurable: true, value: ${!yes} }); document.dispatchEvent(new Event('visibilitychange'))`);
  await visible(false);
  await sleep(500);
  let n = asked.length;
  const quiet = await typing(11);
  check('a tab that is hidden asks nothing', asked.length === n);
  await visible(true);
  await until('it to ask again at once', () => asked.length > n, 1000);
  let m = 0;
  const changing = setInterval(() => void outside(() => writeFileSync(file('p12'), post(12, `Change ${++m}.`))).catch(() => {}), 2000);
  n = asked.length;
  const watched = await typing(11);
  clearInterval(changing);
  const show = (r) => `median ${r.median.toFixed(1)}, 95% ${r.p95.toFixed(1)}, longest ${r.max.toFixed(1)} ms, ${r.long} long tasks`;
  check('typing in a long text is as quick while it asks', watched.p95 < quiet.p95 + 10 && asked.length > n, `not asking: ${show(quiet)}; asking, with changes: ${show(watched)}`);
  check('no text was lost while typing', (await body()).split('\n')[0].includes('x'.repeat(quiet.keys + watched.keys)));
  check('it asks every 5 seconds', asked.slice(n).length <= 4, asked.slice(n).length);

  // No answers.
  broken = true;
  n = asked.length;
  await sleep(16000);
  const waits = asked.slice(n).map((a, i, all) => (i ? a.at - all[i - 1].at : 0)).slice(1);
  check('it asks less often while there are no answers, and alarms nobody', waits.every((w) => w > 9000) && asked.length - n <= 3 && !(await problem()).includes('Broken'), waits);
  broken = false;

  // The sites.
  // What was typed is dropped.
  const off = browser.onDialog(tab, () => true);
  await go('#/');
  await tab.until('the sites', 'document.querySelector(".sites-part")');
  n = asked.length;
  await outside(() => rmSync(file('p30')));
  await tab.until('the count', 'document.querySelector("[data-site=made] .site-counts").innerText.includes("39 posts")', 20000);
  check('the counts of the sites stay right', true);
  check('an archived site is not asked about', !asked.slice(n).some((a) => a.name === 'aside'));
  off();
  const problems = tab.problems.filter((p) => !/status of (404|412|500)/.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 900))}`);
  }
  console.log(j.log().split('\n').filter((l) => /WARN|ERROR/.test(l)).slice(-6).join('\n').slice(0, 2500));
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
