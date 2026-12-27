import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page } from '@playwright/test';
import { expect, expectGood, impatient, Line, signIn, test, visit, watch } from './site.ts';

const megabyte = 1024 * 1024;

/** Bytes that are different everywhere. */
function pattern(size: number, start = 0): Buffer {
  const data = Buffer.alloc(size);
  for (let index = 0; index < size; index += 1) {
    data[index] = start + index * 7 + (index >> 8) * 13 + (index >> 16) * 5;
  }
  return data;
}

function write(directory: string, name: string, content: Buffer | string): string {
  const path = join(directory, name);
  mkdirSync(join(path, '..'), { recursive: true });
  writeFileSync(path, content);
  return path;
}

async function saved(page: Page, name: string): Promise<{ name: string; path: string }> {
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name }).click();
  const done = await download;
  return { name: done.suggestedFilename(), path: await done.path() };
}

async function linkOf(page: Page, name = 'Link'): Promise<string> {
  await expect(page.getByLabel(name, { exact: true })).toBeVisible({ timeout: 300_000 });
  return page.getByLabel(name, { exact: true }).inputValue();
}

/** Clicks twice, and again when the second click came too late. */
async function confirm(button: Locator): Promise<void> {
  await expect(async () => {
    await button.click();
    await expect(button).toHaveText('Delete?', { timeout: 1000 });
    await button.click({ timeout: 2000 });
  }).toPass();
}

test('files go from page to page and to the program', async ({ signed, room, browser }, info) => {
  const large = pattern(20 * megabyte + 7);
  const files = [
    write(info.outputPath(), 'large.bin', large),
    write(info.outputPath(), 'a \u00e9 "quoted" file.txt', 'hello'),
    write(info.outputPath(), 'empty', ''),
  ];
  await signed.locator('#pick').setInputFiles(files);
  await expect(signed.getByText('3 files, 21.0 MB')).toBeVisible();
  await expectGood(signed);
  await signed.getByRole('button', { name: 'Remove empty' }).click();
  await signed.locator('#pick').setInputFiles(files.slice(2));
  await signed.getByLabel('Downloads').selectOption('3');
  await signed.getByRole('button', { name: 'Send', exact: true }).click();
  const link = await linkOf(signed);
  await expect(signed.getByText(/^Until .* or 3 downloads$/)).toBeVisible();
  await expectGood(signed);

  const page = await browser.newPage();
  const problems = watch(page);
  await visit(page, link);
  await expect(page.getByText('3 files, 21.0 MB')).toBeVisible();
  await expect(page.getByText(/3 downloads left$/)).toBeVisible();
  await expectGood(page);

  const one = await saved(page, 'Save large.bin');
  expect(one.name).toBe('large.bin');
  expect(readFileSync(one.path).equals(large)).toBe(true);
  await expect(page.getByText(/^(Saved|Check your downloads for) large.bin$/)).toBeVisible();
  await expect(page.getByText(/2 downloads left$/)).toBeVisible();

  const all = await saved(page, 'Save all files as an archive');
  expect(all.name).toMatch(/^sendroom-[\d-]+\.zip$/);
  const script =
    'import hashlib,sys,zipfile\nz=zipfile.ZipFile(sys.argv[1])\nassert z.testzip() is None\nfor n in z.namelist(): print(n,hashlib.sha256(z.read(n)).hexdigest())';
  const listed = execFileSync('python3', ['-I', '-c', script, all.path], {
    env: { ...process.env, PYTHONIOENCODING: 'utf-8' },
  }).toString();
  expect(
    listed
      .trim()
      .split('\n')
      .map((line) => line.replace(/ [0-9a-f]{64}$/, '')),
  ).toEqual(['large.bin', 'a \u00e9 "quoted" file.txt', 'empty']);
  await expect(page.getByText(/2 downloads left$/)).toBeVisible();
  const odd = await saved(page, 'Save a \u00e9 "quoted" file.txt');
  expect(readFileSync(odd.path).toString()).toBe('hello');
  expect(problems).toEqual([]);
  await page.close();

  const directory = info.outputPath('program');
  room.open(link, 'get', '--output', directory);
  expect(readFileSync(join(directory, 'large.bin')).equals(large)).toBe(true);
});

test('what the program sent opens in a page', async ({ page, room }, info) => {
  const tree = info.outputPath('tree');
  write(tree, 'a/b.txt', 'one');
  write(tree, 'c.bin', pattern(3 * megabyte));
  const link = room.send(info.outputPath('state'), tree);
  await visit(page, link);
  const { path } = await saved(page, 'Save tree/a/b.txt');
  expect(readFileSync(path).toString()).toBe('one');
});

test('a slow line behind a proxy that does not wait', async ({ page, room }, info) => {
  const { address, proxy } = await impatient(room.address);
  const file = pattern(500 * 1024);
  await signIn(page, address, room.key);
  await page.locator('#pick').setInputFiles(write(info.outputPath(), 'slow.bin', file));
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await visit(page, (await linkOf(page)).replace(address, room.address));
  const { path } = await saved(page, 'Save slow.bin');
  expect(readFileSync(path).equals(file)).toBe(true);
  proxy.close();
  proxy.closeAllConnections();
});

