import { remove, type Transfer, transfers } from '../api.ts';
import { find, make, run, show } from '../dom.ts';
import { wordFor } from '../problem.ts';
import { countText, dateText, say, sizeText } from '../texts.ts';
import { connect } from './account.ts';
import { confirming } from './confirm.ts';

const list = find('#items', HTMLUListElement);
const state = find('#state', HTMLElement);
const problem = find('#problem', HTMLElement);

connect();

function describe(one: Transfer): string {
  if (one.received < one.size) {
    return `${Math.floor((one.received / one.size) * 100)}% arrived, until ${dateText(one.expires)}`;
  }
  const used =
    one.limit > 0
      ? `${one.used} of ${countText(one.limit, 'download', 'downloads')}`
      : countText(one.used, 'download', 'downloads');
  return `${used}, until ${dateText(one.expires)}`;
}

function draw(all: readonly Transfer[]): void {
  list.replaceChildren(
    ...all.map((one) => {
      const entry = make('li');
      const button = confirming(
        'Delete',
        `Delete what was sent ${dateText(one.created)}`,
        (control) => {
          run(control, problem, async () => {
            await remove(`transfers/${one.id}`);
            entry.remove();
            show(state, list.children.length === 0);
          });
        },
      );
      entry.append(
        make(
          'div',
          {},
          make('p', {}, `${dateText(one.created)}, ${sizeText(one.size)}`),
          make('p', { className: 'muted figure' }, describe(one)),
        ),
        button,
      );
      return entry;
    }),
  );
  state.textContent = 'Nothing sent';
  show(state, all.length === 0);
}

transfers().then(
  (all) => draw(all.filter(({ request }) => request === '').reverse()),
  (error: unknown) => {
    show(state, false);
    problem.textContent = say(wordFor(error));
  },
);
