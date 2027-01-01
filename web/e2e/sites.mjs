// Uses the list of sites in a real Chrome, with pictures of the home pages of a
// site made for it and of copies of the test sites.
//   node e2e/sites.mjs [folder for screenshots]
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import { join } from 'node:path';
import { gitIn, makeRepository } from './safe-copy.mjs';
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
    await tab.until('the sites', 'document.querySelector(".sites-part")');
    return tab;
  };
  let tab = await open();
  const high = (height = 1400) => tab.send('Emulation.setDeviceMetricsOverride', { width: 1280, height, deviceScaleFactor: 1, mobile: false });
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
  await tab.until('the sites', 'document.querySelector(".sites-part")');
  check('the choice stays after reloading', (await view()) === 'sites as-cards');
  for (const name of ['Cards', 'List']) {
    await press(name);
    await tab.send('Emulation.setDeviceMetricsOverride', { width: 375, height: 800, deviceScaleFactor: 1, mobile: false });
    check(`${name} fit a narrow window`, await tab.run('document.documentElement.scrollWidth <= 375'), await tab.run('document.documentElement.scrollWidth'));
    if (shots) await tab.screenshot(join(shots, `sites-narrow-${name}.png`));
    await high();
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

  // The order, and the archive. What is dragged, and where to, must be in view.
  await high();
  await press('List');
  const order = (section = 'active') => tab.run(`[...document.querySelectorAll('[data-section=${section}] li')].map((li) => li.dataset.site).join(' ')`);
  const inService = async () => (await j.send('GET', '/sites', { token })).body.items.map((s) => s.name + (s.archived ? '*' : '')).join(' ');
  const at = (selector, x = 0.5, y = 0.5) => tab.run(`(() => { const e = document.querySelector(${JSON.stringify(selector)}); e.scrollIntoView({ block: 'nearest' }); const r = e.getBoundingClientRect(); return [r.x + r.width * ${x}, r.y + r.height * ${y}]; })()`);
  const site = (name, more = '') => `[data-site="${name}"]${more}`;
  const mouse = (type, [x, y]) => tab.send('Input.dispatchMouseEvent', { type, x, y, button: 'left', buttons: type === 'mouseReleased' ? 0 : 1, clickCount: 1 });
  const drag = async (from, to, before = async () => {}) => {
    await mouse('mousePressed', from);
    for (const part of [0.1, 0.5, 1]) await mouse('mouseMoved', [0, 1].map((i) => from[i] + (to[i] - from[i]) * part));
    await before();
    await mouse('mouseReleased', to);
  };
  const names = (await order()).split(' ');
  const put = (name, other, after = false) => {
    const list = names.filter((n) => n !== name);
    list.splice(list.indexOf(other) + after, 0, name);
    names.splice(0, names.length, ...list);
    return names.join(' ');
  };
  const settled = (what, want) => until(what, async () => (await inService()) === want && (await order()) === want);
  check('the sites are in the order in which they were added', names.slice(0, 2).join(' ') === 'made broken', names);
  const last = names.at(-1);
  await drag(await at(site(last, ' .site-about')), await at(site('made'), 0.5, 0.2), async () => {
    check('a line shows where it goes', await tab.run(`document.querySelector('${site('made')}').className.includes('drop-before')`));
    await shoot('dragging');
  });
  await settled('the new order', put(last, 'made'));
  check('dragging a site by any part of it moves it', true);
  check('and does not open it', (await tab.run('location.hash')) === '#/' || (await tab.run('location.hash')) === '');
  await drag(await at(site('made')), await at(site('broken'), 0.5, 0.2), () => tab.key('Escape'));
  check('Escape stops a drag', (await inService()) === names.join(' '));
  await press('Cards');
  await drag(await at(site('made', ' .site-picture')), await at(site('broken'), 0.9));
  await settled('the order from the cards', put('made', 'broken', true));
  check('cards can be dragged too', true);

  const touch = (type, points) => tab.send('Input.dispatchTouchEvent', { type, touchPoints: points.map(([x, y]) => ({ x, y })) });
  await press('List');
  const swipe = async (from, to) => {
    await touch('touchStart', [from]);
    for (const part of [0.2, 0.6, 1]) await touch('touchMove', [[0, 1].map((i) => from[i] + (to[i] - from[i]) * part)]);
    await touch('touchEnd', []);
  };
  await swipe(await at(site('made', ' .grip')), await at(site('broken'), 0.5, 0.2));
  await settled('the order from a finger', put('made', 'broken'));
  check('a finger moves a site by its handle', true);
  await swipe(await at(site('made', ' .site-about')), await at(site(names[0]), 0.5, 0.2));
  check('elsewhere a finger moves nothing', (await order()) === names.join(' '));

  await tab.run(`document.querySelector('${site('made', ' .grip')}').focus()`);
  const heard = () => tab.run('document.querySelector("[aria-live=assertive]").textContent');
  await tab.key(' ');
  await until('what a screen reader says', async () => (await heard()).includes('is picked up'));
  await tab.key('ArrowDown');
  await until('the next place', async () => (await order()) !== names.join(' '));
  check('the focus stays on a site that is moved with the keyboard', await tab.run(`document.activeElement === document.querySelector('${site('made', ' .grip')}')`));
  check('a screen reader says where it is', /Made is number \d of \d/.test(await heard()), await heard());
  check('nothing is sent before it is dropped', (await inService()) === names.join(' '));
  await tab.key('Escape');
  await until('the old order', async () => (await order()) === names.join(' '));
  await tab.key(' ');
  await tab.key('ArrowDown');
  await tab.key('ArrowUp');
  await tab.key('ArrowUp');
  await tab.key(' ');
  await settled('the order from the keyboard', put('made', names[names.indexOf('made') - 1]));
  check('the keyboard moves a site, and Escape puts it back', true);

  const files = () => gitIn(temp.dir, dir, 'status', '--porcelain', '--ignored');
  makeRepository(temp.dir, dir);
  const filesBefore = files();
  const pressOn = (selector) => tab.run(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const heading = (section) => tab.run(`document.querySelector('[data-section=${section}] h2').innerText`);
  check('the archive is folded at first', (await tab.run('[...document.querySelectorAll(".sites-part h2 button")].map((b) => b.ariaExpanded).join()')) === 'true,false' && /Archived 0/.test(await heading('archived')), await heading('archived'));
  await pressOn(site('made', ' .archive'));
  await tab.see('Made is archived. Archiving moves a site only here in Javert.');
  await high(400);
  await tab.run('scrollTo(0, document.body.scrollHeight)');
  check('the message with the undo stays in view', await tab.run('document.querySelector(".done").getBoundingClientRect().top >= 0'));
  await high();
  await until('the archive', async () => /Archived 1/.test(await heading('archived')) && (await inService()).includes('made*'));
  check('a site can be archived, and that says what it means', !(await order()).includes('made'));
  await tab.until('it apart in the list of sites to pick from', 'document.querySelector(".site-picker optgroup[label=Archived] option")?.value === "made"');
  check('the list of sites to pick from has it apart', true);
  check('the command line shows that too', /^made +yes /m.test(j.run('site', 'list')), j.run('site', 'list').split('\n')[0]);
  await tab.run('[...document.querySelectorAll(".done button")].find((b) => b.innerText === "Undo").click()');
  await settled('the undo', names.join(' '));
  check('undo puts it back in its place', true);
  await at('[data-section=archived] h2');
  await drag(await at(site('made', ' .site-about')), await at('[data-section=archived] h2'));
  await until('the archive', async () => (await inService()).includes('made*'));
  check('dragging it onto the archive archives it', true);
  await pressOn('[data-section=archived] h2 button');
  await until('the archived site', async () => (await order('archived')) === 'made');
  await shoot('archived');
  await press('Cards');
  await shoot('archived-cards');
  await press('List');
  await pressOn('[data-section=active] h2 button');
  await until('the folded part', async () => (await order()) === '');
  await until('the service to know', async () => (await j.send('GET', '/display', { token })).body.active_open === false);
  await tab.run('location.reload()');
  await tab.until('the page', 'document.querySelector("[data-section=archived] li")');
  check('what is unfolded stays after reloading', (await order()) === '' && (await order('archived')) === 'made');
  await pressOn('[data-section=active] h2 button');
  await until('the active sites', async () => (await order()) !== '');

  // Another tab moves a site meanwhile, which this one does not know yet.
  const others2 = names.filter((n) => n !== 'made');
  await j.send('PATCH', `/sites/${others2[0]}`, { token, body: { before: null } });
  const after = [...others2.slice(1), others2[0]];
  await drag(await at(site(after[1])), await at(site(after[0]), 0.5, 0.2));
  const both = [after[1], after[0], ...after.slice(2)].join(' ');
  await until('both moves', async () => (await inService()).split(' ').filter((n) => !n.endsWith('*')).join(' ') === both);
  check('moves from two tabs do not undo each other', true);
  await until('the order here', async () => (await order()) === both);
  check('archiving changes nothing in the site', files() === filesBefore, files());
  await pressOn(site('made', ' .archive'));
  await until('the active site', async () => !(await inService()).includes('*'));
  await tab.see('Made is active again.');
  check('a site can be made active again', true);
  await press('Cards');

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
  // An archived site sleeps after a restart, and opening it still works.
  await j.send('PATCH', '/sites/made', { token, body: { archived: true } });
  await tab.close();
  await j.stop();
  await j.start();
  tab = await open();
  await tab.until('the archived site', 'document.querySelector("[data-section=archived] li")');
  const sleeper = (await j.send('GET', '/sites', { token })).body.items.find((s) => s.name === 'made');
  check('an archived site is not loaded, and keeps its title', sleeper.state === 'asleep' && (await tab.run('document.querySelector("[data-section=archived] li").innerText')).includes('Made'), sleeper.state);
  await tab.until('its picture', 'document.querySelector("[data-section=archived] .site-picture img")', 5000);
  await tab.run('document.querySelector("[data-section=archived] .site-name").click()');
  await tab.see('2 pages');
  check('opening it works', true);
  const show = (kind) => tab.run(`(() => { const s = [...document.querySelectorAll('.choice')].find((c) => c.innerText.startsWith('Show')).querySelector('select'); s.value = '${kind}'; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
  await show('posts');
  await tab.see('1 post');
  await show('pages');
  await tab.until('only the page', '/About/.test(document.querySelector(".list tbody").innerText) && !/One/.test(document.querySelector(".list tbody").innerText)');
  check('posts and pages can be listed apart', true);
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
