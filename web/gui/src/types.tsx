// The types of a site's pages.
import { useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { List, Site, TypeCount } from '@javert/shared/types';
import { useLoad } from './hooks';
import { NotYet, Problem } from './parts';
import { usePlanner } from './plans';
import { linkTo } from './route';
import { api } from './session';

export function Types({ site }: { site: Site }) {
  const types = useLoad((signal) => api.get<List<TypeCount>>(sitePath(site.name, '/types'), {}, signal), [site.name, site.revision]);
  const pages = (type: string, archived: boolean) => linkTo(['sites', site.name, 'pages'], { type, archived: archived ? 'true' : undefined });
  const planner = usePlanner(site.name);
  const [changing, setChanging] = useState<string | null>(null);
  const [to, setTo] = useState('');
  const start = (type: string) => {
    setChanging(type);
    setTo('');
    planner.clear();
  };
  const change = (e: Event) => {
    e.preventDefault();
    const which = { pages: { filter: { kind: 'page', type: changing! } } };
    // Without a type of its own, a page has that of its section.
    void planner.plan(to.trim() ? { kind: 'edit_pages', ...which, set: { type: to.trim() } } : { kind: 'edit_pages', ...which, unset: ['type'] });
  };
  return (
    <main>
      <Problem error={types.error} again={types.again} />
      {types.data && (
        <table class="list narrow">
          <thead>
            <tr>
              <th>Type</th>
              <th class="number">Current</th>
              <th class="number">Archived</th>
              <th><span class="hidden">Change</span></th>
            </tr>
          </thead>
          <tbody>
            {types.data.items.map((t) => (
              <tr key={t.type}>
                <td>{t.type}</td>
                <td class="number">{t.current_pages ? <a href={pages(t.type, false)}>{t.current_pages}</a> : 0}</td>
                <td class="number">{t.archived_pages ? <a href={pages(t.type, true)}>{t.archived_pages}</a> : 0}</td>
                <td>{planner.there && <button onClick={() => start(t.type)}>Change…</button>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {planner.there === false && <NotYet what="Changing types" />}
      {changing !== null && (
        <form class="actions stack" onSubmit={change}>
          <label>
            <span>New type for all pages of type “{changing}”</span>
            <input list="types" value={to} onInput={(e) => setTo(e.currentTarget.value)} placeholder="None: use that of the section" autofocus />
            <datalist id="types">{types.data?.items.filter((t) => t.type !== changing).map((t) => <option key={t.type} value={t.type} />)}</datalist>
          </label>
          <p class="quiet">Give it the name of another type to merge the two. To split a type, filter the posts by it and use “Change several”.</p>
          <div class="row">
            <button class="main" disabled={planner.busy || to.trim() === changing}>{planner.busy ? 'Looking…' : 'Show what would change'}</button>
            <button type="button" onClick={() => setChanging(null)}>Cancel</button>
          </div>
        </form>
      )}
      <Problem error={planner.error} />
    </main>
  );
}
