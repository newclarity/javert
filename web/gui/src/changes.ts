// What the editor's form holds, and what of it differs from the page.
import type { PageDetail } from '@javert/shared/types';
import type { PageChanges } from '@javert/shared/writes';

export interface FormValues {
  title: string;
  date: string;
  description: string;
  type: string;
  /** One on each line. */
  images: string;
  draft: boolean;
  archived: boolean;
  terms: Record<string, string[]>;
  /** With line feeds only, as a browser gives it. */
  body: string;
}

/** The fields of the form that are a text in the front matter. */
export const TEXT_FIELDS = ['title', 'date', 'description', 'type'] as const;

/** Front matter keys that have a field of their own in the form. */
export const OWN_FIELDS: string[] = [...TEXT_FIELDS, 'images', 'draft'];

/** Finds a key of the front matter. As in Hugo, its case does not matter. */
function findKey(page: PageDetail, name: string): string | undefined {
  return Object.keys(page.fields).find((key) => key.toLowerCase() === name);
}

function valueOf(page: PageDetail, name: string): unknown {
  const key = findKey(page, name);
  return key === undefined ? undefined : page.fields[key];
}

function asText(value: unknown): string {
  if (value === undefined || value === null) return '';
  return typeof value === 'string' ? value : JSON.stringify(value);
}

const lines = (text: string) => text.split('\n').map((line) => line.trim()).filter(Boolean);

const plain = (text: string) => text.replaceAll('\r\n', '\n').replaceAll('\r', '\n');

/**
 * Whether the form can show a field without losing anything. A list of objects
 * under `images`, for one, can only be edited in the file.
 */
export function canEdit(page: PageDetail, name: string): boolean {
  const value = valueOf(page, name);
  if (value === undefined || value === null || typeof value === 'string') return true;
  return name === 'images' && Array.isArray(value) && value.every((v) => typeof v === 'string' && !v.includes('\n'));
}

export function valuesOf(page: PageDetail): FormValues {
  const images = valueOf(page, 'images');
  return {
    title: asText(valueOf(page, 'title')),
    date: asText(valueOf(page, 'date')),
    description: asText(valueOf(page, 'description')),
    type: asText(valueOf(page, 'type')),
    images: Array.isArray(images) && canEdit(page, 'images') ? images.join('\n') : asText(images),
    draft: page.draft,
    archived: page.archived,
    terms: Object.fromEntries(Object.entries(page.terms).map(([taxonomy, terms]) => [taxonomy, terms.map((t) => t.label)])),
    body: plain(page.body),
  };
}

/** Gives a text the line ends that most lines of the original have. */
function withLineEnds(body: string, original: string): string {
  const all = original.split('\n').length - 1;
  const windows = original.split('\r\n').length - 1;
  return windows > all / 2 ? body.replaceAll('\n', '\r\n') : body;
}

/** Returns only what differs, so that a save touches nothing else; null if nothing does. */
export function changesIn(page: PageDetail, now: FormValues): PageChanges | null {
  const before = valuesOf(page);
  const changes: PageChanges = {};
  const fields: Record<string, unknown> = {};
  for (const name of TEXT_FIELDS) {
    if (canEdit(page, name) && plain(now[name]) !== plain(before[name])) fields[findKey(page, name) ?? name] = now[name].trim() === '' ? null : now[name];
  }
  if (canEdit(page, 'images') && lines(now.images).join('\n') !== lines(before.images).join('\n')) {
    const images = lines(now.images);
    const wasText = typeof valueOf(page, 'images') === 'string';
    fields[findKey(page, 'images') ?? 'images'] = images.length === 0 ? null : wasText && images.length === 1 ? images[0] : images;
  }
  // Not being a draft is what a page is without the key.
  if (now.draft !== before.draft) fields[findKey(page, 'draft') ?? 'draft'] = now.draft ? true : null;
  if (Object.keys(fields).length > 0) changes.fields = fields;
  const terms = Object.entries(now.terms).filter(([taxonomy, list]) => list.join('\n') !== (before.terms[taxonomy] ?? []).join('\n'));
  if (terms.length > 0) changes.terms = Object.fromEntries(terms);
  if (now.archived !== before.archived) changes.archived = now.archived;
  if (plain(now.body) !== before.body) changes.body = withLineEnds(plain(now.body), page.body);
  return Object.keys(changes).length > 0 ? changes : null;
}
