import { expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import { readRequests } from './features';
import { day, taxonomyLabel } from './labels';
import { linkTo, parseRoute } from './route';

test('reads the requests from the real document', () => {
  const found = readRequests(readFileSync(new URL('../../../api/v1/openapi.yaml', import.meta.url), 'utf8'));
  expect(found).toContain('GET /sites/{site}/pages/{id}');
  expect(found).toContain('DELETE /pairings/{id}');
  expect(found).not.toContain('GET /nothing');
  expect(readRequests('')).toEqual(new Set());
});

test('links lead back to what they were made from', () => {
  const link = linkTo(['sites', 'a b/ü.com', 'pages', 7], { q: 'x & y', type: '', offset: undefined });
  const route = parseRoute(link);
  expect(route.parts).toEqual(['sites', 'a b/ü.com', 'pages', '7']);
  expect([...route.query]).toEqual([['q', 'x & y']]);
  expect(parseRoute('').parts).toEqual([]);
  expect(parseRoute('#/%zz').parts).toEqual(['%zz']);
});

test('says topics, not categories', () => {
  expect(taxonomyLabel('categories')).toBe('Topics');
  expect(taxonomyLabel('categories', ['categories', 'topics'])).not.toBe(taxonomyLabel('topics', ['categories', 'topics']));
  expect(taxonomyLabel('how-to_guides')).toBe('How to guides');
});

test('shows days as the file has them', () => {
  expect(day('2024-01-02T23:30:00-05:00')).toBe('2024-01-02');
  expect(day('soon')).toBe('soon');
  expect(day(null)).toBe('');
});
