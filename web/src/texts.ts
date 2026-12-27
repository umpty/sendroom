/** Every text that depends on what happens. The others are in the pages. */
const problems: Readonly<Record<string, string>> = {
  'sign-in': 'Signed out. Sign in again',
  denied: 'The link is damaged',
  'wrong-password': 'Wrong password',
  key: 'Unknown key',
  insecure: 'This page needs HTTPS',
  gone: 'Nothing is here any more',
  'used-up': 'No downloads left',
  closed: 'The request is closed',
  'not-complete': 'The upload is not complete yet',
  'no-room': 'The server is full',
  'key-full': 'No room left for this',
  'request-full': 'The request takes no more',
  'too-large': 'Too large for the server',
  'too-many-tries': 'Too many tries. Wait some minutes',
  offline: 'No connection',
  disk: 'Not enough room on this device',
  large: 'Too large for this browser',
  damaged: 'The link is damaged',
  newer: 'The link needs a newer version',
  'list-damaged': 'The files are damaged',
  'list-newer': 'The files need a newer version',
  'list-name': 'This name cannot be sent',
  'list-twice': 'This name is there twice',
  'list-many': 'Too many files. The most is 10,000',
  'list-long': 'The names are too long',
  'list-large': 'Too large',
  changed: 'This file changed. Choose it again',
};

const unknown = 'Something failed';

/** The text for a word of `wordFor`. What follows a colon is a name. */
export function say(word: string): string {
  const at = word.indexOf(':');
  const text = problems[at < 0 ? word : word.slice(0, at)] ?? unknown;
  return at < 0 ? text : `${text}: ${visible(word.slice(at + 1))}`;
}

/** Shows letters that cannot be seen, or that turn the others around, by their number. */
export function visible(text: string): string {
  return text.replace(
    /[\p{Cc}\p{Cf}\p{Cs}\p{Co}\p{Zl}\p{Zp}\u115f\u1160\u3164\uffa0\u2800]/gu,
    (letter) => `\\u{${letter.codePointAt(0)?.toString(16)}}`,
  );
}

const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'];

export function sizeText(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 999.95 && unit < units.length - 1) {
    value /= 1000;
    unit += 1;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${units[unit]}`;
}

export function countText(count: number, one: string, many: string): string {
  return count === 1 ? `1 ${one}` : `${count.toLocaleString()} ${many}`;
}

export function dateText(moment: Date): string {
  return moment.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}

export function timeText(seconds: number): string {
  if (seconds < 60) {
    return `${Math.ceil(seconds)} s`;
  }
  const minutes = Math.ceil(seconds / 60);
  return minutes < 60 ? `${minutes} min` : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}
