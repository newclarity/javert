import type { Failure } from './messages';

export function Problem({ failure }: { failure: Failure | null }) {
  if (!failure) return null;
  return (
    <p class="problem" role="alert">
      <strong>{failure.message}.</strong> {failure.detail}
    </p>
  );
}
