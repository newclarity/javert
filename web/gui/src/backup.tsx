// Backups of what is not published yet: how they are going, the list of them,
// and getting files back from one.
import { useEffect, useState } from 'preact/hooks';
import { ApiError } from '@javert/shared/api';
import type { Site } from '@javert/shared/types';
import { movedOf, SiteWrites, type Backup, type BackupFile, type BackupItem, type FileSide, type Restored } from '@javert/shared/writes';
import { diff, fold } from './diff';
import { useFeature, useLoad } from './hooks';
import { count } from './labels';
import { Moved, Redirected } from './moved';
import { NotYet, Pager, Problem } from './parts';
import { usePlanner } from './plans';
import { linkTo, replaceQuery } from './route';
import { api, noticeExpiry } from './session';

const REQUEST = 'GET /sites/{site}/backup';
const ASK_EVERY = 1000;
/** How often to look whether Javert made one by itself. */
const LOOK_EVERY = 30_000;
const BACKUPS = 50;
const FILES = 100;

const at = (time: string) => new Date(time).toLocaleString();

/** Reminds of the question about a public repository, which is on the Site page. */
export function BackupNotice({ site }: { site: Site }) {
  const there = useFeature(REQUEST);
  const writes = new SiteWrites(api, site.name);
  // Nobody is told if this fails: the Site page says so.
  const { data, again } = useLoad(async (signal) => (there ? writes.backup(signal) : null), [site.name, site.version, there]);
  const [hidden, setHidden] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  if (data?.state !== 'ask' || data.visibility === null || data.dismissed || hidden) return null;
  const dismiss = async () => {
    setBusy(true);
    setError(null);
    try {
      await writes.setBackup({ dismissed: true }, data.etag);
      setHidden(true);
    } catch (e) {
      noticeExpiry(e);
      // Something else was changed in the settings, so what is there now decides.
      if (!(e instanceof ApiError && e.code === 'file_changed')) setError(e);
      await again();
    }
    setBusy(false);
  };
  return (
    <div class="newer row" role="status">
      <span>Your unpublished posts are not backed up. <a href={linkTo(['sites', site.name, 'about'])}>Decide on the Site page</a></span>
      <button disabled={busy} onClick={dismiss}>Don’t show again</button>
      <Problem error={error} />
    </div>
  );
}

/** How the backups of a site are going, with their switch. */
export function Backups({ site }: { site: Site }) {
  const there = useFeature(REQUEST);
  if (there === null) return null;
  return (
    <section aria-label="Backups">
      <h2>Backups</h2>
      {there ? <State site={site} /> : <NotYet what="Backing up" />}
    </section>
  );
}

