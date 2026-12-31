import { getCurrentWindow } from "@tauri-apps/api/window";
import { useEffect, useRef, useState } from "preact/hooks";
import { confirmSave, unsavedKeys } from "../lib/docs.ts";
import { ask, dialog, report, say } from "../lib/store.ts";
import { nativeWindow } from "../lib/ui.ts";
import { anyUnsent } from "../lib/unsent.ts";
import { debounce } from "../lib/util.ts";
import { rememberWindow, restoreWindow } from "../lib/windowState.ts";
import { t } from "../lib/i18n.ts";
import { Icon } from "./Icons.tsx";

export function WindowControls() {
  const [maximized, setMaximized] = useState(false);
  useEffect(() => {
    if (!nativeWindow) return;
    const app = getCurrentWindow();
    let ready = false;
    const capture = debounce(() => void rememberWindow(app).catch(report), 240);
    const update = () => {
      void app.isMaximized().then(setMaximized).catch(report);
      if (ready) capture();
    };
    void restoreWindow(app).catch(report).finally(() => {
      ready = true;
      update();
    });
    const resize = app.onResized(update);
    const move = app.onMoved(() => { if (ready) capture(); });
    const close = app.onCloseRequested(async (event) => {
      if (!unsavedKeys().length && !anyUnsent()) return;
      event.preventDefault();
      if (dialog.peek()) return say(t("Close what is open first.", "열려 있는 창을 먼저 닫으세요."));
      if (anyUnsent() && !await ask(t("Close without sending what you wrote?", "작성 중인 글을 두고 창을 닫을까요?"), t("Close", "닫기"),
        t("Messages that were not sent and commit messages are lost.", "보내지 않은 메시지와 커밋 메시지는 사라집니다."), true)) return;
      if (await confirmSave(unsavedKeys(), true)) {
        // Whoever has said so is not asked again by the page.
        window.addEventListener("beforeunload", (event) => event.stopImmediatePropagation(), true);
        void app.destroy().catch(report);
      }
    });
    return () => {
      capture.cancel();
      for (const dispose of [resize, move, close]) void dispose.then((off) => off());
    };
  }, []);
  if (!nativeWindow) return null;
  const win = getCurrentWindow();
  return (
    <div class="window-controls">
      <button type="button" class="ib" aria-label={t("Minimize", "최소화")} onClick={() => void win.minimize().catch(report)}><Icon name="minus" size={15} /></button>
      <button type="button" class="ib" aria-label={maximized ? t("Restore", "이전 크기로") : t("Maximize", "최대화")} onClick={() => void win.toggleMaximize().catch(report)}>
        <Icon name={maximized ? "copy" : "square"} size={maximized ? 13 : 12} />
      </button>
      <button type="button" class="ib close" aria-label={t("Close window", "창 닫기")} onClick={() => void win.close().catch(report)}><Icon name="x" /></button>
    </div>
  );
}

interface ResizeProps {
  label: string;
  vertical?: boolean;
  value: number;
  min: number;
  max: number;
  reset: number;
  reverse?: boolean;
  change: (size: number) => void;
}

/** A narrow draggable border, also usable with the arrow keys. */
export function ResizeHandle({ label, vertical, value, min, max, reset, reverse, change }: ResizeProps) {
  const start = useRef({ at: 0, value: 0 });
  const sign = reverse ? -1 : 1;
  const set = (size: number) => change(Math.round(Math.max(min, Math.min(max, size))));
  const axis = (event: PointerEvent) => vertical ? event.clientY : event.clientX;
  return (
    <div role="separator" aria-label={label} aria-orientation={vertical ? "horizontal" : "vertical"}
      aria-valuenow={Math.round(value)} aria-valuemin={min} aria-valuemax={max} tabIndex={0}
      class={"resize-handle" + (vertical ? " vertical" : "") + (reverse ? " reverse" : "")}
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        event.preventDefault();
        start.current = { at: axis(event), value };
        event.currentTarget.setPointerCapture(event.pointerId);
      }}
      onPointerMove={(event) => {
        if (event.currentTarget.hasPointerCapture(event.pointerId)) set(start.current.value + sign * (axis(event) - start.current.at));
      }}
      onDblClick={() => set(reset)}
      onKeyDown={(event) => {
        const delta = event.key === (vertical ? "ArrowUp" : "ArrowLeft") ? -1 :
          event.key === (vertical ? "ArrowDown" : "ArrowRight") ? 1 : 0;
        if (!delta) return;
        event.preventDefault();
        set(value + delta * sign * 12);
      }} />
  );
}
