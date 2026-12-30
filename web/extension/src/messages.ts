// What the extension's pages ask the service worker to do.
import { ApiError } from '@javert/shared/api';
import { browser } from 'wxt/browser';

export type Request =
  | { do: 'status' }
  | { do: 'pair'; code: string; name: string }
  | { do: 'open' }
  /** Without a site, all of them are asked. */
  | { do: 'edit'; url: string; site?: string }
  | { do: 'unpair' };

/** Whether the extension is paired, and whether Javert answers. */
export interface Status {
  paired: boolean;
  problem: Failure | null;
}

export interface Failure {
  code: string;
  message: string;
  detail: string;
}

/** choices are the sites that the page can belong to, if the user has to say which. */
export type Answer = { ok: true; status: Status; choices?: string[] } | { ok: false; failure: Failure };

export function failureOf(e: unknown): Failure {
  if (e instanceof ApiError) return { code: e.code, message: e.message, detail: e.detail };
  return { code: 'internal', message: 'Something went wrong in the extension', detail: String(e) };
}

export async function ask(request: Request): Promise<Answer> {
  try {
    return (await browser.runtime.sendMessage(request)) as Answer;
  } catch (e) {
    return { ok: false, failure: failureOf(e) };
  }
}
