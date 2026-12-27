import { Decrypter } from 'age-encryption';
import { afterEach, beforeEach, describe, expect, test } from 'vitest';
import { openContent } from '../../src/content.ts';
import { enter } from '../../src/encoding.ts';
import { type Job, newJob, pack, run } from '../../src/job.ts';
import { type Index, openIndex } from '../../src/list.ts';
import { ChangedError, ListError, Refusal } from '../../src/problem.ts';
import { chunkBytes, sealedBytes } from '../../src/size.ts';
import { type Item, type Progress, type Sent, type Target, upload } from '../../src/upload.ts';
import { FakeServer, gather, pattern } from './fake.ts';

const megabyte = 1024 * 1024;
const listBytes = 67_195;
const target: Target = { kind: 'link', keep: 60, downloads: 0, password: '' };

let server = new FakeServer();
let stop = () => {};

beforeEach(() => {
  server = new FakeServer();
  stop = server.start();
});

afterEach(() => stop());

function item(path: string, size: number): Item {
  return { path, file: new File([pattern(size)], path, { lastModified: 1_700_000_000_000 }) };
}

async function opened({ secret }: Pick<Sent, 'secret'>): Promise<Index> {
  const { identity } = await enter(secret);
  return openIndex(server.content.subarray(0, listBytes), identity);
}

/** Makes the server give out the content alone, as it does for a download. */
function serve(index: Index): { size: number; job: Job } {
  server.content = server.content.slice(listBytes);
  const source = { id: 'x', ticket: 't', size: server.content.length, identity: index.identity };
  return { size: source.size, job: newJob(source, index.files, pack(index.files), 'all.zip') };
}

test('files arrive as they were, over a connection that breaks', async () => {
  server.breaks = [3, 4, 6];
  const items = [item('a', 3), item('empty', 0), item('b/c', 17 * megabyte + 5), item('z', 0)];
  const seen: Progress[] = [];
  const sent = await upload({ items, target }, (state) => seen.push(state), { patience: 60_000 });
  expect(server.received).toBe(server.size);
  expect(seen.some(({ waits }) => waits)).toBe(true);
  expect(seen.every(({ done, all }) => done <= all)).toBe(true);

  const index = await opened(sent);
  expect(index.files.map(({ path, size }) => [path, size])).toEqual([
    ['a', 3],
    ['empty', 0],
    ['b/c', 17 * megabyte + 5],
    ['z', 0],
  ]);

  // The library opens the same from its start to its end.
  const decrypter = new Decrypter();
  decrypter.addIdentity(index.identity);
  const whole = await decrypter.decrypt(server.content.slice(listBytes));
  expect(whole.subarray(0, 3)).toEqual(pattern(3));
  expect(whole.subarray(17 * megabyte + 8).every((byte) => byte === 0)).toBe(true);

  const { job } = serve(index);
  const { length, read } = await openContent(job.source);
  expect(length).toBe(whole.length);
  for (const [from, to] of [
    [0, 1],
    [3, 3 + chunkBytes],
    [chunkBytes, 2 * chunkBytes],
    [5 * megabyte - 1, 9 * megabyte + 1],
    [length - 1, length],
    [0, length],
  ] as const) {
    const part = await gather(read(from, to));
    expect(part.length).toBe(to - from);
    expect(part.every((byte, place) => byte === whole[from + place])).toBe(true);
  }
});

test('a proxy that takes little at once is no obstacle', async () => {
  server.largest = megabyte;
  const sent = await upload({ items: [item('a', 2 * megabyte)], target }, () => {});
  expect((await opened(sent)).files[0]?.size).toBe(2 * megabyte);
  expect(server.received).toBe(server.size);
});

test('a request says who can open it', async () => {
  const room = await enter(new Uint8Array(32));
  const { recipientOf } = await import('../../src/list.ts');
  const recipient = await recipientOf(room.identity);
  await upload(
    { items: [item('a', 5)], target: { kind: 'request', id: 'r', proof: 'p', recipient } },
    () => {},
  );
  expect(server.asked[0]).toMatch(/^PUT \/api\/v1\/requests\/r\/transfers\/[a-z2-7]{26}$/);
  expect((await opened({ secret: new Uint8Array(32) })).files[0]?.path).toBe('a');
});

