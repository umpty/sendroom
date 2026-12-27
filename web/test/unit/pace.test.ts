import { expect, test } from 'vitest';
import { Pace } from '../../src/pace.ts';

const megabyte = 1024 * 1024;

test('a quick connection sends more at a time, a slow one less', () => {
  const pace = new Pace(4 * megabyte);
  expect(pace.body).toBe(megabyte);
  for (const body of [2, 4, 4]) {
    pace.sent(pace.body, 100);
    expect(pace.body).toBe(body * megabyte);
  }
  pace.sent(100, 100);
  pace.sent(pace.body, 3000);
  expect(pace.body).toBe(4 * megabyte);
  for (const body of [2, 1, 1 / 2, 1 / 4, 1 / 8, 1 / 16, 1 / 16]) {
    pace.sent(pace.body, 6000);
    expect(pace.body).toBe(body * megabyte);
  }
  pace.sent(100, 100);
  expect(pace.body).toBe(megabyte / 16);
});

test('never sends more again than a proxy took', () => {
  const pace = new Pace(4 * megabyte);
  pace.sent(pace.body, 100);
  expect(pace.tooLarge()).toBe(true);
  pace.sent(pace.body, 100);
  expect(pace.body).toBe(megabyte);
  for (let times = 0; times < 4; times += 1) {
    expect(pace.tooLarge()).toBe(true);
  }
  expect(pace.tooLarge()).toBe(false);
});
