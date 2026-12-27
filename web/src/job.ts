import type { Persistence } from './api.ts';
import { openContent, type Source } from './content.ts';
import { type Entry, total } from './list.ts';
import { ListError } from './problem.ts';
import { padded } from './size.ts';
import { type Packed, zip, zipSize } from './zip.ts';

/** Everything that is needed to make one file for the disk: one of a transfer, or an archive of several. */
export type Job = {
  readonly source: Source;
  /** How long the content is when nobody changed it. */
  readonly length: number;
  readonly name: string;
  readonly size: number;
  readonly files: readonly Packed[];
  readonly archive: boolean;
};

/** Finds out where each file starts. They follow each other. */
export function pack(files: readonly Entry[]): readonly Packed[] {
  let start = 0;
  return files.map((file) => {
    const packed = { ...file, start };
    start += file.size;
    return packed;
  });
}

/** How large the file is that is made of some files. */
export function jobSize(chosen: readonly Packed[]): number {
  const [first] = chosen;
  return chosen.length === 1 && first !== undefined ? first.size : zipSize(chosen);
}

export function newJob(
  source: Source,
  all: readonly Entry[],
  chosen: readonly Packed[],
  archive: string,
): Job {
  const [first] = chosen;
  const alone = chosen.length === 1 && first !== undefined;
  return {
    source,
    length: padded(total(all)),
    name: alone ? (first.path.split('/').at(-1) ?? '') : archive,
    size: jobSize(chosen),
    files: chosen,
    archive: !alone,
  };
}

/** Gives the bytes of the file, all of them checked. */
export async function* run(
  job: Job,
  persistence: Persistence = {},
): AsyncGenerator<Uint8Array<ArrayBuffer>> {
  const { length, read } = await openContent(job.source, persistence);
  if (length !== job.length) {
    throw new ListError('damaged');
  }
  if (job.archive) {
    yield* zip(job.files, read);
    return;
  }
  for (const { start, size } of job.files) {
    if (size > 0) {
      yield* read(start, start + size);
    }
  }
}

/** What a worker tells about a job. */
export type Report =
  | { readonly kind: 'ready' }
  | { readonly kind: 'progress'; readonly done: number; readonly waits: boolean }
  | { readonly kind: 'done' }
  | { readonly kind: 'stopped' }
  | { readonly kind: 'failed'; readonly problem: string };

export function isReport(value: unknown): value is Report {
  return typeof value === 'object' && value !== null && 'kind' in value;
}
