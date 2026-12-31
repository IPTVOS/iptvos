/** A new channel that is stored, though a later step of the same Save failed. */
export interface CreatedChannel { id: number; slug: string; type: string; servers: number[] }

/** Deleted meanwhile, or a film that is a library title by now. */
const gone = (e: unknown) => (e as { status?: number }).status === 404;

/**
 * The first step of saving a new channel. When an earlier Save stored the channel already, this one
 * changes it instead of adding it again. Its slug, type and servers are given at creation only: with other
 * ones the half-saved channel gives way to a new one.
 */
export async function createOnce<T extends { id: number }>(done: { current: CreatedChannel | null }, want: Omit<CreatedChannel, 'id'>,
  step: { create: () => Promise<T>; change: (id: number) => Promise<T>; remove: (id: number) => Promise<unknown> }): Promise<{ saved: T; resumed: boolean }> {
  const before = done.current;
  if (before) {
    try {
      if (before.slug === want.slug && before.type === want.type && before.servers.join() === want.servers.join()) return { saved: await step.change(before.id), resumed: true };
      await step.remove(before.id);
    } catch (e) { if (!gone(e)) throw e; }
    done.current = null;
  }
  const saved = await step.create();
  done.current = { id: saved.id, ...want };
  return { saved, resumed: false };
}
