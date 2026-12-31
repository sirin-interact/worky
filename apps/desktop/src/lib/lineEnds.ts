// How the lines of a file end. The editor only has "\n". A file whose lines do
// not all end alike keeps the ends of the lines that nobody wrote in.

import { align } from "./patch.ts";

/** What stands after each line but the last: one for all of them, or each its own. */
export type LineEnds = "\n" | "\r\n" | string[];

/** Takes the ends out of a text as it is on the disk. */
export function readEnds(raw: string): { text: string; ends: LineEnds } {
  if (!raw.includes("\r\n")) return { text: raw, ends: "\n" };
  const ends = raw.match(/\r?\n/g)!;
  return { text: raw.replace(/\r\n/g, "\n"), ends: ends.includes("\n") ? ends : "\r\n" };
}

/** The ends for a text that was written from another one. */
export function carryEnds(text: string, old: string, ends: LineEnds): LineEnds {
  if (typeof ends === "string" || text === old) return ends;
  const found: string[] = [];
  // A line that was written over keeps its end, and a new one gets that of the line before.
  let gone: number[] = [];
  let fresh: number[] = [];
  let last = ends[0] ?? "\n";
  const end = () => {
    fresh.forEach((line, i) => { last = found[line] = ends[gone[i] ?? -1] ?? last; });
    gone = [];
    fresh = [];
  };
  for (const { before, after } of align(old, text)) {
    if (after === undefined) gone.push(before! - 1);
    else if (before === undefined) fresh.push(after - 1);
    else {
      end();
      last = found[after - 1] = ends[before - 1] ?? last;
    }
  }
  end();
  // The last line has nothing after it.
  return found.slice(0, -1);
}

/** Puts the ends back, for the disk. */
export function writeEnds(text: string, ends: LineEnds): string {
  if (typeof ends === "string") return ends === "\n" ? text : text.replace(/\n/g, ends);
  let line = 0;
  return text.replace(/\n/g, () => ends[line++] ?? "\n");
}
