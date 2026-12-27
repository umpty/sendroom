import { expect, test } from 'vitest';
import rooms from '../../../internal/format/testdata/rooms.json';
import { encode, enter, hash, isId, newId, newSecret, readSecret } from '../../src/encoding.ts';

// Another keyboard can send the same letters in another form. The measuring of the coverage makes this slow.
test('a room is the same as in the program', { timeout: 600_000 }, async () => {
  for (const { link, typed, known, proof, opens } of rooms) {
    const secret = readSecret(link) ?? new Uint8Array();
    expect(await enter(secret, typed.normalize('NFD'))).toEqual({
      link: known,
      access: proof,
      identity: opens,
    });
  }
});

test('every text has one meaning', () => {
  const secret = newSecret();
  const text = encode(secret);
  expect(readSecret(text)).toEqual(secret);
  expect(readSecret(text.toUpperCase())).toEqual(secret);
  for (const wrong of [
    '',
    text.slice(1),
    `${text}a`,
    `${text.slice(0, 51)}b`,
    `${text.slice(0, 51)}1`,
  ]) {
    expect(readSecret(wrong)).toBeUndefined();
  }
  expect(isId(newId())).toBe(true);
  expect(isId(text)).toBe(false);
});

test('a hash is a SHA-256 in letters', () => {
  expect(hash('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
});
