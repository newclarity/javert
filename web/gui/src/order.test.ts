import { expect, test } from 'vitest';
import { beside, moved, sameOrder, step, undoOf, type Move } from './order';

const list = (text: string) => text.split(' ').map((t) => ({ name: t.replace('*', ''), archived: t.includes('*') }));
const text = (sites: ReturnType<typeof list>) => sites.map((s) => s.name + (s.archived ? '*' : '')).join(' ');

test('moves a site', () => {
  const cases: [string, Move, string][] = [
    ['c', { before: 'a' }, 'c a b* d'],
    ['a', { before: null }, 'b* c d a'],
    ['a', { before: 'a' }, 'a b* c d'],
    ['c', { archived: true }, 'a b* c* d'],
    ['b', { archived: false, before: 'd' }, 'a c b d'],
    ['none', { before: 'a' }, 'a b* c d'],
  ];
  for (const [name, move, want] of cases) expect(text(moved(list('a b* c d'), name, move))).toBe(want);
});

test('undoes a move', () => {
  const before = list('a b* c d');
  for (const [name, move] of [['a', { before: null }], ['b', { archived: false, before: 'a' }], ['d', { archived: true }]] as [string, Move][]) {
    expect(sameOrder(moved(moved(before, name, move), name, undoOf(before, name)), before)).toBe(true);
  }
});

test('goes beside a site, in its section', () => {
  const sites = list('a x* b y* c');
  expect(text(moved(sites, 'c', beside(sites, 'c', 'a', true)))).toBe('a x* c b y*');
  expect(text(moved(sites, 'a', beside(sites, 'a', 'c', true)))).toBe('x* b y* c a');
  expect(text(moved(sites, 'a', beside(sites, 'a', 'y', false)))).toBe('x* b a* y* c');
});

test('steps over the sites of the other section', () => {
  const sites = list('a x* b y*');
  expect(text(moved(sites, 'b', step(sites, 'b', -1)!))).toBe('b a x* y*');
  expect(text(moved(sites, 'x', step(sites, 'x', 1)!))).toBe('a b y* x*');
  expect(step(sites, 'a', -1)).toBeNull();
  expect(step(sites, 'b', 1)).toBeNull();
});
