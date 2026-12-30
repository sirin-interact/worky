// Newer releases of this app. There are only some for Windows.

import { Channel, invoke } from "@tauri-apps/api/core";
import { signal } from "@preact/signals";

import { confirmSave, unsavedKeys } from "./docs.ts";
import { t } from "./i18n.ts";
import { prefs } from "./preferences.ts";
import { ask, report, say } from "./store.ts";
import { nativeWindow, openLink } from "./ui.ts";
import { anyUnsent } from "./unsent.ts";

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
