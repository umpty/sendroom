import { Encrypter } from 'age-encryption';
import {
  bytes,
  insist,
  once,
  type Persistence,
  parse,
  readTransfer,
  refusal,
  type Transfer,
  url,
} from './api.ts';
import { encode, enter, hash, newId, newSecret, type Room } from './encoding.ts';
import { type Entry, newIndex, recipientOf, sealIndex, seconds, total } from './list.ts';
import { Pace } from './pace.ts';
import { ChangedError, Interruption, Refusal } from './problem.ts';
import { padded } from './size.ts';

// Firefox keeps more of what was sent in memory when the pieces are larger.
const pieceBytes = 4 * 1024 * 1024;
const zeros = 64 * 1024;
const quiet = 90_000;

export type Item = { readonly path: string; readonly file: File };

/** Where the transfer goes: to a link of its own, or to the request that somebody made. */
export type Target =
  | {
      readonly kind: 'link';
      readonly keep: number;
      readonly downloads: number;
      readonly password: string;
    }
  | {
      readonly kind: 'request';
      readonly id: string;
      readonly proof: string;
      readonly recipient: string;
    };

export type Order = { readonly items: readonly Item[]; readonly target: Target };

export type Progress = { readonly done: number; readonly all: number; readonly waits: boolean };

export type Sent = {
  readonly id: string;
  readonly secret: Uint8Array;
  readonly expires: Date;
};

/** Gives the files one after the other, and zeros up to the padded length, without ever holding much. */
async function* contentOf(items: readonly Item[], size: number): AsyncGenerator<Uint8Array> {
  let given = 0;
  for (const { path, file } of items) {
    const reader = file.stream().getReader();
    let left = file.size;
    while (true) {
      const { value } = await reader.read().catch((cause: unknown) => {
        throw new ChangedError(path, { cause });
      });
      if (value === undefined) {
        break;
      }
      left -= value.length;
      yield value;
    }
    if (left !== 0) {
      throw new ChangedError(path);
    }
    given += file.size;
  }
  for (; given < size; given += zeros) {
    yield new Uint8Array(Math.min(zeros, size - given));
  }
}

function streamOf(parts: AsyncGenerator<Uint8Array>): ReadableStream<Uint8Array> {
  return new ReadableStream<Uint8Array>(
    {
      async pull(controller) {
        const { value, done } = await parts.next();
        if (done) {
          controller.close();
        } else {
          controller.enqueue(value);
        }
      },
    },
    { highWaterMark: 0 },
  );
}

type Block = Uint8Array<ArrayBuffer>;

/** Takes sealed bytes out of a stream into a block, with something in front, and gives the part that it filled. */
function pieces(
  start: Uint8Array,
  stream: ReadableStream<Uint8Array>,
): (into: Block) => Promise<Block> {
  const reader = stream.getReader();
  let rest: Uint8Array | undefined = start;
  return async (into) => {
    let filled = 0;
    while (filled < into.length) {
      rest ??= (await reader.read()).value;
      if (rest === undefined) {
        break;
      }
      const part: Uint8Array = rest.subarray(0, into.length - filled);
      into.set(part, filled);
      filled += part.length;
      rest = part.length < rest.length ? rest.subarray(part.length) : undefined;
    }
    return into.subarray(0, filled);
  };
}

type Sending = {
  /** All pieces go with the same one, because a browser keeps what an old one sent for a while. */
  readonly request: XMLHttpRequest;
  readonly id: string;
  readonly proof: string;
  readonly size: number;
  readonly progress: (state: Progress) => void;
  readonly persistence: Persistence;
};

/** Sends a body. Only XMLHttpRequest says in every browser how much of it is on its way. */
function patch(sending: Sending, offset: number, body: Block): Promise<Transfer> {
  const { request, id, proof, size, progress, persistence } = sending;
  return new Promise((done, fail) => {
    const over = new AbortController();
    let watch = setTimeout(() => request.abort(), quiet);
    const moves = () => {
      clearTimeout(watch);
      watch = setTimeout(() => request.abort(), quiet);
    };
    request.open('PATCH', url(`transfers/${id}/upload`));
    request.setRequestHeader('Authorization', `Bearer ${proof}`);
    request.setRequestHeader('Upload-Offset', String(offset));
    request.setRequestHeader('Content-Type', 'application/octet-stream');
    const moved = ({ loaded }: ProgressEvent) => {
      moves();
      progress({ done: offset + loaded, all: size, waits: false });
    };
    const ended = () => {
      clearTimeout(watch);
      over.abort();
      if (request.status === 0) {
        fail(new Interruption('the connection broke'));
      } else if (request.status === 200) {
        try {
          done(readTransfer(parse(new TextEncoder().encode(request.responseText))));
        } catch (error) {
          fail(error);
        }
      } else {
        const after = request.getResponseHeader('Retry-After');
        fail(refusal(request.status, request.responseText, after));
      }
    };
    request.upload.addEventListener('progress', moved, over);
    request.addEventListener('loadend', ended, over);
    persistence.signal?.addEventListener('abort', () => request.abort(), over);
    request.send(body);
  });
}

