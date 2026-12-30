// The GUI's tabs. When Javert has moved to another port, those that are open
// are taken along, with the text in them that is not saved.
import { originOf, PORTS } from '@javert/shared/pairing';
import { browser } from 'wxt/browser';
import { addressOf, connect } from './connection';

const TABS = 'tabs';
const PARKED = 'parked.';

/** Memory that ends with the browser. Not every browser has it. */
const memory = () => browser.storage.session ?? browser.storage.local;

/** Text that a page left here, for the page that takes its place. */
interface Parked {
  /** The tab that may leave it and pick it up. */
  tab: number;
  /** The page as it left it; missing until then. */
  text?: unknown;
}

async function opened(): Promise<number[]> {
  return ((await memory().get(TABS))[TABS] as number[] | undefined) ?? [];
}

/**
 * Tells the GUI's tabs that are at another port to come along. A page cannot
 * be reached there, but it notices that what is after the # of its URL
 * changes. Returns the tabs. Only those that the extension opened count: any
 * other program can have such an address too.
 */
async function moveOld(origin: string): Promise<number[]> {
  const known = await opened();
  // The host permission is enough to see these addresses, and no others.
  const tabs = await browser.tabs.query({ url: 'http://127.0.0.1/*' });
  const moved: number[] = [];
  for (const { id, url } of tabs) {
    if (id === undefined || !url || !known.includes(id)) continue;
    const at = new URL(url);
    if (at.origin === origin || at.pathname !== '/' || !PORTS.some((port) => originOf(port) === at.origin)) continue;
    const ticket = crypto.randomUUID();
    await memory().set({ [PARKED + ticket]: { tab: id } satisfies Parked });
    at.hash = new URLSearchParams({ 'moved-by': browser.runtime.id, ticket }).toString();
    await browser.tabs.update(id, { url: at.href });
    moved.push(id);
  }
  return moved;
}

/** Opens the GUI, signed in, or takes the tabs along that are open already. */
export async function openGUI(to = '/'): Promise<void> {
  const api = await connect();
  const moved = await moveOld(api.origin);
  if (moved.length > 0 && to === '/') {
    await browser.tabs.update(moved[0]!, { active: true });
    return;
  }
  const tab = await browser.tabs.create({ url: await addressOf(api, to) });
  if (tab.id !== undefined) await memory().set({ [TABS]: [...(await opened()), tab.id].slice(-100) });
}

/** What a page of the GUI may ask, with its ticket. */
export type PageRequest = { park: string; text: unknown; to: string } | { take: string };

/** Answers a page of the GUI. Without the right ticket for its tab it gets nothing. */
export async function answerPage(request: PageRequest, tab: number | undefined, pageOrigin: string | undefined): Promise<unknown> {
  const ticket = 'park' in request ? request.park : request.take;
  if (typeof ticket !== 'string' || tab === undefined) return null;
  const key = PARKED + ticket;
  const parked = (await memory().get(key))[key] as Parked | undefined;
  if (!parked || parked.tab !== tab) return null;
  const api = await connect();
  if ('park' in request) {
    if (parked.text !== undefined) return null;
    await memory().set({ [key]: { tab, text: request.text ?? null } satisfies Parked });
    const to = typeof request.to === 'string' && request.to.startsWith('/') ? request.to : '/';
    return { url: await addressOf(api, to, { from: browser.runtime.id, ticket }) };
  }
  // Only the real Javert's page gets the text.
  if (pageOrigin !== api.origin || parked.text === undefined) return null;
  await memory().remove(key);
  return { text: parked.text };
}
