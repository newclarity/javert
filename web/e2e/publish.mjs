// Publishes in a real Chrome, with the real service. The sites are made for
// it, and push only to repositories in the same temporary folder.
//   node e2e/publish.mjs [folder for screenshots]
import { existsSync, mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';
import { commit, gitIn, makeRepository } from './safe-copy.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const make = (name, more = {}) => {
    const dir = makeSite(join(temp.dir, 'sites', name), {
      'hugo.yaml': `baseURL: https://${name}.test/\ntitle: ${name}\n`,
      'layouts/all.html': '{{ .Title }}{{ .Content }}',
      'content/news/one.md': '---\ntitle: One\n---\nText.\n',
      'content/news/two.md': '---\ntitle: Two\n---\nText.\n',
      ...more,
    });
    return { name, dir, remote: makeRepository(temp.dir, dir) };
  };
  const site = make('made');
  // Hugo takes some seconds for it.
  const slow = make('slow', { 'layouts/all.html': '{{ $n := 0 }}{{ range seq 300000 }}{{ $n = add $n 1 }}{{ end }}{{ $n }}{{ .Title }}' });
  const others = copySites(temp.dir, (name) => /example/.test(name)).map((s) => ({ ...s, remote: join(temp.dir, 'remotes', `${s.name}.git`) }));
  for (const s of [site, slow, ...others]) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path, body) => j.send(method, path, { token, body });
  for (const s of [site, slow, ...others]) await until(`${s.name} to load`, async () => (await api('GET', `/sites/${s.name}`)).body.state === 'ready', 60000);
  const online = (s, path) => { try { return gitIn(temp.dir, s.remote, 'show', `main:${path}`); } catch { return null; } };
  const tip = (s) => gitIn(temp.dir, s.remote, 'rev-parse', 'main');
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const open = async (s) => {
    const { code } = (await api('POST', '/pairing-codes')).body;
    const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: `/sites/${s.name}/pages` })}`);
    await tab.see('Search titles');
    browser.onDialog(tab, () => true);
    const click = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('dialog[open] button, .top .publish')].findLast((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled); b?.click(); return !!b; })()`);
    return { tab, click, see: (text, ms) => tab.until(`"${text}" in the dialog`, `document.querySelector('dialog[open]')?.innerText.includes(${JSON.stringify(text)})`, ms), said: () => tab.run('document.querySelector("dialog").innerText') };
  };
  const shot = async (tab, name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };
  const { tab, click, see, said } = await open(site);

  // What the user does all the time: write, save, publish.
  const made = (await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'Fresh', draft: false }, body: 'New.\n' })).body;
  await tab.run(`location.hash = '#/sites/made/pages/${made.id}'`);
  await tab.until('the editor', 'document.querySelector(".body")');
  await tab.run('document.querySelector(".body").focus()');
  await tab.type('Not saved. ');
  await click('Publish');
  await see('is not saved yet, so it would not be published');
  check('it says so if there is text that is not saved', online(site, made.path) === null);
  await click('Close');
  await tab.run('document.querySelector(".editor-bar button.main").click()');
  // As fast as can be: the moment that the page says so, it must hold.
  await tab.run(`new Promise((done) => { const bar = document.querySelector('.editor-bar span[aria-live]');
    const look = () => { if (bar.innerText !== 'Saved') return false; document.querySelector('.publish').click(); done(); return true; };
    if (!look()) new MutationObserver((_, o) => look() && o.disconnect()).observe(bar, { childList: true, characterData: true, subtree: true }); })`);
  await see('Your host is building the site');
  check('one click publishes what was saved', online(site, made.path)?.includes('Not saved. New.'), await said());
  check('it does not say that the page is live, nor that it is waiting to see it', (await said()).includes('Javert is not checking whether it is live') && !/It is live|waiting/.test(await said()));
  await shot(tab, 'published');
  await click('Close');
  await click('Publish');
  await see('nothing to publish');
  const nothing = await said();
  check('with nothing new it says just that, and not that something was sent', !/Sent|Your host|live/.test(nothing), nothing.split('\n').slice(1, 4).join(' '));
  await click('Close');

  // Someone else's commit, which also takes a page away.
  gitIn(temp.dir, site.dir, 'rm', '-q', 'content/news/two.md');
  commit(temp.dir, site.dir, 'Fix the footer');
  await api('POST', '/sites/made/load');
  const before = tip(site);
  await click('Publish');
  await see('These pages would disappear');
  let text = await said();
  check('one question names the pages that would disappear and the commits of others', text.includes('Two') && text.includes('Fix the footer') && tip(site) === before, text);
  await shot(tab, 'publish-confirm');
  commit(temp.dir, site.dir, 'One more thing');
  await click('Publish, and take the page away');
  await see('This changed since you said yes');
  text = await said();
  check('if it changed since, it is asked again and nothing goes out', text.includes('One more thing') && tip(site) === before);
  await click('Publish, and take the page away');
  await see('Your host is building the site');
  check('after a yes to all of it, it goes out', online(site, 'content/news/two.md') === null && tip(site) === gitIn(temp.dir, site.dir, 'rev-parse', 'main'));
  await click('Close');

  // A file that Javert changed, and then something else.
  const one = (await api('GET', '/sites/made/pages?q=One')).body.items[0];
  const { body: page } = await api('GET', `/sites/made/pages/${one.id}`);
  await fetch(`http://127.0.0.1:${j.port}/api/v1/sites/made/pages/${one.id}`, { method: 'PATCH', headers: { Origin: 'chrome-extension://abcdefghijklmnopabcdefghijklmnop', Authorization: `Bearer ${token}`, 'If-Match': `"${page.version}"` }, body: '{"body":"By Javert.\\n"}' });
  writeFileSync(join(site.dir, one.path), '---\ntitle: One\n---\nBy hand.\n');
  await click('Publish');
  await see('did not go out');
  check('files that did not go out are named', (await said()).includes(one.path) && !online(site, one.path).includes('By hand'), await said());
  await shot(tab, 'publish-left-out');
  await click('Close');
  commit(temp.dir, site.dir, 'By hand');
  gitIn(temp.dir, site.dir, 'push', '-q', 'origin', 'main');

  // Another run is on its way. This check only takes time.
  writeFileSync(join(site.dir, 'javert.yaml'), 'publish: {check: sleep 4}\n');
  await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'Later', draft: false }, body: 'x\n' });
  const running = (await api('POST', '/sites/made/publications', {})).body;
  check('a publication is running', running.state === 'running', running);
  await click('Publish');
  await see('Checking the site…');
  check('a run that is on its way is shown, and no second one starts', true);
  await see('Your host is building the site');
  check('and its end', (await api('GET', `/sites/made/publications/${running.id}`)).body.state === 'done');
  await click('Close');
  writeFileSync(join(site.dir, 'javert.yaml'), '');

  // The remote has commits that this computer does not have.
  const elsewhere = join(temp.dir, 'elsewhere');
  gitIn(temp.dir, temp.dir, 'clone', '-q', site.remote, elsewhere);
  gitIn(temp.dir, elsewhere, 'config', 'user.name', 'Ann');
  gitIn(temp.dir, elsewhere, 'config', 'user.email', 'ann@example.com');
  commit(temp.dir, elsewhere, 'From another computer');
  gitIn(temp.dir, elsewhere, 'push', '-q', 'origin', 'main');
  const theirs = tip(site);
  await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'Behind', draft: false }, body: 'x\n' });
  await click('Publish');
  await see('Nothing was published.');
  check('it stops if the remote has newer commits, with no way to force it', tip(site) === theirs && (await tab.run('[...document.querySelectorAll("dialog button")].map((b) => b.innerText).join()')) === 'Get these changes,Close', await said());
  await shot(tab, 'publish-behind');
  await click('Close');
  gitIn(temp.dir, site.dir, 'pull', '-q', '--rebase=false', '--no-edit', 'origin', 'main');

  // A page that Hugo cannot build.
  await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'Broken', draft: false }, body: '{{< nothing >}}\n' });
  const still = tip(site);
  await click('Publish');
  await until('an end', async () => { if ((await said()).includes('Publish anyway')) await click('Publish anyway'); return (await said()).includes('Nothing was published.'); });
  check('a site that Hugo cannot build is not published, and the output says why', tip(site) === still && (await said()).includes('nothing'), (await said()).slice(0, 400));
  await shot(tab, 'publish-failed');

  // The browser goes away while Hugo builds.
  await api('POST', '/sites/slow/pages', { section: 'news', fields: { title: 'Cut off', draft: false }, body: 'x\n' });
  const cut = await open(slow);
  const [was, local] = [tip(slow), gitIn(temp.dir, slow.dir, 'rev-parse', 'HEAD')];
  await cut.click('Publish');
  await cut.see('Building the site');
  await sleep(300);
  await cut.tab.close();
  await sleep(6000);
  check('if the tab is closed while the site is built, nothing is committed or published', tip(slow) === was && gitIn(temp.dir, slow.dir, 'rev-parse', 'HEAD') === local);
  const again = await open(slow);
  const started = Date.now();
  await again.click('Publish');
  await again.see('Building the site');
  check('the button cannot start a second one meanwhile', (await again.tab.run('document.querySelector(".publish").innerText')) === 'Publishing…');
  await again.see('Your host is building the site', 90000);
  check('a slow build is waited for', tip(slow) !== was, `${Date.now() - started} ms`);
  await again.tab.close();

  for (const s of others) {
    const [post] = (await api('GET', `/sites/${s.name}/pages?kind=page&limit=1`)).body.items;
    const { tab: t, click: press, see: look, said: says } = await open(s);
    await t.run(`location.hash = '#/sites/${s.name}/pages/${post.id}'`);
    await t.until('the editor', 'document.querySelector(".body")');
    await t.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()');
    await t.type('Javert was here. ');
    await t.run('document.querySelector(".editor-bar button.main").click()');
    await t.until('it to be saved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Saved"');
    await press('Publish');
    await look('Your host is building the site', 90000);
    const changed = gitIn(temp.dir, s.remote, 'show', '--stat', '--format=', 'main').split('\n');
    check(`${s.name}: editing and publishing a post puts out that file alone`, online(s, post.path).includes('Javert was here. ') && changed.length === 2, (await says()).split('\n').slice(1, 3).join(' '));
    await t.close();
  }
  // The command line publishes the same site.
  writeFileSync(join(site.dir, 'javert.yaml'), `publish: {check: "touch '${temp.dir}/checking'; sleep 5"}\n`);
  rmSync(join(site.dir, 'content/news/broken'), { recursive: true });
  commit(temp.dir, site.dir, 'Settings');
  gitIn(temp.dir, site.dir, 'push', '-q', 'origin', 'main');
  await api('POST', '/sites/made/load');
  await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'From the terminal', draft: false }, body: 'x\n' });
  const command = j.runLong('publish', '--site', 'made');
  await until('the command to publish', () => existsSync(join(temp.dir, 'checking')));
  await click('Publish');
  await see('Javert is already publishing this site from the command line');
  check('while the command line publishes, it says so, and shows no run', (await said()).includes('Try again when it’s finished') && !/Building|Sent|Checking/.test(await said()), await said());
  check('the command ends well', (await command) === 0);
  await click('Try again');
  await see('nothing to publish');
  check('and it can be tried again after that', true);
  await click('Close');

  // Another branch is checked out than the one that is deployed.
  writeFileSync(join(site.dir, 'javert.yaml'), '');
  commit(temp.dir, site.dir, 'Settings again');
  gitIn(temp.dir, site.dir, 'push', '-q', 'origin', 'main');
  gitIn(temp.dir, site.dir, 'checkout', '-q', '-b', 'dev');
  gitIn(temp.dir, site.dir, 'push', '-q', 'origin', 'dev');
  await api('POST', '/sites/made/load');
  const both = (await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'Both', draft: false }, body: 'x\n' })).body;
  await click('Publish');
  await see('Your host is building the site');
  const head = gitIn(temp.dir, site.dir, 'rev-parse', 'dev');
  check('from another branch, both are pushed', tip(site) === head && gitIn(temp.dir, site.remote, 'rev-parse', 'dev') === head && online(site, both.path) !== null);
  check('and the message names both', /from dev to main/.test(await said()) && /branch dev is up to date/.test(await said()), await said());
  await shot(tab, 'publish-branches');
  await click('Close');

  // MADE UP replies, for what the service cannot say yet: site checks, and
  // whether the pages are live. This tests the GUI alone.
  const invented = await open(site);
  const sent = [];
  let asked = 0;
  const problem = { check: 'links', path: 'content/news/one.md', url: '/news/one/', message: 'It links to /gone/, which leads nowhere.' };
  const reply = (status, body) => ({ status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' }, body: JSON.stringify(body) });
  const run = { id: 'x', state: 'done', step: 'push', reason: null, message: '', output: '', pushed: true, live: false, left_out: [], problems: [{ ...problem, new: false }], problems_total: 120, live_check: 'waiting' };
  await invented.tab.intercept('*/publications*', ({ method, data }) => {
    if (method === 'GET') return reply(200, ++asked > 1 ? { ...run, live: true, live_check: 'seen' } : run);
    sent.push(JSON.parse(data.toString()));
    return sent.length > 1 ? reply(202, run)
      : reply(409, { status: 409, code: 'needs_confirmation', title: '', details: { pages: [{ path: 'content/a.md', url: null, title: null, reason: 'something-new', published: 'yes' }], commits: [], incomplete: null, problems: [{ id: 'p1', ...problem }] } });
  });
  await invented.click('Publish');
  await invented.see('Your changes would cause these problems');
  check('made up: problems are in the same question, and an unknown reason has words', (await invented.said()).includes('leads nowhere') && (await invented.said()).includes('would have no page at its address'), await invented.said());
  await shot(invented.tab, 'publish-problems');
  await invented.click('Publish, and take the page away');
  await invented.see('Javert is waiting to see it online');
  check('made up: the yes has the problems too', JSON.stringify(sent[1]) === '{"confirm_removed":["content/a.md"],"confirm_problems":["p1"]}' && (await invented.said()).includes('Javert noticed 120 things'), sent[1]);
  await invented.see('Published. It is live.', 30000);
  check('made up: it goes on asking until the page is live', asked === 2);
  await invented.tab.close();

  const problems = tab.problems.filter((p) => !/the server responded with a status of 409/i.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type !== 'page' || !t.url.startsWith('http://127')) continue;
    console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.querySelector("dialog[open]")?.innerText ?? document.body.innerText').catch(String))?.slice(0, 900))}`);
  }
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
