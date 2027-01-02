// Publishes a site to its staging site, and sets that up. It is a page of its
// own, away from the button that publishes the live site.
import { useEffect, useState } from 'preact/hooks';
import { ApiError } from '@javert/shared/api';
import type { Site } from '@javert/shared/types';
import { runInTheWay, SiteWrites, type Publication, type Staging as Settings, type StagingCheck, type StagingStep } from '@javert/shared/writes';
import { useFeature, useLoad, useSlow } from './hooks';
import { count } from './labels';
import { NotYet, Problem } from './parts';
import { withoutLooking } from './remote';
import { linkTo } from './route';
import { Run, STEPS, useRun } from './run';
import { api, noticeExpiry } from './session';
import { cnameFor, hostOf, isProvided } from './staging-dns';

/** What the README says about a site without a domain of its own. */
const NO_DOMAIN = 'https://github.com/newclarity/javert#domain';

/** Says what is wrong with the settings where the service's words are about requests and files. */
function inWords(error: unknown): unknown {
  if (!(error instanceof ApiError)) return error;
  const { status, code, detail, details } = error;
  const title = code === 'file_changed' ? 'The site’s settings were changed since you opened them'
    : code === 'conflict' ? 'The site’s settings can’t be used'
    : code === 'bad_request' && details.key === 'url' ? 'That staging URL can’t be used'
    : code === 'bad_request' && details.key === 'repository' ? 'That repository can’t be used' : null;
  if (title === null) return error;
  return new ApiError(status, `staging_${code}`, title, code === 'file_changed' ? 'Save again to use what you typed here.' : detail, details);
}

const notConfirmed = (error: unknown) => error instanceof ApiError && error.code === 'not_confirmed';

type Loaded = Settings & { etag: string };

export function Staging({ site }: { site: Site }) {
  const there = useFeature('POST /sites/{site}/staging');
  if (there === null) return null;
  return (
    <main class="slim staging">
      <h1>Staging</h1>
      {there ? <Screen site={site} /> : <NotYet what="Publishing to staging" />}
    </main>
  );
}

function Screen({ site }: { site: Site }) {
  const writes = new SiteWrites(api, site.name);
  const { data, error, again } = useLoad((signal) => writes.staging(signal), [site.name, site.revision, site.version]);
  if (!data) return <Problem error={inWords(error)} again={again} />;
  return (
    <>
      <Problem error={inWords(error)} again={again} />
      {data.ready && <ToStaging site={site.name} writes={writes} settings={data} reload={again} />}
      <Setup writes={writes} site={site.name} settings={data} reload={again} />
    </>
  );
}

interface PartProps {
  site: string;
  writes: SiteWrites;
  settings: Loaded;
  reload: () => Promise<void>;
}

