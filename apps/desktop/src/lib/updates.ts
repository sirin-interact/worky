// Newer releases of this app, which there are only for Windows, and the daemon
// that comes with it.

import { Channel, invoke } from "@tauri-apps/api/core";
import { computed, signal } from "@preact/signals";
import type { RunSummary } from "@worky/protocol";

import { version } from "../../package.json";
import { confirmSave, unsavedKeys } from "./docs.ts";
import { t } from "./i18n.ts";
import { consequences, goingOn, mayStop, type Going } from "./ownDaemon.ts";
import { prefs } from "./preferences.ts";
import { ask, clientOf, dialog, hosts, report, retryLocal, say } from "./store.ts";
import { nativeWindow, openLink } from "./ui.ts";
import { anyUnsent } from "./unsent.ts";
import { load, older, save } from "./util.ts";

export interface Release {
  version: string;
  /** Whether this app was installed. A portable one can't replace itself. */
  installed: boolean;
  /** Whether all of it is here, so that only a restart is missing. */
  ready: boolean;
}

export const canUpdate = nativeWindow && import.meta.env.PROD && navigator.userAgent.includes("Windows");
export const release = signal<Release | null>(null);
/** How much of it is here, in percent, while it is on its way. */
export const arriving = signal<number | null>(null);

async function look(): Promise<void> {
  if (arriving.peek() === null) release.value = await invoke<Release | null>("check_update");
}

/** Looks now and then, without a word when that fails: there may be no network. */
export function watchReleases(): void {
  if (nativeWindow && import.meta.env.PROD) followDaemon();
  if (!canUpdate) return;
  const quietly = () => { if (prefs.peek().checkUpdates) void look().catch(() => {}); };
  window.setTimeout(quietly, 5000);
  window.setInterval(quietly, 4 * 60 * 60 * 1000);
}

export async function askForRelease(): Promise<void> {
  try {
    await look();
    if (!release.peek()) say(t("This is the newest version", "최신 버전입니다"));
  } catch {
    report(t("Couldn't look for updates. Check the network.", "업데이트를 확인하지 못했습니다. 네트워크를 확인하세요."));
  }
}

/**
 * Gets the release first and restarts at the next press. It takes a while to
 * arrive, and what is being written then must not go away with the window.
 */
export async function update(): Promise<void> {
  const found = release.peek();
  if (!found || arriving.peek() !== null) return;
  if (!found.installed) return openLink("https://github.com/sirin-interact/worky/releases/latest");
  if (found.ready) {
    if (anyUnsent() && !await ask(t("Restart without sending what you wrote?", "작성 중인 글을 두고 다시 시작할까요?"), t("Restart", "다시 시작"),
      t("Messages that were not sent and commit messages are lost.", "보내지 않은 메시지와 커밋 메시지는 사라집니다."), true)) return;
    if (!await confirmSave(unsavedKeys(), true)) return;
    await invoke("install_update").catch(() => report(t("The update couldn't be started. Try again.", "업데이트를 시작하지 못했습니다. 다시 시도하세요.")));
    return;
  }
  arriving.value = 0;
  const progress = new Channel<number>();
  progress.onmessage = (percent) => { if (arriving.peek() !== null) arriving.value = percent; };
  try {
    await invoke("download_update", { progress });
    release.value = { ...found, ready: true };
  } catch {
    report(t("The update couldn't be downloaded. Try again.", "업데이트를 받지 못했습니다. 다시 시도하세요."));
  } finally {
    arriving.value = null;
  }
}

// ---- The daemon ----

/** The version of the daemon that came with this app, while an older one runs here. */
export const newerDaemon = signal("");
/** One replacement for each time the app is open. A second one would not help either. */
let replaced = false;
let announce = false;

/** Looks at the daemon each time it is connected. Nothing of this window is under way in it then. */
function followDaemon(): void {
  computed(() => hosts.value.find((host) => host.config.local && host.ready)?.clientId ?? "")
    .subscribe((connection) => { if (connection) void renewDaemon().catch(() => {}); });
}

/**
 * Has the daemon that came with this app take the place of an older one. That
 * goes unsaid while nothing runs in the old one. Otherwise the user is asked,
 * once for each version, or when they want it themselves.
 */
export async function renewDaemon(wanted = false): Promise<void> {
  const client = clientOf("local");
  const { hello } = client;
  const running = hello?.daemon.version ?? "";
  // It has the version of the app, so mostly there is no need to ask for it.
  const brought = older(running, version) ? await invoke<string | null>("brought_daemon") : null;
  newerDaemon.value = brought && older(running, brought) ? brought : "";
  if (!newerDaemon.value && announce) say(t("workyd was updated", "workyd를 업데이트했습니다"));
  announce = false;
  if (!newerDaemon.value || replaced && !wanted) return;

  const look = async (): Promise<Going> => {
    // Another daemon can have answered while the question was open.
    if (client !== clientOf("local") || client.hello !== hello) throw Error("connected again");
    const can = hello?.capabilities ?? [];
    const { sessions } = await client.request("session.list");
    const runs: RunSummary[] = [];
    for (let before: number | undefined, more = can.includes("orchestration.v1"); more; more = !!before) {
      const page = await client.request("run.list", { before, openOnly: true });
      runs.push(...page.runs);
      before = page.next;
    }
    return goingOn(sessions, runs, can.includes("device.list") ? (await client.request("device.list")).allowed : []);
  };
  let asked = false;
  const agree = async (going: Going): Promise<boolean> => {
    if (!wanted && !asked && (dialog.peek() || load("daemonAsked", "") === brought)) return false;
    save("daemonAsked", brought);
    asked = true;
    return ask(t("Restart workyd in its new version?", "workyd를 새 버전으로 다시 시작할까요?"), t("Restart", "다시 시작"), consequences(going), going.running + going.runs > 0);
  };
  if (!await mayStop(look, agree)) return;
  replaced = true;
  announce = wanted || asked;
  await retryLocal(() => invoke("stop_daemon"));
}