function State({ site }: { site: Site }) {
  const writes = new SiteWrites(api, site.name);
  const loaded = useLoad((signal) => writes.backup(signal), [site.name, site.revision]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [nothing, setNothing] = useState(false);
  const [starting, setStarting] = useState(false);
  /** Whether one backup was refused because of the question, while automatic ones are off. */
  const [asked, setAsked] = useState(false);
  const { data } = loaded;
  useEffect(() => {
    if (!data || loaded.loading || (data.state !== 'on' && !data.running && data.visibility !== null)) return;
    const timer = setTimeout(loaded.again, data.running ? ASK_EVERY : LOOK_EVERY);
    return () => clearTimeout(timer);
  }, [data, loaded.loading]);

  const act = async (what: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    setNothing(false);
    setAsked(false);
    try {
      await what();
    } catch (e) {
      noticeExpiry(e);
      // The question comes with what is loaded again.
      const code = e instanceof ApiError ? e.code : '';
      if (code === 'file_changed') setError(new ApiError(412, 'backup_changed', 'The backup settings were changed since you opened them'));
      else if (code === 'needs_confirmation') setAsked(true);
      else setError(e);
    }
    // Another change goes by the settings as they are now.
    await loaded.again();
    setBusy(false);
  };
  if (!data) return <Problem error={loaded.error} again={loaded.again} />;
  const backUp = async () => {
    setStarting(true);
    await writes.backUp().then((isNew) => setNothing(!isNew)).finally(() => setStarting(false));
  };
  const set = (enabled: boolean) => void act(() => writes.setBackup({ enabled }, data.etag));
  const running = data.running || starting;
  const isAsked = data.visibility !== null && (data.state === 'ask' || asked);
  return (
    <>
      {isAsked ? (
        <Question key={data.repository} backup={data} busy={busy} action={data.state === 'ask' ? 'Turn on backups' : 'Back up now'}
          yes={() => act(async () => {
            await writes.setBackup(data.state === 'ask' ? { enabled: true, allow_public: true } : { allow_public: true }, data.etag);
            // After a yes to automatic ones, the service makes the first by itself.
            if (data.state !== 'ask') await backUp();
          })}
          no={() => (data.state === 'ask' ? set(false) : setAsked(false))} />
      ) : (
        <>
          <p class="quiet">What you save and have not published is pushed to {data.repository ? <code>{data.repository}</code> : 'the site’s repository'}, outside its branches.</p>
          <p role="status">{stateOf({ ...data, running }, nothing)}</p>
          {data.left_out.length > 0 && (
            <details class="quiet">
              <summary>{count(data.left_out.length, 'file')} left out</summary>
              <ul class="asked">
                {data.left_out.map((f) => <li key={f.path}><span class="path">{f.path}</span>: {f.reason}</li>)}
              </ul>
            </details>
          )}
        </>
      )}
      <Problem error={error ?? loaded.error} />
      <div class="row">
        {(data.state === 'on' || data.state === 'off') && !isAsked && (
          <button disabled={busy || running} onClick={() => act(backUp)}>{running ? 'Backing up…' : 'Back up now'}</button>
        )}
        {data.state === 'on' && <button disabled={busy} onClick={() => set(false)}>Turn off</button>}
        {data.state === 'off' && !isAsked && <button disabled={busy} onClick={() => set(true)}>Turn on</button>}
        <a class="button" href={linkTo(['sites', site.name, 'backups'])}>See the backups</a>
      </div>
    </>
  );
}

function stateOf({ state, running, last_success: success, last_attempt: attempt }: Backup, nothing: boolean) {
  const last = success ? `Last backup: ${at(success)}` : 'Not backed up yet';
  if (state === 'ask') return 'Javert has not looked yet who can read the repository. Nothing is backed up.';
  if (state === 'unavailable') return <>Javert can’t back up this site. {attempt?.message}</>;
  const automatic = state === 'off' && 'Automatic backups are off. ';
  if (running) return <>{automatic}Backing up…</>;
  if (attempt?.state === 'failed') return <>{automatic}<strong>The backup failed, {at(attempt.time)}.</strong> {attempt.message} {last}.</>;
  return <>{automatic}{nothing && 'Nothing new to back up. '}{last}</>;
}

interface QuestionProps {
  backup: Backup;
  busy: boolean;
  /** What the yes does. */
  action: string;
  yes: () => void;
  no: () => void;
}

/** Asks before unpublished posts go where anyone may read them. */
function Question({ backup: { repository, visibility }, busy, action, yes, no }: QuestionProps) {
  const [ticked, setTicked] = useState(false);
  return (
    <div class="warnings">
      <p>{busy ? 'Backing up…' : 'Backups are off.'}</p>
      <p>
        <strong>{visibility === 'public' ? <>The repository <code>{repository}</code> is public.</> : <>Javert can’t tell whether the repository <code>{repository}</code> is public.</>}</strong>{' '}
        {visibility === 'public' ? 'Anyone could read your unpublished posts in a backup there.' : 'If it is, anyone could read your unpublished posts in a backup there.'}
      </p>
      <label class="check">
        <input type="checkbox" checked={ticked} onChange={(e) => setTicked(e.currentTarget.checked)} />
        <span>Back up there all the same</span>
      </label>
      <p class="row">
        <button disabled={busy || !ticked} onClick={yes}>{action}</button>
        <button disabled={busy} onClick={no}>Keep them off</button>
      </p>
    </div>
  );
}

/** All backups of a site. */
export function BackupList({ site, query }: { site: Site; query: URLSearchParams }) {
  const there = useFeature(REQUEST);
  const offset = Math.max(0, Math.floor(Number(query.get('offset'))) || 0);
  const writes = new SiteWrites(api, site.name);
  const list = useLoad(async (signal) => (there ? writes.backups(BACKUPS, offset, signal) : null), [site.name, site.revision, offset, there]);
  const [busy, setBusy] = useState(false);
  const [found, setFound] = useState<number | null>(null);
  const [error, setError] = useState<unknown>(null);
  if (there === null) return null;
  if (!there) return <main><NotYet what="Backing up" /></main>;
  const look = async () => {
    // To tell how many are new; the button waits for the list.
    const before = list.data!.total;
    setBusy(true);
    setFound(null);
    setError(null);
    try {
      setFound(Math.max(0, (await writes.checkBackups()).total - before));
      list.again();
    } catch (e) {
      noticeExpiry(e);
      setError(e);
    }
    setBusy(false);
  };
  return (
    <main>
      <h1>Backups</h1>
      <div class="row">
        <button disabled={busy || !list.data} onClick={look}>{busy ? 'Looking…' : 'Look for other computers’ backups'}</button>
        <span aria-live="polite">{found !== null && (found === 0 ? 'None that are new' : `${count(found, 'new backup')} found`)}</span>
      </div>
      <Problem error={error ?? list.error} again={error ? look : list.again} />
      {list.data?.total === 0 && <p>There are no backups yet.</p>}
      {list.data && list.data.total > 0 && (
        <table class="list">
          <thead>
            <tr>
              <th>When</th>
              <th>Computer</th>
              <th class="number">Files</th>
            </tr>
          </thead>
          <tbody>
            {list.data.items.map((b) => (
              <tr key={b.id}>
                <td class="day"><a href={linkTo(['sites', site.name, 'backups', b.id])}>{at(b.time)}</a></td>
                <td><Computer backup={b} /></td>
                <td class="number">{b.files_total.toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <Pager total={list.data?.total ?? 0} offset={offset} limit={BACKUPS} go={(offset) => replaceQuery(['sites', site.name, 'backups'], { offset })} />
    </main>
  );
}

/** A computer's name is random, and only tells it from others. */
function Computer({ backup: { computer, this_computer: own, pushed } }: { backup: BackupItem }) {
  return (
    <>
      {own ? 'This computer' : <>Another computer <span class="quiet path">{computer.slice(0, 6)}</span></>}
      {!pushed && <span class="badge draft">on this computer only</span>}
    </>
  );
}

const ACTIONS = { create: 'Would be created', change: 'Would be changed', delete: 'Would be deleted', none: 'Same as now' };
const BADGES = { create: 'ok', change: 'draft', delete: 'deleted', none: '' };

/** One backup, from which files can be restored. */
export function BackupPage({ site, id, reload }: { site: Site; id: string; reload: () => void }) {
  const writes = new SiteWrites(api, site.name);
  const [offset, setOffset] = useState(0);
  const loaded = useLoad((signal) => writes.getBackup(id, FILES, offset, signal), [site.name, site.revision, id, offset]);
  /** The files to restore, with the version that the user saw. */
  const [ticked, setTicked] = useState<ReadonlyMap<string, string | null>>(new Map());
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [done, setDone] = useState<Restored | null>(null);
  const planner = usePlanner(site.name);
  const files = loaded.data?.files;

  // What the user saw is another file now, so the tick no longer counts.
  useEffect(() => {
    const changed = files?.items.filter((f) => ticked.has(f.path) && ticked.get(f.path) !== f.version) ?? [];
    if (changed.length === 0) return;
    tick(changed, false);
    setStale(!done);
  }, [files]);

  const tick = (some: BackupFile[], on: boolean) =>
    setTicked((old) => {
      const next = new Map(old);
      for (const f of some) on ? next.set(f.path, f.version) : next.delete(f.path);
      return next;
    });
  const restore = async (redirect = false) => {
    setBusy(true);
    setError(null);
    setStale(false);
    setDone(null);
    try {
      setDone(await writes.restore(id, [...ticked].map(([path, version]) => ({ path, version })), redirect));
      setTicked(new Map());
      reload();
    } catch (e) {
      noticeExpiry(e);
      if (e instanceof ApiError && (e.code === 'file_changed' || e.code === 'page_changed')) setStale(true);
      else setError(e);
    }
    // A tick goes by the files as they are now.
    await loaded.again();
    setBusy(false);
  };
  if (!loaded.data || !files) return <main><Problem error={loaded.error} again={loaded.again} /></main>;
  const restorable = files.items.filter((f) => f.action !== 'none');
  const moved = movedOf(error);
  return (
    <main>
      <h1>Backup of {at(loaded.data.time)}</h1>
      <p class="quiet"><Computer backup={loaded.data} /></p>
      {done && (
        <p class="done row" role="status">
          <span>{done.change === null ? 'The files were like that already.' : `${count(done.files.length, 'file')} restored.`}</span>
          {done.change !== null && <button disabled={planner.busy} onClick={() => planner.plan({ kind: 'undo', change: done.change! })}>Undo…</button>}
        </p>
      )}
      {done && <Redirected redirects={done.redirects} />}
      <Problem error={planner.error} again={planner.again} />
      {stale && (
        <div class="problem" role="alert">
          <strong>Some of these files were changed since you looked.</strong>
          <span>Nothing was restored. Compare them again, and tick them again.</span>
        </div>
      )}
      {moved ? (
        <Moved pages={moved} title="Restoring this would change an address that is online, so nothing was restored." action="Restore and redirect the old URL"
          busy={busy} redirect={() => restore(true)} cancel={() => setError(null)} />
      ) : (
        <Problem error={error ?? loaded.error} />
      )}
      <p class="row">
        <button class="main" disabled={busy || ticked.size === 0} onClick={() => restore()}>
          {busy ? 'Restoring…' : ticked.size === 0 ? 'Restore' : `Restore ${count(ticked.size, 'file')}`}
        </button>
        {ticked.size === 0 && <span class="quiet">Tick what to restore.</span>}
      </p>
      <table class="list backup-files">
        <thead>
          <tr>
            <th class="tick">
              <input type="checkbox" aria-label="Tick all in this list" disabled={busy || restorable.length === 0}
                checked={restorable.length > 0 && restorable.every((f) => ticked.has(f.path))} onChange={(e) => tick(restorable, e.currentTarget.checked)} />
            </th>
            <th>File</th>
            <th>What restoring does</th>
          </tr>
        </thead>
        <tbody>
          {files.items.map((f) => (
            <Row key={f.path} site={site} id={id} file={f} busy={busy} ticked={ticked.has(f.path)} tick={(on) => tick([f], on)} />
          ))}
        </tbody>
      </table>
      <Pager total={files.total} offset={offset} limit={FILES} go={setOffset} />
    </main>
  );
}

interface RowProps {
  site: Site;
  id: string;
  file: BackupFile;
  busy: boolean;
  ticked: boolean;
  tick: (on: boolean) => void;
}

function Row({ site, id, file, busy, ticked, tick }: RowProps) {
  const [open, setOpen] = useState(false);
  const { path, action, page_id: page, title } = file;
  return (
    <>
      <tr>
        <td class="tick"><input type="checkbox" aria-label={`Restore ${path}`} checked={ticked} disabled={busy || action === 'none'} onChange={(e) => tick(e.currentTarget.checked)} /></td>
        <td>
          {page !== null ? <a href={linkTo(['sites', site.name, 'pages', page])}>{title || path}</a> : title}
          <div class="quiet path">{path}</div>
        </td>
        <td>
          <span class={`badge ${BADGES[action]}`}>{ACTIONS[action]}</span>{' '}
          {action !== 'none' && <button aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Hide' : 'Compare'}</button>}
        </td>
      </tr>
      {open && action !== 'none' && <tr><td colSpan={3}><Comparison site={site.name} id={id} file={file} /></td></tr>}
    </>
  );
}

const sizeOf = (side: FileSide | null) => (side ? `${side.type}, ${side.size.toLocaleString()} bytes` : 'no such file');

/** Shows what restoring a file would change in it. */
function Comparison({ site, id, file }: { site: string; id: string; file: BackupFile }) {
  const { data, error, again } = useLoad((signal) => new SiteWrites(api, site).compare(id, file.path, signal), [site, id, file.path, file.version]);
  if (!data) return <Problem error={error} again={again} />;
  const { now, backup } = data;
  if ((now && now.text === null) || (backup && backup.text === null)) return <p class="quiet">This can’t be shown as text. Now: {sizeOf(now)}. In the backup: {sizeOf(backup)}.</p>;
  return (
    <>
      <p class="quiet"><del>− now</del> <ins>+ in the backup</ins></p>
      <pre class="diff">
        {fold(diff(now?.text ?? '', backup?.text ?? '')).map((line, i) => {
          if (line.kind === 'gap') return <div key={i} class="quiet">… {count(line.lines, 'line')} the same</div>;
          if (line.kind === 'out') return <del key={i}>− {line.text}</del>;
          return line.kind === 'in' ? <ins key={i}>+ {line.text}</ins> : <div key={i}>{'  '}{line.text}</div>;
        })}
      </pre>
    </>
  );
}
