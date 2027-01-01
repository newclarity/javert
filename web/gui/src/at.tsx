// What the extension opens for a page that has no text of its own to edit: it
// says why, and shows what there is instead.
import { useEffect, useState } from 'preact/hooks';
import { ApiError, hugoErrorOf, sitePath } from '@javert/shared/api';
import type { HugoPage, List, Page, Part, SectionCount, Site, Source } from '@javert/shared/types';
import { useLoad } from './hooks';
import { count, taxonomyLabel } from './labels';
import { Problem } from './parts';
import { linkTo } from './route';
import { api } from './session';

const LIMIT = 25;
const AGAIN_AFTER = 1000;
const TRIES = 10;

export function At({ site, address }: { site: Site; address: string }) {
  const found = useLoad((signal) => api.get<Source>(sitePath(site.name, '/source'), { url: address }, signal), [site.name, site.revision, site.version, address]);
  const [tries, setTries] = useState(0);
  const [failed, setFailed] = useState<unknown>(null);
  // Hugo is asked for the URLs after each load, which takes a few seconds.
  const unknown = found.error instanceof ApiError && found.error.code === 'urls_unknown';
  const said = hugoErrorOf(found.error);
  const early = unknown && !said && tries < TRIES;
  useEffect(() => {
    if (!early || found.loading) return;
    const timer = setTimeout(() => {
      setTries(tries + 1);
      found.again();
    }, AGAIN_AFTER);
    return () => clearTimeout(timer);
  }, [early, found.loading]);
  const again = async () => {
    setFailed(null);
    try {
      // What Hugo said stays until the files are read again, as after a repair.
      if (said) await api.send('POST', sitePath(site.name, '/load'));
      setTries(0);
      found.again();
    } catch (e) {
      setFailed(e);
    }
  };
  if (early) return <main aria-busy="true">Hugo is working out which pages there are…</main>;
  if (unknown) return <main><Problem error={failed ?? found.error} again={() => void again()} /></main>;
  if (!found.data) return <main><Problem error={found.error} again={found.again} /></main>;
  const { source, pages } = found.data;
  const page = pages[0];
  return (
    <main>
      <p class="quiet path">{address}</p>
      {source === 'page' && <Several site={site} pages={pages} />}
      {source === 'list' && page && <Listed site={site} page={page} />}
      {source === 'generated' && (
        <Why title="This page is generated">
          Hugo makes it from data, such as a file with a row for each page. It has no text of its own, so it cannot be
          edited in Javert.
        </Why>
      )}
      {source === 'elsewhere' && (
        <Why title="This page’s file is not one that Javert edits">
          {page?.file ? <>Its file is <code>{page.file}</code>, which the site’s settings leave out.</> : 'It comes from a theme or a module.'}
        </Why>
      )}
      {source === 'file' && <Why title="This is not a page">It is a file, such as a feed or an image, and has no text to edit here.</Why>}
      {source === 'unknown' && (
        <Why title="Javert did not find this page">
          Hugo has no page at this address. It may be new or gone, or one that the site keeps out of its lists. Look for
          it under <a href={linkTo(['sites', site.name, 'pages'])}>Posts</a>.
        </Why>
      )}
      {source === 'other_site' && <Why title="This page is not on this site">Its address is not one of {site.name}.</Why>}
    </main>
  );
}

function Why({ title, children }: { title: string; children: preact.ComponentChildren }) {
  return (
    <>
      <h1>{title}</h1>
      <p>{children}</p>
    </>
  );
}

function Several({ site, pages }: { site: Site; pages: HugoPage[] }) {
  return (
    <>
      <h1>{pages.length === 1 ? 'This page can be edited' : 'Several files make this page'}</h1>
      <ul>
        {pages.map((p) => (
          <li key={p.page_id}>
            <a href={linkTo(['sites', site.name, 'pages', p.page_id!])}>{p.file}</a>
          </li>
        ))}
      </ul>
    </>
  );
}

const LISTS: Record<string, string> = {
  home: 'This is the home page. Hugo makes it from the site’s other pages',
  section: 'This is the page of a section. Hugo makes it from the posts in it',
  taxonomy: 'This is a list of topics or tags. Hugo makes it from what the posts have',
  term: 'This is the page of a topic or tag. Hugo makes it from the posts that have it',
};

/** Says that a page cannot be edited as a whole, and lists what is on it. */
function Listed({ site, page }: { site: Site; page: HugoPage }) {
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  const taxonomy = page.kind === 'taxonomy' ? names.find((n) => inPath(page.url, n)) : undefined;
  return (
    <>
      <h1>This page cannot be edited as a whole</h1>
      <p>{LISTS[page.kind] ?? 'Hugo makes this page by itself'}, so it has no text of its own.</p>
      {page.kind === 'taxonomy' ? (
        <p>
          <a href={linkTo(['sites', site.name, 'terms'], { taxonomy })}>See {taxonomy ? taxonomyLabel(taxonomy, names).toLowerCase() : 'topics and tags'}</a>
        </p>
      ) : (
        <Posts site={site} page={page} />
      )}
    </>
  );
}

/** Whether a name is one of the folders in a URL. */
function inPath(url: string | null, name: string): boolean {
  const wanted = name.toLowerCase().replaceAll(' ', '-');
  return (url ?? '').split('/').some((part) => {
    try {
      return decodeURIComponent(part).toLowerCase() === wanted;
    } catch {
      return false;
    }
  });
}

/** The first of the posts that a list has. */
function Posts({ site, page }: { site: Site; page: HugoPage }) {
  const several = (site.languages?.length ?? 0) > 1;
  const list = useLoad(async (signal) => {
    const filter: Record<string, string | number | undefined> = { ...(several && { language: page.language }) };
    if (page.kind === 'term') filter.term = page.term_id ?? undefined;
    if (page.kind === 'section') {
      const sections = await api.get<List<SectionCount>>(sitePath(site.name, '/sections'), {}, signal);
      filter.section = sections.items.map((s) => s.section).find((s) => s && inPath(page.url, s));
      // Its address says nothing about its folder, so its posts are not known.
      if (!filter.section) return null;
    }
    const part = await api.get<Part<Page>>(sitePath(site.name, '/pages'), { ...filter, kind: 'page', archived: false, limit: LIMIT }, signal);
    return { filter, ...part };
  }, [site.name, site.revision, site.version, page.url]);
  if (list.error) return <Problem error={list.error} again={list.again} />;
  if (list.loading) return null;
  if (!list.data) return <p>Look for its posts under <a href={linkTo(['sites', site.name, 'pages'])}>Posts</a>.</p>;
  const { filter, items, total } = list.data;
  return (
    <>
      <h2>{count(total, 'post')} you can edit</h2>
      <ul class="plain">
        {items.map((p) => (
          <li key={p.id}>
            <a href={linkTo(['sites', site.name, 'pages', p.id])}>{p.title || p.path}</a>
          </li>
        ))}
      </ul>
      {total > items.length && <p><a href={linkTo(['sites', site.name, 'pages'], filter)}>See all {total.toLocaleString()}</a></p>}
    </>
  );
}
