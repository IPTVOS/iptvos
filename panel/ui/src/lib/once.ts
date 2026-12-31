/** Runs one call at a time: a further one while the first is on its way does nothing (Ctrl+S pressed twice). */
export function oneAtATime() {
  let running = false;
  return async (fn: () => Promise<void>): Promise<void> => {
    if (running) return;
    running = true;
    try { await fn(); } finally { running = false; }
  };
}
