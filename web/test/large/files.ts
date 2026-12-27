import { createHash } from 'node:crypto';
import { closeSync, createReadStream, openSync, writeSync } from 'node:fs';
import { connect, createServer, type Server } from 'node:net';

const megabyte = 1024 * 1024;

/** Writes a file of so many megabytes that looks different everywhere, and returns its hash. */
export function make(path: string, megabytes: number): string {
  const whole = createHash('sha256');
  const block = Buffer.alloc(megabyte);
  for (let index = 0; index < block.length; index += 1) {
    block[index] = index * 7 + (index >> 8) * 13;
  }
  const file = openSync(path, 'w');
  for (let number = 0; number < megabytes; number += 1) {
    block.writeUInt32BE(number, (number * 4096) % megabyte);
    whole.update(block);
    writeSync(file, block);
  }
  closeSync(file);
  return whole.digest('hex');
}

export async function hashOf(path: string): Promise<string> {
  const whole = createHash('sha256');
  for await (const part of createReadStream(path, { highWaterMark: megabyte })) {
    whole.update(part);
  }
  return whole.digest('hex');
}

/** A line to the server that gives a browser no more than so many megabytes a second. */
export async function narrow(
  port: number,
  perSecond: number,
): Promise<{ port: number; line: Server }> {
  let free = Date.now();
  const line = createServer((outside) => {
    const inside = connect(port, '127.0.0.1');
    outside.pipe(inside);
    inside.on('data', (data) => {
      inside.pause();
      free = Math.max(free, Date.now()) + (data.length / megabyte / perSecond) * 1000;
      setTimeout(
        () => {
          outside.write(data, () => inside.resume());
        },
        Math.max(free - Date.now(), 0),
      );
    });
    inside.on('close', () => outside.end());
    outside.on('close', () => inside.destroy());
    inside.on('error', () => outside.destroy());
    outside.on('error', () => inside.destroy());
  });
  await new Promise<void>((done) => {
    line.listen(0, '127.0.0.1', done);
  });
  const address = line.address();
  return { port: typeof address === 'object' ? (address?.port ?? 0) : 0, line };
}

export function say(what: string, value: string): void {
  process.stdout.write(`${what}: ${value}\n`);
}
