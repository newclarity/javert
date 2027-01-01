// What can be done with the topics or tags that are ticked. Each makes a plan.
import { useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { Page, Site, Term } from '@javert/shared/types';
import type { PlanRequest } from '@javert/shared/writes';
import { useLoad } from './hooks';
import { count, taxonomyLabel } from './labels';
import { allTerms, getAll } from './lists';
import { NotYet, Problem } from './parts';
import { usePlanner } from './plans';

type Action = 'rename' | 'merge' | 'split' | 'remove' | 'move';

interface TermActionsProps {
  site: Site;
  taxonomy: string;
  ticked: Term[];
  clear: () => void;
}

export function TermActions({ site, taxonomy, ticked, clear }: TermActionsProps) {
  const [action, setAction] = useState<Action | null>(null);
  const [redirects, setRedirects] = useState(true);
  const planner = usePlanner(site.name);
  if (planner.there === null) return null;
  if (!planner.there) return <NotYet what="Renaming, merging, splitting and removing" />;
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  const languages = new Set(ticked.map((t) => t.language));
  const language = ticked[0]?.language ?? '';
  const one = ticked.length === 1 ? ticked[0]! : null;
  const plan = (request: PlanRequest) => planner.plan(redirects ? request : ({ ...request, redirects: false } as PlanRequest));
  const choices: [Action, string, boolean][] = [
    ['rename', 'Rename…', one !== null],
    ['merge', 'Merge…', ticked.length > 1],
    ['split', 'Split…', one !== null],
    ['remove', 'Remove…', one !== null],
    ['move', `Move out of ${taxonomyLabel(taxonomy, names)}…`, ticked.length > 0],
  ];
  const props = { site, taxonomy, language, ticked, plan, busy: planner.busy };
  // The form is made anew for other terms, so that it holds nothing about those before.
  const key = `${action} ${ticked.map((t) => t.id).join()}`;
  const allowed = choices.some(([name, , ok]) => name === action && ok);
  return (
    <section class="actions" aria-label="What to do with those that are ticked">
      <div class="row">
        <span>{ticked.length === 0 ? 'Tick entries to change them.' : `${ticked.length} ticked`}</span>
        {choices.map(([name, label, ok]) => (
          <button key={name} disabled={!ok || languages.size > 1} aria-pressed={action === name && ok} onClick={() => setAction(action === name ? null : name)}>
            {label}
          </button>
        ))}
        {ticked.length > 0 && <button onClick={clear}>Untick all</button>}
      </div>
      {languages.size > 1 && <p class="quiet">Those that are ticked are in several languages. Change one language at a time.</p>}
      {allowed && languages.size === 1 && (
        <div class="action-form">
          <label class="check">
            <input type="checkbox" checked={redirects} onChange={(e) => setRedirects(e.currentTarget.checked)} />
            <span>Redirect the old addresses</span>
          </label>
          {action === 'rename' && <Rename key={key} {...props} />}
          {action === 'merge' && <Merge key={key} {...props} />}
          {action === 'split' && <Split key={key} {...props} />}
          {action === 'remove' && <Remove key={key} {...props} />}
          {action === 'move' && <Move key={key} {...props} />}
        </div>
      )}
      <Problem error={planner.error} />
    </section>
  );
}

interface FormProps {
  site: Site;
  taxonomy: string;
  language: string;
  /** At least one, all in one language. */
  ticked: Term[];
  plan: (request: PlanRequest) => void;
  busy: boolean;
}

const submit = (run: () => void) => (e: Event) => {
  e.preventDefault();
  run();
};

function Go({ busy, ready = true }: { busy: boolean; ready?: boolean }) {
  return <button class="main" disabled={busy || !ready}>{busy ? 'Looking…' : 'Show what would change'}</button>;
}

/** The other terms of the same taxonomy and language. */
function useOthers({ site, taxonomy, language, ticked }: FormProps): Term[] {
  const terms = useLoad((signal) => allTerms(site.name, signal), [site.name, site.revision, site.version]);
  return (terms.data ?? []).filter(
    (t) => t.taxonomy.toLowerCase() === taxonomy.toLowerCase() && t.language === language && !ticked.some((x) => x.id === t.id),
  );
}

function Rename({ ticked, plan, busy, ...rest }: FormProps) {
  const term = ticked[0]!;
  const [name, setName] = useState(term.name);
  const others = useOthers({ ticked, plan, busy, ...rest });
  const same = others.find((t) => t.name.toLowerCase() === name.trim().toLowerCase());
  return (
    <form class="row" onSubmit={submit(() => plan({ kind: 'rename_term', term: term.id, name: name.trim() }))}>
      <label class="choice">
        <span>New name for “{term.name}”</span>
        <input value={name} onInput={(e) => setName(e.currentTarget.value)} required autofocus />
      </label>
      <Go busy={busy} ready={name.trim() !== '' && name.trim() !== term.name} />
      {same && <p class="quiet">There is a “{same.name}” already, so this merges the two.</p>}
    </form>
  );
}

function Merge({ ticked, plan, busy }: FormProps) {
  // Most pages change least if the one that most of them have stays.
  const [into, setInto] = useState(() => ticked.toSorted((a, b) => b.current_pages + b.archived_pages - a.current_pages - a.archived_pages)[0]!.id);
  return (
    <form class="row" onSubmit={submit(() => plan({ kind: 'merge_terms', terms: ticked.map((t) => t.id).filter((id) => id !== into), into }))}>
      <label class="choice">
        <span>Merge {ticked.length} into</span>
        <select value={into} onChange={(e) => setInto(Number(e.currentTarget.value))}>
          {ticked.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
        </select>
      </label>
      <Go busy={busy} />
    </form>
  );
}

function Remove(props: FormProps) {
  const { site, taxonomy, ticked, plan, busy } = props;
  const term = ticked[0]!;
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  const [to, setTo] = useState('');
  const others = useOthers(props);
  return (
    <form class="row" onSubmit={submit(() => plan({ kind: 'remove_term', term: term.id, ...(to && { redirect_to: Number(to) }) }))}>
      <label class="choice">
        <span>Take “{term.name}” off all its pages, and send visitors to</span>
        <select value={to} onChange={(e) => setTo(e.currentTarget.value)}>
          <option value="">the list of all {taxonomyLabel(taxonomy, names).toLowerCase()}</option>
          {others.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
        </select>
      </label>
      <Go busy={busy} />
    </form>
  );
}

function Move({ site, taxonomy, language, ticked, plan, busy }: FormProps) {
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  const [to, setTo] = useState(names.find((n) => n !== taxonomy) ?? '');
  const [all, setAll] = useState(false);
  const from = taxonomyLabel(taxonomy, names);
  return (
    <form class="row" onSubmit={submit(() => plan({ kind: 'move_terms', language, from: taxonomy, to: to.trim(), ...(!all && { terms: ticked.map((t) => t.id) }) }))}>
      <label class="choice">
        <span>Move them to the taxonomy, by its name in the Hugo config</span>
        <input list="taxonomies" value={to} onInput={(e) => setTo(e.currentTarget.value)} required />
        <datalist id="taxonomies">{names.filter((n) => n !== taxonomy).map((n) => <option key={n} value={n}>{taxonomyLabel(n, names)}</option>)}</datalist>
      </label>
      <label class="check">
        <input type="checkbox" checked={all} onChange={(e) => setAll(e.currentTarget.checked)} />
        <span>All {from.toLowerCase()}, not only those ticked</span>
      </label>
      <Go busy={busy} ready={to.trim() !== '' && to.trim() !== taxonomy} />
    </form>
  );
}

function Split({ site, ticked, plan, busy }: FormProps) {
  const term = ticked[0]!;
  const [text, setText] = useState('');
  const [redirect, setRedirect] = useState('');
  /** Which new terms a page does not get. It gets all others. */
  const [without, setWithout] = useState<Record<number, string[]>>({});
  const pages = useLoad((signal) => getAll<Page>(sitePath(site.name, '/pages'), { term: String(term.id), sort: 'title' }, signal), [site.name, term.id]);
  const into = [...new Set(text.split('\n').map((n) => n.trim()).filter(Boolean))];
  const kept = (page: number) => into.filter((name) => !(without[page] ?? []).includes(name));
  const list = pages.data ?? [];
  const special = list.filter((p) => kept(p.id).length < into.length);
  const empty = list.filter((p) => kept(p.id).length === 0);
  return (
    <form class="stack" onSubmit={submit(() => plan({
      kind: 'split_term', term: term.id, into,
      ...(special.length > 0 && { pages: special.map((p) => ({ page: p.id, into: kept(p.id) })) }),
      ...(into.includes(redirect) ? { redirect_to: redirect } : into[0] && { redirect_to: into[0] }),
    }))}>
      <label>
        <span>Split “{term.name}” into these, one on each line</span>
        <textarea rows={3} value={text} onInput={(e) => setText(e.currentTarget.value)} autofocus />
      </label>
      {into.length > 1 && (
        <>
          <label>
            <span>Send visitors of the old address to</span>
            <select value={into.includes(redirect) ? redirect : into[0]} onChange={(e) => setRedirect(e.currentTarget.value)}>
              {into.map((name) => <option key={name}>{name}</option>)}
            </select>
          </label>
          <Problem error={pages.error} again={pages.again} />
          <div class="scroll">
            <table class="list">
              <thead>
                <tr><th>Which pages get which</th>{into.map((name) => <th key={name}>{name}</th>)}</tr>
              </thead>
              <tbody>
                {list.map((p) => (
                  <tr key={p.id}>
                    <td>{p.title || p.path}{p.archived && <span class="badge">archived</span>}</td>
                    {into.map((name) => (
                      <td key={name}>
                        <input type="checkbox" aria-label={`${name} for ${p.title || p.path}`} checked={kept(p.id).includes(name)}
                          onChange={(e) => {
                            const others = (without[p.id] ?? []).filter((n) => n !== name);
                            setWithout({ ...without, [p.id]: e.currentTarget.checked ? others : [...others, name] });
                          }} />
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {empty.length > 0 && <p class="quiet">{count(empty.length, 'page')} would get none of them.</p>}
        </>
      )}
      <Go busy={busy} ready={into.length > 1 && pages.data !== null} />
    </form>
  );
}
