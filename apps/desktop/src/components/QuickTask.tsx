// The line of a task in which nothing runs yet, and the files that go along with it.

import { signal } from "@preact/signals";
import { useEffect, useRef, useState } from "preact/hooks";

import { LAUNCHERS } from "../lib/agents.ts";
import { takesFiles } from "../lib/agentInput.ts";
import { filesIn, upload, type Attached } from "../lib/agentView.ts";
import { t } from "../lib/i18n.ts";
import { describeStart, fresh, shortName, starts, takesRequest } from "../lib/launch.ts";
import { allWorkspaces, clientOf, dialog, openFile, parallelEdits, report, say, supports, type Workspace } from "../lib/store.ts";
import { draftsOf, holdsUnsent, useDraft } from "../lib/unsent.ts";
import { Carried } from "./AgentCarried.tsx";
import { Chip } from "./Form.tsx";
import { AgentMark, Icon } from "./Icons.tsx";
import { launch, StartOptions, useStart } from "./Options.tsx";
import { openPopover, popover } from "./Popover.tsx";

/** What was begun for each task. A look at a file must not cost it. */
const prompts = draftsOf((key) => allWorkspaces.peek().some((ws) => ws.key === key));

/** The files for each, which are on its device already or on their way there. */
const attached = signal<Record<string, Attached[]>>({});
const filesOf = (key: string) => attached.peek()[key] ?? [];
const setFiles = (key: string, files: Attached[]) => {
  const { [key]: _, ...rest } = attached.peek();
  attached.value = files.length ? { ...rest, [key]: files } : rest;
};
holdsUnsent(() => allWorkspaces.peek().some((ws) => filesOf(ws.key).length > 0));
/** As many as a session takes. */
const MOST = 20;

/** The line of a task in which nothing runs: what to do, and who does it.
 * Without a word in it, the agent just opens. */
