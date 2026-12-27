import { expect, test } from 'vitest';
import { newId, newSecret } from '../../src/encoding.ts';
import { read, write } from '../../src/link.ts';

const origin = 'https://send.example.org';
const link = { kind: 't', id: newId(), secret: newSecret(), password: true } as const;

test('a link survives a trip through text', () => {
  expect(read(new URL(write(origin, link)))).toEqual(link);
  const inbox = { ...link, kind: 'i', password: false } as const;
  expect(read(new URL(write(origin, inbox)))).toEqual(inbox);
});

test('a link that is damaged or newer is refused', () => {
  const text = write(origin, link);
  const [address = ''] = text.split('#');
  for (const wrong of [
    address,
    `${address}#`,
    text.slice(0, -1),
    text.replace('/t/', '/x/'),
    text.replace('/t/', '/r/'),
    text.replace('/t/', '/t/a'),
  ]) {
    expect(read(new URL(wrong))).toBe('damaged');
  }
  expect(read(new URL(text.replace('#p', '#z')))).toBe('newer');
});
