import { oldAfter, streamer, type Way } from './ways.ts';

const memoryLimit = 256 * 1024 * 1024;
const spare = 64 * 1024 * 1024;

/** Safari collects what a worker streams into a download and never saves it, so there it goes over the disk. */
export function streams(vendor = navigator.vendor): boolean {
  return 'serviceWorker' in navigator && !vendor.startsWith('Apple');
}

/** Finds out how a file of this size can be saved here, or that it cannot. */
export async function wayFor(size: number, streaming = streams()): Promise<Way | undefined> {
  if (streaming && (await streamer().catch(() => undefined)) !== undefined) {
    return 'stream';
  }
  if (await fits(size)) {
    return 'disk';
  }
  return size <= memoryLimit ? 'memory' : undefined;
}

/** Asks for room in the storage of the page, and tries whether it works at all. */
async function fits(size: number): Promise<boolean> {
  try {
    await sweep();
    const { quota = 0, usage = 0 } = await navigator.storage.estimate();
    await navigator.storage.getDirectory();
    return quota - usage > size + spare;
  } catch {
    return false;
  }
}

/** Removes what earlier downloads left in the storage of the page. */
export async function sweep(now = Date.now()): Promise<void> {
  const root = await navigator.storage.getDirectory();
  for await (const name of root.keys()) {
    const [, made] = /^sendroom-(\d+)-/.exec(name) ?? [];
    if (made !== undefined && now - Number(made) > oldAfter) {
      await root.removeEntry(name).catch(() => undefined);
    }
  }
}