export function QuickTask({ ws }: { ws: Workspace }) {
  const [prompt, write] = useDraft(prompts, ws.key);
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const field = useRef<HTMLTextAreaElement>(null);
  const { host, key } = ws;
  const picked = useStart(host, starts.peek()[key]);
  // What the window of a new task picked for this one.
  useEffect(() => { if (starts.value[key]) picked.value = starts.value[key]; }, [starts.value[key]]);
  useEffect(() => {
    if (fresh.value !== key) return;
    fresh.value = "";
    requestAnimationFrame(() => field.current?.focus());
  }, [fresh.value]);
  const start = picked.value;
  const kind = LAUNCHERS.find((l) => l.id === start.agent)!;
  const text = prompt.trim();
  const accepts = takesRequest(host, start);
  const files = attached.value[key] ?? [];
  const uploading = files.some((file) => !file.path);
  const something = !!text || files.length > 0;
  const folder = supports(host, "task.files.v1") ? host.info?.uploads : undefined;
  const canAttach = accepts && !!folder;
  // A plan has no account of its own, so one that was picked keeps it in one session.
  const parallel = accepts && !start.account && !files.length ? parallelEdits(host, text) : undefined;
  const disabled = !host.ready || busy;
  const submit = async () => {
    if (disabled || sending.current || uploading || something && !accepts) return;
    sending.current = true;
    setBusy(true);
    // On its way, it is not there to be sent again by whoever looks in meanwhile.
    prompts.delete(key);
    setFiles(key, []);
    try {
      if (!await launch(ws, start, text, "main", files.map((file) => file.path!))) {
        write(prompt);
        setFiles(key, [...files, ...filesOf(key)]);
      }
      else {
        write("");
        const { [key]: _, ...rest } = starts.peek();
        starts.value = rest;
      }
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };
  /** Takes files along, or says why not. */
  const attach = (list: readonly File[]) => {
    if (!list.length || disabled) return;
    if (!canAttach) return say(t("This one can't be started with files.", "파일을 첨부할 수 없는 에이전트입니다."));
    if (filesOf(key).length + list.length > MOST) return say(t(`Up to ${MOST} files can be attached.`, `파일은 ${MOST}개까지 첨부할 수 있습니다.`));
    const change = (mine: string, to: (file: Attached) => Attached[]) => setFiles(key, filesOf(key).flatMap((other) => (other.id === mine ? to(other) : [other])));
    for (const file of list) {
      const mine = crypto.randomUUID();
      const there = () => filesOf(key).some((other) => other.id === mine);
      setFiles(key, [...filesOf(key), { id: mine, name: file.name || t("Picture", "사진"), file, part: 0 }]);
      upload(host, folder!, file, (part) => {
        change(mine, (now) => [{ ...now, part }]);
        return there();
      }).then((path) => (there() ? change(mine, (now) => [{ ...now, path }]) : discard(path)), (error) => { change(mine, () => []); report(error); });
    }
    field.current?.focus({ preventScroll: true });
  };
  /** Nobody else would remove it before the daemon starts again. */
  const discard = (path: string) => { clientOf(ws.hostId).request("fs.remove", { path }).catch(() => {}); };
  const leave = (file: Attached) => {
    setFiles(key, filesOf(key).filter((other) => other.id !== file.id));
    if (file.path) discard(file.path);
    field.current?.focus({ preventScroll: true });
  };
  const picker = useRef<HTMLInputElement>(null);
  const form = useRef<HTMLFormElement>(null);
  const [over, setOver] = useState(false);
  const latest = useRef(attach);
  latest.current = attach;
  useEffect(() => {
    const sheet = form.current!.closest<HTMLElement>(".sheet") ?? form.current!;
    const paste = (event: ClipboardEvent) => {
      const at = event.target as Element;
      if (event.defaultPrevented || dialog.peek() || at !== document.body && !sheet.contains(at)) return;
      const list = filesIn(event.clipboardData);
      if (!takesFiles(list, event.clipboardData?.getData("text/plain") ?? "")) return;
      event.preventDefault();
      latest.current(list);
    };
    const hover = (event: DragEvent) => {
      if (!event.dataTransfer?.types.includes("Files")) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "copy";
      setOver(true);
    };
    const leave = (event: DragEvent) => { if (!sheet.contains(event.relatedTarget as Node | null)) setOver(false); };
    const drop = (event: DragEvent) => {
      setOver(false);
      if (!event.dataTransfer?.types.includes("Files")) return;
      event.preventDefault();
      latest.current(filesIn(event.dataTransfer));
    };
    window.addEventListener("paste", paste);
    sheet.addEventListener("dragover", hover);
    sheet.addEventListener("dragleave", leave);
    sheet.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("paste", paste);
      sheet.removeEventListener("dragover", hover);
      sheet.removeEventListener("dragleave", leave);
      sheet.removeEventListener("drop", drop);
    };
  }, []);
  const label = something ? t("Send", "보내기") : t(`Open ${shortName(kind.label)}`, `${shortName(kind.label)} 열기`);
  return (
    <form ref={form} class="quick-task" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
      {over && <div class="cli-drop" aria-hidden="true"><Icon name="paperclip" size={18} />{t("Attach", "첨부")}</div>}
      {!!files.length && <div class="cli-files">{files.map((file) => <Carried key={file.id} hostId={ws.hostId} file={file} onOpen={(path) => openFile(ws, path)} onLeave={() => leave(file)} />)}</div>}
      <label class="say"><span aria-hidden="true">&gt;</span>
        <textarea ref={field} class="mono scroll" aria-label={t("Request", "작업 요청")} value={prompt} rows={1} disabled={disabled} spellcheck={false}
          onInput={(e) => write(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.isComposing || e.keyCode === 229 || e.shiftKey) return;
            e.preventDefault();
            if (!e.repeat) void submit();
          }} />
        {canAttach && <button type="button" class="ib s" aria-label={t("Attach files", "파일 첨부")} title={t("Attach files", "파일 첨부")} disabled={disabled} onClick={(e) => { e.preventDefault(); picker.current?.click(); }}><Icon name="paperclip" size={16} /></button>}
        <button type="submit" class="ib s" aria-label={label} title={label} disabled={disabled || uploading || something && !accepts}><Icon name="arrow-up" size={16} /></button>
      </label>
      <input ref={picker} type="file" multiple hidden tabIndex={-1} aria-hidden="true" onChange={(e) => { attach([...e.currentTarget.files ?? []]); e.currentTarget.value = ""; }} />
      <div class="say-foot">
        <span class="cut grow" role="status">{something && !accepts ? <span class="warned">{t("This one can't be started with a request", "요청을 보낼 수 없는 에이전트입니다")}</span>
          : parallel && <ParallelHint count={parallel.length} />}</span>
        <Chip label={t("Agent", "에이전트")} text={describeStart(host, start)} icon={<AgentMark kind={kind.kind} size={14} />} disabled={disabled} open={popover.value?.kind === "line"}
          onClick={(e) => openPopover(e.currentTarget, t("Agent", "에이전트"), () => <StartOptions host={host} projectId={ws.projectId} start={picked} />, { above: true, kind: "line" })} />
      </div>
    </form>
  );
}

function ParallelHint({ count }: { count: number }) {
  return <span title={t("Each is committed and checked on its own branch. With uncommitted changes they stay in one session.",
    "각각 별도 브랜치에서 커밋하고 검증합니다. 커밋하지 않은 변경이 있으면 한 세션에서 진행합니다.")}>
    {t(`${count} edits on separate branches`, `작업 ${count}개를 별도 브랜치에서 진행`)}</span>;
}
