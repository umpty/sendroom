import { type Job, type Report, run } from './job.ts';
import { wordFor } from './problem.ts';

type Extendable = Event & { readonly waitUntil: (until: Promise<unknown>) => void };
type Asked = Extendable & {
  readonly request: Request;
  readonly respondWith: (response: Response) => void;
};
type Told = Extendable & { readonly data: unknown; readonly ports: readonly MessagePort[] };

declare global {
  interface WindowEventMap {
    readonly fetch: Asked;
    readonly install: Extendable;
    readonly activate: Extendable;
  }
}

type Waiting = { readonly job: Job; readonly port: MessagePort; readonly taken: () => void };

const waiting = new Map<string, Waiting>();
const longestWait = 60_000;

declare const skipWaiting: () => Promise<void>;
declare const clients: { readonly claim: () => Promise<void> };

function isTold(event: Event): event is Told {
  return 'waitUntil' in event && 'ports' in event;
}

function isOrder(data: unknown): data is { readonly token: string; readonly job: Job } {
  return typeof data === 'object' && data !== null && 'token' in data && 'job' in data;
}

/** Only a file of this name is made, whatever its letters are. */
function disposition(name: string): string {
  const plain = name.replace(/[^\w. -]/g, '_');
  const full = encodeURIComponent(name).replace(
    /['()*]/g,
    (letter) => `%${letter.charCodeAt(0).toString(16)}`,
  );
  return `attachment; filename="${plain}"; filename*=UTF-8''${full}`;
}

function answer({ job, port }: Waiting): Response {
  const stop = new AbortController();
  const report = (message: Report) => port.postMessage(message);
  let done = 0;
  let told = 0;
  port.onmessage = () => stop.abort();
  const parts = run(job, {
    signal: stop.signal,
    waits: () => report({ kind: 'progress', done, waits: true }),
  });
  const body = new ReadableStream<Uint8Array>(
    {
      async pull(controller) {
        try {
          const next = await parts.next();
          if (next.done) {
            controller.close();
            report({ kind: 'done' });
            return;
          }
          controller.enqueue(next.value);
          done += next.value.length;
          if (Date.now() - told > 200) {
            told = Date.now();
            report({ kind: 'progress', done, waits: false });
          }
        } catch (error) {
          controller.error(error);
          report(
            stop.signal.aborted ? { kind: 'stopped' } : { kind: 'failed', problem: wordFor(error) },
          );
        }
      },
      cancel() {
        stop.abort();
        report({ kind: 'stopped' });
      },
    },
    { highWaterMark: 2 },
  );
  return new Response(body, {
    headers: {
      'Content-Type': 'application/octet-stream',
      'Content-Length': String(job.size),
      'Content-Disposition': disposition(job.name),
      'Content-Security-Policy': "default-src 'none'",
      'X-Content-Type-Options': 'nosniff',
      'Cache-Control': 'no-store',
    },
  });
}

addEventListener('install', (event) => event.waitUntil(skipWaiting()));
addEventListener('activate', (event) => event.waitUntil(clients.claim()));

addEventListener('message', (event) => {
  // The page also sends words that only keep this worker awake.
  const { data, ports }: { data: unknown; ports: readonly MessagePort[] } = event;
  const [port] = ports;
  if (!isTold(event) || !isOrder(data) || port === undefined) {
    return;
  }
  event.waitUntil(
    new Promise<void>((taken) => {
      waiting.set(data.token, { job: data.job, port, taken });
      setTimeout(() => {
        waiting.delete(data.token);
        taken();
      }, longestWait);
    }),
  );
  port.postMessage({ kind: 'ready' } satisfies Report);
});

addEventListener('fetch', (event) => {
  const token = new URL(event.request.url).pathname.split('/').at(-1) ?? '';
  const found = waiting.get(token);
  if (found === undefined) {
    event.respondWith(new Response('', { status: 404 }));
    return;
  }
  waiting.delete(token);
  found.taken();
  event.respondWith(answer(found));
});
