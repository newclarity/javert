// What the editor says about a page whose address changes.
import { ApiError, sitePath } from '@javert/shared/api';
import type { Page, Site } from '@javert/shared/types';
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import type { MovedPage, Redirect } from '@javert/shared/writes';
import { useLoad } from './hooks';
import { getAll } from './lists';
import { linkTo } from './route';

interface MovedProps {
  pages: MovedPage[];
  /** What was refused, and what became of it. */
  title: string;
  /** What the button does. */
  action: string;
  children?: ComponentChildren;
  busy: boolean;
  redirect: () => void;
  cancel: () => void;
}

/** Asks what to do when a change would move the address of a page that is online. */
export function Moved({ pages, title, action, children, busy, redirect, cancel }: MovedProps) {
  return (
    <div class="problem" role="alert">
      <strong>{title}</strong>
      <span>Links to the old address would stop working, unless it redirects to the new one. Links in other pages are not changed, and keep working through the redirect. {children}</span>
      <ul class="moved">
        {pages.map((p) => (
          <li key={p.path}>
            {pages.length > 1 && <div class="quiet path">{p.path}</div>}
            <div>Old: <span class="path">{p.from || 'unknown'}</span></div>
            <div>New: <span class="path">{p.to || 'unknown'}</span></div>
          </li>
        ))}
      </ul>
      <button type="button" disabled={busy} onClick={redirect}>{action}</button>
      <button type="button" disabled={busy} onClick={cancel}>Cancel</button>
    </div>
  );
}

/** How many times to look for Hugo's error, once a second. */
const LOOKS = 5;

interface NoAddressProps {
  site: Site;
  reload: () => void;
  busy: boolean;
  again: () => void;
}

/** Says that a page that is online was not saved, as nobody knows whether its address would change. */
export function NoAddress({ site, reload, busy, again }: NoAddressProps) {
  // The reply does not have Hugo's error. The site gets it once Hugo was asked
  // again, which the service does by itself. Until then it has an older one.
  const [looks, setLooks] = useState(0);
  useEffect(() => {
    if (looks >= LOOKS) return;
    const timer = setTimeout(() => {
      reload();
      setLooks(looks + 1);
    }, 1000);
    return () => clearTimeout(timer);
  }, [looks]);
  return (
    <div class="problem" role="alert">
      <strong>This page was not saved, as Hugo could not give its address.</strong>
      <span>
        It is online, and its address could change. Your text is still here. Try again once Hugo can build the site. Only the command line can save this
        without knowing the address, with <code>javert page edit</code>.
      </span>
      {site.urls_error && <pre class="theirs">{site.urls_error}</pre>}
      <button type="button" disabled={busy} onClick={again}>Try again</button>
    </div>
  );
}

/** Links to the page that has the address already. One that Hugo makes itself has no file to edit. */
export function TakenBy({ site, error }: { site: string; error: ApiError }) {
  const path = error.details.taken_by;
  const pages = useLoad((signal) => getAll<Page>(sitePath(site, '/pages'), { sort: 'path' }, signal), [site, path]);
  const page = pages.data?.find((p) => p.path === path);
  if (!page) return null;
  // In another tab, as there is text here that is not saved.
  return <a href={linkTo(['sites', site, 'pages', page.id])} target="_blank">Open {page.title || page.path}</a>;
}

/** Says which redirects a save added. */
export function Redirected({ redirects }: { redirects: Redirect[] }) {
  if (redirects.length === 0) return null;
  return (
    <div class="done" role="status">
      {redirects.map((r) => (
        <div key={r.from}>
          The old address <span class="path">{r.from}</span> now redirects to <span class="path">{r.to}</span>. It works online once you publish.
        </div>
      ))}
    </div>
  );
}
