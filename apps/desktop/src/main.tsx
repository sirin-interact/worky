import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/shell.css";
import "./styles/content.css";
import "./styles/windows.css";
import "./styles/settings.css";
import "./styles/team.css";
import "./styles/devices.css";
import "./styles/agent.css";

import { effect } from "@preact/signals";
import { render } from "preact";
import { lazy, Suspense } from "preact/compat";

import { WindowControls } from "./components/Chrome.tsx";
import { DialogLayer } from "./components/Dialogs.tsx";
import { Icon } from "./components/Icons.tsx";
import { MenuLayer } from "./components/Menu.tsx";
import { PopoverLayer } from "./components/Popover.tsx";
import { RightPanel } from "./components/RightPanel.tsx";
import { Sidebar } from "./components/Sidebar.tsx";
import { closeTab, openReview, toggleTerminal, Workbench } from "./components/Workbench.tsx";
import { docKey, saveAll, saveDoc, unsavedKeys } from "./lib/docs.ts";
import { lang, t } from "./lib/i18n.ts";
import { PANES, paneOf } from "./lib/layout.ts";
import { closeSettings, openSettings, settings } from "./lib/preferences.ts";
import { current, dialog, frontTab, groups, nextWaiting, notice, panes, prune, sessions, showTab, start } from "./lib/store.ts";
import { openTeam } from "./lib/teams.ts";
import { findProject, focusField, keepWindow, nativeWindow, panels, showRight, toggleLeft, toggleRight } from "./lib/ui.ts";
import { anyUnsent } from "./lib/unsent.ts";
import { watchReleases } from "./lib/updates.ts";

const TeamView = lazy(async () => ({ default: (await import("./components/TeamView.tsx")).TeamView }));
const Settings = lazy(async () => ({ default: (await import("./components/Settings.tsx")).Settings }));

function Notice() {
  const shown = notice.value;
  if (!shown) return null;
  return (
    <div class={shown.failed ? "notice failed" : "notice"} role={shown.failed ? "alert" : "status"}>
      <Icon name={shown.failed ? "triangle-alert" : "circle-check"} size={17} /><span class="grow">{shown.text}{shown.code && <code class="mono">{shown.code}</code>}</span>
      <button type="button" class="ib s" aria-label={t("Close", "알림 닫기")} onClick={() => (notice.value = null)}><Icon name="x" size={14} /></button>
    </div>
  );
}

function App() {
  return (
    <div class={nativeWindow ? "app native" : "app"}>
      <div class="window">
        {settings.value ? <Suspense fallback={null}><Settings /></Suspense> : <>
          {!!panels.value.left && <Sidebar />}
          {openTeam.value ? <Suspense fallback={<main class="workbench" />}><TeamView key={openTeam.value.teamId} at={openTeam.value} /></Suspense> : <Workbench />}
          {!openTeam.value && !!current.value && !!panels.value.right && <RightPanel />}
        </>}
      </div>
      <WindowControls />
      <DialogLayer />
      <PopoverLayer />
      <MenuLayer />
      <Notice />
    </div>
  );
}

// In a browser these keys load the page again. Here that would only take away
// what is open, and what was written and not saved. The browser's own menu can
// still do it, so it is asked about there.
if (nativeWindow) {
  window.addEventListener("keydown", (event) => {
    if (event.code === "F5" || event.code === "KeyR" && (event.ctrlKey || event.metaKey) && !event.altKey) event.preventDefault();
  }, true);
  window.addEventListener("beforeunload", (event) => { if (unsavedKeys().length || anyUnsent()) event.preventDefault(); });
}

