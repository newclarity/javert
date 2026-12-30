// What the extension's button shows.
import { render } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { browser } from 'wxt/browser';
import { ask, type Failure, type Status } from '../../src/messages';
import { Problem } from '../../src/parts';
import '../../src/style.css';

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

  const open = async () => {
    setBusy(true);
    setFailure(null);
    const a = await ask({ do: 'open' });
    if (a.ok) return window.close();
    setFailure(a.failure);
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
      <button class="main" disabled={busy || status.problem !== null} onClick={open}>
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
