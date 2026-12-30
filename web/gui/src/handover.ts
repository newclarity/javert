// Takes unsaved text along when Javert has moved to another port. To the
// browser that is another site, where this page cannot sign in, and which it
// cannot send anything to. The extension can: it changes only what is after
// the # in this page's URL, and so gives it a ticket. This page leaves the
// text with the extension under that ticket, and goes to the new address,
// where it picks the text up. The text is in no URL.
import type { PageDetail } from '@javert/shared/types';
import type { FormValues } from './changes';

/** What an editor needs to go on where another one stopped. */
export interface Carried {
  site: string;
  /** The page as it was when the user began to edit it. */
  page: PageDetail;
  values: FormValues;
}

const KEY = 'javert.carried';

type Send = (extension: string, message: unknown) => Promise<unknown>;

/** How a page talks to an extension that allows it. Not every browser has it. */
function sender(): Send | null {
  const runtime = (globalThis as { chrome?: { runtime?: { sendMessage?: Send } } }).chrome?.runtime;
  return runtime?.sendMessage ? (extension, message) => runtime.sendMessage!(extension, message) : null;
}

let unsaved: () => Carried | null = () => null;
let isLeaving = false;

/** Whether the page is on its way to the new address, with its text safe. */
export const leaving = () => isLeaving;

/** Whether an editor has text that is not saved. */
export const hasUnsaved = () => unsaved() !== null;

/** Sets what has the text that is not saved. Returns how to undo that. */
export function offerUnsaved(get: () => Carried | null): () => void {
  unsaved = get;
  return () => {
    if (unsaved === get) unsaved = () => null;
  };
}

/** Listens for the extension. stuck is called if the text cannot come along. */
export function awaitMove(stuck: () => void): void {
  let address = location.hash;
  addEventListener('hashchange', (event) => {
    const given = new URLSearchParams(location.hash.slice(1));
    const extension = given.get('moved-by');
    const ticket = given.get('ticket');
    if (!extension || !ticket) {
      address = location.hash;
      return;
    }
    // No other listener should see this address.
    event.stopImmediatePropagation();
    history.replaceState(null, '', address || '#/');
    const text = unsaved();
    const send = sender();
    void (send ? send(extension, { park: ticket, text, to: address.slice(1) || '/' }) : Promise.reject(new Error('no messages')))
      .then((answer) => {
        const { url } = (answer ?? {}) as { url?: unknown };
        if (typeof url !== 'string' || !/^http:\/\/127\.0\.0\.1:\d+\/#/.test(url)) throw new Error('no address');
        isLeaving = true;
        location.replace(url);
      })
      .catch(stuck);
  });
}

/** Picks up what an earlier page left with the extension, and keeps it for this tab. */
export async function pickUp(extension: string | null, ticket: string | null): Promise<void> {
  if (!extension || !ticket) return;
  try {
    const answer = (await sender()?.(extension, { take: ticket })) as { text?: Carried | null } | undefined;
    if (answer?.text) sessionStorage.setItem(KEY, JSON.stringify(answer.text));
  } catch (e) {
    console.error('the text could not be picked up', e);
  }
}

/** Returns the text that was carried along for a page. It is kept until dropCarried. */
export function carriedFor(site: string, id: number): Carried | null {
  const text = sessionStorage.getItem(KEY);
  const carried = text ? (JSON.parse(text) as Carried) : null;
  return carried?.site === site && carried.page.id === id ? carried : null;
}

export function dropCarried(): void {
  sessionStorage.removeItem(KEY);
}
