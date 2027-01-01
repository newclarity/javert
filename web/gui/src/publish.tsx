// The button that publishes a site, with its progress.
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError } from '@javert/shared/api';
import { doubtOf, isGoing, runInTheWay, SiteWrites, yesTo, type Confirmed, type Doubt, type Publication, type SiteProblem } from '@javert/shared/writes';
import { hasUnsaved } from './handover';
import { useFeature } from './hooks';
import { count } from './labels';
import { NotYet, Problem } from './parts';
import { api, noticeExpiry } from './session';

/** How often to ask how it goes: while it runs, and while the host builds the site. */
const ASK_EVERY = 500;
const LOOK_EVERY = 7000;

export function Publish({ site }: { site: string }) {
  const there = useFeature('POST /sites/{site}/publications');
  const dialog = useRef<HTMLDialogElement>(null);
  const [run, setRun] = useState<Publication | null>(null);
  const [starting, setStarting] = useState(false);
  const [doubt, setDoubt] = useState<Doubt | null>(null);
  const [askedBefore, setAskedBefore] = useState(false);
  /** Whether to ask first, since what is being typed would not go out. */
  const [unsaved, setUnsaved] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const writes = new SiteWrites(api, site);
  const output = useRef<HTMLPreElement>(null);

  const start = async (yes: Confirmed) => {
    setStarting(true);
    setError(null);
    setRun(null);
    try {
      setRun(await writes.publish(yes));
      setDoubt(null);
    } catch (e) {
      const next = doubtOf(e);
      const other = runInTheWay(e);
      // If a list changed in between, it comes again and is asked again.
      setAskedBefore(Object.keys(yes).length > 0);
      setDoubt(next);
      if (other) await writes.publication(other).then(setRun, setError);
      else if (!next) {
        noticeExpiry(e);
        setError(e);
      }
    }
    setStarting(false);
  };

  const running = run?.state === 'running';
  useEffect(() => {
    if (!run || !isGoing(run)) return;
    let current = true;
    const timer = setTimeout(async () => {
      try {
        const next = await writes.publication(run.id);
        if (current) setRun(next);
        setError(null);
      } catch (e) {
        if (!current) return;
        noticeExpiry(e);
        setError(e);
        // A new object, so that it is asked again.
        setRun({ ...run });
      }
    }, running ? ASK_EVERY : LOOK_EVERY);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [run]);
  useEffect(() => output.current?.scrollTo(0, output.current.scrollHeight), [run?.output]);

  const open = () => {
    dialog.current!.showModal();
    if (there && !running && !starting) {
      setDoubt(null);
      setRun(null);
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
        {run && (
          <>
            <p aria-live="polite">{resultOf(run) && <strong>{resultOf(run)}</strong>}</p>
            {run.message && <p>{run.message}</p>}
            {run.left_out.length > 0 && (
              <div class="warnings">
                <strong>These changed files did not go out:</strong>
                <ul>
                  {run.left_out.map((f) => (
                    <li key={f.path}>
                      <span class="path">{f.path}</span>: {f.reason}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <Noticed problems={run.problems ?? []} total={run.problems_total ?? run.problems?.length ?? 0} />
            {run.output && <pre ref={output} class="output">{run.output}</pre>}
          </>
        )}
        <form method="dialog">
          <button>{running || starting ? 'Hide' : 'Close'}</button>
        </form>
      </dialog>
    </>
  );
}

const STEPS = {
  build: 'Building the site…', before: 'Running the site’s own command…', commit: 'Committing the changes…', check: 'Checking the site…', push: 'Sending it to the host…', deploy: 'Deploying…',
};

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

function ProblemItem({ problem }: { problem: SiteProblem }) {
  const where = problem.path ?? problem.url;
  return (
    <li>
      {problem.message}
      {where && <div class="quiet path">{where}</div>}
    </li>
  );
}

/** What Javert noticed besides. It is advice, so it is not in the way. */
function Noticed({ problems, total }: { problems: SiteProblem[]; total: number }) {
  if (total === 0) return null;
  return (
    <details class="quiet">
      <summary>Javert noticed {count(total, 'thing')} about the site</summary>
      <ul class="asked">
        {problems.map((p, i) => <ProblemItem key={i} problem={p} />)}
      </ul>
      {total > problems.length && <p>…and {(total - problems.length).toLocaleString()} more.</p>}
    </details>
  );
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
function Ask({ doubt: { pages, commits, incomplete, problems }, again, busy, yes }: AskProps) {
  return (
    <>
      {again && <p><strong>This changed since you said yes. Please look again.</strong></p>}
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
