// Opens a Chrome window to try Javert in, on copies of sites. Everything is in
// a temporary folder, which is deleted at the end. That goes for Publish too: a
// copy can only push to a repository in that folder.
//   node e2e/try.mjs [folder of a Hugo site]...
// Without a folder it takes copies of the test sites.
import { existsSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { chrome, copySites, javert, makeSite, REPO, sleep, tempFolder } from './lib.mjs';
import { copySite, gitIn, makeRepository } from './safe-copy.mjs';

const built = join(REPO, 'web/extension/.output/chrome-mv3');
if (!existsSync(built)) {
  console.error('Build the extension first, with: just extension');
  process.exit(1);
}
const temp = tempFolder();
const j = javert(temp.dir);
let browser;
let ending = false;
const end = async () => {
  if (ending) return;
  ending = true;
  console.log('\nClosing, and deleting the copies…');
  await browser?.close();
  await j.stop();
  temp.remove();
  process.exit(process.exitCode);
};
process.on('SIGINT', end);
process.on('SIGTERM', end);
try {
  const from = process.argv.slice(2).map((dir) => resolve(dir));
  // Two sites can be in folders with the same name.
  let sites = from.map((dir, i) => copySite(temp.dir, dir, from.findIndex((d) => basename(d) === basename(dir)) === i ? basename(dir) : `${basename(dir)}-${i + 1}`));
  if (sites.length === 0) sites = copySites(temp.dir);
  if (sites.length === 0) {
    const dir = makeSite(join(temp.dir, 'sites/example'), {
      'hugo.yaml': 'baseURL: https://example.com/\ntitle: Example\n',
      'content/hello.md': '---\ntitle: Hello\ndate: 2026-01-31\ntags: [First]\n---\nA post to try.\n',
    });
    makeRepository(temp.dir, dir);
    sites = [{ name: 'example', dir }];
  }
  // safety.mjs checks with this that a copy which is not safe is refused.
  if (process.env.JAVERT_TEST_SPOIL) gitIn(temp.dir, sites[0].dir, 'remote', 'add', 'other', process.env.JAVERT_TEST_SPOIL);
  // This refuses a copy from which anything could reach the real site.
  for (const s of sites) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const showCode = () => {
    console.log();
    j.showCode();
    console.log('\nPress Enter for a new code, or Ctrl+C to end.');
  };
  console.log(`Copies of ${sites.map((s) => s.name).join(', ')} are in ${join(temp.dir, 'sites')}.`);
  console.log('Publish is safe to try: each copy pushes only to a repository in the same folder, and Javert does not look at the live site.');
  showCode();
  console.log('\nA Chrome window with an empty profile opens in 3 seconds, on the page that asks for the code.');
  // The window covers the code, so there is time to see it first.
  await sleep(3000);
  if (!ending) {
    browser = await chrome(temp.dir, { headless: false });
    await browser.loadExtension(built);
    browser.gone.then(end);
  }
  createInterface({ input: process.stdin }).on('line', showCode).on('close', () => process.stdin.isTTY && end());
} catch (e) {
  console.error(e.message);
  process.exitCode = 1;
  await end();
}
