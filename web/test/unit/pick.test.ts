import { expect, test } from 'vitest';
import { add, fromDrop, fromInput } from '../../src/pick.ts';

const file = (name: string, text = '') => new File([text], name, { lastModified: 1 });

/** What a browser gives for a drop. Nobody can make a real one. */
function transfer(items: readonly object[], files: readonly File[]): DataTransfer {
  return Object.create(DataTransfer.prototype, {
    items: { value: items },
    files: { value: files },
  });
}

test('takes files with the directories they were in', () => {
  const inside = file('b');
  Object.defineProperty(inside, 'webkitRelativePath', { value: 'a/b' });
  expect(fromInput([inside, file('c')]).map(({ path }) => path)).toEqual(['a/b', 'c']);
});

test('gives the second file of a name a number', () => {
  const first = add([], [{ path: 'a.txt', file: file('a.txt') }]);
  const more = ['1', '22', ''].map((text) => ({ path: 'a.txt', file: file('a.txt', text) }));
  expect(add(first, [...more, { path: 'b', file: file('b') }]).map(({ path }) => path)).toEqual([
    'a.txt',
    'a 2.txt',
    'a 3.txt',
    'b',
  ]);
});

test('reads what was dropped, with everything in the directories', async () => {
  const leaf = (name: string) => ({
    isFile: true,
    isDirectory: false,
    name,
    file: (done: (one: File) => void) => done(file(name)),
  });
  const directory = (name: string, ...batches: object[][]) => ({
    isFile: false,
    isDirectory: true,
    name,
    createReader: () => {
      const left = [...batches];
      return { readEntries: (done: (some: object[]) => void) => done(left.shift() ?? []) };
    },
  });
  const entries = [
    leaf('x'),
    directory('d', [leaf('a')], [directory('e', [leaf('b')])]),
    { isFile: false, isDirectory: false, name: 'odd' },
    null,
  ];
  const dropped = transfer(
    entries.map((entry) => ({ webkitGetAsEntry: () => entry })),
    [],
  );
  expect((await fromDrop(dropped)).map(({ path }) => path)).toEqual(['x', 'd/a', 'd/e/b']);
  const plain = transfer([], [file('y')]);
  expect((await fromDrop(plain)).map(({ path }) => path)).toEqual(['y']);
});
