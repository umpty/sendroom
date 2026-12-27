import { afterEach, expect, test, vi } from 'vitest';
import { proofOf, takeTicket, ticketFor } from '../../src/ticket.ts';

afterEach(() => vi.restoreAllMocks());

test('a tab has one ticket for each transfer', () => {
  expect(ticketFor('a')).toBeUndefined();
  const ticket = takeTicket('a');
  expect(takeTicket('a')).toBe(ticket);
  expect(ticketFor('a')).toBe(ticket);
  expect(takeTicket('b')).not.toBe(ticket);
  const room = { link: 'l', access: 'p', identity: 'x' };
  expect(proofOf(room, ticket)).toBe(`l.p.${ticket}`);
  expect(proofOf(room)).toBe('l.p');
});

test('a browser without a storage gives one all the same', () => {
  const refuse = () => {
    throw new DOMException('no', 'SecurityError');
  };
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(refuse);
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(refuse);
  expect(takeTicket('c')).toMatch(/^[a-z2-7]{52}$/);
});
