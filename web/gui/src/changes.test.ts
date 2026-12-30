import { expect, test } from 'vitest';
import type { PageDetail } from '@javert/shared/types';
import { markdownFor } from './markdown';
import { canEdit, changesIn, valuesOf } from './changes';

const page = (more: Partial<PageDetail> = {}): PageDetail => ({
  id: 1, path: 'content/a.md', language: 'en', kind: 'page', section: '', type: 'page', slug: 'a', title: 'A', date: null, lastmod: null,
  description: null, draft: false, archived: false, format: 'yaml', version: 'v1',
  fields: { Title: 'A', images: ['a.png', 'b.png'], weight: 3 },
  terms: { tags: [{ id: 1, slug: 'x', name: 'X', label: 'x' }], categories: [] },
  body: 'One\nTwo\n', ...more,
});

test('a page that is not edited has no changes', () => {
  for (const p of [page(), page({ body: 'One\r\nTwo\r\nmixed\n' }), page({ fields: {} }), page({ fields: { title: null, images: 'a.png', date: 5 } })]) {
    expect(changesIn(p, valuesOf(p))).toBeNull();
  }
});

test('only what was edited is sent, under the key that the file has', () => {
  const p = page();
  expect(changesIn(p, { ...valuesOf(p), title: 'B' })).toEqual({ fields: { Title: 'B' } });
  expect(changesIn(p, { ...valuesOf(p), title: '  ' })).toEqual({ fields: { Title: null } });
  expect(changesIn(p, { ...valuesOf(p), draft: true, archived: true })).toEqual({ fields: { draft: true }, archived: true });
  expect(changesIn(p, { ...valuesOf(p), terms: { tags: ['x', 'New'], categories: [] } })).toEqual({ terms: { tags: ['x', 'New'] } });
});

test('images stay a list, or a text', () => {
  const p = page();
  expect(changesIn(p, { ...valuesOf(p), images: ' a.png \n\n' })).toEqual({ fields: { images: ['a.png'] } });
  expect(changesIn(p, { ...valuesOf(p), images: '' })).toEqual({ fields: { images: null } });
  const text = page({ fields: { images: 'a.png' } });
  expect(changesIn(text, { ...valuesOf(text), images: 'b.png' })).toEqual({ fields: { images: 'b.png' } });
  const objects = page({ fields: { images: [{ src: 'a.png' }] } });
  expect(canEdit(objects, 'images')).toBe(false);
  expect(changesIn(objects, { ...valuesOf(objects), images: 'x' })).toBeNull();
});

test('the text keeps its line ends', () => {
  const p = page({ body: 'One\r\nTwo\r\n' });
  expect(valuesOf(p).body).toBe('One\nTwo\n');
  expect(changesIn(p, { ...valuesOf(p), body: 'One\nTwo\nThree\n' })).toEqual({ body: 'One\r\nTwo\r\nThree\r\n' });
  expect(changesIn(page(), { ...valuesOf(page()), body: 'One\n' })).toEqual({ body: 'One\n' });
});

test('writes Markdown for files', () => {
  expect(markdownFor('my_cone (1).png', 'image/png')).toBe('![my cone (1)](my_cone%20%281%29.png)');
  expect(markdownFor('more/a#b.pdf', 'application/pdf')).toBe('[a#b](more/a%23b.pdf)');
});
