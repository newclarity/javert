import { expect, test } from 'vitest';
import { placeIn } from './place';

test('keeps the cursor at the same words', () => {
  const at = (before: string, after: string) => {
    const place = placeIn(before.replace('|', ''), after, before.indexOf('|'));
    return `${after.slice(0, place)}|${after.slice(place)}`;
  };
  expect(at('one |two', 'one two three')).toBe('one |two three');
  expect(at('one |two', 'new one two')).toBe('new one |two');
  expect(at('one two |three', 'one 2 three')).toBe('one 2 |three');
  expect(at('one t|wo three', 'one 2 three')).toBe('one |2 three');
  expect(at('one|', '')).toBe('|');
  expect(at('aa|a', 'aaaa')).toBe('aa|aa');
});
