import { Encrypter } from 'age-encryption';
import { describe, expect, test } from 'vitest';
import { enter, newSecret } from '../../src/encoding.ts';
import {
  type Entry,
  newIndex,
  openCard,
  openIndex,
  recipientOf,
  sealCard,
  sealIndex,
  total,
} from '../../src/list.ts';
import { ListError } from '../../src/problem.ts';
import { padded, paddedIndex } from '../../src/size.ts';

const now = new Date('2026-03-04T05:06:07.890Z');
const room = await enter(newSecret());
const recipient = await recipientOf(room.identity);

async function sealed(text: string): Promise<Uint8Array> {
  const sealer = new Encrypter();
  sealer.addRecipient(recipient);
  return sealer.encrypt(text);
}

async function problem(work: Promise<unknown>): Promise<string> {
  const error = await work.then(
    () => undefined,
    (reason: unknown) => reason,
  );
  return error instanceof ListError ? error.problem : 'none';
}

test('a list survives sealing and says little by its length', async () => {
  const files: Entry[] = [
    { path: 'a/b \u00e9.txt', size: 5, modified: '2026-01-02T03:04:05Z' },
    { path: 'c', size: 0 },
  ];
  const index = await newIndex(files, now);
  const small = await sealIndex(index, recipient);
  expect(await openIndex(small, room.identity)).toEqual(index);
  expect(index.created).toBe('2026-03-04T05:06:07Z');
  expect(total(files)).toBe(5);

  const more = Array.from({ length: 200 }, (_, number) => ({
    path: `${number}`.repeat(9),
    size: number,
  }));
  expect((await sealIndex(await newIndex(more, now), recipient)).length).toBe(small.length);
  expect(await problem(openIndex(small, (await enter(newSecret())).identity))).toBe('damaged');
});

describe('a list that deceives is refused', () => {
  test.each([
    '',
    '.',
    '..',
    '../x',
    'a/../x',
    '/x',
    'a//b',
    '.sendroom-x/y',
    '.SendRoom-',
    '.\u017fendroom-x',
    'a/',
    './a',
    'a\\b',
    'a\nb',
    'a\u0000',
    '\ud800',
    'x'.repeat(1025),
  ])('%j', async (path) => {
    expect(await problem(newIndex([{ path, size: 1 }], now))).toBe('name');
  });

  test.each([
    ['damaged', []],
    [
      'twice',
      [
        { path: 'a', size: 1 },
        { path: 'a', size: 1 },
      ],
    ],
    ['damaged', [{ path: 'a', size: -1 }]],
    ['damaged', [{ path: 'a', size: 0.5 }]],
    ['large', [{ path: 'a', size: 2 ** 51 }]],
    ['many', Array.from({ length: 10_001 }, (_, number) => ({ path: `${number}`, size: 0 }))],
  ])('%s', async (word, files) => {
    expect(await problem(newIndex(files, now))).toBe(word);
  });

  test('names that are too long together', async () => {
    const files = Array.from({ length: 5000 }, (_, number) => ({
      path: `${number}`.padEnd(1000, 'x'),
      size: 0,
    }));
    expect(await problem(sealIndex(await newIndex(files, now), recipient))).toBe('long');
  });
});

test.each([
  ['damaged', ''],
  ['damaged', '[]'],
  ['newer', '{"version":2}'],
  ['damaged', '{"version":1}'],
  ['damaged', '{"version":1,"created":"","identity":"","files":[{"path":1,"size":1}]}'],
  ['name', '{"version":1,"created":"","identity":"","files":[{"path":"../x","size":1}]}'],
])('what others sealed is checked: %s %s', async (word, text) => {
  expect(await problem(openIndex(await sealed(text), room.identity))).toBe(word);
});

test('a card survives sealing', async () => {
  const card = { recipient, title: 'Photos & more' };
  expect(await openCard(await sealCard(card, recipient), room.identity)).toEqual(card);
  expect(await problem(sealCard({ recipient, title: 'a\nb' }, recipient))).toBe('long');
  expect(await problem(sealCard({ recipient, title: 'x'.repeat(201) }, recipient))).toBe('long');
  expect(
    await problem(openCard(await sealed('{"version":1,"recipient":"age1x"}'), room.identity)),
  ).toBe('damaged');
});

test('lengths are the same as in the program', () => {
  const some = [0, 1, 65_536, 65_537, 100_000, 1_000_000, 300_070_003, 1_074_771_380, 2 ** 40 + 1];
  expect(some.map(padded)).toEqual([
    65_536, 65_536, 65_536, 67_584, 100_352, 1_015_808, 301_989_888, 1_107_296_256,
    1_116_691_496_960,
  ]);
  expect([1, 65_537, 5_000_000].map(paddedIndex)).toEqual([65_536, 262_144, undefined]);
});
