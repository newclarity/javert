// The first page: all sites, as a list or as cards, with pictures of their home
// pages. The pictures come when they are there; nothing waits for them.
import { useEffect, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { List, SiteSummary } from '@javert/shared/types';
import { recall, remember } from './choices';
import { useLoad } from './hooks';
import { count } from './labels';
import { Problem } from './parts';
import { linkTo } from './route';
import { api } from './session';

const VIEWS = { cards: 'Cards', list: 'List' };
type View = keyof typeof VIEWS;
const VIEW = 'sites-view';
const AGAIN_AFTER = 1500;

const STATES = { loading: 'Loading…', ready: '', failed: 'Could not be loaded' };

export function Sites() {
  const [view, setView] = useState<View>(() => (recall(VIEW) === 'cards' ? 'cards' : 'list'));
  const sites = useLoad((signal) => api.get<List<SiteSummary>>('/sites', { thumbnails: true }, signal), []);
  const list = sites.data?.items;
  const busy = list?.some((s) => s.state === 'loading' || s.thumbnail?.state === 'making');
  useEffect(() => {
    if (!busy || sites.loading) return;
    const timer = setTimeout(sites.again, AGAIN_AFTER);
    return () => clearTimeout(timer);
  }, [busy, sites.loading]);
  const choose = (chosen: View) => {
    setView(chosen);
    remember(VIEW, chosen);
  };
  return (
    <main>
      <div class="sites-bar">
        <h1>Your sites</h1>
        <div class="switch" role="group" aria-label="Show the sites as">
          {(Object.keys(VIEWS) as View[]).map((v) => (
            <button key={v} type="button" aria-pressed={view === v} onClick={() => choose(v)}>
              {VIEWS[v]}
            </button>
          ))}
        </div>
      </div>
      <Problem error={sites.error} again={sites.again} />
      {list?.length === 0 && (
        <p>
          Javert has no sites yet. Add one in the terminal, with <code>javert site add</code> and the site’s folder.
        </p>
      )}
      <ul class={`sites as-${view}`}>
        {list?.map((s) => (
          <li key={s.name}>
            <Picture site={s} />
            <a class="site-name" href={linkTo(['sites', s.name, 'pages'])}>{s.title || s.name}</a>
            <div class="site-about">
              {s.title && s.title !== s.name && <div>{s.name}</div>}
              <div class="quiet">{STATES[s.state] || s.base_url}</div>
              {s.problems > 0 && <a class="site-problems" href={linkTo(['sites', s.name, 'about'])}>{count(s.problems, 'warning')}</a>}
            </div>
            <div class="site-counts quiet">
              {s.posts !== null && <span>{count(s.posts, 'post')}</span>}
              {s.pages !== null && <span>{count(s.pages, 'page')}</span>}
            </div>
          </li>
        ))}
      </ul>
    </main>
  );
}

/** The last picture of each site, so that it is there at once when the user comes back. */
const pictures = new Map<string, { version: string; url: string }>();

function Picture({ site }: { site: SiteSummary }) {
  const version = site.thumbnail?.version ?? null;
  const [, setShown] = useState('');
  useEffect(() => {
    const known = pictures.get(site.name);
    if (!version || known?.version === version) return;
    const stop = new AbortController();
    api.bytes(sitePath(site.name, '/thumbnail'), stop.signal).then(
      (picture) => {
        if (known) URL.revokeObjectURL(known.url);
        pictures.set(site.name, { version, url: URL.createObjectURL(picture) });
        setShown(version);
      },
      // The placeholder stays.
      () => {},
    );
    return () => stop.abort();
  }, [site.name, version]);
  const picture = pictures.get(site.name);
  return (
    <div class="site-picture" aria-hidden="true">
      {picture ? <img src={picture.url} alt="" /> : <span>{(site.title || site.name).slice(0, 1).toUpperCase()}</span>}
    </div>
  );
}
