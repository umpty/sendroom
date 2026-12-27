import { vi } from 'vitest';
import { chunkBytes } from '../../src/size.ts';

/** A server that keeps one transfer in memory, behind a connection that breaks now and then. */
export class FakeServer {
  readonly #fetch = globalThis.fetch;
  readonly asked: string[] = [];
  content = new Uint8Array(0);
  received = 0;
  size = 0;
  /** The numbers of the requests that break. */
  breaks: readonly number[] = [];
  /** What a proxy lets through. */
  largest = Number.POSITIVE_INFINITY;
  /** How many bytes every part that is asked for has too little. */
  missing = 0;
  id = 'x';
  answer: (() => Response) | undefined;
  #count = 0;

  /** Stands in for the network until the result is called. */
  start(): () => void {
    const server = this;
    globalThis.fetch = (path, options) => server.#handle(String(path), options ?? {});
    const request = class extends EventTarget {
      readonly upload = new EventTarget();
      status = 0;
      responseText = '';
      #headers = new Headers();
      #ended = true;
      #sent: ReturnType<typeof setTimeout> | undefined;

      open(): void {
        clearTimeout(this.#sent);
        this.#ended = false;
        this.#headers = new Headers();
      }

      setRequestHeader(name: string, value: string): void {
        this.#headers.set(name, value);
      }

      getResponseHeader(): null {
        return null;
      }

      abort(): void {
        this.#end(0, '');
      }

      #end(status: number, text: string): void {
        if (!this.#ended) {
          this.#ended = true;
          this.status = status;
          this.responseText = text;
          this.dispatchEvent(new Event('loadend'));
        }
      }

      send(body: Uint8Array): void {
        const data = body.slice();
        this.#sent = setTimeout(() => {
          this.upload.dispatchEvent(new ProgressEvent('progress', { loaded: data.length / 2 }));
          const offset = Number(this.#headers.get('Upload-Offset'));
          const [status, text] = server.patch(offset, data);
          this.#end(status, text);
        });
      }
    };
    vi.stubGlobal('XMLHttpRequest', request);
    return () => {
      globalThis.fetch = this.#fetch;
      vi.unstubAllGlobals();
    };
  }

  get #broken(): boolean {
    this.#count += 1;
    return this.breaks.includes(this.#count);
  }

  state(changed: object = {}): string {
    return JSON.stringify({
      id: this.id,
      size: this.size,
      index_size: 1,
      received: this.received,
      created: '2026-01-01T00:00:00Z',
      expires: '2026-01-08T00:00:00Z',
      limit: 0,
      used: 0,
      ...changed,
    });
  }

  patch(offset: number, data: Uint8Array): [number, string] {
    this.asked.push('PATCH');
    if (data.length > this.largest) {
      return [413, '<html>'];
    }
    if (offset !== this.received) {
      return [409, '{"type":"urn:sendroom:offset"}'];
    }
    const broken = this.#broken;
    const part = broken ? data.subarray(0, data.length / 3) : data;
    this.content.set(part, offset);
    this.received += part.length;
    return broken ? [0, ''] : [200, this.state()];
  }

  async #handle(
    path: string,
    { method = 'GET', body, headers, signal }: RequestInit,
  ): Promise<Response> {
    this.asked.push(`${method} ${path}`);
    signal?.throwIfAborted();
    if (this.#broken) {
      throw new TypeError('Failed to fetch');
    }
    if (this.answer !== undefined) {
      return this.answer();
    }
    if (method === 'PUT') {
      this.size = Number(/"size":(\d+)/.exec(String(body))?.[1]);
      this.content = new Uint8Array(this.size);
      this.id = path.split('/').at(-1) ?? '';
      return new Response(this.state(), { status: 201 });
    }
    const range = /^bytes=(\d+)-(\d+)$/.exec(new Headers(headers).get('Range') ?? '');
    if (range === null) {
      return new Response(this.state());
    }
    const end = Number(range[2]) + 1 - this.missing;
    return new Response(this.content.slice(Number(range[1]), end), { status: 206 });
  }
}

/** Bytes that are different everywhere. */
export function pattern(size: number): Uint8Array<ArrayBuffer> {
  const data = new Uint8Array(size);
  for (let index = 0; index < size; index += 1) {
    data[index] = (index * 7 + (index >> 8) * 13 + Math.floor(index / chunkBytes) * 5) & 255;
  }
  return data;
}

export async function gather(parts: AsyncIterable<Uint8Array<ArrayBuffer>>): Promise<Uint8Array> {
  const all: Uint8Array<ArrayBuffer>[] = [];
  for await (const part of parts) {
    all.push(part);
  }
  return new Uint8Array(await new Blob(all).arrayBuffer());
}
