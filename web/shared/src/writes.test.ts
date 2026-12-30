import { expect, test } from 'vitest';
import { ApiError } from './api';
import { doubtOf, isGoing, movedOf, runInTheWay, yesTo, type Publication } from './writes';

const refusal = (code: string, details: Record<string, unknown>) => new ApiError(409, code, '', '', details);

test('a yes to publishing has all that was asked, and nothing else', () => {
  const page = { path: 'content/a.md', url: null, title: null, reason: 'draft', published: 'yes' };
  const all = doubtOf(refusal('needs_confirmation', {
    pages: [page], commits: [{ id: 'c1' }], incomplete: 'why', problems: [{ id: 'p1', check: 'new-one', path: null, url: null, message: 'm' }],
  }));
  expect(yesTo(all!)).toEqual({ confirm_removed: ['content/a.md'], confirm_commits: ['c1'], confirm_incomplete: true, confirm_problems: ['p1'] });
  // An earlier version of the service has no problems.
  expect(yesTo(doubtOf(refusal('needs_confirmation', { pages: [page], commits: [], incomplete: null }))!)).toEqual({ confirm_removed: ['content/a.md'] });
  expect(doubtOf(refusal('already_publishing', { id: 'r1' }))).toBeNull();
  expect(doubtOf(new Error('x'))).toBeNull();
});

test('a run in the way is shown if it is known', () => {
  expect(runInTheWay(refusal('already_publishing', { id: 'r1' }))).toBe('r1');
  expect(runInTheWay(refusal('already_publishing', { id: null }))).toBeNull();
  expect(runInTheWay(refusal('conflict', { id: 'r1' }))).toBeNull();
});

test('asks on while the host is building, if Javert looks', () => {
  const run = (more: Partial<Publication>) => ({ state: 'done', ...more }) as Publication;
  expect([run({ state: 'running' }), run({ live_check: 'waiting' })].every(isGoing)).toBe(true);
  expect([run({}), run({ live_check: 'none' }), run({ live_check: 'seen' }), run({ live_check: 'unconfirmed' }), run({ state: 'failed' })].some(isGoing)).toBe(false);
});

test('reads the addresses that would move, also if some are missing', () => {
  expect(movedOf(refusal('url_would_change', { refused_pages: [{ path: 'content/a.md', old_url: '/a/', new_url: '/b/' }, { path: 'content/c.md', old_url: null }] }))).toEqual([
    { path: 'content/a.md', from: '/a/', to: '/b/' },
    { path: 'content/c.md', from: '', to: '' },
  ]);
  expect(movedOf(refusal('url_would_change', {}))).toEqual([]);
  expect(movedOf(refusal('was_published', { refused_pages: [{ path: 'content/a.md' }] }))).toBeNull();
});
