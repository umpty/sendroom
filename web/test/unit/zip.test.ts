import { expect, test } from 'vitest';
import { crc32, type Packed, zip, zipSize } from '../../src/zip.ts';
import { gather } from './fake.ts';

async function* zeros(from: number, to: number) {
  yield new Uint8Array(to - from);
}

test('a checksum is that of the standard', () => {
  expect(crc32(new TextEncoder().encode('123456789'))).toBe(0xcbf43926);
});

test('an archive is as long as it says', async () => {
  const files: Packed[] = [
    { path: 'a', size: 3, start: 0, modified: '2026-01-02T03:04:05Z' },
    { path: 'b/\u00e9', size: 0, start: 3 },
    { path: 'old', size: 5, start: 3, modified: '1900-01-01T00:00:00Z' },
    { path: 'strange', size: 5, start: 8, modified: 'x' },
  ];
  expect((await gather(zip(files, zeros))).length).toBe(zipSize(files));
});

test('an archive of more than 4 GB has long numbers', async () => {
  const giga = 2 ** 30;
  const files: Packed[] = [
    { path: 'large', size: 5 * giga, start: 0 },
    { path: 'behind', size: 1, start: 5 * giga },
  ];
  let written = 0;
  let end = new Uint8Array(0);
  // The content is only counted, because nobody has so much memory.
  const read = async function* () {
    written += 0;
    yield new Uint8Array(0);
  };
  for await (const part of zip(files, read)) {
    written += part.length;
    end = part;
  }
  expect(written + 5 * giga + 1).toBe(zipSize(files));
  expect(new DataView(end.buffer).getUint32(0, true)).toBe(0x06064b50);
});
