// Makes backups and restores files from them in a real Chrome, with the real
// service. The sites are made for it, and push only to repositories in the same
// temporary folder.
//   node e2e/backup.mjs [folder for screenshots]
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';
import { gitIn, makeRepository } from './safe-copy.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const SWITCHES = { JAVERT_TEST_BACKUP_WAIT: '300ms', JAVERT_TEST_VISIBILITY: 'private' };
// The user's other computer: the same program with a state folder of its own. It is built first, as it is the same file.
const desktop = javert(temp.dir, { ...SWITCHES, JAVERT_STATE_DIR: join(temp.dir, 'state-desktop') });
const j = javert(temp.dir, SWITCHES);
let browser;
try {
  const page = (title, text, more = '') => `---\ntitle: ${title}\ndate: 2020-01-02\n${more}---\n${text}\n`;
  const make = (name) => {
    const dir = makeSite(join(temp.dir, 'sites', name), {
      'hugo.yaml': `baseURL: https://${name}.test/\ntitle: ${name}\n`, 'layouts/all.html': '{{ .Title }}{{ .Content }}', '.javert/config.yaml': 'publish_grace: 1m\n',
      'content/news/one.md': page('One', 'First line.\r\nSecond line.\r\nThird line.'), 'content/news/live.md': page('Live', 'Text.'), 'content/news/moving.md': page('Moving', 'Text.'),
      'data/list.yaml': '- a\n- b\n', 'static/photo.png': 'not really a picture',
    });
    return { name, dir, remote: makeRepository(temp.dir, dir), file: (path) => join(dir, path) };
  };
  const made = make('made');
  const other = make('other');
  const backups = (s) => gitIn(temp.dir, s.remote, 'for-each-ref', '--format=%(refname) %(objectname)', 'refs/javert');
  const branches = (s) => gitIn(temp.dir, s.remote, 'for-each-ref', '--format=%(refname) %(objectname)', 'refs/heads', 'refs/tags');
  /** All files of a site, byte for byte. */
  const allFiles = (s) => Object.fromEntries(readdirSync(s.dir, { recursive: true }).filter((f) => !/^(\.git|\.javert\/work)(\/|$)/.test(f) && statSync(join(s.dir, f)).isFile()).sort()
    .map((f) => [f, createHash('sha256').update(readFileSync(join(s.dir, f))).digest('hex')]));
  const before = branches(made);
  for (const s of [made, other]) j.run('site', 'add', s.dir, '--name', s.name);

  let token;
  const api = async (method, path, body, headers = {}) => {
    const reply = await fetch(`http://127.0.0.1:${j.port}/api/v1${path}`, { method, headers: { Origin: 'chrome-extension://abcdefghijklmnopabcdefghijklmnop', Authorization: `Bearer ${token}`, ...headers }, body: body && JSON.stringify(body) });
    return { status: reply.status, body: JSON.parse((await reply.text()) || 'null'), etag: reply.headers.get('ETag') };
  };
  const ready = async () => { for (const s of [made, other]) await until(`${s.name} to load`, async () => (await api('GET', `/sites/${s.name}`)).body.state === 'ready', 60000); };
  const backup = async (s = made) => (await api('GET', `/sites/${s.name}/backup`)).body;
  /** Changes files by hand and has Javert read them. */
  const byHand = async (s, files) => { for (const [path, text] of Object.entries(files)) text === null ? rmSync(s.file(path)) : makeSite(s.dir, { [path]: text }); await api('POST', `/sites/${s.name}/load`); };
  /** Makes a backup without the GUI. Returns its id. */
  const backUp = async (s = made) => {
    await until('no other backup to run', async () => !(await backup(s)).running);
    const reply = await api('POST', `/sites/${s.name}/backups`);
    if (![200, 202].includes(reply.status)) throw new Error(JSON.stringify(reply));
    await until('the backup to be pushed', async () => { const now = await backup(s); return !now.running && !now.waiting; });
    return (await api('GET', `/sites/${s.name}/backups`)).body.items[0].id;
  };
  const idOf = async (path, s = made) => (await api('GET', `/sites/${s.name}/pages?path=${path}`)).body.items[0].id;
  const edit = async (path, body, s = made) => {
    const id = await idOf(path, s);
    const { version } = (await api('GET', `/sites/${s.name}/pages/${id}`)).body;
    const reply = await api('PATCH', `/sites/${s.name}/pages/${id}`, { body }, { 'If-Match': `"${version}"` });
    if (reply.status !== 200) throw new Error(JSON.stringify(reply));
  };
  await j.start();
  token = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body.token;
  await ready();
  browser = await chrome(temp.dir);
  console.log(await browser.version());

  const problems = [];
  /** Keeps back what a page loads about backups, until the returned function is called. */
  let held = null;
  const hold = () => {
    let free;
    held = new Promise((done) => { free = () => { held = null; done(); }; });
    return free;
  };
  const open = async (s, to, see) => {
    const { code } = (await api('POST', '/pairing-codes')).body;
    const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: `/sites/${s.name}/${to}` })}`);
    browser.onDialog(tab, () => true);
    await tab.see(see);
    await tab.intercept(`http://127.0.0.1:${j.port}/api/v1/sites/*/backup*`, async ({ method }) => { if (method === 'GET') await held; });
    return {
      tab,
      said: () => tab.run('document.querySelector("main").innerText'),
      all: () => tab.run('document.body.innerText'),
      click: (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].findLast((b) => b.checkVisibility() && b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled); b?.click(); return !!b; })()`),
      isOn: (text) => tab.run(`[...document.querySelectorAll('button')].some((b) => b.innerText.trim() === ${JSON.stringify(text)} && !b.disabled)`),
      tick: (path) => tab.until(`${path} to tick`, `(() => { const i = document.querySelector('[aria-label="Restore ${path}"]'); i?.click(); return !!i; })()`),
      compare: (path) => tab.run(`[...document.querySelectorAll('.backup-files tr')].find((r) => r.innerText.includes(${JSON.stringify(path)})).querySelector('button').click()`),
      /** Shows a page anew, as after a visit elsewhere. */
      go: async (where, text) => { await tab.run(`location.hash = '#/sites/${s.name}/types'`); await tab.until('another page', 'document.querySelector(".list.narrow")'); await tab.run(`location.hash = '#/sites/${s.name}/${where}'`); await tab.see(text); },
      shot: async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); },
      close: async () => {
        problems.push(...tab.problems.filter((p) => !/the server responded with a status of 4(09|12)/i.test(p)));
        await tab.close();
      },
    };
  };

  // By itself, after a saved edit.
  let p = await open(made, 'about', 'Not backed up yet');
  check('before the first look at the repository, there is no warning', (await backup()).visibility === null && !(await p.tab.run('!!document.querySelector(".warnings")')));
  await edit('content/news/one.md', 'First line.\nSecond line, as it was.\nThird line.\n');
  await until('a backup by itself', () => backups(made) !== '');
  const ref = backups(made).split(' ')[0];
  const has = (path, r = ref) => { try { return gitIn(temp.dir, made.remote, 'show', `${r}:${path}`); } catch { return null; } };
  const everywhere = () => gitIn(temp.dir, made.remote, 'grep', '-l', '-F', 'as it was', ref);
  check('a saved edit is backed up by itself, outside all branches', /^refs\/javert\/backup\//.test(ref) && everywhere() !== '' && branches(made) === before, backups(made));
  await p.go('about', 'Last backup: ');
  const success = (await backup()).last_success;
  check('the time is shown, in the user’s own time', (await p.said()).includes(await p.tab.run(`new Date(${JSON.stringify(success)}).toLocaleString()`)));
  await p.click('Back up now');
  await p.tab.see('Nothing new to back up.');
  check('with nothing new it says so', true);
  await byHand(made, { 'content/news/draft.md': page('Draft', 'Mine.', 'draft: true\n') });
  await p.click('Back up now');
  await until('the draft to be there', async () => (await api('GET', '/sites/made/backups')).body.items[0].files_total === 2);
  check('the button makes one', true);

  // What goes wrong.
  writeFileSync(made.file('static/film.mov'), Buffer.alloc(51 * 1024 * 1024));
  renameSync(made.remote, `${made.remote}.away`);
  await byHand(made, { 'content/news/draft.md': page('Draft', 'Mine, and more.', 'draft: true\n') });
  await p.click('Back up now');
  await until('it to fail', async () => (await backup()).last_attempt?.state === 'failed');
  await p.go('about', 'The backup failed');
  let text = await p.said();
  check('a failure says why, and when the last good one was', text.includes((await backup()).last_attempt.message) && text.includes('Last backup: '), (await backup()).last_attempt.message);
  check('files that are left out are named', text.includes('1 file left out') && (await backup()).left_out[0].path === 'static/film.mov');
  await p.shot('backup-site');
  await p.go('backups', 'on this computer only');
  check('one that was not pushed says so', true);
  rmSync(made.file('static/film.mov'));
  renameSync(`${made.remote}.away`, made.remote);
  await until('it to go out by itself', async () => { const now = await backup(); return !now.waiting && now.last_attempt.state === 'done'; });
  check('once the remote is back, it goes out by itself', true);

  // Off.
  await p.go('about', 'Turn off');
  let free = hold();
  const { etag } = await api('GET', '/sites/made/backup');
  await api('PUT', '/sites/made/backup', { dismissed: true }, { 'If-Match': etag });
  await p.click('Turn off');
  await p.tab.see('The backup settings were changed since you opened them');
  check('settings that were changed meanwhile are not overwritten', (await backup()).state === 'on');
  await sleep(500);
  check('the button is off until the page has the new settings', !(await p.isOn('Turn off')));
  free();
  await p.click('Turn off');
  await p.tab.see('Automatic backups are off.');
  const still = backups(made);
  await edit('content/news/draft.md', 'Mine, and much more.\n');
  await sleep(2500);
  check('when they are off, none is made by itself', backups(made) === still);
  await p.click('Back up now');
  await until('one to be made', () => backups(made) !== still);
  check('but the button still makes one', (await backup()).state === 'off');

  // One backup, and then every kind of change.
  await byHand(made, { 'data/list.yaml': null, 'static/photo.png': 'another picture', ...Object.fromEntries(Array.from({ length: 125 }, (_, i) => [`data/more-${i}.yaml`, `n: ${i}\n`])) });
  const first = await backUp();
  await byHand(made, {
    'content/news/one.md': page('One', 'First line.\r\nSecond line.\r\nThird line.'), 'content/news/draft.md': null, 'data/list.yaml': '- c\n', 'static/photo.png': 'a third picture',
    ...Object.fromEntries(Array.from({ length: 125 }, (_, i) => [`data/more-${i}.yaml`, `n: ${i + 1}\n`])),
  });
  await p.go('backups', 'This computer');
  await p.shot('backup-list');
  await p.go(`backups/${first}`, 'What restoring does');
  text = await p.said();
  const row = (path) => p.tab.run(`[...document.querySelectorAll('.backup-files tr')].find((r) => r.innerText.includes(${JSON.stringify(path)}))?.innerText`);
  check('each file has what restoring does', /Would be changed/.test(await row('news/one.md')) && /Would be created/.test(await row('news/draft.md')) && /Would be deleted/.test(await row('data/list.yaml')) && !/snapshot/i.test(text), [await row('news/one.md'), await row('news/draft.md'), await row('data/list.yaml')]);
  check('nothing is ticked, and nothing can be restored yet', await p.tab.run('[...document.querySelectorAll("main input")].every((i) => !i.checked)') && !(await p.isOn('Restore')));
  await p.compare('content/news/one.md');
  await p.tab.until('the comparison', 'document.querySelector(".diff del")');
  text = await p.tab.run('document.querySelector(".diff").innerText');
  check('a comparison shows what is now and what was', /− Second line\.\s*\n\+ Second line, as it was\./.test(text), text);
  await p.go(`backups/${first}`, 'What restoring does');
  await p.click('Next');
  await p.tab.see('static/photo.png');
  await p.compare('static/photo.png');
  await p.tab.see('This can’t be shown as text. Now: image/png, 15 bytes. In the backup: image/png, 15 bytes.');
  check('an image has its type and size in place of text', true);
  await p.click('← Previous');
  await p.tab.see('news/one.md');

  // Another tab has text that is not saved.
  const editor = await open(made, `pages/${await idOf('content/news/one.md')}`, 'History');
  await editor.tab.until('the editor', 'document.querySelector(".body")');
  await editor.tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()');
  await editor.tab.type('Not saved. ');
  const files = allFiles(made);
  for (const path of ['content/news/one.md', 'content/news/draft.md', 'data/list.yaml']) await p.tick(path);
  await p.tab.see('Restore 3 files');
  await p.compare('content/news/one.md');
  await p.tab.until('the comparison', 'document.querySelector(".diff del")');
  await p.shot('backup-compare');
  free = hold();
  await p.click('Restore 3 files');
  await p.tab.see('3 files restored.');
  await sleep(500);
  check('nothing can be ticked until the page has the files as they are now', await p.tab.run('[...document.querySelectorAll(".backup-files input")].every((i) => i.disabled)'));
  free();
  await p.shot('backup-restored');
  check('a changed, a deleted and a new file are as they were', readFileSync(made.file('content/news/one.md'), 'utf8').includes('as it was') && readFileSync(made.file('content/news/draft.md'), 'utf8').includes('much more') && !existsSync(made.file('data/list.yaml')));
  const now = allFiles(made);
  const differing = [...new Set([...Object.keys(files), ...Object.keys(now)])].filter((f) => files[f] !== now[f]).sort();
  check('no file changed that was not ticked', differing.join() === 'content/news/draft.md,content/news/one.md,data/list.yaml', differing);
  await editor.tab.see('This page was changed');
  check('text that is not saved stays in the editor', (await editor.tab.run('document.querySelector(".body").value')).startsWith('Not saved. '));
  await editor.tab.run('addEventListener("beforeunload", (e) => e.stopImmediatePropagation(), true)');
  await editor.close();
  await p.click('Undo…');
  await p.tab.see('Nothing is changed yet.');
  await p.click('Change 3 files');
  await p.tab.see('Done. 3 files changed.');
  check('after Undo, every file is exactly as before', JSON.stringify(allFiles(made)) === JSON.stringify(files));

  // A file is changed after the user compared it.
  await p.go(`backups/${first}`, 'What restoring does');
  await p.tick('content/news/one.md');
  await p.tick('content/news/draft.md');
  await p.tab.see('Restore 2 files');
  writeFileSync(made.file('content/news/one.md'), page('One', 'Changed just now.'));
  await p.click('Restore 2 files');
  await p.tab.see('Some of these files were changed since you looked.');
  await p.tab.see('Restore 1 file');
  check('a file that was changed since is not restored, and has to be ticked again', readFileSync(made.file('content/news/one.md'), 'utf8').includes('Changed just now.') && !existsSync(made.file('content/news/draft.md')) && await p.tab.run('!document.querySelector(\'[aria-label="Restore content/news/one.md"]\').checked'));
  await p.shot('backup-stale');

  // Ticks on two parts of the list.
  await p.go(`backups/${first}`, 'What restoring does');
  await p.tab.run('document.querySelector("[aria-label=\\"Tick all in this list\\"]").click()');
  await p.tab.see('Restore 100 files');
  await p.click('Next');
  await p.tab.see('static/photo.png');
  check('files on another part of the list stay ticked, and only those', (await p.isOn('Restore 100 files')) && await p.tab.run('[...document.querySelectorAll("main input")].every((i) => !i.checked)'));

  // Pages that are online.
  const [liveText, movingText] = ['live', 'moving'].map((n) => readFileSync(made.file(`content/news/${n}.md`), 'utf8'));
  await byHand(made, { 'content/news/live.md': page('Live', 'Text.', 'draft: true\n'), 'content/news/moving.md': page('Moving', 'Text.', 'slug: moved\n') });
  const risky = await backUp();
  await byHand(made, { 'content/news/live.md': liveText, 'content/news/moving.md': movingText });
  await until('the addresses', async () => !(await api('GET', '/sites/made')).body.urls_error, 60000);
  await p.go(`backups/${risky}`, 'What restoring does');
  await p.tick('content/news/live.md');
  await p.click('Restore 1 file');
  await p.tab.see('Nothing was restored', 3000).catch(() => {});
  await p.tab.until('the refusal', 'document.querySelector("main .problem")');
  text = await p.tab.run('document.querySelector("main .problem").innerText');
  check('a restore that would take a live post down is refused', /published too long ago|take a page offline/.test(text) && readFileSync(made.file('content/news/live.md'), 'utf8') === liveText, text);
  await p.shot('backup-live');
  await p.tick('content/news/live.md');
  await p.tick('content/news/moving.md');
  await p.click('Restore 1 file');
  await p.tab.see('Restoring this would change an address that is online, so nothing was restored.');
  check('one that would move its address asks first', readFileSync(made.file('content/news/moving.md'), 'utf8') === movingText);
  await p.click('Restore and redirect the old URL');
  await p.tab.see('1 file restored.');
  await p.tab.see('now redirects to');
  check('and then the old address redirects', /slug: moved/.test(readFileSync(made.file('content/news/moving.md'), 'utf8')) && (await p.said()).includes('/news/moving/'));

  // The user's other computer.
  const clone = join(temp.dir, 'sites/made-desktop');
  gitIn(temp.dir, temp.dir, 'clone', '-q', '--template=', made.remote, clone);
  desktop.run('site', 'add', clone, '--name', 'made');
  makeSite(clone, { 'content/news/desktop.md': page('From the desktop', 'Written there.', 'draft: true\n') });
  desktop.run('backup', 'now', '--site', 'made');
  check('each computer has a place of its own in the repository', backups(made).split('\n').length === 2, backups(made));
  await p.go('backups', 'Look for other computers’ backups');
  check('before the look, only those of this computer are listed', !(await p.tab.run('[...document.querySelectorAll("main tbody tr")].some((r) => !r.innerText.includes("This computer"))')));
  await p.click('Look for other computers’ backups');
  await p.tab.see('1 new backup found');
  await p.tab.until('the other one', '[...document.querySelectorAll("main tbody tr")].some((r) => !r.innerText.includes("This computer"))');
  await p.shot('backup-others');
  await p.tab.run('[...document.querySelectorAll("main tbody tr")].find((r) => !r.innerText.includes("This computer")).querySelector("a").click()');
  await p.tick('content/news/desktop.md');
  await p.click('Restore 1 file');
  await p.tab.see('1 file restored.');
  check('a post from the other computer can be restored here', readFileSync(made.file('content/news/desktop.md'), 'utf8').includes('Written there.'));
  await p.close();

  // The repository is public now.
  await j.stop();
  await j.start({ JAVERT_TEST_VISIBILITY: 'public' });
  await ready();
  const open1 = (await api('GET', '/sites/made/backup'));
  await api('PUT', '/sites/made/backup', { enabled: true, dismissed: false }, { 'If-Match': open1.etag });
  const kept = backups(made);
  await edit('content/news/one.md', 'For nobody yet.\n');
  await until('Javert to look', async () => (await backup()).state === 'ask');
  await sleep(1500);
  check('once the repository is public, nothing more goes there', backups(made) === kept);
  const reminder = 'Your unpublished posts are not backed up.';
  p = await open(made, 'pages', reminder);
  check('a line on the site’s other pages leads to the question', await p.tab.run('document.querySelector(".newer a").getAttribute("href") === "#/sites/made/about"'));
  await p.shot('backup-reminder');
  await p.go('about', 'is public. Anyone could read your unpublished posts in a backup there.');
  check('the Site page has the question alone, with nothing ticked and no way on without', !(await p.all()).includes(reminder) && (await p.said()).includes('Backups are off.') && !(await p.isOn('Turn on backups')) && await p.tab.run('!document.querySelector(".warnings input").checked'));
  await p.shot('backup-public');
  await p.go('pages', reminder);
  await p.click('Don’t show again');
  await p.tab.until('the line to go', `!document.body.innerText.includes(${JSON.stringify(reminder)})`);
  await p.close();
  await j.stop();
  await j.start();
  await ready();
  p = await open(made, 'pages', 'Search titles');
  await sleep(1500);
  check('dismissed, it stays away, also after Javert was restarted, and backups are still not on', !(await p.all()).includes(reminder) && (await backup()).state === 'ask' && backups(made) === kept);

  // Publish has a question of its own.
  const dialog = (say) => p.tab.until(`"${say}" in the dialog`, `document.querySelector('dialog[open]')?.innerText.includes(${JSON.stringify(say)})`);
  await p.click('Publish');
  await dialog('public');
  const asks = await p.tab.run('document.querySelector("dialog .warnings").innerText');
  check('Publish asks about a public source repository, in the service’s words', /private/.test(asks) && branches(made) === before, asks);
  await p.shot('backup-publish');
  // It can have another question after that one.
  await until('the site to be published', async () => {
    await p.tab.run('[...document.querySelectorAll("dialog button")].find((b) => b.innerText === "Publish anyway" && !b.disabled)?.click()');
    return (await p.tab.run('document.querySelector("dialog").innerText')).includes('Your host is building the site');
  }, 60000);
  await dialog('Your host is building the site');
  await byHand(made, { 'content/news/secret.md': page('Secret', 'For nobody yet.', 'draft: true\n') });
  await edit('content/news/secret.md', 'For nobody yet, really.\n');
  await sleep(2500);
  check('a yes to publishing is none to backups', branches(made) !== before && (await backup()).state === 'ask' && backups(made) === kept, (await backup()).state);
  await p.tab.run('document.querySelector("dialog").close()');
  await p.go('about', 'Back up there all the same');
  await p.tab.run('document.querySelector(".warnings input").click()');
  await p.click('Turn on backups');
  await until('a backup', () => backups(made) !== kept);
  check('after a yes to those, they go on', (await backup()).state === 'on');
  await p.close();

  // Nobody can tell, and automatic ones are off.
  await j.stop();
  await j.start({ JAVERT_TEST_VISIBILITY: 'unknown' });
  await ready();
  const off = await api('GET', '/sites/other/backup');
  await api('PUT', '/sites/other/backup', { enabled: false }, { 'If-Match': off.etag });
  await byHand(other, { 'content/news/new.md': page('New', 'x', 'draft: true\n') });
  p = await open(other, 'about', 'Automatic backups are off.');
  await p.click('Back up now');
  await p.tab.see('can’t tell whether the repository');
  check('with the button it asks too, if Javert cannot tell who can read it', backups(other) === '');
  await p.tab.run('document.querySelector(".warnings input").click()');
  await p.click('Back up now');
  await until('the backup', () => backups(other) !== '');
  check('and the yes is for that, and turns no automatic ones on', (await backup(other)).state === 'off');
  await p.close();
  check('nothing went wrong in the pages', problems.length === 0, problems);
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
