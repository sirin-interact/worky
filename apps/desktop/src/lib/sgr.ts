// The colours a program gives its output, as far as they mean something. Each
// becomes one of the app's own, which can be read in every theme.

/** r, g, y, s and m are red, green, yellow, blue and purple, and d is grey. */
export type Tint = "r" | "g" | "y" | "s" | "m" | "d";

export interface Span {
  text: string;
  tint?: Tint;
  bold?: boolean;
}

interface Pen {
  tint?: Tint;
  bold?: boolean;
  faint?: boolean;
}

const BASIC: (Tint | undefined)[] = ["d", "r", "g", "y", "s", "m", "s", undefined];

/** Any colour by the one of the app that is nearest to it. */
export function tintOf(r: number, g: number, b: number): Tint | undefined {
  const most = Math.max(r, g, b);
  const spread = most - Math.min(r, g, b);
  if (spread < 40) return most < 190 ? "d" : undefined;
  const hue = 60 * (most === r ? ((g - b) / spread + 6) % 6 : most === g ? (b - r) / spread + 2 : (r - g) / spread + 4);
  return hue < 25 || hue >= 335 ? "r" : hue < 70 ? "y" : hue < 165 ? "g" : hue < 260 ? "s" : "m";
}

function indexed(n: number): Tint | undefined {
  if (n < 16) return n === 8 ? "d" : BASIC[n % 8];
  if (n >= 232) return tintOf(...Array<number>(3).fill(8 + (n - 232) * 10) as [number, number, number]);
  const step = (v: number) => (v ? 55 + v * 40 : 0);
  const at = n - 16;
  return tintOf(step(Math.floor(at / 36)), step(Math.floor(at / 6) % 6), step(at % 6));
}

function apply(pen: Pen, codes: string): Pen {
  let next = { ...pen };
  const list = codes.replaceAll(":", ";").split(";").map(Number);
  for (let i = 0; i < list.length; i++) {
    const code = list[i]!;
    if (code === 0) next = {};
    else if (code === 1) next.bold = true;
    else if (code === 2) next.faint = true;
    else if (code === 22) next.bold = next.faint = undefined;
    else if (code >= 30 && code <= 37) next.tint = BASIC[code - 30];
    else if (code === 90) next.tint = "d";
    else if (code > 90 && code <= 97) next.tint = BASIC[code - 90];
    else if (code === 39) next.tint = undefined;
    else if (code === 38 || code === 48 || code === 58) {
      const wide = list[i + 1] === 2;
      if (code === 38) next.tint = wide ? tintOf(list[i + 2] ?? 0, list[i + 3] ?? 0, list[i + 4] ?? 0) : indexed(list[i + 2] ?? 0);
      i += wide ? 4 : 2;
    }
  }
  return next;
}

/** The lines of an output, each in pieces of one colour. */
export function sgrLines(text: string): Span[][] {
  const lines: Span[][] = [];
  let pen: Pen = {};
  for (const line of text.split("\n")) {
    const spans: Span[] = [];
    // The captured codes are every second piece.
    line.split(/\x1b\[([0-9;:]*)m/).forEach((piece, i) => {
      if (i % 2) { pen = apply(pen, piece); return; }
      if (!piece) return;
      const tint = pen.tint ?? (pen.faint ? "d" : undefined);
      spans.push({ text: piece, ...(tint ? { tint } : {}), ...(pen.bold ? { bold: true } : {}) });
    });
    lines.push(spans);
  }
  return lines;
}

export const plain = (text: string): string => text.replace(/\x1b\[[0-9;:]*m/g, "");
