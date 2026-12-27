import { signIn } from '../api.ts';
import { find } from '../dom.ts';
import { wordFor } from '../problem.ts';
import { say } from '../texts.ts';

const form = find('form', HTMLFormElement);
const key = find('#key', HTMLInputElement);
const problem = find('#problem', HTMLElement);
const button = find('button', HTMLButtonElement);

form.addEventListener('submit', (event) => {
  event.preventDefault();
  button.disabled = true;
  signIn(key.value.trim()).then(
    () => location.reload(),
    (error: unknown) => {
      const word = wordFor(error);
      problem.textContent = say(word === 'denied' ? 'key' : word);
      key.ariaInvalid = 'true';
      key.focus();
      button.disabled = false;
    },
  );
});
