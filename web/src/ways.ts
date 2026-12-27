import { newId } from './encoding.ts';
import { isReport, type Job, type Report, run } from './job.ts';
import { beside, trusted } from './trusted.ts';

/** After how long nobody needs what a download left in the storage of the page. */
export const oldAfter = 60 * 60_000;
const copyTime = 15 * 60_000;
const slowDisk = 20_000;
const awake = 10_000;
const startTime = 15_000;

export type Way = 'stream' | 'disk' | 'memory';

export type Watch = {
  readonly progress: (done: number, waits: boolean) => void;
  readonly signal: AbortSignal;
};

/** It went wrong on the other side of a worker. */
export class SaveError extends Error {
  override name = 'SaveError';
}

/** Starts the worker that turns a stream into a download. */
export async function streamer(): Promise<ServiceWorker> {
  const registration = await navigator.serviceWorker.register(
    trusted.createScriptURL('/download.js'),
    {
      scope: '/download/',
      updateViaCache: 'none',
    },
  );
  const worker = registration.active ?? registration.waiting ?? registration.installing;
  if (worker === null) {
    throw new SaveError('no worker');
  }
  if (worker.state !== 'activated') {
    await new Promise<void>((done, fail) => {
      const timer = setTimeout(() => fail(new SaveError('no worker')), startTime);
      worker.addEventListener('statechange', () => {
        if (worker.state === 'activated') {
          clearTimeout(timer);
          done();
        }
      });
    });
  }
  return worker;
}

function follow(
  port: Pick<MessagePort, 'addEventListener'>,
  { progress, signal }: Watch,
  ready: () => void,
): Promise<void> {
  return new Promise((done, fail) => {
    port.addEventListener('message', ({ data }: MessageEvent<unknown>) => {
      const report: Report = isReport(data) ? data : { kind: 'failed', problem: 'unknown' };
      if (report.kind === 'ready') {
        ready();
      } else if (report.kind === 'progress') {
        progress(report.done, report.waits);
      } else if (report.kind === 'done') {
        done();
      } else {
        const problem = report.kind === 'failed' && !signal.aborted ? report.problem : 'stopped';
        fail(new SaveError(problem));
      }
    });
  });
}

async function viaStream(job: Job, watch: Watch): Promise<void> {
  const worker = await streamer();
  const { port1: port, port2: other } = new MessageChannel();
  const token = newId();
  const frame = document.createElement('iframe');
  frame.hidden = true;
  const over = follow(port, watch, () => {
    frame.src = `/download/${token}`;
    document.body.append(frame);
  });
  port.start();
  watch.signal.addEventListener('abort', () => port.postMessage('stop'));
  // A browser ends a worker that hears nothing for half a minute, also in the middle of a download.
  const timer = setInterval(() => worker.postMessage('awake'), awake);
  worker.postMessage({ token, job }, [other]);
  try {
    await over;
  } finally {
    clearInterval(timer);
    setTimeout(() => frame.remove(), awake);
    port.close();
  }
}

function hand(file: Blob, name: string): void {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(file);
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(link.href), oldAfter);
}

async function viaDisk(job: Job, watch: Watch): Promise<void> {
  const name = `sendroom-${Date.now()}-${newId()}`;
  const worker = new Worker(beside('./disk.js'), { type: 'module' });
  const root = await navigator.storage.getDirectory();
  try {
    const over = follow(worker, watch, () => undefined);
    watch.signal.addEventListener('abort', () => worker.postMessage('stop'));
    worker.postMessage({ name, job });
    await over;
  } catch (error) {
    await root.removeEntry(name).catch(() => undefined);
    throw error;
  } finally {
    worker.terminate();
  }
  const file = await (await root.getFileHandle(name)).getFile();
  if (file.size !== job.size) {
    throw new SaveError('disk');
  }
  hand(file, job.name);
  // The browser copies it after this, and does not say when it is done.
  setTimeout(() => root.removeEntry(name).catch(() => undefined), copyTime + job.size / slowDisk);
}

async function viaMemory(job: Job, { progress, signal }: Watch): Promise<void> {
  const parts: Uint8Array<ArrayBuffer>[] = [];
  let done = 0;
  for await (const part of run(job, { signal, waits: () => progress(done, true) })) {
    parts.push(part);
    done += part.length;
    progress(done, false);
  }
  hand(new Blob(parts), job.name);
}

export function save(job: Job, way: Way, watch: Watch): Promise<void> {
  return { stream: viaStream, disk: viaDisk, memory: viaMemory }[way](job, watch);
}
