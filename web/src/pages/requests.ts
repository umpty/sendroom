import { account, createRequest, type Request, remove, requests, transfers } from '../api.ts';
import { find, linkField, make, run, show } from '../dom.ts';
import { enter, hash, newId, newSecret } from '../encoding.ts';
import { write } from '../link.ts';
import { recipientOf, sealCard } from '../list.ts';
import { wordFor } from '../problem.ts';
import { countText, dateText, say, sizeText } from '../texts.ts';
import { connect } from './account.ts';
import { confirming } from './confirm.ts';

const form = find('form', HTMLFormElement);
const title = find('#title', HTMLInputElement);
const keep = find('#keep', HTMLSelectElement);
const size = find('#size', HTMLSelectElement);
const count = find('#count', HTMLSelectElement);
const button = find('#make', HTMLButtonElement);
const problem = find('#problem', HTMLElement);
const made = find('#made', HTMLElement);
const list = find('#items', HTMLUListElement);
const state = find('#state', HTMLElement);

connect();

account().then(
  ({ longest }) => {
    for (const option of [...keep.options]) {
      if (Number(option.value) > longest) {
        option.remove();
      }
    }
  },
  () => undefined,
);

async function create(): Promise<void> {
  const id = newId();
  const [outside, inside] = [newSecret(), newSecret()];
  const [give, own] = await Promise.all([enter(outside), enter(inside)]);
  const card = { recipient: await recipientOf(own.identity), title: title.value.trim() };
  const sealed = await sealCard(card, await recipientOf(give.identity));
  await createRequest(id, {
    send_hash: hash(give.access),
    inbox_hash: hash(own.access),
    card: btoa(String.fromCharCode(...sealed)),
    keep: Number(keep.value),
    bytes: Number(size.value),
    transfers: Number(count.value),
  });
  const address = (kind: 'r' | 'i', secret: Uint8Array) =>
    write(location.origin, { kind, id, secret, password: false });
  made.replaceChildren(
    make('h2', {}, 'Link to give away'),
    linkField('Link to give away', address('r', outside)),
    make('h2', {}, 'Your inbox. Keep this link'),
    linkField('Your inbox', address('i', inside)),
  );
  show(made, true);
  title.value = '';
  await load();
}

function draw(all: readonly Request[], arrived: ReadonlyMap<string, number>): void {
  list.replaceChildren(
    ...all.map((one) => {
      const entry = make('li');
      const inside = arrived.get(one.id) ?? 0;
      const closed = one.expires.getTime() <= Date.now();
      const until = `${closed ? 'Closed' : 'Open until'} ${dateText(one.expires)}`;
      const remover = confirming(
        'Delete',
        `Delete the request of ${dateText(one.created)}`,
        (control) => {
          run(control, problem, async () => {
            await remove(`requests/${one.id}`);
            entry.remove();
            show(state, list.children.length === 0);
          });
        },
      );
      entry.append(
        make(
          'div',
          {},
          make('p', {}, `${dateText(one.created)}, ${countText(inside, 'upload', 'uploads')}`),
          make('p', { className: 'muted figure' }, `${until}, ${sizeText(one.bytes)} at most`),
        ),
        remover,
      );
      return entry;
    }),
  );
  state.textContent = 'No requests';
  show(state, all.length === 0);
}

async function load(): Promise<void> {
  const [all, inside] = await Promise.all([requests(), transfers()]);
  const arrived = new Map<string, number>();
  for (const { request } of inside) {
    arrived.set(request, (arrived.get(request) ?? 0) + 1);
  }
  draw(all.reverse(), arrived);
}

form.addEventListener('submit', (event) => {
  event.preventDefault();
  run(button, problem, create);
});

load().catch((error: unknown) => {
  show(state, false);
  problem.textContent = say(wordFor(error));
});
