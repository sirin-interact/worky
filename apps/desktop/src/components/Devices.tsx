// The devices this app works with, and which networks may reach this one.

import type { NetworkResult } from "@worky/protocol";
import { useEffect, useState } from "preact/hooks";

import { many, t } from "../lib/i18n.ts";
import { disconnect } from "../lib/operations.ts";
import { clientOf, connectionDetail, dialog, hosts, now, OS_LABEL, projects, reconnectHost, report, sessions, supports, type Host } from "../lib/store.ts";
import { ago } from "../lib/util.ts";
import { hostName } from "./Form.tsx";
import { Icon, type IconName } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";
import { Copy, Row, Section, Switch } from "./SettingControls.tsx";

/** An address the way people write it: without what is the same for all. */
const short = (url: string) => url.replace(/^wss?:\/\//, "").replace(/\/v1\/ws$/, "");

function Device({ host }: { host: Host }) {
  const { config, ready } = host;
  const trying = host.state === "connecting" && !host.detail;
  const running = sessions.value[config.id]?.filter((s) => s.status === "running").length ?? 0;
  const facts = ready ? [OS_LABEL[host.os], !config.local && short(config.url), many(projects.value[config.id]?.length ?? 0, "project", "projects", "프로젝트 #개"), running > 0 && many(running, "session", "sessions", "세션 #개")]
    : [host.detail ? connectionDetail(host) : t("No response", "응답 없음"), host.lastOpen && t(`last seen ${ago(new Date(host.lastOpen).toISOString(), now.value)}`, `마지막 연결 ${ago(new Date(host.lastOpen).toISOString(), now.value)}`)];
  const old = ready && !supports(host, "project.inspect");
  return <Row icon={<Icon name={!ready && !trying ? "monitor-off" : config.local ? "laptop" : "server"} size={18} color={!ready ? "var(--dim)" : config.local ? "var(--sky)" : "var(--lilac)"} />}
    title={hostName(host)} detail={facts.filter(Boolean).join(" · ")}>
    {ready ? <span class={old ? "state-text warned" : "state-text good"} title={old ? `workyd ${host.version}` : undefined}>{old ? t("Needs an update", "업데이트 필요") : t("Connected", "연결됨")}</span>
      : trying ? <span class="state-text">{t("Connecting…", "연결 중…")}</span>
      : <button type="button" class="btn line s" onClick={() => reconnectHost(config.id)}>{t("Reconnect", "다시 연결")}</button>}
    <button type="button" class="ib" aria-label={t(`${hostName(host)} menu`, `${hostName(host)} 메뉴`)} title={t("More", "더 보기")} onClick={(e) => openMenu(e.currentTarget, [
      { label: t("Copy address", "주소 복사"), icon: <Icon name="copy" size={15} />, onPick: () => void navigator.clipboard.writeText(short(config.url)).catch(report) },
      { label: t("Reconnect", "다시 연결"), icon: <Icon name="rotate-cw" size={15} />, onPick: () => reconnectHost(config.id) },
      ...(config.local ? [] : [
        { label: t("Edit connection", "연결 정보 수정"), icon: <Icon name="pencil" size={15} />, onPick: () => (dialog.value = { kind: "host" as const, hostId: config.id }) },
        null,
        { label: t("Remove", "삭제"), icon: <Icon name="trash-2" size={15} />, danger: true, onPick: () => void disconnect(host) },
      ]),
    ])}><Icon name="ellipsis" /></button>
  </Row>;
}

/** Which of this computer's networks other devices can reach it on. */
function Sharing({ host }: { host: Host }) {
  const [net, setNet] = useState<NetworkResult>();
  const [busy, setBusy] = useState("");
  const id = host.config.id;
  useEffect(() => {
    let live = true;
    // A network can come and go while this is on screen.
    const read = () => void clientOf(id).request("network.list").then((result) => { if (live) setNet(result); }).catch(() => {});
    read();
    const timer = window.setInterval(read, 5000);
    return () => { live = false; clearInterval(timer); };
  }, [id, host.clientId]);
  // An older workyd does not know the question.
  if (!net) return null;
  const share = async (name: string, on: boolean) => {
    setBusy(name);
    const interfaces = net.interfaces.filter((i) => (i.id === name ? on : i.shared && !i.fixed)).map((i) => i.id);
    try { setNet(await clientOf(id).request("network.share", { interfaces })); }
    catch (error) { report(error); }
    finally { setBusy(""); }
  };
  // The one people can read, where there are several.
  const address = (list: string[]) => list.find((a) => !a.includes(":")) ?? list[0] ?? "";
  const open = net.interfaces.filter((i) => i.shared && !i.error).map((i) => address(i.addresses)).filter(Boolean).map((a) => (a.includes(":") ? `[${a}]` : a) + ":" + net.port);
  const icon = (name: string, safe: boolean): IconName => (safe ? "shield-check" : /wi-?fi|wlan|wlp|airport|무선/i.test(name) ? "wifi" : "ethernet-port");
  return <Section title={t("Access from other devices", "다른 기기에서 접속 허용")} note={open.length ? t("Anyone with the token can reach this computer.", "토큰이 있으면 누구나 이 컴퓨터에 접속할 수 있습니다.") : undefined}>
    {net.interfaces.map((i) => <Row key={i.id} title={i.name} icon={<Icon name={icon(i.name, i.tailscale)} size={18} color={i.tailscale && i.addresses.length ? "var(--mint)" : "var(--muted)"} />}
      detail={i.error ? <span class="warned">{i.error}</span> : i.addresses.length ? `${address(i.addresses)} · ${i.tailscale ? t("Encrypted", "암호화됨") : t("Not encrypted", "암호화되지 않음")}` : t("Not connected", "연결되지 않음")}>
      <Switch label={t(`Share on ${i.name}`, `${i.name} 접속 허용`)} value={i.shared} disabled={i.fixed || !!busy} title={i.fixed ? t("Set when workyd was started", "workyd를 시작할 때 지정됨") : undefined} onChange={(on) => void share(i.id, on)} />
    </Row>)}
    {!net.interfaces.length && <Row title={t("No networks", "연결된 네트워크 없음")} />}
    {!!open.length && <div class="setting-row"><code class="mono grow cut" title={open.join("\n")}>{open.join("  ")}</code>
      <Copy text={open[0]!} label={t("Copy address", "주소 복사")} /><Copy icon="key-round" text={host.config.token} label={t("Copy token", "토큰 복사")} /></div>}
  </Section>;
}

export function Devices() {
  const local = hosts.value.find((h) => h.config.local && h.ready);
  return <>
    <Section title={t("Devices", "등록된 기기")} action={<button type="button" class="btn s" onClick={() => (dialog.value = { kind: "host" })}><Icon name="plus" size={14} />{t("Add device", "기기 추가")}</button>}>
      {hosts.value.map((h) => <Device key={h.config.id} host={h} />)}
    </Section>
    {local && <Sharing key={local.clientId} host={local} />}
  </>;
}
