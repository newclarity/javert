// Draws the extension's icons from the GUI's, as browsers want them in PNG.
//   node e2e/icons.mjs
import { mkdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { chrome, REPO, tempFolder } from './lib.mjs';

const temp = tempFolder();
const svg = readFileSync(join(REPO, 'web/gui/public/icon.svg'), 'utf8');
const to = join(REPO, 'web/extension/public/icon');
mkdirSync(to, { recursive: true });
const browser = await chrome(temp.dir);
for (const size of [16, 32, 48, 128]) {
  const tab = await browser.open('about:blank', { width: size, height: size });
  await tab.send('Emulation.setDeviceMetricsOverride', { width: size, height: size, deviceScaleFactor: 1, mobile: false });
  await tab.send('Emulation.setDefaultBackgroundColorOverride', { color: { r: 0, g: 0, b: 0, a: 0 } });
  await tab.run(`document.body.style.margin = 0; document.body.innerHTML = ${JSON.stringify(svg)}; document.querySelector('svg').style.display = 'block'`);
  await tab.screenshot(join(to, `${size}.png`));
}
await browser.close();
temp.remove();
process.exit();
