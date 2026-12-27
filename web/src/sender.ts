import { find, make, show } from './dom.ts';
import { busy, Meter } from './meter.ts';
import { add, fromDrop, fromInput } from './pick.ts';
import { countText, say, sizeText, visible } from './texts.ts';
import { beside } from './trusted.ts';
import type { Item, Order, Sent, Target } from './upload.ts';
import type { UploadReport } from './upload.worker.ts';

/** An upload that was not completed, with the word for the reason. */
class UploadError extends Error {
  override name = 'UploadError';
}

type Upload = { readonly sent: Promise<Sent>; readonly stop: () => void };

function start(order: Order, meter: Meter): Upload {
  const worker = new Worker(beside('./upload.js'), { type: 'module' });
  const sent = new Promise<Sent>((done, fail) => {
    worker.addEventListener('message', ({ data }: MessageEvent<UploadReport>) => {
      if (data.kind === 'progress') {
        meter.set(data.done, data.all, data.waits);
      } else if (data.kind === 'sent') {
        done(data);
      } else {
        fail(new UploadError(data.problem));
      }
    });
    worker.addEventListener('error', () => fail(new UploadError('unknown')));
    worker.postMessage(order);
  }).finally(() => worker.terminate());
  return { sent, stop: () => worker.postMessage('stop') };
}

/** The envelope: files go in, it closes, and it goes on its way. */
export class Sender {
  readonly #envelope = find('.envelope', HTMLElement);
  readonly #empty = find('#empty', HTMLElement);
  readonly #filled = find('#filled', HTMLElement);
  readonly #going = find('#going', HTMLElement);
  readonly #over = find('#over', HTMLElement);
  readonly #list = find('#files', HTMLUListElement);
  readonly #sum = find('#sum', HTMLElement);
  readonly #problem = find('#problem', HTMLElement);
  readonly #send = find('#send', HTMLButtonElement);
  readonly #target: () => Promise<Target>;
  readonly #arrived: (sent: Sent, over: HTMLElement) => void;
  #items: readonly Item[] = [];

  constructor(target: () => Promise<Target>, arrived: (sent: Sent, over: HTMLElement) => void) {
    this.#target = target;
    this.#arrived = arrived;
    this.#connect();
    this.#draw();
  }

  #connect(): void {
    for (const input of document.querySelectorAll<HTMLInputElement>('input[type="file"]')) {
      input.addEventListener('change', () => {
        this.#take(fromInput(input.files ?? []));
        input.value = '';
      });
    }
    for (const button of document.querySelectorAll<HTMLButtonElement>('button[data-for]')) {
      const input = find(`#${button.dataset['for']}`, HTMLInputElement);
      // Phones have no directories to choose from.
      show(button, !input.hasAttribute('webkitdirectory') || matchMedia('(pointer: fine)').matches);
      button.addEventListener('click', () => input.click());
    }
    addEventListener('dragover', (event) => {
      event.preventDefault();
      this.#envelope.toggleAttribute('data-over', this.#accepts);
    });
    addEventListener('dragleave', () => this.#envelope.removeAttribute('data-over'));
    addEventListener('drop', (event) => {
      event.preventDefault();
      this.#envelope.removeAttribute('data-over');
      if (event.dataTransfer !== null && this.#accepts) {
        fromDrop(event.dataTransfer).then(
          (items) => this.#take(items),
          () => {
            this.#problem.textContent = 'These files cannot be read';
          },
        );
      }
    });
    find('#form', HTMLFormElement).addEventListener('submit', (event) => {
      event.preventDefault();
      this.#go().catch(() => undefined);
    });
    find('#more', HTMLButtonElement).addEventListener('click', () => {
      this.#items = [];
      show(this.#over, false);
      this.#draw();
    });
  }

  get #accepts(): boolean {
    return this.#going.hidden === true && this.#over.hidden === true;
  }

  #take(items: readonly Item[]): void {
    this.#items = add(this.#items, items);
    this.#problem.textContent = '';
    this.#draw();
  }

  #draw(): void {
    const { length } = this.#items;
    const size = this.#items.reduce((sum, { file }) => sum + file.size, 0);
    show(this.#empty, length === 0);
    show(this.#filled, length > 0);
    this.#envelope.removeAttribute('data-closed');
    this.#sum.textContent = `${countText(length, 'file', 'files')}, ${sizeText(size)}`;
    this.#list.replaceChildren(
      ...this.#items.map((item) => {
        const remove = make('button', { type: 'button', className: 'quiet' }, 'Remove');
        remove.ariaLabel = `Remove ${visible(item.path)}`;
        remove.addEventListener('click', () => {
          this.#items = this.#items.filter((other) => other !== item);
          this.#draw();
          (this.#list.querySelector('button') ?? find('#choose', HTMLButtonElement)).focus();
        });
        return make(
          'li',
          {},
          make('bdi', {}, visible(item.path)),
          make('span', { className: 'figure' }, sizeText(item.file.size)),
          remove,
        );
      }),
    );
  }

  async #go(): Promise<void> {
    this.#problem.textContent = '';
    this.#send.disabled = true;
    const meter = new Meter('Sealing');
    const cancel = make('button', { type: 'button', className: 'button plain' }, 'Cancel');
    try {
      const upload = start({ items: this.#items, target: await this.#target() }, meter);
      cancel.addEventListener('click', upload.stop);
      show(this.#filled, false);
      this.#going.replaceChildren(meter.element, cancel);
      show(this.#going, true);
      this.#envelope.toggleAttribute('data-closed', true);
      const sent = await busy(upload.sent);
      this.#arrived(sent, find('#result', HTMLElement));
      show(this.#over, true);
      find('#done', HTMLElement).focus();
    } catch (error) {
      const word = error instanceof UploadError ? error.message : 'unknown';
      this.#envelope.removeAttribute('data-closed');
      show(this.#filled, true);
      this.#problem.textContent = word === 'stopped' ? '' : say(word);
    } finally {
      show(this.#going, false);
      this.#send.disabled = false;
    }
  }
}
