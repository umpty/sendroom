import { afterEach, expect, test, vi } from 'vitest';
import { newJob, pack } from '../../src/job.ts';
import { streams, sweep, wayFor } from '../../src/save.ts';
import { save } from '../../src/ways.ts';

afterEach(() => vi.restoreAllMocks());

const giga = 2 ** 30;

test('finds a way to save that the browser has', async () => {
  expect(streams('Google Inc.')).toBe(true);
  expect(streams('Apple Computer, Inc.')).toBe(false);
  vi.spyOn(navigator.storage, 'estimate').mockResolvedValue({ quota: 10 * giga, usage: 0 });
  expect(await wayFor(giga, false)).toBe('disk');
  expect(await wayFor(11 * giga, false)).toBeUndefined();
  expect(await wayFor(1000, true)).toBe('disk');
  vi.spyOn(navigator.storage, 'getDirectory').mockRejectedValue(new Error('private window'));
  expect(await wayFor(1000, false)).toBe('memory');
  expect(await wayFor(giga, false)).toBeUndefined();
});

test('removes what earlier downloads left, and nothing else', async () => {
  const root = await navigator.storage.getDirectory();
  const now = Date.now();
  const names = [`sendroom-${now - 2 * 3_600_000}-old`, `sendroom-${now}-new`, 'other'];
  for (const name of names) {
    await root.getFileHandle(name, { create: true });
  }
  await sweep(now);
  const left: string[] = [];
  for await (const name of root.keys()) {
    left.push(name);
  }
  expect(left.sort()).toEqual(names.slice(1).sort());
  for (const name of left) {
    await root.removeEntry(name);
  }
});

test('says it when a file cannot be fetched', async () => {
  vi.spyOn(globalThis, 'fetch').mockResolvedValue(
    new Response('{"type":"urn:sendroom:gone"}', { status: 404 }),
  );
  const files = [{ path: 'a', size: 1 }];
  const job = newJob(
    { id: 'x', ticket: 't', size: 100, identity: '' },
    files,
    pack(files),
    'all.zip',
  );
  expect(job.name).toBe('a');
  const watch = { progress: () => {}, signal: new AbortController().signal };
  await expect(save(job, 'memory', watch)).rejects.toThrow('404 gone');
});
