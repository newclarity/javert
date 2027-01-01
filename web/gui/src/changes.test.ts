import { expect, test } from 'vitest';
import type { PageDetail } from '@javert/shared/types';
import { markdownFor } from './markdown';
import { canEdit, changesIn, isTaken, rebase, valuesOf, wholePage, wrongIn, type OtherField } from './changes';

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

test('slug, weight and expiry date keep their kind', () => {
  const p = page();
  const now = valuesOf(p);
  expect([now.slug, now.weight, now.expiryDate]).toEqual(['', '3', '']);
  expect(changesIn(p, { ...now, slug: 'new', weight: '10', expiryDate: '2030-01-01' })).toEqual({ fields: { slug: 'new', weight: 10, expiryDate: '2030-01-01' } });
  expect(changesIn(p, { ...now, weight: ' ' })).toEqual({ fields: { weight: null } });
  expect(changesIn(page({ fields: { Weight: '3' } }), { ...valuesOf(page({ fields: { Weight: '3' } })), weight: '4' })).toEqual({ fields: { Weight: '4' } });
  expect(wrongIn(p, { ...now, weight: '1.5' })).toContain('whole number');
  expect(wrongIn(p, { ...now, expiryDate: 'soon' })).toContain('must be a date');
  expect(changesIn(p, { ...now, weight: 'x' })).toBeNull();
  // What is odd in the file already does not keep the rest from being saved.
  const odd = page({ fields: { expiryDate: 'never' } });
  expect(wrongIn(odd, valuesOf(odd))).toBe('');
});

const mixed = () => page({ fields: { title: 'A', rating: 5, half: 1.5, toc: false, when: '2025-01-02', made: '2025-01-02T03:04:05Z', by: 'Me', links: ['a', 'b'], nothing: null,
  deep: { a: 1 }, numbers: [1, 2], blank: ['', 'x'], big: 1e300, huge: 9007199254740993 } });
const edit = (fields: OtherField[], key: string, text: string) => fields.map((f) => (f.key === key ? { ...f, text } : f));

test('other fields are shown by their kind, and only simple ones can be edited', () => {
  const { others } = valuesOf(mixed());
  expect(Object.fromEntries(others.map((f) => [f.key, f.kind]))).toEqual({ rating: 'number', half: 'number', toc: 'yes-no', when: 'date', made: 'date', by: 'text',
    links: 'list', nothing: 'text', deep: 'nested', numbers: 'nested', blank: 'nested', big: 'nested', huge: 'nested' });
});

test('other fields keep their kind, and those not touched are not sent', () => {
  const p = mixed();
  const now = valuesOf(p);
  const after = (others: OtherField[]) => changesIn(p, { ...now, others });
  expect(after(now.others)).toBeNull();
  expect(after(edit(now.others, 'rating', '7'))).toEqual({ fields: { rating: 7 } });
  expect(after(edit(now.others, 'toc', 'true'))).toEqual({ fields: { toc: true } });
  expect(after(edit(now.others, 'when', '2026-02-03'))).toEqual({ fields: { when: '2026-02-03' } });
  expect(after(edit(now.others, 'by', ''))).toEqual({ fields: { by: '' } });
  expect(after(edit(now.others, 'links', 'a\n\n c, d \n'))).toEqual({ fields: { links: ['a', 'c, d'] } });
  expect(after(now.others.filter((f) => f.key !== 'deep'))).toEqual({ fields: { deep: null } });
  expect(after([...now.others, { key: 'new', kind: 'list', text: '' }])).toEqual({ fields: { new: [] } });
  expect(wrongIn(p, { ...now, others: edit(now.others, 'rating', 'many') })).toContain('“rating” must be a number');
  expect(wrongIn(p, { ...now, others: edit(now.others, 'when', 'soon') })).toContain('“when” must be a date');
});

test('a new field may not have a name that is in use', () => {
  const p = mixed();
  const { others } = valuesOf(p);
  expect(['Title', 'ExpiryDate', 'tags', 'Archived', 'RATING', ' by '].every((key) => isTaken(p, others, key))).toBe(true);
  expect(isTaken(p, others, 'other')).toBe(false);
});

test('after a save the form has what was added elsewhere, and keeps what was edited since', () => {
  const p = mixed();
  const sent = edit(valuesOf(p).others, 'rating', '7');
  const saved = page({ fields: { ...p.fields, rating: 7, by: 'Them', aliases: ['/old/'] } });
  const now = [...edit(sent, 'half', '2.5').filter((f) => f.key !== 'links'), { key: 'late', kind: 'text', text: 'x' } as OtherField];
  const after = Object.fromEntries(rebase(now, sent, saved).map((f) => [f.key, f.text]));
  expect(after).toMatchObject({ rating: '7', by: 'Them', aliases: '/old/', half: '2.5', late: 'x' });
  expect(after.links).toBeUndefined();
  expect(rebase(sent, sent, saved)).toEqual(valuesOf(saved).others);
});

test('writes Markdown for files', () => {
  expect(markdownFor('my_cone (1).png', 'image/png')).toBe('![my cone (1)](my_cone%20%281%29.png)');
  expect(markdownFor('more/a#b.pdf', 'application/pdf')).toBe('[a#b](more/a%23b.pdf)');
});

test('makes a page again whole, with what was typed', () => {
  const p = page();
  const made = wholePage(p, { ...valuesOf(p), body: 'Mine\n', description: 'New', images: '' });
  expect(made).toEqual({ path: 'content/a.md', format: 'yaml', fields: { Title: 'A', weight: 3, description: 'New', draft: false }, terms: { tags: ['x'] }, archived: false, body: 'Mine\n' });
  const draft = page({ draft: true, fields: { title: 'A', Draft: true } });
  expect(wholePage(draft, valuesOf(draft)).fields).toEqual({ title: 'A', Draft: true });
});
