// What is lost when the daemon on this computer makes room for the newer one
// that came with the app, and who has to agree to that. An update leaves the
// old one alone for as long as something runs in it.

import type { Device, RunSummary, Session } from "@worky/protocol";

import { many, t } from "./i18n.ts";

/** What goes on in a daemon, counted. */
export interface Going {
  running: number;
  asleep: number;
  /** Sessions that are over and still have what they put out. */
  ended: number;
  runs: number;
  /** Other computers that are connected to it at the moment. */
  devices: number;
}

export function goingOn(sessions: Pick<Session, "status" | "asleep" | "managed">[], runs: Pick<RunSummary, "status" | "released">[], devices: Pick<Device, "connected">[]): Going {
  // The sessions of a run go with it.
  const own = sessions.filter((session) => !session.managed);
  return {
    running: own.filter((session) => session.status === "running").length,
    asleep: own.filter((session) => session.status === "exited" && session.asleep).length,
    ended: own.filter((session) => session.status === "exited" && !session.asleep).length,
    runs: runs.filter((run) => !run.released && (run.status === "running" || run.status === "attention")).length,
    devices: devices.filter((device) => device.connected).length,
  };
}

/**
 * Whether the daemon may be stopped. Nobody is asked while nothing goes on in
 * it. What was agreed to holds for what was told: when there is more by then,
 * the question comes again.
 */
export async function mayStop(look: () => Promise<Going>, ask: (going: Going) => Promise<boolean>): Promise<boolean> {
  for (let told: Going = { running: 0, asleep: 0, ended: 0, runs: 0, devices: 0 }; ;) {
    const going = await look();
    if ((Object.keys(told) as (keyof Going)[]).every((what) => going[what] <= told[what])) return true;
    if (!await ask(going)) return false;
    told = going;
  }
}

/** What becomes of it all, for the question. */
export function consequences({ running, asleep, ended, runs, devices }: Going): string {
  return [
    running && many(running, "running session ends.", "running sessions end.", "실행 중인 세션 #개가 종료됩니다."),
    runs && many(runs, "parallel run stops.", "parallel runs stop.", "병렬 작업 #개가 중단됩니다."),
    (running || runs) && t("Conversations stay.", "대화는 남습니다."),
    ended && many(ended, "ended session loses its output.", "ended sessions lose their output.", "끝난 세션 #개의 출력이 사라집니다."),
    asleep && many(asleep, "sleeping agent wakes as usual when its tab is opened.", "sleeping agents wake as usual when their tabs are opened.", "쉬는 에이전트 #개는 전처럼 탭을 열면 깨어납니다."),
    devices && many(devices, "connected device is cut off for a moment.", "connected devices are cut off for a moment.", "연결된 기기 #대는 잠시 끊겼다가 다시 연결됩니다."),
  ].filter(Boolean).join(" ");
}
