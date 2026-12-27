import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import * as api from '../../src/api.ts';
import { Interruption, Refusal } from '../../src/problem.ts';
import { FakeServer } from './fake.ts';

let server = new FakeServer();
let stop = () => {};

beforeEach(() => {
  server = new FakeServer();
  stop = server.start();
});

afterEach(() => {
  stop();
  vi.useRealTimers();
});

const answers = (...texts: readonly string[]) => {
  const left = [...texts];
  server.answer = () => new Response(left.shift() ?? '{}');
};

test('reads what the server says', async () => {
  answers('{"name":"me","longest":60,"room":5}');
  expect(await api.account()).toEqual({ name: 'me', longest: 60, room: 5 });
  answers('{"name":"me","longest":60,"room":5}');
  expect((await api.signIn('k')).name).toBe('me');
  expect(server.asked).toEqual(['GET /api/v1/session', 'POST /api/v1/session']);
  answers('{"card":"AQI=","expires":"2026-01-01T00:00:00Z","bytes":1,"transfers":2}');
  expect(await api.invitation('r', 'p')).toMatchObject({ card: new Uint8Array([1, 2]), bytes: 1 });
  answers(
    '{"id":"r","created":"2026-01-01T00:00:00Z","expires":"2026-01-01T00:00:00Z","keep":1,"bytes":1,"transfers":2}',
  );
  expect((await api.createRequest('r', {})).id).toBe('r');
  answers('', '');
  await api.signOut();
  await api.remove('transfers/x', 'p');
});

test('puts pages together', async () => {
  const one = (id: string) => server.state().replace('"x"', `"${id}"`);
  answers(`{"transfers":[${one('a')}],"next":"a"}`, `{"transfers":[${one('b')}]}`);
  expect((await api.transfers()).map(({ id }) => id)).toEqual(['a', 'b']);
  expect(server.asked[1]).toBe('GET /api/v1/transfers?after=a');
  answers('{"requests":[]}');
  expect(await api.requests()).toEqual([]);
  answers('{"transfers":[]}');
  expect(await api.inbox('r', 'p')).toEqual([]);
});

test.each([
  '',
  '[]',
  '{}',
  '{"transfers":1}',
  '{"transfers":[1]}',
  '{"transfers":[{"id":1}]}',
  '{"transfers":[{"id":"a"}]}',
])('refuses the strange answer %s', async (text) => {
  answers(text);
  await expect(api.transfers()).rejects.toThrow(Refusal);
});

test('knows a refusal from something in the way', () => {
  expect(api.refusal(410, '{"type":"urn:sendroom:used-up"}', null)).toMatchObject({
    kind: 'used-up',
    status: 410,
  });
  expect(api.refusal(429, '{"type":"urn:sendroom:busy"}', '10')).toMatchObject({
    kind: 'busy',
    after: 10_000,
  });
  expect(api.refusal(403, '<html>', null)).toMatchObject({ kind: 'strange' });
  expect(api.refusal(502, '<html>', null)).toBeInstanceOf(Interruption);
});

test('tries again until the patience ends', async () => {
  let count = 0;
  const waits = vi.fn();
  const often = async () => {
    count += 1;
    if (count < 3) {
      throw new Interruption('x');
    }
    return count;
  };
  expect(await api.insist(often, { waits })).toBe(3);
  expect(waits).toHaveBeenCalledTimes(2);

  const never = async () => {
    throw new Interruption('gone');
  };
  await expect(api.insist(never, { patience: 0 })).rejects.toThrow('gone');

  // The page slept for a day in the middle of the first try.
  const clock = vi.spyOn(Date, 'now').mockReturnValueOnce(Date.now() - 86_400_000);
  count = 1;
  expect(await api.insist(often)).toBe(3);
  clock.mockRestore();
  await expect(
    api.insist(async () => {
      throw new Refusal('gone', 404);
    }),
  ).rejects.toThrow('404 gone');
});

test('goes on when the network is back, and stops when it is told', async () => {
  const waits = () => setTimeout(() => dispatchEvent(new Event('online')), 10);
  let count = 0;
  const slowly = async () => {
    count += 1;
    if (count === 1) {
      throw new Refusal('busy', 429, 30_000);
    }
  };
  const before = performance.now();
  await api.insist(slowly, { waits });
  expect(performance.now() - before).toBeLessThan(5000);

  const control = new AbortController();
  const never = async () => {
    throw new Interruption('x');
  };
  await expect(
    api.insist(never, { signal: control.signal, waits: () => control.abort() }),
  ).rejects.toThrow('abort');
});
