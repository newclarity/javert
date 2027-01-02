// Sends requests to Javert's service.

export const BASE_PATH = '/api/v1';

/** What went wrong with a request. */
export class ApiError extends Error {
  constructor(
    /** The HTTP status, or 0 if there was no reply. */
    readonly status: number,
    /** The problem's code, or `unreachable` if there was no reply. */
    readonly code: string,
    message: string,
    readonly detail = '',
    readonly details: Record<string, unknown> = {},
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

/** What Hugo said was wrong, if that is why its addresses are unknown. It can have several lines. */
export function hugoErrorOf(error: unknown): string {
  const said = error instanceof ApiError && error.code === 'urls_unknown' ? error.details.hugo_error : null;
  return typeof said === 'string' ? said : '';
}

export type Query = Record<string, string | number | boolean | undefined>;

export interface RequestOptions {
  query?: Query;
  body?: unknown;
  /** Sent as plain bytes, instead of body. */
  raw?: Blob;
  /** Sent as If-Match: the version that an edit started from. */
  ifMatch?: string;
  /** Sent as If-None-Match: refuse if there is one already. */
  ifNew?: boolean;
  signal?: AbortSignal;
}

export interface Reply<T> {
  status: number;
  data: T;
  etag: string | null;
}

/** Turns an error reply into an ApiError. The body may be anything. */
export async function problemOf(reply: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = await reply.json();
  } catch {
    body = null;
  }
  const p = (typeof body === 'object' && body !== null ? body : {}) as Record<string, unknown>;
  const text = (name: string) => (typeof p[name] === 'string' ? (p[name] as string) : '');
  return new ApiError(
    reply.status,
    text('code') || 'unknown',
    text('title') || `Javert replied with the status ${reply.status}`,
    text('detail'),
    typeof p.details === 'object' && p.details !== null ? (p.details as Record<string, unknown>) : {},
  );
}

/** One service, and the token for it. The token only ever goes in a header. */
export class Api {
  constructor(
    readonly origin: string,
    public token: string | null = null,
  ) {}

  async send<T>(method: string, path: string, options: RequestOptions = {}): Promise<Reply<T>> {
    const query = new URLSearchParams();
    for (const [name, value] of Object.entries(options.query ?? {})) {
      if (value !== undefined && value !== '') query.set(name, String(value));
    }
    const headers: Record<string, string> = {};
    if (this.token) headers.Authorization = `Bearer ${this.token}`;
    if (options.body !== undefined) headers['Content-Type'] = 'application/json';
    if (options.ifNew) headers['If-None-Match'] = '*';
    if (options.ifMatch) headers['If-Match'] = options.ifMatch;
    if (options.raw) headers['Content-Type'] = 'application/octet-stream';
    let reply: Response;
    try {
      reply = await fetch(this.origin + BASE_PATH + path + (query.size ? `?${query}` : ''), {
        method,
        headers,
        body: options.raw ?? (options.body === undefined ? undefined : JSON.stringify(options.body)),
        signal: options.signal,
        credentials: 'omit',
        redirect: 'error',
      });
    } catch (e) {
      if (options.signal?.aborted) throw e;
      throw new ApiError(0, 'unreachable', 'Javert does not answer', 'Is `javert serve` still running?');
    }
    if (!reply.ok) throw await problemOf(reply);
    const text = await reply.text();
    return { status: reply.status, data: (text ? JSON.parse(text) : null) as T, etag: reply.headers.get('ETag') };
  }

  /** Gets a file as plain bytes. */
  async bytes(path: string, signal?: AbortSignal): Promise<Blob> {
    const reply = await fetch(this.origin + BASE_PATH + path, { headers: { Authorization: `Bearer ${this.token}` }, signal, credentials: 'omit', redirect: 'error' });
    if (!reply.ok) throw await problemOf(reply);
    return reply.blob();
  }

  async get<T>(path: string, query?: Query, signal?: AbortSignal): Promise<T> {
    return (await this.send<T>('GET', path, { query, signal })).data;
  }
}

/** The path of a site's requests. */
export function sitePath(site: string, rest = ''): string {
  return `/sites/${encodeURIComponent(site)}${rest}`;
}
