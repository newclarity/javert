// Pairs the extension with Javert. It is a page of its own, since a popup
// closes, with what was typed in it, when the user goes to look at the code.
import { render } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { browserName } from '../../src/browser-name';
import { ask, type Failure, type Status } from '../../src/messages';
import { Problem } from '../../src/parts';
import '../../src/style.css';

function usualName(): string {
  const { userAgentData } = navigator as { userAgentData?: { brands?: { brand: string }[] } };
  return browserName(navigator.userAgent, userAgentData?.brands);
}

function Pair() {
  const [status, setStatus] = useState<Status | null>(null);
  const [failure, setFailure] = useState<Failure | null>(null);
  const [busy, setBusy] = useState(false);
  const [code, setCode] = useState('');
  const [name, setName] = useState(usualName);

  const run = async (request: Parameters<typeof ask>[0]) => {
    setBusy(true);
    setFailure(null);
    const a = await ask(request);
    setBusy(false);
    if (a.ok) setStatus(a.status);
    else setFailure(a.failure);
    return a.ok;
  };
  useEffect(() => void run({ do: 'status' }), []);

  if (!status) return <Problem failure={failure} />;
  if (status.paired) {
    return (
      <main>
        <h1>{status.problem ? 'Paired, but Javert does not answer' : 'This browser is paired with Javert'}</h1>
        <Problem failure={failure ?? status.problem} />
        <p>
          {status.problem ? (
            <button class="main" disabled={busy} onClick={() => run({ do: 'status' })}>
              Look again
            </button>
          ) : (
            <button class="main" disabled={busy} onClick={() => run({ do: 'open' })}>
              Open Javert
            </button>
          )}
        </p>
        <p>
          <button disabled={busy} onClick={() => run({ do: 'unpair' })}>
            End this pairing
          </button>
        </p>
      </main>
    );
  }
  return (
    <main>
      <h1>Pair with Javert on this computer</h1>
      <ol>
        <li>
          In a terminal, start Javert with <code>javert serve</code>, if it is not running yet.
        </li>
        <li>
          In another, run <code>javert pair</code>. It shows a code.
        </li>
        <li>Type the code here.</li>
      </ol>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          if (await run({ do: 'pair', code, name })) setCode('');
        }}
      >
        <label>
          <span>Code</span>
          <input class="code" name="code" value={code} onInput={(e) => setCode(e.currentTarget.value)} placeholder="1-K7Q-F9M-2PX"
            autocomplete="off" autocapitalize="characters" spellcheck={false} autofocus required />
        </label>
        <label>
          <span>What Javert should call this browser</span>
          <input name="name" value={name} maxLength={100} onInput={(e) => setName(e.currentTarget.value)} required />
        </label>
        <button class="main" disabled={busy}>
          {busy ? 'Pairing…' : 'Pair'}
        </button>
      </form>
      <Problem failure={failure} />
    </main>
  );
}

render(<Pair />, document.getElementById('app')!);
