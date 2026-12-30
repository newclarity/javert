// Which page is shown. It is kept after the # of the URL, so that the back
// button, bookmarks and reloading work without the service knowing the pages.
import { useEffect, useState } from 'preact/hooks';

export interface Route {
  /** The parts of the path, decoded. */
  parts: string[];
  query: URLSearchParams;
}

export function parseRoute(hash: string): Route {
  const [path = '', query = ''] = hash.replace(/^#/, '').split('?', 2);
  const parts = path.split('/').filter(Boolean).map((part) => {
    try {
      return decodeURIComponent(part);
    } catch {
      return part;
    }
  });
  return { parts, query: new URLSearchParams(query) };
}

/** The address of a page here. Empty and missing parameters are left out. */
export function linkTo(parts: (string | number)[], query: Record<string, string | number | undefined> = {}): string {
  const search = new URLSearchParams();
  for (const [name, value] of Object.entries(query)) {
    if (value !== undefined && value !== '') search.set(name, String(value));
  }
  return `#/${parts.map((part) => encodeURIComponent(part)).join('/')}${search.size ? `?${search}` : ''}`;
}

let shown = '';
let mayLeave: () => boolean = () => true;

/** Sets what to ask before another page is shown. Returns how to undo that. */
export function guardLeaving(ask: () => boolean): () => void {
  mayLeave = ask;
  return () => {
    if (mayLeave === ask) mayLeave = () => true;
  };
}

export function useRoute(): Route {
  const [hash, setHash] = useState(() => (shown = location.hash));
  useEffect(() => {
    const onChange = () => {
      if (location.hash === shown) return;
      if (!mayLeave()) {
        // The address has changed already; put it back.
        history.pushState(null, '', shown || '#');
        return;
      }
      shown = location.hash;
      setHash(shown);
    };
    addEventListener('hashchange', onChange);
    return () => removeEventListener('hashchange', onChange);
  }, []);
  return parseRoute(hash);
}

/** Changes the parameters of the page that is shown, without a new entry in the history. */
export function replaceQuery(parts: string[], query: Record<string, string | number | undefined>): void {
  history.replaceState(null, '', linkTo(parts, query));
  dispatchEvent(new HashChangeEvent('hashchange'));
}
