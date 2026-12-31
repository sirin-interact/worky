// The other computers this one works with. The daemon on this machine keeps
// them, and connects to them.

import { signal } from "@preact/signals";
import type { DeviceList } from "@worky/protocol";

import { t } from "./i18n.ts";
import { fromBase64 } from "./util.ts";

/** What this machine's daemon said last, or null when it knows no devices. */
export const devices = signal<DeviceList | null>(null);

const PREFIX = "worky://device/";

/** What a pasted text is: the name of the device its link leads to, or what is wrong with it. */
export function readLink(text: string): { name: string } | { problem: string } {
  // Messengers break long lines.
  const link = text.replace(/\s+/g, "");
  if (link.startsWith("worky://team/")) return { problem: t("This is an invitation to a team", "팀 초대 링크입니다") };
  try {
    if (!link.startsWith(PREFIX)) throw Error();
    const data = JSON.parse(new TextDecoder().decode(fromBase64(link.slice(PREFIX.length).replaceAll("-", "+").replaceAll("_", "/"))));
    if (typeof data?.v !== "number" || typeof data.k !== "string" || typeof data.s !== "string") throw Error();
    if (data.v !== 1) return { problem: linkProblem("the link is from a newer Worky") };
    return { name: typeof data.n === "string" && data.n.trim() ? data.n.trim().slice(0, 60) : t("the device", "기기") };
  } catch {
    return { problem: linkProblem("this is not a link to a device") };
  }
}

/** What the daemon has against a link, in the user's words, or "". */
export function linkProblem(detail: string): string {
  if (detail.includes("this is not a link to a device")) return t("This isn't a link to a device", "기기 링크가 아닙니다");
  if (detail.includes("the link is from a newer Worky")) return t("This link needs a newer Worky", "Worky를 업데이트해야 쓸 수 있는 링크입니다");
  if (detail.includes("the link leads to this device itself")) return t("This link is this computer's own", "이 컴퓨터의 링크입니다");
  if (detail.includes("the link has been used")) return t("This link has been used", "이미 쓴 링크입니다");
  if (detail.includes("the link has ended")) return t("This link has expired", "만료된 링크입니다");
  if (detail.includes("the device does not answer")) return t("The device doesn't respond", "기기가 응답하지 않습니다");
  if (detail.includes("the device does not let this one in")) return t("The device doesn't let this computer in any more", "기기에서 이 컴퓨터를 삭제했습니다");
  if (detail.includes("the workyd of the device is too old")) return t("The device's workyd needs an update", "기기의 workyd를 업데이트해야 합니다");
  if (detail.includes("lets in as many as it can") || detail.includes("devices are the most")) return t("There are too many devices already", "등록된 기기가 너무 많습니다");
  if (detail.includes("in no network that others could reach it over")) return t("This computer isn't connected to a network", "연결된 네트워크가 없습니다");
  if (detail.includes("is not the host name of a relay")) return t("This isn't the address of a relay", "릴레이 주소가 아닙니다");
  if (detail.includes("the relay does not answer")) return t("The relay doesn't respond", "릴레이가 응답하지 않습니다");
  if (detail.includes("relays are the most")) return t(`${MOST_RELAYS} relays are the most`, `릴레이는 ${MOST_RELAYS}개까지 추가할 수 있습니다`);
  if (detail.includes("the device could not save it")) return t("The device couldn't save it", "기기에서 저장하지 못했습니다");
  return "";
}

/** The most relays that a daemon waits at. */
export const MOST_RELAYS = 4;

/** The relay that a pasted text names, or what is wrong with it. An address of a website will do. */
export function readRelay(text: string, known: readonly string[]): { name: string } | { problem: string } {
  const name = text.trim().toLowerCase().replace(/^[a-z]+:\/\//, "").replace(/\/.*$/, "").replace(/\.$/, "");
  if (name.length > 60 || !/^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(name)) return { problem: linkProblem("is not the host name of a relay") };
  return known.includes(name) ? { problem: t("This relay is already on the list", "이미 있는 릴레이입니다") } : { name };
}

/** Minutes and seconds until a time, or "" when it is over. */
export function timeLeft(until: string, now: number): string {
  const seconds = Math.ceil((Date.parse(until) - now) / 1000);
  return seconds > 0 ? `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}` : "";
}

/** The dark modules of a QR code as one path, on a grid of its rows with a margin of four. */
export function qrPath(rows: string[]): string {
  let path = "";
  rows.forEach((row, y) => {
    for (const run of row.matchAll(/1+/g)) path += `M${run.index + 4} ${y + 4}h${run[0].length}v1h-${run[0].length}z`;
  });
  return path;
}
