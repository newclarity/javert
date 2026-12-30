// The button that publishes a site, with its progress.
import { useEffect, useRef, useState } from 'preact/hooks';
import { doubtOf, runInTheWay, SiteWrites, yesTo, type Confirmed, type Doubt, type Publication, type VanishingPage } from '@javert/shared/writes';
import { useFeature } from './hooks';
import { NotYet, Problem } from './parts';
import { api, noticeExpiry } from './session';

const ASK_EVERY = 500;

export function Publish({ site }: { site: string }) {
  const there = useFeature('POST /sites/{site}/publications');
  const dialog = useRef<HTMLDialogElement>(null);
  const [run, setRun] = useState<Publication | null>(null);
  const [starting, setStarting] = useState(false);
  const [doubt, setDoubt] = useState<Doubt | null>(null);
  const [askedBefore, setAskedBefore] = useState(false);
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
    if (!running) return;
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
    }, ASK_EVERY);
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
      void start({});
    }
  };
  return (
    <>
      <button class="main publish" onClick={open}>
        {running ? 'Publishing…' : 'Publish'}
      </button>
      <dialog ref={dialog}>
        <h2>Publish {site}</h2>
        {there === false && <NotYet what="Publishing" />}
        <Problem error={error} />
        {starting && <p aria-live="polite">Building the site…</p>}
        {doubt && <Ask doubt={doubt} again={askedBefore} busy={starting} yes={() => start(yesTo(doubt))} />}
        {run && (
          <>
            <p aria-live="polite">
              <strong>{resultOf(run)}</strong>
            </p>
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
            {run.output && <pre ref={output} class="output">{run.output}</pre>}
          </>
        )}
        <form method="dialog">
          <button>{running ? 'Hide' : 'Close'}</button>
        </form>
      </dialog>
    </>
  );
}

const STEPS = {
  build: 'Building the site…', commit: 'Committing the changes…', check: 'Checking the site…', push: 'Sending it to the host…', deploy: 'Deploying…',
};

function resultOf({ state, step, live, pushed }: Publication): string {
  if (state === 'running') return STEPS[step];
  if (state === 'failed') return pushed ? 'Something went wrong after the changes were sent.' : 'Nothing was published.';
  return live ? 'Published. It is live.' : 'Sent. Your host is building the site, which can take a few minutes.';
}

const WHY: Record<VanishingPage['reason'], string> = {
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
function Ask({ doubt: { pages, commits, incomplete }, again, busy, yes }: AskProps) {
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
                <strong>{p.title || p.url || p.path}</strong> {WHY[p.reason]}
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
      <button class={pages.length > 0 ? 'danger' : 'main'} disabled={busy} onClick={yes}>
        {pages.length > 0 ? `Publish, and take ${pages.length === 1 ? 'the page' : `${pages.length} pages`} away` : 'Publish anyway'}
      </button>
    </>
  );
}
