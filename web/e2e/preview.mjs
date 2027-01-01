// Uses the preview in a real Chrome, with the real service and Hugo.
//   node e2e/preview.mjs [folder for screenshots]
// With JAVERT_TEST_IDLE=1 it leaves the editor alone until Hugo has stopped,
// which takes 16 minutes.
import { mkdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';

const idle = !!process.env.JAVERT_TEST_IDLE;
const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const paragraphs = Array.from({ length: 6000 }, (_, i) => `Paragraph ${i} of a long post, with a [link](https://example.com/${i}) in it.\n`).join('\n');
  const page = '<!doctype html><title>{{ .Title }}</title><h1>{{ .Title }}</h1>{{ .Content }}';
  const dir = makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'layouts/_default/single.html': page, 'layouts/_default/list.html': page,
    'content/news/one.md': `---\ntitle: One\ndate: 2025-01-02\n---\n${Array.from({ length: 200 }, (_, i) => `Line ${i}.\n`).join('\n')}`,
    'content/news/long.md': `---\ntitle: Long\ndate: 2025-01-02\n---\n${paragraphs}`,
  });
  j.run('site', 'add', dir, '--name', 'made');
  const others = idle ? [] : copySites(temp.dir, (name) => /example/.test(name));
  for (const s of others) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path) => j.send(method, path, { token });
  const loaded = (site) => until(`${site} to load`, async () => (await api('GET', `/sites/${site}`)).body.state === 'ready', 30000);
  await loaded('made');
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const { code } = (await api('POST', '/pairing-codes')).body;
  const tab = await browser.open(`http://127.0.0.1:${j.port}/#code=${code}`);
  browser.onDialog(tab, () => true);
  await until('the page', () => tab.run('document.querySelector(".top")'));
  const idOf = async (title) => (await api('GET', `/sites/made/pages?q=${title}`)).body.items[0].id;
  const mode = (name) => tab.run(`[...document.querySelectorAll('.modes label')].find((l) => l.innerText.trim() === ${JSON.stringify(name)}).click()`);
  const upToDate = (ms = 15000) => tab.until('the preview to be up to date', 'document.querySelector(".preview-bar")?.innerText.includes("Up to date")', ms);
  /** Looks inside the preview, which is a page of another site to the browser. */
  const inside = async () => {
    const src = await tab.run('document.querySelector(".frames iframe")?.src');
    const frame = (await browser.targets()).find((t) => t.type === 'iframe' && t.url === src);
    if (!frame) throw new Error('there is no preview');
    // A frame that is being replaced never answers. Then the next try finds the new one.
    const late = sleep(4000).then(() => { throw new Error('the preview does not answer'); });
    const found = browser.attach(frame.targetId);
    found.catch(() => {});
    return Promise.race([found, late]);
  };
  const at = async (id, site = 'made') => {
    const go = () => tab.run(`location.hash = '#/sites/${site}/pages/${id}'`);
    const there = (ms) => tab.until('the editor', `location.hash.endsWith('/${id}') && document.querySelector('.body')`, ms);
    await go();
    // On a busy computer Chrome can close the question about unsaved text by itself, as a no.
    await there(5000).catch(async () => { await go(); await there(); });
  };
  const atStart = async (text) => { await tab.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()'); await tab.type(text); };

  const one = await idOf('One');
  await at(one);
  let started = Date.now();
  await mode('Side by side');
  await upToDate();
  check('the first preview', (await until('the preview', async () => (await inside()).run('document.body.innerText'))).replace(/\n+/g, '\n').startsWith('One\nLine 0.'), `${Date.now() - started} ms`);
  started = Date.now();
  await atStart('Not saved. ');
  await until('the text in the preview', async () => (await (await inside()).run('document.body.innerText')).includes('Not saved.'), 10000);
  const took = Date.now() - started;
  check('what is typed shows up without being saved', !readFileSync(join(dir, 'content/news/one.md'), 'utf8').includes('Not saved'), `${took} ms after the first key, of which 500 ms are the pause`);
  if (shots) await tab.screenshot(join(shots, 'preview-real.png'));
  // The reader is halfway down when the next one comes.
  const half = await (await inside()).run('(scrollTo(0, document.documentElement.scrollHeight / 2), scrollY)');
  await sleep(300);
  await atStart('Once more. ');
  await until('the text in the preview', async () => (await (await inside()).run('document.body.innerText')).includes('Once more.'));
  await sleep(500);
  const kept = await (await inside()).run('scrollY');
  check('the preview stays where the reader was', half > 1000 && Math.abs(kept - half) < 100, `${half}, then ${kept}`);
  const puts = () => (j.log().match(/method=PUT path=\S+\/draft /g) ?? []).length;
  const before = puts();
  for (const c of 'typing') { await tab.type(c); await sleep(80); }
  await sleep(250);
  const during = puts();
  await sleep(600);
  check('it is sent once, half a second after typing stops', during === before && puts() === before + 1, [before, during, puts()]);
  await atStart('{{< nothing >}} ');
  await tab.see('Hugo cannot render this', 15000);
  check('Hugo’s error is shown, with the last good preview', (await tab.run('document.querySelector(".preview pre").innerText')).includes('nothing') && (await (await inside()).run('document.body.innerText')).includes('Not saved.'), await tab.run('document.querySelector(".preview pre").innerText'));
  if (shots) await tab.screenshot(join(shots, 'preview-real-error.png'));
  await tab.run('(() => { const b = document.querySelector(".body"); b.setSelectionRange(0, 16); b.focus(); document.execCommand("delete"); })()');
  await upToDate();
  check('and goes away once it is right again', !(await tab.run('document.querySelector(".preview pre")')));

  if (idle) {
    const minutes = 16;
    console.log(`     leaving the editor alone for ${minutes} minutes`);
    const from = j.log().length;
    await sleep(minutes * 60e3);
    console.log(j.log().slice(from).split('\n').filter((l) => /hugo|preview/i.test(l)).slice(-3).join('\n'));
    const url = await tab.run('document.querySelector(".frames iframe").src');
    const answers = await fetch(url, { signal: AbortSignal.timeout(20000) }).then((r) => r.status, (e) => e.cause?.code ?? e.name);
    console.log(`     the preview’s address answers ${answers}`);
    started = Date.now();
    await atStart('Back again. ');
    await until('the text in the preview', async () => (await (await inside()).run('document.body.innerText')).includes('Back again.'), 30000);
    check('after Hugo has stopped, typing brings the preview back', true, `${Date.now() - started} ms`);
  } else {
    // How long a key takes in a long post, while Hugo is at work.
    await at(await idOf('Long'));
    await upToDate(30000);
    await tab.run(`(() => { const b = document.querySelector('.body'); b.focus(); b.setSelectionRange(200000, 200000); window.took = [];
      b.addEventListener('beforeinput', () => { const t = performance.now(); requestAnimationFrame(() => setTimeout(() => took.push(performance.now() - t))); }); })()`);
    // After every eighth key there is a pause, so that a refresh starts in it.
    for (let i = 0; i < 64; i++) { await tab.type('x'); await sleep(i % 8 === 7 ? 750 : 40); }
    await sleep(300);
    const keys = (await tab.run('took')).toSorted((a, b) => a - b);
    check('typing side by side in a long post takes under 50 ms', keys.length === 64 && keys[60] < 50,
      `median ${keys[32].toFixed(1)} ms, 95% ${keys[60].toFixed(1)} ms, most ${keys.at(-1).toFixed(1)} ms (${keys.length} keys, ${Math.round(paragraphs.length / 1000)} kB)`);
    await upToDate(30000);
    for (const s of others) {
      await loaded(s.name);
      const post = (await api('GET', `/sites/${s.name}/pages?kind=page&limit=1&draft=false`)).body.items[0];
      started = Date.now();
      await at(post.id, s.name);
      await upToDate(60000);
      const first = Date.now() - started;
      started = Date.now();
      await atStart('Javert is here. ');
      await until('the text in the preview', async () => (await (await inside()).run('document.body.innerText')).includes('Javert is here.'), 20000);
      check(`${s.name}: a preview`, true, `${first} ms to open, ${Date.now() - started} ms after typing`);
      if (shots && s === others.at(-1)) await tab.screenshot(join(shots, 'preview-site.png'));
    }
    await mode('Markdown');
    await until('the draft to be dropped', async () => (await api('GET', `/sites/made/pages/${one}/draft`)).status === 404);
    check('drafts are dropped when their preview is closed', true);
    const problems = tab.problems.filter((p) => !/the server responded with a status of/i.test(p));
    check('nothing went wrong in the page', problems.length === 0, problems);
  }
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type !== 'page' || !t.url.startsWith('http://127')) continue;
    console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body?.innerText').catch(String))?.slice(0, 1500))}`);
  }
  console.log(j.log().split('\n').slice(-8).join('\n'));
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
