// Files shown as what they are: a picture, a page, a table. Those that are
// text get it from the editor, so they follow what is typed. The others are
// read here, whole, and read again when they change on disk.

import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { docKey, readFile } from "../lib/docs.ts";
import { t } from "../lib/i18n.ts";
import { baseName, dirName, join, parent } from "../lib/paths.ts";
import { clientOf, watch, type Workspace } from "../lib/store.ts";
import { classes, debounce, fromBase64 } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { bytesText, readJson, readNotebook, readTable, viewerOf, WrittenNumber, type Viewer } from "../lib/viewers.ts";
import { Icon } from "./Icons.tsx";
import { clean, Code, MarkdownView, markdown, Page } from "./MarkdownView.tsx";

/** What a browser is given in one piece. More would take the memory twice. */
const MAX_MEDIA = 128 * 1024 * 1024;

interface TextProps {
  workspace: Workspace;
  path: string;
  text: string;
  /** Called by a viewer that can be written in, when it was. */
  onEdit?: () => void;
}

function Problem({ children }: { children: ComponentChildren }) {
  return <div class="blank viewer-problem"><Icon name="triangle-alert" size={22} /><span>{children}</span></div>;
}

/** The preview of a file whose text is open here. */
export function TextViewer({ viewer, ...props }: TextProps & { viewer: Viewer }) {
  switch (viewer.id) {
    case "markdown": return <MarkdownView {...props} />;
    case "svg": return <SvgView {...props} />;
    case "html": return <HtmlView {...props} />;
    case "table": return <TableView {...props} />;
    case "json": return <JsonView {...props} />;
    case "notebook": return <NotebookView {...props} />;
    default: return null;
  }
}

/** A URL for bytes, for as long as they are shown. */
function useBlob(data: Uint8Array | string | undefined, type: string): string {
  const [url, setUrl] = useState("");
  useEffect(() => {
    if (data === undefined) return setUrl("");
    const next = URL.createObjectURL(new Blob([data as BlobPart], { type }));
    setUrl(next);
    return () => URL.revokeObjectURL(next);
  }, [data, type]);
  return url;
}

// ---- Pictures ----

function Picture({ src, name, onSize }: { src: string; name: string; onSize?: (width: number, height: number) => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [room, setRoom] = useState({ width: 0, height: 0 });
  const [failed, setFailed] = useState(false);
  /** 0 is as large as fits. */
  const [zoom, setZoom] = useState(0);
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setRoom({ width: entry!.contentRect.width, height: entry!.contentRect.height }));
    observer.observe(box.current!);
    return () => observer.disconnect();
  }, []);
  useEffect(() => setFailed(false), [src]);
  const whole = size.width ? Math.min(1, room.width / size.width, room.height / size.height) : 1;
  const scale = zoom || whole;
  const step = (by: number) => setZoom(Math.min(16, Math.max(0.05, scale * by)));
  if (failed) return <Problem>{t("This picture can't be shown.", "그림을 표시할 수 없습니다.")}</Problem>;
  return (
    <div class="picture">
      <div class="picture-room scroll" ref={box} tabIndex={0} aria-label={name}
        onWheel={(e) => { if (e.ctrlKey) { e.preventDefault(); step(e.deltaY < 0 ? 1.15 : 1 / 1.15); } }}
        onKeyDown={(e) => {
          if (e.key === "+" || e.key === "=") step(1.25);
          else if (e.key === "-") step(0.8);
          else if (e.key === "0") setZoom(0);
        }}>
        {src && <img src={src} alt={name} draggable={false} style={size.width ? { width: size.width * scale + "px", height: size.height * scale + "px" } : undefined}
          class={scale > 2 ? "large" : undefined} onError={() => setFailed(true)}
          onLoad={(e) => {
            const { naturalWidth: width, naturalHeight: height } = e.currentTarget;
            // An SVG without a size of its own takes the room there is.
            const own = width && height ? { width, height } : { width: 512, height: 512 };
            setSize(own);
            onSize?.(own.width, own.height);
          }} />}
      </div>
      <div class="zoom" role="group" aria-label={t("Zoom", "확대")}>
        <button type="button" class="ib s" aria-label={t("Zoom out", "축소")} title={t("Zoom out (−)", "축소 (−)")} onClick={() => step(0.8)}><Icon name="minus" size={14} /></button>
        <button type="button" class="num" title={t("Fit (0)", "화면에 맞춤 (0)")} onClick={() => setZoom(zoom === 0 && whole < 1 ? 1 : 0)}>{Math.round(scale * 100)}%</button>
        <button type="button" class="ib s" aria-label={t("Zoom in", "확대")} title={t("Zoom in (+)", "확대 (+)")} onClick={() => step(1.25)}><Icon name="plus" size={14} /></button>
      </div>
    </div>
  );
}

