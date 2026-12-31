// What an agent waits for, at the very bottom, where the input is otherwise. It
// is answered like in the terminal: with a number, or with the arrows and Enter.

import type { AgentAnswerParams, AgentAsk, AgentTask } from "@worky/protocol";
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import { aboutAsk, answersHere, answersOf, askerOf, askTitle, choiceWords, isAnswered, nextOpen, noOf, type Pick, type Picks } from "../lib/agentAsks.ts";
import type { Guard } from "../lib/agentKeys.ts";
import { empty } from "../lib/agentRows.ts";
import { t } from "../lib/i18n.ts";
import { sessions } from "../lib/store.ts";
import { holdsUnsent } from "../lib/unsent.ts";
import { classes } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { Diff, Output, useWhole } from "./AgentRows.tsx";
import { Talk } from "./Talk.tsx";

export type Answer = Omit<AgentAnswerParams, "sessionId" | "askId">;
interface Props {
  session: string;
  ask: AgentAsk;
  tasks: readonly AgentTask[];
  guard: Guard;
  /** Gives the answer to this ask, and to no other. */
  answer: (answer: Answer) => Promise<void>;
  toTerminal: () => void;
}

interface RowProps {
  n: number;
  on: boolean;
  /** For an option that stands with others that can be chosen too. */
  checked?: boolean;
  busy: boolean;
  aside?: string;
  more?: string;
  onOver: () => void;
  onPick: (event: MouseEvent) => void;
  children: ComponentChildren;
}
function PickRow({ n, on, checked, busy, aside, more, onOver, onPick, children }: RowProps) {
  return <button type="button" class={classes("row", on && "on", more !== undefined && "two")} data-pick={n} tabIndex={on ? 0 : -1} aria-disabled={busy || undefined} {...(checked === undefined ? {} : { "aria-pressed": checked })} onFocus={onOver} onClick={onPick}>
    <span aria-hidden="true">{on ? "❯" : " "} {n}.</span>
    {checked !== undefined && <span class={checked ? "cli-tick did" : "cli-tick"} aria-hidden="true">{checked && "✓"}</span>}
    <span class={more === undefined ? "cut" : undefined}>{children}{!!more && <small>{more}</small>}</span>{aside && <span class="aside">{aside}</span>}</button>;
}

/** A row that has become a place to write. */
function OwnText({ n, label, value, busy, onInput, onSend, onBack }: { n: number; label: string; value: string; busy: boolean; onInput: (text: string) => void; onSend: () => void; onBack: () => void }) {
  const field = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => field.current?.focus({ preventScroll: true }), []);
  return <label class="row on own"><span aria-hidden="true">❯ {n}.</span>
    <textarea ref={field} class="scroll" rows={1} data-own aria-label={label} placeholder={label} value={value} disabled={busy} spellcheck={false} onInput={(e) => onInput(e.currentTarget.value)}
      onKeyDown={(e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter" && !e.shiftKey) {
          e.preventDefault();
          if (!e.repeat) onSend();
        } else if (e.key === "Escape" || e.key === "ArrowUp" && !e.currentTarget.selectionStart) {
          e.preventDefault();
          onBack();
        }
      }} />
    <span class="aside">Enter</span></label>;
}

/** A plan, or what the agent would do. It scrolls by itself, so that the answers stay in sight. */
function About({ ask }: { ask: AgentAsk }) {
  const { tool, text } = ask;
  const kind: string = ask.kind;
  const plan = useWhole(kind === "plan" ? text : undefined);
  useEffect(() => { if (plan.rest) void plan.load(); }, [plan.rest, plan.text.length]);
  if (kind === "plan") return <div class="cli-about scroll" tabIndex={0} role="region" aria-label={t("Plan", "계획")}><Talk text={plan.text} /></div>;
  if (kind === "trust") return <>{!empty(text) && <div class="cli-io folder"><span>{t("Folder", "폴더")}</span><pre>{text!.text}</pre></div>}
    <p class="cli-note">{t("What is in the folder can run commands without asking. Go on only if you know where it comes from.", "폴더 안의 설정이 확인 없이 명령을 실행할 수 있습니다. 출처를 아는 폴더일 때만 시작하세요.")}</p></>;
  if (!empty(tool?.patch)) return <div class="cli-about scroll" tabIndex={0} role="region" aria-label={t("Changes", "바뀌는 내용")}><Diff patch={tool!.patch!} limit={60} /></div>;
  if (empty(tool?.input)) return tool?.what && tool.type !== "edit" && tool.type !== "read" ? <div class="cli-io"><span>Input</span><pre>{tool.what}</pre></div> : null;
  return <div class="cli-io scroll" tabIndex={-1}><span>Input</span><pre><Output text={tool!.input!} limit={8} /></pre></div>;
}

