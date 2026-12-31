// Edits all of the front matter in a real Chrome, with the real service and Hugo.
//   node e2e/fields.mjs [folder for screenshots]
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, tempFolder, until } from './lib.mjs';
import { commit, makeRepository } from './safe-copy.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const yaml = `---
title: One # a remark
date: 2025-01-02
rating: 5
Quoted: "7"
toc: false # not here
when: 2024-03-04
links: [a, 'b, c']
more:
  - x # why
  - y
deep: {a: 1, b: [2, 3]}
---
Text.
`;
  const dir = makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\npermalinks: {page: {news: /:slug/}}\n',
    'layouts/all.html': '{{ .Title }}{{ .Content }}',
    'content/news/_index.md': '---\ntitle: News\ncascade: {banner: from-above.png}\n---\n',
    'content/news/one.md': yaml,
    'content/news/toml.md': '+++\ntitle = "Toml"\nrating = 5\nwhen = 2024-03-04\nlinks = ["a", "b"]\n\n[deep]\n  a = 1\n+++\nText.\n',
    'content/news/json.md': '{"title": "Json", "rating": 5, "toc": true, "deep": {"a": 1}}\nText.\n',
  });
  makeRepository(temp.dir, dir, { when: '2025-01-02T00:00:00Z' });
  makeSite(dir, { 'content/news/recent.md': '---\ntitle: Recent\n---\nJust published.\n' });
  commit(temp.dir, dir, 'Recent', new Date(Date.now() - 36e5).toISOString());
  j.run('site', 'add', dir, '--name', 'made');
  const others = copySites(temp.dir);
  for (const s of others) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path) => j.send(method, path, { token });
  const loaded = (site) => until(`${site} to load`, async () => (await api('GET', `/sites/${site}`)).body.state === 'ready', 60000);
  await loaded('made');
  const pageOf = async (title) => (await api('GET', `/sites/made/pages?q=${title}&kind=page`)).body.items[0];
  const read = (name) => readFileSync(join(dir, `content/news/${name}.md`), 'utf8');
  const one = () => read('one');
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const { code } = (await api('POST', '/pairing-codes')).body;
  const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: '/sites/made/pages' })}`);
  const open = async (title) => {
    await tab.run(`location.hash = "#/sites/made/pages/${(await pageOf(title)).id}"`);
    await tab.until('the editor', `document.querySelector("[name=title]")?.value === ${JSON.stringify(title)}`);
  };
  const press = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].find((b) => b.innerText.trim() === ${JSON.stringify(text)} && !b.disabled); b?.click(); return !!b; })()`);
  const fill = async (name, text) => { await tab.run(`(() => { const i = document.querySelector('[name=${name}]'); i.focus(); i.select(); })()`); await tab.type(text); };
  const atStart = async (text) => { await tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()'); await tab.type(text); };
  const status = () => tab.run('document.querySelector(".editor-bar span[aria-live]").innerText');
  const says = (text) => tab.until(text, `document.querySelector(".editor-bar span[aria-live]").innerText.startsWith(${JSON.stringify(text)})`);
  const notes = () => tab.run('document.querySelector(".notes").innerText');
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };
  const typed = () => tab.run('document.querySelector(".body").value');

  /** The field with this name among the others. */
  const other = (key) => `[...document.querySelectorAll('.other')].find((o) => [${JSON.stringify(key)}, ${JSON.stringify(`${key}, one on each line`)}].includes(o.querySelector('span').innerText))`;
  const put = async (key, text) => { await tab.run(`(() => { const i = ${other(key)}.querySelector('input, textarea'); i.focus(); i.select(); })()`); await tab.type(text); };
  const save = async () => { await press('Save'); await says('Saved'); };
  const changed = (before, ...pairs) => pairs.reduce((text, [from, to]) => text.replace(from, to), before);

  await open('One');
  const side = await tab.run('document.querySelector("aside").innerText');
  check('slug, weight and expiry date have a field, and a line about each', ['Slug', 'Weight', 'Expiry date', 'The page’s name in its address', '1 comes first', 'leaves this page out'].every((t) => side.includes(t)), side);
  check('what a section gives its pages is not shown as the page’s own', !side.includes('banner'));
  check('a nested field is only shown', side.includes('This can only be edited in the file') && (await tab.run(`${other('deep')}.querySelector('input, textarea') === null`)));
  if (shots) { await tab.run('document.querySelector(".others").scrollIntoView()'); await shot('fields'); }
  await put('rating', '7');
  await put('Quoted', '8');
  await tab.run(`${other('toc')}.querySelector('input').click()`);
  await put('when', '2024-05-06');
  await put('more', 'x\nz');
  await save();
  const kinds = changed(yaml, ['rating: 5', 'rating: 7'], ['"7"', '"8"'], ['toc: false', 'toc: true'], ['2024-03-04', '2024-05-06'], ['- y', '- z']);
  check('each kind of value stays what it was, and nothing else changes', one() === kinds, one());

  await put('rating', 'many');
  await press('Save');
  await tab.see('“rating” must be a number');
  check('a number that is none is not saved', one() === kinds && (await status()) === 'Not saved');
  await put('rating', '7');
  await fill('weight', '1.5');
  await press('Save');
  await tab.see('The weight must be a whole number');
  await fill('weight', '20');
  await save();
  check('the weight is a number', /^weight: 20$/m.test(one()), one());

  // Adding and taking out.
  const add = async (name, kind) => {
    await tab.run(`(() => { const i = document.querySelector('.add-other input'); i.focus(); const s = document.querySelector('.add-other select'); s.value = ${JSON.stringify(kind)}; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
    await tab.type(name);
    await press('Add');
    await tab.until(name, `!!${other(name)}`);
  };
  check('nothing is an edit before it is added', (await status()) !== 'Not saved');
  await add('subtitle', 'text');
  await put('subtitle', '2025');
  await add('stars', 'number');
  await put('stars', '4');
  await add('featured', 'yes-no');
  await add('refs', 'list');
  await put('refs', 'p\nq');
  await tab.run(`${other('Quoted')}.querySelector('button').click()`);
  await save();
  check('fields can be added, each with its kind, and taken out', /^subtitle: "2025"$/m.test(one()) && /^stars: 4$/m.test(one()) && /^featured: true$/m.test(one()) && /^refs:\n\s*- p\n\s*- q$/m.test(one()) && !one().includes('Quoted') && one().includes('deep: {a: 1, b: [2, 3]}'), one());
  await tab.run(`(() => { const i = document.querySelector('.add-other input'); i.focus(); i.select(); })()`);
  await tab.type('Slug');
  await tab.see('There is a field for “Slug” already');
  check('a name that is in use cannot be added', await tab.run('[...document.querySelectorAll(".add-other button")].every((b) => b.disabled)'));
  await tab.run(`(() => { const i = document.querySelector('.add-other input'); i.value = ''; i.dispatchEvent(new Event('input', { bubbles: true })); })()`);

  // The address of an old live post.
  await fill('slug', 'other');
  await press('Save');
  await tab.see('Save and redirect the old URL');
  check('a new slug of an old live post is asked about', (await notes()).includes('/one/') && (await notes()).includes('/other/') && !one().includes('slug'), await notes());
  await press('Save and redirect the old URL');
  await tab.see('now redirects to');
  check('and is saved with a redirect, which the form then has', /^slug: other$/m.test(one()) && one().includes('/one/') && (await tab.run(`${other('aliases')}.querySelector('textarea').value`)) === '/one/');
  await fill('description', 'About it');
  await save();
  check('a later save keeps the redirect', one().includes('- /one/') && one().includes('About it'), one());
  await fill('expiryDate', '2020-01-01');
  await press('Save');
  await tab.see('The expiry date has passed');
  check('an expiry date in the past does not take an old live post down', !one().includes('expiryDate') && !/redirect the old/.test(await notes()), await notes());
  if (shots) await shot('expired');
  await fill('expiryDate', '2999-01-01');
  await save();
  check('one in the future is saved, as a date', /^expiryDate: 2999-01-01$/m.test(one()), one());

  // Someone else changes other fields: they stay, also in the next save.
  await put('stars', '5');
  writeFileSync(join(dir, 'content/news/one.md'), changed(one(), ['title: One', 'title: Theirs'], ['rating: 7', 'rating: 9'], ['Text.', 'Their text.']));
  await api('POST', '/sites/made/load');
  await press('Save');
  await tab.see('This page was changed since you opened it');
  await press('Save mine over it');
  await says('Saved');
  check('the form then has what someone else changed', (await tab.run('document.querySelector("[name=title]").value')) === 'Theirs' && (await typed()) === 'Their text.\n' && (await tab.run(`${other('rating')}.querySelector('input').value`)) === '9');
  await fill('description', 'Again');
  await save();
  check('and the next save does not take it back', ['title: Theirs', 'rating: 9', 'stars: 5', 'Their text.', 'Again'].every((t) => one().includes(t)), one());

  // A post that was just published.
  await open('Recent');
  await fill('slug', 'moved');
  await fill('expiryDate', '2020-01-01');
  await save();
  check('a post that was just published can move and expire', read('recent').includes('slug: moved') && read('recent').includes('expiryDate: 2020-01-01'), read('recent'));

  // The other languages of front matter.
  const toml = read('toml');
  await open('Toml');
  await put('rating', '6');
  await put('when', '2024-05-06');
  await fill('weight', '3');
  await save();
  check('TOML', changed(read('toml'), [/^weight = 3\n/m, '']) === changed(toml, ['rating = 5', 'rating = 6'], ['2024-03-04', '2024-05-06']), read('toml'));
  await open('Json');
  await put('rating', '6');
  await tab.run(`${other('toc')}.querySelector('input').click()`);
  await save();
  check('JSON', read('json') === '{"title": "Json", "rating": 6, "toc": false, "deep": {"a": 1}}\nText.\n', read('json'));

  // Copies of the test sites: the weight of one post, and nothing else.
  for (const s of others) {
    await loaded(s.name);
    const [page] = (await api('GET', `/sites/${s.name}/pages?kind=page&limit=1`)).body.items;
    if (!page) { console.log(`     ${s.name} has no posts to edit`); continue; }
    await tab.run(`location.hash = "#/sites/${s.name}/pages/${page.id}"`);
    await tab.until('the editor', `document.querySelector("aside .path")?.innerText.replace(/\\s/g, "") === ${JSON.stringify(page.path.replaceAll(/\s/g, ''))}`);
    const file = () => readFileSync(join(s.dir, page.path), 'utf8');
    const old = file();
    await fill('weight', '77');
    await save();
    check(`${s.name}: a weight is one line more`, file().replace(/^weight( =|:) 77\r?\n/m, '') === old.replace(/^weight( =|:) .*\r?\n/m, '') && file() !== old, page.path);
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
