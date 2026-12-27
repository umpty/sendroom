import { expect, expectGood, test } from './site.ts';

test('signing in and out', async ({ page, room }) => {
  await page.goto('/sent');
  await expect(page).toHaveURL(`${room.address}/`);
  await expectGood(page);
  await page.getByLabel('Key').fill('wrong');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('alert')).toHaveText('Unknown key');
  await page.getByLabel('Key').fill(room.key);
  await page.keyboard.press('Enter');
  await expect(page.getByRole('button', { name: 'Choose files' })).toBeVisible();
  await expectGood(page);
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page.getByLabel('Key')).toBeVisible();
});

test('a link that is damaged, over or for nothing', async ({ page }) => {
  const id = 'abcdefghijklmnopqrstuvwxya';
  for (const [path, text] of [
    [`/t/${id}`, 'The link is damaged'],
    [`/r/${id}#kx`, 'The link is damaged'],
    [`/i/${id}#z${'a'.repeat(52)}`, 'The link needs a newer version'],
    [`/t/${id}#k${'a'.repeat(52)}`, 'Nothing is here any more'],
    [`/r/${id}#k${'a'.repeat(52)}`, 'Nothing is here any more'],
    [`/i/${id}#k${'a'.repeat(52)}`, 'Nothing is here any more'],
  ] as const) {
    await page.goto('about:blank');
    await page.goto(path);
    await expect(page.getByRole('alert').filter({ hasText: text })).toBeVisible();
    await expectGood(page);
  }
});

test('an unknown address leads back to the start', async ({ page, room }) => {
  const response = await page.goto('/nothing/here');
  expect(response?.status()).toBe(404);
  await expectGood(page);
  await page.getByRole('main').getByRole('link').click();
  await expect(page).toHaveURL(`${room.address}/`);
});
