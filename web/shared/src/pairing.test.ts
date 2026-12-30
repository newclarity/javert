import { expect, test } from 'vitest';
import { findPort, PORTS, proofOf, readCode } from './pairing';

test('gives the proof in docs/api.md', async () => {
  const proof = await proofOf('AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8', 47811, 'Zm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFy');
  expect(proof).toBe('ICFjXqhTaTxVjxQVOQUv24vJ4trA6xA-3ju_FI54HYI');
});

test('reads codes however they are typed', () => {
  const good = { code: '3-K7Q-F9M-2PX', port: 47813 };
  for (const typed of ['3-K7Q-F9M-2PX', ' 3-k7qf9m2px ', '3 - K7Q - F9M - 2PX', '3–K7Q–F9M–2PX']) {
    expect(readCode(typed), typed).toEqual(good);
  }
  expect(readCode('10-K7Q-F9M-2PX')?.port).toBe(47820);
  for (const typed of ['', '3', '3-K7Q', '0-K7Q-F9M-2PX', '11-K7Q-F9M-2PX', 'K7Q-F9M-2PX', '3-K7Q-F9M-2PXX']) {
    expect(readCode(typed), typed).toBeNull();
  }
});

test('looks at the last port first, and then at all others at once', async () => {
  const pairing = { id: 'a', token: 't', secret: 's', port: PORTS[3]! };
  let asked: number[] = [];
  const at = (right: number | null) => async (port: number) => {
    asked.push(port);
    return port === right;
  };
  expect(await findPort(pairing, 1, at(pairing.port))).toBe(pairing.port);
  expect(asked).toEqual([pairing.port]);
  asked = [];
  expect(await findPort(pairing, 1, at(PORTS[9]!))).toBe(PORTS[9]);
  expect(asked.toSorted()).toEqual(PORTS);
  expect(await findPort(pairing, 1, at(null))).toBeNull();
});
