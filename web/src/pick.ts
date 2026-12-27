import type { Item } from './upload.ts';

export function fromInput(files: Iterable<File>): Item[] {
  return [...files].map((file) => ({ path: file.webkitRelativePath || file.name, file }));
}

function fileOf(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((done, fail) => entry.file(done, fail));
}

async function entriesOf(directory: FileSystemDirectoryEntry): Promise<FileSystemEntry[]> {
  const reader = directory.createReader();
  const all: FileSystemEntry[] = [];
  while (true) {
    // A browser gives a hundred at a time.
    const some = await new Promise<FileSystemEntry[]>((done, fail) =>
      reader.readEntries(done, fail),
    );
    if (some.length === 0) {
      return all;
    }
    all.push(...some);
  }
}

function isFile(entry: FileSystemEntry): entry is FileSystemFileEntry {
  return entry.isFile;
}

function isDirectory(entry: FileSystemEntry): entry is FileSystemDirectoryEntry {
  return entry.isDirectory;
}

async function walk(entry: FileSystemEntry, above: string): Promise<Item[]> {
  const path = above + entry.name;
  if (isFile(entry)) {
    return [{ path, file: await fileOf(entry) }];
  }
  const found: Item[] = [];
  if (isDirectory(entry)) {
    for (const inside of await entriesOf(entry)) {
      found.push(...(await walk(inside, `${path}/`)));
    }
  }
  return found;
}

/** Reads what somebody dropped, with everything in the directories. */
export async function fromDrop(dropped: DataTransfer): Promise<Item[]> {
  // The list is empty as soon as this function waits for something.
  const entries = [...dropped.items].flatMap((item) => item.webkitGetAsEntry() ?? []);
  if (entries.length === 0) {
    return fromInput(dropped.files);
  }
  const found: Item[] = [];
  for (const entry of entries) {
    found.push(...(await walk(entry, '')));
  }
  return found;
}

/** Adds files. A name that is there already gets a number, as in a file manager. */
export function add(before: readonly Item[], more: readonly Item[]): Item[] {
  const all = [...before];
  const names = new Set(before.map(({ path }) => path));
  for (const { path, file } of more) {
    const same = before.find((one) => one.path === path);
    if (same?.file.size === file.size && same.file.lastModified === file.lastModified) {
      continue;
    }
    let name = path;
    for (let number = 2; names.has(name); number += 1) {
      name = path.replace(/(\.[^./]*)?$/, (ending) => ` ${number}${ending}`);
    }
    names.add(name);
    all.push({ path: name, file });
  }
  return all;
}
