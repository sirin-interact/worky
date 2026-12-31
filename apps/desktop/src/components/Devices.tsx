// The devices this app works with, and those that may work with this one.

import type { Device, DeviceRelay, DeviceSide } from "@worky/protocol";

import { devices, MOST_RELAYS } from "../lib/devices.ts";
import { many, t } from "../lib/i18n.ts";
import { disconnect } from "../lib/operations.ts";
import { ask, clientOf, connectionDetail, dialog, hosts, needsLink, now, OS_LABEL, projects, reconnectHost, report, sessions, supports, type Host } from "../lib/store.ts";
import { newerDaemon, release } from "../lib/updates.ts";
import { ago, older } from "../lib/util.ts";
import { version } from "../../package.json";
import { hostName } from "./Form.tsx";
import { Icon } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";
import { named, NameField, renaming } from "./Rename.tsx";
import { Row, Section } from "./SettingControls.tsx";
import { DaemonButton } from "./Update.tsx";

const connected = (relayed = false) => relayed ? t("Connected through a relay", "릴레이로 연결됨") : t("Connected", "연결됨");

const nameOf = (id: string, side: DeviceSide) => side + ":" + id;

function DeviceName({ id, side, name }: { id: string; side: DeviceSide; name: string }) {
  return <NameField id={nameOf(id, side)} value={name} maxLength={60} save={(next) => clientOf("local").request("device.rename", { deviceId: id, side, name: next })} />;
}

function Known({ host }: { host: Host }) {
  const { config, ready } = host;
  const trying = host.state === "connecting" && !host.detail;
  const running = sessions.value[config.id]?.filter((s) => s.status === "running").length ?? 0;
  // The one here comes with the app, so what counts for it is what the app has.
  const newest = config.local ? newerDaemon.value : release.value?.version ?? version;
  const facts = ready ? [OS_LABEL[host.os], many(projects.value[config.id]?.length ?? 0, "project", "projects", "프로젝트 #개"), running > 0 && many(running, "session", "sessions", "세션 #개"),
    older(host.version, newest) && t(`${newest} is out`, `${newest} 업데이트 있음`)]
    : [host.detail ? connectionDetail(host) : t("No response", "응답 없음"), host.lastOpen && t(`last seen ${ago(new Date(host.lastOpen).toISOString(), now.value)}`, `마지막 연결 ${ago(new Date(host.lastOpen).toISOString(), now.value)}`)];
  const relayed = devices.value?.known.some((device) => device.id === config.device && device.relayed);
  const old = ready && !supports(host, config.local ? "device.list" : "project.inspect");
  return <Row icon={<Icon name={!ready && !trying ? "monitor-off" : config.local ? "laptop" : "server"} size={18} color={!ready ? "var(--dim)" : config.local ? "var(--sky)" : "var(--lilac)"} />}
    title={config.device && renaming.value === nameOf(config.device, "known") ? <DeviceName id={config.device} side="known" name={config.label} /> : hostName(host)} detail={facts.filter(Boolean).join(" · ")}>
    {ready && config.local && newerDaemon.value ? <DaemonButton />
      : ready ? <span class={old ? "state-text warned" : "state-text good"} title={old ? `workyd ${host.version}` : undefined}>{old ? t("Needs an update", "업데이트 필요") : connected(relayed)}</span>
      : trying ? <span class="state-text">{t("Connecting…", "연결 중…")}</span>
      : <button type="button" class="btn line s" onClick={() => reconnectHost(config.id)}>{needsLink(host) ? t("Connect with a link", "링크로 연결") : t("Reconnect", "다시 연결")}</button>}
    <button type="button" class="ib" {...named(nameOf(config.device ?? "", "known"))} aria-label={t(`${hostName(host)} menu`, `${hostName(host)} 메뉴`)} title={t("More", "더 보기")} onClick={(e) => openMenu(e.currentTarget, [
      needsLink(host)
        ? { label: t("Connect with a link", "링크로 연결"), icon: <Icon name="link" size={15} />, onPick: () => reconnectHost(config.id) }
        : { label: t("Reconnect", "다시 연결"), icon: <Icon name="rotate-cw" size={15} />, onPick: () => reconnectHost(config.id) },
      ...(config.device ? [{ label: t("Rename", "이름 바꾸기"), icon: <Icon name="pencil" size={15} />, onPick: () => (renaming.value = nameOf(config.device!, "known")) }] : []),
      ...(config.local ? [] : [
        null,
        { label: t("Remove", "삭제"), icon: <Icon name="trash-2" size={15} />, onPick: () => void disconnect(host) },
      ]),
    ])}><Icon name="ellipsis" /></button>
  </Row>;
}

