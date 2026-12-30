import { expect, test } from 'vitest';
import type { HugoPage, Source } from '@javert/shared/types';
import { best, canAsk, placeOf } from './edit';

const page = (id: number | null): HugoPage => ({ language: 'en', kind: 'page', url: '/a/', made_from: 'file', file: 'content/a.md', unbuilt: '', page_id: id, term_id: null });
const found = (site: string, source: Source['source'], ...pages: HugoPage[]) => ({ site, source: { source, pages } });

test('prefers the site that has the page', () => {
  const answers = [found('a', 'other_site'), found('b', 'unknown'), found('c', 'page', page(1)), found('d', 'list', page(null))];
  expect(best(answers).map((f) => f.site)).toEqual(['c']);
  expect(best(answers.slice(0, 2)).map((f) => f.site)).toEqual(['b']);
  expect(best(answers.slice(0, 1))).toEqual([]);
  expect(best([found('a', 'page', page(1)), found('b', 'page', page(2))])).toHaveLength(2);
});

test('opens the editor, or the page that says why not', () => {
  expect(placeOf(found('a b', 'page', page(7)), 'https://x.test/')).toBe('/sites/a%20b/pages/7');
  expect(placeOf(found('a', 'page', page(7), page(8)), 'https://x.test/?a=1&b')).toBe('/sites/a/at?url=https%3A%2F%2Fx.test%2F%3Fa%3D1%26b');
  expect(placeOf(found('a', 'list', page(null)), 'https://x.test/')).toBe('/sites/a/at?url=https%3A%2F%2Fx.test%2F');
});

test('asks only about web pages', () => {
  expect(['https://a.test/', 'http://localhost:1/', 'chrome://newtab/', 'file:///a.html', 'about:blank', undefined].filter(canAsk)).toHaveLength(2);
});
