import { type ChildProcess, execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import {
  request as ask,
  createServer as createHttpServer,
  type Server as HttpServer,
} from 'node:http';
import { connect, createServer, type Server, type Socket } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { AxeBuilder } from '@axe-core/playwright';
import { test as base, expect, type Page } from '@playwright/test';

/** A real server with a directory of its own. */
export class Room {
  readonly data = mkdtempSync(join(tmpdir(), 'sendroom-e2e-'));
  readonly #program = resolve('test-results/sendroom');
  readonly #environment = { ...process.env, SENDROOM_DATA: this.data, SENDROOM_MIN_FREE: '0' };
  #server: ChildProcess | undefined;
  address = '';
  key = '';

  async start(): Promise<void> {
    const server = spawn(this.#program, ['serve', '--listen', '127.0.0.1:0'], {
      env: this.#environment,
      stdio: ['ignore', 'pipe', 'inherit'],
    });
    this.#server = server;
    for await (const line of createInterface(server.stdout)) {
      const port = /"address":"127\.0\.0\.1:(\d+)"/.exec(line)?.[1];
      if (port !== undefined) {
        this.address = `http://localhost:${port}`;
        break;
      }
    }
    server.stdout.resume();
    this.key = this.run('key', 'add', `me-${Date.now()}`).trim();
  }

  run(...command: readonly string[]): string {
    return execFileSync(this.#program, command, { env: this.#environment }).toString();
  }

  /** Runs a command that asks for a link. */
  open(link: string, ...command: readonly string[]): string {
    const environment = { ...this.#environment, SENDROOM_LINK: link };
    return execFileSync(this.#program, command, { env: environment }).toString();
  }

  /** Sends something with the program and returns the link. */
  send(state: string, ...what: readonly string[]): string {
    const environment = {
      ...this.#environment,
      SENDROOM_SERVER: this.address,
      SENDROOM_KEY: this.key,
      XDG_STATE_HOME: state,
    };
    return execFileSync(this.#program, ['send', '--quiet', ...what], { env: environment })
      .toString()
      .trim();
  }

  stop(): void {
    this.#server?.kill();
    rmSync(this.data, { recursive: true, force: true });
  }
}

/** Stands between a browser and the server, and cuts all connections when it is told to. */
export class Line {
  readonly #sockets = new Set<Socket>();
  readonly #server: Server;
  #cut = false;
  /** How many bytes came from the browser. */
  sent = 0;
  /** And how many went back. */
  received = 0;

  constructor(port: number) {
    this.#server = createServer((outside) => {
      if (this.#cut) {
        outside.destroy();
        return;
      }
      const inside = connect(port, '127.0.0.1');
      outside.on('data', (data) => {
        this.sent += data.length;
      });
      inside.on('data', (data) => {
        this.received += data.length;
      });
      outside.pipe(inside).pipe(outside);
      for (const [one, other] of [
        [outside, inside],
        [inside, outside],
      ] as const) {
        this.#sockets.add(one);
        one.on('error', () => other.destroy());
        one.on('close', () => {
          this.#sockets.delete(one);
          other.destroy();
        });
      }
    });
  }

  async listen(): Promise<string> {
    await new Promise<void>((done) => {
      this.#server.listen(0, '127.0.0.1', done);
    });
    const address = this.#server.address();
    return `http://localhost:${typeof address === 'object' ? address?.port : ''}`;
  }

  async cutFor(time: number): Promise<void> {
    this.#cut = true;
    for (const socket of this.#sockets) {
      socket.destroy();
    }
    await new Promise((done) => setTimeout(done, time));
    this.#cut = false;
  }

  close(): void {
    this.#cut = true;
    for (const socket of this.#sockets) {
      socket.destroy();
    }
    this.#server.close();
  }
}

/** Passes a request on when all of it is there, and waits for that no longer than a second. The line is slow. */
export async function impatient(target: string): Promise<{ address: string; proxy: HttpServer }> {
  const perSecond = 200 * 1024;
  const proxy = createHttpServer(async (request, response) => {
    const began = Date.now();
    const parts: Buffer[] = [];
    let length = 0;
    try {
      for await (const part of request) {
        parts.push(part);
        length += part.length;
        await new Promise((done) => setTimeout(done, (part.length / perSecond) * 1000));
        if (Date.now() - began > 1000) {
          request.socket.destroy();
          return;
        }
      }
      const { method = 'GET', url = '/', headers } = request;
      const inside = ask(target + url, { method, headers }, (answer) => {
        response.writeHead(answer.statusCode ?? 502, answer.headers);
        answer.pipe(response);
      });
      inside.on('error', () => response.destroy());
      inside.end(Buffer.concat(parts, length));
    } catch {
      response.destroy();
    }
  });
  await new Promise<void>((done) => {
    proxy.listen(0, '127.0.0.1', done);
  });
  const address = proxy.address();
  return {
    address: `http://localhost:${typeof address === 'object' ? address?.port : ''}`,
    proxy,
  };
}

/** What engines say about themselves, and about refusals and broken connections, which the tests look for on the page. */
const chatter = /execution of microtasks|cross-origin isolated|Failed to load resource/;

/** Fails when the page logs an error, or asks another origin for anything. */
export function watch(page: Page): string[] {
  const problems: string[] = [];
  page.on('request', (request) => {
    if (new URL(request.url()).hostname !== 'localhost' && !request.url().startsWith('blob:')) {
      problems.push(`request to ${request.url()}`);
    }
  });
  page.on('console', (message) => {
    if (['error', 'warning'].includes(message.type()) && !chatter.test(message.text())) {
      problems.push(message.text());
    }
  });
  page.on('pageerror', (error) => problems.push(error.message));
  return problems;
}

type Fixtures = { readonly problems: string[]; readonly signed: Page };

export const test = base.extend<Fixtures, { room: Room }>({
  room: [
    async ({ browserName: _ }, use) => {
      const room = new Room();
      await room.start();
      await use(room);
      room.stop();
    },
    { scope: 'worker' },
  ],
  baseURL: async ({ room }, use) => use(room.address),
  problems: [
    async ({ page }, use) => {
      const problems = watch(page);
      await use(problems);
      expect(problems).toEqual([]);
    },
    { auto: true },
  ],
  signed: async ({ page, room }, use) => {
    await signIn(page, room.address, room.key);
    await use(page);
  },
});

/** Opens an address, again when nothing happens: WebKit on Linux gets the answer and sometimes does nothing with it. */
export async function visit(page: Page, address: string): Promise<void> {
  await expect(async () => {
    await page.goto('about:blank');
    await page.goto(address, { timeout: 60_000 });
  }).toPass();
}

export async function signIn(page: Page, address: string, key: string): Promise<void> {
  await visit(page, address);
  await page.getByLabel('Key').fill(key);
  await page.getByRole('button', { name: 'Sign in' }).click();
  // The script shows this one, so from here on it listens.
  await expect(page.getByRole('button', { name: 'Choose a folder' })).toBeVisible();
}

/** Checks what is on the page now with axe, in light and in dark. */
async function expectAccessible(page: Page): Promise<void> {
  for (const colorScheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme });
    const { violations } = await new AxeBuilder({ page }).setLegacyMode().analyze();
    const found = violations.map(({ id, nodes }) => `${id}: ${nodes.map((node) => node.html)}`);
    expect(found, colorScheme).toEqual([]);
  }
}

/** Checks that nothing sticks out, also at the narrowest width that is supported. */
async function expectFits(page: Page): Promise<void> {
  for (const width of [1440, 1024, 390, 320]) {
    await page.setViewportSize({ width, height: 700 });
    const { scrollWidth, wide } = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      wide: [...document.querySelectorAll('body *')]
        .filter((element) => element.checkVisibility() && !element.matches('.unseen'))
        .filter((element) => element.getBoundingClientRect().right > innerWidth + 1)
        .map((element) => element.outerHTML.slice(0, 80)),
    }));
    expect(scrollWidth, `at ${width}`).toBeLessThanOrEqual(width);
    expect(wide, `at ${width}`).toEqual([]);
  }
}

const controls = 'a[href], button, input, select, textarea, summary, [tabindex="0"]';

async function expectFocus(page: Page): Promise<void> {
  await page.keyboard.press('Tab');
  for (const control of await page.locator(controls).filter({ visible: true }).all()) {
    await control.focus();
    await expect(control).not.toHaveCSS('outline-style', 'none');
  }
}

export async function expectGood(page: Page): Promise<void> {
  await expectAccessible(page);
  await expectFocus(page);
  await expectFits(page);
}

export { expect };
