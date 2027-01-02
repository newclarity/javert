// "Edit this page": finds which of the user's sites a page belongs to, and
// what makes it.
import { ApiError, hugoErrorOf, sitePath, type Api } from '@javert/shared/api';
import type { List, SiteSummary, Source } from '@javert/shared/types';

/** Hugo is asked for the URLs after each load and save. That takes seconds. */
const TRIES = 8;
const TRY_EVERY = 500;

/** What a site says about the page. */
export interface Found {
  site: string;
  source: Source;
}

/** Whether a page can be one of a Hugo site's, going by its address alone. */
export function canAsk(url: string | undefined): url is string {
  return url !== undefined && /^https?:\/\//.test(url);
}

/** Leaves only the sites that know the page best. */
export function best(found: Found[]): Found[] {
  const mine = found.filter((f) => f.source.source !== 'other_site');
  // An address on this computer can be a preview of any site, so most of them
  // say that they have no such page.
  for (const kinds of [['page'], ['list', 'generated', 'elsewhere'], ['file', 'unknown']]) {
    const some = mine.filter((f) => kinds.includes(f.source.source));
    if (some.length > 0) return some;
  }
  return [];
}

/** Where the GUI shows the page: in the editor, or on a page that says why not. */
export function placeOf({ site, source }: Found, url: string): string {
  const base = `/sites/${encodeURIComponent(site)}`;
  const [page, more] = source.pages;
  if (source.source === 'page' && page && !more) return `${base}/pages/${page.page_id}`;
  return `${base}/at?${new URLSearchParams({ url })}`;
}

/** A site whose URLs Hugo cannot say. */
interface Broken {
  site: string;
  hugoError: string;
}

async function ask(api: Api, site: string, url: string): Promise<Found | Broken | 'later' | null> {
  try {
    return { site, source: await api.get<Source>(sitePath(site, '/source'), { url }) };
  } catch (e) {
    const hugoError = hugoErrorOf(e);
    if (hugoError) return { site, hugoError };
    if (e instanceof ApiError && e.status === 503) return 'later';
    if (e instanceof ApiError && (e.status === 404 || e.status === 422)) return null;
    throw e;
  }
}

/** Finds the page. Archived sites that sleep are only asked, which wakes them, if no other site has it. */
export async function find(api: Api, url: string): Promise<Found[]> {
  const { items } = await api.get<List<SiteSummary>>('/sites');
  const asleep = items.filter((s) => s.state === 'asleep').map((s) => s.name);
  const awake = items.filter((s) => s.state !== 'failed' && s.state !== 'asleep').map((s) => s.name);
  let mine: Found[] = [];
  let why: unknown;
  try {
    mine = await findIn(api, url, awake);
  } catch (e) {
    if (!(e instanceof ApiError) || (e.code !== 'no_site' && e.code !== 'urls_unknown')) throw e;
    why = e;
  }
  const known = mine.some((f) => f.source.source !== 'unknown' && f.source.source !== 'file');
  if (known || asleep.length === 0) {
    if (why) throw why;
    return mine;
  }
  try {
    const found = await findIn(api, url, asleep);
    if (!mine.length || found.some((f) => f.source.source === 'page')) return found;
  } catch (e) {
    // What is wrong with a site in use matters more than what is not in the archive.
    if (!mine.length) throw e instanceof ApiError && e.code === 'no_site' ? why : e;
  }
  return mine;
}

/** Asks some sites, and those that do not know their URLs yet again for a while. */
async function findIn(api: Api, url: string, names: string[]): Promise<Found[]> {
  const found: Found[] = [];
  const broken: Broken[] = [];
  for (let i = 0; i < TRIES && names.length > 0; i++) {
    if (i > 0) await new Promise((r) => setTimeout(r, TRY_EVERY));
    const answers = await Promise.all(names.map((site) => ask(api, site, url)));
    for (const answer of answers) {
      if (answer === null || answer === 'later') continue;
      if ('hugoError' in answer) broken.push(answer);
      else found.push(answer);
    }
    // A site that has the page settles it.
    if (best(found).some((f) => f.source.source === 'page')) break;
    names = names.filter((_, i) => answers[i] === 'later');
  }
  const mine = best(found);
  if (mine.length > 0) return mine;
  if (names.length > 0) {
    throw new ApiError(0, 'urls_unknown', 'Hugo has not said yet which pages there are', `Try again in a moment (${names.join(', ')}).`);
  }
  if (broken.length > 0) {
    const all = broken.map((b) => `${b.site}:\n${b.hugoError}`).join('\n\n');
    throw new ApiError(0, 'urls_unknown', 'Hugo cannot say which pages there are',
      `Repair what is wrong, read the site’s files again on its Site page in Javert, and then try again.\n\n${all}`);
  }
  throw new ApiError(0, 'no_site', 'This page is not on any of your sites', 'Javert goes by the base URL in the site’s Hugo config. Other addresses of a site go under live_urls in its .javert/config.yaml.');
}
