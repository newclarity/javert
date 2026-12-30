// What the other tests leave out: a site with several languages, and edits
// that were made in a site's database with another program.
//   node e2e/edges.mjs
import { execFileSync } from 'node:child_process';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, tempFolder, until } from './lib.mjs';

const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const dir = makeSite(join(temp.dir, 'sites/two'), {
    'hugo.yaml': 'baseURL: https://two.test/\ntitle: Two\ndefaultContentLanguage: en\nlanguages:\n  en: {weight: 1, contentDir: content/en}\n  de: {weight: 2, contentDir: content/de}\n',
    'layouts/all.html': '{{ .Title }}{{ .Content }}',
    'content/en/news/one.md': '---\ntitle: English one\ntags: [Go, Rust]\n---\nText.\n',
    'content/de/news/eins.md': '---\ntitle: German one\ntags: [Go, Rost]\n---\nText.\n',
  });
  j.run('site', 'add', dir, '--name', 'two');
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = async (path) => (await j.send('GET', path, { token })).body;
  await until('the site to load', async () => { const s = await api('/sites/two'); return s.state === 'ready' && s.urls_error === ''; }, 30000);
  browser = await chrome(temp.dir);
  const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
  const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: '/sites/two/pages' })}`);
  await tab.see('German one');
  const go = async (hash, text) => { await tab.run(`location.hash = ${JSON.stringify(`#/sites/two/${hash}`)}`); await tab.see(text); };
  const click = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled); b?.click(); return !!b; })()`);
  const fill = async (selector, text) => { await tab.until(selector, `(() => { const i = document.querySelector(${JSON.stringify(selector)}); i?.focus(); i?.select(); return !!i; })()`); await tab.type(text); };
  const choose = (label, value) => tab.until(label, `(() => { const s = [...document.querySelectorAll('label')].find((l) => l.innerText.startsWith(${JSON.stringify(label)}))?.querySelector('select'); if (!s) return false; s.value = ${JSON.stringify(value)}; s.dispatchEvent(new Event('change', { bubbles: true })); return true; })()`);
  const read = (file) => readFileSync(join(dir, file), 'utf8');

  await choose('Language', 'de');
  await tab.until('the German list', 'document.querySelector("main").innerText.includes("1 page") && !document.querySelector(".list").innerText.includes("English one")');
  check('the list by language', true);
  await go('new', 'New post');
  await choose('Language', 'de');
  await fill('[name=title]', 'Neu');
  await click('Make it');
  await tab.until('the editor', 'document.querySelector(".body")');
  const path = await tab.run('document.querySelector("aside .path").innerText');
  check('a new post in the second language', path.startsWith('content/de/') && existsSync(join(dir, path)), path);
  const offered = await tab.until('the tags', '(() => { const o = [...document.querySelectorAll("#terms-tags option")].map((x) => x.value); return o.length > 0 && o.join(); })()');
  check('the editor offers the tags of the page’s own language', offered.includes('Rost') && !offered.includes('Rust'), offered);

  const boxes = (name) => `[...document.querySelectorAll('td.tick input')].filter((b) => b.getAttribute('aria-label') === 'Tick ${name}')`;
  await go('terms?taxonomy=tags', 'Rost');
  await tab.until('both', `${boxes('Go')}.length === 2`);
  await tab.run(`${boxes('Go')}.forEach((b) => b.click())`);
  await tab.see('Change one language at a time');
  check('terms of two languages cannot be changed together', true);
  await click('Untick all');
  const german = (await api('/sites/two/terms?q=Go&language=de')).items[0];
  await tab.run(`[...document.querySelectorAll('.list tbody tr')].find((r) => r.innerText.includes('Go') && r.innerText.includes('de')).querySelector('input').click()`);
  await click('Rename…');
  await fill('.action-form form input', 'Golang');
  await click('Show what would change');
  await tab.see('Nothing is changed yet');
  await click('Change ');
  await tab.see('Done.');
  check('renaming a tag changes its own language alone', read('content/de/news/eins.md').includes('Golang') && read('content/en/news/one.md').includes('[Go, Rust]'), String(german.id));

  // Edits with another program, straight in the database.
  const databases = readdirSync(join(temp.dir, 'state'), { recursive: true }).filter((f) => /\.db$/.test(f));
  check('there is one database', databases.length === 1, databases);
  const page = (await api('/sites/two/pages?q=English')).items[0];
  execFileSync('/usr/bin/sqlite3', [join(temp.dir, 'state', databases[0]), '.timeout 5000', `UPDATE pages SET archived = 1 WHERE id = ${page.id}`]);
  await go('terms?taxonomy=tags', 'Rost');
  await tab.run(`[...document.querySelectorAll('.list tbody tr')].find((r) => r.innerText.includes('Rost')).querySelector('input').click()`);
  await click('Rename…');
  await fill('.action-form form input', 'Other');
  await click('Show what would change');
  await tab.see('has edits that are not in its files yet');
  check('while there are such edits, other changes are refused, with the reason', true);
  await go('history', 'Show those edits');
  await click('Show those edits');
  await tab.see('Nothing is changed yet');
  await tab.see('English one');
  check('the edits are shown before they are saved', !read('content/en/news/one.md').includes('archived'));
  await click('Change ');
  await tab.see('Done.');
  check('and saved to the files', read('content/en/news/one.md').includes('archived: true'));
  await go('history', 'Show those edits');
  await click('Show those edits');
  await tab.see('There is nothing to change');
  check('without such edits it says so', true);
  const problems = tab.problems.filter((p) => !/status of 409/.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 1200))}`);
  }
  console.log(j.log().split('\n').slice(-4).join('\n'));
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
