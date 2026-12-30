// The types of a site's pages.
import { sitePath } from '@javert/shared/api';
import type { List, Site, TypeCount } from '@javert/shared/types';
import { useLoad } from './hooks';
import { NotYet, Problem } from './parts';
import { linkTo } from './route';
import { api } from './session';

export function Types({ site }: { site: Site }) {
  const types = useLoad((signal) => api.get<List<TypeCount>>(sitePath(site.name, '/types'), {}, signal), [site.name, site.revision]);
  const pages = (type: string, archived: boolean) => linkTo(['sites', site.name, 'pages'], { type, archived: archived ? 'true' : undefined });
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
            </tr>
          </thead>
          <tbody>
            {types.data.items.map((t) => (
              <tr key={t.type}>
                <td>{t.type}</td>
                <td class="number">{t.current_pages ? <a href={pages(t.type, false)}>{t.current_pages}</a> : 0}</td>
                <td class="number">{t.archived_pages ? <a href={pages(t.type, true)}>{t.archived_pages}</a> : 0}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <NotYet what="Changing types" />
    </main>
  );
}
