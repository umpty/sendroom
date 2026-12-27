import { encode, isId, readSecret } from './encoding.ts';

type Kind = 't' | 'r' | 'i';

export type Link = {
  readonly kind: Kind;
  readonly id: string;
  readonly secret: Uint8Array;
  readonly password: boolean;
};

export type LinkProblem = 'damaged' | 'newer';

export function write(origin: string, { kind, id, secret, password }: Link): string {
  return `${origin}/${kind}/${id}#${password ? 'p' : 'k'}${encode(secret)}`;
}

/** Reads the address of the page. What is after `#` never went to the server. */
export function read(address: URL): Link | LinkProblem {
  const [, kind, id = ''] = address.pathname.toLowerCase().split('/');
  const mark = address.hash.slice(1, 2).toLowerCase();
  const secret = readSecret(address.hash.slice(2));
  if ((kind !== 't' && kind !== 'r' && kind !== 'i') || !isId(id) || mark === '') {
    return 'damaged';
  }
  if (mark !== 'k' && mark !== 'p') {
    return 'newer';
  }
  if (secret === undefined || (mark === 'p' && kind !== 't')) {
    return 'damaged';
  }
  return { kind, id, secret, password: mark === 'p' };
}
