import { begin, bytes, type Transfer } from './api.ts';
import { find, make, show } from './dom.ts';
import { hash } from './encoding.ts';
import { jobSize, newJob, pack } from './job.ts';
import { type Entry, type Index, openIndex, total } from './list.ts';
import { busy, Meter } from './meter.ts';
import { Refusal, wordFor } from './problem.ts';
import { wayFor } from './save.ts';
import { countText, say, sizeText, visible } from './texts.ts';
import { takeTicket } from './ticket.ts';
import { SaveError, save } from './ways.ts';
import type { Packed } from './zip.ts';

/** Twice the longest list there is. */
const largestSealed = 8 * 1024 * 1024;

export type Received = { readonly transfer: Transfer; readonly index: Index };

/** Reads the list of files of a transfer. That does not count as a download. */
export async function open(transfer: Transfer, proof: string, identity: string): Promise<Received> {
  if (transfer.indexSize > largestSealed) {
    throw new Refusal('strange', 200);
  }
  const sealed = await bytes({ path: `transfers/${transfer.id}/index`, proof });
  return { transfer, index: await openIndex(sealed, identity) };
}

/** Shows the files of a transfer, with a button for each and one for all. */
export function draw(
  { transfer, index }: Received,
  proof: () => string,
  problem: HTMLElement,
  counted: (transfer: Transfer) => void = () => undefined,
): HTMLElement {
  const files = pack(index.files);
  const source = {
    id: transfer.id,
    size: transfer.size - transfer.indexSize,
    identity: index.identity,
  };
  const buttons: HTMLButtonElement[] = [];
  const going = make('div', { className: 'progress', hidden: true });

  const start = async (chosen: readonly Packed[], archive: string): Promise<void> => {
    const way = await wayFor(jobSize(chosen));
    if (way === undefined) {
      throw new SaveError('large');
    }
    const ticket = takeTicket(transfer.id);
    const job = newJob({ ...source, ticket }, index.files, chosen, archive);
    const stop = new AbortController();
    const meter = new Meter('Opening');
    const cancel = make('button', { type: 'button', className: 'button plain' }, 'Cancel');
    cancel.addEventListener('click', () => stop.abort());
    going.replaceChildren(meter.element, cancel);
    show(going, true);
    counted(await begin(transfer.id, proof(), hash(ticket)));
    const progress = (done: number, waits: boolean) => meter.set(done, job.size, waits);
    await busy(save(job, way, { progress, signal: stop.signal }));
    meter.set(job.size, job.size, false);
    // Only a stream is over when the page is done. The rest the browser copies by itself, and it may ask first.
    const over = way === 'stream' ? 'Saved' : 'Check your downloads for';
    going.replaceChildren(make('p', { role: 'status' }, `${over} ${visible(job.name)}`));
  };

  const saves = (label: string, name: string, chosen: readonly Packed[], archive: string) => {
    const button = make('button', { type: 'button', ariaLabel: name }, label);
    button.addEventListener('click', () => {
      problem.textContent = '';
      for (const one of buttons) {
        one.disabled = true;
      }
      start(chosen, archive)
        .catch((error: unknown) => {
          show(going, false);
          const word = error instanceof SaveError ? error.message : wordFor(error);
          problem.textContent = word === 'stopped' ? '' : say(word);
          show(find('#command', HTMLElement), word === 'large');
        })
        .finally(() => {
          for (const one of buttons) {
            one.disabled = false;
          }
        });
    });
    buttons.push(button);
    return button;
  };

  const archive = `sendroom-${index.created.slice(0, 10)}.zip`;
  const row = (file: Packed & Entry) => {
    const button = saves('Save', `Save ${visible(file.path)}`, [file], archive);
    button.className = files.length === 1 ? 'button' : 'quiet';
    return make(
      'li',
      {},
      make('bdi', {}, visible(file.path)),
      make('span', { className: 'figure' }, sizeText(file.size)),
      button,
    );
  };
  const sum = `${countText(files.length, 'file', 'files')}, ${sizeText(total(index.files))}`;
  const head = make('div', { className: 'row spread' }, make('p', { className: 'figure' }, sum));
  const list = make('ul', { className: 'files' }, ...files.map(row));
  if (files.length > 1) {
    const all = saves('Save all', 'Save all files as an archive', files, archive);
    all.className = 'button';
    head.append(all);
  }
  return make('div', { className: 'progress' }, head, going, list);
}
