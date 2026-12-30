// Text that was written and not sent yet. It is only kept in the window, so
// whatever is about to end that asks first.

const places = new Set<string>();

export function markUnsent(place: string, unsent: boolean): void {
  if (unsent) places.add(place);
  else places.delete(place);
}

export const anyUnsent = (): boolean => places.size > 0;
