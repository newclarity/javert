// A publication that is on its way, to the live site or to staging: follows it,
// and shows what it said.
import { useEffect, useRef, useState } from 'preact/hooks';
import { isGoing, type Publication, type SiteProblem, type SiteWrites } from '@javert/shared/writes';
import { count } from './labels';
import { noticeExpiry } from './session';

/** How often to ask how it goes: while it runs, and while the host builds the site. */
const ASK_EVERY = 500;
const LOOK_EVERY = 7000;

/** Keeps a publication up to date for as long as anything about it can change. */
export function useRun(writes: SiteWrites) {
  const [run, setRun] = useState<Publication | null>(null);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (!run || !isGoing(run)) return;
    let current = true;
    const timer = setTimeout(async () => {
      try {
        const next = await writes.publication(run.id);
        if (!current) return;
        setRun(next);
        setError(null);
      } catch (e) {
        if (!current) return;
        noticeExpiry(e);
        setError(e);
        // A new object, so that it is asked again.
        setRun({ ...run });
      }
    }, run.state === 'running' ? ASK_EVERY : LOOK_EVERY);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [run]);
  return { run, setRun, error, setError };
}

export const STEPS: Record<Publication['step'], string> = {
  build: 'Building the site…', before: 'Running the site’s own command…', search: 'Updating the search index…', commit: 'Committing the changes…',
  check: 'Checking the site…', push: 'Sending it to the host…', deploy: 'Deploying…',
};

/** Shows a publication. result is how it went in words, or null if the service's own message says it all. */
export function Run({ run, result }: { run: Publication; result: string | null }) {
  const output = useRef<HTMLPreElement>(null);
  useEffect(() => output.current?.scrollTo(0, output.current.scrollHeight), [run.output]);
  return (
    <>
      <p aria-live="polite">{result && <strong>{result}</strong>}</p>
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
  );
}

export function ProblemItem({ problem }: { problem: SiteProblem }) {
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
