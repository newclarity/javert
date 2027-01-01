// The list of a site's posts and pages.
import { useEffect, useRef, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { List, Page, Part, SectionCount, Site, TypeCount } from '@javert/shared/types';
import { useLoad, useSettled } from './hooks';
import { count, day, KINDS, taxonomyLabel } from './labels';
import { allTerms, getAll } from './lists';
import { PageActions } from './page-actions';
import { Choice, Pager, Problem, SortHead } from './parts';
import { useTicked } from './plans';
import { linkTo, replaceQuery } from './route';
import { api } from './session';

const LIMIT = 50;
const SEARCH_DELAY = 200;

/** The kinds that the list shows, with posts and pages apart too. */
const SHOW: Record<string, string> = { page: KINDS.page!, posts: 'Posts', pages: 'Pages', ...KINDS };

/** The filters, and what each is when the address does not say. */
const USUAL = { q: '', kind: 'page', type: '', section: '', language: '', term: '', archived: 'false', draft: '', sort: '-date', offset: '0' };
type Filters = typeof USUAL;

function readFilters(query: URLSearchParams): Filters {
  const filters = { ...USUAL };
  for (const name of Object.keys(USUAL) as (keyof Filters)[]) filters[name] = query.get(name) ?? USUAL[name];
  return filters;
}

const offsetOf = (f: Filters) => Math.max(0, Math.floor(Number(f.offset)) || 0);

export function Posts({ site, query }: { site: Site; query: URLSearchParams }) {
  const filters = readFilters(query);
  const set = (changes: Partial<Filters>) => {
    // Another list starts at its beginning.
    const next = { ...filters, offset: USUAL.offset, ...changes };
    const changed = Object.entries(next).filter(([name, value]) => value !== USUAL[name as keyof Filters]);
    replaceQuery(['sites', site.name, 'pages'], Object.fromEntries(changed.map(([n, v]) => [n, v || 'any'])));
  };
  // "any" is in the address where a filter is off that is usually on.
  const wanted = (name: keyof Filters) => (filters[name] === 'any' ? '' : filters[name]);

  const [words, setWords] = useState(filters.q);
  const settled = useSettled(words.trim(), SEARCH_DELAY);
  const first = useRef(true);
  useEffect(() => {
    if (!first.current && settled !== filters.q) set({ q: settled });
    first.current = false;
  }, [settled]);

  const shown = wanted('kind');
  const apart = shown === 'posts' || shown === 'pages';
  const filter = {
    q: wanted('q'), kind: apart ? 'page' : shown, is_post: apart ? String(shown === 'posts') : '', type: wanted('type'), section: wanted('section'), language: wanted('language'),
    term: wanted('term'), archived: wanted('archived'), draft: wanted('draft'),
  };
  const pages = useLoad(
    (signal) =>
      api.get<Part<Page>>(
        sitePath(site.name, '/pages'),
        { ...filter, sort: filters.sort, offset: offsetOf(filters), limit: LIMIT },
        signal,
      ),
    [site.name, site.revision, query.toString()],
  );
  const choices = useLoad(async (signal) => {
    const [types, sections, terms] = await Promise.all([
      api.get<List<TypeCount>>(sitePath(site.name, '/types'), {}, signal),
      api.get<List<SectionCount>>(sitePath(site.name, '/sections'), {}, signal),
      allTerms(site.name, signal),
    ]);
    return { types: types.items, sections: sections.items, terms };
  }, [site.name, site.revision]);

  const languages = site.languages ?? [];
  const taxonomies = [...new Set(site.taxonomies?.map((t) => t.name))];
  const isFiltered = Object.entries(filters).some(([name, value]) => name !== 'sort' && name !== 'offset' && value !== USUAL[name as keyof Filters]);
  const { data } = pages;
  const { ticked, has, tick, clear } = useTicked<Page>((signal) => getAll<Page>(sitePath(site.name, '/pages'), { sort: 'path' }, signal), site.revision);
  return (
    <main>
      <div class="filters" role="search">
        <label class="choice grow">
          <span>Search titles</span>
          <input type="search" value={words} onInput={(e) => setWords(e.currentTarget.value)} />
        </label>
        <Choice label="Archived" value={wanted('archived')} set={(archived) => set({ archived })}
          options={[['false', 'Current'], ['true', 'Archived'], ['', 'Both']]} />
        <Choice label="Drafts" value={wanted('draft')} set={(draft) => set({ draft })}
          options={[['', 'Drafts too'], ['true', 'Only drafts'], ['false', 'No drafts']]} />
        <Choice label="Type" value={wanted('type')} set={(type) => set({ type })}
          options={[['', 'All types'], ...(choices.data?.types ?? []).map((t): [string, string] => [t.type, t.type])]} />
        <Choice label="Section" value={wanted('section')} set={(section) => set({ section })}
          options={[['', 'All sections'], ...(choices.data?.sections ?? []).filter((s) => s.section).map((s): [string, string] => [s.section, s.section])]} />
        {languages.length > 1 && (
          <Choice label="Language" value={wanted('language')} set={(language) => set({ language })}
            options={[['', 'All languages'], ...languages.map((l): [string, string] => [l.name, l.name])]} />
        )}
        <label class="choice">
          <span>Topic or tag</span>
          <select value={wanted('term')} onChange={(e) => set({ term: e.currentTarget.value })}>
            <option value="">Any</option>
            {taxonomies.map((taxonomy) => (
              <optgroup key={taxonomy} label={taxonomyLabel(taxonomy, taxonomies)}>
                {choices.data?.terms
                  .filter((t) => t.taxonomy.toLowerCase() === taxonomy.toLowerCase())
                  .map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.name}
                      {languages.length > 1 ? ` (${t.language})` : ''}
                    </option>
                  ))}
              </optgroup>
            ))}
          </select>
        </label>
        <Choice label="Show" value={shown} set={(kind) => set({ kind })} options={[...Object.entries(SHOW), ['', 'Everything']]} />
        {isFiltered && (
          <button
            onClick={() => {
              setWords('');
              replaceQuery(['sites', site.name, 'pages'], {});
            }}
          >
            Clear
          </button>
        )}
      </div>
      <Problem error={pages.error} again={pages.again} />
      <Problem error={choices.error} again={choices.again} />
      {data && (
        <>
          <div class="row spread">
            <p class="quiet" aria-live="polite">
              {count(data.total, shown === 'posts' ? 'post' : 'page')}
            </p>
            <a class="button" href={linkTo(['sites', site.name, 'new'])}>New post</a>
          </div>
          <PageActions site={site} ticked={ticked} clear={clear} total={data.total} terms={choices.data?.terms ?? []}
            filter={Object.fromEntries(Object.entries(filter).filter(([, value]) => value !== ''))} />
          <table class="list" aria-busy={pages.loading}>
            <thead>
              <tr>
                <th class="tick">
                  <input type="checkbox" aria-label="Tick all on this page" checked={data.items.length > 0 && data.items.every((p) => has(p.id))}
                    onChange={(e) => tick(data.items, e.currentTarget.checked)} />
                </th>
                <SortHead name="title" sort={filters.sort} setSort={(sort) => set({ sort })}>
                  Title
                </SortHead>
                <SortHead name="date" sort={filters.sort} setSort={(sort) => set({ sort })} highFirst class="day">
                  Date
                </SortHead>
                <th>Type</th>
                <th>Section</th>
                {languages.length > 1 && <th>Language</th>}
              </tr>
            </thead>
            <tbody>
              {data.items.map((p) => (
                <tr key={p.id}>
                  <td class="tick"><input type="checkbox" aria-label={`Tick ${p.title || p.path}`} checked={has(p.id)} onChange={(e) => tick([p], e.currentTarget.checked)} /></td>
                  <td>
                    <a href={linkTo(['sites', site.name, 'pages', p.id])}>{p.title || p.slug || p.path}</a>
                    {p.archived && <span class="badge">archived</span>}
                    {p.draft && <span class="badge draft">draft</span>}
                    <div class="quiet path">{p.path}</div>
                  </td>
                  <td class="day">{day(p.date)}</td>
                  <td>{p.type}</td>
                  <td>{p.section}</td>
                  {languages.length > 1 && <td>{p.language}</td>}
                </tr>
              ))}
            </tbody>
          </table>
          {data.total === 0 && <p>No pages match.</p>}
          <Pager total={data.total} offset={offsetOf(filters)} limit={LIMIT} go={(offset) => set({ offset: String(offset) })} />
        </>
      )}
    </main>
  );
}
