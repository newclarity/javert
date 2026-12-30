// The requests that change a site, and their replies.
//
// Plans, changes and publications are not in api/v1/openapi.yaml yet.
// What is here was agreed with those who build them, or is marked as assumed.
// Once the document has them, it is right and this file has to follow. Nothing
// outside this file, and the mock of the tests, knows the shapes.
import type { PageDetail, Part } from './types';
import { ApiError, sitePath, type Api, type Reply } from './api';

/** What changes in a page; what is left out stays as it is. */
export interface PageChanges {
  /** Front matter keys. null takes one out. */
  fields?: Record<string, unknown>;
  /** The whole list of a taxonomy, as the page writes its terms. */
  terms?: Record<string, string[]>;
  archived?: boolean;
  body?: string;
}

/** A page starts as a draft, unless its fields say otherwise. */
export interface NewPage extends PageChanges {
  /** The folder it goes in. Without it, that is the top. */
  section?: string;
  /** Without it, the service makes one from the title. */
  slug?: string;
  language?: string;
}

/** The id in the history of what a request changed, to undo it with. */
export interface Changed {
  change: number;
}

/** A file in the page's folder. */
export interface PageFile {
  name: string;
  size: number;
  content_type: string;
  etag: string;
}

/** The preview of what is typed but not saved. */
export interface Draft {
  /** Where the last preview is that Hugo could make. */
  url: string | null;
  /** Which text the service got last. A later one is higher, but can skip some. */
  revision: number;
  /** Which text is at url. */
  shown_revision: number | null;
  up_to_date: boolean;
  error: string | null;
  /** Which text the error is about. */
  error_revision: number | null;
}

/** Whether Hugo is done with a text: it is shown, or cannot be. */
export function isDone(draft: Draft, revision: number): boolean {
  return (draft.shown_revision ?? -1) >= revision || (draft.error_revision ?? -1) >= revision;
}

export interface Publication {
  id: string;
  state: 'running' | 'done' | 'failed';
  output: string;
  /** Assumed. True only if the new pages can be seen: the host may still be building. */
  live?: boolean;
}

/** A live page that publishing would take away. */
export interface VanishingPage {
  path: string;
  url: string | null;
  title: string | null;
  reason: 'deleted' | 'draft';
  published: 'yes' | 'unknown';
}

/** Assumed. A commit that Javert did not make, and that would go live too. */
export interface OtherCommit {
  id: string;
  author: string;
  message: string;
}

/** What the user said yes to. Each list must be just what the refusal listed. */
export interface Confirmed {
  confirm_removed?: string[];
  /** Assumed. */
  confirm_commits?: string[];
}

/** What publishing would do that the user has to say yes to first. */
export type Doubt = { kind: 'pages'; pages: VanishingPage[] } | { kind: 'commits'; commits: OtherCommit[] };

/**
 * Reads what a refusal to publish asks the user, or returns null if there is
 * nothing to say yes to, such as when someone else has pushed newer changes.
 */
export function doubtOf(error: unknown): Doubt | null {
  if (!(error instanceof ApiError) || error.status !== 409) return null;
  const { pages, commits } = error.details;
  if (error.code === 'pages_would_disappear' && Array.isArray(pages)) return { kind: 'pages', pages };
  // Assumed.
  if (error.code === 'other_commits' && Array.isArray(commits)) return { kind: 'commits', commits };
  return null;
}

/** Adds a yes to what a doubt lists. */
export function confirming(before: Confirmed, doubt: Doubt): Confirmed {
  return doubt.kind === 'pages'
    ? { ...before, confirm_removed: doubt.pages.map((p) => p.path) }
    : { ...before, confirm_commits: doubt.commits.map((c) => c.id) };
}

/** Whether something may be done to a page now. It is advice: the service checks again. */
export interface Allowed {
  allowed: boolean;
  /** Why not, for the user. */
  why: string;
  /** When the time ends in which a published page can still be taken back. */
  until: string | null;
}

interface TakeDown {
  allowed: boolean;
  code: null | 'was_published' | 'publication_unknown' | 'not_deletable';
  until: string | null;
}

const WHY_NOT: Record<string, string> = {
  was_published: 'It was published too long ago for that. Archive it instead.',
  publication_unknown: 'Javert cannot tell whether it is live, so it can only be archived here.',
  not_deletable: 'This page cannot be deleted here.',
};

/** Whether a page can be deleted, or made a draft again. */
export function takeDownOf(page: PageDetail, what: 'delete' | 'make_draft'): Allowed {
  const said = (page as { take_down?: Partial<Record<typeof what, TakeDown>> }).take_down?.[what];
  // The service checks again, so a page without the advice is let through.
  if (!said) return { allowed: true, why: '', until: null };
  return { allowed: said.allowed, why: said.allowed ? '' : (WHY_NOT[said.code ?? ''] ?? 'That cannot be done here.'), until: said.until };
}