test('a file that changed is noticed, and nothing stays', async () => {
  const file = new File(['12345'], 'a');
  Object.defineProperty(file, 'size', { value: 6 });
  await expect(upload({ items: [{ path: 'a', file }], target }, () => {})).rejects.toThrow(
    ChangedError,
  );
  expect(server.asked.at(-1)).toMatch(/^DELETE /);
});

test('somebody can stop it', async () => {
  const control = new AbortController();
  const progress = () => control.abort();
  await expect(
    upload({ items: [item('a', megabyte)], target }, progress, { signal: control.signal }),
  ).rejects.toThrow();
  expect(server.asked.at(-1)).toMatch(/^DELETE /);
});

test('strange answers are no success', async () => {
  server.patch = () => [200, '{}'];
  await expect(upload({ items: [item('a', 1)], target }, () => {})).rejects.toThrow(Refusal);
  server.patch = () => [200, server.state()];
  await expect(upload({ items: [item('a', 1)], target }, () => {})).rejects.toThrow(Refusal);
  for (const wrong of [
    { received: 4 * megabyte + 1 },
    { received: 10 * megabyte, size: 10 * megabyte },
    { id: 'another' },
  ]) {
    server.patch = (offset, data) => [
      200,
      server.state({ received: offset + data.length, ...wrong }),
    ];
    const items = [item('a', 9 * megabyte)];
    await expect(upload({ items, target }, () => {})).rejects.toThrow('200 strange');
  }
  server.patch = () => [507, '{"type":"urn:sendroom:no-room"}'];
  await expect(upload({ items: [item('a', 1)], target }, () => {})).rejects.toThrow('507 no-room');
});

describe('a server cannot change what was sent', () => {
  const start = (sealed: Uint8Array) => sealed.length - 10 * sealedBytes;
  test.each<[string, (sealed: Uint8Array) => Uint8Array]>([
    ['a changed byte', (sealed) => sealed.with(start(sealed) + sealedBytes + 7, 1)],
    ['a changed header', (sealed) => sealed.with(200, 65)],
    ['no header', (sealed) => sealed.with(0, 65).fill(0, 0, 3000)],
    [
      'swapped chunks',
      (sealed) => {
        const at = start(sealed);
        const first = sealed.slice(at, at + sealedBytes);
        sealed.copyWithin(at, at + sealedBytes, at + 2 * sealedBytes);
        sealed.set(first, at + sealedBytes);
        return sealed;
      },
    ],
    [
      'a repeated chunk',
      (sealed) =>
        sealed.copyWithin(start(sealed) + sealedBytes, start(sealed), start(sealed) + sealedBytes),
    ],
    ['a changed end', (sealed) => sealed.with(sealed.length - 1, 1)],
    [
      'a missing chunk',
      (sealed) => {
        const at = start(sealed);
        return new Uint8Array([...sealed.subarray(0, at), ...sealed.subarray(at + sealedBytes)]);
      },
    ],
  ])('%s', async (_, change) => {
    const sent = await upload({ items: [item('a', 10 * chunkBytes)], target }, () => {});
    const { job } = serve(await opened(sent));
    expect((await gather(run(job))).length).toBe(10 * chunkBytes);
    server.content = new Uint8Array(change(server.content));
    const damaged = { ...job, source: { ...job.source, size: server.content.length } };
    await expect(gather(run(damaged))).rejects.toThrow(ListError);
  });

  test('a list that does not fit the files', async () => {
    const sent = await upload({ items: [item('a', 10 * chunkBytes)], target }, () => {});
    const index = await opened(sent);
    const files = index.files.map((file) => ({ ...file, size: 2 * file.size }));
    const { job } = serve({ ...index, files });
    const first = { ...job, files: job.files.map((file) => ({ ...file, size: 1 })) };
    await expect(gather(run(first))).rejects.toThrow(ListError);
  });

  test('an answer without its last chunk', async () => {
    const sent = await upload({ items: [item('a', 10 * chunkBytes)], target }, () => {});
    const { job } = serve(await opened(sent));
    server.missing = sealedBytes;
    await expect(gather(run(job))).rejects.toThrow(ListError);
  });
});
