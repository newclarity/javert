// What the editor's form holds, and what of it differs from the page.
import type { PageDetail } from '@javert/shared/types';
import type { NewPage, PageChanges } from '@javert/shared/writes';

export interface FormValues {
  title: string;
  date: string;
  description: string;
  type: string;
  slug: string;
  weight: string;
  expiryDate: string;
  /** One on each line. */
  images: string;
  draft: boolean;
  archived: boolean;
  terms: Record<string, string[]>;
  /** The rest of the front matter, in the order of the file. */
  others: OtherField[];
  /** With line feeds only, as a browser gives it. */
  body: string;
}

/** What kind of value a field has. One that is nested can only be edited in the file. */
export type FieldKind = 'text' | 'number' | 'yes-no' | 'date' | 'list' | 'nested';

export interface OtherField {
  key: string;
  kind: FieldKind;
  /** The value as the form shows it: a list has one item on each line, and yes or no is true or false. */
  text: string;
}

/** The fields of the form that are a text in the front matter. */
export const TEXT_FIELDS = ['title', 'date', 'description', 'type', 'slug', 'expiryDate'] as const;

/** Front matter keys that have a field of their own in the form. */
export const OWN_FIELDS: string[] = [...TEXT_FIELDS, 'weight', 'images', 'draft'].map((name) => name.toLowerCase());

