// Uses the list of sites in a real Chrome, with pictures of the home pages of a
// site made for it and of copies of the test sites.
//   node e2e/sites.mjs [folder for screenshots]
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import { join } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, take, tempFolder, until } from './lib.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
const outside = [];
const elsewhere = http.createServer((request, reply) => { outside.push(request.url); reply.end(); });
let browser;
let letGo;
try {
  await new Promise((r) => elsewhere.listen(0, '127.0.0.1', r));
  const visit = `http://127.0.0.1:${elsewhere.address().port}/visit`;
  const dir = makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'layouts/all.html': `<!doctype html><body style="background: teal"><h1>{{ .Title }}</h1><script src="${visit}"></script>`,
    'content/news/one.md': '---\ntitle: One\n---\nText.\n',
    'content/about.md': '---\ntitle: About\n---\nText.\n',
  });
  j.run('site', 'add', dir, '--name', 'made');
  j.run('site', 'add', makeSite(join(temp.dir, 'broken'), { 'hugo.yaml': 'baseURL: https://broken.test/\ntitle: Broken\n', 'layouts/all.html': '{{ if }}', 'content/a.md': '---\ntitle: A\n---\n', 'content/bad.md': '---\ntitle: [\n---\n' }), '--name', 'broken');
  const others = copySites(temp.dir);
  for (const s of others) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  browser = await chrome(temp.dir);
  console.log(await browser.version());
  const open = async () => {
    const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
    const tab = await browser.open(`http://127.0.0.1:${j.port}/#code=${code}`);
    await tab.see('Your sites');
    return tab;
  };
  let tab = await open();
  const view = () => tab.run('document.querySelector(".sites").className');
  const row = (name) => `[...document.querySelectorAll(".sites li")].find((li) => li.querySelector(".site-name").hash.startsWith("#/sites/${name}/"))`;
  const press = (text) => tab.run(`[...document.querySelectorAll(".switch button")].find((b) => b.innerText === ${JSON.stringify(text)}).click()`);
  check('it is a list at first, before there is any picture', (await view()) === 'sites as-list' && (await tab.run('document.querySelectorAll(".sites li").length')) === others.length + 2);
  await tab.until('all pictures', `document.querySelectorAll(".site-picture img").length === ${others.length + 1}`, 60000);
  check('each site gets a picture of its home page', await tab.run('[...document.querySelectorAll(".site-picture img")].every((i) => i.naturalWidth === 1280 && i.naturalHeight === 800)'));
  check('a site without one has its first letter', (await tab.run(`${row('broken')}.querySelector(".site-picture").innerText`)) === 'B');
  check('nothing outside the site was loaded for a picture', outside.length === 0, outside);
  const text = await tab.run(`${row('made')}.innerText + ${row('broken')}.innerText`);
  check('a site has its name, address, counts and warnings', ['Made', 'https://made.test/', '1 post', '1 page', 'Broken', '1 warning'].every((t) => text.includes(t)), text);
  const width = () => tab.run('document.querySelector(".site-picture").getBoundingClientRect().width');
  const small = await width();
  const scheme = (value) => tab.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value }] });
  const shoot = async (name) => {
    if (!shots) return;
    for (const s of ['light', 'dark']) { await scheme(s); await tab.screenshot(join(shots, `sites-${name}-${s}.png`)); }
  };
  await shoot('list');
  await press('Cards');
  check('cards have much larger pictures', (await view()) === 'sites as-cards' && (await width()) > small * 2.5, `${small}, ${await width()}`);
  await shoot('cards');
  await tab.run('location.reload()');
  await tab.see('Your sites');
  check('the choice stays after reloading', (await view()) === 'sites as-cards');
  for (const name of ['Cards', 'List']) {
    await press(name);
    await tab.send('Emulation.setDeviceMetricsOverride', { width: 375, height: 800, deviceScaleFactor: 1, mobile: false });
    check(`${name} fit a narrow window`, await tab.run('document.documentElement.scrollWidth <= 375'), await tab.run('document.documentElement.scrollWidth'));
    if (shots) await tab.screenshot(join(shots, `sites-narrow-${name}.png`));
    await tab.send('Emulation.clearDeviceMetricsOverride');
  }

  // With the keyboard.
  await tab.run('document.querySelector(".switch button").focus()');
  await tab.type('\n');
  check('the switch works with the keyboard', (await view()) === 'sites as-cards');
  await tab.run(`${row('broken')}.querySelector(".site-name").focus()`);
  await tab.key('Tab');
  check('the warnings are the next stop, and lead to the site’s page', (await tab.run('document.activeElement.hash')) === '#/sites/broken/about');
  // A click anywhere on a site opens it, and one on its warnings does not.
  const middle = (selector) => tab.run(`(() => { const e = ${selector}; e.scrollIntoView({ block: 'center' }); const r = e.getBoundingClientRect(); return document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2).className; })()`);
  check('all of a card is its link, except the warnings', (await middle(`${row('made')}.querySelector(".site-picture")`)) === 'site-name' && (await middle(`${row('broken')}.querySelector(".site-problems")`)) === 'site-problems');

  // The home page changes.
  const version = async () => (await j.send('GET', '/sites?thumbnails=true', { token })).body.items.find((s) => s.name === 'made').thumbnail;
  const before = (await version()).version;
  writeFileSync(join(dir, 'layouts/all.html'), readFileSync(join(dir, 'layouts/all.html'), 'utf8').replace('teal', 'maroon'));
  await until('a new picture', async () => { const now = await version(); return now.state === 'ready' && now.version !== before; });
  check('a change in the site makes a new picture', true);

  // Another port.
  const port = j.port;
  await tab.close();
  await j.stop();
  letGo = await take([port]);
  await j.start();
  tab = await open();
  check('the choice stays when Javert is on another port', j.port !== port && (await view()) === 'sites as-cards', `${port}, ${j.port}`);
  await tab.until('the pictures', `document.querySelectorAll(".site-picture img").length === ${others.length + 1}`, 5000);
  check('the pictures are there at once after a restart', true);
  const problems = tab.problems;
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 900))}`);
  }
  console.log(j.log().split('\n').filter((l) => /WARN|ERROR/.test(l)).slice(-8).join('\n').slice(0, 3000));
}
await browser?.close();
await letGo?.();
elsewhere.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
