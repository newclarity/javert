import { expect, test } from 'vitest';
import { browserName } from './browser-name';

const chrome = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36';

test('names the browser', () => {
  expect(browserName(chrome)).toBe('Chrome on macOS');
  expect(browserName(`${chrome} Edg/159.0.0.0`)).toBe('Edge on macOS');
  expect(browserName(chrome, [{ brand: 'Chromium' }, { brand: 'Brave' }])).toBe('Brave on macOS');
  expect(browserName('Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0')).toBe('Firefox on Linux');
  expect(browserName('')).toBe('Browser');
});
