// An ask can appear while its user types. What was pressed for the message must
// not become an answer, least of all a yes.

/** How long there has to be no key, in milliseconds, before one counts as an answer. */
export const QUIET = 500;
/** The same for who was typing just before the ask came: a word can take a moment of thought. */
export const QUIET_TYPING = 1200;

/** Stands before one ask, from when it was drawn. */
export class Guard {
  private last: number;
  private open = false;
  private readonly shown: number;
  private readonly quiet: number;

  /** `typed` is when the last key before the ask was pressed. */
  constructor(now: number, typed = -Infinity) {
    this.shown = this.last = now;
    this.quiet = now - typed < 2 * QUIET_TYPING ? QUIET_TYPING : QUIET;
  }

  /** Whether a key may answer. One that may not is a sign that the user still types. */
  key(now: number, repeat = false): boolean {
    if (!this.open && !repeat && now - this.last >= this.quiet) this.open = true;
    this.last = now;
    return this.open && !repeat;
  }

  /**
   * Whether a click may: not one that was on its way to what stood there before.
   * One that a key made has to wait like the key.
   */
  click(now: number, byKey = false): boolean {
    return byKey ? !this.left(now) : now - this.shown >= QUIET;
  }

  /** How long it still has to be quiet. */
  left(now: number): number {
    return this.open ? 0 : Math.max(0, this.last + this.quiet - now);
  }
}
