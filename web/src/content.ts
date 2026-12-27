import { chacha20poly1305 } from '@noble/ciphers/chacha.js';
import { hkdf } from '@noble/hashes/hkdf.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { Decrypter } from 'age-encryption';
import { bytes, type Persistence } from './api.ts';
import { ListError } from './problem.ts';
import { chunkBytes, sealedBytes } from './size.ts';

const nonceBytes = 16;
const headerWindow = 8192;
/** How many chunks are asked for at a time. That is all that is in memory, twice. */
const windowChunks = 64;

/** Where the sealed content of a transfer is, and what opens it. */
export type Source = {
  readonly id: string;
  readonly ticket: string;
  /** How long the sealed content is. */
  readonly size: number;
  readonly identity: string;
};

export type Opened = {
  readonly length: number;
  /** Reads a part of the content. Every piece of it is checked before it is given. */
  readonly read: (from: number, to: number) => AsyncGenerator<Uint8Array<ArrayBuffer>>;
};

/** Finds the end of the text in front of an age file. It ends with the line that starts with three dashes. */
function headerEnd(start: Uint8Array): number {
  const text = new TextDecoder('latin1').decode(start);
  const line = text.indexOf('\n---');
  const end = text.indexOf('\n', line + 1) + 1;
  if (line < 0 || end === 0) {
    throw new ListError('damaged');
  }
  return end;
}

/**
 * Opens a sealed content at any place. The library of age can only open one from its start to its end, so this takes the
 * key of the file from the library and opens the chunks by their number, as the format of age says.
 */
export async function openContent(source: Source, persistence: Persistence = {}): Promise<Opened> {
  const { id, ticket, size, identity } = source;
  const path = `transfers/${id}/content`;
  const get = async (from: number, to: number) => {
    const call = { path, proof: ticket, range: [from, to], signal: persistence.signal } as const;
    const part = await bytes(call, persistence);
    if (part.length !== to - from) {
      // Without this a chunk could be missing at the end of a part, and nobody would notice.
      throw new ListError('damaged');
    }
    return part;
  };

  const start = await get(0, Math.min(headerWindow, size));
  const end = headerEnd(start);
  const decrypter = new Decrypter();
  decrypter.addIdentity(identity);
  const fileKey = await decrypter.decryptHeader(start.subarray(0, end)).catch((cause: unknown) => {
    throw new ListError('damaged', '', { cause });
  });
  const nonce = start.subarray(end, end + nonceBytes);
  const key = hkdf(sha256, fileKey, nonce, new TextEncoder().encode('payload'), 32);
  const first = end + nonceBytes;
  const chunks = Math.ceil((size - first) / sealedBytes);

  const open = (number: number, sealed: Uint8Array) => {
    const place = new Uint8Array(12);
    new DataView(place.buffer).setBigUint64(3, BigInt(number));
    place[11] = number === chunks - 1 ? 1 : 0;
    try {
      return new Uint8Array(chacha20poly1305(key, place).decrypt(sealed));
    } catch (cause) {
      throw new ListError('damaged', '', { cause });
    }
  };

  async function* read(from: number, to: number) {
    const last = Math.ceil(to / chunkBytes);
    const window = (number: number) => {
      const until = Math.min(number + windowChunks, last);
      return number >= until
        ? undefined
        : get(first + number * sealedBytes, Math.min(first + until * sealedBytes, size));
    };
    let next = window(Math.floor(from / chunkBytes));
    for (let number = Math.floor(from / chunkBytes); number < last; number += windowChunks) {
      const sealed = await next;
      next = window(number + windowChunks);
      next?.catch(() => undefined);
      if (sealed === undefined) {
        return;
      }
      for (let index = 0; index * sealedBytes < sealed.length; index += 1) {
        const at = (number + index) * chunkBytes;
        const plain = open(
          number + index,
          sealed.subarray(index * sealedBytes, (index + 1) * sealedBytes),
        );
        const part = plain.subarray(Math.max(from - at, 0), Math.max(to - at, 0));
        if (part.length > 0) {
          yield part;
        }
      }
    }
  }

  return { length: size - first - chunks * (sealedBytes - chunkBytes), read };
}