/** Finds a key of the front matter. As in Hugo, its case does not matter. */
function findKey(page: PageDetail, name: string): string | undefined {
  return Object.keys(page.fields).find((key) => key.toLowerCase() === name.toLowerCase());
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

const DATE = /^\d{4}-\d\d-\d\d([Tt ]\d\d:\d\d.*)?$/;
const isDate = (text: string) => DATE.test(text) && !Number.isNaN(Date.parse(text.slice(0, 10)));
const NUMBER = /^-?\d+(\.\d+)?$/;
/** Whether a value is a number that a browser can hold exactly. */
const isNumber = (value: unknown) => typeof value === 'number' && (!Number.isInteger(value) || Number.isSafeInteger(value));

function kindOf(value: unknown): FieldKind {
  if (value === null) return 'text';
  if (typeof value === 'string') return isDate(value) ? 'date' : 'text';
  if (typeof value === 'boolean') return 'yes-no';
  if (isNumber(value) && NUMBER.test(String(value))) return 'number';
  if (Array.isArray(value) && value.every((v) => typeof v === 'string' && v !== '' && v === v.trim() && !/[\r\n]/.test(v))) return 'list';
  return 'nested';
}

function otherField(key: string, value: unknown): OtherField {
  const kind = kindOf(value);
  return { key, kind, text: kind === 'list' ? (value as string[]).join('\n') : plain(asText(value)) };
}

/** Returns the value that a field stands for, or undefined if it stands for none. */
function valueFor({ kind, text }: OtherField): unknown {
  switch (kind) {
    case 'number':
      return NUMBER.test(text.trim()) ? Number(text) : undefined;
    case 'yes-no':
      return text === 'true';
    case 'date':
      return isDate(text.trim()) ? text.trim() : undefined;
    case 'list':
      return lines(text);
    case 'nested':
      return undefined;
    default:
      return text;
  }
}

/** Whether a key is one that a new field may not have, since it has a place of its own. */
export function isTaken(page: PageDetail, others: OtherField[], key: string): boolean {
  const name = key.trim().toLowerCase();
  return [...OWN_FIELDS, 'archived', ...Object.keys(page.terms), ...others.map((f) => f.key)].some((other) => other.toLowerCase() === name);
}

/** Says what in the form cannot be saved, or returns ''. What was not changed is never wrong. */
export function wrongIn(page: PageDetail, now: FormValues): string {
  const before = valuesOf(page);
  if (canEdit(page, 'weight') && now.weight.trim() !== before.weight && now.weight.trim() !== '' && !/^-?\d+$/.test(now.weight.trim())) return 'The weight must be a whole number.';
  if (now.expiryDate.trim() !== before.expiryDate && now.expiryDate.trim() !== '' && !isDate(now.expiryDate.trim())) return 'The expiry date must be a date, such as 2026-01-31.';
  for (const field of now.others) {
    const old = before.others.find((f) => f.key === field.key);
    if (field.kind === 'nested' || (old?.kind === field.kind && old.text === field.text) || valueFor(field) !== undefined) continue;
    return `“${field.key}” must be a ${field.kind === 'number' ? 'number' : 'date, such as 2026-01-31'}.`;
  }
  return '';
}

/**
 * Brings what is in the form up to date after a save: what the user did not
 * edit since it was sent is as the page has it now, such as a redirect that the
 * save added.
 */
export function rebase(now: OtherField[], sent: OtherField[], saved: PageDetail): OtherField[] {
  const find = (list: OtherField[], key: string) => list.find((f) => f.key === key);
  const same = (a: OtherField, b: OtherField | undefined) => a.kind === b?.kind && a.text === b.text;
  const kept = valuesOf(saved).others.flatMap((f) => {
    const mine = find(now, f.key);
    if (!mine) return find(sent, f.key) ? [] : [f];
    return [same(mine, find(sent, f.key)) ? f : mine];
  });
  return [...kept, ...now.filter((f) => !find(kept, f.key) && !same(f, find(sent, f.key)))];
}

/**
 * Whether the form can show a field without losing anything. A list of objects
 * under `images`, for one, can only be edited in the file.
 */
export function canEdit(page: PageDetail, name: string): boolean {
  const value = valueOf(page, name);
  if (value === undefined || value === null || typeof value === 'string') return true;
  if (name === 'weight') return isNumber(value);
  return name === 'images' && Array.isArray(value) && value.every((v) => typeof v === 'string' && !v.includes('\n'));
}

export function valuesOf(page: PageDetail): FormValues {
  const images = valueOf(page, 'images');
  return {
    title: asText(valueOf(page, 'title')),
    date: asText(valueOf(page, 'date')),
    description: asText(valueOf(page, 'description')),
    type: asText(valueOf(page, 'type')),
    slug: asText(valueOf(page, 'slug')),
    weight: asText(valueOf(page, 'weight')),
    expiryDate: asText(valueOf(page, 'expiryDate')),
    images: Array.isArray(images) && canEdit(page, 'images') ? images.join('\n') : asText(images),
    draft: page.draft,
    archived: page.archived,
    terms: Object.fromEntries(Object.entries(page.terms).map(([taxonomy, terms]) => [taxonomy, terms.map((t) => t.label)])),
    others: Object.entries(page.fields).filter(([key]) => !OWN_FIELDS.includes(key.toLowerCase())).map(([key, value]) => otherField(key, value)),
    body: plain(page.body),
  };
}

/** All of a page with what is in the form, to make it again after its file was deleted. */
export function wholePage(page: PageDetail, now: FormValues): NewPage {
  const changes = changesIn(page, now);
  const fields = Object.fromEntries(Object.entries({ ...page.fields, ...changes?.fields }).filter(([, value]) => value !== null));
  // Without the key a new page would be a draft.
  if (!now.draft) fields[findKey(page, 'draft') ?? 'draft'] = false;
  return {
    path: page.path,
    ...(page.format && { format: page.format }),
    fields,
    terms: Object.fromEntries(Object.entries(now.terms).filter(([, list]) => list.length > 0)),
    archived: now.archived,
    body: changes?.body ?? page.body,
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
  const weight = now.weight.trim();
  if (canEdit(page, 'weight') && weight !== before.weight && (weight === '' || /^-?\d+$/.test(weight))) {
    const wasText = typeof valueOf(page, 'weight') === 'string';
    fields[findKey(page, 'weight') ?? 'weight'] = weight === '' ? null : wasText ? weight : Number(weight);
  }
  for (const field of now.others) {
    const old = before.others.find((f) => f.key === field.key);
    const value = old && old.kind === field.kind && old.text === field.text ? undefined : valueFor(field);
    if (value !== undefined) fields[field.key] = value;
  }
  for (const { key } of before.others) if (!now.others.some((f) => f.key === key)) fields[key] = null;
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
