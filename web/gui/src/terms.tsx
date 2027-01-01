// The list of a site's topics, tags and other terms.
import { useEffect, useRef, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { Part, Site, Term } from '@javert/shared/types';
import { useLoad, useSettled } from './hooks';
import { count, taxonomyLabel } from './labels';
import { Pager, Problem, SortHead } from './parts';
import { linkTo, replaceQuery } from './route';
import { useTicked } from './plans';
import { allTerms } from './lists';
import { api } from './session';
import { TermActions } from './term-actions';

const LIMIT = 100;

export function Terms({ site, query }: { site: Site; query: URLSearchParams }) {
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  const taxonomy = query.get('taxonomy') ?? names[0] ?? '';
  const sort = query.get('sort') ?? 'name';
  const q = query.get('q') ?? '';
  const offset = Math.max(0, Math.floor(Number(query.get('offset'))) || 0);
  const set = (changes: Record<string, string | number>) =>
    replaceQuery(['sites', site.name, 'terms'], { taxonomy, sort, q, ...changes });

  const [words, setWords] = useState(q);
  const settled = useSettled(words.trim(), 200);
  const first = useRef(true);
  useEffect(() => {
    if (!first.current && settled !== q) set({ q: settled });
    first.current = false;
  }, [settled]);

  const terms = useLoad(
    (signal) => api.get<Part<Term>>(sitePath(site.name, '/terms'), { taxonomy, sort, q, offset, limit: LIMIT }, signal),
    [site.name, site.revision, site.version, query.toString()],
  );
  const { ticked, has, tick, clear } = useTicked<Term>((signal) => allTerms(site.name, signal), site.revision);
  useEffect(clear, [taxonomy]);
  const several = (site.languages?.length ?? 0) > 1;
  const label = taxonomyLabel(taxonomy, names);
  const pages = (term: Term, archived: boolean) => linkTo(['sites', site.name, 'pages'], { term: term.id, archived: archived ? 'true' : undefined });
  if (names.length === 0) return <main>This site has no topics or tags.</main>;
  return (
    <main>
      <div class="tabs">
        {names.map((name) => (
          <a key={name} href={linkTo(['sites', site.name, 'terms'], { taxonomy: name })} aria-current={name === taxonomy ? 'true' : undefined}
            onClick={() => setWords('')}>
            {taxonomyLabel(name, names)}
          </a>
        ))}
      </div>
      <div class="filters" role="search">
        <label class="choice grow">
          <span>Search {label.toLowerCase()}</span>
          <input type="search" value={words} onInput={(e) => setWords(e.currentTarget.value)} />
        </label>
      </div>
      <TermActions site={site} taxonomy={taxonomy} ticked={ticked} clear={clear} />
      <Problem error={terms.error} again={terms.again} />
      {terms.data && (
        <>
          <p class="quiet" aria-live="polite">
            {count(terms.data.total, 'entry', 'entries')}. The counts are of pages, and lead to them.
          </p>
          <table class="list" aria-busy={terms.loading}>
            <thead>
              <tr>
                <th class="tick"><span class="hidden">Tick</span></th>
                <SortHead name="name" sort={sort} setSort={(sort) => set({ sort })}>Name</SortHead>
                <SortHead name="current_pages" sort={sort} setSort={(sort) => set({ sort })} highFirst class="number">Current</SortHead>
                <SortHead name="archived_pages" sort={sort} setSort={(sort) => set({ sort })} highFirst class="number">Archived</SortHead>
                {several && <th>Language</th>}
                <th>Address</th>
              </tr>
            </thead>
            <tbody>
              {terms.data.items.map((t) => (
                <tr key={t.id}>
                  <td class="tick"><input type="checkbox" aria-label={`Tick ${t.name}`} checked={has(t.id)} onChange={(e) => tick([t], e.currentTarget.checked)} /></td>
                  <td>{t.name}</td>
                  <td class="number">{t.current_pages ? <a href={pages(t, false)}>{t.current_pages}</a> : 0}</td>
                  <td class="number">{t.archived_pages ? <a href={pages(t, true)}>{t.archived_pages}</a> : 0}</td>
                  {several && <td>{t.language}</td>}
                  <td class="quiet path">
                    {t.url ?? ''}
                    {t.same_url > 0 && <span class="badge draft">shared with {count(t.same_url, 'other')}</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <Pager total={terms.data.total} offset={offset} limit={LIMIT} go={(offset) => set({ offset })} />
        </>
      )}
    </main>
  );
}
