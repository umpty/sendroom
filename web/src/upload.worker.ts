import { wordFor } from './problem.ts';
import { type Order, type Progress, type Sent, upload } from './upload.ts';

export type UploadReport =
  | ({ readonly kind: 'progress' } & Progress)
  | ({ readonly kind: 'sent' } & Sent)
  | { readonly kind: 'failed'; readonly problem: string };

const stop = new AbortController();

function report(message: UploadReport): void {
  postMessage(message);
}

addEventListener('message', ({ data }: MessageEvent<Order | 'stop'>) => {
  if (data === 'stop') {
    stop.abort();
    return;
  }
  upload(data, (state) => report({ kind: 'progress', ...state }), { signal: stop.signal }).then(
    (sent) => report({ kind: 'sent', ...sent }),
    (error: unknown) => report({ kind: 'failed', problem: wordFor(error) }),
  );
});
