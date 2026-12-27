import { invitation } from '../api.ts';
import { find, show } from '../dom.ts';
import { enter } from '../encoding.ts';
import { read } from '../link.ts';
import { openCard } from '../list.ts';
import { wordFor } from '../problem.ts';
import { Sender } from '../sender.ts';
import { dateText, say, sizeText, visible } from '../texts.ts';

const state = find('#state', HTMLElement);
const refused = find('#refused', HTMLElement);
const envelope = find('.envelope', HTMLElement);
const title = find('#title', HTMLElement);
const until = find('#until', HTMLElement);

async function load(): Promise<void> {
  const link = read(new URL(location.href));
  if (typeof link === 'string') {
    refused.textContent = say(link);
    return;
  }
  const { access, identity } = await enter(link.secret);
  const asked = await invitation(link.id, access);
  const card = await openCard(asked.card, identity);
  if (card.title !== '') {
    title.textContent = visible(card.title);
    document.title = `${visible(card.title)} - sendroom`;
  }
  until.textContent = `Open until ${dateText(asked.expires)}, room for ${sizeText(asked.bytes)}`;
  show(envelope, true);
  new Sender(
    async () => ({ kind: 'request', id: link.id, proof: access, recipient: card.recipient }),
    (_, result) => result.replaceChildren(),
  );
}

load()
  .catch((error: unknown) => {
    refused.textContent = say(wordFor(error));
  })
  .finally(() => show(state, false));
addEventListener('hashchange', () => location.reload());
