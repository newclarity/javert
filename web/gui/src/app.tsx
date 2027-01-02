import { useEffect, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { List, Site, SiteSummary } from '@javert/shared/types';
import { At } from './at';
import { BackupList, BackupNotice, BackupPage, Backups } from './backup';
import { DeadLinks } from './dead-links';
import { Editor } from './editor';
import { useFeature, useLoad } from './hooks';
import { taxonomyLabel } from './labels';
import { Problem } from './parts';
import { History, PlanPage } from './plans';
import { NewPost } from './new-post';
import { CheckRemote, NewerNotice } from './newer';
import { Posts } from './posts';
import { Publish } from './publish';
import { linkTo, useRoute } from './route';
import { useVersions, versionOf } from './watch';
import { api, onSession } from './session';
import { Sites } from './sites';
import { Staging } from './staging';
import { Terms } from './terms';
import { Types } from './types';

let onStuck = () => {};

/** Says that this page cannot follow Javert to its new port with its text. */
export const showStuck = () => onStuck();

export function App({ signInError }: { signInError?: unknown }) {
  const [signedIn, setSignedIn] = useState(api.token !== null);
  const [everSignedIn, setEver] = useState(signedIn);
  useEffect(
    () =>
      onSession((now) => {
        setSignedIn(now);
        if (now) setEver(true);
      }),
    [],
  );
  const [stuck, setStuck] = useState(false);
  useEffect(() => {
    onStuck = () => setStuck(true);
  }, []);
  if (!everSignedIn) return <SignedOut error={signInError} />;
  return (
    <>
      {stuck && (
        <div class="bar" role="alert">
          <strong>Javert moved to another address,</strong> and this browser cannot take your text along. Copy what is not
          saved, and paste it in the page that opens when you choose “Open Javert” again after closing this one.
        </div>
      )}
      {!signedIn && !stuck && (
        <div class="bar" role="alert">
          <strong>You are signed out,</strong> probably because Javert was restarted. Open Javert from the browser
          extension again, and leave this page open: it goes on by itself, and keeps what you typed.
        </div>
      )}
      <Shell />
    </>
  );
}

function SignedOut({ error }: { error?: unknown }) {
  return (
    <main class="signed-out">
      <h1>Javert</h1>
      <Problem error={error} />
      <p>To sign in, open Javert from its browser extension. That gives this page a code that works once.</p>
      <p class="quiet">
        If the extension is not paired with this computer yet, it asks for a code. <code>javert pair</code> shows one.
      </p>
    </main>
  );
}

const asOption = ({ name }: SiteSummary) => <option key={name} value={name}>{name}</option>;

function Shell() {
  const route = useRoute();
  const [first, name, section = 'pages', id] = route.parts;
  const staging = useFeature('POST /sites/{site}/staging');
  const sites = useLoad((signal) => api.get<List<SiteSummary>>('/sites', {}, signal), []);
  const list = sites.data?.items ?? [];
  const site = first === 'sites' ? name : undefined;
  // With one site there is nothing to pick.
  const only = list.length === 1 ? list[0]!.name : undefined;
  useEffect(() => {
    if (!first && only) location.replace(linkTo(['sites', only, 'pages']));
  }, [first, only]);
  useEffect(() => {
    document.title = site ? `${site} – Javert` : 'Javert';
  }, [site]);
  return (
    <>
      <header class="top">
        <a class="logo" href="#/">
          Javert
        </a>
        {list.length > 0 && (
          <label class="site-picker">
            <span class="hidden">Site</span>
            <select
              value={site ?? ''}
              onChange={(e) => {
                const chosen = e.currentTarget.value;
                // The new page sets it. Until then, and if the user decides to
                // stay, it shows the site that they are on.
                e.currentTarget.value = site ?? '';
                location.hash = chosen ? linkTo(['sites', chosen, 'pages']) : '#/';
              }}
            >
              <option value="">Pick a site…</option>
              {list.filter((s) => !s.archived).map(asOption)}
              {list.some((s) => s.archived) && <optgroup label="Archived">{list.filter((s) => s.archived).map(asOption)}</optgroup>}
            </select>
          </label>
        )}
        {site && <SiteNav site={site} section={section} />}
        {site && staging && (
          <a class="button to-staging" href={linkTo(['sites', site, 'staging'])} aria-current={section === 'staging' ? 'page' : undefined}>
            Staging
          </a>
        )}
        {site && <Publish key={site} site={site} />}
      </header>
      <Problem error={sites.error} again={sites.again} />
      {site ? (
        <SiteGate key={site} name={site} section={section} archived={list.find((s) => s.name === site)?.archived}>
          {(detail, reload) => {
            if (section === 'terms') return <Terms site={detail} query={route.query} />;
            if (section === 'types') return <Types site={detail} />;
            if (section === 'staging') return <Staging site={detail} />;
            if (section === 'about') return <About site={detail} reload={reload} />;
            if (section === 'new') return <NewPost site={detail} reload={reload} />;
            if (section === 'plans' && id) return <PlanPage key={id} site={detail} id={id} reload={reload} />;
            if (section === 'at') return <At site={detail} address={route.query.get('url') ?? ''} />;
            if (section === 'backups' && id) return <BackupPage key={id} site={detail} id={id} reload={reload} />;
            if (section === 'backups') return <BackupList site={detail} query={route.query} />;
            if (section === 'history') return <History site={detail} query={route.query} />;
            if (id) return <Editor key={id} site={detail} id={Number(id)} reload={reload} />;
            return <Posts site={detail} query={route.query} />;
          }}
        </SiteGate>
      ) : (
        sites.data && !only && <Sites changed={sites.again} />
      )}
    </>
  );
}

function SiteNav({ site, section }: { site: string; section: string }) {
  const links: [string, string][] = [
    ['pages', 'Posts'],
    ['terms', 'Topics and tags'],
    ['types', 'Types'],
    ['history', 'History'],
    ['about', 'Site'],
  ];
  const at = section === 'new' ? 'pages' : section === 'backups' ? 'about' : section === 'plans' || section === 'at' ? '' : section;
  return (
    <nav aria-label="Site">
      {links.map(([part, label]) => (
        <a key={part} href={linkTo(['sites', site, part])} aria-current={part === at ? 'page' : undefined}>
          {label}
        </a>
      ))}
    </nav>
  );
}

interface GateProps {
  name: string;
  section: string;
  /** Undefined while that is not known. */
  archived: boolean | undefined;
  children: (site: Site, reload: () => void) => preact.ComponentChildren;
}

/** Shows what is in it once the site is loaded. */
function SiteGate({ name, section, archived, children }: GateProps) {
  const { data, error, again } = useLoad(async (signal): Promise<Site> => {
    // The version comes first: then nothing that changes meanwhile is missed.
    const version = await versionOf(name, signal).catch(() => null);
    return { ...(await api.get<Site>(sitePath(name), {}, signal)), version };
  }, [name]);
  useVersions(data ? [name] : [], (_, version) => version !== data?.version && again());
  const waiting = data?.state === 'loading';
  useEffect(() => {
    if (!waiting) return;
    const timer = setInterval(again, 1000);
    return () => clearInterval(timer);
  }, [waiting]);
  if (error && !data) return <Problem error={error} again={again} />;
  if (!data) return null;
  if (data.state === 'loading') return <main aria-busy="true">Javert is reading the files of {name}…</main>;
  const notice = archived !== undefined && <NewerNotice site={name} archived={archived} reload={again} />;
  // What is newer may be the repair.
  if (data.state === 'failed') return <>{notice}<About site={data} reload={again} /></>;
  return (
    <>
      {notice}
      {/* The Site page has the question itself. */}
      {archived === false && section !== 'about' && <BackupNotice site={data} />}
      <Outdated site={data} />
      {children(data, again)}
    </>
  );
}

/** Says why what Javert shows is not what the site's files have. */
function Outdated({ site }: { site: Site }) {
  if (!site.unsaved_edits && !site.load_error) return null;
  return (
    <div class="outdated" role="status">
      <strong>Changes in the site’s files are not shown yet.</strong>{' '}
      {site.unsaved_edits ? (
        <>
          The site’s database has edits that are not in its files. <a href={linkTo(['sites', site.name, 'history'])}>Look at them</a>
        </>
      ) : (
        <span class="reason">{site.load_error}</span>
      )}
    </div>
  );
}

/** All about a site, and the button that reads its files again. */
function About({ site, reload }: { site: Site; reload: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const readAgain = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.send('POST', sitePath(site.name, '/load'));
      reload();
    } catch (e) {
      setError(e);
    }
    setBusy(false);
  };
  const names = [...new Set(site.taxonomies?.map((t) => t.name))];
  return (
    <main>
      <h1>{site.title || site.name}</h1>
      {site.state === 'failed' && <p>Javert could not read this site.</p>}
      {site.load_error && <pre class="problem">{site.load_error}</pre>}
      {site.unsaved_edits && <p class="problem">Javert has edits of this site that are not in its files yet, so it did not read the files again.</p>}
      <p>
        <button disabled={busy} onClick={readAgain}>
          {busy ? 'Reading…' : 'Read the site’s files again'}
        </button>
      </p>
      <Problem error={error} />
      <CheckRemote site={site.name} />
      {site.state === 'ready' && (
        <dl class="facts">
          <dt>Address</dt>
          <dd>{site.base_url || 'not set'}</dd>
          <dt>Languages</dt>
          <dd>{site.languages?.map((l) => l.name + (l.default && site.languages!.length > 1 ? ' (default)' : '')).join(', ')}</dd>
          <dt>Grouped by</dt>
          <dd>{names.map((n) => taxonomyLabel(n, names)).join(', ') || 'nothing'}</dd>
        </dl>
      )}
      {site.state === 'ready' && <Backups site={site} />}
      {site.state === 'ready' && <DeadLinks site={site} />}
      {site.urls_error && (
        <>
          <h2>The addresses of topics and tags are unknown</h2>
          <pre>{site.urls_error}</pre>
        </>
      )}
      {(site.problems?.length ?? 0) > 0 && (
        <>
          <h2>Files that could not be read</h2>
          <p>They are left as they are, and are missing from the lists.</p>
          <ul>
            {site.problems!.map((p) => (
              <li key={p.path}>
                <code>{p.path}</code>: {p.message}
              </li>
            ))}
          </ul>
        </>
      )}
      {(site.warnings?.length ?? 0) > 0 && (
        <>
          <h2>Warnings</h2>
          <ul>
            {site.warnings!.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </>
      )}
    </main>
  );
}
