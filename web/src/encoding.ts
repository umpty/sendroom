import { hkdf } from '@noble/hashes/hkdf.js';
import { scryptAsync } from '@noble/hashes/scrypt.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex, concatBytes, randomBytes } from '@noble/hashes/utils.js';
import { base32nopad, bech32 } from '@scure/base';

const secretBytes = 32;
const idBytes = 16;
const encoder = new TextEncoder();
const password = { N: 1 << 17, r: 8, p: 1, dkLen: secretBytes };

export function encode(data: Uint8Array): string {
  return base32nopad.encode(data).toLowerCase();
}

/** Reads what `encode` wrote, and nothing that means the same in another way. */
function decode(text: string, length: number): Uint8Array | undefined {
  try {
    const data = base32nopad.decode(text.toUpperCase());
    return data.length === length && encode(data) === text.toLowerCase() ? data : undefined;
  } catch {
    return undefined;
  }
}

export function newSecret(): Uint8Array {
  return randomBytes(secretBytes);
}

export function newId(): string {
  return encode(randomBytes(idBytes));
}

export function isId(text: string): boolean {
  return decode(text, idBytes) !== undefined;
}

export function readSecret(text: string): Uint8Array | undefined {
  return decode(text, secretBytes);
}

/** The server gets the hash of a proof before it gets the proof. */
export function hash(proof: string): string {
  return bytesToHex(sha256(encoder.encode(proof)));
}

/** What follows from a secret: two proofs for the server, and the key that opens what is sealed. */
export type Room = {
  /** Shows that somebody has the link. The password is not in it. */
  readonly link: string;
  /** Shows that somebody has the link and its password. */
  readonly access: string;
  readonly identity: string;
};

export async function enter(secret: Uint8Array, typed = ''): Promise<Room> {
  const label = (name: string) => encoder.encode(`sendroom/v1/${name}`);
  let material = secret;
  if (typed !== '') {
    const salt = concatBytes(label('password'), secret);
    material = concatBytes(secret, await scryptAsync(typed.normalize('NFC'), salt, password));
  }
  const derive = (name: string, from = material) =>
    hkdf(sha256, from, undefined, label(name), secretBytes);
  return {
    link: encode(derive('link', secret)),
    access: encode(derive('access')),
    identity: bech32.encodeFromBytes('AGE-SECRET-KEY-PQ-', derive('identity')).toUpperCase(),
  };
}
