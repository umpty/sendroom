import { execFileSync, spawn } from 'node:child_process';
import { mkdirSync, mkdtempSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { Room } from '../e2e/site.ts';
import { hashOf, make, narrow, say } from './files.ts';
import { memoryOf } from './memory.ts';

// Sends and saves files of many gigabytes with a browser as people have it, and looks at its memory. It speaks WebDriver
// itself, because Playwright makes a browser keep everything that it sends and receives.
// node test/large/browser.ts <chrome|firefox|safari|iphone> <megabytes> <seconds that a slow download takes>

const [, , browser = '', megabytes = '5000', slowly = '400'] = process.argv;
const size = Number(megabytes);
const phone = browser === 'iphone';
const apple = phone || browser === 'safari';
const patience = 40 * 60_000;
const pause = (time: number) => new Promise((done) => setTimeout(done, time));

const work = mkdtempSync(join(apple ? homedir() : tmpdir(), 'sendroom-large-'));
const saved = browser === 'safari' ? join(homedir(), 'Downloads') : join(work, 'saved');
mkdirSync(saved, { recursive: true });
const shots = resolve('test-results/large');
mkdirSync(shots, { recursive: true });

const drivers: Record<string, { command: string[]; wanted: object }> = {
  chrome: {
    command: ['chromedriver', '--port=4444'],
    wanted: {
      browserName: 'chrome',
      'goog:chromeOptions': {
        args: ['--headless=new', '--no-sandbox'],
        prefs: {
          'download.default_directory': saved,
          'profile.default_content_setting_values.automatic_downloads': 1,
        },
      },
    },
  },
  firefox: {
    command: ['geckodriver', '--port', '4444'],
    wanted: {
      browserName: 'firefox',
      'moz:firefoxOptions': {
        args: ['-headless'],
        prefs: {
          'browser.download.folderList': 2,
          'browser.download.dir': saved,
          'browser.download.useDownloadDir': true,
          'browser.download.always_ask_before_handling_new_types': false,
        },
      },
    },
  },
  safari: { command: ['safaridriver', '--port', '4444'], wanted: { browserName: 'Safari' } },
  iphone: {
    command: ['safaridriver', '--port', '4444'],
    wanted: {
      browserName: 'Safari',
      platformName: 'iOS',
      'safari:useSimulator': true,
      'safari:deviceUDID': process.env['DEVICE'],
    },
  },
};
const chosen = drivers[browser];
if (chosen === undefined) {
  throw new Error('which browser?');
}

/** What is in an answer that has this shape according to the standard. */
function part(value: unknown, ...names: readonly string[]): unknown {
  let found = value;
  for (const name of names) {
    found = typeof found === 'object' && found !== null ? Reflect.get(found, name) : undefined;
  }
  return found;
}

async function ask(method: string, path: string, body?: unknown): Promise<unknown> {
  const response = await fetch(`http://127.0.0.1:4444${path}`, {
    method,
    headers: { 'Content-Type': 'application/json' },
    ...(body !== undefined && { body: JSON.stringify(body) }),
  });
  const value = part(await response.json(), 'value');
  if (!response.ok) {
    throw new Error(`${path}: ${JSON.stringify(value).slice(0, 500)}`);
  }
  return value;
}

const [command = '', ...options] = chosen.command;
const driver = spawn(command, options, { stdio: ['ignore', 'inherit', 'inherit'] });
const room = new Room();
await room.start();
for (let tries = 0; tries < 60; tries += 1) {
  const answers = await fetch('http://127.0.0.1:4444/status').then(
    () => true,
    () => false,
  );
  if (answers) {
    break;
  }
  await pause(1000);
}
const wanted = { capabilities: { alwaysMatch: chosen.wanted } };
/** A phone that was just started is not always ready. */
const again = () => ask('POST', '/session', wanted);
const opened = await again().catch(again).catch(again);
await ask('POST', `/session/${part(opened, 'sessionId')}/timeouts`, { script: 1_800_000 });
const session = `/session/${part(opened, 'sessionId')}`;
const about = (name: string) => part(opened, 'capabilities', name) ?? '';
say(
  'browser',
  `${about('browserName')} ${about('browserVersion')} on ${about('platformName')} ${about('safari:platformVersion')}`,
);

const memory = () => memoryOf(driver.pid ?? 0, apple);
const go = (address: string) => ask('POST', `${session}/url`, { url: address });

async function evaluate(script: string, given = ''): Promise<string> {
  const value = await ask('POST', `${session}/execute/async`, {
    script: `const [given, done] = arguments; (async () => { ${script} })().then(done, (error) => done('failed ' + error));`,
    args: [given],
  });
  return String(value ?? '');
}

async function element(css: string): Promise<string> {
  for (let tries = 0; ; tries += 1) {
    try {
      const found = await ask('POST', `${session}/element`, { using: 'css selector', value: css });
      return `${session}/element/${part(found, 'element-6066-11e4-a52e-4f735466cecf')}`;
    } catch (error) {
      if (tries === 240) {
        throw error;
      }
      await pause(500);
    }
  }
}

async function click(css: string): Promise<void> {
  if (phone) {
    // On a slow simulator a tap takes so long that it selects the text of the button.
    await element(css);
    await evaluate('document.querySelector(given).click()', css);
    return;
  }
  for (let tries = 0; ; tries += 1) {
    try {
      await ask('POST', `${await element(css)}/click`, {});
      return;
    } catch (error) {
      // It may be on its way to the screen.
      if (tries === 240) {
        throw error;
      }
      await pause(500);
    }
  }
}

async function type(css: string, text: string): Promise<void> {
  const field = await element(css);
  if (phone) {
    await evaluate(`document.querySelector('${css}').value = given`, text);
  } else {
    await ask('POST', `${field}/value`, { text });
  }
}

async function shot(name: string): Promise<void> {
  const picture = String(await ask('GET', `${session}/screenshot`));
  writeFileSync(join(shots, `${browser}-${name}.png`), Buffer.from(picture, 'base64'));
}

/** Waits until something is so, and says how long that took and how much memory the browser had. */
async function measured<T>(what: string, over: () => Promise<T | undefined>): Promise<T> {
  const before = memory();
  let most = before;
  const began = Date.now();
  while (Date.now() - began < patience) {
    const found = await over();
    most = Math.max(most, memory());
    if (found !== undefined) {
      const took = (Date.now() - began) / 1000;
      say(
        what,
        `${took.toFixed(0)} s, ${(size / took).toFixed(0)} MB/s, memory ${before} MB before and ${most} MB at most`,
      );
      return found;
    }
    await pause(1000);
  }
  throw new Error(`${what} takes too long`);
}

/** What the page says at the end, or nothing yet. */
async function told(css: string): Promise<string | undefined> {
  const text = await evaluate(
    `return document.querySelector('[role=alert]')?.textContent ? 'alert: ' + document.querySelector('[role=alert]').textContent : ${css}`,
  );
  if (text.startsWith('alert: ') || text.startsWith('failed ')) {
    throw new Error(text);
  }
  return text === '' ? undefined : text;
}

/** Safari lets nobody read a file that a driver chose, so there the page makes the same file in its own storage. */
const madeInside = `
  const root = await navigator.storage.getDirectory();
  const entry = await root.getFileHandle('large.bin', { create: true });
  const into = await entry.createWritable();
  const block = new Uint8Array(1048576).map((_, index) => index * 7 + (index >> 8) * 13);
  for (let number = 0; number < ${size}; number += 1) {
    new DataView(block.buffer).setUint32((number * 4096) % 1048576, number);
    await into.write(block);
  }
  await into.close();
  const chosen = new DataTransfer();
  chosen.items.add(await entry.getFile());
  chosen.items.add(new File([block], 'small.bin'));
  const pick = document.querySelector('#pick');
  pick.files = chosen.files;
  pick.dispatchEvent(new Event('change', { bubbles: true }));
  return 'made';`;

async function send(large: string, small: string): Promise<string> {
  await go(room.address);
  await type('#key', room.key);
  await click('button');
  await element('#pick');
  if (apple) {
    say('a file', await evaluate(madeInside));
  } else {
    await type('#pick', `${large}\n${small}`);
  }
  await click('#send');
  const link = await measured('sending', () =>
    told("document.querySelector('[data-link] input')?.value"),
  );
  await shot('sent');
  if (apple) {
    await evaluate(
      "await (await navigator.storage.getDirectory()).removeEntry('large.bin'); return 'removed'",
    );
  }
  return link;
}

async function save(address: string, what: string, button: string): Promise<string> {
  const before = readdirSync(saved);
  await go('about:blank');
  await go(address);
  await element(button);
  say(
    'quota',
    await evaluate(
      "const { quota, usage } = await navigator.storage.estimate(); return Math.round(quota / 1048576) + ' MB, used ' + Math.round(usage / 1048576)",
    ),
  );
  await click(button);
  const done =
    "document.querySelector('#content [role=status]')?.textContent.match(/^(Saved|Check).*/)?.[0]";
  say('the page', await measured(what, () => told(done)));
  await shot(what.replaceAll(' ', '-'));
  if (phone) {
    return '';
  }
  return measured(`${what}, until the file has its name`, async () => {
    const found = readdirSync(saved).find(
      (name) => !before.includes(name) && /\.(bin|zip)$/.test(name),
    );
    return found !== undefined && statSync(join(saved, found)).size >= size * 1024 * 1024
      ? found
      : undefined;
  });
}

async function same(name: string, hash: string): Promise<void> {
  say('the same', String((await hashOf(join(saved, name))) === hash));
  rmSync(join(saved, name));
}

function unpack(name: string): void {
  const inside =
    'import sys,zipfile; z=zipfile.ZipFile(sys.argv[1]); print(z.testzip(), [i.file_size for i in z.infolist()])';
  const path = join(saved, name);
  say('unzip', execFileSync('unzip', ['-tq', path]).toString().trim());
  say('python', execFileSync('python3', ['-I', '-c', inside, path]).toString().trim());
  rmSync(join(saved, name));
}

try {
  const large = join(work, 'large.bin');
  const small = join(work, 'small.bin');
  const hash = make(large, size);
  make(small, 1);
  const link = await send(large, small);
  rmSync(large);
  const one = '[aria-label="Save large.bin"]';
  const name = await save(link, 'saving', one);
  if (!phone) {
    await same(name, hash);
    unpack(await save(link, 'saving all', '[aria-label="Save all files as an archive"]'));
    const { port, line } = await narrow(Number(new URL(room.address).port), size / Number(slowly));
    await same(await save(link.replace(/:\d+\//, `:${port}/`), 'saving slowly', one), hash);
    line.close();
  }
} catch (error) {
  say('failed', String(error));
  await shot('failed').catch(() => undefined);
  process.exitCode = 1;
} finally {
  await ask('DELETE', session).catch(() => undefined);
  driver.kill();
  room.stop();
  rmSync(work, { recursive: true, force: true });
}
process.exit();
