import { useCallback } from 'react';
import { useNavigate } from 'react-router';

/**
 * Where an edit page goes once its form is saved or cancelled: back to the list it
 * belongs to – the same behaviour for lines, channels and every other edit page
 * (a created item may open its own page instead; a saved edit always returns).
 */
export function useBackToList(listPath: string) {
  const nav = useNavigate();
  return useCallback(() => nav(listPath), [nav, listPath]);
}
