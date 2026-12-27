import { signOut } from '../api.ts';
import { find } from '../dom.ts';

/** Connects what all pages have for somebody who is signed in. */
export function connect(): void {
  const leave = find('#leave', HTMLButtonElement);
  leave.addEventListener('click', () => {
    leave.disabled = true;
    signOut().then(
      () => location.assign('/'),
      () => {
        leave.disabled = false;
      },
    );
  });
}
