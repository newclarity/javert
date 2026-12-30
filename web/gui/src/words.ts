// Says in words for the user what went wrong with a request.
import { ApiError } from '@javert/shared/api';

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
  already_publishing: 'This site is being published by the command line',
  erased: 'Some of what it changed was erased for good, so it cannot be undone',
  no_redirect: 'An old address could not lead to the new one',
  nothing_to_change: 'There is nothing to change',
  urls_unknown: 'Hugo could not be asked for the addresses yet',
};

const ADVICE: Record<string, string> = {
  conflict: 'Read the site’s files again, on the Site page, and then try again.',
  was_published: 'Archive it instead.',
  publication_unknown: 'Archive it instead.',
  site_not_ready: 'Try again in a moment.',
  unsaved_edits: 'Open History to save or look at them first.',
  plan_stale: 'Make the list again.',
  already_publishing: 'Wait until that is done, and try again.',
  urls_unknown: 'Try again in a moment, or go on without redirects.',
};

function hours(seconds: number): string {
  const n = seconds / 3600;
  return n === 1 ? 'an hour' : n < 1 ? `${Math.round(seconds / 60)} minutes` : `${Math.round(n * 10) / 10} hours`;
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
  const refused = error.details.refused_pages as { path: string; first_published: string | null }[] | undefined;
  if (refused?.length) {
    const seconds = error.details.grace_seconds;
    const long = typeof seconds === 'number' ? `That is only possible for ${hours(seconds)} after a page is published. ` : '';
    const list = refused.map((p) => p.path + (p.first_published ? `, published ${new Date(p.first_published).toLocaleString()}` : '')).join('; ');
    return { title: WORDS[error.code] ?? error.message, more: `${long}${ADVICE[error.code] ?? ''} (${list})` };
  }
  const conflicting = error.details.conflicting as { path: string; key: string }[] | undefined;
  if (conflicting?.length) {
    const list = conflicting.map((c) => `${c.key.replace(/^\((.*)\)$/, 'the $1')} in ${c.path}`).join('; ');
    return { title: 'What this would change was changed since', more: `It clashes with ${list}.` };
  }
  return { title: WORDS[error.code] ?? error.message, more };
}
