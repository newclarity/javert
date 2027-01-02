// Newer commits on a site's remote: a notice, and the button that gets them.
import { useEffect, useState } from 'preact/hooks';
import { ApiError, sitePath } from '@javert/shared/api';
import type { Page, Part } from '@javert/shared/types';
import { SiteWrites, type Newer, type Pulled } from '@javert/shared/writes';
import { useFeature } from './hooks';
import { count } from './labels';
import { Problem } from './parts';
import { look, keep, useRemote } from './remote';
import { linkTo } from './route';
import { api, noticeExpiry } from './session';

const REQUEST = 'POST /sites/{site}/check-remote';

interface NoticeProps {
  site: string;
  /** Sites that were put aside are not asked about. */
  archived: boolean;
  reload: () => void;
}

/** Says above a site's pages that there is something newer, and nothing if there is not. */
export function NewerNotice({ site, archived, reload }: NoticeProps) {
  const there = useFeature(REQUEST);
  const newer = useRemote(site, there === true && !archived);
  const [pulled, setPulled] = useState<Pulled | null>(null);
  if (!there) return null;
  if (pulled) {
    return (
      <div class="newer done" role="status">
        <CameIn pulled={pulled} />
        <button onClick={() => setPulled(null)}>Close</button>
      </div>
    );
  }
  if (!newer || newer.state === 'up_to_date' || newer.state === 'unknown') return null;
  const title = `${count(newer.commits_total, 'newer change')} on ${newer.remote}`;
  return (
    <details class="newer">
      <summary>{newer.state === 'behind' ? title : `${title}, which Javert can’t get now`}</summary>
      <NewerChanges site={site} newer={newer} change={(next) => keep(site, next)} done={(p) => {
        setPulled(p);
        reload();
      }} />
    </details>
  );
}

/** The button that looks now. What it finds always shows. */
export function CheckRemote({ site }: { site: string }) {
  const there = useFeature(REQUEST);
  const [busy, setBusy] = useState(false);
  /** Whether the user asked. Then what is known now shows, also after a pull. */
  const [asked, setAsked] = useState(false);
  const newer = useRemote(site);
  const [error, setError] = useState<unknown>(null);
  if (!there) return null;
  const check = async () => {
    setBusy(true);
    setAsked(false);
    setError(null);
    try {
      setAsked((await look(site)) !== null);
    } catch (e) {
      setError(e);
    }
    setBusy(false);
  };
  return (
    <>
      <div class="row">
        <button disabled={busy} onClick={check}>{busy ? 'Checking…' : 'Check for newer changes'}</button>
        <span aria-live="polite">{asked && newer && (newer.state === 'behind' ? `${count(newer.commits_total, 'newer change')}. See the notice at the top.` : newer.message)}</span>
      </div>
      <Problem error={error} />
    </>
  );
}

interface ChangesProps {
  site: string;
  newer: Newer;
  /** Takes what the remote has by now. */
  change: (newer: Newer) => void;
  done: (pulled: Pulled) => void;
}

/** Lists the newer commits, and gets them if the user says yes. */
export function NewerChanges({ site, newer, change, done }: ChangesProps) {
  const [busy, setBusy] = useState(false);
  const [again, setAgain] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const writes = new SiteWrites(api, site);
  const more = newer.commits_total - newer.commits.length;
  const risky = newer.settings_changed.filter((name) => name === 'publish' || name === 'staging');

  const pull = async () => {
    setBusy(true);
    setError(null);
    setAgain(false);
    try {
      const pulled = await writes.pull(newer.to!);
      keep(site, { ...newer, state: 'up_to_date', commits: [], commits_total: 0, message: '' });
      done(pulled);
    } catch (e) {
      noticeExpiry(e);
      const code = e instanceof ApiError ? e.code : '';
      if (code === 'remote_changed' || code === 'local_changes' || code === 'diverged') {
        // It is another question now, so it is asked anew.
        await writes.checkRemote().then((next) => {
          setAgain(code === 'remote_changed' && next.state === 'behind');
          change(next);
          if (next.state === 'unknown') setError(e);
        }, setError);
      } else setError(e);
    }
    setBusy(false);
  };
  return (
    <div class="newer-changes">
      {again && <p><strong>There are other changes by now. Please look again.</strong></p>}
      {newer.state !== 'behind' && <p>{newer.message}</p>}
      {newer.in_the_way.length > 0 && (
        <ul class="asked">
          {newer.in_the_way.map((path) => <li key={path}><File site={site} path={path} /></li>)}
        </ul>
      )}
      {newer.state !== 'behind' && <p class="quiet">The newer changes:</p>}
      <ul class="asked">
        {newer.commits.map((c) => (
          <li key={c.id}>
            <strong>{c.subject}</strong>
            <div class="quiet">{c.author}, {new Date(c.date).toLocaleString()}</div>
          </li>
        ))}
        {more > 0 && <li class="quiet">and {more.toLocaleString()} more</li>}
      </ul>
      {newer.settings_changed.length > 0 && (
        <p class="warnings">
          <strong>They change settings in <code>.javert/config.yaml</code>: {newer.settings_changed.join(', ')}.</strong>
          {risky.length > 0 && ` ${risky.join(' and ')} ${risky.length === 1 ? 'decides' : 'decide'} which commands Publish runs and where it pushes.`}
        </p>
      )}
      <Problem error={error} />
      {newer.state === 'behind' && (
        <button class="main" disabled={busy} onClick={pull}>{busy ? 'Getting them…' : 'Get these changes'}</button>
      )}
    </div>
  );
}

/** Says what a pull brought. */
export function CameIn({ pulled }: { pulled: Pulled }) {
  const more = pulled.files_total - pulled.files.length;
  if (pulled.files_total === 0) return <p>You had these changes already.</p>;
  return (
    <details>
      <summary>Got the changes: {count(pulled.files_total, 'file')}</summary>
      <ul class="asked">
        {pulled.files.map((path) => <li key={path} class="path">{path}</li>)}
        {more > 0 && <li class="quiet">and {more.toLocaleString()} more</li>}
      </ul>
    </details>
  );
}

/** A file, with a link if it is a page that Javert has. */
function File({ site, path }: { site: string; path: string }) {
  const [id, setId] = useState<number | null>(null);
  useEffect(() => {
    const stop = new AbortController();
    api.get<Part<Page>>(sitePath(site, '/pages'), { path, limit: 1 }, stop.signal).then((found) => setId(found.items[0]?.id ?? null), () => {});
    return () => stop.abort();
  }, [site, path]);
  return id === null ? <span class="path">{path}</span> : <a class="path" href={linkTo(['sites', site, 'pages', id])}>{path}</a>;
}
