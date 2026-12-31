// Which files can be shown as more than their text, and how.

import { t } from "./i18n.ts";

export type ViewerId =
  | "markdown" | "svg" | "html" | "table" | "json" | "notebook"
  | "image" | "pdf" | "video" | "audio" | "font";

export interface Viewer {
  id: ViewerId;
  /** The file is text, so it can be shown as its source and be edited. */
  text: boolean;
  /** Opens as its source, because that is what people open it for. */
  sourceFirst?: boolean;
  /** For the browser, where it draws the file itself. */
  mime?: string;
}

const text = (id: ViewerId, sourceFirst = false): Viewer => ({ id, text: true, sourceFirst });
const media = (id: ViewerId, mime: string): Viewer => ({ id, text: false, mime });

const BY_EXTENSION: Record<string, Viewer> = {
  md: text("markdown"), markdown: text("markdown"), mdx: text("markdown"),
  svg: { ...text("svg"), mime: "image/svg+xml" },
  html: text("html", true), htm: text("html", true),
  csv: text("table"), tsv: text("table"),
  json: text("json", true), jsonc: text("json", true), webmanifest: text("json", true),
  ipynb: text("notebook"),
  png: media("image", "image/png"), jpg: media("image", "image/jpeg"), jpeg: media("image", "image/jpeg"),
  gif: media("image", "image/gif"), webp: media("image", "image/webp"), avif: media("image", "image/avif"),
  bmp: media("image", "image/bmp"), ico: media("image", "image/x-icon"),
  pdf: media("pdf", "application/pdf"),
  mp4: media("video", "video/mp4"), webm: media("video", "video/webm"), mov: media("video", "video/quicktime"),
  mp3: media("audio", "audio/mpeg"), wav: media("audio", "audio/wav"), ogg: media("audio", "audio/ogg"),
  flac: media("audio", "audio/flac"), m4a: media("audio", "audio/mp4"),
  woff2: media("font", "font/woff2"), woff: media("font", "font/woff"), ttf: media("font", "font/ttf"), otf: media("font", "font/otf"),
};

export function viewerOf(path = ""): Viewer | undefined {
  const name = path.slice(Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\")) + 1);
  const dot = name.lastIndexOf(".");
  return dot < 0 ? undefined : BY_EXTENSION[name.slice(dot + 1).toLowerCase()];
}

export type ViewMode = "preview" | "source" | "split";

/** How a file is shown unless the user chose otherwise. */
export function firstMode(viewer: Viewer, markdown: string): ViewMode {
  if (!viewer.text) return "preview";
  if (viewer.id === "markdown") return markdown as ViewMode;
  return viewer.sourceFirst ? "source" : "preview";
}

export const MODE_LABEL: Record<ViewMode, () => string> = {
  preview: () => t("Preview", "미리보기"),
  source: () => t("Source", "소스"),
  split: () => t("Side by side", "나란히 보기"),
};

/** The most rows and columns a table is read to. The source has the rest. */
export const TABLE_ROWS = 20000;
export const TABLE_COLUMNS = 200;

/**
 * Reads comma- or tab-separated text. A field in quotes may hold the separator,
 * a line break, and a quote written twice.
 */
export function readTable(input: string, separator?: string): { rows: string[][]; cut: boolean } {
  const source = input.charCodeAt(0) === 0xfeff ? input.slice(1) : input;
  const sep = separator ?? guessSeparator(source);
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let quoted = false;
  let cut = false;
  const endField = () => {
    if (row.length < TABLE_COLUMNS) row.push(field);
    else cut = true;
    field = "";
  };
  for (let i = 0; i < source.length; i++) {
    const ch = source[i]!;
    if (quoted) {
      if (ch !== '"') field += ch;
      else if (source[i + 1] === '"') { field += '"'; i++; }
      else quoted = false;
    } else if (ch === '"' && field === "") quoted = true;
    else if (ch === sep) endField();
    else if (ch === "\n" || ch === "\r") {
      if (ch === "\r" && source[i + 1] === "\n") i++;
      endField();
      rows.push(row);
      row = [];
      if (rows.length >= TABLE_ROWS && i + 1 < source.length) return { rows, cut: true };
    } else field += ch;
  }
  if (field !== "" || row.length > 0) {
    endField();
    rows.push(row);
  }
  return { rows, cut };
}

/** The separator the first line has most of. Some systems write semicolons. */
function guessSeparator(source: string): string {
  const line = source.slice(0, 4000).split(/\r?\n/, 1)[0] ?? "";
  const count = (ch: string) => line.split(ch).length;
  return [",", "\t", ";"].reduce((best, ch) => (count(ch) > count(best) ? ch : best));
}

export interface NotebookCell {
  kind: "markdown" | "code" | "raw";
  source: string;
  count: number | null;
  outputs: { kind: "text" | "error" | "html" | "image"; data: string; mime?: string }[];
}

const joined = (value: unknown): string =>
  Array.isArray(value) ? value.join("") : typeof value === "string" ? value : "";

/** Colours and cursor moves a kernel wrote for a terminal mean nothing here. */
const plain = (value: string) => value.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, "");

