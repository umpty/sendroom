import { expect, test } from 'vitest';
import { ChangedError, Interruption, ListError, Refusal, wordFor } from '../../src/problem.ts';
import { countText, dateText, say, sizeText, timeText, visible } from '../../src/texts.ts';

test('says what went wrong', () => {
  const said = [
    new Refusal('gone', 404),
    new Refusal('strange', 200),
    new ListError('damaged'),
    new ListError('name', 'a\u202eb'),
    new ChangedError('a: b'),
    new Interruption(),
    new DOMException('', 'QuotaExceededError'),
    new Error('x'),
  ].map((error) => say(wordFor(error)));
  expect(said).toEqual([
    'Nothing is here any more',
    'Something failed',
    'The files are damaged',
    'This name cannot be sent: a\\u{202e}b',
    'This file changed. Choose it again: a: b',
    'No connection',
    'Not enough room on this device',
    'Something failed',
  ]);
});

test('shows letters that cannot be seen', () => {
  expect(visible('ni\u00f1o \u4e2d\u200b\u0000\u3164')).toBe(
    'ni\u00f1o \u4e2d\\u{200b}\\u{0}\\u{3164}',
  );
});

test('writes numbers for people', () => {
  expect([0, 999, 1000, 999_950, 5_300_000_000, 2 ** 62].map(sizeText)).toEqual([
    '0 B',
    '999 B',
    '1.0 kB',
    '1.0 MB',
    '5.3 GB',
    '4611.7 PB',
  ]);
  expect([1, 59.5, 61, 3600, 5000].map(timeText)).toEqual([
    '1 s',
    '60 s',
    '2 min',
    '1 h 0 min',
    '1 h 24 min',
  ]);
  expect([1, 2].map((count) => countText(count, 'file', 'files'))).toEqual(['1 file', '2 files']);
  expect(dateText(new Date('2026-01-02T12:00:00Z'))).toContain('2026');
});
