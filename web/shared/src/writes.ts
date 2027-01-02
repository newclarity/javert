// The requests that change a site, and their replies.
// api/v1/openapi.yaml describes them; only what the programs here use is repeated.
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
  /** The whole path of the file, in place of the three above. */
  path?: string;
  format?: string;
}

/** The id in the history of what a request changed, to undo it with. */
export interface Changed {
  change: number;
}

/** An old address that leads to a new one. */
export interface Redirect {
  from: string;
  to: string;
}

/** A page after it was saved. */
export interface SavedPage extends PageDetail, Changed {
  /** The redirects that the save added. Missing in an earlier version of the service. */
  redirects?: Redirect[];
}

/** A page whose address a change would move. An address that is not known is empty. */
export interface MovedPage {
  path: string;
  from: string;
  to: string;
}

/** Reads which addresses a refused change would move, or returns null if it was refused for something else. */
export function movedOf(error: unknown): MovedPage[] | null {
  if (!(error instanceof ApiError) || error.code !== 'url_would_change') return null;
  const pages = (error.details.refused_pages ?? []) as { path?: string; old_url?: string | null; new_url?: string | null }[];
  return pages.map((p) => ({ path: p.path ?? '', from: p.old_url ?? '', to: p.new_url ?? '' }));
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
  step: 'build' | 'before' | 'search' | 'commit' | 'check' | 'push' | 'deploy';
  /** Missing in an earlier version of the service, which has no staging. */
  target?: 'live' | 'staging';
  /** A code, or null if nothing went wrong. message says it in words. */
  reason: string | null;
  message: string;
  output: string;
  /** Null if Javert cannot tell. */
  pushed: boolean | null;
  /** True only if Javert has seen the new pages on the live site. */
  live: boolean;
  /** Changed files that did not go out. */
  left_out: { path: string; reason: string }[];
  /** What Javert noticed about the site: some of it, the new ones first. Missing if it did not look. */
  problems?: SiteProblem[];
  problems_total?: number;
  /** Whether Javert has seen the pages online. It can be waiting after state is done. */
  live_check?: 'none' | 'waiting' | 'seen' | 'unconfirmed';
  /** What the remote has, if its newer commits kept this one back. */
  newer?: Newer | null;
}

/** Something wrong with the site, such as a link that leads nowhere. */
export interface SiteProblem {
  check: string;
  path: string | null;
  url: string | null;
  message: string;
  /** Whether it was not there before. */
  new?: boolean;
}

/** Whether anything about a publication can still change. */
export const isGoing = (p: Publication) => p.state === 'running' || p.live_check === 'waiting';

/** A live page that publishing would take away. */
export interface VanishingPage {
  path: string;
  url: string | null;
  title: string | null;
  /** deleted, draft, future, expired, never, link or moved; a later version may have more. */
  reason: string;
  published: 'yes' | 'unknown';
}

/** A commit that Javert did not make, and that would go live too. */
export interface OtherCommit {
  id: string;
  author: string;
  date: string;
  subject: string;
}

/** What publishing would do that the user has to say yes to first. */
export interface Doubt {
  pages: VanishingPage[];
  commits: OtherCommit[];
  /** Why Javert cannot see the whole history, or null. */
  incomplete: string | null;
  /** What the user's own changes would do wrong. */
  problems: (SiteProblem & { id: string })[];
  /** The source repository, if anyone can read it, or may be able to. */
  public_source: { repository: string; visibility: Visibility; message: string } | null;
}

/** A yes to all of a doubt. Each list must be just what the refusal listed. */
export interface Confirmed {
  confirm_removed?: string[];
  confirm_commits?: string[];
  confirm_incomplete?: true;
  confirm_problems?: string[];
  confirm_public_source?: true;
}

/** Reads what a refusal to publish asks, or returns null if there is nothing to say yes to. */
export function doubtOf(error: unknown): Doubt | null {
  if (!(error instanceof ApiError) || error.code !== 'needs_confirmation') return null;
  const { pages, commits, incomplete, problems, public_source } = error.details as Partial<Doubt>;
  return { pages: pages ?? [], commits: commits ?? [], incomplete: incomplete ?? null, problems: problems ?? [], public_source: public_source ?? null };
}