/** Reads a Jupyter notebook. Throws when the text is none. */
export function readNotebook(input: string): { cells: NotebookCell[]; language: string } {
  const file = JSON.parse(input) as Record<string, any>;
  if (!Array.isArray(file?.cells)) throw new Error("not a notebook");
  const cells = file.cells.map((cell: Record<string, any>): NotebookCell => ({
    kind: cell.cell_type === "markdown" ? "markdown" : cell.cell_type === "code" ? "code" : "raw",
    source: joined(cell.source),
    count: typeof cell.execution_count === "number" ? cell.execution_count : null,
    outputs: (Array.isArray(cell.outputs) ? cell.outputs : []).flatMap((out: Record<string, any>): NotebookCell["outputs"] => {
      if (out.output_type === "stream") return [{ kind: "text" as const, data: plain(joined(out.text)) }];
      if (out.output_type === "error") {
        const trace = Array.isArray(out.traceback) ? out.traceback.join("\n") : "";
        return [{ kind: "error" as const, data: plain(trace || `${out.ename}: ${out.evalue}`) }];
      }
      const data = out.data ?? {};
      for (const mime of ["image/png", "image/jpeg", "image/gif"]) {
        if (data[mime]) return [{ kind: "image" as const, mime, data: joined(data[mime]).replace(/\s+/g, "") }];
      }
      if (data["text/html"]) return [{ kind: "html" as const, data: joined(data["text/html"]) }];
      if (data["text/plain"]) return [{ kind: "text" as const, data: plain(joined(data["text/plain"])) }];
      return [];
    }),
  }));
  const language = file.metadata?.language_info?.name ?? file.metadata?.kernelspec?.language;
  return { cells, language: typeof language === "string" ? language : "python" };
}

/** A number as the file has it, where a number here would be another one: a long id, or 1.0. */
export class WrittenNumber {
  readonly text: string;
  constructor(text: string) { this.text = text; }
}

/** The third is not in the types yet, and an older browser does not give it. */
type Reviver = (key: string, value: unknown, context?: { source?: string }) => unknown;
const asWritten: Reviver = (_key, value, context) =>
  typeof value === "number" && context?.source !== undefined && context.source !== String(value) ? new WrittenNumber(context.source) : value;

/** JSON as people write it in settings: with comments and commas at the end. */
export function readJson(input: string): unknown {
  try {
    return JSON.parse(input, asWritten);
  } catch (error) {
    const bare = input.replace(/"(?:[^"\\\n]|\\.)*"|\/\/[^\n]*|\/\*[\s\S]*?\*\//g, (m) => (m[0] === '"' ? m : " "));
    const trimmed = bare.replace(/"(?:[^"\\\n]|\\.)*"|,(?=\s*[\]}])/g, (m) => (m[0] === '"' ? m : ""));
    if (trimmed === input) throw error;
    return JSON.parse(trimmed, asWritten);
  }
}

export function bytesText(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB"];
  let value = n / 1024;
  let unit = 0;
  while (value >= 1000 && unit < units.length - 1) { value /= 1024; unit++; }
  return `${value < 10 ? value.toFixed(1) : Math.round(value)} ${units[unit]}`;
}