function SvgView({ path, text }: TextProps) {
  // As a picture, so that no script in it can run.
  return <Picture src={useBlob(text, "image/svg+xml")} name={baseName(path)} />;
}

// ---- Pages ----

const IMAGE = /\.(?:png|jpe?g|gif|webp|avif|svg|ico|bmp)$/i;

/** Puts what a page takes from the files beside it into the page itself. */
async function wholePage(ws: Workspace, path: string, text: string): Promise<string> {
  const page = new DOMParser().parseFromString(text, "text/html");
  page.querySelectorAll("script, base, meta[http-equiv], iframe, object, embed").forEach((el) => el.remove());
  const beside = (href: string | null) => {
    if (!href || /^([a-z][a-z0-9+.-]*:|\/\/|#)/i.test(href)) return;
    const name = href.split(/[?#]/)[0]!;
    try { return join(dirName(path), decodeURIComponent(name), ws.host.os); } catch { return join(dirName(path), name, ws.host.os); }
  };
  const read = async (file: string) => {
    const got = await clientOf(ws.hostId).request("fs.read", { path: file });
    // One that does not fit in one piece is left out.
    return fromBase64(got.data).length < got.size ? undefined : got.data;
  };
  await Promise.all([
    ...[...page.querySelectorAll<HTMLLinkElement>("link[rel~=stylesheet]")].map(async (link) => {
      const file = beside(link.getAttribute("href"));
      const data = file && await read(file).catch(() => undefined);
      if (!data) return;
      const style = page.createElement("style");
      style.textContent = new TextDecoder().decode(fromBase64(data));
      link.replaceWith(style);
    }),
    ...[...page.querySelectorAll("img[src]")].map(async (img) => {
      const file = beside(img.getAttribute("src"));
      const mime = file && IMAGE.test(file) ? viewerOf(file)?.mime : undefined;
      const data = mime && await read(file!).catch(() => undefined);
      if (data) img.setAttribute("src", `data:${mime};base64,${data}`);
    }),
  ]);
  // Links would leave the page for another one inside this frame.
  const base = page.createElement("base");
  base.target = "_blank";
  page.head.prepend(base);
  return "<!doctype html>" + page.documentElement.outerHTML;
}

function HtmlView({ workspace, path, text }: TextProps) {
  const [page, setPage] = useState("");
  useEffect(() => {
    let live = true;
    void wholePage(workspace, path, text).then((html) => { if (live) setPage(html); });
    return () => { live = false; };
  }, [workspace.key, path, text]);
  // Without any permission, the page can neither run scripts nor reach the app.
  // It comes in once there is something to show: a frame that is given another
  // page while it still loads the first may keep the first.
  return page ? <iframe class="page" sandbox="" title={baseName(path)} srcdoc={page} /> : null;
}

function PdfView({ url, name }: { url: string; name: string }) {
  if (!navigator.pdfViewerEnabled) return <Problem>{t("PDFs can't be shown on this system.", "이 시스템에서는 PDF를 표시할 수 없습니다.")}</Problem>;
  return url ? <iframe class="page" src={url} title={name} /> : null;
}

// ---- Tables ----

const ROW = 32;

function TableView({ text }: TextProps) {
  const { rows, cut } = useMemo(() => readTable(text), [text]);
  const [at, setAt] = useState({ top: 0, height: 800 });
  const box = useRef<HTMLDivElement>(null);
  const [head = [], ...body] = rows;
  const columns = useMemo(() => {
    const count = rows.reduce((most, row) => Math.max(most, row.length), 0);
    return Array.from({ length: count }, (_, c) => {
      const cells = rows.slice(0, 200).map((row) => row[c] ?? "");
      const filled = cells.slice(1).filter((cell) => cell.trim());
      // Korean letters are twice as wide.
      const width = Math.max(...cells.map((cell) => [...cell].reduce((n, ch) => n + (ch > "⺀" ? 2 : 1), 0)));
      return { width: Math.min(44, Math.max(6, width)) + 4, number: filled.length > 0 && filled.every((cell) => /^[-+]?[\d,.]+%?$/.test(cell.trim())) };
    });
  }, [rows]);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => setAt({ top: el.scrollTop, height: el.clientHeight });
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    el.addEventListener("scroll", measure, { passive: true });
    return () => { observer.disconnect(); el.removeEventListener("scroll", measure); };
  }, []);
  // Only the rows in sight are drawn: a table can have thousands.
  const first = Math.max(0, Math.floor(at.top / ROW) - 10);
  const last = Math.min(body.length, Math.ceil((at.top + at.height) / ROW) + 10);
  const grid = { gridTemplateColumns: `${String(body.length).length + 4}ch ` + columns.map((c) => c.width + "ch").join(" ") };
  const line = (row: string[], number: number | "", key?: number) => (
    <div class="table-row" role="row" key={key} style={grid} aria-rowindex={number === "" ? 1 : number + 1}>
      <span class="table-number" role="rowheader">{number}</span>
      {columns.map((column, c) => <span key={c} role={number === "" ? "columnheader" : "cell"} class={classes("cut", column.number && "right")} title={row[c]}>{row[c]}</span>)}
    </div>
  );
  return (
    <div class="table scroll" ref={box} role="table" aria-rowcount={rows.length} tabIndex={0}>
      <div class="table-head">{line(head, "")}</div>
      <div class="table-body" style={{ paddingTop: first * ROW + "px", height: body.length * ROW + "px" }}>
        {body.slice(first, last).map((row, i) => line(row, first + i + 1, first + i))}
      </div>
      {cut && <p class="note">{t("The rest is in the source.", "나머지는 소스에서 볼 수 있습니다.")}</p>}
    </div>
  );
}

// ---- JSON ----

const PIECE = 200;

function JsonNode({ name, value, depth }: { name?: string; value: unknown; depth: number }) {
  const written = value instanceof WrittenNumber;
  const holds = value !== null && typeof value === "object" && !written;
  const list = Array.isArray(value);
  const count = holds ? (list ? value.length : Object.keys(value).length) : 0;
  const [open, setOpen] = useState(depth < 2 && count <= PIECE);
  const [shown, setShown] = useState(PIECE);
  const pad = { paddingLeft: depth * 20 + "px" };
  const key = name !== undefined && <><span class="tok-propertyName">{name}</span><span class="tok-punctuation">: </span></>;
  if (!holds) return (
    <div class="json-row" style={pad}><span class="json-turn" />{key}
      <span class={typeof value === "string" ? "tok-string" : typeof value === "number" || written ? "tok-number" : "tok-bool"}>{written ? value.text : JSON.stringify(value)}</span></div>
  );
  const [from, to] = list ? ["[", "]"] : ["{", "}"];
  if (!count) return <div class="json-row" style={pad}><span class="json-turn" />{key}<span class="tok-punctuation">{from + to}</span></div>;
  const entries = open ? (list ? value.slice(0, shown).map((v, i) => [String(i), v] as const) : Object.entries(value).slice(0, shown)) : [];
  return <>
    <button type="button" class="json-row" style={pad} aria-expanded={open} onClick={() => setOpen(!open)}>
      <span class="json-turn"><Icon name={open ? "chevron-down" : "chevron-right"} size={13} color="var(--dim)" /></span>{key}
      <span class="tok-punctuation">{from}{!open && " … " + to}</span><span class="json-count">{count}</span>
    </button>
    {entries.map(([k, v]) => <JsonNode key={k} name={k} value={v} depth={depth + 1} />)}
    {open && shown < count && <button type="button" class="json-row link" style={{ paddingLeft: (depth + 1) * 20 + 18 + "px" }} onClick={() => setShown(shown + PIECE)}>
      {t(`${count - shown} more`, `${count - shown}개 더 보기`)}</button>}
  </>;
}

function JsonView({ text }: TextProps) {
  const read = useMemo(() => {
    try { return { value: readJson(text) }; } catch (error) { return { error: error instanceof Error ? error.message : String(error) }; }
  }, [text]);
  if (read.error !== undefined) return <Problem>{t("This isn't valid JSON.", "올바른 JSON이 아닙니다.")}<br /><span class="mono small">{read.error}</span></Problem>;
  return <div class="json scroll mono"><JsonNode value={read.value} depth={0} /></div>;
}

// ---- Notebooks ----

function NotebookView({ text }: TextProps) {
  const read = useMemo(() => { try { return readNotebook(text); } catch { return null; } }, [text]);
  if (!read) return <Problem>{t("This notebook can't be read.", "노트북을 읽을 수 없습니다.")}</Problem>;
  return (
    <div class="notebook scroll">
      {read.cells.map((cell, i) => cell.kind === "markdown"
        ? <Page key={i} name="md-body" html={markdown(cell.source)} />
        : <div key={i} class="cell">
          <span class="cell-count mono">{cell.kind === "code" ? cell.count ?? " " : ""}</span>
          <div class="cell-body">
            <Code text={cell.source} language={cell.kind === "code" ? read.language : ""} />
            {cell.outputs.map((out, n) => out.kind === "image" ? <img key={n} src={`data:${out.mime};base64,${out.data}`} alt="" />
              : out.kind === "html" ? <div key={n} class="md-body cell-html" dangerouslySetInnerHTML={{ __html: clean(out.data) }} />
              : <pre key={n} class={classes("cell-out mono", out.kind === "error" && "failed")}>{out.data}</pre>)}
          </div>
        </div>)}
      {!read.cells.length && <p class="note">{t("Empty notebook", "빈 노트북")}</p>}
    </div>
  );
}

// ---- Files that are not text ----

function FontView({ bytes, name }: { bytes: Uint8Array; name: string }) {
  const [family, setFamily] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    const id = "viewed-" + crypto.randomUUID();
    const face = new FontFace(id, bytes as BufferSource);
    face.load().then(() => { if (live) { document.fonts.add(face); setFamily(id); } }, () => { if (live) setFailed(true); });
    return () => { live = false; document.fonts.delete(face); };
  }, [bytes]);
  if (failed) return <Problem>{t("This font can't be shown.", "글꼴을 표시할 수 없습니다.")}</Problem>;
  if (!family) return null;
  // Nothing after it: a letter the font lacks shows as missing.
  const look = { fontFamily: `"${family}", "Adobe Blank"` };
  return (
    <div class="font scroll" aria-label={name}>
      <p style={{ ...look, fontSize: "76px" }}>Aa 가나</p>
      <p style={{ ...look, fontSize: "24px" }}>ABCDEFGHIJKLMNOPQRSTUVWXYZ<br />abcdefghijklmnopqrstuvwxyz<br />0123456789 !?&amp;@#%()[]{"{}"}</p>
      {[40, 28, 20, 16, 13].map((size) => <div key={size} class="font-line"><span class="num">{size}</span>
        <p style={{ ...look, fontSize: size + "px" }}>The quick brown fox jumps over the lazy dog. 다람쥐 헌 쳇바퀴에 타고파.</p></div>)}
    </div>
  );
}

