// Saves and undoes changes that move or remove the address of a live post, in a
// real Chrome, with the real service and Hugo.
//   node e2e/moves.mjs [folder for screenshots]
import { execFileSync } from 'node:child_process';
import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';
import { commit, makeRepository } from './safe-copy.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const dir = makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\npermalinks:\n  page:\n    news: /:year/:slug/\n    notes: /tags/:slug/\n',
    'layouts/all.html': '{{ .Title }}{{ .Content }}',
    'content/news/one.md': '---\ntitle: One\ndate: 2025-01-02\n---\nFirst.\n',
    'content/news/two.md': '---\ntitle: Two\ndate: 2025-01-02\ntags: [Fresh]\n---\nText.\n',
    'content/notes/note.md': '---\ntitle: Note\ndate: 2025-01-02\n---\nText.\n',
  });
  makeRepository(temp.dir, dir, { when: '2025-01-02T00:00:00Z' });
  makeSite(dir, { 'content/news/recent.md': '---\ntitle: Recent\ndate: 2025-01-02\n---\nJust published.\n' });
  commit(temp.dir, dir, 'Recent', new Date(Date.now() - 36e5).toISOString());
  j.run('site', 'add', dir, '--name', 'made');
  const others = copySites(temp.dir);
  for (const s of others) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path) => j.send(method, path, { token });
  const loaded = (site) => until(`${site} to load`, async () => { const { body } = await api('GET', `/sites/${site}`); return body.state === 'ready'; }, 60000);
  await loaded('made');
  const pageOf = async (title) => (await api('GET', `/sites/made/pages?q=${title}`)).body.items[0];
  const { id } = await pageOf('One');
  const read = (name) => readFileSync(join(dir, `content/${name}.md`), 'utf8');
  const one = () => read('news/one');
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const { code } = (await api('POST', '/pairing-codes')).body;
  const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: `/sites/made/pages/${id}` })}`);
  const opened = (title) => tab.until('the editor', `document.querySelector("[name=title]")?.value === ${JSON.stringify(title)}`);
  await opened('One');

  // Every request is the service's to answer. A save can only be held up here.
  const patches = [];
  const plans = [];
  let held = null;
  await tab.intercept('*/api/v1/sites/*/p*', async ({ method, url, data }) => {
    if (method === 'POST' && url.pathname.endsWith('/plans')) plans.push(JSON.parse(data));
    if (method === 'PATCH') { patches.push(JSON.parse(data)); await held; }
  });
  const press = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].find((b) => b.innerText.trim() === ${JSON.stringify(text)} && !b.disabled); b?.click(); return !!b; })()`);
  const fill = async (name, text) => { await tab.run(`(() => { const i = document.querySelector('[name=${name}]'); i.focus(); i.select(); })()`); await tab.type(text); };
  const atStart = async (text) => { await tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()'); await tab.type(text); };
  const status = () => tab.run('document.querySelector(".editor-bar span[aria-live]").innerText');
  const says = (text) => tab.until(text, `document.querySelector(".editor-bar span[aria-live]").innerText.startsWith(${JSON.stringify(text)})`);
  const notes = () => tab.run('document.querySelector(".notes").innerText');
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };
  const typed = () => tab.run('document.querySelector(".body").value');

  const asks = () => tab.see('Save and redirect the old URL');

  // The save moves the address.
  const start = one();
  await fill('date', '2024-01-02');
  await atStart('Mine ');
  await press('Save');
  await asks();
  check('it shows both addresses, and that nothing was saved', (await notes()).includes('/2025/one/') && (await notes()).includes('/2024/one/') && (await status()) === 'Not saved' && one() === start, await notes());
  await shot('move-asked');
  await press('Cancel');
  await tab.until('the question to go', '!document.querySelector(".moved")');
  check('cancelling keeps what was typed, and saves nothing', (await typed()).startsWith('Mine ') && (await tab.run('document.querySelector("[name=date]").value')) === '2024-01-02' && one() === start);
  await press('Save');
  await asks();
  await atStart('Later ');
  await press('Save and redirect the old URL');
  await tab.see('now redirects to');
  const { redirect, ...again } = patches.at(-1);
  check('it sends the same change again, with redirect', redirect === true && JSON.stringify(again) === JSON.stringify(patches.at(-2)), patches);
  check('it says which redirect was added', /\/2025\/one\/ now redirects to \/2024\/one\//.test(await notes()), await notes());
  check('it was saved, with the redirect', one().includes('Mine ') && one().includes('2024-01-02') && /aliases:\s*\n?\s*(- |\[)\/2025\/one\//.test(one()), one());
  check('what was typed after the question is still there, and not called saved', (await typed()).startsWith('Later Mine ') && (await status()) === 'Not saved' && !one().includes('Later'));
  await shot('move-saved');
  await press('Save');
  await says('Saved');
  check('a save of the text alone asks nothing, and takes the notice away', patches.at(-1).redirect === undefined && one().includes('Later ') && !(await notes()).includes('redirects'));

  // A setting is changed back while it asks.
  await fill('date', '2023-01-02');
  await press('Save');
  await asks();
  await fill('date', '2022-05-06');
  await press('Save and redirect the old URL');
  await tab.until('the new question', 'document.querySelector(".moved")?.innerText.includes("/2022/one/")');
  check('a yes does not count for another address than was shown', patches.at(-1).redirect === undefined && one().includes('2024-01-02'), patches.at(-1));
  await fill('date', '2024-01-02');
  await press('Cancel');

  // The service takes long.
  let go;
  held = new Promise((r) => (go = r));
  await atStart('Slow ');
  await press('Save');
  await says('Still saving');
  await shot('move-slow');
  await atStart('Meanwhile ');
  check('typing goes on while a save waits', (await typed()).startsWith('Meanwhile Slow '));
  held = null;
  go();
  await says('Not saved');
  check('and that text stays, unsaved', one().includes('Slow ') && !one().includes('Meanwhile') && (await typed()).startsWith('Meanwhile Slow '));
  await press('Save');
  await says('Saved');

  // Another page is there, and one that Hugo makes itself.
  await fill('title', 'Two');
  await fill('date', '2025-01-02');
  await press('Save');
  await tab.see('Another page already has that address');
  await tab.see('Open Two');
  const link = await tab.run('(({ hash, target }) => ({ hash, target }))(document.querySelector(".notes .problem a"))');
  check('it shows which page has the address, and links to it', (await notes()).includes('content/news/two.md has /2025/two/') && !(await notes()).includes('redirect') && link.hash === `#/sites/made/pages/${(await pageOf('Two')).id}` && link.target === '_blank', await notes());
  await fill('title', 'One');
  await fill('date', '2024-01-02');

  // A date in the future.
  await fill('date', '2999-01-02');
  await press('Save');
  await tab.see('The date is in the future');
  check('a date that would take it down is named, and no redirect or archiving offered', !/redirect|Archive it/.test(await notes()) && !one().includes('2999'));
  await shot('move-down');
  await fill('date', '2024-01-02');
  // The editor has no field for it, but another program can send it.
  const { body: now } = await api('GET', `/sites/made/pages/${id}`);
  const expired = await fetch(`http://127.0.0.1:${j.port}/api/v1/sites/made/pages/${id}`, { method: 'PATCH', headers: { Authorization: `Bearer ${token}`, Origin: 'chrome-extension://abcdefghijklmnopabcdefghijklmnop', 'If-Match': `"${now.version}"` }, body: '{"fields":{"expiryDate":"2020-01-01"},"redirect":true}' });
  check('an expiry date in the past is refused', expired.status === 409 && (await expired.json()).code === 'was_published' && !one().includes('expiryDate'));

  // Changed by someone else first: that is settled first.
  await atStart('Over ');
  await fill('date', '2021-01-02');
  writeFileSync(join(dir, 'content/news/one.md'), `${one()}Theirs.\n`);
  await api('POST', '/sites/made/load');
  await press('Save');
  await tab.see('This page was changed since you opened it');
  await press('Save mine over it');
  await asks();
  check('after a conflict the redirect is asked, one question at a time', !(await notes()).includes('was changed since'));
  await press('Cancel');
  await tab.see('This page was changed since you opened it');
  await press('Save mine over it');
  await press('Save and redirect the old URL');
  await tab.see('now redirects to');
  check('then both are settled', one().includes('Over ') && one().includes('2021-01-02') && (await status()) === 'Saved', one());

  // Hugo cannot build the site.
  const broken = join(dir, 'layouts/page.html');
  writeFileSync(broken, '{{ if }}');
  await api('POST', '/sites/made/load');
  await loaded('made');
  await until('Hugo to fail', async () => (await api('GET', '/sites/made')).body.urls_error);
  await atStart('Again ');
  await fill('date', '2020-01-02');
  await press('Save');
  await tab.see('This page was not saved');
  await tab.see('page.html');
  check('if Hugo cannot build the site, it says so, with Hugo’s error, and keeps the text', (await typed()).startsWith('Again ') && !one().includes('Again') && (await notes()).includes('javert page edit'), await notes());
  await shot('move-unknown');
  rmSync(broken);
  await press('Try again');
  await asks();
  await press('Save and redirect the old URL');
  await tab.see('now redirects to');
  check('trying again after a repair goes on from there', one().includes('Again ') && one().includes('2020-01-02'));

  // A post that was just published may move.
  const open = async (title) => { await tab.run(`location.hash = "#/sites/made/pages/${(await pageOf(title)).id}"`); await opened(title); };
  await open('Recent');
  await fill('date', '2024-01-02');
  await press('Save');
  await says('Saved');
  check('a post that was just published moves without a question', read('news/recent').includes('2024-01-02') && !read('news/recent').includes('aliases'));
  await open('Note');
  await fill('title', 'Fresh');
  await press('Save');
  await tab.see('Another page already has that address');
  check('a page that Hugo makes itself is said to be one, without a link', (await notes()).includes('A page that Hugo makes itself, such as a topic or tag page, has /tags/fresh/') && !(await tab.run('!!document.querySelector(".notes .problem a")')), await notes());
  await fill('title', 'Note two');
  const note = read('notes/note');
  await press('Save');
  await asks();
  await press('Save and redirect the old URL');
  await tab.see('now redirects to');
  const moved = read('notes/note');
  check('a new title can move a page too', moved.includes('/tags/note/'), moved);

  // Undoing it.
  const undo = async () => {
    await tab.run('location.hash = "#/sites/made/pages"');
    await tab.see('Search titles');
    await tab.run('location.hash = "#/sites/made/history"');
    await tab.until('the history', '[...document.querySelectorAll("table td button")].some((b) => b.innerText === "Undo…" && !b.disabled)');
    await press('Undo…');
  };
  const carryOut = async () => { await tab.see('Nothing is changed yet'); await press('Change 1 file'); await tab.see('Done.'); };
  await undo();
  await carryOut();
  check('undoing a recent change asks nothing, and brings the file back as it was', read('notes/note') === note && plans.at(-1).redirect === undefined, read('notes/note'));
  await undo();
  await carryOut();
  check('undoing that brings the redirect back too, so it asks nothing', read('notes/note') === moved && plans.at(-1).redirect === undefined, read('notes/note'));
  // The post moves back, as if long after.
  const [database] = readdirSync(join(temp.dir, 'state'), { recursive: true }).filter((f) => /\.db$/.test(f)).filter((f) =>
    execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state', f), '.timeout 5000', 'SELECT title FROM site'], { encoding: 'utf8' }).trim() === 'Made');
  execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state', database), '.timeout 5000', "UPDATE changes SET saved_at = '2025-06-01T00:00:00Z'"]);
  await undo();
  await tab.see('Undo and redirect the old URL');
  const text = await tab.run('document.querySelector(".problem").innerText');
  check('undoing an older one shows both addresses first', text.includes('/tags/note/') && text.includes('/tags/note-two/') && text.includes('nothing was undone') && read('notes/note') === moved, text);
  await shot('move-undo');
  await press('Undo and redirect the old URL…');
  await carryOut();
  check('with the redirect it is undone, and the old address leads to the new one', plans.at(-1).redirect === true && /title: Note\n/.test(read('notes/note')) && read('notes/note').includes('/tags/note-two/'), read('notes/note'));

  writeFileSync(broken, '{{ if }}');
  execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state', database), '.timeout 5000', "UPDATE changes SET saved_at = '2025-06-01T00:00:00Z'"]);
  await undo();
  await tab.see('Hugo could not give the addresses');
  check('an undo shows Hugo’s error too', (await tab.run('document.querySelector(".problem pre").textContent')).includes('page.html'));
  rmSync(broken);
  await press('Try again');
  await tab.see('Nothing is changed yet');
  check('an undo can be tried again once Hugo can build the site', true);

  // "Edit this page" of a site that Hugo cannot build.
  // A run of Hugo from before the layout broke must be over, or its answer counts.
  await until('Hugo to be done', async () => {
    const { status, body } = await j.send('GET', '/sites/made/source?url=https://made.test/', { token });
    return status === 200 || body.details?.hugo_error;
  });
  writeFileSync(broken, '{{ if }}');
  await api('POST', '/sites/made/load');
  await tab.run('location.hash = "#/sites/made/at?url=https%3A%2F%2Fmade.test%2Ftags%2Ffresh%2F"');
  await tab.see('Hugo could not give the addresses');
  check('looking for a page shows Hugo’s error', (await tab.run('document.querySelector(".problem pre").textContent')).includes('page.html'));
  await shot('at-unknown');
  rmSync(broken);
  await press('Try again');
  await tab.see('1 post you can edit');
  check('and finds it once that is repaired', true);
  // MADE UP: Hugo has not been asked for long, and then an error with lines and marks.
  const more = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code: (await api('POST', '/pairing-codes')).body.code, to: '/sites/made/pages' })}`);
  await more.see('Search titles');
  let said = null;
  let asked = 0;
  await more.intercept('*/made/source*', () => { asked++; return { status: 503, headers: { 'Content-Type': 'application/problem+json' }, body: JSON.stringify({ status: 503, code: 'urls_unknown', title: 'x', details: { hugo_error: said } }) }; });
  await more.run('location.hash = "#/sites/made/at?url=https%3A%2F%2Fmade.test%2Fx%2F"');
  await more.see('Hugo is working out');
  await more.see('Try again in a moment');
  // The last one is on its way when the offer comes.
  await until('the last time', () => asked === 11, 5000).catch(() => {});
  await sleep(1500);
  check('made up: it asks some times by itself, and then offers to try again', asked === 11, asked);
  said = 'ERROR one\n  <b>two</b>';
  await more.run('[...document.querySelectorAll("button")].find((b) => b.innerText === "Try again").click()');
  await more.see('ERROR one');
  check('made up: Hugo’s error is plain text, with its lines', (await more.run('document.querySelector(".problem pre").innerText')) === said && !(await more.run('!!document.querySelector(".problem b")')));
  await more.close();

  // Copies of the test sites: another year for the newest post that has a date.
  for (const s of others) {
    await loaded(s.name);
    const { items } = (await api('GET', `/sites/${s.name}/pages?kind=page&draft=false&limit=50`)).body;
    let page;
    for (const p of items) {
      const { fields } = (await api('GET', `/sites/${s.name}/pages/${p.id}`)).body;
      const date = Object.entries(fields).find(([key]) => key.toLowerCase() === 'date')?.[1];
      if (typeof date === 'string' && /^20\d\d/.test(date)) { page = { ...p, date }; break; }
    }
    if (!page) { console.log(`     ${s.name} has no posts with a date`); continue; }
    await tab.run(`location.hash = "#/sites/${s.name}/pages/${page.id}"`);
    await tab.until('the editor', `document.querySelector("aside .path")?.innerText.replace(/\\s/g, "") === ${JSON.stringify(page.path.replaceAll(/\s/g, ''))}`);
    const file = () => readFileSync(join(s.dir, page.path), 'utf8');
    const old = file();
    await fill('date', page.date.replace(/^\d{4}/, '2001'));
    const from = Date.now();
    await press('Save');
    const what = await tab.until('an answer', `(() => { const n = document.querySelector('.notes').innerText; return document.querySelector('.moved') ? 'moves' : n || (document.querySelector('.editor-bar span[aria-live]').innerText === 'Saved' && 'stays'); })()`);
    const took = Date.now() - from;
    if (what === 'moves') {
      const kept = file() === old;
      await press('Save and redirect the old URL');
      await tab.see('now redirects to');
      check(`${s.name}: a date that moves a post is saved with a redirect`, kept && file().includes('2001') && /aliases/i.test(file()), `${took} ms`);
    } else check(`${s.name}: a date that moves nothing is saved without a question`, what === 'stays' && file().includes('2001') && !(await notes()), `${what}, ${took} ms`);
  }
  const problems = tab.problems.filter((p) => !/the server responded with a status of (409|412|503)/i.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 1200))}`);
  }
  console.log(j.log().split('\n').slice(-5).join('\n'));
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
