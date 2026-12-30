// Small things that several pages use.
import { ApiError, hugoErrorOf } from '@javert/shared/api';
import type { ComponentChildren } from 'preact';
import { explain } from './words';

/** Says what went wrong, in words for the user. */
export function Problem({ error, again, children }: { error: unknown; again?: () => void; children?: ComponentChildren }) {
  if (!error) return null;
  // The bar at the top says it already.
  if (error instanceof ApiError && error.status === 401) return null;
  const { title, more } = explain(error);
  return (
    <div class="problem" role="alert">
      <strong>{title}.</strong>
      <span>{more}</span>
      <HugoError error={error} />
      {children}
      {again && <button type="button" onClick={again}>Try again</button>}
    </div>
  );
}

/** Shows what Hugo said was wrong, if that is what error is about. */
export function HugoError({ error }: { error: unknown }) {
  const said = hugoErrorOf(error);
  return said ? <pre class="theirs">{said}</pre> : null;
}

export function NotYet({ what }: { what: string }) {
  return <p class="not-yet">{what} isn’t available yet in this version of Javert.</p>;
}

interface PagerProps {
  total: number;
  offset: number;
  limit: number;
  go: (offset: number) => void;
}

export function Pager({ total, offset, limit, go }: PagerProps) {
  if (total <= limit && offset === 0) return null;
  return (
    <nav class="pager" aria-label="Parts of the list">
      <button disabled={offset === 0} onClick={() => go(Math.max(0, offset - limit))}>
        ← Previous
      </button>
      <span>
        {total === 0 ? 0 : Math.min(offset + 1, total)}–{Math.min(offset + limit, total)} of {total.toLocaleString()}
      </span>
      <button disabled={offset + limit >= total} onClick={() => go(offset + limit)}>
        Next →
      </button>
    </nav>
  );
}

interface SortHeadProps {
  name: string;
  sort: string;
  setSort: (sort: string) => void;
  /** Whether the first click sorts from high to low. */
  highFirst?: boolean;
  class?: string;
  children: ComponentChildren;
}

/** The head of a column that the list can be sorted by. */
export function SortHead({ name, sort, setSort, highFirst, children, ...rest }: SortHeadProps) {
  const up = sort === name;
  const down = sort === `-${name}`;
  const next = up ? `-${name}` : down ? name : highFirst ? `-${name}` : name;
  return (
    <th class={rest.class} aria-sort={up ? 'ascending' : down ? 'descending' : 'none'}>
      <button class="sort" onClick={() => setSort(next)}>
        {children}
        <span aria-hidden="true">{up ? ' ▲' : down ? ' ▼' : ''}</span>
      </button>
    </th>
  );
}

interface ChoiceProps {
  label: string;
  value: string;
  set: (value: string) => void;
  options: [value: string, label: string][];
}

export function Choice({ label, value, set, options }: ChoiceProps) {
  return (
    <label class="choice">
      <span>{label}</span>
      <select value={value} onChange={(e) => set(e.currentTarget.value)}>
        {options.map(([v, text]) => (
          <option key={v} value={v}>
            {text}
          </option>
        ))}
        {!options.some(([v]) => v === value) && <option value={value}>{value}</option>}
      </select>
    </label>
  );
}
