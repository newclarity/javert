import { expect, test } from 'vitest';
import { diff, fold, type DiffLine } from './diff';

const SIGNS = { same: ' ', out: '-', in: '+' };
const shown = (before: string, after: string) => diff(before, after).map((l) => SIGNS[l.kind] + l.text);

test('lines that differ are out and in, and the others stay', () => {
  expect(shown('a\nb\nc\n', 'a\nx\nc\n')).toEqual([' a', '-b', '+x', ' c']);
  expect(shown('a\nb\nc\nd\n', 'b\nc\ne\nd\n')).toEqual(['-a', ' b', ' c', '+e', ' d']);
  expect(shown('a\na\n', 'a\n')).toEqual([' a', '-a']);
});

test('a file that is not there is an empty text, and line ends do not count', () => {
  expect(shown('', 'a\nb\n')).toEqual(['+a', '+b']);
  expect(shown('a\n', '')).toEqual(['-a']);
  expect(shown('a\r\nb', 'a\nb\n')).toEqual([' a', ' b']);
});

test('each text can be made again from the result', () => {
  const some = (seed: number) => Array.from({ length: 40 }, (_, i) => `line ${(i * seed) % 7}`);
  for (let seed = 1; seed < 12; seed++) {
    const [a, b] = [some(seed), some(seed + 3).slice(seed)];
    const lines = diff(a.join('\n'), b.join('\n'));
    const side = (not: DiffLine['kind']) => lines.filter((l) => l.kind !== not).map((l) => l.text);
    expect(side('in')).toEqual(a);
    expect(side('out')).toEqual(b);
  }
});

test('very long texts that differ all over take no time', () => {
  const long = (word: string) => Array.from({ length: 50_000 }, (_, i) => `${word} ${i}`).join('\n');
  const started = performance.now();
  expect(diff(long('a'), long('b'))).toHaveLength(100_000);
  expect(performance.now() - started).toBeLessThan(2000);
});

test('what is far from a difference is left out', () => {
  const lines = Array.from({ length: 20 }, (_, i) => String(i));
  const folded = fold(diff(lines.join('\n'), lines.with(10, 'x').join('\n')));
  expect(folded[0]).toEqual({ kind: 'gap', lines: 7 });
  expect(folded.at(-1)).toEqual({ kind: 'gap', lines: 6 });
  expect(folded).toHaveLength(10);
});
