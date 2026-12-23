import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import 'altcha';
import { Loader2, ShieldCheck, TriangleAlert } from 'lucide-react';
import { hasWebCrypto, solveChallenge, type Challenge } from '../lib/altchaSolve';
import { useI18n } from '../lib/i18n';

export interface AltchaHandle {
  /** A solution counts once: call after every submit, a new one is solved right away. */
  reset: () => void;
}

/**
 * ALTCHA on public forms: the browser solves a small proof-of-work puzzle
 * (no third party, no cookies). `onChange` gets the solution for the
 * X-Altcha header, null while there is none, '' when ALTCHA is switched off.
 */
export const Altcha = forwardRef<AltchaHandle, { onChange: (payload: string | null) => void }>(function Altcha({ onChange }, ref) {
  const { t } = useI18n();
  const el = useRef<HTMLElement & { reset?: () => void; verify?: () => Promise<void> }>(null);
  const cb = useRef(onChange);
  cb.current = onChange;
  const cfg = useQuery({
    queryKey: ['altcha-config'], staleTime: 5 * 60_000,
    queryFn: () => fetch('/api/altcha/config').then((r) => r.json() as Promise<{ enabled: boolean }>),
  });
  const enabled = cfg.data?.enabled;
  const [plain] = useState(() => !hasWebCrypto()); // http://<ip>: the widget cannot run, see lib/altchaSolve
  const [round, setRound] = useState(0);
  useEffect(() => { if (enabled === false) cb.current(''); }, [enabled]);
  useEffect(() => {
    const w = el.current;
    if (!w) return;
    const on = (e: Event) => {
      const d = (e as CustomEvent<{ state: string; payload?: string }>).detail;
      cb.current(d.state === 'verified' && d.payload ? d.payload : null);
    };
    w.addEventListener('statechange', on);
    return () => w.removeEventListener('statechange', on);
  }, [enabled]);
  useImperativeHandle(ref, () => ({
    reset: () => {
      if (plain) { cb.current(null); setRound((r) => r + 1); return; }
      if (!el.current?.reset) return;
      cb.current(null);
      el.current.reset();
      void el.current.verify?.();
    },
  }), [plain]);
  if (!enabled) return null;
  if (plain) return <PlainAltcha key={round} onChange={(v) => cb.current(v)} />;
  const strings = JSON.stringify({
    label: t('ui.altcha_label'), verified: t('ui.altcha_verified'), verifying: t('ui.altcha_verifying'), waitAlert: t('ui.altcha_verifying'),
    error: t('ui.altcha_error'), expired: t('ui.altcha_expired'), verificationRequired: t('ui.altcha_required'), loading: t('ui.altcha_loading'),
    footer: t('ui.altcha_footer'), ariaLinkLabel: 'ALTCHA',
  });
  return (
    <div className="altcha-box relative">
      <altcha-widget ref={el} challengeurl="/api/altcha" auto="onload" hidelogo hidefooter strings={strings} />
      <span className="pointer-events-none absolute top-1/2 right-3 flex -translate-y-1/2 items-center gap-1 text-[11px] text-muted">
        <ShieldCheck className="size-3.5" />{t('ui.altcha_footer')}
      </span>
    </div>
  );
});

/** A form's ALTCHA: the widget to render, the solution for the request, reset after each submit. */
export function useAltcha() {
  const [value, setValue] = useState<string | null>(null);
  const ref = useRef<AltchaHandle>(null);
  return { value, ready: value !== null, widget: <Altcha ref={ref} onChange={setValue} />, reset: () => ref.current?.reset() };
}

/** The puzzle solved in plain JavaScript, for pages without Web Crypto (plain http on an IP address). */
function PlainAltcha({ onChange }: { onChange: (payload: string | null) => void }) {
  const { t } = useI18n();
  const [state, setState] = useState<'verifying' | 'verified' | 'error'>('verifying');
  const [attempt, setAttempt] = useState(0);
  const cb = useRef(onChange);
  cb.current = onChange;
  useEffect(() => {
    const ac = new AbortController();
    (async () => {
      try {
        const r = await fetch('/api/altcha', { cache: 'no-store', signal: ac.signal });
        if (!r.ok) throw new Error(String(r.status));
        const payload = await solveChallenge((await r.json()) as Challenge, ac.signal);
        if (ac.signal.aborted) return;
        if (!payload) throw new Error('no solution');
        setState('verified');
        cb.current(payload);
      } catch {
        if (!ac.signal.aborted) { setState('error'); cb.current(null); }
      }
    })();
    return () => ac.abort();
  }, [attempt]);
  return (
    <div className="altcha-box relative flex items-center gap-2 rounded-lg border border-border px-3 py-3 text-sm" role="status" aria-live="polite">
      {state === 'verifying' && <><Loader2 className="size-4 animate-spin text-muted" />{t('ui.altcha_verifying')}</>}
      {state === 'verified' && <><ShieldCheck className="size-4 text-success" />{t('ui.altcha_verified')}</>}
      {state === 'error' && (
        <button type="button" className="flex items-center gap-2 text-left" onClick={() => { setState('verifying'); setAttempt((a) => a + 1); }}>
          <TriangleAlert className="size-4 text-danger" />{t('ui.altcha_error')}
        </button>
      )}
      <span className="pointer-events-none absolute top-1/2 right-3 flex -translate-y-1/2 items-center gap-1 text-[11px] text-muted">
        <ShieldCheck className="size-3.5" />{t('ui.altcha_footer')}
      </span>
    </div>
  );
}
