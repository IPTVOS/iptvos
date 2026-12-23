import { useEffect } from 'react';
import { useSearchParams } from 'react-router';

/**
 * ?new=1 (the menu's "+", the command palette, the N key): opens the page's own "new" dialog once and
 * drops the parameter, so a reload or Back does not open it again. Also when the page is already open.
 */
export function useNewParam(open: () => void) {
  const [params, setParams] = useSearchParams();
  const asked = params.get('new') === '1';
  useEffect(() => {
    if (!asked) return;
    open();
    setParams((p) => { const n = new URLSearchParams(p); n.delete('new'); return n; }, { replace: true });
  }, [asked]); // eslint-disable-line react-hooks/exhaustive-deps
}
