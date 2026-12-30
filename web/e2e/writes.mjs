// Uses the preview, plans and publishing in a real Chrome. The service does not
// have those requests yet. The mock in mock.mjs answers them, so this tests the
// GUI, and not Javert. saving.mjs has what is real.
//   node e2e/writes.mjs [folder for screenshots]
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, sleep, tempFolder } from './lib.mjs';
import { mockService } from './mock.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
let mock;
try {
  const long = 'A long line of a long post, with [a link](https://example.com/) in it.\n\n'.repeat(6500);
  j.run('site', 'add', makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'content/news/one/index.md': '---\nTitle: One\ndate: 2025-01-02\ncategories: [Even]\ntags: [All]\nweight: 3\n---\nFirst.\r\nSecond.\r\n',
    'content/news/two.md': '---\ntitle: Two\ncategories: [Even, Odd]\ntags: [All]\n---\nText.\n',
    'content/news/long.md': `---\ntitle: Long\n---\n${long}`,
  }), '--name', 'made');
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const real = (method, path) => j.send(method, path, { token });
  mock = await mockService();
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const tab = await browser.open('about:blank');
  await tab.intercept('*/api/v1/*', mock.answer);
  let answer = true;
  const asked = [];
  browser.onDialog(tab, ({ message }) => { asked.push(message); return answer; });
  const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
  await tab.send('Page.navigate', { url: `http://127.0.0.1:${j.port}/#code=${code}` });
  await tab.see('Search titles', 20000);
  const idOf = async (title) => (await real('GET', `/sites/made/pages?q=${title}`)).body.items[0].id;
  const [one, longID] = [await idOf('One'), await idOf('Long')];
  const go = async (hash, text) => { await tab.run(`location.hash = ${JSON.stringify(hash)}`); await tab.see(text); };
  const click = (text, where = 'button, a') => tab.run(`(() => { const b = [...document.querySelectorAll(${JSON.stringify(where)})].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled);
    if (!b) throw new Error('nothing to click: ' + ${JSON.stringify(text)}); b.click(); })()`);
  const fill = async (selector, text) => { await tab.run(`(() => { const i = document.querySelector(${JSON.stringify(selector)}); i.focus(); i.select(); })()`); await tab.type(text); };
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };

  // The preview.
  await go(`#/sites/made/pages/${one}`, 'Description');
  await fill('[name=title]', 'One again');
  await tab.run('document.querySelector(".body").focus()');
  await tab.type('More ');
  await click('Side by side', '.modes label');
  await tab.until('the preview', 'document.querySelector(".frames iframe:not(.waiting)")');
  check('the preview holds all that is not saved', JSON.stringify(Object.keys(mock.last('PUT', '/draft').body)) === '["fields","body"]', Object.keys(mock.last('PUT', '/draft').body));
  await tab.see('Up to date');
  await sleep(300);
  await shot('side-by-side');
  const before = mock.asked.filter((a) => a.path.endsWith('/draft')).length;
  await tab.run('document.querySelector(".body").focus()');
  for (const c of 'typing') { await tab.type(c); await sleep(80); }
  await sleep(300);
  const during = mock.asked.filter((a) => a.path.endsWith('/draft')).length;
  await sleep(500);
  const after = mock.asked.filter((a) => a.path.endsWith('/draft')).length;
  check('it is refreshed once, half a second after typing stops', during === before && after === before + 1, [before, during, after]);
  mock.hugoError = 'content/news/one/index.md:9:1: failed to extract shortcode';
  await tab.type('{{<');
  await tab.see('failed to extract shortcode');
  check('Hugo’s error is shown, with the last good preview', await tab.run('!!document.querySelector(".frames iframe")'));
  await shot('preview-error');
  mock.hugoError = null;

  // Leaving without saving.
  answer = false;
  await tab.run('document.querySelector("nav a").click()');
  await sleep(200);
  check('leaving asks first', asked.at(-1).includes('not saved') && (await tab.run('!!document.querySelector(".body")')));
  answer = true;

  // Typing while Hugo is slow.
  await go(`#/sites/made/pages/${longID}`, 'Description');
  mock.hugoTakes = 3000;
  await tab.until('the text', 'document.querySelector(".body")?.value.length > 400000');
  await tab.run(`(() => { const b = document.querySelector('.body'); b.focus(); b.setSelectionRange(200000, 200000); window.took = [];
    b.addEventListener('beforeinput', () => { const t = performance.now(); requestAnimationFrame(() => setTimeout(() => took.push(performance.now() - t))); }); })()`);
  // Every few keys there is a pause, so that a refresh starts in between.
  for (let i = 0; i < 40; i++) { await tab.type('x'); await sleep(i % 8 === 7 ? 700 : 30); }
  const took = (await tab.run('took')).toSorted((a, b) => a - b);
  check('typing side by side, while Hugo takes 3 s, takes under 50 ms', took.length === 40 && took[37] < 50, `median ${took[20].toFixed(1)} ms, 95% ${took[37].toFixed(1)} ms, most ${took.at(-1).toFixed(1)} ms, ${Math.round(long.length / 1000)} kB`);
  mock.hugoTakes = 60;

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
mock?.preview.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
