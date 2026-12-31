import { useCallback } from 'react';
import { useNavigate } from 'react-router';

// The lists' filters, search and page as they were last shown (this tab only).
const lastShown = new Map<string, string>();
export const rememberList = (path: string, query: string) => { lastShown.set(path, query); };

/**
 * Where an edit page goes once its form is saved or cancelled: back to the list it
 * belongs to – the same behaviour for lines, channels and every other edit page
 * (a created item may open its own page instead; a saved edit always returns).
 * `same`: the list opens as it was left, with its filters (for an edit; something new
 * might not be in the filtered list).
 */
export function useBackToList(listPath: string, same = false) {
  const nav = useNavigate();
  return useCallback(() => { const q = same ? lastShown.get(listPath) : ''; nav(q ? `${listPath}?${q}` : listPath); }, [nav, listPath, same]);
}
