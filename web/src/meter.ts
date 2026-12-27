import { make } from './dom.ts';
import { sizeText, timeText } from './texts.ts';

/** Shows how far something is, how fast it goes and how long it still takes. */
export class Meter {
  readonly element: HTMLElement;
  readonly #filled = make('div');
  readonly #bar = make('div', { role: 'progressbar' }, this.#filled);
  readonly #text = make('p', { className: 'figure' });
  readonly #name: string;
  #first: { readonly at: number; readonly done: number } | undefined;

  constructor(name: string) {
    this.#name = name;
    this.#bar.ariaLabel = name;
    this.#bar.ariaValueMin = '0';
    this.#bar.ariaValueMax = '100';
    this.element = make('div', { className: 'progress' }, this.#text, this.#bar);
    this.set(0, 0, false);
  }

  set(done: number, all: number, waits: boolean, now = performance.now()): void {
    const part = all > 0 ? Math.min(done / all, 1) : 0;
    if (all > 0) {
      this.#first ??= { at: now, done };
    }
    this.#filled.style.transform = `scaleX(${part})`;
    this.#bar.ariaValueNow = String(Math.floor(part * 100));
    if (waits) {
      // What comes after a break says nothing about the speed before it.
      this.#first = undefined;
      this.#text.textContent = 'Waiting for the connection';
      return;
    }
    const { at = now, done: before = done } = this.#first ?? {};
    const seconds = (now - at) / 1000;
    const speed = seconds > 1 ? (done - before) / seconds : 0;
    const more =
      speed > 0 ? [`${sizeText(speed)}/s`, `${timeText((all - done) / speed)} left`] : [];
    const text = all > 0 ? `${Math.floor(part * 100)}% of ${sizeText(all)}` : this.#name;
    this.#text.textContent = [text, ...more].join(', ');
  }
}

/** Keeps the screen on while something is under way, and asks before the page is left. */
export async function busy<T>(work: Promise<T>): Promise<T> {
  const leave = (event: Event) => event.preventDefault();
  let lock: WakeLockSentinel | undefined;
  let over = false;
  const drop = () => lock?.release().catch(() => undefined);
  const hold = () => {
    if (document.visibilityState === 'visible' && 'wakeLock' in navigator) {
      navigator.wakeLock.request('screen').then(
        (held) => {
          lock = held;
          if (over) {
            drop();
          }
        },
        () => undefined,
      );
    }
  };
  hold();
  document.addEventListener('visibilitychange', hold);
  addEventListener('beforeunload', leave);
  try {
    return await work;
  } finally {
    document.removeEventListener('visibilitychange', hold);
    removeEventListener('beforeunload', leave);
    over = true;
    drop();
  }
}