test('a page that is opened again goes on with its only download', async ({ page, room }, info) => {
  const file = write(info.outputPath(), 'once.txt', 'once');
  const link = room.send(info.outputPath('state'), '--downloads', '1', file);
  await visit(page, link);
  await saved(page, 'Save once.txt');
  await page.reload();
  const { path } = await saved(page, 'Save once.txt');
  expect(readFileSync(path).toString()).toBe('once');
  const other = await page.context().newPage();
  await visit(other, link);
  await other.getByRole('button', { name: 'Save once.txt' }).click();
  await expect(other.getByRole('alert')).toHaveText('No downloads left');
  await other.close();
});

test('a password is needed', async ({ signed, browser }, info) => {
  await signed.locator('#pick').setInputFiles(write(info.outputPath(), 'a.txt', 'hello'));
  await signed.getByLabel('Password (optional)').fill('correct horse');
  await signed.getByRole('button', { name: 'Send', exact: true }).click();
  const link = await linkOf(signed);
  await expect(signed.getByText(/with password$/)).toBeVisible();

  const page = await browser.newPage();
  await visit(page, link);
  await expectGood(page);
  await page.getByLabel('Password').fill('correct hose');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert')).toHaveText('Wrong password');
  await page.getByLabel('Password').fill('correct horse');
  await page.keyboard.press('Enter');
  const { path } = await saved(page, 'Save a.txt');
  expect(readFileSync(path).toString()).toBe('hello');
  await page.close();
});

test('somebody without a key sends to a request', async ({ signed, browser }, info) => {
  await signed.getByRole('link', { name: 'Requests' }).click();
  await expect(signed.getByText('Loading')).toBeHidden();
  await signed.getByLabel('Title').fill('Photos of the trip');
  await signed.getByRole('button', { name: 'Make links' }).click();
  const give = await linkOf(signed, 'Link to give away');
  const own = await linkOf(signed, 'Your inbox');
  await expectGood(signed);

  const guest = await (await browser.newContext()).newPage();
  const problems = watch(guest);
  await visit(guest, give);
  await expect(guest.getByRole('heading', { name: 'Photos of the trip' })).toBeVisible();
  await expectGood(guest);
  await guest.locator('#pick').setInputFiles(write(info.outputPath(), 'a.txt', 'hello'));
  await guest.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(guest.getByRole('heading', { name: 'Sent' })).toBeFocused();
  await expectGood(guest);
  await guest.getByRole('button', { name: 'Send more' }).click();
  await expect(guest.getByRole('button', { name: 'Choose files' })).toBeVisible();

  await visit(guest, own);
  await expectGood(guest);
  const { path } = await saved(guest, 'Save a.txt');
  expect(readFileSync(path).toString()).toBe('hello');
  await guest.getByRole('button', { name: /^Delete/ }).click();
  await guest.getByRole('button', { name: /^Delete/ }).click();
  await expect(guest.locator('bdi')).toHaveCount(0);
  expect(problems).toEqual([]);

  await signed.reload();
  await expect(signed.getByText(/, 0 uploads$/).first()).toBeVisible();
  await confirm(signed.getByRole('button', { name: /^Delete/ }).first());
});

test('what was sent can be deleted', async ({ signed, browser }, info) => {
  await signed.locator('#pick').setInputFiles(write(info.outputPath(), 'a.txt', 'hello'));
  await signed.getByRole('button', { name: 'Send', exact: true }).click();
  const link = await linkOf(signed);
  await signed.getByRole('link', { name: 'Sent' }).click();
  await expect(signed.getByText('Loading')).toBeHidden();
  await expectGood(signed);
  const first = signed.getByRole('listitem').first();
  const before = await signed.getByRole('listitem').count();
  await confirm(first.getByRole('button'));
  await expect(signed.getByRole('listitem')).toHaveCount(before - 1);
  const page = await browser.newPage();
  await visit(page, link);
  await expect(page.getByRole('alert')).toHaveText('Nothing is here any more');
  await page.close();
});

test('a transfer goes on after the connection broke', async ({ page, room }, info) => {
  const line = new Line(Number(new URL(room.address).port));
  const address = await line.listen();
  const large = pattern(40 * megabyte);
  await signIn(page, address, room.key);
  await page.locator('#pick').setInputFiles(write(info.outputPath(), 'large.bin', large));
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect.poll(() => line.sent, { timeout: 300_000 }).toBeGreaterThan(5 * megabyte);
  await line.cutFor(3000);
  const link = await linkOf(page);

  await visit(page, link);
  const before = line.received;
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Save large.bin' }).click();
  await expect
    .poll(() => line.received - before, { timeout: 300_000 })
    .toBeGreaterThan(5 * megabyte);
  await line.cutFor(3000);
  expect(readFileSync(await (await download).path()).equals(large)).toBe(true);
  line.close();
});
