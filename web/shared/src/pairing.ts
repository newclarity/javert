// Finds the service, and makes sure that it is the real one. docs/api.md says
// how it works.
import { BASE_PATH } from './api';

export const FIRST_PORT = 47811;
export const PORTS: readonly number[] = Array.from({ length: 10 }, (_, i) => FIRST_PORT + i);

export const originOf = (port: number) => `http://127.0.0.1:${port}`;

/** What the extension keeps of a pairing. */
export interface Pairing {
  id: string;
  token: string;
  secret: string;
  /** The port where the service last was. */
  port: number;
}

/**
 * Tidies a code that the user typed, and says which port it is for. Only its
 * first dash matters. Returns null if it cannot be a code.
 */
export function readCode(typed: string): { code: string; port: number } | null {
  const text = typed.replace(/\s+/g, '').replace(/[‐-―−]/g, '-').toUpperCase();
  const match = /^(\d{1,2})-([A-Z2-9-]+)$/.exec(text);
  if (!match) return null;
  const rest = match[2]!.replaceAll('-', '');
  const port = PORTS[Number(match[1]) - 1];
  if (rest.length !== 9 || port === undefined) return null;
  return { code: `${match[1]}-${rest.slice(0, 3)}-${rest.slice(3, 6)}-${rest.slice(6)}`, port };
}

export function encode64(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');
}

function decode64(text: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(text.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
}

async function keyOf(secret: string): Promise<CryptoKey> {
  return crypto.subtle.importKey('raw', decode64(secret), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign', 'verify']);
}

const messageOf = (port: number, challenge: string) => new TextEncoder().encode(`javert-identity-v1\n${port}\n${challenge}`);

/** The proof that the service at a port should give for a challenge. */
export async function proofOf(secret: string, port: number, challenge: string): Promise<string> {
  return encode64(new Uint8Array(await crypto.subtle.sign('HMAC', await keyOf(secret), messageOf(port, challenge))));
}

/**
 * Asks the program at a port for a proof, without sending it the token.
 * Returns false if it gives a wrong one, or none.
 */
export async function proves(port: number, pairing: Pick<Pairing, 'id' | 'secret'>, timeout: number): Promise<boolean> {
  const challenge = encode64(crypto.getRandomValues(new Uint8Array(32)));
  try {
    const query = new URLSearchParams({ pairing: pairing.id, challenge });
    const reply = await fetch(`${originOf(port)}${BASE_PATH}/identity?${query}`, {
      signal: AbortSignal.timeout(timeout),
      credentials: 'omit',
      redirect: 'error',
    });
    if (reply.status !== 200) return false;
    const { proof } = (await reply.json()) as { proof?: unknown };
    if (typeof proof !== 'string') return false;
    return await crypto.subtle.verify('HMAC', await keyOf(pairing.secret), decode64(proof), messageOf(port, challenge));
  } catch {
    // Nothing there, too slow, or not Javert.
    return false;
  }
}

/**
 * Finds the port of the service that a pairing was made with: the last one
 * first, then all others at once. Returns null if none proves itself.
 */
export async function findPort(pairing: Pairing, timeout = 200, prove = proves): Promise<number | null> {
  if (PORTS.includes(pairing.port) && (await prove(pairing.port, pairing, timeout))) return pairing.port;
  const others = PORTS.filter((port) => port !== pairing.port);
  return Promise.any(
    others.map(async (port) => {
      if (!(await prove(port, pairing, timeout))) throw new Error('not there');
      return port;
    }),
  ).catch(() => null);
}
