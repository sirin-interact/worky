// Signing in to an agent. It signs in by itself, in a terminal and the browser.
// The window has what somebody needs of that: the address, and a place for the
// code. When these cannot be read, it shows the terminal.

import type { Session } from "@worky/protocol";
import { lazy, Suspense } from "preact/compat";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { accountName, findAccount, forgetLimits } from "../lib/accounts.ts";
import { LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { readSignIn } from "../lib/signIn.ts";
import { clientOf, hostOf, report, say, sessions, type Dialog, type Host } from "../lib/store.ts";
import { openLink } from "../lib/ui.ts";
import { close, Foot, Frame } from "./Form.tsx";
import { Icon, StateMark } from "./Icons.tsx";

const TerminalView = lazy(async () => ({ default: (await import("./TerminalView.tsx")).TerminalView }));

/** Wide enough for an address to stay on one line. */
const SIZE = { cols: 1000, rows: 30 };
/** The most that is kept of what the agent says. */
const KEPT = 64 * 1024;
/** How long to wait for an address: until this long after the last word, and never longer than that in all. */
const QUIET = 5000, LONGEST = 15000;

/** What a session prints, and a way to type into it, without a terminal. */
function useWords(host: Host | undefined, session: Session | undefined, on: boolean) {
  const [words, setWords] = useState("");
  const channel = useRef(-1);
  const id = on ? session?.id : undefined;
  useEffect(() => {
    if (!host || !id) return;
    const client = clientOf(host.config.id);
    const decoder = new TextDecoder();
    let over = false, kept = "";
    setWords("");
    client.attach({ sessionId: id, backlog: KEPT }, (frame) => {
      if (over) return;
      if (frame.type === "reset") kept = "";
      if (frame.type === "output" || frame.type === "state") setWords(kept = (kept + decoder.decode(frame.payload, { stream: true })).slice(-KEPT));
    }).then((result) => {
      if (over) return client.detach(result.channel);
      channel.current = result.channel;
    }, () => {});
    return () => {
      over = true;
      if (channel.current >= 0) client.detach(channel.current);
      channel.current = -1;
    };
  }, [host?.clientId, id]);
  const type = (text: string) => { if (host && channel.current >= 0) clientOf(host.config.id).input(channel.current, new TextEncoder().encode(text)); };
  return { words, type };
}

export function SignIn({ data }: { data: Extract<Dialog, { kind: "sign-in" }> }) {
  const { hostId, account } = data;
  const host = hostOf(hostId);
  const [sessionId, setSession] = useState("");
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [terminal, setTerminal] = useState(false);
  const [code, setCode] = useState("");
  // How often a code had been asked for when the last one was sent.
  const [tried, setTried] = useState(0);
  const session = sessions.value[hostId]?.find((s) => s.id === sessionId);
  const now = findAccount(hostId, account.id) ?? account;
  const kept = useRef(!data.fresh);
  const again = useRef<HTMLButtonElement>(null);
  const field = useRef<HTMLInputElement>(null);
  /** Settles once the program is gone, and with it the account's last use. */
  const ending = useRef<Promise<unknown>>(Promise.resolve());

  useEffect(() => {
    let over = false;
    setError("");
    setTerminal(false);
    setCode("");
    setTried(0);
    const client = clientOf(hostId);
    const opened = client.request("session.create", {
      cwd: host?.home ?? "", ...SIZE, command: account.signIn, account: account.id, name: t("Sign in", "로그인"),
    }).then(({ session }) => { if (!over) setSession(session.id); return session.id; });
    opened.catch((e) => { if (!over) { report(e); close(); } });
    return () => {
      over = true;
      setSession("");
      ending.current = opened.then(async (sessionId) => {
        // It may be about to end by itself, with somebody signed in.
        const left = () => sessions.peek()[hostId]?.find((s) => s.id === sessionId);
        for (let i = 0; i < 15 && left()?.status === "running"; i++) await new Promise((resolve) => setTimeout(resolve, 100));
        if (left()?.exitCode === 0) kept.current = true;
        await client.request("session.close", { sessionId });
      }).catch(() => {});
    };
  }, [attempt]);

  // The program says how it went, and then the daemon asks the agent.
  const ended = session?.status === "exited";
  const fine = ended && session.exitCode === 0;
  const failed = () => setError(t("Signing in didn't work.", "로그인하지 못했습니다."));
  useEffect(() => {
    if (!ended) return;
    if (fine) kept.current = true;
    // Whoever was signed in before is still what is known.
    if (fine && account.state === "signed_in") {
      forgetLimits(hostId, account.id);
      close();
      say(t("Signed in", "로그인했습니다"));
      return;
    }
    if (fine && now.state === "signed_in") {
      close();
      say(t(`Signed in to ${accountName(now)}`, `${accountName(now)} 계정에 로그인했습니다`));
      return;
    }
    if (!fine) return failed();
    const timer = window.setTimeout(failed, 40000);
    return () => clearTimeout(timer);
  }, [ended, fine, now.state]);

  // The daemon can lose the session, when it is ended itself.
  useEffect(() => {
    if (!sessionId || session) return;
    const timer = window.setTimeout(failed, 3000);
    return () => clearTimeout(timer);
  }, [sessionId, !session]);
  useEffect(() => { if (error) again.current?.focus(); }, [error]);

  // One that was only just made and never signed in to is not worth keeping.
  useEffect(() => () => {
    if (!kept.current) void ending.current.then(() => clientOf(hostId).request("account.remove", { accountId: account.id })).catch(() => {});
  }, []);

  const { words, type } = useWords(host, session, !terminal);
  const { address, codes } = useMemo(() => readSignIn(words), [words]);
  useEffect(() => {
    if (terminal || address || ended || !session) return;
    const timer = window.setTimeout(() => setTerminal(true), words ? QUIET : LONGEST);
    return () => clearTimeout(timer);
  }, [terminal, address, ended, !session, words]);
  useEffect(() => { if (codes) field.current?.focus(); }, [codes > 0]);
  const sending = tried > 0 && codes <= tried && !error;
  const wrong = tried > 0 && codes > tried && !ended;
  const send = () => {
    const text = code.trim();
    if (!text || sending || ended) return;
    setTried(codes);
    setCode("");
    type(text + "\r");
  };

  const title = t(`Sign in to ${LAUNCHERS.find((l) => l.id === account.agent)!.label}`, `${LAUNCHERS.find((l) => l.id === account.agent)!.label} 로그인`);
  const retry = <button type="button" ref={again} class="btn quiet flush" onClick={() => setAttempt(attempt + 1)}><Icon name="rotate-cw" size={14} />{t("Try again", "다시 시도")}</button>;
  if (terminal) return <Frame title={title} width={780}>
    {/* The terminal would keep the keys that lead out of the dialog. */}
    <div class="sign-in" onKeyDownCapture={(e) => {
      if (e.key !== "Escape" && e.key !== "Tab") return;
      e.stopPropagation();
      if (e.key === "Escape") { e.preventDefault(); close(); }
    }}>{host && session && <Suspense fallback={null}><TerminalView key={session.id} host={host} session={session} /></Suspense>}</div>
    <Foot error={error}>{error ? retry : fine && <span class="aside">{t("Checking…", "확인 중…")}</span>}</Foot>
  </Frame>;
  return <Frame title={title} width={400} onSubmit={send}>
    <div class="fields">
      {!error && <div class="waiting" role="status"><StateMark status="run" size={14} /><span class="grow">{ended || sending ? t("Checking…", "확인 중…") : address ? t("Sign in in the browser", "브라우저에서 로그인해 주세요") : t("Starting…", "시작하는 중…")}</span></div>}
      {!!address && !error && <div class="box"><input class="mono" aria-label={t("Address", "주소")} readOnly value={address} onFocus={(e) => e.currentTarget.select()} />
        <button type="button" class="ib s" aria-label={t("Copy the address", "주소 복사")} title={t("Copy the address", "주소 복사")} onClick={() => void navigator.clipboard.writeText(address).then(() => say(t("Address copied", "주소를 복사했습니다")), report)}><Icon name="copy" size={14} /></button>
        <button type="button" class="ib s" aria-label={t("Open the browser again", "브라우저 다시 열기")} title={t("Open the browser again", "브라우저 다시 열기")} onClick={() => openLink(address)}><Icon name="arrow-right" size={14} /></button></div>}
      {codes > 0 && !error && <input ref={field} type="text" class="box mono" aria-label={t("Code", "코드")} placeholder={t("Paste the code you get", "코드가 나오면 붙여 넣기")} value={code} disabled={sending || ended} spellcheck={false} autoComplete="off" onInput={(e) => setCode(e.currentTarget.value)} />}
      {wrong && <p class="wrong" role="alert">{t("That code wasn't accepted", "코드가 맞지 않습니다")}</p>}
    </div>
    <Foot action={codes > 0 && !error ? t("Confirm", "확인") : undefined} disabled={!code.trim() || sending || ended} error={error}>
      {error ? retry : <button type="button" class="btn quiet flush" disabled={!session || ended} onClick={() => setTerminal(true)}>{t("Show the terminal", "터미널로 보기")}</button>}
    </Foot>
  </Frame>;
}
