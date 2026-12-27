import { wordFor } from './problem.ts';
import { say } from './texts.ts';

export function find<T extends Element>(selector: string, type: new () => T): T {
  const element = document.querySelector(selector);
  if (!(element instanceof type)) {
    throw new Error(`the page has no ${selector}`);
  }
  return element;
}

type Tags = HTMLElementTagNameMap;

/** Makes an element with properties and with what goes into it. */
export function make<Tag extends keyof Tags>(
  tag: Tag,
  properties: Partial<Tags[Tag]> = {},
  ...inside: readonly (Node | string)[]
): Tags[Tag] {
  const element = Object.assign(document.createElement(tag), properties);
  element.append(...inside);
  return element;
}

export function show(element: HTMLElement, shown: boolean): void {
  element.hidden = !shown;
}

/** Runs what a control starts. The control waits, and what goes wrong is said in one place. */
export function run(
  control: HTMLButtonElement,
  problem: HTMLElement,
  work: () => Promise<void>,
): void {
  control.disabled = true;
  problem.textContent = '';
  work()
    .catch((error: unknown) => {
      problem.textContent = say(wordFor(error));
    })
    .finally(() => {
      control.disabled = false;
    });
}

async function copy(text: string, control: HTMLButtonElement): Promise<void> {
  const before = control.textContent;
  await navigator.clipboard.writeText(text);
  control.textContent = 'Copied';
  setTimeout(() => {
    control.textContent = before;
  }, 2000);
}

/** A link with a control that copies it, and on a phone one that hands it on. */
export function linkField(label: string, address: string): HTMLElement {
  const input = make('input', { readOnly: true, value: address, ariaLabel: label });
  input.addEventListener('focus', () => input.select());
  const copying = make('button', { type: 'button', className: 'button' }, 'Copy');
  copying.addEventListener('click', () => {
    copy(address, copying).catch(() => input.select());
  });
  const field = make('div', {}, input, copying);
  field.dataset['link'] = '';
  if ('share' in navigator && matchMedia('(pointer: coarse)').matches) {
    const sharing = make('button', { type: 'button', className: 'button plain' }, 'Share');
    sharing.addEventListener('click', () => {
      navigator.share({ url: address }).catch(() => undefined);
    });
    field.append(sharing);
  }
  return field;
}
