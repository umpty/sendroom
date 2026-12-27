import { Interruption, Refusal } from './problem.ts';
import { isRecord } from './record.ts';

const prefix = '/api/v1/';
const answerTime = 60_000;
const firstPause = 500;
const longestPause = 30_000;
const longestTry = 2 * 60_000;

/** How long something is tried again while nothing gets through. */
const patience = 15 * 60_000;

export type Transfer = {
  readonly id: string;
  readonly request: string;
  readonly size: number;
  readonly indexSize: number;
  readonly received: number;
  readonly created: Date;
  readonly expires: Date;
  readonly limit: number;
  readonly used: number;
};

export type Request = {
  readonly id: string;
  readonly created: Date;
  readonly expires: Date;
  readonly keep: number;
  readonly bytes: number;
  readonly transfers: number;
};

export type Account = { readonly name: string; readonly longest: number; readonly room: number };

export type Invitation = {
  readonly card: Uint8Array;
  readonly expires: Date;
  readonly bytes: number;
  readonly transfers: number;
};

export type Call = {
  readonly method?: string;
  readonly path: string;
  readonly proof?: string;
  readonly json?: unknown;
  readonly range?: readonly [number, number];
  readonly signal?: AbortSignal | undefined;
};

function headers({ proof, json, range }: Call): HeadersInit {
  return {
    ...(proof !== undefined && { Authorization: `Bearer ${proof}` }),
    ...(json !== undefined && { 'Content-Type': 'application/json' }),
    ...(range !== undefined && { Range: `bytes=${range[0]}-${range[1] - 1}` }),
  };
}

export function url(path: string): string {
  return prefix + path;
}

export function refusal(status: number, text: string, retryAfter: string | null): Error {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    value = undefined;
  }
  const type = isRecord(value) && typeof value['type'] === 'string' ? value['type'] : '';
  const kind = /^urn:sendroom:([a-z-]+)$/.exec(type)?.[1];
  if (kind === undefined && [408, 429, 502, 503, 504].includes(status)) {
    return new Interruption(`${status}`);
  }
  const after = Math.min(Number(retryAfter) || 0, longestPause / 1000) * 1000;
  return new Refusal(kind ?? 'strange', status, after);
}

/** Asks once. */
export async function once(call: Call): Promise<Uint8Array> {
  const limit = AbortSignal.timeout(answerTime);
  const signal = call.signal === undefined ? limit : AbortSignal.any([call.signal, limit]);
  try {
    const response = await fetch(url(call.path), {
      method: call.method ?? 'GET',
      headers: headers(call),
      signal,
      cache: 'no-store',
      ...(call.json !== undefined && { body: JSON.stringify(call.json) }),
    });
    const body = new Uint8Array(await response.arrayBuffer());
    if (response.ok) {
      return body;
    }
    const text = new TextDecoder().decode(body);
    throw refusal(response.status, text, response.headers.get('Retry-After'));
  } catch (cause) {
    if (cause instanceof Refusal || cause instanceof Interruption) {
      throw cause;
    }
    call.signal?.throwIfAborted();
    throw new Interruption('the connection broke', { cause });
  }
}

function passes(error: unknown): boolean {
  return (
    error instanceof Interruption ||
    (error instanceof Refusal && ['busy', 'too-slow'].includes(error.kind))
  );
}

export type Persistence = {
  readonly signal?: AbortSignal | undefined;
  readonly patience?: number;
  readonly waits?: ((error: unknown) => void) | undefined;
};

/** Tries something again as long as the connection is the problem. `progress` starts the patience anew. */
export async function insist<T>(
  attempt: (progress: () => void) => Promise<T>,
  { signal, patience: limit = patience, waits }: Persistence = {},
): Promise<T> {
  // A clock would also count the time in which the browser stopped the page, and then give up as soon as it is back.
  let spent = 0;
  let pause = firstPause;
  const progress = () => {
    spent = 0;
    pause = firstPause;
  };
  while (true) {
    const began = Date.now();
    try {
      return await attempt(progress);
    } catch (error) {
      signal?.throwIfAborted();
      const wait = Math.max(pause, error instanceof Refusal ? error.after : 0);
      spent += Math.min(Date.now() - began, longestTry) + wait;
      if (!passes(error) || spent > limit) {
        throw error;
      }
      waits?.(error);
      await sleep(wait * (1 + Math.random() / 4), signal);
      pause = Math.min(pause * 2, longestPause);
    }
  }
}

/** Waits, but not longer than until the network is back. */
function sleep(time: number, signal?: AbortSignal): Promise<void> {
  return new Promise((done) => {
    const ends = new AbortController();
    const end = () => {
      clearTimeout(timer);
      ends.abort();
      done();
    };
    const timer = setTimeout(end, time);
    globalThis.addEventListener('online', end, { signal: ends.signal });
    signal?.addEventListener('abort', end, { signal: ends.signal });
  });
}

