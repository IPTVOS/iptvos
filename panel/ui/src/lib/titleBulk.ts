/** What a bulk action on titles answers. */
export interface TitleBulkResult {
  done: number; failed: number; skipped: number; errors: string[]; failed_keys?: string[];
  /** check_files, delete_files: the files, and the titles that leave (or left) with them */
  files?: number; titles_removed?: number;
}

/**
 * One action on many titles, a part at a time. A part that fails after others were done
 * does not hide them: the sum says what was done, the rest counts as failed. `left`: the
 * titles it was not done for.
 */
export async function runTitleBulk(post: (keys: string[]) => Promise<TitleBulkResult>, keys: string[], size = 500) {
  const sum = { done: 0, failed: 0, skipped: 0, errors: [] as string[], files: 0, titles_removed: 0, left: [] as string[] };
  for (let i = 0; i < keys.length; i += size) {
    let r: TitleBulkResult;
    try { r = await post(keys.slice(i, i + size)); }
    catch (e) {
      if (i === 0) throw e;
      sum.failed += keys.length - i;
      sum.errors.push((e as Error).message);
      sum.left.push(...keys.slice(i));
      break;
    }
    sum.done += r.done; sum.failed += r.failed; sum.skipped += r.skipped;
    sum.files += r.files ?? 0; sum.titles_removed += r.titles_removed ?? 0;
    for (const e of r.errors) if (!sum.errors.includes(e)) sum.errors.push(e);
    sum.left.push(...(r.failed_keys ?? []));
  }
  return sum;
}
