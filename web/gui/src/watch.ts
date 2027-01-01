// Notices that a site changed, whoever changed it: Javert elsewhere, or another
// program that edits its files. The service looks at the files of the sites that
// it is asked about.
import { useEffect, useRef } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import { requests } from './features';
import { api, noticeExpiry, onSession } from './session';

const EVERY = 5000;
/** How long it gets at most between two tries while there are no answers. */
const SLOWEST = 60000;
/** No answer after this long counts as none. */
const PATIENCE = 4000;

const REQUEST = 'GET /sites/{site}/version';

/** Returns a text that changes with anything that the service says of a site, or null if it cannot say. */
export async function versionOf(site: string, signal?: AbortSignal): Promise<string | null> {
  if (!(await requests()).has(REQUEST)) return null;
  return (await api.get<{ version: string }>(sitePath(site, '/version'), {}, signal)).version;
}

/** How long to wait after some tries in a row had no answer. */
export const waitAfter = (misses: number) => Math.min(EVERY * 2 ** misses, SLOWEST);

interface Watcher {
  names: () => string[];
  answered: (site: string, version: string) => void;
}

// All of the tab shares one timer. It asks nothing while nobody can see the tab.
const watchers = new Set<Watcher>();
let timer: ReturnType<typeof setTimeout> | undefined;
let asking = false;
let misses = 0;

function schedule(wait: number): void {
  clearTimeout(timer);
  timer = watchers.size > 0 && !document.hidden ? setTimeout(() => void ask(), wait) : undefined;
}

async function ask(): Promise<void> {
  if (asking) return;
  asking = true;
  const names = new Set([...watchers].flatMap((w) => w.names()));
  let missed = false;
  await Promise.all([...names].map(async (site) => {
    try {
      const version = await versionOf(site, AbortSignal.timeout(PATIENCE));
      if (version !== null) for (const w of watchers) if (w.names().includes(site)) w.answered(site, version);
    } catch (e) {
      // Nobody is told: whatever the user does next says what is wrong.
      noticeExpiry(e);
      missed = true;
    }
  }));
  asking = false;
  misses = missed ? misses + 1 : 0;
  schedule(waitAfter(misses));
}

function askSoon(): void {
  misses = 0;
  schedule(0);
}
addEventListener('focus', askSoon);
document.addEventListener('visibilitychange', askSoon);
onSession((signedIn) => signedIn && askSoon());

/** Calls answered with the version of each of the sites, again and again. */
export function useVersions(names: string[], answered: (site: string, version: string) => void): void {
  const now = useRef({ names, answered });
  now.current = { names, answered };
  const some = names.length > 0;
  useEffect(() => {
    if (!some) return;
    const watcher: Watcher = { names: () => now.current.names, answered: (site, version) => now.current.answered(site, version) };
    watchers.add(watcher);
    schedule(EVERY);
    return () => {
      watchers.delete(watcher);
      if (watchers.size === 0) schedule(0);
    };
  }, [some]);
}
