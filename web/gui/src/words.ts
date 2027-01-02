// Says in words for the user what went wrong with a request.
import { ApiError, hugoErrorOf } from '@javert/shared/api';
import { count } from './labels';
import { movedOf, type PageChanges } from '@javert/shared/writes';

const WORDS: Record<string, string> = {
  page_changed: 'This page was changed since you opened it',
  file_changed: 'That file was changed since this list was made',
  already_exists: 'There is one with that name already',
  conflict: 'The files on disk were changed at the same time',
  was_published: 'It was published too long ago to take it back here',
  publication_unknown: 'Javert cannot tell whether it is live',
  unsaved_edits: 'The site’s database has edits that are not in its files yet',
  site_not_ready: 'Javert is still reading this site',
  too_large: 'That is too large for Javert',
  plan_stale: 'The site changed since this list was made',
  already_undone: 'That was undone already',
  already_publishing: 'Javert is already publishing this site from the command line',
  erased: 'Some of what it changed was erased for good, so it cannot be undone',
  no_redirect: 'An old address could not lead to the new one',
  nothing_to_change: 'There is nothing to change',
  urls_unknown: 'Hugo could not give the addresses',
  url_taken: 'Another page already has that address',
  not_pulled: 'The changes could not be pulled',
  repository_busy: 'A merge or a rebase is not finished in the site’s repository',
  backup_unavailable: 'Javert can’t back up or read backups now',
  not_confirmed: 'It was not confirmed on your computer',
  cannot_confirm: 'This computer can’t show the prompt to confirm it',
  staging_url_is_live: 'That is the URL of the live site',
  staging_repository_in_use: 'That repository is used for something else',
};

const ADVICE: Record<string, string> = {
  conflict: 'Read the site’s files again, on the Site page, and then try again.',
  was_published: 'Archive it instead.',
  publication_unknown: 'Archive it instead.',
  site_not_ready: 'Try again in a moment.',
  unsaved_edits: 'Open History to save or look at them first.',
  plan_stale: 'Make the list again.',
  already_publishing: 'Try again when it’s finished.',
  urls_unknown: 'Try again in a moment.',
};

function hours(seconds: number): string {
  const n = seconds / 3600;
  return n === 1 ? 'an hour' : n < 1 ? count(Math.round(seconds / 60), 'minute') : `${Math.round(n * 10) / 10} hours`;
}

export interface Explained {
  title: string;
  more: string;
}

export function explain(error: unknown): Explained {
  if (!(error instanceof ApiError)) return { title: 'Something went wrong in this page', more: String(error) };
  const more = [error.detail, ADVICE[error.code]].filter(Boolean).join(' ');
  if (error.code === 'taxonomy_not_configured') {
    const name = String(error.details.taxonomy ?? '');
    return {
      title: `The site has no taxonomy called “${name}” yet`,
      more: `Add it under “taxonomies” in the site’s Hugo config, with its singular, such as “${name.replace(/s$/, '')}: ${name}”. Then read the site’s files again. Javert does not change the config.`,
    };
  }
  if (error.code === 'already_publishing' && typeof error.details.id === 'string') {
    return { title: 'Javert is publishing this site right now', more: ADVICE.already_publishing! };
  }
  if (error.code === 'urls_unknown') {
    // What the service adds is about its requests.
    return { title: WORDS.urls_unknown!, more: hugoErrorOf(error) ? 'Once what is wrong is repaired, try again.' : ADVICE.urls_unknown! };
  }
  const moved = movedOf(error);
  if (moved) {
    const list = moved.map((p) => `${p.path}: from ${p.from || 'an unknown address'} to ${p.to || 'an unknown one'}`).join('; ');
    return { title: error.message.replace(/\.$/, ''), more: `${more} ${list && `(${list})`}`.trim() };
  }
  if (error.code === 'url_taken') {
    const { url, taken_by: by } = error.details;
    if (typeof by !== 'string') return { title: WORDS.url_taken!, more };
    // Without a file, Hugo makes the page itself.
    return { title: WORDS.url_taken!, more: `${by || 'A page that Hugo makes itself, such as a topic or tag page,'} has ${typeof url === 'string' && url ? url : 'it'}.` };
  }
  const refused = error.details.refused_pages as { path: string; first_published: string | null; old_url?: string | null }[] | undefined;
  if (refused?.length) {
    const seconds = error.details.grace_seconds;
    const long = typeof seconds === 'number' ? `That is only possible for ${hours(seconds)} after a page is published. ` : '';
    const list = refused.map((p) => p.path + (p.first_published ? `, published ${new Date(p.first_published).toLocaleString()}` : '')).join('; ');
    if (refused.every((p) => p.old_url)) {
      // The page stays, but Hugo would leave it out of the site.
      const when = error.code === 'was_published' ? 'It was published too long ago for that.' : 'Javert cannot tell since when it is online.';
      return { title: 'This would take a page offline', more: `${when} A date in the future or an expiry date in the past does that, for example. (${list})` };
    }
    return { title: WORDS[error.code] ?? error.message, more: `${long}${ADVICE[error.code] ?? ''} (${list})` };
  }
  const conflicting = error.details.conflicting as { path: string; key: string }[] | undefined;
  if (conflicting?.length) {
    const list = conflicting.map((c) => `${c.key.replace(/^\((.*)\)$/, 'the $1')} in ${c.path}`).join('; ');
    return { title: 'What this would change was changed since', more: `It clashes with ${list}.` };
  }
  return { title: WORDS[error.code] ?? error.message, more };
}

/** Says which of the changes would take a live page down, as far as that can be told. */
export function whyDown(error: unknown, changes: PageChanges): string {
  if (!(error instanceof ApiError) || (error.code !== 'was_published' && error.code !== 'publication_unknown')) return '';
  const field = (name: string) => Object.entries(changes.fields ?? {}).find(([key]) => key.toLowerCase() === name)?.[1];
  const date = field('date');
  const expiry = field('expirydate');
  return [
    field('draft') === true && 'A draft is not published, so untick Draft to keep the page online.',
    typeof date === 'string' && Date.parse(date) > Date.now() && 'The date is in the future, and Hugo leaves the page out until then. Pick an earlier date to keep it online.',
    typeof expiry === 'string' && Date.parse(expiry) <= Date.now() && 'The expiry date has passed, and Hugo leaves the page out from then on. Pick a later date to keep it online.',
  ].filter(Boolean).join(' ');
}
