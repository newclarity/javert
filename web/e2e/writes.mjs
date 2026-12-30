// Uses plans and publishing in a real Chrome. The service does not
// have those requests yet. The mock in mock.mjs answers them, so this tests the
// GUI, and not Javert. saving.mjs and preview.mjs have what is real.
//   node e2e/writes.mjs [folder for screenshots]
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, tempFolder } from './lib.mjs';
import { mockService } from './mock.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
let mock;
try {
  j.run('site', 'add', makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'content/news/one/index.md': '---\nTitle: One\ndate: 2025-01-02\ncategories: [Even]\ntags: [All]\nweight: 3\n---\nFirst.\r\nSecond.\r\n',
    'content/news/two.md': '---\ntitle: Two\ncategories: [Even, Odd]\ntags: [All]\n---\nText.\n',
    'content/news/long.md': `---\ntitle: Long\n---\nText.\n`,
  }), '--name', 'made');
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const real = (method, path) => j.send(method, path, { token });
  mock = mockService();
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const tab = await browser.open('about:blank');
  await tab.intercept('*/api/v1/*', mock.answer);
  const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
  await tab.send('Page.navigate', { url: `http://127.0.0.1:${j.port}/#code=${code}` });
  await tab.see('Search titles', 20000);
  const idOf = async (title) => (await real('GET', `/sites/made/pages?q=${title}`)).body.items[0].id;
  const one = await idOf('One');
  const go = async (hash, text) => { await tab.run(`location.hash = ${JSON.stringify(hash)}`); await tab.see(text); };
  const click = (text, where = 'button, a') => tab.run(`(() => { const b = [...document.querySelectorAll(${JSON.stringify(where)})].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled);
    if (!b) throw new Error('nothing to click: ' + ${JSON.stringify(text)}); b.click(); })()`);
  const fill = async (selector, text) => { await tab.run(`(() => { const i = document.querySelector(${JSON.stringify(selector)}); i.focus(); i.select(); })()`); await tab.type(text); };
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };

  // Topics.
  const tick = (name) => tab.run(`document.querySelector('[aria-label="Tick ${name}"]').click()`);
  await go('#/sites/made/terms', 'Even');
  await tick('Even');
  await click('Rename…');
  await fill('.action-form form input', 'Level');
  await click('Show what would change');
  await tab.see('Nothing is changed yet');
  check('renaming asks for a plan', JSON.stringify(mock.last('POST', '/plans').body).startsWith('{"kind":"rename_term","term":') && !mock.asked.some((a) => a.path === '/changes'), mock.last('POST', '/plans').body);
  await tab.see('Two');
  const text = await tab.run('document.querySelector("main").innerText');
  check('the plan shows files, keys, texts, redirects and warnings', ['120 files', 'categories', 'Level', 'text changes', '/categories/even/', 'A link stays as it is', 'New'].every((t) => text.includes(t)));
  await shot('plan');
  await click('Next');
  await tab.see('content/news/p119.md');
  check('all of its files can be seen', true);
  mock.failNext = { method: 'POST', end: '/changes', status: 409, code: 'plan_stale' };
  await click('Change 120 files');
  await tab.see('The site changed since this list was made');
  await click('Change 120 files');
  await tab.see('Done.');
  check('it is carried out only then', mock.changes[0].message === 'Mock plan: rename_term');
  await go('#/sites/made/history', 'Mock plan: rename_term');
  await shot('history');
  await click('Undo…');
  await tab.see('Mock plan: undo');
  check('undoing shows its plan too', mock.last('POST', '/plans').body.change === mock.changes[0].id);
  await go('#/sites/made/terms', 'Odd');
  await tick('Even'); await tick('Odd');
  await click('Merge…');
  await click('Show what would change');
  await tab.see('Mock plan: merge_terms');
  check('merging', JSON.stringify(Object.keys(mock.last('POST', '/plans').body)) === '["kind","terms","into"]' && mock.last('POST', '/plans').body.terms.length === 1);
  await go('#/sites/made/terms', 'Odd');
  await tick('Even');
  await click('Split…');
  await fill('.action-form form textarea', 'Foo\nBar');
  await tab.see('Which pages get which');
  await tab.until('its pages', 'document.querySelector(\'[aria-label="Bar for One"]\')');
  await tab.run('document.querySelector(\'[aria-label="Bar for One"]\').click()');
  await shot('split');
  await click('Show what would change');
  await tab.see('Mock plan: split_term');
  check('splitting', JSON.stringify(mock.last('POST', '/plans').body.pages) === JSON.stringify([{ page: one, into: ['Foo'] }]) && mock.last('POST', '/plans').body.redirect_to === 'Foo', mock.last('POST', '/plans').body);
  await go('#/sites/made/terms', 'Odd');
  await tick('Odd');
  await click('Remove…');
  await tab.run('document.querySelector(".action-form > .check input").click()');
  await click('Show what would change');
  await tab.see('Mock plan: remove_term');
  check('removing, without redirects', mock.last('POST', '/plans').body.redirects === false);
  await go('#/sites/made/terms', 'Odd');
  await tick('Odd');
  await click('Move out of Topics…');
  await fill('.action-form form input', 'missing');
  await click('Show what would change');
  await tab.see('The site has no taxonomy called “missing” yet');
  check('moving to a taxonomy that is not in the config says what to add', true);

  // Many posts, and types.
  await go('#/sites/made/pages', 'New post');
  await tab.run('document.querySelector(\'[aria-label="Tick Two"]\').click()');
  await click('Change several…');
  await tab.run(`(() => { const s = document.querySelector('.action-form select'); s.value = 'true'; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
  await fill('[aria-label="Add to Add tags"]', 'Bulk');
  await tab.key('Enter');
  await shot('bulk');
  await click('Show what would change');
  await tab.see('Mock plan: edit_pages');
  const bulk = mock.last('POST', '/plans').body;
  check('changing the posts that are ticked', bulk.pages.ids.length === 1 && bulk.archived === true && bulk.add_terms.tags[0] === 'Bulk', bulk);
  await go('#/sites/made/pages?q=o', 'New post');
  await click('Change several…');
  await tab.run('document.querySelectorAll("[name=which]")[1].click()');
  await tab.run(`(() => { const s = document.querySelector('.action-form select'); s.value = 'true'; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
  await click('Show what would change');
  await tab.see('Mock plan: edit_pages');
  check('changing all that the filters find', JSON.stringify(mock.last('POST', '/plans').body.pages) === '{"filter":{"q":"o","kind":"page","archived":false}}', mock.last('POST', '/plans').body);
  await go('#/sites/made/types', 'news');
  await click('Change…');
  await fill('main form input', 'story');
  await click('Show what would change');
  await tab.see('Mock plan: edit_pages');
  check('renaming a type', JSON.stringify(mock.last('POST', '/plans').body) === '{"kind":"edit_pages","pages":{"filter":{"kind":"page","type":"news"}},"set":{"type":"story"}}', mock.last('POST', '/plans').body);

  // Publishing.
  mock.commits = [{ id: 'abcdef0123456789', author: 'Ann', message: 'Fix the footer' }];
  mock.vanishing = [{ path: 'content/old.md', url: '/old/', title: 'Old', reason: 'deleted', published: 'yes' }];
  await click('Publish');
  await tab.see('These pages would disappear');
  const first = mock.vanishing;
  mock.vanishing = [...first, { path: 'content/b.md', url: null, title: null, reason: 'draft', published: 'unknown' }];
  await click('Publish, and take it away');
  await tab.see('The list changed');
  check('live pages that would disappear are listed again if the list changed', (await tab.run('document.querySelector("dialog").innerText')).includes('it may be live'));
  await shot('publish-confirm');
  await click('Publish, and take 2 pages away');
  await tab.see('These changes were not made with Javert');
  check('a second question comes after the first', (await tab.run('document.querySelector("dialog").innerText')).includes('Fix the footer'));
  await click('Publish them too');
  await tab.see('Your host may still be building');
  check('publishing shows its output, after a yes to exactly that list', (await tab.run('document.querySelector(".output").innerText')).includes('Uploading') && mock.last('POST', '/publications').body.confirm_removed.join() === 'content/old.md,content/b.md' && mock.last('POST', '/publications').body.confirm_commits.length === 1);
  await shot('published');
  await click('Close');
  mock.failNext = { method: 'POST', end: '/publications', status: 409, code: 'remote_is_newer' };
  await click('Publish');
  await tab.see('Mock: remote_is_newer');
  check('what cannot be confirmed has no button for it', (await tab.run('document.querySelectorAll("dialog button").length')) === 1);
  const problems = tab.problems.filter((p) => !/the server responded with a status of/i.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type !== 'page' || !t.url.startsWith('http://127')) continue;
    console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body?.innerText').catch(String))?.slice(0, 1500))}`);
  }
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
