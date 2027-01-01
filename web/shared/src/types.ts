// What the service's replies hold. api/v1/openapi.yaml describes them; only
// what the programs here use is repeated.

export interface List<T> {
  items: T[];
}

/** One part of a list; total counts all parts. */
export interface Part<T> extends List<T> {
  total: number;
}

export type State = 'asleep' | 'loading' | 'ready' | 'failed';

export interface SiteSummary {
  name: string;
  /** Whether the user put it aside in Javert. That says nothing about its pages. */
  archived: boolean;
  state: State;
  title: string | null;
  base_url: string | null;
  posts: number | null;
  pages: number | null;
  /** How many things about it need a look. */
  problems: number;
  /** Only there if it was asked for. */
  thumbnail?: { state: 'making' | 'ready' | 'unavailable'; version: string | null };
}

/** What the user chose about how the GUI looks. The service keeps it. */
export interface Display {
  sites_view: 'list' | 'cards';
  active_open: boolean;
  archived_open: boolean;
}

export interface Taxonomy {
  language: string;
  name: string;
  singular: string;
  terms: number;
}

/** The optional members are there once the site is ready. */
export interface Site {
  name: string;
  state: State;
  load_error: string;
  unsaved_edits: boolean;
  title?: string;
  base_url?: string;
  languages?: { name: string; default: boolean }[];
  taxonomies?: Taxonomy[];
  revision?: string;
  /** Changes with anything that the service says of the site. Null if it does not say. Only the GUI sets it. */
  version?: string | null;
  warnings?: string[];
  problems?: { path: string; message: string }[];
  urls_error?: string;
}

export interface Page {
  id: number;
  path: string;
  language: string;
  kind: string;
  section: string;
  type: string;
  slug: string;
  title: string | null;
  date: string | null;
  lastmod: string | null;
  description: string | null;
  draft: boolean;
  archived: boolean;
}

export interface PageTerm {
  id: number;
  slug: string;
  name: string;
  label: string;
}

export interface PageDetail extends Page {
  format: string;
  version: string;
  fields: Record<string, unknown>;
  terms: Record<string, PageTerm[]>;
  body: string;
}

export interface Term {
  id: number;
  language: string;
  taxonomy: string;
  slug: string;
  name: string;
  url: string | null;
  same_url: number;
  current_pages: number;
  archived_pages: number;
}

/** How many pages have something, such as a type. */
export interface Counted {
  current_pages: number;
  archived_pages: number;
}

export interface TypeCount extends Counted {
  type: string;
}

export interface SectionCount extends Counted {
  section: string;
}

/** What a code is traded for. It is given only once. */
export interface Granted {
  id: string;
  token: string;
  secret: string;
}

/** What is known about the page at an address. api/v1/openapi.yaml says what each means. */
export interface Source {
  source: 'page' | 'list' | 'generated' | 'elsewhere' | 'file' | 'unknown' | 'other_site';
  pages: HugoPage[];
}

export interface HugoPage {
  language: string;
  kind: string;
  url: string | null;
  made_from: 'file' | 'generated' | 'automatic';
  file: string | null;
  unbuilt: string;
  page_id: number | null;
  term_id: number | null;
}

/** How a check of the links to other sites is going, and what the last one found. */
export interface DeadLinks extends Part<DeadLink> {
  state: 'never' | 'running' | 'done' | 'failed';
  /** When the last whole check ended. */
  finished: string | null;
  error: string | null;
  /** 0 until Hugo has built the site. */
  links_total: number;
  links_checked: number;
}

export interface DeadLink {
  url: string;
  reason: string;
  since: string;
  /** Some of the pages that have the link. */
  pages: { id: number | null; path: string | null; url: string; title: string | null }[];
  pages_total: number;
}
