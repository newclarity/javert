// Changes many pages at once: those that are ticked, or all that a filter finds.
import { useState } from 'preact/hooks';
import type { Page, Site, Term } from '@javert/shared/types';
import type { PlanRequest } from '@javert/shared/writes';
import { TermsField } from './editor';
import { count, taxonomyLabel } from './labels';
import { Choice, NotYet, Problem } from './parts';
import { usePlanner } from './plans';

interface PageActionsProps {
  site: Site;
  ticked: Page[];
  clear: () => void;
  /** How many pages the filters find, and the filters, as GET /pages takes them. */
  total: number;
  filter: Record<string, string>;
  terms: Term[];
}

export function PageActions({ site, ticked, clear, total, filter, terms }: PageActionsProps) {
  const planner = usePlanner(site.name);
  const [open, setOpen] = useState(false);
  const [all, setAll] = useState(false);
  const [archived, setArchived] = useState('');
  const [draft, setDraft] = useState('');
  const [type, setType] = useState('');
  const [add, setAdd] = useState<Record<string, string[]>>({});
  const [remove, setRemove] = useState<number[]>([]);
  if (planner.there === null) return null;
  if (!planner.there) return <NotYet what="Changing several posts at once" />;
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  const languages = [...new Set(ticked.map((p) => p.language))];
  // Terms belong to a language, so they can be added only if there is just one.
  const language = (all ? filter.language : languages.length === 1 ? languages[0] : undefined) ?? (site.languages?.length === 1 ? site.languages[0]!.name : undefined);
  const added = Object.fromEntries(Object.entries(add).filter(([, list]) => list.length > 0));
  const nothing = !archived && !draft && !type.trim() && Object.keys(added).length === 0 && remove.length === 0;
  const request = (): PlanRequest => ({
    kind: 'edit_pages',
    pages: all ? { filter: Object.fromEntries(Object.entries(filter).map(([n, v]) => [n, n === 'term' ? Number(v) : n === 'archived' || n === 'draft' || n === 'is_post' ? v === 'true' : v])) } : { ids: ticked.map((p) => p.id) },
    ...((draft === 'true' || type.trim()) && { set: { ...(draft === 'true' && { draft: true }), ...(type.trim() && { type: type.trim() }) } }),
    ...(draft === 'false' && { unset: ['draft'] }),
    ...(archived && { archived: archived === 'true' }),
    ...(Object.keys(added).length > 0 && { add_terms: added }),
    ...(remove.length > 0 && { remove_terms: remove }),
  });
  const label = all ? `all ${count(total, 'page')} found` : count(ticked.length, 'page');
  return (
    <section class="actions" aria-label="Change several posts">
      <div class="row">
        <button aria-expanded={open} onClick={() => setOpen(!open)}>Change several…</button>
        {ticked.length > 0 && <span>{ticked.length} ticked</span>}
        {ticked.length > 0 && <button onClick={clear}>Untick all</button>}
      </div>
      {open && (
        <form class="action-form" onSubmit={(e) => { e.preventDefault(); void planner.plan(request()); }}>
          <div class="row">
            <label class="check"><input type="radio" name="which" checked={!all} onChange={() => setAll(false)} /><span>Those ticked ({ticked.length})</span></label>
            <label class="check"><input type="radio" name="which" checked={all} onChange={() => setAll(true)} /><span>All that the filters find ({total})</span></label>
          </div>
          <div class="row">
            <Choice label="Archived" value={archived} set={setArchived} options={[['', 'Leave as it is'], ['true', 'Archive'], ['false', 'Make current again']]} />
            <Choice label="Draft" value={draft} set={setDraft} options={[['', 'Leave as it is'], ['true', 'Make a draft'], ['false', 'No longer a draft']]} />
            <label class="choice"><span>Type</span><input value={type} placeholder="Leave as it is" onInput={(e) => setType(e.currentTarget.value)} /></label>
          </div>
          {language === undefined ? (
            <p class="quiet">To change topics and tags, pick pages of one language.</p>
          ) : (
            <>
              {names.map((name) => (
                <TermsField key={name} site={site} language={language} taxonomy={name} label={`Add ${taxonomyLabel(name, names).toLowerCase()}`}
                  chosen={add[name] ?? []} choose={(list) => setAdd({ ...add, [name]: list })} />
              ))}
              <fieldset class="terms">
                <legend>Take off</legend>
                {remove.map((id) => (
                  <span class="chip" key={id}>
                    {terms.find((t) => t.id === id)?.name}
                    <button type="button" aria-label="Leave it on" onClick={() => setRemove(remove.filter((r) => r !== id))}>×</button>
                  </span>
                ))}
                <select value="" aria-label="Take off" onChange={(e) => setRemove([...new Set([...remove, Number(e.currentTarget.value)])])}>
                  <option value="">Pick…</option>
                  {names.map((name) => (
                    <optgroup key={name} label={taxonomyLabel(name, names)}>
                      {terms.filter((t) => t.language === language && t.taxonomy.toLowerCase() === name.toLowerCase()).map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                    </optgroup>
                  ))}
                </select>
              </fieldset>
            </>
          )}
          <button class="main" disabled={planner.busy || nothing || (all ? total === 0 : ticked.length === 0)}>
            {planner.busy ? 'Looking…' : `Show what would change in ${label}`}
          </button>
        </form>
      )}
      <Problem error={planner.error} />
    </section>
  );
}
