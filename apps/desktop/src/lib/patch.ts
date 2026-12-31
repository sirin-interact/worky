// Differences between two versions of a text, as rows to show.

export interface DiffRow {
  /** Line numbers before and after. A line is missing from one of the two when it was added or removed. */
  before?: number;
  after?: number;
  text: string;
}

export interface Hunk {
  /** Where the hunk is, in git's words: usually the function around it. */
  title: string;
  rows: DiffRow[];
  /** The file it is in, when the patch says so: one patch can have several. */
  file?: string;
}

export const signOf = (row: DiffRow): "+" | "−" | "" => (row.before === undefined ? "+" : row.after === undefined ? "−" : "");

/**
 * Reads the patch of one file, as git writes it. Of a file in conflict that is one
 * with a sign for each side of the merge, of which the first is the one shown.
 */
export function readPatch(patch: string): Hunk[] {
  const hunks: Hunk[] = [];
  let rows: DiffRow[] | undefined;
  let before = 0;
  let after = 0;
  // How much of the hunk is still to come. A line that looks like a header
  // inside it, such as a removed "-- comment", is text.
  let left = 0;
  let right = 0;
  let sides = 1;
  let file: string | undefined;
  for (const line of patch.split("\n")) {
    if (left <= 0 && right <= 0) {
      const named = /^(?:---|\+\+\+) (?!\/dev\/null)(?:[ab]\/)?([^\t\r]+)/.exec(line);
      if (named) file = named[1]!;
      const head = /^(@@+) -(\d+)(?:,(\d+))?(?: -\d+(?:,\d+)?)* \+(\d+)(?:,(\d+))? @@+ ?(.*)$/.exec(line);
      if (!head) continue;
      sides = head[1]!.length - 1;
      before = Number(head[2]);
      after = Number(head[4]);
      left = Number(head[3] ?? 1);
      right = Number(head[5] ?? 1);
      rows = [];
      hunks.push({ title: head[6]!.trim(), rows, ...(file ? { file } : {}) });
      continue;
    }
    const text = line.slice(sides).replace(/\r$/, "");
    // Only the other side had it.
    if (line[0] !== "-" && line.slice(0, sides).includes("-")) continue;
    if (line[0] === "+") { rows!.push({ after: after++, text }); right--; }
    else if (line[0] === "-") { rows!.push({ before: before++, text }); left--; }
    else if (line[0] === " " || line === "") { rows!.push({ before: before++, after: after++, text }); left--; right--; }
    // "\ No newline at end of file" is about the line before it, not a line.
  }
  return hunks;
}

/** Where a file differs, for the edge of an editor that shows how it is now. */
export interface EditedLines {
  added: number[];
  /** Lines that something was removed in front of. */
  removed: number[];
}

export function editedLines(hunks: Hunk[]): EditedLines {
  const added: number[] = [];
  const removed: number[] = [];
  for (const { rows } of hunks) {
    let gone = false;
    let last = 0;
    for (const row of rows) {
      if (row.after === undefined) { gone = true; continue; }
      if (row.before === undefined) added.push(row.after);
      else if (gone) removed.push(row.after);
      // What took the place of a removed line says enough by itself.
      gone = false;
      last = row.after;
    }
    if (gone) removed.push(last + 1);
  }
  return { added, removed };
}

/** The most edits looked for. Past them the rest counts as changed. */
const MOST_EDITS = 2000;

/** Every line of two texts, those that are in both only once. */
export function align(from: string, to: string): DiffRow[] {
  const a = from.split("\n");
  const b = to.split("\n");
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }

  const rows: DiffRow[] = [];
  for (let i = 0; i < start; i++) rows.push({ before: i + 1, after: i + 1, text: a[i]! });
  for (const [kind, i, j] of edits(a.slice(start, endA), b.slice(start, endB))) {
    if (kind === "same") rows.push({ before: start + i + 1, after: start + j + 1, text: a[start + i]! });
    else if (kind === "gone") rows.push({ before: start + i + 1, text: a[start + i]! });
    else rows.push({ after: start + j + 1, text: b[start + j]! });
  }
  for (let i = 0; endA + i < a.length; i++) rows.push({ before: endA + i + 1, after: endB + i + 1, text: a[endA + i]! });
  return rows;
}

/** Compares two texts line by line, with a few unchanged lines around each change. */
export function compare(from: string, to: string, context = 3): Hunk[] {
  const rows = align(from, to);
  const hunks: Hunk[] = [];
  let last = -1;
  rows.forEach((row, at) => {
    if (!signOf(row)) return;
    const first = Math.max(last + 1, at - context);
    if (!hunks.length || first > last + 1) hunks.push({ title: "", rows: [] });
    const end = Math.min(rows.length - 1, at + context);
    hunks.at(-1)!.rows.push(...rows.slice(first, end + 1));
    last = Math.max(last, end);
  });
  return hunks;
}

type Edit = ["same" | "gone" | "new", number, number];

/** Myers' shortest edit script. */
function edits(a: string[], b: string[]): Edit[] {
  const most = Math.min(a.length + b.length, MOST_EDITS);
  const trace: Int32Array[] = [];
  const v = new Int32Array(2 * most + 3);
  const mid = most + 1;
  let found = -1;
  for (let d = 0; d <= most && found < 0; d++) {
    trace.push(v.slice());
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[mid + k - 1]! < v[mid + k + 1]!) ? v[mid + k + 1]! : v[mid + k - 1]! + 1;
      while (x < a.length && x - k < b.length && a[x] === b[x - k]) x++;
      v[mid + k] = x;
      if (x >= a.length && x - k >= b.length) { found = d; break; }
    }
  }
  if (found < 0) return [...a.map((_, i): Edit => ["gone", i, 0]), ...b.map((_, j): Edit => ["new", 0, j])];
  const back: Edit[] = [];
  let x = a.length;
  let y = b.length;
  for (let d = found; d > 0; d--) {
    const old = trace[d]!;
    const k = x - y;
    const down = k === -d || (k !== d && old[mid + k - 1]! < old[mid + k + 1]!);
    const fromX = old[mid + (down ? k + 1 : k - 1)]!;
    const fromY = fromX - (down ? k + 1 : k - 1);
    while (x > fromX && y > fromY && a[x - 1] === b[y - 1] && !(x === fromX + (down ? 0 : 1) && y === fromY + (down ? 1 : 0))) back.push(["same", --x, --y]);
    if (down) back.push(["new", x, --y]);
    else back.push(["gone", --x, y]);
  }
  while (x > 0) back.push(["same", --x, --y]);
  return back.reverse();
}
