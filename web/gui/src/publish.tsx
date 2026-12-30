// The button that publishes a site, with its progress.
import { useEffect, useRef, useState } from 'preact/hooks';
import { confirming, doubtOf, SiteWrites, type Confirmed, type Doubt, type Publication } from '@javert/shared/writes';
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
  /** What the user said yes to so far. There can be more than one thing to ask. */
  const [confirmed, setConfirmed] = useState<Confirmed>({});
  const [askedBefore, setAskedBefore] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const writes = new SiteWrites(api, site);
  const output = useRef<HTMLPreElement>(null);

  const start = async (yes: Confirmed, to?: Doubt['kind']) => {
    setStarting(true);
    setError(null);
    setRun(null);
    try {
      setRun(await writes.publish(yes));
      setDoubt(null);
    } catch (e) {
      const next = doubtOf(e);
      setDoubt(next);
      if (next) {
        // If a list changed in between, it comes again and is asked again.
        setAskedBefore(next.kind === to);
        setConfirmed(yes);
      } else {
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
        {starting && <p>Starting…</p>}
        {doubt && <Ask doubt={doubt} again={askedBefore} busy={starting} yes={() => start(confirming(confirmed, doubt), doubt.kind)} />}
        {run && (
          <>
            <p aria-live="polite">
              <strong>{resultOf(run)}</strong>
            </p>
            <pre ref={output} class="output">{run.output}</pre>
          </>
        )}
        <form method="dialog">
          <button>{running ? 'Hide' : 'Close'}</button>
        </form>
      </dialog>
    </>
  );
}

function resultOf({ state, live }: Publication): string {
  if (state === 'running') return 'Publishing…';
  if (state === 'failed') return 'Publishing failed.';
  return live ? 'Published. It is live.' : 'Your changes are on their way. Your host may still be building the site.';
}

interface AskProps {
  doubt: Doubt;
  /** Whether the user said yes to an earlier list of the same kind. */
  again: boolean;
  busy: boolean;
  yes: () => void;
}

/** Shows what publishing would do besides, and asks whether that is right. */
function Ask({ doubt, again, busy, yes }: AskProps) {
  const changed = again ? 'The list changed. ' : '';
  if (doubt.kind === 'commits') {
    return (
      <>
        <p>
          <strong>{changed}These changes were not made with Javert, and would go live too:</strong>
        </p>
        <ul class="asked">
          {doubt.commits.map((c) => (
            <li key={c.id}>
              <strong>{c.message}</strong>
              <div class="quiet">{c.author}, <span class="path">{c.id.slice(0, 9)}</span></div>
            </li>
          ))}
        </ul>
        <button disabled={busy} onClick={yes}>Publish them too</button>
      </>
    );
  }
  return (
    <>
      <p>
        <strong>{changed}These pages would disappear from the live site:</strong>
      </p>
      <ul class="asked">
        {doubt.pages.map((p) => (
          <li key={p.path}>
            <strong>{p.title || p.url || p.path}</strong> {p.reason === 'draft' ? 'is a draft now' : 'was deleted'}
            {p.published === 'unknown' && '; it may be live, Javert cannot tell'}
            <div class="quiet path">{p.url ?? p.path}</div>
          </li>
        ))}
      </ul>
      <button class="danger" disabled={busy} onClick={yes}>
        Publish, and take {doubt.pages.length === 1 ? 'it' : `${doubt.pages.length} pages`} away
      </button>
    </>
  );
}
