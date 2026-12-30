// The extension's pairing with Javert. Only the service worker uses this, so
// that there is one place that has the token.
import { Api, ApiError } from '@javert/shared/api';
import { findPort, originOf, proves, readCode, type Pairing } from '@javert/shared/pairing';
import type { Granted } from '@javert/shared/types';
import { browser } from 'wxt/browser';

const KEY = 'pairing';

/** How long to wait for a proof just after pairing. The program did answer. */
const FIRST_PROOF_TIMEOUT = 5000;

async function saved(): Promise<Pairing | null> {
  return ((await browser.storage.local.get(KEY))[KEY] as Pairing | undefined) ?? null;
}

export async function forget(): Promise<void> {
  await browser.storage.local.remove(KEY);
}

export const isPaired = async () => (await saved()) !== null;

/** Trades a code for a token, and keeps it if the service proves itself. */
export async function pair(typed: string, name: string): Promise<void> {
  const read = readCode(typed);
  if (!read) throw new ApiError(0, 'bad_code', 'That is not a whole code', 'A code looks like 1-K7Q-F9M-2PX.');
  // The code goes to the port that it names, and to no other.
  const api = new Api(originOf(read.port));
  const granted = (await api.send<Granted>('POST', '/pairings', { body: { code: read.code, name } })).data;
  if (!(await proves(read.port, granted, FIRST_PROOF_TIMEOUT))) {
    throw new ApiError(0, 'impostor', 'The program that answered could not prove that it is Javert', 'Nothing was kept, and it was not sent the token.');
  }
  const pairing: Pairing = { ...granted, port: read.port };
  await browser.storage.local.set({ [KEY]: pairing });
  // The first use of the token ends the code.
  api.token = granted.token;
  await api.get('/sites');
}

/** Finds the service, and returns what to send requests with. */
export async function connect(): Promise<Api> {
  const pairing = await saved();
  if (!pairing) throw new ApiError(0, 'not_paired', 'The extension is not paired with Javert yet');
  const port = await findPort(pairing);
  if (port === null) {
    throw new ApiError(0, 'not_found_here', 'Javert was not found', 'Start it with `javert serve`. If it is running, pair again: this pairing may have been removed.');
  }
  if (port !== pairing.port) await browser.storage.local.set({ [KEY]: { ...pairing, port } });
  return new Api(originOf(port), pairing.token);
}

/** Returns the GUI's address, with a code that signs it in. to is what it shows first, such as /sites/a/pages/1. */
export async function addressOf(api: Api, to: string, more: Record<string, string> = {}): Promise<string> {
  const { code } = (await api.send<{ code: string }>('POST', '/pairing-codes')).data;
  return `${api.origin}/#${new URLSearchParams({ code, to, ...more })}`;
}

/** Ends the pairing on both sides, or only here if Javert is not running. */
export async function unpair(): Promise<void> {
  const pairing = await saved();
  try {
    if (pairing) await (await connect()).send('DELETE', `/pairings/${encodeURIComponent(pairing.id)}`);
  } catch (e) {
    if (!(e instanceof ApiError)) throw e;
  }
  await forget();
}
