const firstBody = 1024 * 1024;
const smallestBody = 512 * 1024;
const shortTime = 2000;
const longTime = 5000;

/**
 * Decides how much goes to the server in one request. A proxy in between can limit the size of a request, and how long
 * it takes, so a slow connection sends less at a time.
 */
export class Pace {
  #most: number;
  body = firstBody;

  constructor(most: number) {
    this.#most = most;
  }

  /** So many bytes arrived in one request. */
  sent(size: number, took: number): void {
    if (took > longTime) {
      this.slower();
    } else if (took < shortTime && size === this.body) {
      this.body = Math.min(2 * this.body, this.#most);
    }
  }

  slower(): void {
    this.body = Math.max(this.body / 2, smallestBody);
  }

  /** Something in between takes no request of this size. Tells whether to try a smaller one. */
  tooLarge(): boolean {
    if (this.body <= smallestBody) {
      return false;
    }
    this.slower();
    this.#most = this.body;
    return true;
  }
}
