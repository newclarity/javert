import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError } from '@javert/shared/api';
import { requests } from './features';
import { noticeExpiry, onSession } from './session';

export interface Loaded<T> {
  data: T | null;
  error: unknown;
  loading: boolean;
  /** Loads it anew, and waits until that is there or failed. Until then, data is what was there before. */
  again: () => Promise<void>;
}

/** How long to wait for a site that Javert is still reading, as after it was restarted. */
const STILL_READING = 1000;
const isStillReading = (error: unknown) => error instanceof ApiError && error.code === 'site_not_ready' && error.details.state === 'loading';

/**
 * Loads something, and loads it again when one of inputs changes. The last
 * data stays while the next is on its way. A late reply to an earlier request
 * is dropped.
 */
export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>, inputs: unknown[]): Loaded<T> {
  const [state, setState] = useState<{ data: T | null; error: unknown; loading: boolean }>({ data: null, error: null, loading: true });
  const [round, setRound] = useState(0);
  /** Those who wait for a load that did not begin yet, or that another one took the place of. */
  const waiting = useRef(new Set<() => void>());
  const again = () => new Promise<void>((done) => {
    waiting.current.add(done);
    setRound((n) => n + 1);
  });
  useEffect(() => {
    const stop = new AbortController();
    const mine = [...waiting.current];
    const settle = () => mine.forEach((done) => {
      waiting.current.delete(done);
      done();
    });
    setState((s) => ({ ...s, loading: true }));
    load(stop.signal).then(
      (data) => {
        if (stop.signal.aborted) return;
        setState({ data, error: null, loading: false });
        settle();
      },
      (error) => {
        if (stop.signal.aborted) return;
        noticeExpiry(error);
        setState((s) => ({ ...s, error, loading: false }));
        settle();
      },
    );
    return () => stop.abort();
  }, [...inputs, round]);
  useEffect(() => {
    if (state.loading || !isStillReading(state.error)) return;
    const timer = setTimeout(again, STILL_READING);
    return () => clearTimeout(timer);
  }, [state]);
  useEffect(() => onSession((signedIn) => void (signedIn && again())), []);
  return { ...state, again };
}

/** Whether the service has a request, such as `PATCH /sites/{site}/pages/{id}`. Null while that is unknown. */
export function useFeature(request: string): boolean | null {
  const [has, setHas] = useState<boolean | null>(null);
  useEffect(() => {
    let current = true;
    void requests().then((known) => current && setHas(known.has(request)));
    return () => {
      current = false;
    };
  }, [request]);
  return has;
}

/** Returns value once it has stayed the same for a while. */
export function useSettled<T>(value: T, delay: number): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return settled;
}

/** Whether busy has been true for more than a moment. */
export function useSlow(busy: boolean, delay = 1000): boolean {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!busy) return;
    const timer = setTimeout(() => setSlow(true), delay);
    return () => {
      clearTimeout(timer);
      setSlow(false);
    };
  }, [busy]);
  return slow;
}