export type PlanRequest =
  | { kind: 'rename_term'; term: number; name: string; redirects?: false }
  | { kind: 'merge_terms'; terms: number[]; into: number; redirects?: false }
  | { kind: 'split_term'; term: number; into: string[]; pages?: { page: number; into: string[] }[]; redirect_to?: string; redirects?: false }
  | { kind: 'remove_term'; term: number; redirect_to?: number; redirects?: false }
  | { kind: 'move_terms'; language: string; from: string; to: string; terms?: number[]; redirects?: false }
  | {
      kind: 'edit_pages';
      pages: { ids: number[] } | { filter: Record<string, string | number | boolean> };
      set?: Record<string, unknown>;
      unset?: string[];
      archived?: boolean;
      add_terms?: Record<string, string[]>;
      remove_terms?: number[];
    }
  | { kind: 'database_edits' }
  | { kind: 'undo'; change: number };

export interface PlannedFile {
  path: string;
  /** Whether the file is made, changed or deleted. */
  action: 'created' | 'changed' | 'deleted';
  /** The page or term that the file belongs to, if there is one already. */
  page?: number;
  term?: number;
  /** Whether the text below the front matter changes. */
  text_changed: boolean;
  /** Assumed. The front matter keys that change. */
  keys: { key: string; before?: unknown; after?: unknown }[];
}

export interface Plan {
  id: string;
  kind: string;
  summary: string;
  created: string;
  expires: string;
  change: number | null;
  files: Part<PlannedFile>;
  redirects: { from: string; to: string }[];
  warnings: { code: string; message: string; path: string | null }[];
}

export interface Change {
  id: number;
  author: string;
  source: string;
  message: string;
  time: string;
  files: number;
  undoes: number | null;
  /** Whether it was undone. */
  undone: boolean;
}

/** The changing requests of one site. */
export class SiteWrites {
  constructor(
    private api: Api,
    private site: string,
  ) {}

  private async send<T>(method: string, path: string, options: Parameters<Api['send']>[2] = {}): Promise<Reply<T>> {
    return this.api.send<T>(method, sitePath(this.site, path), options);
  }

  savePage = async (id: number, version: string, changes: PageChanges) =>
    (await this.send<PageDetail & Changed>('PATCH', `/pages/${id}`, { body: changes, ifMatch: `"${version}"` })).data;
  createPage = async (page: NewPage) => (await this.send<PageDetail & Changed>('POST', '/pages', { body: page })).data;
  deletePage = async (id: number, version: string) =>
    (await this.send<Changed>('DELETE', `/pages/${id}`, { ifMatch: `"${version}"` })).data;

  fileBytes = (id: number, name: string, signal: AbortSignal) =>
    this.api.bytes(sitePath(this.site, `/pages/${id}/files/${encodeURIComponent(name)}`), signal);
  /** Adds a file, or replaces the one that has the etag. */
  putFile = (id: number, file: File, etag?: string) =>
    this.send<Changed>('PUT', `/pages/${id}/files/${encodeURIComponent(file.name)}`, { raw: file, ...(etag ? { ifMatch: etag } : { ifNew: true }) });
  deleteFile = (id: number, file: PageFile) => this.send<Changed>('DELETE', `/pages/${id}/files/${encodeURIComponent(file.name)}`, { ifMatch: file.etag });

  /** Replaces the whole draft: changes are all that is not saved. */
  putDraft = async (id: number, changes: PageChanges, signal: AbortSignal) =>
    (await this.send<Draft>('PUT', `/pages/${id}/draft`, { body: changes, signal })).data;
  draft = async (id: number, signal: AbortSignal) => (await this.send<Draft>('GET', `/pages/${id}/draft`, { signal })).data;
  deleteDraft = (id: number) => this.send('DELETE', `/pages/${id}/draft`);

  plan = async (request: PlanRequest) => (await this.send<Plan>('POST', '/plans', { body: request })).data;
  getPlan = async (id: string, limit: number, offset: number, signal: AbortSignal) =>
    (await this.send<Plan>('GET', `/plans/${encodeURIComponent(id)}`, { query: { limit, offset }, signal })).data;
  carryOut = async (plan: string) => (await this.send<Change>('POST', '/changes', { body: { plan } })).data;
  changes = async (limit: number, offset: number, signal: AbortSignal) =>
    (await this.send<Part<Change>>('GET', '/changes', { query: { limit, offset }, signal })).data;

  publish = async (confirmed: Confirmed) => (await this.send<Publication>('POST', '/publications', { body: confirmed })).data;
  publication = async (id: string) => (await this.send<Publication>('GET', `/publications/${encodeURIComponent(id)}`)).data;
}
