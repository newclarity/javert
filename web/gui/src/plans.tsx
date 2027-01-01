// Plans: what a change would do to the site's files, shown before it is
// carried out; and the history of what was changed, to undo it.
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, sitePath } from '@javert/shared/api';
import type { Page, Site } from '@javert/shared/types';
import { movedOf, SiteWrites, type Plan, type PlannedFile, type PlanRequest } from '@javert/shared/writes';
import { useFeature, useLoad } from './hooks';
import { count } from './labels';
import { getAll } from './lists';
import { Moved } from './moved';
import { NotYet, Pager, Problem } from './parts';
import { linkTo, replaceQuery } from './route';
import { api, noticeExpiry } from './session';

const FILES = 100;
const CHANGES = 50;

/** Whether the same request can work a moment later. */
const canRetry = (error: unknown) => error instanceof ApiError && error.code === 'urls_unknown';

/** Makes a plan and shows it. Nothing is changed by that. */
export function usePlanner(site: string) {
  const there = useFeature('POST /sites/{site}/plans');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const last = useRef<PlanRequest | null>(null);
  const plan = async (request: PlanRequest) => {
    last.current = request;
    setBusy(true);
    setError(null);
    try {
      const made = await new SiteWrites(api, site).plan(request);
      location.hash = linkTo(['sites', site, 'plans', made.id]);
    } catch (e) {
      noticeExpiry(e);
      setError(e);
    }
    setBusy(false);
  };
  return { there, busy, error, plan, clear: () => setError(null), again: canRetry(error) ? () => void plan(last.current!) : undefined };
}

const ACTIONS = { created: 'New', changed: 'Changed', deleted: 'Deleted' };