// Leave shell shortcuts and composing input to the focused editor.
window.addEventListener("keydown", (event) => {
  if (event.defaultPrevented || event.isComposing || dialog.peek()) return;
  const mod = event.ctrlKey || event.metaKey;
  const key = event.code;
  if (settings.peek() && (key === "Escape" || (mod && key === "KeyW"))) {
    event.preventDefault();
    closeSettings();
    return;
  }
  if (key === "F7" && !mod && !event.altKey && !settings.peek() && !openTeam.peek() && current.peek()) {
    const ws = current.peek()!;
    event.preventDefault();
    if (frontTab.peek()?.kind !== "review") openReview(ws);
    else void import("./components/Review.tsx").then(({ stepReview }) => stepReview(ws, event.shiftKey ? -1 : 1));
    return;
  }
  if (!mod) return;
  if (key === "Comma" && !event.shiftKey && !event.altKey) {
    event.preventDefault();
    if (!event.repeat) settings.peek() ? closeSettings() : openSettings();
    return;
  }
  if (settings.peek()) return;
  const ws = openTeam.peek() ? null : current.peek();
  const front = frontTab.peek();
  const target = event.target as HTMLElement;
  if (key === "Backquote" && ws) {
    if (!event.repeat) void toggleTerminal(ws, event.shiftKey);
  } else if (key === "KeyJ" && event.shiftKey && !event.altKey) nextWaiting();
  else if (event.altKey && key === "KeyB") toggleRight();
  else if (event.altKey || target.closest(".xterm")) return;
  else if (key === "KeyO" && !event.shiftKey) dialog.value = { kind: "project" };
  else if (key === "KeyN" && event.shiftKey) dialog.value = groups.peek().length ? { kind: "workspace" } : { kind: "project" };
  else if (key === "KeyB" && !event.shiftKey) toggleLeft();
  else if (key === "KeyK" && !event.shiftKey) findProject();
  else if (key === "KeyP" && !event.shiftKey && ws) {
    showRight("files");
    focusField("file-query");
  } else if (key === "KeyF" && event.shiftKey && ws) {
    showRight("search");
    focusField("content-query");
  } else if (key === "KeyG" && event.shiftKey && ws) showRight("git");
  else if (key === "KeyT" && !event.shiftKey && ws) {
    const pane = front && paneOf(panes.peek().groups, front.id);
    const button = pane && document.querySelector<HTMLButtonElement>(`.group.${pane} .tab-add`);
    (button || document.querySelector<HTMLButtonElement>(".group.main .tab-add"))?.click();
  } else if (key === "KeyW" && !event.shiftKey && ws && front) {
    if (!event.repeat) void closeTab(ws, front);
  } else if (key === "KeyS" && event.shiftKey) {
    if (!event.repeat) void saveAll();
  } else if (key === "KeyS" && !event.shiftKey && ws && front?.path) {
    void saveDoc(docKey(ws.hostId, front.path));
  } else if (key === "Tab" && ws && front) {
    const { groups } = panes.peek();
    const list = PANES.flatMap((pane) => groups[pane]);
    const index = list.findIndex((tab) => tab.id === front.id);
    showTab(ws, list[(index + list.length + (event.shiftKey ? -1 : 1)) % list.length].id);
  } else return;
  event.preventDefault();
});

// A file that is dropped where nothing takes it would be opened in place of the app.
for (const name of ["dragover", "drop"] as const) window.addEventListener(name, (event) => {
  if (event.defaultPrevented || !event.dataTransfer?.types.includes("Files")) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = "none";
});

window.addEventListener("click", keepWindow);
window.addEventListener("auxclick", keepWindow);

// The browser's own menu has nothing to offer here, except where text is
// being edited.
window.addEventListener("contextmenu", (event) => {
  const target = event.target as HTMLElement;
  if (!target.closest("input, textarea, .cm-content, .xterm, .md-body, .diff, .viewer, .cli-flow, .cli-pick")) event.preventDefault();
});

effect(() => {
  // Read, so this runs again whenever the sessions change.
  void sessions.value;
  prune();
});

effect(() => { document.documentElement.lang = lang.value; });

// The terminal measures its font once, so the fonts are loaded first.
const fonts = Promise.all([
  document.fonts.load("14px 'Worky Mono'"),
  document.fonts.load("500 14px 'Worky Mono'"),
  document.fonts.load("14px 'Worky Mono'", "가"),
  document.fonts.load("500 14px 'Worky Mono'", "가"),
  document.fonts.load("14px 'Worky Sans'"),
]).catch(() => undefined);

void Promise.race([fonts, new Promise((resolve) => setTimeout(resolve, 1500))]).then(() => {
  render(<App />, document.getElementById("app")!);
  void start();
  watchReleases();
});
