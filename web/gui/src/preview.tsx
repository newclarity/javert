// Shows how Hugo renders what is in the editor, without it being saved.
import { useEffect, useRef, useState } from 'preact/hooks';
import type { Draft, PageChanges, SiteWrites } from '@javert/shared/writes';
import { ApiError } from '@javert/shared/api';
import { noticeExpiry } from './session';
import { Problem } from './parts';

const DELAY_KEY = 'javert.preview-delay';
const USUAL_DELAY = 500;
/** How often to ask whether Hugo is done: soon at first, and then less often. */
const ASK_AFTER = [100, 200, 300, 500, 1000];

function savedDelay(): number {
  const n = Number(localStorage.getItem(DELAY_KEY) ?? USUAL_DELAY);
  return Number.isFinite(n) && n >= 100 ? n : USUAL_DELAY;
}

interface PreviewProps {
  writes: SiteWrites;
  id: number;
  /** Goes up with every edit. */
  edits: number;
  /** All that is not saved. It is only called once typing has stopped. */
  changes: () => PageChanges;
}

export function Preview({ writes, id, edits, changes }: PreviewProps) {
  const [draft, setDraft] = useState<Draft | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [delay, setDelay] = useState(savedDelay);
  const [round, setRound] = useState(0);
  const sent = useRef(false);

  useEffect(() => {
    const stop = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const later = (ms: number) => new Promise((r) => (timer = setTimeout(r, ms)));
    const run = async () => {
      // The first preview need not wait for typing to stop.
      if (sent.current) await later(delay);
      if (stop.signal.aborted) return;
      sent.current = true;
      try {
        let now = await writes.putDraft(id, changes(), stop.signal);
        const wanted = now.revision;
        setError(null);
        setDraft(now);
        for (let i = 0; !stop.signal.aborted && (now.shown_revision ?? -1) < wanted && !(now.error && now.revision === wanted); i++) {
          await later(ASK_AFTER[Math.min(i, ASK_AFTER.length - 1)]!);
          now = await writes.draft(id, stop.signal);
          setDraft(now);
        }
      } catch (e) {
        if (stop.signal.aborted) return;
        noticeExpiry(e);
        setError(e);
      }
    };
    void run();
    return () => {
      stop.abort();
      clearTimeout(timer);
    };
  }, [id, edits, delay, round]);

  // Javert need not keep the draft of a page that is no longer edited.
  useEffect(
    () => () => {
      if (sent.current) void writes.deleteDraft(id).catch((e) => e instanceof ApiError || console.error(e));
    },
    [id],
  );

  const busy = draft !== null && !draft.up_to_date && !draft.error;
  return (
    <div class="preview">
      <Problem error={error} again={() => setRound((n) => n + 1)} />
      {draft?.error && (
        <details class="problem" open>
          <summary>Hugo cannot render this. {draft.url ? 'Below is the last preview that worked.' : ''}</summary>
          <pre>{draft.error}</pre>
        </details>
      )}
      {draft?.url ? <Frames url={draft.url} revision={draft.shown_revision ?? 0} /> : !error && !draft?.error && <p>Hugo is making the preview…</p>}
      <div class="preview-bar quiet">
        <span aria-live="polite">{busy ? 'Refreshing…' : draft?.up_to_date ? 'Up to date' : ''}</span>
        <label onInput={(e) => e.stopPropagation()}>
          Refresh{' '}
          <input
            type="number" min={100} max={10000} step={100} value={delay}
            onChange={(e) => {
              const n = Math.max(100, Number(e.currentTarget.value) || USUAL_DELAY);
              localStorage.setItem(DELAY_KEY, String(n));
              setDelay(n);
            }}
          />{' '}
          ms after typing stops
        </label>
      </div>
    </div>
  );
}

/** Shows the preview. The old one stays in view until the new one is loaded. */
function Frames({ url, revision }: { url: string; revision: number }) {
  const [shown, setShown] = useState<number | null>(null);
  const revisions = shown === null || shown === revision ? [revision] : [shown, revision];
  return (
    <div class="frames">
      {revisions.map((r) => (
        <iframe key={r} src={url} title="Preview" class={r === shown || shown === null ? '' : 'waiting'}
          sandbox="allow-scripts allow-same-origin allow-popups allow-forms" onLoad={() => r === revision && setShown(r)} />
      ))}
    </div>
  );
}
