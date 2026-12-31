import { computed, signal } from "@preact/signals";
import { invoke, isTauri } from "@tauri-apps/api/core";

import { t } from "./i18n.ts";
import { fitPanels } from "./layout.ts";
import { prefs } from "./preferences.ts";
import { query, report, rightOpen, rightView, type Host, type RightView } from "./store.ts";
import { load, save } from "./util.ts";
import { firstMode, viewerOf, type ViewMode } from "./viewers.ts";

export const nativeWindow = isTauri();
const windowWidth = signal(window.innerWidth);
window.addEventListener("resize", () => { windowWidth.value = window.innerWidth; });

function preference<T>(key: string, fallback: T) {
  const value = signal(load<T>(key, fallback));
  value.subscribe((next) => save(key, next));
  return value;
}

export const leftOpen = preference("leftOpen", true);
export const leftWidth = preference("leftWidth", 284);
export const rightWidth = preference("rightWidth", 324);
export const terminalHeight = preference("terminalHeight", 236);
export const splitRatio = preference("splitRatio", 0.6);
/** How much of its height the upper group has in each column. */
export const leftRows = preference("leftRows", 0.5);
export const rightRows = preference("rightRows", 0.5);
export const outlineOpen = preference("outlineOpen", true);
export const outlineHeight = preference("outlineHeight", 220);
export const projectSearch = signal(false);
const priority = signal<"left" | "right">("left");

export const panels = computed(() => fitPanels(
  windowWidth.value,
  leftOpen.value ? leftWidth.value : 0,
  rightOpen.value ? rightWidth.value : 0,
  priority.value,
));

export function toggleLeft(open = !panels.value.left): void {
  if (open) priority.value = "left";
  leftOpen.value = open;
}

export function showRight(view: RightView): void {
  priority.value = "right";
  rightView.value = view;
  rightOpen.value = true;
}

export function toggleRight(): void {
  if (panels.value.right) rightOpen.value = false;
  else showRight(rightView.value);
}

export function findProject(visible = true): void {
  if (visible) toggleLeft(true);
  else query.value = "";
  projectSearch.value = visible;
  if (visible) focusField("workspace-query");
}

export function focusField(id: string): void {
  requestAnimationFrame(() => {
    const input = document.getElementById(id) as HTMLInputElement | null;
    input?.focus();
    input?.select();
  });
}

/** How each file with a preview is shown, by document key, once the user chose. */
export const viewModes = preference<Record<string, ViewMode>>("mdModes", {});
export const isMarkdown = (path = "") => viewerOf(path)?.id === "markdown";

export function modeOf(key: string, path = ""): ViewMode {
  const viewer = viewerOf(path);
  if (!viewer) return "source";
  return (viewer.text && viewModes.value[key]) || firstMode(viewer, prefs.value.markdown);
}

export function changeMode(key: string, mode: ViewMode): void {
  if (viewModes.value[key] !== mode) viewModes.value = { ...viewModes.value, [key]: mode };
}

/** Opens a link in the user's browser. */
export function openLink(url: string): void {
  if (!/^(https?:|mailto:)/i.test(url)) return;
  const shell = (window as unknown as { __TAURI_INTERNALS__?: { invoke: (command: string, args: object) => Promise<unknown> } }).__TAURI_INTERNALS__;
  if (shell) void shell.invoke("plugin:opener|open_url", { url }).catch(() => {});
  else window.open(url, "_blank", "noopener");
}

/** Shows a folder of this computer where the system shows files, which only the app can. */
export const canShowFolder = (host: Host): boolean => nativeWindow && host.config.local;
export const showFolder = (path: string): void => void invoke("plugin:opener|reveal_item_in_dir", { paths: [path] })
  .catch(() => report(t("This folder can't be opened.", "이 폴더를 열 수 없습니다.")));

/**
 * A link in a file must never take the app's own window somewhere else,
 * whichever preview it is in and whichever button is used.
 */
export function keepWindow(event: MouseEvent): void {
  const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
  if (!link || event.defaultPrevented) return;
  event.preventDefault();
  openLink(link.getAttribute("href") ?? "");
}
