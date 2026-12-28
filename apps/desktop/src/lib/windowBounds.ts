// Persist logical distances from the monitor's usable origin. Device pixels
// change when a laptop docks, a display disappears, or Windows scaling changes.
export interface WindowBounds {
  monitor: string | null;
  x: number;
  y: number;
  width: number;
  height: number;
  maximized: boolean;
}
interface Display {
  name: string | null;
  scaleFactor: number;
  workArea: { position: { x: number; y: number }; size: { width: number; height: number } };
}
export function fitWindow(saved: WindowBounds | null, display: Display, frame = { width: 0, height: 0 }) {
  const { position, size } = display.workArea;
  const scale = display.scaleFactor || 1;
  const valid = saved && [saved.x, saved.y, saved.width, saved.height].every(Number.isFinite) ? saved : null;
  const width = Math.min(Math.max(1, size.width - frame.width), Math.round(Math.max(720, valid?.width ?? 1440) * scale));
  const height = Math.min(Math.max(1, size.height - frame.height), Math.round(Math.max(480, valid?.height ?? 900) * scale));
  const offset = (d: number, free: number) => Math.round(Math.max(0, Math.min(free,
    valid && valid.monitor === display.name ? d * scale : free / 2)));
  return {
    width, height,
    x: position.x + offset(valid?.x ?? 0, size.width - width - frame.width),
    y: position.y + offset(valid?.y ?? 0, size.height - height - frame.height),
    maximized: valid?.maximized === true,
  };
}
