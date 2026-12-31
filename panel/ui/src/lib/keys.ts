/**
 * Escape in a field with a list: an open list closes, and only it (a dialog around it stays open); with the
 * list closed the key goes on, so it closes the dialog.
 */
export function escapeList(e: { preventDefault(): void; stopPropagation(): void }, open: boolean, close: () => void): void {
  if (open) { e.preventDefault(); e.stopPropagation(); }
  close();
}

/** The player's shortcuts leave a key alone where it means something else: in a field, a dialog, an open menu. */
export const keyIsTaken = (el: Pick<Element, 'closest'>): boolean =>
  !!el.closest('input, textarea, select, [contenteditable=true], [role=dialog], [role=menu]');
