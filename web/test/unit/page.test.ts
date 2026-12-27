import { afterEach, expect, test, vi } from 'vitest';
import { find, linkField, make, run, show } from '../../src/dom.ts';
import { busy, Meter } from '../../src/meter.ts';
import { Interruption } from '../../src/problem.ts';
import { policy, trusted } from '../../src/trusted.ts';

afterEach(() => {
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

test('finds what is on the page and says what is missing', () => {
  const button = make('button', { id: 'x' }, 'Go');
  document.body.append(button);
  expect(find('#x', HTMLButtonElement)).toBe(button);
  expect(() => find('#x', HTMLInputElement)).toThrow('#x');
  show(button, false);
  expect(button.hidden).toBe(true);
});

test('a control waits, and says what went wrong', async () => {
  const [button, problem] = [make('button'), make('p', {}, 'old')];
  run(button, problem, async () => {
    throw new Interruption();
  });
  expect(button.disabled).toBe(true);
  expect(problem.textContent).toBe('');
  await vi.waitFor(() => expect(button.disabled).toBe(false));
  expect(problem.textContent).toBe('No connection');
});

test('a link can be copied, or marked when that is not allowed', async () => {
  const field = linkField('Link', 'https://x/');
  document.body.append(field);
  const copied = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue();
  const button = find('button', HTMLButtonElement);
  button.click();
  await vi.waitFor(() => expect(button.textContent).toBe('Copied'));
  expect(copied).toHaveBeenCalledWith('https://x/');
  await vi.waitFor(() => expect(button.textContent).toBe('Copy'), 5000);
  copied.mockRejectedValue(new Error('no'));
  button.click();
  await vi.waitFor(() =>
    expect(getSelection()?.toString() || find('input', HTMLInputElement).selectionEnd).toBeTruthy(),
  );
});

test('a phone can hand a link on', () => {
  vi.spyOn(window, 'matchMedia').mockReturnValue({ ...matchMedia('all'), matches: true });
  const share = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, 'share', { value: share, configurable: true });
  const buttons = linkField('Link', 'https://x/').querySelectorAll('button');
  buttons[1]?.click();
  expect(share).toHaveBeenCalledWith({ url: 'https://x/' });
});

test('a meter tells how far, how fast and how long', () => {
  const meter = new Meter('Sealing');
  const text = () => meter.element.querySelector('p')?.textContent;
  expect(text()).toBe('Sealing');
  meter.set(0, 1000, false, 1000);
  meter.set(500, 1000, false, 3000);
  expect(text()).toBe('50% of 1.0 kB, 250 B/s, 2 s left');
  expect(meter.element.querySelector('[role="progressbar"]')?.ariaValueNow).toBe('50');
  meter.set(500, 1000, true, 4000);
  expect(text()).toBe('Waiting for the connection');
  meter.set(600, 1000, false, 5000);
  expect(text()).toBe('60% of 1.0 kB');
});

test('the page asks before it is left while something is under way', async () => {
  const leaves = () => !dispatchEvent(new Event('beforeunload', { cancelable: true }));
  let end = () => {};
  const work = busy(
    new Promise<void>((done) => {
      end = done;
    }),
  );
  expect(leaves()).toBe(true);
  document.dispatchEvent(new Event('visibilitychange'));
  end();
  await work;
  expect(leaves()).toBe(false);
});

test('a browser with and without trusted types gets the address', () => {
  expect(String(trusted.createScriptURL('./x.js'))).toBe('./x.js');
  expect(policy(undefined).createScriptURL('./x.js')).toBe('./x.js');
});
