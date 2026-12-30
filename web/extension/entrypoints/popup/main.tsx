// What the extension's button shows.
import { originOf, PORTS } from '@javert/shared/pairing';
import { render } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { browser } from 'wxt/browser';
import { canAsk } from '../../src/edit';
import { ask, type Failure, type Request, type Status } from '../../src/messages';
import { Problem } from '../../src/parts';
import '../../src/style.css';

/** Whether an address is Javert's own GUI. There is nothing to edit there. */
const isOwn = (url: string) => PORTS.some((port) => new URL(url).origin === originOf(port));

function Popup() {
  const [status, setStatus] = useState<Status | null>(null);
  const [failure, setFailure] = useState<Failure | null>(null);
  const [busy, setBusy] = useState(false);
  const look = () =>
    ask({ do: 'status' }).then((a) => {
      if (a.ok) setStatus(a.status);
      else setFailure(a.failure);
    });
  useEffect(() => void look(), []);

  const [page, setPage] = useState<string | null>(null);
  const [choices, setChoices] = useState<string[]>([]);
  useEffect(() => {
    // Opening this popup is what lets the extension see the address, of this
    // tab only.
    void browser.tabs.query({ active: true, currentWindow: true }).then(([tab]) => {
      if (canAsk(tab?.url) && !isOwn(tab.url)) setPage(tab.url);
    });
  }, []);

  const run = async (request: Request) => {
    setBusy(true);
    setFailure(null);
    setChoices([]);
    const a = await ask(request);
    if (a.ok && !a.choices) return window.close();
    if (a.ok) setChoices(a.choices ?? []);
    else setFailure(a.failure);
    setBusy(false);
  };
  const toPairing = async () => {
    await browser.tabs.create({ url: browser.runtime.getURL('/pair.html') });
    window.close();
  };

  if (!status) return <Problem failure={failure} />;
  if (!status.paired) {
    return (
      <>
        <p>Javert is not paired with this browser yet.</p>
        <button class="main" onClick={toPairing}>
          Pair with this computer
        </button>
      </>
    );
  }
  return (
    <>
      {page !== null && (
        <button class="main" disabled={busy || status.problem !== null} onClick={() => run({ do: 'edit', url: page })}>
          {busy ? 'Looking…' : 'Edit this page'}
        </button>
      )}
      {page !== null && choices.length > 0 && (
        <>
          <p>Several of your sites have such a page. Which one is it?</p>
          {choices.map((site) => (
            <button key={site} onClick={() => run({ do: 'edit', url: page, site })}>
              {site}
            </button>
          ))}
        </>
      )}
      <button class={page === null ? 'main' : ''} disabled={busy || status.problem !== null} onClick={() => run({ do: 'open' })}>
        Open Javert
      </button>
      <Problem failure={failure ?? status.problem} />
      {status.problem && <button onClick={look}>Look again</button>}
      <button class="link" onClick={toPairing}>
        Pairing…
      </button>
    </>
  );
}

render(<Popup />, document.getElementById('app')!);
