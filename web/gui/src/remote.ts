// Looks whether a site's remote has newer commits. All tabs share what was
// found, as the Git host sees the user's sign-in each time.
import { useEffect, useState } from 'preact/hooks';
import { ApiError } from '@javert/shared/api';
import { SiteWrites, type Newer } from '@javert/shared/writes';
import { api, noticeExpiry, onSession } from './session';

const KEY = 'javert.remote.';
/** How often to look by itself at most. */
const OFTEN = 10 * 60_000;
/** After no answer, it does not look by itself for this long, or until Javert is restarted. */
const LATER = 24 * 60 * 60_000;

export interface Look {
  at: number;
  newer: Newer;
}

/** Whether it is time to look by itself. */
export function isDue(last: Look | null, now: number): boolean {
  if (!last || last.at > now) return true;
  return now - last.at >= (last.newer.state === 'unknown' ? LATER : OFTEN);
}

function lastLook(site: string): Look | null {
  try {
    return JSON.parse(localStorage.getItem(KEY + site) ?? 'null') as Look | null;
  } catch {
    return null;
  }
}

const changed = new EventTarget();
const running = new Map<string, { stop: AbortController; done: Promise<Newer | null> }>();

/** Keeps what is known of a site's remote now, for all tabs. */
export function keep(site: string, newer: Newer): void {
  localStorage.setItem(KEY + site, JSON.stringify({ at: Date.now(), newer } satisfies Look));
  changed.dispatchEvent(new Event('change'));
}

/** Looks now. Returns null if it was stopped. */
export function look(site: string): Promise<Newer | null> {
  const before = running.get(site);
  if (before) return before.done;
  const stop = new AbortController();
  const done = new SiteWrites(api, site).checkRemote(stop.signal).then((newer) => {
    keep(site, newer);
    return newer;
  }).catch((e) => {
    if (stop.signal.aborted) return null;
    noticeExpiry(e);
    throw e;
  }).finally(() => running.delete(site));
  running.set(site, { stop, done });
  return done;
}

/** How long the service can take to end Git, in which nothing can be published. */
const ENDING = 15_000;

/**
 * Does something that cannot be done while the remote is looked at: it ends a
 * look that is on its way, and tries again while the service is busy with that.
 */
export async function withoutLooking<T>(site: string, act: () => Promise<T>): Promise<T> {
  const now = running.get(site);
  now?.stop.abort();
  await now?.done.catch(() => {});
  for (const end = Date.now() + (now ? ENDING : 0); ; await new Promise((r) => setTimeout(r, 300))) {
    try {
      return await act();
    } catch (e) {
      // With an id it is a publication, and not the look.
      if (!(e instanceof ApiError) || e.code !== 'already_publishing' || e.details.id || Date.now() > end) throw e;
    }
  }
}

// Signed out means that Javert was restarted, mostly.
onSession((signedIn) => {
  if (signedIn) return;
  for (const key of Object.keys(localStorage)) {
    if (key.startsWith(KEY) && lastLook(key.slice(KEY.length))?.newer.state === 'unknown') localStorage.removeItem(key);
  }
});

/** What was found last. With auto, it looks when a site is opened, if it is time. Nobody is told if that fails. */
export function useRemote(site: string, auto = false): Newer | null {
  const [last, setLast] = useState(() => lastLook(site));
  useEffect(() => {
    const read = () => setLast(lastLook(site));
    read();
    changed.addEventListener('change', read);
    addEventListener('storage', read);
    return () => {
      changed.removeEventListener('change', read);
      removeEventListener('storage', read);
    };
  }, [site]);
  useEffect(() => {
    if (auto && isDue(lastLook(site), Date.now())) look(site).catch((e) => e instanceof ApiError || console.error(e));
  }, [site, auto]);
  return last?.newer ?? null;
}
