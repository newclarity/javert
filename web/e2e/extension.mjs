// Uses the built extension in a real Chrome with a new profile.
//   node e2e/extension.mjs [folder for screenshots]
// With JAVERT_TEST_WINDOW=1 the browser has a window, and the popup is tried too.
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, PORTS, REPO, sleep, take, tempFolder, until } from './lib.mjs';

const built = join(REPO, 'web/extension/.output/chrome-mv3');
if (!existsSync(built)) throw new Error('build the extension first, with `just extension`');
const headless = !process.env.JAVERT_TEST_WINDOW;
const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;
let letGo;
let impostor;
try {
  j.run('site', 'add', makeSite(join(temp.dir, 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'content/one.md': '---\ntitle: One\ndate: 2025-01-02\ntags: [Good]\n---\nText.\n',
    'content/data/_content.gotmpl': '{{ .AddPage (dict "path" "item" "title" "Item" "kind" "page") }}',
  }), '--name', 'made');
  j.run('site', 'add', makeSite(join(temp.dir, 'second'), {
    'hugo.yaml': 'baseURL: https://second.test/\ntitle: Second\n',
    'content/one.md': '---\ntitle: Another one\n---\nText.\n',
  }), '--name', 'second');
  await j.start();
  browser = await chrome(temp.dir, { headless });
  console.log(await browser.version());
  const id = await browser.loadExtension(built);
  const page = (name) => `chrome-extension://${id}/${name}.html`;

  const pairPage = await browser.find('page', /pair\.html$/);
  await pairPage.see('Paste the code here');
  check('installing it opens the page to pair', true);
  if (shots) {
    await pairPage.send('Emulation.setDeviceMetricsOverride', { width: 900, height: 640, deviceScaleFactor: 2, mobile: false });
    await pairPage.screenshot(join(shots, 'pair.png'));
  }
  const name = await pairPage.run('document.querySelector("[name=name]").value');
  // Without a window, Chrome does not say that it is Chrome.
  check('it names the browser', headless ? name !== '' : name.startsWith('Chrome'), name);
  const enter = async (code) => {
    await pairPage.run('(() => { const i = document.querySelector(".code"); i.focus(); i.select(); })()');
    await pairPage.type(code);
    await pairPage.run('document.querySelector("form button").click()');
  };
  await enter('nonsense');
  await pairPage.see('That is not a whole code');
  check('something that is no code is not sent', !j.log().includes('path=/api/v1/pairings'));
  const place = PORTS.indexOf(j.port) + 1;
  await enter(`${place}-AAA-AAA-AAA`);
  await pairPage.see('The code cannot be used');
  check('a wrong code is refused', true);
  let code = j.code();
  if (process.platform === 'darwin') {
    // The clipboard is the user's own, so a stand-in takes the code.
    const programs = join(temp.dir, 'programs');
    const kept = join(temp.dir, 'copied');
    mkdirSync(programs);
    check('without a program for the clipboard, it says to type the code', /^Type this pairing code/m.test(j.pairInTerminal(programs)));
    const program = (script) => writeFileSync(join(programs, 'pbcopy'), `#!/bin/sh\n${script}\n`, { mode: 0o755 });
    program('exit 1');
    check('and also when that program fails', /^Type this pairing code/m.test(j.pairInTerminal(programs)));
    program(`/bin/cat > '${kept}'`);
    j.code();
    check('a script that asks for a code leaves the clipboard alone', !existsSync(kept));
    const shown = j.pairInTerminal(programs);
    code = readFileSync(kept, 'utf8');
    check('in a terminal the code is copied, and nothing else', /^Your pairing code is on the clipboard/m.test(shown) && shown.replaceAll(/\x1b\[\d*m/g, '').endsWith(`\n\n    ${code}\n\n`), shown.split('\n')[0]);
  }
  await pairPage.run('(() => { const i = document.querySelector(".code"); i.focus(); i.select(); })()');
  // This enters text all at once, as pasting does.
  await pairPage.send('Input.insertText', { text: `  ${code.toLowerCase()} \n` });
  await pairPage.run('document.querySelector("form button").click()');
  await pairPage.see('This browser is paired with Javert');
  check('the right code pairs when it is pasted, in lower case and with spaces around it', j.run('pair', 'list').includes(`chrome-extension://${id}`));
  if (shots) await pairPage.screenshot(join(shots, 'paired.png'));

  const openGUI = async () => {
    const popup = await browser.open(page('popup'), { width: 272, height: 200 });
    await popup.until('the button', 'document.querySelector("button.main:not(:disabled)")');
    if (shots) await popup.screenshot(join(shots, 'popup.png'));
    const before = new Set((await browser.targets()).map((t) => t.targetId));
    await popup.run('document.querySelector("button.main").click()').catch(() => {});
    for (let i = 0; i < 200; i++, await sleep(25)) {
      const t = (await browser.targets()).find((t) => t.type === 'page' && !before.has(t.targetId) && t.url.startsWith('http://127.0.0.1:'));
      if (t) return browser.attach(t.targetId);
    }
    throw new Error('the GUI does not open');
  };
  let gui = await openGUI();
  await gui.see('Your sites');
  check('the popup opens the GUI, signed in', true);
  check('the code is gone from the address', !(await gui.run('location.href')).includes('code'), await gui.run('location.href'));
  check('the GUI and the extension are told apart', /yes\s/.test(j.run('pair', 'list')) && !j.run('pair', 'list').includes('http://127.0.0.1'));
  await gui.close();

  if (!headless) {
    // The real popup, under the extension's button.
    const worker = await browser.find('service_worker', new RegExp(id));
    await worker.run('chrome.action.openPopup()');
    const real = await browser.find('page', /popup\.html$/);
    await real.see('Open Javert');
    if (shots) await real.screenshot(join(shots, 'popup-real.png'));
    await real.run('document.querySelector("button.main").click()').catch(() => {});
    gui = await browser.find('page', /^http:\/\/127\.0\.0\.1:\d+\//);
    await gui.see('Your sites');
    check('the real popup opens the GUI too', true);
    await gui.close();
  }

  // "Edit this page", from pages that a small server shows as the live site and as a preview.
  const pages = http.createServer((_, reply) => reply.end('<!doctype html><title>Live</title><h1>A page</h1>'));
  await new Promise((r) => pages.listen(0, 'localhost', r));
  const preview = `http://localhost:${pages.address().port}`;
  const helper = await browser.open(page('popup'), { width: 272, height: 200 });
  const edit = async (url, site) => {
    const known = new Set((await browser.targets()).map((t) => t.targetId));
    const answer = await helper.run(`chrome.runtime.sendMessage(${JSON.stringify({ do: 'edit', url, site })})`);
    const opened = (await browser.targets()).find((t) => t.type === 'page' && !known.has(t.targetId));
    return { answer, tab: opened && (await browser.attach(opened.targetId)) };
  };
  let e = await edit('https://made.test/one/?from=mail#top');
  await e.tab.until('the editor', 'document.querySelector("[name=title]")?.value === "One"');
  check('a live page opens in the editor', true);
  await e.tab.close();
  for (const [url, title, more] of [
    ['https://made.test/', 'This page cannot be edited as a whole', '1 post you can edit'],
    ['https://made.test/tags/good/', 'This page cannot be edited as a whole', '1 post you can edit'],
    ['https://made.test/tags/', 'This page cannot be edited as a whole', 'See tags'],
    ['https://made.test/data/item/', 'This page is generated', 'cannot be edited in Javert'],
    ['https://made.test/nothing/', 'Javert did not find this page', 'Look for it under Posts'],
    ['https://made.test/index.xml', 'This is not a page', 'a feed'],
  ]) {
    e = await edit(url);
    await e.tab.see(title);
    await e.tab.see(more);
    check(`${url}: ${title}`, true);
    if (shots && url.endsWith('/good/')) await e.tab.screenshot(join(shots, 'at-list.png'));
    await e.tab.close();
  }
  e = await edit('https://other.test/one/');
  check('a page of no site is not opened', !e.tab && e.answer.failure?.code === 'no_site', e.answer);
  e = await edit(`${preview}/one/`);
  check('a preview that several sites could have asks which', !e.tab && e.answer.choices?.join() === 'made,second', e.answer);
  e = await edit(`${preview}/one/`, 'second');
  await e.tab.until('the editor', 'document.querySelector("[name=title]")?.value === "Another one"');
  check('and opens the one that was chosen', true);
  await e.tab.close();
  e = await edit(`${preview}/tags/good/`);
  await e.tab.see('1 post you can edit');
  check('a preview that one site has does not ask', true);
  await e.tab.close();
  // Hugo cannot build one of the sites.
  const { token, id: pairing } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const load = () => j.send('POST', '/sites/made/load', { token });
  const urlsError = async () => (await j.send('GET', '/sites/made', { token })).body.urls_error;
  const layout = join(temp.dir, 'made/layouts/page.html');
  makeSite(join(temp.dir, 'made'), { 'layouts/page.html': '{{ if }}' });
  await load();
  await until('Hugo to fail', async () => /page.html/.test(await urlsError()));
  e = await edit('https://made.test/one/');
  check('if Hugo cannot build the site, it says what Hugo said', !e.tab && e.answer.failure?.code === 'urls_unknown' && e.answer.failure.detail.includes('page.html'), e.answer);
  e = await edit('https://second.test/one/');
  await e.tab.until('the editor', 'document.querySelector("[name=title]")?.value === "Another one"');
  check('and pages of other sites still open', true);
  await e.tab.close();
  rmSync(layout);
  await load();
  await until('Hugo to work again', async () => (await urlsError()) === '');
  await j.send('DELETE', `/pairings/${pairing}`, { token });
  await helper.close();
  // The extension's button itself, as a click on it would do.
  const live = await browser.open(`${preview}/tags/good/`);
  await live.see('A page');
  await browser.send('Target.activateTarget', { targetId: live.targetId });
  const itsTab = (await browser.targets()).find((t) => t.type === 'tab' && t.url.startsWith(preview));
  const triggered = await browser.send('Extensions.triggerAction', { id, targetId: itsTab?.targetId ?? '' }).then(() => true, (error) => error.message);
  if (triggered === true) {
    const real = await browser.find('page', /popup\.html$/);
    await real.see('Edit this page');
    if (shots) await real.screenshot(join(shots, 'popup-edit.png'));
    const known = new Set((await browser.targets()).map((t) => t.targetId));
    await real.run('document.querySelector("button.main").click()').catch(() => {});
    const opened = await until('the GUI', async () => (await browser.targets()).find((t) => t.type === 'page' && !known.has(t.targetId) && t.url.startsWith('http://127')));
    e.tab = await browser.attach(opened.targetId);
    await e.tab.see('This page cannot be edited as a whole');
    check('the extension’s button sees the page’s address, and edits it', true);
    await e.tab.close();
  } else console.log(`     the button itself was not tried: ${triggered}`);
  await live.close();
  pages.close();

  // The service moves, and another program takes its old port.
  const old = j.port;
  await j.stop();
  const heard = [];
  impostor = http.createServer((request, reply) => {
    heard.push({ url: request.url, headers: { ...request.headers } });
    reply.setHeader('Content-Type', 'application/json');
    reply.end(JSON.stringify({ proof: 'A'.repeat(43), items: [] }));
  });
  await new Promise((r) => impostor.listen(old, '127.0.0.1', r));
  await j.start();
  check('Javert is on another port', j.port !== old, `${old}, then ${j.port}`);
  gui = await openGUI();
  await gui.see('Your sites');
  check('it is found there', (await gui.run('location.port')) === String(j.port));
  check('the program on the old port was asked for a proof, and never sent the token',
    heard.length > 0 && heard.every((h) => h.url.startsWith('/api/v1/identity?') && !h.headers.authorization), `${heard.length} requests`);

  // It moves once more, while the GUI is open with text that is not saved.
  await gui.run('location.hash = "#/sites/made/pages"');
  await gui.until('the list', 'document.querySelector(".list td a[href*=pages]")');
  await gui.run('document.querySelector(".list td a[href*=pages]").click()');
  await gui.until('the editor', 'document.querySelector(".body")');
  await gui.run('(() => { const b = document.querySelector(".body"); b.focus(); b.setSelectionRange(0, 0); })()');
  await gui.type('Not saved yet. ');
  await gui.run('(() => { const t = document.querySelector("[name=title]"); t.focus(); t.select(); })()');
  await gui.type('Another title');
  let dialogs = 0;
  const off = browser.onDialog(gui, () => { dialogs++; return true; });
  const before = j.port;
  await j.stop();
  // A program that accepts connections there, and says nothing.
  letGo = await take([before]);
  await j.start();
  const tabsBefore = (await browser.targets()).filter((t) => t.type === 'page').length;
  const opener = await browser.open(page('popup'), { width: 272, height: 200 });
  await opener.until('the button', 'document.querySelector("button.main:not(:disabled)")');
  await opener.run('document.querySelector("button.main").click()').catch(() => {});
  const movedFrom = Date.now();
  await gui.until('the tab to move along', `location.port === "${j.port}" && document.querySelector(".body")`);
  const now = await gui.run('({ body: document.querySelector(".body").value, title: document.querySelector("[name=title]").value, hash: location.hash, bar: !!document.querySelector(".bar") })');
  check('after another move, the open tab comes along with its unsaved text', before !== j.port && now.body.startsWith('Not saved yet. Text.') && now.title === 'Another title', `${before}, then ${j.port}, ${Date.now() - movedFrom} ms: ${JSON.stringify(now)}`);
  check('it is signed in, without a question or a second tab', !now.bar && dialogs === 0 && (await browser.targets()).filter((t) => t.type === 'page' && t.url.startsWith('http://127')).length === 1, `${tabsBefore} tabs before`);
  check('it still counts as not saved', await gui.run('document.querySelector(".editor-bar").innerText.includes("Not saved")'));
  check('the service heard nothing of the ticket or the text', !/ticket|Not%20saved|Not saved/.test(j.log()));
  await gui.close();
  off();

  await j.stop();
  const popup = await browser.open(page('popup'), { width: 272, height: 260 });
  await popup.see('Javert was not found');
  check('says so when Javert is not running', true);
  if (shots) await popup.screenshot(join(shots, 'popup-not-found.png'));
  await popup.close();
  await j.start();

  // The text is also on the page as it was before.
  await pairPage.run('window.before = true; location.reload()');
  await pairPage.until('the page anew', '!window.before && document.body.innerText.includes("This browser is paired with Javert")');
  await pairPage.run('[...document.querySelectorAll("button")].find((b) => b.innerText === "End this pairing").click()');
  await pairPage.see('Paste the code here');
  check('ending the pairing ends it in Javert too', j.run('pair', 'list').includes('Nothing is paired'));
  const problems = pairPage.problems.filter((p) => !/status of (401|403)|ERR_CONNECTION_REFUSED/.test(p));
  check('nothing went wrong in the pages', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page') console.log(`     ${t.url} shows: ${JSON.stringify(await (await browser.attach(t.targetId)).run('document.body?.innerText').catch(String))}`);
  }
  console.log(j.log().split('\n').slice(-10).join('\n'));
}
await browser?.close();
await letGo?.();
impostor?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
