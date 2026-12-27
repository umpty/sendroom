/** An answer of the server that is a refusal. `kind` is the last part of its type. */
export class Refusal extends Error {
  override name = 'Refusal';
  readonly kind: string;
  readonly status: number;
  /** When to ask again, in milliseconds. */
  readonly after: number;

  constructor(kind: string, status: number, after = 0, options?: ErrorOptions) {
    super(`${status} ${kind}`, options);
    this.kind = kind;
    this.status = status;
    this.after = after;
  }
}

/** The connection broke, or something between here and the server is in the way. It can be over in a moment. */
export class Interruption extends Error {
  override name = 'Interruption';
}

export type ListProblem = 'damaged' | 'newer' | 'name' | 'twice' | 'many' | 'long' | 'large';

export class ListError extends Error {
  override name = 'ListError';
  readonly problem: ListProblem;
  readonly path: string;

  constructor(problem: ListProblem, path = '', options?: ErrorOptions) {
    super(`${problem} ${path}`.trim(), options);
    this.problem = problem;
    this.path = path;
  }
}

/** A file is not what it was when it was picked. */
export class ChangedError extends Error {
  override name = 'ChangedError';
}

/** Says in one word what went wrong. A worker can only pass words on, and the texts are in one place. */
export function wordFor(error: unknown): string {
  if (error instanceof Refusal) {
    return error.kind;
  }
  if (error instanceof ListError) {
    return error.path === '' ? `list-${error.problem}` : `list-${error.problem}:${error.path}`;
  }
  if (error instanceof ChangedError) {
    return `changed:${error.message}`;
  }
  if (error instanceof Interruption) {
    return 'offline';
  }
  return error instanceof DOMException && error.name === 'QuotaExceededError' ? 'disk' : 'unknown';
}
