import { Decrypter, Encrypter, generateHybridIdentity, identityToRecipient } from 'age-encryption';
import { ListError } from './problem.ts';
import { isRecord } from './record.ts';
import { paddedIndex } from './size.ts';

const version = 1;
const mostFiles = 10_000;
const longestPath = 1024;
/** A download of the program arrives in a directory of such a name. */
const reserved = '.SENDROOM-';
const longestTitle = 200;
const largestTotal = 2 ** 50;
const cardBytes = 4096;
const encoder = new TextEncoder();

export type Entry = { readonly path: string; readonly size: number; readonly modified?: string };

export type Index = {
  readonly version: number;
  readonly created: string;
  readonly identity: string;
  readonly files: readonly Entry[];
};

export type Card = { readonly recipient: string; readonly title: string };

function isAllowed(path: string): boolean {
  const parts = path.split('/');
  return (
    encoder.encode(path).length <= longestPath &&
    !path.toUpperCase().startsWith(reserved) &&
    !/[\p{Cc}\p{Cs}\\]/u.test(path) &&
    parts.every((part) => part !== '' && part !== '.' && part !== '..')
  );
}

export function total(files: readonly Entry[]): number {
  return files.reduce((sum, { size }) => sum + size, 0);
}

function check(files: readonly Entry[]): void {
  if (files.length === 0) {
    throw new ListError('damaged');
  }
  if (files.length > mostFiles) {
    throw new ListError('many');
  }
  const seen = new Set<string>();
  for (const { path, size } of files) {
    if (!isAllowed(path)) {
      throw new ListError('name', path);
    }
    if (seen.has(path)) {
      throw new ListError('twice', path);
    }
    if (!Number.isSafeInteger(size) || size < 0) {
      throw new ListError('damaged');
    }
    seen.add(path);
  }
  if (total(files) > largestTotal) {
    throw new ListError('large');
  }
}

export async function newIndex(files: readonly Entry[], now: Date): Promise<Index> {
  check(files);
  return { version, created: seconds(now), identity: await generateHybridIdentity(), files };
}

export function seconds(moment: Date): string {
  return moment.toISOString().replace(/\.\d+Z$/, 'Z');
}

async function seal(value: unknown, size: number, recipient: string): Promise<Uint8Array> {
  const text = encoder.encode(JSON.stringify(value));
  const plain = new Uint8Array(size).fill(0x20);
  plain.set(text);
  const sealer = new Encrypter();
  sealer.addRecipient(recipient);
  return sealer.encrypt(plain);
}

export async function sealIndex(index: Index, recipient: string): Promise<Uint8Array> {
  const size = paddedIndex(encoder.encode(JSON.stringify(index)).length);
  if (size === undefined) {
    throw new ListError('long');
  }
  return seal(index, size, recipient);
}

async function open(sealed: Uint8Array, identity: string): Promise<Record<string, unknown>> {
  const decrypter = new Decrypter();
  decrypter.addIdentity(identity);
  let value: unknown;
  try {
    value = JSON.parse(await decrypter.decrypt(sealed, 'text'));
  } catch (cause) {
    throw new ListError('damaged', '', { cause });
  }
  if (!isRecord(value)) {
    throw new ListError('damaged');
  }
  if (value['version'] !== version) {
    throw new ListError('newer');
  }
  return value;
}

function isEntry(value: unknown): value is Entry {
  return (
    isRecord(value) &&
    typeof value['path'] === 'string' &&
    typeof value['size'] === 'number' &&
    ['string', 'undefined'].includes(typeof value['modified'])
  );
}

export async function openIndex(sealed: Uint8Array, identity: string): Promise<Index> {
  const { created, identity: inner, files } = await open(sealed, identity);
  if (
    typeof created !== 'string' ||
    typeof inner !== 'string' ||
    !Array.isArray(files) ||
    !files.every(isEntry)
  ) {
    throw new ListError('damaged');
  }
  check(files);
  return { version, created, identity: inner, files };
}

export async function sealCard(card: Card, recipient: string): Promise<Uint8Array> {
  if ([...card.title].length > longestTitle || /[\p{Cc}\p{Cs}]/u.test(card.title)) {
    throw new ListError('long');
  }
  return seal({ version, ...card }, cardBytes, recipient);
}

export async function openCard(sealed: Uint8Array, identity: string): Promise<Card> {
  const { recipient, title = '' } = await open(sealed, identity);
  if (
    typeof recipient !== 'string' ||
    !recipient.startsWith('age1pq1') ||
    typeof title !== 'string'
  ) {
    throw new ListError('damaged');
  }
  return { recipient, title };
}

export { identityToRecipient as recipientOf };
