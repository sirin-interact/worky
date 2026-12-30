// Which lines of a long list are drawn: those on the screen and a few around
// them. The others are only as much empty space as they are high.

/** Where each line begins, and at last where the list ends. */
export function placesOf(heights: readonly number[]): number[] {
  const places = [0];
  for (const height of heights) places.push(places.at(-1)! + height);
  return places;
}

/** The line at a place in the list. */
export function lineAt(places: readonly number[], at: number): number {
  let low = 0;
  let high = places.length - 2;
  while (low < high) {
    const middle = (low + high + 1) >> 1;
    if (places[middle]! <= at) low = middle;
    else high = middle - 1;
  }
  return Math.max(0, low);
}

export interface Drawn {
  from: number;
  /** Behind the last one. */
  to: number;
}

/** The lines within `around` of what is seen from `top` on. */
export function drawn(places: readonly number[], top: number, height: number, around: number): Drawn {
  if (places.length < 2) return { from: 0, to: 0 };
  return { from: lineAt(places, top - around), to: lineAt(places, top + height + around) + 1 };
}

/** Whether what is seen comes near the end of what is drawn, so that it is time to draw more. */
export function short(places: readonly number[], now: Drawn, top: number, height: number, around: number): boolean {
  const lines = places.length - 1;
  return now.from > 0 && places[now.from]! > top - around / 2 || now.to < lines && places[now.to]! < top + height + around / 2;
}

/** The line that must not move while the list changes, and how far its top is under that of the screen. */
export interface Anchor {
  key: string;
  /** Ids of its steps, to find it again when it has gone into another line. */
  ids: readonly string[];
  offset: number;
}
