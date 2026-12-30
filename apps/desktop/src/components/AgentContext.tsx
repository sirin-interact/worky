// How full the context of an agent is, and in a panel over it what fills it and
// what can be done about that.

import type { AgentContextResult, AgentStatus } from "@worky/protocol";
import { useEffect, useState } from "preact/hooks";

import { contextOf } from "../lib/agentView.ts";
import { contextParts, share, tokens, type Part } from "../lib/agentWords.ts";
import { t } from "../lib/i18n.ts";
import { classes } from "../lib/util.ts";
import { Ring } from "./AgentRows.tsx";
import { Icon } from "./Icons.tsx";
import { closePopover, openPopover, popover } from "./Popover.tsx";

interface Props {
  hostId: string;
  id: string;
  commands: ReadonlySet<string>;
  send: (command: string) => void;
}

export function ContextButton({ status, live, ...rest }: Props & { status: AgentStatus; live: () => AgentStatus | null | undefined }) {
  const { context } = status;
  if (!context) return null;
  const words = t(`${Math.round(context.usedPercent)}% context`, `컨텍스트 ${Math.round(context.usedPercent)}%`);
  const count = t(`${tokens(context.tokens)} tokens`, `${tokens(context.tokens)} 토큰`);
  if (!context.window && !status.can.includes("context") && !rest.commands.size) return <span class="num" title={count}>{words}</span>;
  return <button type="button" class="num" aria-haspopup="dialog" aria-expanded={popover.value?.kind === "context"} title={count}
    onClick={(e) => openPopover(e.currentTarget, t("Context", "컨텍스트"), () => <ContextPanel live={live} {...rest} />, { above: true, kind: "context" })}>{words}</button>;
}

function ContextPanel({ hostId, id, commands, send, live }: Props & { live: () => AgentStatus | null | undefined }) {
  const status = live();
  const context = status?.context;
  const able = !!status?.can.includes("context");
  const [read, setRead] = useState<AgentContextResult | "failed">();
  // As it is when the panel opens. While the agent works it would change all the time.
  useEffect(() => {
    if (!able || !status || !context) return;
    let there = true;
    contextOf(hostId, id, [status.conversation, status.model, context.tokens].join(" ")).then((result) => there && setRead(result), () => there && setRead("failed"));
    return () => { there = false; };
  }, [able]);
  if (!status || !context) return null;
  const told = typeof read === "object" ? read : undefined;
  const window = told?.window ?? context.window;
  const used = told?.tokens ?? context.tokens;
  const parts = told ? contextParts(told.parts) : [];
  const of = (n: number) => n * 100 / window! + "%";
  // While it works they would wait, and come when nobody thinks of them any more.
  const command = (name: string, label: string, danger = false) => commands.has(name) && (
    <button type="button" class={classes("row", danger && "del")} disabled={!!status.now?.turn} onClick={() => { closePopover(); send("/" + name); }}><span class="cut grow">{label}</span><span class="aside">/{name}</span></button>
  );
  return (
    <div class="context">
      {/* It has the focus first: a key pressed at once must not make the conversation shorter. */}
      <header data-first tabIndex={-1}><b class="grow">{t("Context", "컨텍스트")}</b><span class="num">{window ? `${tokens(used)} / ${tokens(window)}` : t(`${tokens(used)} tokens`, `${tokens(used)} 토큰`)}</span></header>
      <div class="context-bar" aria-hidden="true">
        {told ? parts.map((part) => <span key={part.id} class={part.state} title={`${part.label} ${share(part.tokens, told.window)}`} style={{ flexBasis: of(part.tokens), background: part.color || undefined }} />)
          : <span class="used" style={{ flexBasis: (window ? Math.min(100, used * 100 / window) : context.usedPercent) + "%", background: "var(--muted)" }} />}
      </div>
      {told ? parts.map((part) => <PartRow key={part.id} part={part} window={told.window} />)
        : able && <p class="context-note" role="status">{read ? t("Could not read the details.", "세부 항목을 읽지 못했습니다.") : <><Ring />{t("Reading the details", "세부 항목 읽는 중")}</>}</p>}
      {(commands.has("compact") || commands.has("clear")) && <div class="rule" />}
      {command("compact", t("Shorten the conversation", "대화 줄이기"))}
      {command("clear", t("Start over", "대화 비우기"), true)}
    </div>
  );
}

function PartRow({ part, window }: { part: Part; window: number }) {
  const [open, setOpen] = useState(false);
  const inside = <>
    <i class={part.state} style={{ background: part.color || undefined }} />
    <span class="context-name"><span class="cut">{part.label}</span>{!!part.items?.length && <Icon name={open ? "chevron-down" : "chevron-right"} size={12} color="var(--dim)" />}</span>
    <span>{tokens(part.tokens)}</span><span>{share(part.tokens, window)}</span>
  </>;
  if (!part.items?.length) return <div class="context-row num">{inside}</div>;
  return <>
    <button type="button" class="context-row num" aria-expanded={open} onClick={() => setOpen(!open)}>{inside}</button>
    {open && <ul class="context-items num">{part.items.map((item) => <li key={item.name} title={item.name}><span class="cut">{short(item.name)}</span><span>{tokens(item.tokens)}</span></li>)}</ul>}
  </>;
}

/** The end of a path, which tells one memory file from another. */
const short = (name: string) => name.split(/[\\/]/).slice(-2).join("/");
