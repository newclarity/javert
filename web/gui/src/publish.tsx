// The button that publishes a site, with its progress.
import { useRef, useState } from 'preact/hooks';
import { ApiError } from '@javert/shared/api';
import { doubtOf, runInTheWay, SiteWrites, yesTo, type Confirmed, type Doubt, type Newer, type Publication, type Pulled } from '@javert/shared/writes';
import { hasUnsaved } from './handover';
import { useFeature } from './hooks';
import { CameIn, NewerChanges } from './newer';
import { NotYet, Problem } from './parts';
import { withoutLooking } from './remote';
import { ProblemItem, Run, STEPS, useRun } from './run';
import { api, noticeExpiry } from './session';

export function Publish({ site }: { site: string }) {
  const there = useFeature('POST /sites/{site}/publications');
  const dialog = useRef<HTMLDialogElement>(null);
  const writes = new SiteWrites(api, site);
  const { run, setRun, error, setError } = useRun(writes);
  const [starting, setStarting] = useState(false);
  const [doubt, setDoubt] = useState<Doubt | null>(null);
  const [askedBefore, setAskedBefore] = useState(false);
  /** Whether to ask first, since what is being typed would not go out. */
  const [unsaved, setUnsaved] = useState(false);
  const [staging, setStaging] = useState(false);
  /** What the remote has by now, if that is not what the publication found. */
  const [newer, setNewer] = useState<Newer | null>(null);
  const [pulled, setPulled] = useState<Pulled | null>(null);
  const inTheWay = newer ?? run?.newer;

  const start = async (yes: Confirmed) => {
    setStarting(true);
    setError(null);
    setRun(null);
    setStaging(false);
    setNewer(null);
    setPulled(null);
    try {
      setRun(await withoutLooking(site, () => writes.publish(yes)));
      setDoubt(null);
    } catch (e) {
      const next = doubtOf(e);
      const other = runInTheWay(e);
      // If a list changed in between, it comes again and is asked again.
      setAskedBefore(Object.keys(yes).length > 0);
      setDoubt(next);
      // One to staging is not this one, and must not look like it.
      if (other) await writes.publication(other).then((found) => (found.target === 'staging' ? setStaging(true) : setRun(found)), setError);
      else if (!next) {
        noticeExpiry(e);
        setError(e);
      }
    }
    setStarting(false);
  };

  const running = run?.state === 'running';

  const open = () => {
    dialog.current!.showModal();
    if (there && !running && !starting) {
      setDoubt(null);
      setRun(null);
      setStaging(false);
      setNewer(null);
      setPulled(null);
      setError(null);
      setUnsaved(hasUnsaved());
      if (!hasUnsaved()) void start({});
    }
  };
  return (
    <>
      <button class="main publish" onClick={open}>
        {running || starting ? 'Publishing…' : 'Publish'}
      </button>
      <dialog ref={dialog}>
        <h2>Publish {site}</h2>
        {there === false && <NotYet what="Publishing" />}
        <Problem error={error} again={error instanceof ApiError && error.code === 'already_publishing' ? () => void start({}) : undefined} />
        {unsaved && (
          <>
            <p>What you are editing is not saved yet, so it would not be published.</p>
            <button
              onClick={() => {
                setUnsaved(false);
                void start({});
              }}
            >
              Publish without it
            </button>
          </>
        )}
        {starting && <p aria-live="polite">Building the site, which can take a while…</p>}
        {doubt && <Ask doubt={doubt} again={askedBefore} busy={starting} yes={() => start(yesTo(doubt))} />}
        {staging && (
          <div class="problem" role="alert">
            <strong>Javert is publishing to staging right now.</strong>
            <span>The live site can be published when that’s finished.</span>
            <button type="button" onClick={() => void start({})}>Try again</button>
          </div>
        )}
        {/* What is newer says itself what to do. */}
        {run && !pulled && <Run run={inTheWay ? { ...run, message: '' } : run} result={resultOf(run)} />}
        {inTheWay?.state === 'behind' && !pulled && <p>There are newer changes on {inTheWay.remote}. Get them first.</p>}
        {inTheWay && !pulled && <NewerChanges site={site} newer={inTheWay} change={setNewer} done={setPulled} />}
        {pulled && (
          <>
            <CameIn pulled={pulled} />
            <p>Nothing is published yet.</p>
            <button class="main" onClick={() => void start({})}>Publish again</button>
          </>
        )}
        <form method="dialog">
          <button>{running || starting ? 'Hide' : 'Close'}</button>
        </form>
      </dialog>
    </>
  );
}

/** Says how it went, or returns null if the service's own message says it all. */
function resultOf(run: Publication): string | null {
  if (run.state === 'running') return STEPS[run.step];
  // It was built, and there was nothing to commit or to send.
  if (run.state === 'done' && run.step === 'build') return null;
  if (run.state === 'failed') return run.pushed ? 'Something went wrong after the changes were sent.' : 'Nothing was published.';
  if (run.live || run.live_check === 'seen') return 'Published. It is live.';
  if (run.live_check === 'waiting') return 'Sent. Your host is building the site. Javert is waiting to see it online…';
  if (run.live_check === 'unconfirmed') return 'Sent. Javert has not seen it online yet, which can just mean that your host takes longer.';
  return 'Sent. Your host is building the site, which can take a few minutes. Javert is not checking whether it is live.';
}

const WHY: Record<string, string> = {
  deleted: 'was deleted', draft: 'is a draft now', future: 'has a date in the future', expired: 'has expired',
  never: 'is set to have no page', link: 'is set to have no page', moved: 'has another address now',
};

interface AskProps {
  doubt: Doubt;
  /** Whether the user said yes to an earlier list. */
  again: boolean;
  busy: boolean;
  yes: () => void;
}

/** Shows what publishing would do besides, and asks whether all of that is right. */
function Ask({ doubt: { pages, commits, incomplete, problems, public_source: source }, again, busy, yes }: AskProps) {
  return (
    <>
      {again && <p><strong>This changed since you said yes. Please look again.</strong></p>}
      {source && <p class="warnings">{source.message}</p>}
      {incomplete !== null && <p class="warnings">{incomplete}</p>}
      {pages.length > 0 && (
        <>
          <p><strong>These pages would disappear from the live site:</strong></p>
          <ul class="asked">
            {pages.map((p) => (
              <li key={p.path}>
                <strong>{p.title || p.url || p.path}</strong> {WHY[p.reason] ?? 'would have no page at its address any more'}
                {p.published === 'unknown' && '; it may be live, Javert cannot tell'}
                <div class="quiet path">{p.url ?? p.path}</div>
              </li>
            ))}
          </ul>
        </>
      )}
      {commits.length > 0 && (
        <>
          <p><strong>These changes were not made with Javert, and would go live too:</strong></p>
          <ul class="asked">
            {commits.map((c) => (
              <li key={c.id}>
                <strong>{c.subject}</strong>
                <div class="quiet">{c.author}, {new Date(c.date).toLocaleString()}, <span class="path">{c.id.slice(0, 9)}</span></div>
              </li>
            ))}
          </ul>
        </>
      )}
      {problems.length > 0 && (
        <>
          <p><strong>Your changes would cause these problems:</strong></p>
          <ul class="asked">
            {problems.map((p) => <ProblemItem key={p.id} problem={p} />)}
          </ul>
        </>
      )}
      <button class={pages.length > 0 ? 'danger' : 'main'} disabled={busy} onClick={yes}>
        {pages.length > 0 ? `Publish, and take ${pages.length === 1 ? 'the page' : `${pages.length} pages`} away` : 'Publish anyway'}
      </button>
    </>
  );
}
