// Opens a Chrome window to try Javert in, on copies of sites. Everything is in
// a temporary folder, which is deleted at the end. That goes for Publish too: a
// copy can only push to a repository in that folder.
//   node e2e/try.mjs [folder of a Hugo site]...
// Without a folder it takes copies of the test sites.
import { spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { existsSync, readFileSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { chrome, copySites, javert, makeSite, REPO, tempFolder } from './lib.mjs';
import { copySite, gitIn, giveStaging, makeRepository } from './safe-copy.mjs';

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
/** Waits for one key, without Enter. Returns what it sent. */
const anyKey = async () => {
  process.stdin.setRawMode(true);
  const [key] = await once(process.stdin, 'data');
  process.stdin.setRawMode(false);
  process.stdin.pause();
  return key.toString();
};
// However this ends, the terminal is as it was.
process.on('exit', () => process.stdin.isTTY && process.stdin.setRawMode(false));

/** The programs that put text on the clipboard, as in internal/clipboard. */
const COPY = { darwin: [['pbcopy']], win32: [['clip.exe']] }[process.platform] ?? [['wl-copy'], ['xclip', '-selection', 'clipboard'], ['xsel', '--clipboard', '--input']];
const copy = (text) => {
  for (const [program, ...args] of COPY) {
    const { error, status } = spawnSync(program, args, { input: text, stdio: ['pipe', 'ignore', 'ignore'], timeout: 2000 });
    if (error?.code !== 'ENOENT') return status === 0;
  }
  return false;
};
/** Shows a new code last, where it is seen. */
const showCode = (copied, failed) => {
  const { isTTY } = process.stdout;
  const bold = isTTY && !process.env.NO_COLOR && process.env.TERM !== 'dumb';
  const code = j.code();
  // Without a terminal nobody is there, and the clipboard is the user's.
  console.log(`${isTTY && copy(code) ? copied : failed}\n\n    ${bold ? `\x1b[1m${code}\x1b[0m` : code}\n`);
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
  // An earlier version of the service refuses the setting.
  if (/^ {2}\/sites\/\{site\}\/staging:/m.test(readFileSync(join(REPO, 'api/v1/openapi.yaml'), 'utf8'))) for (const s of sites) giveStaging(temp.dir, s.dir);
  // safety.mjs checks with this that a copy which is not safe is refused.
  if (process.env.JAVERT_TEST_SPOIL) gitIn(temp.dir, sites[0].dir, 'remote', 'add', 'other', process.env.JAVERT_TEST_SPOIL);
  // This refuses a copy from which anything could reach the real site.
  for (const s of sites) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  console.log(`${sites.length === 1 ? 'A copy of 1 site is' : `Copies of ${sites.length} sites are`} in ${join(temp.dir, 'sites')}`);
  console.log('Publish is safe to try: it can\'t reach your real sites.\n');
  showCode('Your pairing code is on the clipboard. Paste it in the page that opens.', 'Type this pairing code in the page that opens.');
  if (process.stdin.isTTY) {
    console.log('Press any key to open Chrome');
    // Ctrl+C is a key too now.
    if ((await anyKey()) === '\x03') await end();
  }
  if (!ending) {
    browser = await chrome(temp.dir, { headless: false });
    await browser.loadExtension(built);
    browser.gone.then(end);
    console.log('\nPress Enter for a new code, or Ctrl+C to end.');
    createInterface({ input: process.stdin })
      .on('line', () => showCode('Your new pairing code is on the clipboard.', 'Type this pairing code.'))
      .on('close', () => process.stdin.isTTY && end());
  }
} catch (e) {
  console.error(e.message);
  process.exitCode = 1;
  await end();
}