/** Asks for bytes. The same question can always be asked twice. */
export function bytes(call: Call, persistence: Persistence = {}): Promise<Uint8Array> {
  return insist(() => once(call), { ...persistence, signal: call.signal });
}

async function ask(call: Call): Promise<Record<string, unknown>> {
  return parse(await bytes(call));
}

export function parse(answer: Uint8Array): Record<string, unknown> {
  let value: unknown;
  try {
    value = JSON.parse(new TextDecoder().decode(answer));
  } catch (cause) {
    throw new Refusal('strange', 200, 0, { cause });
  }
  if (!isRecord(value)) {
    throw new Refusal('strange', 200);
  }
  return value;
}

function text(value: Record<string, unknown>, name: string): string {
  const found = value[name];
  if (typeof found !== 'string') {
    throw new Refusal('strange', 200);
  }
  return found;
}

function number(value: Record<string, unknown>, name: string): number {
  const found = value[name];
  if (typeof found !== 'number') {
    throw new Refusal('strange', 200);
  }
  return found;
}

export function readTransfer(value: Record<string, unknown>): Transfer {
  return {
    id: text(value, 'id'),
    request: value['request'] === undefined ? '' : text(value, 'request'),
    size: number(value, 'size'),
    indexSize: number(value, 'index_size'),
    received: number(value, 'received'),
    created: new Date(text(value, 'created')),
    expires: new Date(text(value, 'expires')),
    limit: number(value, 'limit'),
    used: number(value, 'used'),
  };
}

function readRequest(value: Record<string, unknown>): Request {
  return {
    id: text(value, 'id'),
    created: new Date(text(value, 'created')),
    expires: new Date(text(value, 'expires')),
    keep: number(value, 'keep'),
    bytes: number(value, 'bytes'),
    transfers: number(value, 'transfers'),
  };
}

async function pages<T>(
  path: string,
  name: string,
  read: (value: Record<string, unknown>) => T,
  proof?: string,
): Promise<T[]> {
  const all: T[] = [];
  let after = '';
  do {
    const page = await ask({
      path: `${path}?after=${after}`,
      ...(proof !== undefined && { proof }),
    });
    const entries = page[name];
    if (!Array.isArray(entries) || !entries.every(isRecord)) {
      throw new Refusal('strange', 200);
    }
    all.push(...entries.map(read));
    after = page['next'] === undefined ? '' : text(page, 'next');
  } while (after !== '');
  return all;
}

async function readAccount(answer: Promise<Record<string, unknown>>): Promise<Account> {
  const value = await answer;
  return {
    name: text(value, 'name'),
    longest: number(value, 'longest'),
    room: number(value, 'room'),
  };
}

export function signIn(key: string): Promise<Account> {
  return readAccount(ask({ method: 'POST', path: 'session', json: { key } }));
}

export function account(): Promise<Account> {
  return readAccount(ask({ path: 'session' }));
}

export async function signOut(): Promise<void> {
  await bytes({ method: 'DELETE', path: 'session' });
}

export function transfers(): Promise<Transfer[]> {
  return pages('transfers', 'transfers', readTransfer);
}

export function requests(): Promise<Request[]> {
  return pages('requests', 'requests', readRequest);
}

export function inbox(id: string, proof: string): Promise<Transfer[]> {
  return pages(`requests/${id}/transfers`, 'transfers', readTransfer, proof);
}

export async function transfer(id: string, proof: string): Promise<Transfer> {
  return readTransfer(await ask({ path: `transfers/${id}`, proof }));
}

export async function remove(path: string, proof?: string): Promise<void> {
  await bytes({ method: 'DELETE', path, ...(proof !== undefined && { proof }) });
}

export async function createRequest(
  id: string,
  json: Readonly<Record<string, unknown>>,
): Promise<Request> {
  return readRequest(await ask({ method: 'PUT', path: `requests/${id}`, json }));
}

export async function invitation(id: string, proof: string): Promise<Invitation> {
  const value = await ask({ path: `requests/${id}/invitation`, proof });
  return {
    card: Uint8Array.from(atob(text(value, 'card')), (letter) => letter.charCodeAt(0)),
    expires: new Date(text(value, 'expires')),
    bytes: number(value, 'bytes'),
    transfers: number(value, 'transfers'),
  };
}

export async function begin(id: string, proof: string, ticketHash: string): Promise<Transfer> {
  const path = `transfers/${id}/downloads/${ticketHash}`;
  return readTransfer(await ask({ method: 'PUT', path, proof }));
}
