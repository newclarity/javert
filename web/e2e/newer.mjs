// Gets newer commits from a site's remote in a real Chrome, with the real
// service. The remotes are repositories in the same temporary folder, and
// "another computer" is a clone there.
//   node e2e/newer.mjs [folder for screenshots]
import { chmodSync, existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';
import { commit, gitIn, makeRepository } from './safe-copy.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const page = (title, text = 'Text.') => `---\ntitle: ${title}\n---\n${text}\n`;
  const make = (name, more = {}) => {
    const dir = makeSite(join(temp.dir, 'sites', name), {
      'hugo.yaml': `baseURL: https://${name}.test/\ntitle: ${name}\n`, 'layouts/all.html': '{{ .Title }}{{ .Content }}', '.gitignore': '*.log\n',
      'content/news/one.md': page('One'), 'content/news/two.md': page('Two'), ...more,
    });
    const remote = makeRepository(temp.dir, dir);
    const clone = join(temp.dir, `${name}-elsewhere`);
    gitIn(temp.dir, temp.dir, 'clone', '-q', remote, clone);
    gitIn(temp.dir, clone, 'config', 'user.name', 'Ann');
    gitIn(temp.dir, clone, 'config', 'user.email', 'ann@example.com');
    const s = {
      name, dir, remote,
      read: (file) => readFileSync(join(dir, file), 'utf8'),
      write: (file, text) => makeSite(dir, { [file]: text }),
      head: () => gitIn(temp.dir, dir, 'rev-parse', 'HEAD'),
      tip: () => gitIn(temp.dir, remote, 'rev-parse', 'main'),
      /** Another computer commits files and pushes them. */
      elsewhere: (message, files) => {
        gitIn(temp.dir, clone, 'pull', '-q', '--ff-only', 'origin', 'main');
        makeSite(clone, files);
        commit(temp.dir, clone, message);
        gitIn(temp.dir, clone, 'push', '-q', 'origin', 'main');
      },
    };
    return s;
  };
  const made = make('made');
  const broken = make('broken', { '.javert/config.yaml': 'nonsense: [\n' });
  const aside = make('aside');
  const all = [made, broken, aside];
  for (const s of all) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path, body) => j.send(method, path, { token, body });
  const state = async (s) => (await api('GET', `/sites/${s.name}`)).body.state;
  for (const s of [made, aside]) await until(`${s.name} to load`, async () => (await state(s)) === 'ready');
  await until('the broken one to fail', async () => (await state(broken)) === 'failed');
  await api('PATCH', '/sites/aside', { archived: true });
  browser = await chrome(temp.dir);
  console.log(await browser.version());

  const problems = [];
  /** The sites whose remotes the GUI asked about. */
  const asked = [];
  const open = async (s, to = 'pages') => {
    const tab = await browser.open('about:blank');
    await tab.intercept(`http://127.0.0.1:${j.port}/api/v1/*`, ({ url }) => { if (url.pathname.endsWith('/check-remote')) asked.push(url.pathname.split('/').at(-2)); });
    const { code } = (await api('POST', '/pairing-codes')).body;
    await tab.send('Page.navigate', { url: `http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: `/sites/${s.name}/${to}` })}` });
    await tab.until('the site', 'document.querySelector("main, .editor")');
    const click = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].findLast((b) => b.checkVisibility() && b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled); b?.click(); return !!b; })()`);
    return {
      tab, click,
      go: async (where) => { await tab.run(`location.hash = '#/sites/${s.name}/${where}'`); },
      /** What the notice says, opened. Empty if there is none. */
      notice: () => tab.run('(() => { const d = document.querySelector("details.newer"); if (!d) return ""; d.open = true; return d.innerText; })()'),
      noticed: async (text) => tab.until(`"${text}" in the notice`, `(() => { const d = document.querySelector('details.newer'); if (d) d.open = true; return d?.innerText.includes(${JSON.stringify(text)}); })()`),
      hasButton: (text) => tab.run(`[...document.querySelectorAll('button')].some((b) => b.checkVisibility() && b.innerText.trim() === ${JSON.stringify(text)})`),
      shot: async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); },
      close: async () => {
        problems.push(...tab.problems.filter((p) => !/the server responded with a status of 409/i.test(p)));
        await tab.close();
      },
    };
  };
  const check1 = async (p, expected) => { await p.go('about'); await p.click('Check for newer changes'); if (expected) await p.tab.see(expected); };

  // Nothing is newer.
  let p = await open(made);
  await until('the first look', () => asked.length === 1);
  await sleep(1500);
  check('with nothing newer, nothing is said', (await p.notice()) === '');
  const second = await open(made);
  await sleep(1500);
  check('another tab does not ask again within 10 minutes', asked.length === 1, asked);
  await second.close();
  await check1(p, 'main has everything that is on origin.');
  check('the button always asks, and its answer shows', asked.length === 2);

  // One is, and then another one comes before the user says yes.
  made.elsewhere('Add a third post', { 'content/news/three.md': page('Three') });
  await check1(p, 'See the notice at the top.');
  await p.noticed('Add a third post');
  let text = await p.notice();
  check('the notice has the number, the subject and the author', /^1 newer change on origin/.test(text) && text.includes('Ann, '), text.split('\n').slice(0, 4));
  await p.shot('newer-notice');
  made.elsewhere('Repair a typo', { 'content/news/two.md': page('Two', 'Better.') });
  const was = made.head();
  await p.click('Get these changes');
  await p.noticed('There are other changes by now. Please look again.');
  text = await p.notice();
  check('what came in between is shown first, and nothing is pulled', text.includes('Repair a typo') && text.includes('Add a third post') && made.head() === was && !existsSync(join(made.dir, 'content/news/three.md')));
  await p.click('Get these changes');
  await p.tab.see('Got the changes: 2 files');
  check('after a yes to both, the files are there', made.head() === made.tip() && made.read('content/news/two.md').includes('Better.') && (await p.notice()) === '');
  await p.shot('newer-done');
  await p.click('Close');
  await p.go('pages');
  await p.tab.see('Three');
  check('and Javert shows them', true);

  // Settings that decide what Publish does.
  made.elsewhere('Deploy in another way', { '.javert/config.yaml': 'publish: {check: "true"}\npublish_grace: 2h\n' });
  await check1(p, 'See the notice');
  await p.noticed('Deploy in another way');
  text = await p.notice();
  check('settings that change are named before', /change settings in \.javert\/config\.yaml: publish, publish_grace\./.test(text) && text.includes('publish decides which commands Publish runs and where it pushes'), text);
  await p.shot('newer-settings');
  await p.click('Get these changes');
  await p.tab.see('Got the changes: 1 file');
  await p.click('Close');

  // Text in the editor that is not saved.
  const { id } = (await api('GET', '/sites/made/pages?path=content/news/one.md')).body.items[0];
  await p.go(`pages/${id}`);
  await p.tab.until('the editor', 'document.querySelector(".body")');
  made.elsewhere('Rewrite the first post', { 'content/news/one.md': page('One', 'By Ann.') });
  // What a later visit would find.
  await api('POST', '/sites/made/check-remote');
  await p.tab.run('localStorage.clear()');
  await p.tab.run('location.reload()');
  await p.noticed('Rewrite the first post');
  check('it looks by itself when a site is opened', true);
  await p.tab.until('the editor', 'document.querySelector(".body")');
  await p.tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()');
  await p.tab.type('Mine, not saved. ');
  await p.click('Get these changes');
  await p.tab.see('Got the changes: 1 file');
  await p.tab.see('This page was changed');
  check('text that is not saved stays, and the editor says that the page changed', (await p.tab.run('document.querySelector(".body").value')).startsWith('Mine, not saved. ') && made.read('content/news/one.md').includes('By Ann.'));
  await p.shot('newer-editor');
  await p.tab.run('addEventListener("beforeunload", (e) => e.stopImmediatePropagation(), true)');
  await p.close();

  // Files in the way: one that is changed, and one that Git ignores.
  p = await open(made, 'about');
  made.elsewhere('Change the second post', { 'content/news/two.md': page('Two', 'By Ann.') });
  await check1(p, 'See the notice');
  await p.noticed('Change the second post');
  made.write('content/news/two.md', page('Two', 'By hand.'));
  await p.click('Get these changes');
  await p.noticed('cannot be pulled yet');
  check('the button’s answer goes along', (await p.tab.run('document.querySelector(".row span[aria-live]").innerText')).includes('cannot be pulled yet'));
  check('a file that was changed after the look is not overwritten', made.read('content/news/two.md').includes('By hand.') && !(await p.hasButton('Get these changes')));
  const two = (await api('GET', '/sites/made/pages?path=content/news/two.md')).body.items[0].id;
  await p.tab.until('the link to the page', `document.querySelector('.newer-changes a')?.getAttribute('href') === '#/sites/made/pages/${two}'`);
  check('the page that is in the way is linked', true);
  await p.shot('newer-blocked');
  gitIn(temp.dir, made.dir, 'checkout', '-q', '--', 'content/news/two.md');
  made.write('notes.log', 'My notes\n');
  made.elsewhere('Add a log', { 'notes.log': 'Theirs\n' });
  await p.click('Check for newer changes');
  await p.noticed('notes.log');
  check('nor is one that Git ignores', !(await p.hasButton('Get these changes')) && made.read('notes.log') === 'My notes\n');
  renameSync(join(made.dir, 'notes.log'), join(temp.dir, 'notes.log'));
  await p.click('Check for newer changes');
  await p.tab.see('See the notice');
  await p.click('Get these changes');
  await p.tab.see('Got the changes: 2 files');
  check('once they are out of the way, it works', made.head() === made.tip());
  await p.click('Close');

  // Publish finds out.
  made.elsewhere('Another post', { 'content/news/four.md': page('Four') });
  await api('POST', '/sites/made/pages', { section: 'news', fields: { title: 'Mine', draft: false }, body: 'x\n' });
  const before = made.tip();
  await p.click('Publish');
  await p.tab.until('the changes in the dialog', 'document.querySelector("dialog[open]")?.innerText.includes("Another post")');
  check('Publish shows what is newer, and publishes nothing', made.tip() === before && (await p.tab.run('document.querySelector("dialog").innerText')).includes('Nothing was published.'));
  await p.shot('newer-publish');
  await p.click('Get these changes');
  await p.tab.until('the offer to go on', 'document.querySelector("dialog[open]")?.innerText.includes("Nothing is published yet.")');
  await sleep(1500);
  check('after that it does not publish by itself', made.tip() === before && made.head() === before);
  await p.shot('newer-publish-again');
  await p.click('Publish again');
  await p.tab.until('the end', 'document.querySelector("dialog[open]")?.innerText.includes("Your host is building the site")');
  check('and does when it is told to', made.tip() === made.head() && made.tip() !== before && gitIn(temp.dir, made.remote, 'ls-tree', '-r', '--name-only', 'main').includes('four.md'));
  await p.tab.run('document.querySelector("dialog").close()');

  // The host is slow, and the user publishes meanwhile.
  const slowly = join(temp.dir, 'slowly');
  writeFileSync(slowly, `#!/bin/sh\n[ -e "${temp.dir}/fast" ] || sleep 30\nexec git-upload-pack "$@"\n`);
  chmodSync(slowly, 0o755);
  gitIn(temp.dir, made.dir, 'config', 'remote.origin.uploadpack', slowly);
  await p.click('Check for newer changes');
  await p.tab.see('Checking…');
  await sleep(500);
  // Only the look is slow. It would go on for much longer.
  writeFileSync(join(temp.dir, 'fast'), '');
  await p.click('Publish');
  await p.tab.until('an answer', 'document.querySelector("dialog[open]")?.innerText.includes("nothing to publish")', 15000);
  check('a look that is on its way does not keep anyone from publishing', true);
  await p.tab.run('document.querySelector("dialog").close()');
  gitIn(temp.dir, made.dir, 'config', '--unset', 'remote.origin.uploadpack');

  // Both sides have commits.
  made.elsewhere('Theirs', { 'content/news/five.md': page('Five') });
  made.write('content/news/six.md', page('Six'));
  commit(temp.dir, made.dir, 'Ours');
  const ours = made.head();
  await check1(p, 'have to be merged');
  await p.noticed('have to be merged');
  check('with commits on both sides it says so, and offers no pull', !(await p.hasButton('Get these changes')) && (await p.notice()).includes('Theirs') && made.head() === ours);
  await p.shot('newer-diverged');
  await p.click('Publish');
  await p.tab.until('the dialog to say it', 'document.querySelector("dialog[open]")?.innerText.includes("have to be merged")');
  check('nor does Publish', !(await p.tab.run('[...document.querySelectorAll("dialog button")].some((b) => b.innerText.startsWith("Get these"))')));
  await p.tab.run('document.querySelector("dialog").close()');

  // No connection.
  renameSync(made.remote, `${made.remote}.away`);
  await p.click('Check for newer changes');
  await p.tab.until('an answer', '/[a-z]/.test(document.querySelector(".row span[aria-live]")?.innerText ?? "")');
  text = await p.tab.run('document.querySelector(".row span[aria-live]").innerText');
  check('without a connection the button says so, and there is no notice', (await p.notice()) === '' && text !== '', text);
  await p.shot('newer-unknown');
  const times = asked.length;
  await p.tab.run('(() => { const key = "javert.remote.made"; const last = JSON.parse(localStorage.getItem(key)); last.at -= 60 * 60 * 1000; localStorage.setItem(key, JSON.stringify(last)); })()');
  await p.close();
  p = await open(made);
  await sleep(1500);
  check('after that it does not ask by itself, also not an hour later', asked.length === times, asked.slice(times));
  renameSync(`${made.remote}.away`, made.remote);
  await p.close();

  // A site that cannot be loaded.
  broken.elsewhere('Repair the settings', { '.javert/config.yaml': 'publish_grace: 2h\n' });
  p = await open(broken);
  await p.tab.see('Javert could not read this site.');
  await p.noticed('Repair the settings');
  await p.shot('newer-broken');
  await p.click('Get these changes');
  await until('the site to load', async () => (await state(broken)) === 'ready');
  await p.tab.see('One');
  check('newer commits can repair a site that cannot be loaded', true);
  await p.close();

  // One that was put aside.
  aside.elsewhere('Not now', { 'content/news/three.md': page('Three') });
  p = await open(aside);
  await p.tab.see('Search titles');
  await sleep(1500);
  check('an archived site is not asked about by itself', !asked.includes('aside') && (await p.notice()) === '');
  await check1(p, 'See the notice');
  check('but it is with the button', asked.includes('aside'));
  await p.close();
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 1500))}`);
  }
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
