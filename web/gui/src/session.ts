// Signs the page in. It is opened with a one-time code after the # of its URL,
// and trades that for a token. The token is kept for this tab only.
import { Api, ApiError } from '@javert/shared/api';
import { thisBrowser } from '@javert/shared/browser-name';
import type { Granted } from '@javert/shared/types';

const KEY = 'javert.token';

export const api = new Api(location.origin);

type Listener = (signedIn: boolean) => void;
const listeners = new Set<Listener>();

export function onSession(listener: Listener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function use(token: string | null): void {
  api.token = token;
  if (token) sessionStorage.setItem(KEY, token);
  else sessionStorage.removeItem(KEY);
  for (const listener of listeners) listener(token !== null);
}

// After Javert was restarted, a tab with unsaved text in it needs a new token.
// Another tab of the same origin that was just opened has one.
const tabs = new BroadcastChannel('javert.session');
tabs.onmessage = ({ data }) => {
  if (data?.need && api.token) tabs.postMessage({ token: api.token });
  if (typeof data?.token === 'string' && !api.token) use(data.token);
};

/** Notices that the token no longer works. Tells whether that was the reason. */
export function noticeExpiry(error: unknown): boolean {
  const expired = error instanceof ApiError && error.status === 401;
  if (expired && api.token) {
    use(null);
    tabs.postMessage({ need: true });
  }
  return expired;
}

/** What the extension puts after the # when it opens this page. */
export interface Given {
  code: string | null;
  /** The extension, and what it has for this page under which ticket. */
  extension: string | null;
  ticket: string | null;
}

/** Takes the code out of the address, so that it is not shown or kept. */
export function takeGiven(): Given {
  const given = new URLSearchParams(location.hash.slice(1));
  const code = given.get('code');
  if (code === null) return { code, extension: null, ticket: null };
  const to = given.get('to') ?? '';
  history.replaceState(null, '', to.startsWith('/') ? `#${to}` : '#/');
  return { code, extension: given.get('from'), ticket: given.get('ticket') };
}

/** Signs in with the code, or with what this tab still has. */
export async function signIn(code: string | null): Promise<void> {
  if (code === null) {
    api.token = sessionStorage.getItem(KEY);
    if (!api.token) tabs.postMessage({ need: true });
    return;
  }
  const granted = (await api.send<Granted>('POST', '/pairings', { body: { code, name: `Javert in ${thisBrowser()}` } })).data;
  use(granted.token);
  tabs.postMessage({ token: granted.token });
}
