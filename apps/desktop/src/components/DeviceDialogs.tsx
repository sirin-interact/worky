// The dialogs about devices: letting one in with a link, and using such a link.

import type { DeviceLink as Link } from "@worky/protocol";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import { devices, qrPath, readLink, readRelay, timeLeft } from "../lib/devices.ts";
import { t } from "../lib/i18n.ts";
import { clientOf, connectDevice, dialog, report, say } from "../lib/store.ts";
import { messageFor } from "../lib/validation.ts";
import { close, Frame, Line, type LineRow } from "./Form.tsx";
import { Icon, StateMark } from "./Icons.tsx";

/** One line to paste a link into. The row below says what Enter does with it, or what is wrong with it. */
export function AddDevice({ hostId }: { hostId?: string }) {
  const [link, setLink] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const read = link.trim() ? readLink(link) : undefined;
  const name = read && "name" in read ? read.name : "";
  const problem = error || (read && "problem" in read ? read.problem : "");
  // A link is longer than the line. Its beginning is what people know it by.
  const field = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => { if (name && field.current) field.current.scrollLeft = 0; }, [link]);
  const submit = async () => {
    if (!name || busy) return;
    setBusy(true);
    setError("");
    try {
      await connectDevice(link, hostId);
      close();
      say(t(`${name} is connected`, `${name} 기기를 연결했습니다`));
    } catch (e) {
      setError(messageFor(e));
      setBusy(false);
    }
  };
  const rows: LineRow[] = !read ? [] : problem ? [{ key: "problem", tone: "problem", icon: <Icon name="link" size={15} />, text: problem }]
    : [{ key: "connect", icon: busy ? <StateMark status="run" size={15} /> : <Icon name="server" size={15} color="var(--lilac)" />,
      text: busy ? t(`Connecting to ${name}…`, `${name}에 연결하는 중…`) : t(`Connect to ${name}`, `${name}에 연결`), onPick: () => void submit() }];
  return <Frame title={t("Add device", "기기 추가")} header={false} width={500} line busy={busy}>
    <Line field={field} label={t("Link", "링크")} placeholder="worky://device/…" mono value={link} busy={busy} bad={!!problem} icon={<Icon name="link" size={15} color={read ? "var(--sky)" : "var(--dim)"} />}
      change={(text) => { setLink(text); setError(""); }} items={rows} />
  </Frame>;
}

/** The same for the address of a relay. It is only added when it answers. */
export function AddRelay() {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const known = devices.value?.relays?.map((relay) => relay.name) ?? [];
  const read = text.includes(".") ? readRelay(text, known) : undefined;
  const name = read && "name" in read ? read.name : "";
  const problem = error || (read && "problem" in read ? read.problem : "");
  const submit = async () => {
    if (!name || busy) return;
    setBusy(true);
    setError("");
    try {
      await clientOf("local").request("device.setRelays", { relays: [...known, name] });
      close();
    } catch (e) {
      setError(messageFor(e));
      setBusy(false);
    }
  };
  const rows: LineRow[] = !read ? [] : problem ? [{ key: "problem", tone: "problem", icon: <Icon name="waypoints" size={15} />, text: problem }]
    : [{ key: "add", icon: busy ? <StateMark status="run" size={15} /> : <Icon name="waypoints" size={15} color="var(--lilac)" />,
      text: busy ? t(`Connecting to ${name}…`, `${name}에 연결하는 중…`) : t(`Add ${name}`, `${name} 추가`), onPick: () => void submit() }];
  return <Frame title={t("Add relay", "릴레이 추가")} header={false} width={500} line busy={busy}>
    <Line label={t("Address of the relay", "릴레이 주소")} placeholder="relay.example.com" mono value={text} busy={busy} bad={!!problem} icon={<Icon name="waypoints" size={15} color={read ? "var(--sky)" : "var(--dim)"} />}
      change={(next) => { setText(next); setError(""); }} items={rows} />
  </Frame>;
}

/** A link to this computer, for as long as it is good. */
export function DeviceLink() {
  const [made, setMade] = useState<Link>();
  const [error, setError] = useState("");
  const [now, setNow] = useState(Date.now());
  const [copied, setCopied] = useState(false);
  // What closing the window ends: a link that nobody can have got yet.
  const unused = useRef("");
  const make = () => {
    setError("");
    setCopied(false);
    clientOf("local").request("device.link").then((next) => {
      if (dialog.peek()?.kind !== "device-link") return end(next.link);
      unused.current = next.link;
      setNow(Date.now());
      setMade(next);
    }, (e) => setError(messageFor(e)));
  };
  useEffect(() => {
    make();
    const timer = window.setInterval(() => setNow(Date.now()), 500);
    return () => { clearInterval(timer); if (unused.current) end(unused.current); };
  }, []);
  // It can also have ended because another one was made, or the daemon started again.
  const left = made && devices.value?.linkUntil === made.expiresAt ? timeLeft(made.expiresAt, now) : "";
  const over = !!made && !left;
  const copy = () => {
    if (!made) return;
    unused.current = "";
    navigator.clipboard.writeText(made.link).then(() => { setCopied(true); window.setTimeout(() => setCopied(false), 1800); }, report);
  };
  return (
    <Frame title={t("Connect to this computer", "이 컴퓨터에 연결")} width={422} closes>
      <div class="device-link">
        <div class={over ? "qr over" : "qr"}>
          {made && <svg viewBox={`0 0 ${made.qr.length + 8} ${made.qr.length + 8}`} shape-rendering="crispEdges" role="img" aria-label={t("QR code", "QR 코드")}><path d={qrPath(made.qr)} /></svg>}
        </div>
        <div class="device-side">
          <div class="box s"><input class="mono" aria-label={t("Link", "링크")} readOnly disabled={over || !made} value={made?.link ?? ""}
            onFocus={(e) => e.currentTarget.select()} onCopy={() => { unused.current = ""; }} />
            <button type="button" data-first class="ib s" disabled={over || !made} aria-label={t("Copy the link", "링크 복사")} title={t("Copy the link", "링크 복사")} onClick={copy}><Icon name={copied ? "check" : "copy"} size={15} /></button></div>
          <span class="grow" />
          {error ? <div class="device-wait" role="alert"><span class="warned">{error}</span></div>
            : over ? <div class="device-wait" role="status"><span class="grow">{t("The link has expired", "링크가 만료되었습니다")}</span></div>
            : <div class="device-wait" role="status">{made && <StateMark status="run" size={14} />}<span class="grow">{made ? t("Waiting for the device", "기기를 기다리는 중") : ""}</span><span class="num" aria-hidden="true">{left}</span></div>}
          {(over || error) && <button type="button" class="btn s" onClick={make}><Icon name="link" size={14} />{t("New link", "새 링크 만들기")}</button>}
        </div>
      </div>
    </Frame>
  );
}

function end(link: string) {
  void clientOf("local").request("device.unlink", { link }).catch(() => {});
}