/** What was chosen and written in an ask that has no answer yet. The panel goes away with its tab. */
interface Begun { session: string; on: number; writing: boolean; text: string; picks: Picks; page: number }
const begunAsks = new Map<string, Begun>();
// One that was answered in the terminal leaves its text behind, and nobody can send that any more.
holdsUnsent(() => [...begunAsks.values()].some((begun) => !!begun.text.trim() &&
  Object.values(sessions.peek()).some((list) => list.some((session) => session.id === begun.session && session.status === "running" && session.state !== "done"))));

/** A value of an ask that is there again when its panel is. */
function useBegun<K extends keyof Begun>(session: string, id: string, key: K, first: Begun[K]): [Begun[K], (value: Begun[K]) => void] {
  const [value, set] = useState(() => begunAsks.get(id)?.[key] ?? first);
  return [value, (next) => {
    set(() => next);
    begunAsks.set(id, { session, on: 0, writing: false, text: "", picks: {}, page: 0, ...begunAsks.get(id), [key]: next });
    // Asks that were answered elsewhere leave theirs behind.
    if (begunAsks.size > 50) begunAsks.delete(begunAsks.keys().next().value!);
  }];
}

export function AskPanel({ session, ask, tasks, guard, answer, toTerminal }: Props) {
  const [on, setOn] = useBegun(session, ask.id, "on", 0);
  const [writing, setWriting] = useBegun(session, ask.id, "writing", false);
  const [text, setText] = useBegun(session, ask.id, "text", "");
  const [picks, setPicks] = useBegun(session, ask.id, "picks", {});
  const [page, setPage] = useBegun(session, ask.id, "page", 0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const root = useRef<HTMLElement>(null);
  const here = answersHere(ask);
  const questions = here && ask.kind === "question" ? ask.questions! : [];
  const question = questions[page];
  const choices = here && !question ? ask.choices! : [];
  const several = questions.length > 1;
  const who = askerOf(ask, tasks);
  const count = question ? question.options.length + (question.other ? 1 : 0) : here ? choices.length : 1;
  const no = noOf(choices);

  const go = (to: number) => {
    setWriting(false);
    setOn(to);
  };
  // The focus goes along when it is in here, and is never taken from elsewhere.
  const begun = useRef(false);
  useLayoutEffect(() => {
    const now = document.activeElement;
    if (!begun.current) begun.current = true;
    else if (!writing && root.current && (root.current.contains(now) || now === document.body)) root.current.querySelector<HTMLElement>(".row[tabindex='0']")?.focus({ preventScroll: true });
  }, [on, page, writing]);

  const give = async (what: Answer) => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await answer(what);
      begunAsks.delete(ask.id);
      // It stays as it is until the agent says that the ask is over, which it does soon.
      window.setTimeout(() => setBusy(false), 5000);
    } catch (e) {
      setError(messageFor(e));
      setBusy(false);
    }
  };
  const finish = (all: Picks) => {
    const answers = answersOf(questions, all);
    if (answers) void give({ answers });
  };
  /** What follows an answer to one question: the next, or with one alone the end of it. */
  const next = (all: Picks) => {
    setPicks(all);
    setWriting(false);
    if (!several) return finish(all);
    const open = nextOpen(questions, all, page);
    setOn(0);
    if (open >= 0) setPage(open);
    else requestAnimationFrame(() => root.current?.querySelector<HTMLElement>("[data-send]")?.focus());
  };
  const pickOf = (): Pick => picks[question!.id] ?? { options: [] };
  const pick = (at: number) => {
    if (busy) return;
    setOn(at);
    if (!here) return toTerminal();
    if (question) {
      const option = question.options[at];
      if (!option) {
        setText(pickOf().text ?? "");
        return setWriting(true);
      }
      if (!question.many) return next({ ...picks, [question.id]: { options: [option.id] } });
      const { options, text } = pickOf();
      setPicks({ ...picks, [question.id]: { text, options: options.includes(option.id) ? options.filter((id) => id !== option.id) : question.options.map((o) => o.id).filter((id) => id === option.id || options.includes(id)) } });
      return;
    }
    const choice = choices[at]!;
    if (choice.reply) setWriting(true);
    else void give({ choice: choice.id });
  };
  const own = () => {
    if (question) {
      const some = text.trim();
      const { options } = pickOf();
      if (!some && !options.length) return;
      if (question.many) { setPicks({ ...picks, [question.id]: { options, text: some } }); setWriting(false); return; }
      if (some) next({ ...picks, [question.id]: { options: [], text: some } });
      return;
    }
    void give({ choice: choices[on]!.id, ...(text.trim() ? { text: text.trim() } : {}) });
  };
  const leaf = (by: number) => { setPage((page + by + questions.length) % questions.length); go(0); };

  const onKey = (e: KeyboardEvent) => {
    if (e.isComposing || e.ctrlKey || e.altKey || e.metaKey) return;
    const target = e.target as HTMLElement;
    // What is written here is no answer yet, and its field knows its own keys.
    if (target.dataset.own !== undefined) return void guard.key(performance.now());
    if (["Shift", "Tab", "PageUp", "PageDown", "Home", "End"].includes(e.key)) return;
    if (!guard.key(performance.now(), e.repeat)) {
      // Only the arrows go on while a key is held.
      if (!(e.repeat && /^Arrow/.test(e.key))) { e.preventDefault(); e.stopPropagation(); return; }
    }
    const digit = /^[1-9]$/.test(e.key) ? Number(e.key) - 1 : -1;
    if (digit >= 0 && digit < count) pick(digit);
    else if (e.key === "ArrowDown") go((on + 1) % count);
    else if (e.key === "ArrowUp") go((on + count - 1) % count);
    else if (several && e.key === "ArrowRight") leaf(1);
    else if (several && e.key === "ArrowLeft") leaf(-1);
    else if (e.key === "Escape") { if (no >= 0) { setOn(no); setWriting(true); } }
    // Enter and the space bar press the button that has the focus.
    else return;
    e.preventDefault();
    e.stopPropagation();
  };
  const counts = (event: MouseEvent) => guard.click(performance.now(), event.detail === 0);
  const click = (at: number) => (event: MouseEvent) => { if (counts(event)) pick(at); };

  const title = question ? question.text : askTitle(ask);
  const ready = questions.length > 0 && questions.every((q) => isAnswered(picks[q.id]));
  const send = question && (question.many || several && ready) && <button type="button" class="btn s main" data-send disabled={busy || !ready && (!several || !isAnswered(picks[question.id]))}
    onClick={(e) => { if (counts(e)) ready ? finish(picks) : next(picks); }}>{ready || !several ? t("Send", "보내기") : t("Next", "다음")}</button>;
  return <section class="cli-pick" ref={root} data-ask={ask.id} role="group" aria-label={[who, title].filter(Boolean).join(", ")} onKeyDown={onKey}>
    {several && <div class="cli-pages" role="tablist" aria-label={t("Questions", "질문")}>
      {questions.map((q, i) => <button key={q.id} type="button" class="btn s quiet" role="tab" aria-selected={i === page} tabIndex={-1} disabled={busy} onClick={() => { setPage(i); go(0); }}>{isAnswered(picks[q.id]) && <span class="g mono" role="img" aria-label={t("Answered", "답함")}>✓</span>}{q.title || i + 1}</button>)}
      <span class="grow" />{send}</div>}
    <p>{who && <span class="id">{who}</span>}<b>{title}</b>{aboutAsk(ask) && <span class="d">{" "}{aboutAsk(ask)}</span>}</p>
    {!question && <About ask={ask} />}
    {question?.options.map((option, i) => <PickRow key={option.id} n={i + 1} on={on === i && !writing} busy={busy} checked={question.many ? pickOf().options.includes(option.id) : undefined} more={option.text} onOver={() => setOn(i)} onPick={click(i)}>{option.label}</PickRow>)}
    {question?.other && (writing ? <OwnText n={count} label={t("Your own answer", "직접 입력")} value={text} busy={busy} onInput={setText} onSend={own} onBack={() => go(count - 1)} />
      : <PickRow n={count} on={on === count - 1} busy={busy} checked={question.many ? !!pickOf().text : undefined} more={pickOf().text ?? (question.options.some((o) => o.text) ? t("Answer in your own words.", "다른 방법을 적어서 답합니다.") : undefined)} onOver={() => setOn(count - 1)} onPick={click(count - 1)}>{t("Your own answer", "직접 입력")}</PickRow>)}
    {!several && send && <div class="cli-send">{send}</div>}
    {choices.map((choice, i) => {
      const [before, strong, after] = choiceWords(choice, ask);
      if (writing && on === i) return <OwnText key={choice.id} n={i + 1} label={before} value={text} busy={busy} onInput={setText} onSend={own} onBack={() => go(i)} />;
      return <PickRow key={choice.id} n={i + 1} on={on === i && !writing} busy={busy} aside={i === no ? "Esc" : undefined} onOver={() => setOn(i)} onPick={click(i)}>{before}{strong && <b>{strong}</b>}{after}</PickRow>;
    })}
    {!here && <PickRow n={1} on busy={false} onOver={() => {}} onPick={click(0)}>{t("Answer in the terminal", "터미널에서 답하기")}</PickRow>}
    {error && <p class="r" role="alert">{error}</p>}
  </section>;
}
