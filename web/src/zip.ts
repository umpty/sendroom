import type { Entry } from './list.ts';

const small = 0xffffffff;
const encoder = new TextEncoder();

/** One file in an archive, with the place where its bytes are. */
export type Packed = Entry & { readonly start: number };

const table = Array.from({ length: 256 }, (_, index) => {
  let value = index;
  for (let bit = 0; bit < 8; bit += 1) {
    value = value & 1 ? (value >>> 1) ^ 0xedb88320 : value >>> 1;
  }
  return value >>> 0;
});

export function crc32(data: Uint8Array, before = 0): number {
  let value = ~before;
  for (const byte of data) {
    value = (table[(value ^ byte) & 0xff] ?? 0) ^ (value >>> 8);
  }
  return ~value >>> 0;
}

/** Writes numbers with the lowest byte first. */
function record(
  ...fields: readonly (readonly [bytes: 2 | 4 | 8, value: number])[]
): Uint8Array<ArrayBuffer> {
  const data = new DataView(new ArrayBuffer(fields.reduce((sum, [length]) => sum + length, 0)));
  let offset = 0;
  for (const [length, value] of fields) {
    if (length === 2) {
      data.setUint16(offset, value, true);
    } else if (length === 4) {
      data.setUint32(offset, value, true);
    } else {
      data.setBigUint64(offset, BigInt(value), true);
    }
    offset += length;
  }
  return new Uint8Array(data.buffer);
}

function join(...parts: readonly Uint8Array[]): Uint8Array<ArrayBuffer> {
  const all = new Uint8Array(parts.reduce((sum, { length }) => sum + length, 0));
  let offset = 0;
  for (const part of parts) {
    all.set(part, offset);
    offset += part.length;
  }
  return all;
}

/** Dates in an archive have no time zone. Most programs take them for the time of the machine. */
function dosTime(modified: string | undefined): readonly [time: number, date: number] {
  const moment = new Date(modified ?? 0);
  const year = Math.min(Math.max(moment.getFullYear(), 1980), 2107);
  if (Number.isNaN(moment.getTime()) || year !== moment.getFullYear()) {
    return [0, 0x21];
  }
  return [
    (moment.getHours() << 11) | (moment.getMinutes() << 5) | (moment.getSeconds() >> 1),
    ((year - 1980) << 9) | ((moment.getMonth() + 1) << 5) | moment.getDate(),
  ];
}

type Header = { readonly file: Packed; readonly name: Uint8Array; readonly offset: number };

const flags = 0x0808;

function local({ file, name }: Header): Uint8Array<ArrayBuffer> {
  const [time, date] = dosTime(file.modified);
  const large = file.size >= small;
  const extra = large ? record([2, 1], [2, 16], [8, 0], [8, 0]) : new Uint8Array(0);
  const sizes = large ? small : 0;
  return join(
    record([4, 0x04034b50], [2, large ? 45 : 20], [2, flags], [2, 0], [2, time], [2, date]),
    record([4, 0], [4, sizes], [4, sizes], [2, name.length], [2, extra.length]),
    name,
    extra,
  );
}

function descriptor(crc: number, size: number): Uint8Array<ArrayBuffer> {
  const wide = size >= small ? 8 : 4;
  return record([4, 0x08074b50], [4, crc], [wide, size], [wide, size]);
}

function central({ file, name, offset }: Header, crc: number): Uint8Array<ArrayBuffer> {
  const [time, date] = dosTime(file.modified);
  const largeSize = file.size >= small;
  const large = largeSize || offset >= small;
  const extra = large
    ? record([2, 1], [2, 24], [8, file.size], [8, file.size], [8, offset])
    : new Uint8Array(0);
  const short = (value: number) => (large ? small : value);
  return join(
    record(
      [4, 0x02014b50],
      [2, (3 << 8) | (large ? 45 : 20)],
      [2, large ? 45 : 20],
      [2, flags],
      [2, 0],
    ),
    record([2, time], [2, date], [4, crc], [4, short(file.size)], [4, short(file.size)]),
    record(
      [2, name.length],
      [2, extra.length],
      [2, 0],
      [2, 0],
      [2, 0],
      [4, 0o100644 * 0x10000],
      [4, short(offset)],
    ),
    name,
    extra,
  );
}

function end(count: number, size: number, offset: number): Uint8Array<ArrayBuffer> {
  const large = count >= 0xffff || size >= small || offset >= small;
  const plain = record(
    [4, 0x06054b50],
    [4, 0],
    [2, large ? 0xffff : count],
    [2, large ? 0xffff : count],
    [4, large ? small : size],
    [4, large ? small : offset],
    [2, 0],
  );
  if (!large) {
    return plain;
  }
  return join(
    record(
      [4, 0x06064b50],
      [8, 44],
      [2, 45],
      [2, 45],
      [4, 0],
      [4, 0],
      [8, count],
      [8, count],
      [8, size],
      [8, offset],
    ),
    record([4, 0x07064b50], [4, 0], [8, offset + size], [4, 1]),
    plain,
  );
}

function headers(files: readonly Packed[]): {
  readonly all: readonly Header[];
  readonly length: number;
} {
  let offset = 0;
  const all = files.map((file) => {
    const header = { file, name: encoder.encode(file.path), offset };
    offset += local(header).length + file.size + descriptor(0, file.size).length;
    return header;
  });
  return { all, length: offset };
}

/** How long an archive is going to be. Nothing in it is compressed, so that is known before. */
export function zipSize(files: readonly Packed[]): number {
  const { all, length } = headers(files);
  const index = all.reduce((sum, header) => sum + central(header, 0).length, 0);
  return length + index + end(files.length, index, length).length;
}

/** Writes an archive while its files are read, each one once and in the given order. */
export async function* zip(
  files: readonly Packed[],
  read: (from: number, to: number) => AsyncIterable<Uint8Array<ArrayBuffer>>,
): AsyncGenerator<Uint8Array<ArrayBuffer>> {
  const { all, length } = headers(files);
  const index: Uint8Array[] = [];
  for (const header of all) {
    const { start, size } = header.file;
    yield local(header);
    let crc = 0;
    if (size > 0) {
      for await (const part of read(start, start + size)) {
        crc = crc32(part, crc);
        yield part;
      }
    }
    yield descriptor(crc, size);
    index.push(central(header, crc));
  }
  const list = join(...index);
  yield list;
  yield end(files.length, list.length, length);
}
