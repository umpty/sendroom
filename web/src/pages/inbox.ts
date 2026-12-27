import { inbox, remove } from '../api.ts';
import { find, make, run, show } from '../dom.ts';
import { enter } from '../encoding.ts';
import { read } from '../link.ts';
import { wordFor } from '../problem.ts';
import { draw, open } from '../received.ts';
import { sweep } from '../save.ts';
import { countText, dateText, say } from '../texts.ts';
import { confirming } from './confirm.ts';

const state = find('#state', HTMLElement);
const problem = find('#problem', HTMLElement);
const list = find('#items', HTMLElement);

async function load(): Promise<void> {
  const link = read(new URL(location.href));
  if (typeof link === 'string') {
    problem.textContent = say(link);
    return;
  }
  const { access, identity } = await enter(link.secret);
  const all = await inbox(link.id, access);
  const complete = all.filter(({ received, size }) => received === size);
  for (const one of complete.reverse()) {
    const trouble = make('p', { className: 'problem', role: 'alert' });
    const envelope = make('section', { className: 'envelope' });
    const deleter = confirming(
      'Delete',
      `Delete what arrived ${dateText(one.created)}`,
      (control) => {
        run(control, trouble, async () => {
          await remove(`transfers/${one.id}`, access);
          envelope.remove();
        });
      },
    );
    const head = make('h2', {}, dateText(one.created));
    envelope.append(make('div', { className: 'row spread' }, head, deleter), trouble);
    list.append(envelope);
    try {
      envelope.append(draw(await open(one, access, identity), () => access, trouble));
    } catch (error) {
      // Anybody with the link can send rubbish. It does not stand in the way of the rest.
      trouble.textContent = say(wordFor(error));
    }
    envelope.append(make('p', {}, `Until ${dateText(one.expires)}`));
  }
  const arriving = all.length - complete.length;
  const more = arriving > 0 ? `${countText(arriving, 'upload', 'uploads')} on the way` : '';
  state.textContent = more || (complete.length === 0 ? 'Nothing arrived yet' : '');
}

load()
  .catch((error: unknown) => {
    state.textContent = '';
    problem.textContent = say(wordFor(error));
  })
  .finally(() => show(state, state.textContent !== ''));
addEventListener('hashchange', () => location.reload());
sweep().catch(() => undefined);
