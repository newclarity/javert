// Writes, saves, archives and deletes posts in a real Chrome, with the real
// service, on a site made for it that is in a throwaway Git repository.
//   node e2e/saving.mjs [folder for screenshots]
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFUlEQVR42mNk+M9Qz0AEYBxVSF+FABJADveWkH6oAAAAAElFTkSuQmCC', 'base64');
let browser;
/** Commits a site, as if everything in it was published then. */
function commit(dir, when) {
  const git = (...args) => execFileSync('git', args, { cwd: dir, env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_AUTHOR_DATE: when, GIT_COMMITTER_DATE: when,
    GIT_AUTHOR_NAME: 'Test', GIT_AUTHOR_EMAIL: 'test@example.com', GIT_COMMITTER_NAME: 'Test', GIT_COMMITTER_EMAIL: 'test@example.com' }, stdio: 'pipe' });
  if (!existsSync(join(dir, '.git'))) git('init', '-q');
  git('add', '-A');
  git('commit', '-qm', 'Publish');
}
try {
  const dir = makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'content/news/one/index.md': '---\nTitle: One # a remark\ndate: 2025-01-02\ncategories: [Even]\ntags: [All]\nweight: 3\n---\nFirst.\r\nSecond.\r\n',
    'content/news/two.md': '---\ntitle: Two\n---\nText.\n',
  });
  writeFileSync(join(dir, 'content/news/one/a.png'), PNG);
  commit(dir, '2025-01-02T00:00:00Z');
  makeSite(dir, { 'content/news/recent.md': '---\ntitle: Recent\n---\nJust published.\n' });
  commit(dir, new Date(Date.now() - 36e5).toISOString());
  j.run('site', 'add', dir, '--name', 'made');
  const others = copySites(join(temp.dir, 'sites'));
  for (const s of others) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path) => j.send(method, path, { token });
  const file = (name) => readFileSync(join(dir, name), 'utf8');
  const loaded = (site) => until(`${site} to load`, async () => (await api('GET', `/sites/${site}`)).body.state === 'ready', 30000);
  await loaded('made');
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const { code } = (await api('POST', '/pairing-codes')).body;
  const tab = await browser.open(`http://127.0.0.1:${j.port}/#code=${code}`);
  let answer = true;
  const asked = [];
  browser.onDialog(tab, ({ message }) => { asked.push(message); return answer; });
  await tab.see('Your sites');
  const idOf = async (title) => (await api('GET', `/sites/made/pages?q=${title}`)).body.items[0].id;
  const go = async (hash, text) => { await tab.run(`location.hash = ${JSON.stringify(hash)}`); await tab.see(text); };
  const click = (text, where = 'button, a') => tab.run(`(() => { const b = [...document.querySelectorAll(${JSON.stringify(where)})].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled);
    if (!b) throw new Error('nothing to click: ' + ${JSON.stringify(text)}); b.click(); })()`);
  const fill = async (selector, text) => { await tab.run(`(() => { const i = document.querySelector(${JSON.stringify(selector)}); i.focus(); i.select(); })()`); await tab.type(text); };
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };
  const save = async (over = 'Save') => {
    await tab.until('Save', '!document.querySelector(".editor-bar button.main").disabled');
    await click(over);
    await tab.until('it to be saved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Saved"');
  };
  const atStart = async (text) => { await tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()'); await tab.type(text); };
  const one = 'content/news/one/index.md';

  // A new post.
  await go('#/sites/made/pages', 'New post');
  await click('New post');
  await tab.see('It starts as a draft');
  await fill('[name=title]', 'Hello, Wörld');
  await shot('new-post');
  await click('Make it');
  await tab.until('the editor', 'document.querySelector(".body") && document.querySelector("[name=title]").value === "Hello, Wörld"');
  const path = await tab.run('document.querySelector("aside .path").innerText');
  check('a new post is a file, and a draft', /^content\/news\/.*\/index\.md$/.test(path) && /draft: true/.test(file(path)), path);
  await atStart('My first post.\n\nWith two paragraphs.\n');
  await fill('[aria-label="Add to Topics"]', 'Even');
  await tab.key('Enter');
  await fill('[name=description]', 'What it is about: "this"');
  await tab.run('document.querySelector("[name=draft]").click()');
  await save();
  const text = file(path);
  check('writing and saving it', text.includes('My first post.\n\nWith two paragraphs.\n') && /categories:/.test(text) && /Even/.test(text) && !/draft/.test(text) && /What it is about/.test(text), text);
  await shot('saved');
  await tab.run('location.reload()');
  await tab.until('the editor', 'document.querySelector(".body")?.value.startsWith("My first post.")');
  check('it is there after reloading', (await tab.run('document.querySelector("[name=description]").value')) === 'What it is about: "this"');
  await go('#/sites/made/pages', 'Hello, Wörld');
  check('it is in the list', true);

  // An old post.
  await go(`#/sites/made/pages/${await idOf('One')}`, 'Description');
  const before = file(one);
  await atStart('New ');
  await tab.key('s', 4);
  await tab.until('it to be saved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Saved"');
  check('⌘S changes only what was edited: line ends, order and remarks stay', file(one) === before.replace('First.', 'New First.'), file(one));
  await fill('[aria-label="Add to Tags"]', 'Fresh');
  await tab.key('Enter');
  await fill('[aria-label="Add to Tags"]', 'Not added');
  await tab.key('s', 4);
  await until('the tags', () => /Fresh/.test(file(one)) && /Not added/.test(file(one)));
  check('tags, also one that was typed but not added', true);
  check('it still counts as saved', await tab.until('Saved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Saved"'));
  await tab.run('document.querySelector("[name=archived]").click()');
  await save();
  check('archiving', /archived: true/.test(file(one)));
  await tab.run('document.querySelector("[name=archived]").click()');
  await save();
  check('making it current again', !/archived/.test(file(one)));
  check('an old published post cannot be deleted or made a draft', await tab.run('document.querySelector(".danger").disabled && document.querySelector("[name=draft]").disabled'));
  await tab.see('It was published too long ago');

  // Its files.
  await tab.until('the image', 'document.querySelector(".thumb")?.naturalWidth === 10');
  check('an image is shown', true);
  writeFileSync(join(temp.dir, 'new cone (1).png'), PNG);
  const upload = async (name) => {
    await tab.send('DOM.enable');
    const { root } = await tab.send('DOM.getDocument');
    const { nodeId } = await tab.send('DOM.querySelector', { nodeId: root.nodeId, selector: '.upload input' });
    await tab.send('DOM.setFileInputFiles', { nodeId, files: [join(temp.dir, name)] });
  };
  await upload('new cone (1).png');
  await tab.see('new cone (1).png');
  check('adding an image', readFileSync(join(dir, 'content/news/one/new cone (1).png')).equals(PNG));
  await click('Put in text', '.files li:last-child button');
  await click('Use as image', '.files li:last-child button');
  await save();
  check('using it in the text and as the page’s image', file(one).includes('![new cone (1)](new%20cone%20%281%29.png)') && /images:/.test(file(one)), file(one));
  await shot('files');
  await upload('new cone (1).png');
  await until('a question', () => asked.at(-1)?.startsWith('Replace'));
  check('replacing one asks first', true);
  await tab.until('it to be done', 'document.querySelector(".upload").innerText.includes("Add files")');
  await click('Delete', '.files li:last-child button');
  await until('the file to go', () => !existsSync(join(dir, 'content/news/one/new cone (1).png')));
  check('deleting one', asked.at(-1).startsWith('Delete new cone'));

  // The file changes behind the editor's back, and Javert reads it.
  await atStart('Mine ');
  writeFileSync(join(dir, one), file(one).replace('Second.', 'Theirs.'));
  await api('POST', '/sites/made/load');
  await click('Save');
  await tab.see('This page was changed since you opened it');
  check('a conflict keeps the text, and shows theirs', (await tab.run('document.querySelector(".body").value')).startsWith('Mine ') && (await tab.run('document.querySelector(".theirs").textContent')).includes('Theirs.'));
  check('and saves nothing', !file(one).includes('Mine'));
  await shot('conflict');
  await click('Save mine over it');
  await until('it to be saved', () => file(one).includes('Mine '));
  check('saving over it after all', true);
  // It changes without Javert having read it.
  await tab.until('Saved', 'document.querySelector(".editor-bar span[aria-live]").innerText === "Saved"');
  await atStart('Again ');
  writeFileSync(join(dir, one), `${file(one)}Outside.\n`);
  await click('Save');
  await tab.until('a reply', '/Saved|changed/.test(document.querySelector(".editor-bar span[aria-live]").innerText + document.querySelector(".notes").innerText)');
  check('a change that Javert has not read yet is not lost', file(one).includes('Outside.'), await tab.run('document.querySelector(".notes").innerText || document.querySelector(".editor-bar span[aria-live]").innerText'));
  check('nor is what was typed', (await tab.run('document.querySelector(".body").value')).startsWith('Again '));
  check('theirs is shown as it is now', (await tab.run('document.querySelector(".theirs")?.textContent'))?.includes('Outside.'));
  await click('Save mine over it');
  await until('it to be saved', () => file(one).includes('Again '));
  check('and mine can be saved over it', true);

  // Text over the limit.
  await tab.run('location.reload()');
  await tab.until('the editor', 'document.querySelector(".body")');
  await tab.run('(() => { const b = document.querySelector(".body"); b.value = "x".repeat(40e6); b.dispatchEvent(new Event("input", { bubbles: true })); })()');
  await tab.until('Save', '!document.querySelector(".editor-bar button.main").disabled');
  await click('Save');
  await tab.see('too large', 30000);
  check('a text that is too long is refused, and stays', (await tab.run('document.querySelector(".body").value.length')) === 40e6);
  await tab.run('location.reload()');

  // Deleting.
  await sleep(300);
  await go(`#/sites/made/pages/${await idOf('Recent')}`, 'can still be deleted until');
  check('a page that is a single file has no place for files', (await tab.run('document.querySelector("aside").innerText')).includes('single file'));
  answer = false;
  await click('Delete…');
  await sleep(200);
  check('saying no deletes nothing', existsSync(join(dir, 'content/news/recent.md')));
  answer = true;
  await click('Delete…');
  await tab.see('Search titles');
  check('a post that was just published can be deleted', !existsSync(join(dir, 'content/news/recent.md')));

  // Saving in copies of the test sites: one word more in the newest post, and nothing else.
  for (const s of others) {
    await loaded(s.name);
    const [page] = (await api('GET', `/sites/${s.name}/pages?kind=page&limit=1`)).body.items;
    if (!page) { console.log(`     ${s.name} has no posts to edit`); continue; }
    await go(`#/sites/${s.name}/pages/${page.id}`, 'Description');
    await tab.until('the editor', `document.querySelector("aside .path")?.innerText.replace(/\\s/g, "") === ${JSON.stringify(page.path.replaceAll(/\s/g, ''))}`);
    const old = readFileSync(join(s.dir, page.path), 'utf8');
    const start = await tab.run('document.querySelector(".body").value');
    await atStart('Javert ');
    await save();
    const now = readFileSync(join(s.dir, page.path), 'utf8');
    check(`${s.name}: saving a post changes one word`, now.length === old.length + 7 && now.replace('Javert ', '') === old && start !== '');
  }
  const problems = tab.problems.filter((p) => !/the server responded with a status of (409|412|413)/i.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type !== 'page' || !t.url.startsWith('http://127')) continue;
    console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body?.innerText').catch(String))?.slice(0, 1500))}`);
  }
  console.log(j.log().split('\n').slice(-6).join('\n'));
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
