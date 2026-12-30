// Opens a Chrome window to try Javert in, on copies of sites. Everything is in
// a temporary folder, which is deleted at the end.
//   node e2e/try.mjs [folder of a Hugo site]...
// Without a folder it takes copies of the test sites.
import { cpSync, existsSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { chrome, copySites, javert, makeSite, REPO, tempFolder } from './lib.mjs';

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
  process.exit();
};
process.on('SIGINT', end);
process.on('SIGTERM', end);
try {
  const from = process.argv.slice(2).map((dir) => resolve(dir));
  let sites = from.map((dir) => {
    const to = join(temp.dir, 'sites', basename(dir));
    cpSync(dir, to, { recursive: true, filter: (path) => !/\/(\.git|node_modules|public|resources)$/.test(path) });
    return { name: basename(dir), dir: to };
  });
  if (sites.length === 0) sites = copySites(join(temp.dir, 'sites'));
  if (sites.length === 0) {
    sites = [{ name: 'example', dir: makeSite(join(temp.dir, 'sites/example'), {
      'hugo.yaml': 'baseURL: https://example.com/\ntitle: Example\n',
      'content/hello.md': '---\ntitle: Hello\ndate: 2026-01-31\ntags: [First]\n---\nA post to try.\n',
    }) }];
  }
  for (const s of sites) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  browser = await chrome(temp.dir, { headless: false });
  await browser.loadExtension(built);
  browser.gone.then(end);
  const showCode = () => console.log(`\nThe code to pair with is  ${j.code()}\nPress Enter for a new one, or Ctrl+C to end.`);
  console.log(`Copies of ${sites.map((s) => s.name).join(', ')} are in ${join(temp.dir, 'sites')}.`);
  console.log('A Chrome window with an empty profile is open. Type the code on its Javert page.');
  showCode();
  createInterface({ input: process.stdin }).on('line', showCode).on('close', () => process.stdin.isTTY && end());
} catch (e) {
  console.error(e);
  await end();
}
