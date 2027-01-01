// Measures how long a change of a site's files outside Javert takes until the GUI
// shows it, in a real Chrome with the real service, for several ways to change them.
//   node e2e/outside-times.mjs
import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';
import { commit, gitIn, makeRepository } from './safe-copy.mjs';

const FILES = 300;
const SECONDS = 50;
/** The service and the GUI look every 5 seconds each, and the files must be still for a second. */
const LONGEST = 14000;
const temp = tempFolder();
const { check, failed } = checks();
const post = (title, body = 'Text.') => `---\ntitle: ${title}\n---\n${body}\n`;
const took = {};
const all = [];

/** Has a Javert and a browser of its own, so that several measure at the same time. */
async function measure(name, each) {
  const home = join(temp.dir, name);
  mkdirSync(home);
  const j = javert(home);
  let browser;
  try {
    const dir = makeSite(join(home, 'made'), {
      'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
      'content/news/one.md': post('First'),
      ...Object.fromEntries(Array.from({ length: FILES }, (_, n) => [`content/many/m${n}.md`, post(`Many ${n}`)])),
    });
    makeRepository(home, dir);
    const main = gitIn(home, dir, 'branch', '--show-current').trim();
    gitIn(home, dir, 'switch', '--quiet', '--create', 'other');
    for (let n = 0; n < FILES; n++) writeFileSync(join(dir, `content/many/m${n}.md`), post(`Other ${n}`));
    commit(home, dir, 'Other titles');
    gitIn(home, dir, 'switch', '--quiet', main);
    j.run('site', 'add', dir, '--name', 'made');
    await j.start();
    const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
    await until('the site', async () => (await j.send('GET', '/sites/made', { token })).body.state === 'ready');
    browser = await chrome(home);
    const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
    const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: '/sites/made/pages?sort=title' })}`);
    await tab.see('First');
    const file = join(dir, 'content/news/one.md');
    /** Waits until the GUI shows what a change made, and keeps how long that took. */
    const time = async (way, change, seen) => {
      // So that it comes at any moment of the two that look.
      await sleep(Math.random() * 5000);
      change();
      const from = performance.now();
      while (!(await tab.run(seen))) {
        if (performance.now() - from > 45000) throw new Error(`${way}: it is not shown`);
        await sleep(25);
      }
      (took[way] ??= []).push(performance.now() - from);
    };
    const shows = (text) => `document.body.innerText.includes(${JSON.stringify(text)})`;
    const end = performance.now() + SECONDS * 1000;
    for (let n = 1; performance.now() < end; n++) await each({ n, time, shows, file, tab, home, dir, main });
    check(`${name}: nothing went wrong in the page`, tab.problems.length === 0, tab.problems);
  } catch (e) {
    check(`${name}: it ran to its end`, false, e.stack);
  }
  await browser?.close();
  await j.stop();
}

const save = ({ n, time, shows, file }) => time('a file is saved', () => writeFileSync(file, post(`A title ${n}.`)), shows(`A title ${n}.`));
await Promise.all([
  measure('saved', save),
  measure('saved-too', save),
  // As the JetBrains editors save: the new file next to the old one, which is moved away first.
  measure('renamed', ({ n, time, shows, file }) => time('a file is replaced, as GoLand does', () => {
    writeFileSync(`${file}___jb_tmp___`, post(`A title ${n}.`));
    renameSync(file, `${file}___jb_old___`);
    renameSync(`${file}___jb_tmp___`, file);
    rmSync(`${file}___jb_old___`);
  }, shows(`A title ${n}.`))),
  measure('branches', async ({ time, shows, home, dir, main, n }) => {
    const other = n % 2 === 1;
    await time(`Git switches to a branch with ${FILES} other files`, () => gitIn(home, dir, 'switch', '--quiet', other ? 'other' : main), shows(other ? 'Other 1' : 'Many 1'));
  }),
  measure('half-typed', async ({ time, shows, file, tab, n }) => {
    const before = await tab.run('document.querySelector(".list tbody").innerText');
    const good = readFileSync(file, 'utf8');
    await time('front matter is typed half', () => writeFileSync(file, '---\ntitle: [Half\n---\nText.\n'), 'document.querySelector(".outdated") !== null || !document.body.innerText.includes("content/news/one.md")');
    if (n === 1) {
      console.log(`     half-typed: ${JSON.stringify(await tab.run('document.querySelector(".outdated")?.innerText'))}`);
      check('while front matter is half typed, the last good list stays, and it says why', (await tab.run('document.querySelector(".list tbody").innerText')) === before && (await tab.run('document.querySelector(".outdated")?.innerText ?? ""')).includes('content/news/one.md'));
    }
    await time('and then right again', () => writeFileSync(file, good.replace(/title: .*/, `title: A title ${n}.`)), shows(`A title ${n}.`));
    if (n === 1) check('the notice goes when it is right again', !(await tab.run('document.querySelector(".outdated")')));
  }),
]);
const s = (ms) => `${(ms / 1000).toFixed(1)} s`;
for (const [way, times] of Object.entries(took)) {
  times.sort((a, b) => a - b);
  all.push(...times);
  check(`${way}: typically ${s(times[times.length >> 1])}, from ${s(times[0])} to ${s(times.at(-1))}, ${times.length} times`, times.at(-1) < LONGEST);
}
all.sort((a, b) => a - b);
console.log(`     all ${all.length}: typically ${s(all[all.length >> 1])}, 9 of 10 within ${s(all[Math.floor(all.length * 0.9)])}, longest ${s(all.at(-1))}`);
temp.remove();
process.exit(failed() ? 1 : 0);
