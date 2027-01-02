import { useEffect, useState } from 'preact/hooks';
import { requests } from './features';
import { noticeExpiry, onSession } from './session';

export interface Loaded<T> {
  data: T | null;
  error: unknown;
  loading: boolean;
  again: () => void;
}

/**
 * Loads something, and loads it again when one of inputs changes. The last
 * data stays while the next is on its way. A late reply to an earlier request
 * is dropped.
 */
export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>, inputs: unknown[]): Loaded<T> {
  const [state, setState] = useState<{ data: T | null; error: unknown; loading: boolean }>({ data: null, error: null, loading: true });
  const [round, setRound] = useState(0);
  const again = () => setRound((n) => n + 1);
  useEffect(() => {
    const stop = new AbortController();
    setState((s) => ({ ...s, loading: true }));
    load(stop.signal).then(
      (data) => {
        if (!stop.signal.aborted) setState({ data, error: null, loading: false });
      },
      (error) => {
        if (stop.signal.aborted) return;
        noticeExpiry(error);
        setState((s) => ({ ...s, error, loading: false }));
      },
    );
    return () => stop.abort();
  }, [...inputs, round]);
  useEffect(() => onSession((signedIn) => signedIn && again()), []);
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
