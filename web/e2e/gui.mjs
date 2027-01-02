// Uses the GUI in a real Chrome, on copies of the test sites.
//   node e2e/gui.mjs [folder for screenshots]
import { mkdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, PORTS, REPO, sleep, take, tempFolder } from './lib.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
/** Whether the service has a request, such as `GET /sites`. */
const hasRequest = (name) => {
  const [method, path] = name.split(' ');
  const [, item = ''] = readFileSync(join(REPO, 'api/v1/openapi.yaml'), 'utf8').split(`\n  ${path}:\n`);
  return new RegExp(`^ {4}${method.toLowerCase()}:`, 'm').test(item.split(/^ {2}\//m)[0]);
};
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
try {
  const sites = copySites(temp.dir);
  const long = Array.from({ length: 6000 }, (_, i) => `Paragraph ${i} of a long post, with a [link](https://example.com/${i}) in it.\n`).join('\n');
  const posts = Object.fromEntries(Array.from({ length: 60 }, (_, i) => [`content/news/p${i}.md`,
    `---\ntitle: News ${String(i).padStart(2, '0')}\ndate: 2025-01-${String((i % 28) + 1).padStart(2, '0')}\ncategories: [${i % 2 ? 'Odd' : 'Even'}]\ntags: [All${i === 3 ? ', "<b>bold</b>"' : ''}]\n${i % 10 === 0 ? 'archived: true\n' : ''}${i === 5 ? 'draft: true\n' : ''}---\nText ${i}.\n`]));
  const made = makeSite(join(temp.dir, 'sites', 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'content/long.md': `---\ntitle: Long\ndescription: Many words\nimages: [a.png, b.png]\nweight: 3\n---\n${long}`,
    ...posts,
  });
  sites.push({ name: 'made', dir: made });
  for (const s of sites) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const paired = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const newCode = async () => (await j.send('POST', '/pairing-codes', { token: paired.token })).body.code;
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const base = `http://127.0.0.1:${j.port}/`;

  const out = await browser.open(base);
  await out.see('To sign in');
  check('without a code it says how to sign in', true);
  if (shots) await out.screenshot(join(shots, 'signed-out.png'));
  await out.close();

  const bad = await browser.open(`${base}#code=1-AAA-AAA-AAA`);
  await bad.see('The code cannot be used');
  check('a wrong code is refused, and taken out of the address', !(await bad.run('location.href')).includes('AAA'));
  await bad.close();

  const code = await newCode();
  const tab = await browser.open(`${base}#code=${code}`);
  await tab.see('Your sites');
  check('the code signs in', true);
  check('no secret is in the address or a cookie', !(await tab.run('location.href + document.cookie')).includes(code) && (await tab.run('document.cookie')) === '');
  await tab.until('the sites', 'document.querySelector(".sites li")');
  check('all sites are listed', (await tab.run('document.querySelectorAll(".sites li").length')) === sites.length, sites.map((s) => s.name));
  if (shots) await tab.screenshot(join(shots, 'sites.png'));

  const go = async (hash, text) => {
    await tab.run(`location.hash = ${JSON.stringify(hash)}`);
    await tab.see(text, 60000);
  };
  const settle = async () => { await sleep(260); await tab.until('the list', '!document.querySelector("[aria-busy=true]")'); };
  const total = () => tab.run('document.querySelector("main p.quiet")?.innerText');
  for (const s of sites) {
    await go(`#/sites/${s.name}/pages`, 'Search titles');
    await tab.until('pages', 'document.querySelector(".list, .problem")', 60000);
    await settle();
    const want = (await j.send('GET', `/sites/${s.name}/pages?kind=page&archived=false`, { token: paired.token })).body.total;
    check(`${s.name}: the list has every current page`, (await total())?.replace(/[^\d]/g, '') === String(want), `${want}`);
    if (want === 0) continue;
    await tab.run('document.querySelector(".list td a").click()');
    await tab.until('the editor', 'document.querySelector(".editor .body")');
    const id = await tab.run('location.hash.split("/").at(-1)');
    const page = (await j.send('GET', `/sites/${s.name}/pages/${id}`, { token: paired.token })).body;
    check(`${s.name}: the editor opens a post with its whole text`,
      (await tab.run('document.querySelector(".body").value')) === page.body.replaceAll('\r\n', '\n') &&
      (await tab.run('document.querySelector(".title input").value')) === (page.fields.title ?? ''));
    if (shots && s.name === 'blog-example') await tab.screenshot(join(shots, 'editor.png'));
    await tab.run('history.back()');
    await tab.see('Search titles');
    await go(`#/sites/${s.name}/terms`, s.name === 'made' ? 'Topics' : '');
    if (shots && s.name === 'blog-example') { await settle(); await tab.screenshot(join(shots, 'terms.png')); }
  }

  await go('#/sites/made/pages', 'News');
  await settle();
  if (shots) await tab.screenshot(join(shots, 'posts.png'));
  check('archived posts are left out at first', (await total()) === '55 pages', await total());
  const choose = async (label, value) => {
    await tab.run(`(() => { const s = [...document.querySelectorAll('.choice')].find((c) => c.innerText.startsWith(${JSON.stringify(label)})).querySelector('select');
      s.value = [...s.options].find((o) => o.value === ${JSON.stringify(value)} || o.text === ${JSON.stringify(value)}).value; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
    await settle();
  };
  await choose('Archived', 'true');
  check('only archived', (await total()) === '6 pages', await total());
  await choose('Archived', '');
  check('both', (await total()) === '61 pages', await total());
  await choose('Topic or tag', 'Odd');
  check('by topic', (await total()) === '30 pages', await total());
  await choose('Drafts', 'true');
  check('drafts of that topic', (await total()) === '1 page', await total());
  await tab.run('location.reload()');
  await settle();
  await tab.until('the list again', 'document.querySelector("main p.quiet")');
  check('reloading keeps the filters, and the sign-in', (await total()) === '1 page', await total());
  await tab.run('[...document.querySelectorAll("button")].find((b) => b.innerText === "Clear").click()');
  await settle();
  await tab.run('document.querySelector("input[type=search]").focus()');
  await tab.type('news 3');
  await settle();
  check('searching titles while typing', (await total()) === '14 pages', await total());
  await go('#/sites/made/pages?offset=50', '51–55 of 55');
  check('the next part of the list', true);
  await go('#/sites/made/terms?taxonomy=tags', '<b>bold</b>');
  check('a name with HTML in it is only text', !(await tab.run('document.querySelector(".list b")')));
  await go('#/sites/made/terms', 'Even');
  check('categories are called topics', (await tab.run('document.querySelector(".tabs").innerText')).includes('Topics'));
  check('current and archived counts are apart', (await tab.run('document.querySelector(".list tbody tr").innerText.trim().split(/\\s+/).slice(0, 3).join()')) === 'Even,24,6');

  const longID = (await j.send('GET', '/sites/made/pages?q=Long', { token: paired.token })).body.items[0].id;
  await go(`#/sites/made/pages/${longID}`, 'Description');
  await tab.until('the long text', 'document.querySelector(".body")?.value.length > 400000');
  // It is known once the page has read what the service can do.
  const preview = 'PUT /sites/{site}/pages/{id}/draft';
  if (!hasRequest(preview)) {
    await tab.run('[...document.querySelectorAll(".modes label")].find((l) => l.innerText.trim() === "Side by side").click()');
    await tab.see('The preview isn’t available yet');
    check('says what this version cannot do yet', true);
  }
  // How long a key keeps the page busy, until the next picture is on screen.
  const measure = async (mode) => {
    await tab.run(`[...document.querySelectorAll('.modes label')].find((l) => l.innerText.trim() === ${JSON.stringify(mode)}).click()`);
    await tab.run(`(() => { const b = document.querySelector('.body'); b.focus(); b.setSelectionRange(200000, 200000); b.blur(); b.focus();
      window.took = []; if (!window.measuring) { window.measuring = true; b.addEventListener('beforeinput', () => { const t = performance.now(); requestAnimationFrame(() => setTimeout(() => took.push(performance.now() - t))); }); } })()`);
    for (let i = 0; i < 40; i++) { await tab.type('x'); await sleep(30); }
    await sleep(300);
    const took = (await tab.run('took')).toSorted((a, b) => a - b);
    const text = `median ${took[took.length >> 1].toFixed(1)} ms, 95% ${took[Math.floor(took.length * 0.95)].toFixed(1)} ms, most ${took.at(-1).toFixed(1)} ms (${took.length} keys, ${Math.round(long.length / 1000)} kB)`;
    check(`typing in ${mode} mode takes under 50 ms`, took.length === 40 && took[Math.floor(took.length * 0.95)] < 50, text);
  };
  await measure('Markdown');
  await measure('Side by side');
  if (shots) await tab.screenshot(join(shots, 'long-post.png'));

  // Leaving with unsaved text asks first.
  let asked = 0;
  await tab.send('Page.enable');
  const answer = (accept) => { asked = 0; return browser.onDialog(tab, () => { asked++; return accept; }); };
  let off = answer(false);
  await tab.run('document.querySelector("nav a").click()');
  await sleep(300);
  check('leaving asks, and staying keeps the text', asked === 1 && (await tab.run('document.querySelector(".body")?.value.includes("xxxx")')) && (await tab.run('location.hash')) === `#/sites/made/pages/${longID}`);
  off();

  // A restart ends the sign-in. The text stays, and a new sign-in in another tab is taken over.
  // It stays on its port even if another Javert has let go of a lower one.
  const port = j.port;
  const letGo = await take(PORTS.filter((p) => p < port));
  await j.stop();
  await j.start();
  await letGo();
  check('after a restart it has the same port', j.port === port, `${j.port}`);
  await tab.run('document.querySelector(".terms input").focus()');
  await browser.send('Target.activateTarget', { targetId: tab.targetId });
  const again = await browser.open(`${base}#code=${await newCode()}`);
  await again.see('Your sites');
  check('after a restart, another tab signs in', true);
  check('the text is still there', await tab.run('document.querySelector(".body").value.includes("xxxx")'));
  off = answer(true);
  await tab.run('document.querySelector("nav a").click()');
  await tab.see('Search titles');
  await tab.see('55 pages');
  check('the first tab is signed in again by itself', asked === 1 && !(await tab.run('document.querySelector(".bar")')));
  off();
  // MADE UP: the list is asked for just before Javert has read the site again.
  const early = await browser.open('about:blank');
  let refusals = 2;
  await early.intercept('*/sites/made/pages?*', () => (refusals-- > 0
    ? { status: 503, headers: { 'Content-Type': 'application/problem+json' }, body: '{"status":503,"code":"site_not_ready","title":"The site is not loaded","details":{"state":"loading"}}' } : null));
  await early.send('Page.navigate', { url: `${base}#${new URLSearchParams({ code: await newCode(), to: '/sites/made/pages' })}` });
  await early.see('Javert is still reading this site');
  await early.see('55 pages');
  check('made up: a list that is asked for too early comes by itself', refusals < 0);
  await early.close();
  // What the browser logs when a request is refused with a 401 is expected, and
  // so is a draft that could not be kept, or was lost, as Javert was restarted, or
  // a look at the site's version meanwhile.
  const problems = tab.problems.filter((p) => !/status of (401|503)|(ERR_CONNECTION_REFUSED|status of 404 \(Not Found\)) \S+\/draft$|ERR_CONNECTION_REFUSED \S+\/version$/.test(p));
  check('nothing went wrong in the page', problems.length === 0, problems);
  const secrets = [paired.token, paired.secret, code];
  check('the log has no secrets', !secrets.some((s) => j.log().includes(s)));
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type !== 'page') continue;
    const tab = await browser.attach(t.targetId);
    console.log(`     ${t.url} shows: ${JSON.stringify((await tab.run('document.body?.innerText').catch(String))?.slice(0, 2500))}`);
  }
  console.log(`     the port is ${j.port}; the log ends with\n${j.log().split('\n').slice(-12).join('\n')}`);
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
