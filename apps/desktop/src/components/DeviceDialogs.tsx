// The dialogs about devices: letting one in with a link, using such a link,
// and giving one another name.

import type { DeviceLink as Link } from "@worky/protocol";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import { devices, qrPath, readLink, timeLeft } from "../lib/devices.ts";
import { t } from "../lib/i18n.ts";
import { clientOf, connectDevice, dialog, report, say, type Dialog } from "../lib/store.ts";
import { messageFor } from "../lib/validation.ts";
import { close, Frame, useModal } from "./Form.tsx";
import { Icon, StateMark } from "./Icons.tsx";

/** One line to paste a link into. The row below says what Enter does with it, or what is wrong with it. */
export function AddDevice({ hostId }: { hostId?: string }) {
  const [link, setLink] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const box = useModal(busy);
  const read = link.trim() ? readLink(link) : undefined;
  const name = read && "name" in read ? read.name : "";
  const problem = error || (read && "problem" in read ? read.problem : "");
  // A link is longer than the line. Its beginning is what people know it by.
  const line = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => { if (name && line.current) line.current.scrollLeft = 0; }, [link]);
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
  return (
    <div class="scrim" onMouseDown={(e) => { if (!busy && e.target === e.currentTarget) close(); }}>
      <div class="dialog for-link" ref={box} role="dialog" aria-modal="true" aria-label={t("Add device", "기기 추가")} tabIndex={-1}>
        <form onSubmit={(e) => { e.preventDefault(); void submit(); }}>
          <label class="link-line"><Icon name="link" size={16} color="var(--muted)" />
            <input ref={line} data-first class="mono" type="text" aria-label={t("Link", "링크")} placeholder="worky://device/…" value={link} readOnly={busy} spellcheck={false} autoComplete="off"
              aria-invalid={!!problem} onInput={(e) => { setLink(e.currentTarget.value); setError(""); }} />
          </label>
          {!!read && <div class="link-does">
            {problem ? <div class="row problem" role="alert"><Icon name="link" size={16} /><span class="cut grow">{problem}</span></div>
              : <button type="submit" class="row on" disabled={busy}>{busy ? <StateMark status="run" size={15} /> : <Icon name="server" size={16} color="var(--lilac)" />}
                <span class="cut grow">{busy ? t(`Connecting to ${name}…`, `${name}에 연결하는 중…`) : t(`Connect to ${name}`, `${name}에 연결`)}</span></button>}
          </div>}
        </form>
      </div>
    </div>
  );
}

/** A link to this computer, for as long as it is good. */
export function DeviceLink() {
  const box = useModal();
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
    <div class="scrim" onMouseDown={(e) => { if (e.target === e.currentTarget) close(); }}>
      <div class="dialog for-device" ref={box} role="dialog" aria-modal="true" aria-label={t("Connect to this computer", "이 컴퓨터에 연결")} tabIndex={-1}>
        <header><h1>{t("Connect to this computer", "이 컴퓨터에 연결")}</h1>
          <button type="button" class="ib" aria-label={t("Close", "닫기")} onClick={close}><Icon name="x" size={16} /></button></header>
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
      </div>
    </div>
  );
}

function end(link: string) {
  void clientOf("local").request("device.unlink", { link }).catch(() => {});
}

export function RenameDevice({ data }: { data: Extract<Dialog, { kind: "device-rename" }> }) {
  const [name, setName] = useState(data.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async () => {
    setBusy(true);
    try {
      await clientOf("local").request("device.rename", { deviceId: data.deviceId, side: data.side, name: name.trim() });
      close();
    } catch (e) { setError(messageFor(e)); setBusy(false); }
  };
  return <Frame title={t("Rename", "이름 바꾸기")} action={t("Rename", "바꾸기")} busy={busy} error={error} disabled={!name.trim() || name.trim() === data.name} onSubmit={() => void submit()}>
    <input data-first class="box" aria-label={t("Name", "이름")} maxLength={60} value={name} spellcheck={false} onInput={(e) => setName(e.currentTarget.value)} />
  </Frame>;
}
