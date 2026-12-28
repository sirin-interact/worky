import { availableMonitors, currentMonitor, PhysicalSize, PhysicalPosition, type Window } from "@tauri-apps/api/window";
import { prefs } from "./preferences.ts";
import { load, save } from "./util.ts";
import { fitWindow, type WindowBounds } from "./windowBounds.ts";

const storageKey = "windowBounds";

export async function restoreWindow(app: Window) {
  const saved = prefs.peek().rememberWindow ? load<WindowBounds | null>(storageKey, null) : null;
  const [monitors, current, outer, inner] = await Promise.all([
    availableMonitors(), currentMonitor(), app.outerSize(), app.innerSize(),
  ]);
  const display = (saved?.monitor && monitors.find((m) => m.name === saved.monitor)) || current || monitors[0];
  if (!display) return;
  const target = fitWindow(saved, display, {
    width: Math.max(0, outer.width - inner.width),
    height: Math.max(0, outer.height - inner.height),
  });
  if (!saved && target.width === inner.width && target.height === inner.height) return;
  await app.setPosition(new PhysicalPosition(target.x, target.y));
  await app.setSize(new PhysicalSize(target.width, target.height));
  if (target.maximized && !(await app.isMaximized())) await app.toggleMaximize();
}

export async function rememberWindow(app: Window) {
  if (!prefs.peek().rememberWindow || await app.isMinimized()) return;
  const current = await currentMonitor();
  if (!current) return;
  const { name, scaleFactor: scale, workArea } = current;
  if (await app.isMaximized()) {
    const last = load<WindowBounds | null>(storageKey, null);
    save(storageKey, { ...(last ?? { x: 0, y: 0, width: 1440, height: 900 }), monitor: name, maximized: true });
    return;
  }
  const [pos, size] = await Promise.all([app.outerPosition(), app.innerSize()]);
  if (!size.width || !size.height) return;
  save(storageKey, {
    monitor: name, x: (pos.x - workArea.position.x) / scale, y: (pos.y - workArea.position.y) / scale,
    width: size.width / scale, height: size.height / scale, maximized: false,
  });
}