export function PlanPage({ site, id, reload }: { site: Site; id: string; reload: () => void }) {
  const writes = new SiteWrites(api, site.name);
  const [offset, setOffset] = useState(0);
  const loaded = useLoad((signal) => writes.getPlan(id, FILES, offset, signal), [site.name, id, offset]);
  const [change, setChange] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const plan = loaded.data;
  const [since] = useState(site.revision);
  const done = change ?? plan?.change ?? null;

  const carryOut = async () => {
    setBusy(true);
    setError(null);
    try {
      const made = await writes.carryOut(id);
      setChange(made.id);
      reload();
    } catch (e) {
      noticeExpiry(e);
      setError(e);
    }
    setBusy(false);
  };
  if (!plan) return <main><Problem error={loaded.error} again={loaded.again} /></main>;
  return (
    <main>
      <h1>{plan.summary}</h1>
      {done === null ? (
        <p>This is what it would change. Nothing is changed yet.</p>
      ) : (
        <p class="done" role="status">
          Done. {count(plan.files.total, 'file')} changed. You can undo it under{' '}
          <a href={linkTo(['sites', site.name, 'history'])}>History</a>.
        </p>
      )}
      {done === null && !busy && site.revision !== since && (
        <p class="not-yet" role="status">The site was changed since, so this may be out of date. Javert checks that before it changes anything.</p>
      )}
      <Problem error={error} again={canRetry(error) ? carryOut : undefined} />
      {done === null && (
        <p class="row">
          <button class="main" disabled={busy || plan.files.total === 0} onClick={carryOut}>
            {busy ? 'Changing the files…' : `Change ${count(plan.files.total, 'file')}`}
          </button>
          <button onClick={() => history.back()}>Back</button>
        </p>
      )}
      {plan.warnings.length > 0 && (
        <>
          <h2>Look at these first</h2>
          <ul class="warnings">
            {plan.warnings.map((w, i) => (
              <li key={i}>
                {w.message}
                {w.path && <div class="quiet path">{w.path}</div>}
              </li>
            ))}
          </ul>
        </>
      )}
      {plan.redirects.length > 0 && (
        <details open={plan.redirects.length <= 10}>
          <summary>{count(plan.redirects.length, 'redirect')} from old addresses</summary>
          <ul>
            {plan.redirects.map((r) => (
              <li key={r.from}>
                <span class="path">{r.from}</span> → <span class="path">{r.to}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
      <h2>{count(plan.files.total, 'file')}</h2>
      <PlannedFiles site={site} plan={plan} />
      <Pager total={plan.files.total} offset={offset} limit={FILES} go={setOffset} />
    </main>
  );
}

function PlannedFiles({ site, plan }: { site: Site; plan: Plan }) {
  const some = plan.files.items.some((f) => f.page !== undefined);
  const titles = useLoad(
    async (signal) => new Map(some ? (await getAll<Page>(sitePath(site.name, '/pages'), { sort: 'path' }, signal)).map((p) => [p.id, p.title]) : []),
    [site.name, some],
  );
  return (
    <table class="list">
      <thead>
        <tr>
          <th>File</th>
          <th>What changes</th>
        </tr>
      </thead>
      <tbody>
        {plan.files.items.map((f) => (
          <tr key={f.path}>
            <td>
              <FileName site={site} file={f} title={f.page === undefined ? null : titles.data?.get(f.page)} />
              <span class={`badge ${f.action}`}>{ACTIONS[f.action]}</span>
            </td>
            <td>
              {f.text_changed && <div><span class="badge draft">text changes</span></div>}
              {f.keys.map((k) => (
                <div key={k.key} class="key">
                  <code>{k.key}</code> {'before' in k && <del>{show(k.before)}</del>} {'after' in k && <ins>{show(k.after)}</ins>}
                </div>
              ))}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** Shows a page by its title, and any other file by its path. */
function FileName({ site, file, title }: { site: Site; file: PlannedFile; title: string | null | undefined }) {
  const { page } = file;
  if (page === undefined) return <span class="path">{file.path}</span>;
  return (
    <>
      <a href={linkTo(['sites', site.name, 'pages', page])}>{title || file.path}</a>
      <div class="quiet path">{file.path}</div>
    </>
  );
}

function show(value: unknown): string {
  if (value === null) return 'empty';
  if (Array.isArray(value)) return value.map(show).join(', ') || 'none';
  return typeof value === 'string' ? value : JSON.stringify(value);
}

export function History({ site, query }: { site: Site; query: URLSearchParams }) {
  const there = useFeature('GET /sites/{site}/changes');
  if (there === null) return null;
  return there ? <Changes site={site} query={query} /> : <main><NotYet what="The history" /></main>;
}

function Changes({ site, query }: { site: Site; query: URLSearchParams }) {
  const offset = Math.max(0, Math.floor(Number(query.get('offset'))) || 0);
  const list = useLoad((signal) => new SiteWrites(api, site.name).changes(CHANGES, offset, signal), [site.name, site.revision, offset]);
  const planner = usePlanner(site.name);
  const [undoing, setUndoing] = useState(0);
  const moved = movedOf(planner.error);
  const undo = (change: number) => {
    setUndoing(change);
    void planner.plan({ kind: 'undo', change });
  };
  return (
    <main>
      <h1>History</h1>
      {site.unsaved_edits && (
        <div class="problem">
          <strong>The site’s database has edits that are not in its files yet.</strong>
          <button disabled={planner.busy} onClick={() => planner.plan({ kind: 'database_edits' })}>Show them</button>
        </div>
      )}
      <Problem error={list.error} again={list.again} />
      {moved ? (
        <Moved pages={moved} title="Undoing this would change an address that is online, so nothing was undone." action="Undo and redirect the old URL…"
          busy={planner.busy} redirect={() => planner.plan({ kind: 'undo', change: undoing, redirect: true })} cancel={planner.clear}>
          You will see what changes first.
        </Moved>
      ) : (
        <Problem error={planner.error} again={planner.again} />
      )}
      {list.data?.total === 0 && <p>Nothing was changed with Javert yet.</p>}
      {list.data && list.data.total > 0 && (
        <table class="list">
          <thead>
            <tr>
              <th>When</th>
              <th>What</th>
              <th class="number">Files</th>
              <th>By</th>
              <th><span class="hidden">Undo</span></th>
            </tr>
          </thead>
          <tbody>
            {list.data.items.map((c) => (
              <tr key={c.id}>
                <td class="day">{new Date(c.time).toLocaleString()}</td>
                <td>{c.message}{c.undone && <span class="badge">undone</span>}{c.reason && <div class="quiet">{c.reason}</div>}</td>
                <td class="number" title={c.files.join('\n')}>{c.files.length}</td>
                <td>{c.author}<div class="quiet">{c.source?.name || c.source?.kind}</div></td>
                <td>{!c.undone && !c.erased && <button disabled={planner.busy} onClick={() => undo(c.id)}>Undo…</button>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {!site.unsaved_edits && (
        // The service notices such edits only when it reads the site's files or
        // is asked to change something, so this is always here.
        <p class="quiet">
          Did you edit the site’s database with another program?{' '}
          <button disabled={planner.busy} onClick={() => planner.plan({ kind: 'database_edits' })}>Show those edits</button>
        </p>
      )}
      <Pager total={list.data?.total ?? 0} offset={offset} limit={CHANGES} go={(offset) => replaceQuery(['sites', site.name, 'history'], { offset })} />
    </main>
  );
}

/**
 * A list where rows can be ticked. After the site changed, all says what there
 * is now: a row that is gone is forgotten, and the others stay ticked.
 */
export function useTicked<T extends { id: number }>(all: (signal: AbortSignal) => Promise<T[]>, revision: string | undefined) {
  const [ticked, setTicked] = useState<Map<number, T>>(new Map());
  useEffect(() => {
    if (ticked.size === 0) return;
    const stop = new AbortController();
    all(stop.signal).then(
      (items) => setTicked((old) => new Map(items.filter((i) => old.has(i.id)).map((i) => [i.id, i]))),
      () => stop.signal.aborted || setTicked(new Map()),
    );
    return () => stop.abort();
  }, [revision]);
  const tick = (items: T[], on: boolean) =>
    setTicked((old) => {
      const next = new Map(old);
      for (const item of items) on ? next.set(item.id, item) : next.delete(item.id);
      return next;
    });
  return { ticked: [...ticked.values()], has: (id: number) => ticked.has(id), tick, clear: () => setTicked(new Map()) };
}

