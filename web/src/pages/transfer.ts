import { type Transfer, transfer } from '../api.ts';
import { find, show } from '../dom.ts';
import { enter } from '../encoding.ts';
import { type Link, read } from '../link.ts';
import { wordFor } from '../problem.ts';
import { draw, open } from '../received.ts';
import { sweep } from '../save.ts';
import { countText, dateText, say } from '../texts.ts';
import { proofOf, ticketFor } from '../ticket.ts';

const envelope = find('.envelope', HTMLElement);
const state = find('#state', HTMLElement);
const form = find('form', HTMLFormElement);
const password = find('#password', HTMLInputElement);
const button = find('#open', HTMLButtonElement);
const problem = find('#problem', HTMLElement);
const content = find('#content', HTMLElement);
const until = find('#until', HTMLElement);

function describe({ expires, limit, used }: Transfer): void {
  const left = limit > 0 ? `, ${countText(limit - used, 'download', 'downloads')} left` : '';
  until.textContent = `Until ${dateText(expires)}${left}`;
}

async function unlock(link: Link, typed: string): Promise<void> {
  const room = await enter(link.secret, typed);
  const proof = () => proofOf(room, ticketFor(link.id));
  const received = await open(await transfer(link.id, proof()), proof(), room.identity);
  describe(received.transfer);
  content.replaceChildren(draw(received, proof, problem, describe));
  envelope.removeAttribute('data-closed');
  show(form, false);
}

function start(): void {
  const link = read(new URL(location.href));
  if (typeof link === 'string') {
    problem.textContent = say(link);
    show(state, false);
    return;
  }
  form.addEventListener('submit', (event) => {
    event.preventDefault();
    button.disabled = true;
    problem.textContent = '';
    unlock(link, password.value)
      .catch((error: unknown) => {
        const word = wordFor(error);
        problem.textContent = say(word);
        password.ariaInvalid = String(word === 'wrong-password');
        password.focus();
      })
      .finally(() => {
        button.disabled = false;
      });
  });
  if (link.password) {
    show(state, false);
    show(form, true);
    password.focus();
    return;
  }
  unlock(link, '')
    .catch((error: unknown) => {
      problem.textContent = say(wordFor(error));
    })
    .finally(() => show(state, false));
}

start();
addEventListener('hashchange', () => location.reload());
sweep().catch(() => undefined);
