// Uses the built extension in a real Chrome with a new profile.
//   node e2e/extension.mjs [folder for screenshots]
// With JAVERT_TEST_WINDOW=1 the browser has a window, and the popup is tried too.
import { existsSync, mkdirSync } from 'node:fs';
import http from 'node:http';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, PORTS, REPO, sleep, take, tempFolder } from './lib.mjs';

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
    'content/one.md': '---\ntitle: One\ndate: 2025-01-02\n---\nText.\n',
  }), '--name', 'made');
  await j.start();
  browser = await chrome(temp.dir, { headless });
  console.log(await browser.version());
  const id = await browser.loadExtension(built);
  const page = (name) => `chrome-extension://${id}/${name}.html`;

  const pairPage = await browser.find('page', /pair\.html$/);
  await pairPage.see('Type the code here');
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
  const code = j.code();
  await enter(` ${code.toLowerCase()} `);
  await pairPage.see('This browser is paired with Javert');
  check('the right code pairs, in lower case and with spaces', j.run('pair', 'list').includes(`chrome-extension://${id}`));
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
  await gui.see('One');
  check('the popup opens the GUI, signed in, at the only site', true);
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
    gui = await browser.find('page', /^http:\/\/127\.0\.0\.1:\d+\/.*made/);
    await gui.see('One');
    check('the real popup opens the GUI too', true);
    await gui.close();
  }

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
  const last = PORTS.at(-1);
  letGo = await take(PORTS.filter((p) => p !== last));
  await j.start();
  check('Javert is on another port', j.port !== old, `${old}, then ${j.port}`);
  gui = await openGUI();
  await gui.see('One');
  check('it is found there', (await gui.run('location.port')) === String(j.port));
  check('the program on the old port was asked for a proof, and never sent the token',
    heard.length > 0 && heard.every((h) => h.url.startsWith('/api/v1/identity?') && !h.headers.authorization), `${heard.length} requests`);
  await gui.close();

  await j.stop();
  const popup = await browser.open(page('popup'), { width: 272, height: 260 });
  await popup.see('Javert was not found');
  check('says so when Javert is not running', true);
  if (shots) await popup.screenshot(join(shots, 'popup-not-found.png'));
  await popup.close();
  await j.start();

  await pairPage.run('location.reload()');
  await pairPage.see('This browser is paired with Javert');
  await pairPage.run('[...document.querySelectorAll("button")].find((b) => b.innerText === "End this pairing").click()');
  await pairPage.see('Type the code here');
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
