import { make } from '../dom.ts';

const patience = 5000;

/** A button that asks once more, in its own place, before it does something that cannot be undone. */
export function confirming(
  label: string,
  name: string,
  act: (control: HTMLButtonElement) => void,
): HTMLButtonElement {
  const button = make('button', { type: 'button', className: 'quiet', ariaLabel: name }, label);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const calm = () => {
    clearTimeout(timer);
    timer = undefined;
    button.textContent = label;
    button.ariaLabel = name;
  };
  button.addEventListener('click', () => {
    if (timer !== undefined) {
      calm();
      act(button);
      return;
    }
    button.textContent = `${label}?`;
    button.ariaLabel = `${name}?`;
    timer = setTimeout(calm, patience);
  });
  button.addEventListener('blur', calm);
  return button;
}