async function stateOf({ id, proof, persistence }: Sending): Promise<Transfer> {
  return readTransfer(
    parse(await once({ path: `transfers/${id}/upload`, proof, signal: persistence.signal })),
  );
}

/** Sends one piece. It stays in memory until all of it arrived, so that whatever goes again is the same. */
async function place(
  sending: Sending,
  pace: Pace,
  start: number,
  piece: Block,
): Promise<Transfer | undefined> {
  const end = start + piece.length;
  let received = start;
  let state: Transfer | undefined;
  await insist(
    async (moved) => {
      while (received < end) {
        const from = received - start;
        const body = piece.subarray(from, from + pace.body);
        const began = performance.now();
        try {
          state = await patch(sending, received, body);
          pace.sent(body.length, performance.now() - began);
        } catch (error) {
          if (isTooLarge(error) && pace.tooLarge()) {
            continue;
          }
          pace.slower();
          const broken = error instanceof Interruption;
          if (!broken && !(error instanceof Refusal && error.kind === 'offset')) {
            throw error;
          }
          // Something may have arrived without an answer. Only the server knows.
          state = await stateOf(sending);
          if (broken && state.received === received) {
            throw error;
          }
        }
        const other = state.id !== sending.id || state.size !== sending.size;
        if (other || state.received <= received || state.received > end) {
          throw new Refusal('strange', 200);
        }
        received = state.received;
        moved();
      }
    },
    {
      ...sending.persistence,
      waits: () => sending.progress({ done: received, all: sending.size, waits: true }),
    },
  );
  return state;
}

/** A proxy takes no more than so much at once. The server itself says it in another way. */
function isTooLarge(error: unknown): boolean {
  return error instanceof Refusal && error.status === 413 && error.kind === 'strange';
}

async function announce(target: Target, id: string, sizes: object, room: Room): Promise<void> {
  const own = target.kind === 'link';
  await bytes({
    method: 'PUT',
    path: own ? `transfers/${id}` : `requests/${target.id}/transfers/${id}`,
    ...(!own && { proof: target.proof }),
    json: own
      ? {
          ...sizes,
          link_hash: hash(room.link),
          access_hash: hash(room.access),
          keep: target.keep,
          downloads: target.downloads,
        }
      : sizes,
  });
}

export async function upload(
  { items, target }: Order,
  progress: (state: Progress) => void,
  persistence: Persistence = {},
): Promise<Sent> {
  const files = items.map(
    ({ path, file }): Entry => ({
      path,
      size: file.size,
      modified: seconds(new Date(file.lastModified)),
    }),
  );
  const secret = newSecret();
  const room = await enter(secret, target.kind === 'link' ? target.password : '');
  const index = await newIndex(files, new Date());
  const outside = target.kind === 'link' ? await recipientOf(room.identity) : target.recipient;
  const list = await sealIndex(index, outside);

  const sealer = new Encrypter();
  sealer.addRecipient(await recipientOf(index.identity));
  const length = padded(total(files));
  const sealed = await sealer.encrypt(streamOf(contentOf(items, length)));

  const id = newId();
  const proof = encode(newSecret());
  const size = list.length + sealed.size(length);
  const request = new XMLHttpRequest();
  const sending = { request, id, proof, size, progress, persistence };
  await announce(target, id, { size, index_size: list.length, upload_hash: hash(proof) }, room);

  const take = pieces(list, sealed);
  const pace = new Pace(pieceBytes);
  let state: Transfer | undefined;
  let start = 0;
  try {
    // The next piece is sealed while this one is on its way. There are only two blocks, by turns, because a browser
    // keeps old ones for a while.
    const blocks = [new Uint8Array(pieceBytes), new Uint8Array(pieceBytes)] as const;
    let turn = 0;
    for (let next = take(blocks[0]); ; ) {
      const piece = await next;
      if (piece.length === 0) {
        break;
      }
      turn = 1 - turn;
      next = take(turn === 0 ? blocks[0] : blocks[1]);
      next.catch(() => undefined);
      state = await place(sending, pace, start, piece);
      start += piece.length;
    }
  } catch (error) {
    if (error instanceof ChangedError || persistence.signal?.aborted) {
      // Nobody can complete it. When this does not arrive, the server forgets it by itself.
      await once({ method: 'DELETE', path: `transfers/${id}`, proof }).catch(() => undefined);
    }
    throw error;
  }
  if (state === undefined || state.received !== state.size) {
    throw new Refusal('strange', 200);
  }
  return { id, secret, expires: state.expires };
}
