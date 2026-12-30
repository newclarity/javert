import { sitePath } from '@javert/shared/api';
import type { Part, Term } from '@javert/shared/types';
import { api } from './session';

/** Gets a whole list, a part at a time. */
export async function getAll<T>(path: string, query: Record<string, string>, signal: AbortSignal): Promise<T[]> {
  const items: T[] = [];
  for (;;) {
    const part = await api.get<Part<T>>(path, { ...query, limit: 500, offset: items.length }, signal);
    items.push(...part.items);
    if (items.length >= part.total || part.items.length === 0) return items;
  }
}

export const allTerms = (site: string, signal: AbortSignal) => getAll<Term>(sitePath(site, '/terms'), { sort: 'name' }, signal);