interface MediaProps {
  workspace: Workspace;
  path: string;
  viewer: Viewer;
  /** Tells the line under the file what there is to say about it. */
  onInfo: (info: string) => void;
}

export function MediaViewer({ workspace, path, viewer, onInfo }: MediaProps) {
  const [bytes, setBytes] = useState<Uint8Array>();
  const [part, setPart] = useState(0);
  const [error, setError] = useState("");
  const [turn, again] = useState(0);
  const url = useBlob(viewer.id === "font" ? undefined : bytes, viewer.mime ?? "");
  const size = useRef("");
  const version = useRef("");
  /** Reads the file again if it is not what is on screen any more. */
  const look = () => void clientOf(workspace.hostId).request("fs.stat", { path }).then((stat) => {
    if (version.current && stat.version !== version.current) again((n) => n + 1);
  }).catch(() => {});

  useEffect(() => {
    let live = true;
    version.current = "";
    setError("");
    readFile(workspace.hostId, path, MAX_MEDIA, (done) => { if (live) setPart(done); }).then((file) => {
      if (!live) return;
      if (file === "large") return setError(t(`The file is over ${bytesText(MAX_MEDIA)}.`, `파일이 ${bytesText(MAX_MEDIA)}를 넘습니다.`));
      size.current = bytesText(file.size);
      onInfo(size.current);
      setBytes(file.bytes);
      version.current = file.version;
      // What changed while it was being read was not looked at.
      look();
    }).catch((e) => { if (live) setError(messageFor(e)); });
    return () => { live = false; };
  }, [docKey(workspace.hostId, path), workspace.host.clientId, turn]);

  // A program may still be writing it, so it gets a moment to finish.
  useEffect(() => {
    const dir = parent(path, workspace.host.os);
    if (dir === null) return;
    const name = baseName(path).toLowerCase();
    const reread = debounce(look, 400);
    const stop = watch(workspace.hostId, dir, (names) => { if (names === null || names.some((n) => n.toLowerCase() === name)) reread(); });
    return () => { stop(); reread.cancel(); };
  }, [workspace.hostId, path]);

  const name = baseName(path);
  if (error) return <Problem>{error}</Problem>;
  if (!bytes) return <div class="blank"><span class="num">{part > 0 && part < 1 ? `${Math.round(part * 100)}%` : t("Opening…", "여는 중…")}</span></div>;
  switch (viewer.id) {
    case "image": return <Picture src={url} name={name} onSize={(width, height) => onInfo(`${width} × ${height} · ${size.current}`)} />;
    case "pdf": return <PdfView url={url} name={name} />;
    case "font": return <FontView bytes={bytes} name={name} />;
    case "video": return <div class="media">{url && <video src={url} controls onLoadedMetadata={(e) => onInfo(`${e.currentTarget.videoWidth} × ${e.currentTarget.videoHeight} · ${size.current}`)}
      onError={() => setError(t("This video can't be played here.", "재생할 수 없는 영상입니다."))} />}</div>;
    case "audio": return <div class="media"><Icon name="music" size={40} color="var(--sky)" /><span>{name}</span>{url && <audio src={url} controls
      onError={() => setError(t("This sound can't be played here.", "재생할 수 없는 소리입니다."))} />}</div>;
    default: return null;
  }
}