/** The button, with what to include and how it goes. */
function ToStaging({ site, writes, settings, reload }: PartProps) {
  const { run, setRun, error, setError } = useRun(writes);
  const [starting, setStarting] = useState(false);
  const [liveRuns, setLiveRuns] = useState(false);
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const last = settings.last_publication;
  const running = run?.state === 'running';
  // One may have been published or deleted since it was picked.
  const pages = settings.pages.filter((p) => picked.has(p.path)).map((p) => p.path);

  // One that was started before this page was opened.
  const before = last?.state === 'running' ? last.id : null;
  useEffect(() => {
    if (before && !run) void writes.publication(before).then(setRun, setError);
  }, [before]);
  useEffect(() => {
    if (run && !running) void reload();
  }, [running]);

  const start = async () => {
    setStarting(true);
    setError(null);
    setLiveRuns(false);
    setRun(null);
    try {
      setRun(await withoutLooking(site, () => writes.publishStaging(pages)));
    } catch (e) {
      const other = runInTheWay(e);
      if (other) await writes.publication(other).then((found) => (found.target === 'staging' ? setRun(found) : setLiveRuns(true)), setError);
      else {
        noticeExpiry(e);
        setError(e);
      }
    }
    setStarting(false);
  };
  const pick = (path: string, on: boolean) => {
    const next = new Set(picked);
    if (on) next.add(path);
    else next.delete(path);
    setPicked(next);
  };
  return (
    <section aria-label="Publish to staging">
      <p>
        <SiteLink url={settings.url ?? ''} />
        <br />
        <span class="quiet">{lastOf(last)}</span>
      </p>
      {settings.pages.length > 0 && (
        <fieldset class="to-include">
          <legend>Include drafts and future posts</legend>
          <p class="quiet">Anyone with the staging URL can read them.</p>
          <ul>
            {settings.pages.map((p) => (
              <li key={p.path}>
                <label class="check">
                  <input type="checkbox" checked={picked.has(p.path)} disabled={starting || running} onChange={(e) => pick(p.path, e.currentTarget.checked)} />
                  <span>
                    {p.title || p.path} <span class={`badge ${p.reason}`}>{p.reason === 'draft' ? 'Draft' : 'Future'}</span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        </fieldset>
      )}
      <button class="staging-button" disabled={starting || running} onClick={start}>
        {starting || running ? 'Publishing to staging…' : `Publish to staging${pages.length > 0 ? `, with ${count(pages.length, 'unpublished post')}` : ''}`}
      </button>
      <div aria-live="polite">
        {starting && !settings.confirmed && <p><strong>Confirm on your computer</strong> that Javert may push to <code>{settings.repository}</code></p>}
      </div>
      <Problem error={error} again={notConfirmed(error) ? () => void start() : undefined} />
      {liveRuns && (
        <div class="problem" role="alert">
          <strong>Javert is publishing the live site right now.</strong>
          <span>Try again when that’s finished.</span>
        </div>
      )}
      {run && <Run run={run} result={resultOf(run)} />}
    </section>
  );
}

function SiteLink({ url }: { url: string }) {
  return /^https?:\/\//i.test(url) ? <a href={url} target="_blank" rel="noopener noreferrer">{url}</a> : <>{url}</>;
}

function lastOf(last: Settings['last_publication']): string {
  if (!last) return 'Not published to staging yet';
  if (!last.finished) return 'Being published to staging now';
  const when = new Date(last.finished).toLocaleString();
  return last.state === 'failed' ? `The last try failed, ${when}` : `Last published to staging ${when}`;
}

function resultOf(run: Publication): string | null {
  if (run.state === 'running') return STEPS[run.step];
  if (run.state === 'failed') return run.pushed ? 'Something went wrong after the pages were sent to staging.' : 'Nothing was published to staging.';
  // Its message says the rest.
  return run.live_check === 'seen' ? 'The staging site shows it.' : null;
}

const PARTS: Record<StagingStep, string> = { repository: 'Repository', pages: 'GitHub Pages', dns: 'DNS', url: 'Staging URL' };
const RESULTS = { ok: 'OK', failed: 'Failed', unknown: 'Can’t tell' };

/** The steps to set it up, in the order in which GitHub allows them. */
function Setup({ writes, site, settings, reload }: PartProps) {
  // It stays open while the user goes through the steps.
  const [open] = useState(!settings.ready);
  /** What is typed, and the version that it is a change to. */
  const [typed, setTyped] = useState<{ url: string; repository: string; etag: string } | null>(null);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const slow = useSlow(saving && !saved);
  const [checking, setChecking] = useState(false);
  const [found, setFound] = useState<StagingCheck | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [checkError, setCheckError] = useState<unknown>(null);
  const url = typed?.url ?? settings.url ?? '';
  const repository = typed?.repository ?? settings.repository ?? '';
  const type = (change: { url?: string; repository?: string }) => {
    setSaved(false);
    setTyped({ url, repository, etag: typed?.etag ?? settings.etag, ...change });
  };
  const host = hostOf(url);
  const cname = cnameFor(url, repository);

  const save = async () => {
    setSaving(true);
    setError(null);
    try {
      await writes.setStaging({ url: url.trim(), repository: repository.trim() }, typed?.etag ?? settings.etag);
      setSaved(true);
      setFound(null);
      // What is typed next is a change to the settings as they are now.
      await reload();
      setTyped(null);
    } catch (e) {
      noticeExpiry(e);
      setError(inWords(e));
      if (e instanceof ApiError && e.code === 'file_changed') {
        const now = await writes.staging().catch(() => null);
        if (now) setTyped({ url, repository, etag: now.etag });
      }
    }
    setSaving(false);
  };
  const check = async () => {
    setChecking(true);
    setCheckError(null);
    try {
      setFound(await withoutLooking(site, () => writes.checkStaging()));
    } catch (e) {
      noticeExpiry(e);
      setCheckError(inWords(e));
    }
    setChecking(false);
  };
  return (
    <details class="setup" open={open}>
      <summary>Setup</summary>
      <p>
        Javert puts a copy of your site at a URL of its own, and asks search engines to leave it out with <code>noindex</code>.
        That is not a password: anyone with the URL can read it.
      </p>
      <ol>
        <li>
          <strong>Create an empty repository</strong> on <a href="https://github.com/new" target="_blank" rel="noopener noreferrer">GitHub</a>, for
          staging only. On GitHub’s free plan it must be public, so anyone can read what you publish there, including drafts you pick.
        </li>
        <li>
          <strong>Enter both URLs.</strong>
          <form class="stack" onSubmit={(e) => { e.preventDefault(); void save(); }}>
            <label>
              <span>Staging URL</span>
              <input name="url" type="url" required value={url} placeholder="https://staging.example.com/" disabled={saving} onInput={(e) => type({ url: e.currentTarget.value })} />
              <small>It needs a name of its own. Without a domain, see the <a href={NO_DOMAIN} target="_blank" rel="noopener noreferrer">No Domain option</a>.</small>
            </label>
            <label>
              <span>Repository URL</span>
              <input name="repository" required value={repository} placeholder="git@github.com:you/site-staging.git" autocapitalize="off" spellcheck={false} disabled={saving} onInput={(e) => type({ repository: e.currentTarget.value })} />
            </label>
            {settings.branch && <p class="quiet">Branch: <code>{settings.branch}</code>, as set in <code>.javert/config.yaml</code></p>}
            <div class="row">
              <button class="main" disabled={saving || !typed}>{saving ? 'Saving…' : 'Save'}</button>
              <span aria-live="polite">
                {slow && <strong>Confirm on your computer</strong>}
                {saved && <>Saved. You can undo it in <a href={linkTo(['sites', site, 'history'])}>History</a>.</>}
              </span>
            </div>
            <Problem error={error} again={notConfirmed(error) ? () => void save() : undefined} />
          </form>
        </li>
        <li>
          <strong>Publish to staging once</strong>, with the button {settings.ready ? 'above' : 'that appears above after you save'}. GitHub Pages needs a branch with pages in it.
        </li>
        <li>
          <strong>Turn on GitHub Pages</strong> in the staging repository: Settings → Pages → Deploy from a branch. Pick {settings.branch ? <code>{settings.branch}</code> : 'the branch'} and <code>/(root)</code>.
          {cname && <> Then enter this under Custom domain: <Copy text={cname.name} /></>}
        </li>
        <li>
          <strong>Add a DNS record</strong> where you manage your domain.
          {host && isProvided(host) && <> Not needed for <code>{host}</code>.</>}
          {cname && (
            <dl class="facts">
              <dt>Type</dt>
              <dd><code>CNAME</code></dd>
              <dt>Name</dt>
              <dd><Copy text={cname.name} /></dd>
              <dt>Target</dt>
              <dd>{cname.target ? <Copy text={cname.target} /> : 'as your host says'}</dd>
            </dl>
          )}
        </li>
        <li>
          <strong>Check it.</strong>
          <div class="row">
            <button disabled={checking || !settings.ready} onClick={check}>{checking ? 'Checking…' : 'Check'}</button>
            {!settings.ready && <span class="quiet">Save both URLs first.</span>}
          </div>
          <Problem error={checkError} />
          <ul class="found" aria-live="polite">
            {found?.steps.map((s) => (
              <li key={s.step}>
                <span class={`badge ${s.result}`}>{RESULTS[s.result] ?? s.result}</span> <strong>{PARTS[s.step] ?? s.step}</strong>
                {s.message && <div class="quiet">{s.message}</div>}
              </li>
            ))}
          </ul>
        </li>
      </ol>
    </details>
  );
}

/** A value to paste elsewhere. */
function Copy({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(timer);
  }, [copied]);
  return (
    <span class="copy">
      <code>{text}</code>
      <button type="button" aria-label={`Copy ${text}`} onClick={() => navigator.clipboard.writeText(text).then(() => setCopied(true), () => {})}>
        {copied ? 'Copied' : 'Copy'}
      </button>
    </span>
  );
}
