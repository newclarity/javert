import { expect, test, vi } from 'vitest';

vi.stubGlobal('location', { origin: 'http://127.0.0.1' });
vi.stubGlobal('BroadcastChannel', class { postMessage() {} });
const { isDue } = await import('./remote');

const minutes = (n: number) => n * 60_000;
const at = (state: string) => ({ at: 0, newer: { state } as never });

test('it looks by itself every 10 minutes at most', () => {
  expect(isDue(null, 0)).toBe(true);
  expect(isDue(at('up_to_date'), minutes(9))).toBe(false);
  expect(isDue(at('behind'), minutes(10))).toBe(true);
});

test('after no answer, it waits for a day', () => {
  expect(isDue(at('unknown'), minutes(60))).toBe(false);
  expect(isDue(at('unknown'), minutes(24 * 60))).toBe(true);
});

test('a clock that was put back is no reason to wait', () => {
  expect(isDue({ at: 5, newer: { state: 'unknown' } as never }, 4)).toBe(true);
});