export function yesTo(doubt: Doubt): Confirmed {
  return {
    ...(doubt.pages.length > 0 && { confirm_removed: doubt.pages.map((p) => p.path) }),
    ...(doubt.commits.length > 0 && { confirm_commits: doubt.commits.map((c) => c.id) }),
    ...(doubt.incomplete !== null && { confirm_incomplete: true as const }),
    ...(doubt.problems.length > 0 && { confirm_problems: doubt.problems.map((p) => p.id) }),
    ...(doubt.public_source !== null && { confirm_public_source: true as const }),
  };
}

/** Returns the id of the run that is in the way of another, or null if there is none or it is the command line's. */
export function runInTheWay(error: unknown): string | null {
  const id = error instanceof ApiError && error.code === 'already_publishing' ? error.details.id : null;
  return typeof id === 'string' ? id : null;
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
  /** With redirect, an address that the undo moves leads to the one it gets. */
  | { kind: 'undo'; change: number; redirect?: true };

/** What the remote has that this computer does not. */
export interface Newer {
  /** Only what is behind can be pulled. */
  state: 'up_to_date' | 'behind' | 'blocked' | 'diverged' | 'unknown';
  branch: string | null;
  remote: string | null;
  /** The last commit, to say yes to. */
  to: string | null;
  /** The newest first, and not more than 200. */
  commits: OtherCommit[];
  commits_total: number;
  files: string[];
  files_total: number;
  /** Files here that are not committed and would be overwritten. */
  in_the_way: string[];
  /** The names in .javert/config.yaml whose settings would change. */
  settings_changed: string[];
  message: string;
}

export interface Pulled {
  branch: string;
  commit: string;
  files: string[];
  files_total: number;
}

export type Visibility = 'public' | 'private' | 'unknown';

/** How the backups of a site's unpublished files are going. */
export interface Backup {
  /** ask: the repository is public, or may be, and the user has not said yes. */
  state: 'on' | 'off' | 'ask' | 'unavailable';
  /** Whether the user does not want to be reminded of the question, for this repository. Backups are as off as before. */
  dismissed: boolean;
  repository: string | null;
  /** Null until Javert has looked for the first time. */
  visibility: Visibility | null;
  running: boolean;
  /** Whether something was changed since the last one. */
  waiting: boolean;
  last_success: string | null;
  last_attempt: { time: string; state: 'done' | 'failed'; message: string } | null;
  next_attempt: string | null;
  left_out: { path: string; reason: string }[];
}

export interface BackupItem {
  id: string;
  time: string;
  /** A random name, which can change. */
  computer: string;
  this_computer: boolean;
  files_total: number;
  /** Whether it is in the repository too. */
  pushed: boolean;
}

/** A file in a backup, and what restoring it would do. */
export interface BackupFile {
  path: string;
  action: 'create' | 'change' | 'delete' | 'none';
  /** The file as it is now, to say what the user saw. Null if there is none. */
  version: string | null;
  page_id: number | null;
  title: string | null;
}

export interface BackupDetail extends BackupItem {
  files: Part<BackupFile>;
}

/** One side of a comparison. text is null for what cannot be shown as text. */
export interface FileSide {
  kind: 'text' | 'image' | 'binary';
  size: number;
  type: string;
  text: string | null;
}

/** A side is null if the file is not there. */
export interface Compared {
  now: FileSide | null;
  backup: FileSide | null;
}

export interface Restored {
  /** Null if the files were like that already. */
  change: number | null;
  files: string[];
  redirects: Redirect[];
  /** The backup that was made of the files as they were before. */
  safety_backup: string | null;
}

/** Where a site's staging site is, and what can go there. */
export interface Staging {
  /** Whether both settings are there. It does not mean that they work. */
  ready: boolean;
  url: string | null;
  repository: string | null;
  /** Whether the user has confirmed this repository on the computer. Without that, publishing asks. */
  confirmed: boolean;
  /** Set by hand only. */
  branch: string | null;
  last_publication: { id: string; state: Publication['state']; finished: string | null } | null;
  /** What is published only if the user picks it. */
  pages: { id: number; path: string; title: string | null; reason: 'draft' | 'future' }[];
}

export type StagingStep = 'repository' | 'pages' | 'dns' | 'url';

/** What Javert found out about a part of the staging site. */
export interface StagingCheck {
  steps: { step: StagingStep; result: 'ok' | 'failed' | 'unknown'; message: string }[];
}

export interface PlannedFile {
  path: string;
  /** Whether the file is made, changed or deleted. */
  action: 'created' | 'changed' | 'deleted';
  /** The page or term that the file belongs to, if there is one already. */
  page?: number;
  term?: number;
  /** Whether the text below the front matter changes. */
  text_changed: boolean;
  /**
   * The front matter keys that change. A key that is added has no before, and one
   * that is removed no after. Null is a value.
   */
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
  redirects: Redirect[];
  warnings: { code: string; message: string; path: string | null }[];
}

export interface Change {
  id: number;
  author: string;
  /** What it came through, if that was recorded. */
  source: { kind: 'browser' | 'command line'; name: string } | null;
  message: string;
  reason: string;
  time: string;
  /** The paths of all files that changed. */
  files: string[];
  undoes: number | null;
  /** Whether a later change took it back. */
  undone: boolean;
  /** Whether some of it was erased for good, so that it cannot be undone. */
  erased: boolean;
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

  /** With redirect, an address that the changes move leads to the new one. */
  savePage = async (id: number, version: string, changes: PageChanges, redirect = false) =>
    (await this.send<SavedPage>('PATCH', `/pages/${id}`, { body: { ...changes, ...(redirect && { redirect }) }, ifMatch: `"${version}"` })).data;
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

  backup = async (signal?: AbortSignal): Promise<Backup & { etag: string }> => {
    const { data, etag } = await this.send<Backup>('GET', '/backup', { signal });
    return { ...data, etag: etag ?? '' };
  };
  /** What is left out stays. allow_public is the yes to a repository that others may be able to read. */
  setBackup = (change: { enabled?: boolean; allow_public?: true; dismissed?: true }, etag: string) => this.send('PUT', '/backup', { body: change, ifMatch: etag });
  /** Starts a backup, after a look at who can read the repository, which can take 15 seconds. Returns false if there was nothing new. */
  backUp = async () => (await this.api.send('POST', sitePath(this.site, '/backups'))).status === 202;
  backups = async (limit: number, offset: number, signal: AbortSignal) =>
    (await this.send<Part<BackupItem>>('GET', '/backups', { query: { limit, offset }, signal })).data;
  /** Gets those of other computers too. */
  checkBackups = async () => (await this.send<Part<BackupItem>>('POST', '/check-backups')).data;
  getBackup = async (id: string, limit: number, offset: number, signal: AbortSignal) =>
    (await this.send<BackupDetail>('GET', `/backups/${encodeURIComponent(id)}`, { query: { limit, offset }, signal })).data;
  compare = async (id: string, path: string, signal: AbortSignal) =>
    (await this.send<Compared>('GET', `/backups/${encodeURIComponent(id)}/files/${encodeURIComponent(path)}`, { signal })).data;
  /** With redirect, an address that this moves leads to the one it gets. */
  restore = async (id: string, files: Pick<BackupFile, 'path' | 'version'>[], redirect = false) =>
    (await this.send<Restored>('POST', `/backups/${encodeURIComponent(id)}/restore`, { body: { files, ...(redirect && { redirect }) } })).data;

  /** Asks the remote, which can take 20 seconds. */
  checkRemote = async (signal?: AbortSignal) => (await this.send<Newer>('POST', '/check-remote', { signal })).data;
  /** to is what the user saw and said yes to. */
  pull = async (to: string) => (await this.send<Pulled>('POST', '/pull', { body: { to } })).data;

  staging = async (signal?: AbortSignal): Promise<Staging & { etag: string }> => {
    const { data, etag } = await this.send<Staging>('GET', '/staging', { signal });
    return { ...data, etag: etag ?? '' };
  };
  /** Another repository waits until the user confirms it on the computer itself. */
  setStaging = (settings: { url: string; repository: string }, etag: string) => this.send('PUT', '/staging', { body: settings, ifMatch: etag });
  checkStaging = async () => (await this.send<StagingCheck>('POST', '/check-staging')).data;
  /** pages are the paths of drafts and future posts to include. */
  publishStaging = async (pages: string[]) => (await this.send<Publication>('POST', '/staging', { body: { pages } })).data;
}