/** A device that may come in here, whether it is connected or not. */
function Guest({ device }: { device: Device }) {
  const remove = async () => {
    if (!await ask(t(`Lock out ${device.name}?`, `${device.name} 기기의 접속을 막을까요?`), t("Lock out", "접속 막기"), device.connected ? t("It is disconnected now.", "지금 연결된 창도 바로 끊깁니다.") : "")) return;
    await clientOf("local").request("device.remove", { deviceId: device.id, side: "allowed" }).catch(report);
  };
  const facts = [device.os && OS_LABEL[device.os], device.connected ? connected(device.relayed) : t(`last connected ${ago(device.seenAt, now.value)}`, `마지막 연결 ${ago(device.seenAt, now.value)}`)];
  return <Row title={renaming.value === nameOf(device.id, "allowed") ? <DeviceName id={device.id} side="allowed" name={device.name} /> : device.name} detail={facts.filter(Boolean).join(" · ")} icon={<Icon name="laptop" size={18} color="var(--muted)" />}>
    <button type="button" class="ib" {...named(nameOf(device.id, "allowed"))} aria-label={t(`${device.name} menu`, `${device.name} 메뉴`)} title={t("More", "더 보기")} onClick={(e) => openMenu(e.currentTarget, [
      { label: t("Rename", "이름 바꾸기"), icon: <Icon name="pencil" size={15} />, onPick: () => (renaming.value = nameOf(device.id, "allowed")) },
      null,
      { label: t("Lock out", "접속 막기"), icon: <Icon name="unplug" size={15} />, onPick: () => void remove() },
    ])}><Icon name="ellipsis" /></button>
  </Row>;
}

/** A server where this computer waits for those that are in no network with it. */
function Relay({ relay: { name, state }, set }: { relay: DeviceRelay; set?: boolean }) {
  const remove = async () => {
    if (!await ask(t(`Remove ${name}?`, `${name} 릴레이를 삭제할까요?`), t("Remove", "삭제"), t("Devices that have no other way here can't connect any more.", "이 릴레이로만 연결할 수 있는 기기는 더 이상 들어올 수 없습니다."))) return;
    const others = devices.peek()?.relays?.map((relay) => relay.name).filter((other) => other !== name) ?? [];
    await clientOf("local").request("device.setRelays", { relays: others }).catch(report);
  };
  return <Row title={name} icon={<Icon name="waypoints" size={18} color={state === "connected" ? "var(--lilac)" : "var(--dim)"} />}>
    {state !== "idle" && <span class={state === "connected" ? "state-text good" : "state-text"}>{state === "connected" ? connected() : t("Connecting…", "연결 중…")}</span>}
    {!set && <button type="button" class="ib" aria-label={t(`Remove ${name}`, `${name} 삭제`)} title={t("Remove", "삭제")} onClick={() => void remove()}><Icon name="x" /></button>}
  </Row>;
}

export function Devices() {
  const allowed = devices.value?.allowed;
  const { relays, relaysSet } = devices.value ?? {};
  return <>
    <Section title={t("Devices", "등록된 기기")} action={<button type="button" class="btn s" onClick={() => (dialog.value = { kind: "host" })}><Icon name="plus" size={14} />{t("Add device", "기기 추가")}</button>}>
      {hosts.value.map((h) => <Known key={h.config.id} host={h} />)}
    </Section>
    {allowed && <Section title={t("Devices that may come in here", "이 컴퓨터에 들어올 수 있는 기기")} action={<button type="button" class="btn s" onClick={() => (dialog.value = { kind: "device-link" })}><Icon name="link" size={14} />{t("Create link", "링크 만들기")}</button>}>
      {allowed.map((d) => <Guest key={d.id} device={d} />)}
      {!allowed.length && <Row title={<span class="none">{t("None", "없음")}</span>} />}
    </Section>}
    {relays && <Section title={t("Relays", "릴레이")} action={!relaysSet && <button type="button" class="btn s" disabled={relays.length >= MOST_RELAYS}
      title={t("A server that connects computers that are in no network with each other", "서로 다른 네트워크에 있는 컴퓨터를 이어 주는 서버")} onClick={() => (dialog.value = { kind: "relay" })}><Icon name="plus" size={14} />{t("Add relay", "릴레이 추가")}</button>}>
      {relays.map((relay) => <Relay key={relay.name} relay={relay} set={relaysSet} />)}
      {!relays.length && <Row title={<span class="none">{t("None", "없음")}</span>} />}
    </Section>}
  </>;
}
