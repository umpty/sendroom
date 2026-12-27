import { execFileSync } from 'node:child_process';
import { readdirSync, readFileSync } from 'node:fs';

function read(path: string, pattern: RegExp): number {
  try {
    return Number(pattern.exec(readFileSync(path, 'utf8'))?.[1] ?? 0);
  } catch {
    // The process is gone, or belongs to somebody else.
    return 0;
  }
}

/** The memory of all processes that one started, in kilobytes. Shared parts count once. */
function below(root: number): number {
  const children = new Map<number, number[]>();
  for (const entry of readdirSync('/proc').filter((one) => /^\d+$/.test(one))) {
    const parent = read(`/proc/${entry}/status`, /^PPid:\s+(\d+)/m);
    children.set(parent, [...(children.get(parent) ?? []), Number(entry)]);
  }
  const sum = (one: number): number =>
    (children.get(one) ?? []).reduce(
      (total, child) => total + read(`/proc/${child}/smaps_rollup`, /^Pss:\s+(\d+)/m) + sum(child),
      0,
    );
  return sum(root);
}

/** Safari starts its processes far away from the driver, so there they are found by their names. */
function ofSafari(): number {
  return execFileSync('ps', ['-axo', 'rss=,comm='])
    .toString()
    .split('\n')
    .filter((line) => /WebKit|Safari/.test(line) && !/safaridriver/.test(line))
    .reduce((total, line) => total + Number.parseInt(line, 10), 0);
}

/** The memory of a browser with all its processes, in megabytes. */
export function memoryOf(driver: number, safari: boolean): number {
  return Math.round((safari ? ofSafari() : below(driver)) / 1024);
}
