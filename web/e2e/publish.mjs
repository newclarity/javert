// Uses publishing in a real Chrome. The service does not have those
// requests yet. The mock in mock.mjs answers them, so this tests the
// GUI, and not Javert. The other tests have what is real.
//   node e2e/publish.mjs [folder for screenshots]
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
  const click = (text, where = 'button, a') => tab.run(`(() => { const b = [...document.querySelectorAll(${JSON.stringify(where)})].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled);
    if (!b) throw new Error('nothing to click: ' + ${JSON.stringify(text)}); b.click(); })()`);
  const shot = async (name) => { if (shots) await tab.screenshot(join(shots, `${name}.png`)); };

  // Publishing.
  mock.commits = [{ id: 'abcdef0123456789', author: 'Ann', date: '2026-12-01T10:00:00Z', subject: 'Fix the footer' }];
  mock.incomplete = 'The history starts in the middle.';
  mock.vanishing = [{ path: 'content/old.md', url: '/old/', title: 'Old', reason: 'deleted', published: 'yes' }];
  const dialog = () => tab.run('document.querySelector("dialog").innerText');
  await click('Publish');
  await tab.see('These pages would disappear');
  const text1 = await dialog();
  check('one question shows all there is to say yes to', ['Old was deleted', 'Fix the footer', 'The history starts in the middle.'].every((t) => text1.includes(t)), text1);
  mock.vanishing = [...mock.vanishing, { path: 'content/b.md', url: null, title: null, reason: 'draft', published: 'unknown' }];
  await click('Publish, and take the page away');
  await tab.see('This changed since you said yes');
  check('it is asked again if the lists changed', (await dialog()).includes('it may be live'));
  await shot('publish-confirm');
  await click('Publish, and take 2 pages away');
  await tab.see('Your host is building the site');
  const sent = mock.last('POST', '/publications').body;
  check('the yes is to exactly those lists', JSON.stringify(sent) === '{"confirm_removed":["content/old.md","content/b.md"],"confirm_commits":["abcdef0123456789"],"confirm_incomplete":true}', sent);
  check('it shows the output, and what did not go out', (await dialog()).includes('notes.txt') && (await dialog()).includes('Uploading'));
  await shot('published');
  await click('Close');
  mock.failNext = { method: 'POST', end: '/publications', status: 409, code: 'already_publishing', more: { details: { id: 'pub1' } } };
  await click('Publish');
  await tab.see('Your host is building the site');
  check('a run that is in the way is shown', true);
  await click('Close');
  mock.failNext = { method: 'POST', end: '/publications', status: 409, code: 'unsaved_edits' };
  await click('Publish');
  await tab.see('has edits that are not in its files yet');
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
