import { type Job, type Report, run } from './job.ts';
import { wordFor } from './problem.ts';

type Handle = {
  readonly write: (data: Uint8Array, options: { readonly at: number }) => number;
  readonly truncate: (size: number) => void;
  readonly flush: () => void;
  readonly close: () => void;
};

const stop = new AbortController();

function report(message: Report): void {
  postMessage(message);
}

function isOpener(value: object): value is { createSyncAccessHandle: () => Promise<Handle> } {
  return 'createSyncAccessHandle' in value;
}

async function write(name: string, job: Job): Promise<void> {
  const root = await navigator.storage.getDirectory();
  const entry = await root.getFileHandle(name, { create: true });
  if (!isOpener(entry)) {
    throw new Error('no access');
  }
  const handle = await entry.createSyncAccessHandle();
  let done = 0;
  let told = 0;
  const waits = () => report({ kind: 'progress', done, waits: true });
  try {
    handle.truncate(0);
    report({ kind: 'ready' });
    for await (const part of run(job, { signal: stop.signal, waits })) {
      if (handle.write(part, { at: done }) !== part.length) {
        throw new DOMException('the disk is full', 'QuotaExceededError');
      }
      done += part.length;
      if (Date.now() - told > 200) {
        told = Date.now();
        report({ kind: 'progress', done, waits: false });
      }
    }
    handle.flush();
  } finally {
    handle.close();
  }
  report({ kind: 'done' });
}

addEventListener('message', ({ data }: MessageEvent<'stop' | { name: string; job: Job }>) => {
  if (data === 'stop') {
    stop.abort();
    return;
  }
  write(data.name, data.job).catch((error: unknown) => {
    report({ kind: 'failed', problem: wordFor(error) });
  });
});
