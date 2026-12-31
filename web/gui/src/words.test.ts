import { ApiError } from '@javert/shared/api';
import { expect, test } from 'vitest';
import { explain, whyDown } from './words';

const refusal = (code: string, details: Record<string, unknown> = {}) => new ApiError(409, code, 'The title', 'The detail.', details);

test('says which page has the address already', () => {
  expect(explain(refusal('url_taken', { path: 'content/a.md', url: '/b/', taken_by: 'content/b.md' })).more).toBe('content/b.md has /b/.');
  expect(explain(refusal('url_taken', { url: '/tags/b/', taken_by: '' })).more).toBe('A page that Hugo makes itself, such as a topic or tag page, has /tags/b/.');
  expect(explain(refusal('url_taken')).more).toBe('The detail.');
});

test('shows both addresses of a page that would move', () => {
  const { title, more } = explain(refusal('url_would_change', { refused_pages: [{ path: 'content/a.md', old_url: '/a/', new_url: '/b/' }] }));
  expect(title).toBe('The title');
  expect(more).toBe('The detail. (content/a.md: from /a/ to /b/)');
});

test('a page that Hugo would leave out is not told to be archived', () => {
  const { title, more } = explain(refusal('was_published', { refused_pages: [{ path: 'content/a.md', first_published: null, old_url: '/a/', new_url: null }] }));
  expect(title).toBe('This would take a page offline');
  expect(more).not.toContain('Archive');
  expect(explain(refusal('was_published', { refused_pages: [{ path: 'content/a.md', first_published: null, old_url: null, new_url: null }] })).more).toContain('Archive it instead.');
});

test('names the field that would take a page down, if one of them does', () => {
  const refused = refusal('was_published');
  const ahead = new Date(Date.now() + 864e5).toISOString();
  expect(whyDown(refused, { fields: { Date: ahead } })).toContain('in the future');
  expect(whyDown(refused, { fields: { expiryDate: '2020-01-01' } })).toContain('expiry date has passed');
  expect(whyDown(refused, { fields: { draft: true } })).toContain('untick Draft');
  expect(whyDown(refused, { fields: { date: '2020-01-01', title: 'x' } })).toBe('');
  expect(whyDown(refused, { body: 'x' })).toBe('');
  expect(whyDown(refusal('conflict'), { fields: { date: ahead } })).toBe('');
});

test('says when a repair is needed before trying again', () => {
  expect(explain(refusal('urls_unknown', { hugo_error: 'ERROR' })).more).toContain('repaired');
  expect(explain(refusal('urls_unknown', { hugo_error: null })).more).toBe('Try again in a moment.');
});
