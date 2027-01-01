import { expect, test } from 'vitest';
import { ApiError, type Api } from '@javert/shared/api';
import type { HugoPage, Source } from '@javert/shared/types';
import { best, canAsk, find, placeOf } from './edit';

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

test('says what Hugo said, unless another site has the page', async () => {
  const asked: string[] = [];
  const api = (sites: Record<string, Source | string>) =>
    ({
      get: async (path: string) => {
        asked.push(path);
        if (path === '/sites') return { items: Object.keys(sites).map((name) => ({ name, state: 'ready' })) };
        const answer = sites[path.split('/')[2]!]!;
        if (typeof answer === 'string') throw new ApiError(503, 'urls_unknown', '', '', { hugo_error: answer });
        return answer;
      },
    }) as unknown as Api;
  const other: Source = { source: 'other_site', pages: [] };
  await expect(find(api({ a: other, b: 'ERROR one\nERROR two' }), 'https://x.test/')).rejects.toMatchObject({ code: 'urls_unknown', detail: expect.stringContaining('b:\nERROR one\nERROR two') });
  // Asking again would not change it.
  expect(asked).toHaveLength(3);
  expect(await find(api({ a: { source: 'page', pages: [page(1)] }, b: 'ERROR' }), 'https://x.test/')).toHaveLength(1);
});

test('wakes archived sites only if no other has the page', async () => {
  const asked: string[] = [];
  const api = (sites: Record<string, [state: string, source: Source['source']]>) =>
    ({
      get: async (path: string) => {
        if (path === '/sites') return { items: Object.entries(sites).map(([name, [state]]) => ({ name, state })) };
        const name = path.split('/')[2]!;
        asked.push(name);
        return { source: sites[name]![1], pages: [page(1)] };
      },
    }) as unknown as Api;
  const sitesOf = async (sites: Parameters<typeof api>[0]) => (await find(api(sites), 'https://x.test/')).map((f) => f.site);
  expect(await sitesOf({ a: ['ready', 'page'], old: ['asleep', 'page'] })).toEqual(['a']);
  expect(asked).toEqual(['a']);
  expect(await sitesOf({ a: ['ready', 'other_site'], old: ['asleep', 'page'] })).toEqual(['old']);
  expect(await sitesOf({ a: ['ready', 'unknown'], old: ['asleep', 'page'] })).toEqual(['old']);
  expect(await sitesOf({ a: ['ready', 'unknown'], old: ['asleep', 'unknown'] })).toEqual(['a']);
  expect(await sitesOf({ old: ['asleep', 'page'] })).toEqual(['old']);
  await expect(sitesOf({ a: ['ready', 'other_site'], old: ['asleep', 'other_site'] })).rejects.toMatchObject({ code: 'no_site' });
});
