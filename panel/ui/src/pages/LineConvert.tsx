import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { User } from '../lib/types';
import { Alert, Button, Checkbox, Field, Input, Modal, errorMessage, useToast } from '../components/ui';

// A line becomes a MAG line, or a MAG line a line with a user name and a
// password. The panel says first what stops working and whether it can be
// done; the line itself stays (package, expiry, bouquets, owner, history).

type Plan = {
  to: 'mag' | 'line'; stops: ('login' | 'connections' | 'box')[]; connections: [number, number]; sessions: number;
  refused: string; message: string; confirm_package: boolean;
};

/** May the menu offer the change? The panel decides the rest and says why not. */
export const canConvert = (u: User) => u.kind === 'line' || u.kind === 'mag';

export function ConvertLineModal({ line, onClose, onDone }: { line: User; onClose: () => void; onDone: (u: User) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const to = line.kind === 'mag' ? 'line' : 'mag';
  const plan = useQuery({ queryKey: ['line-convert', line.id, to], queryFn: () => api<Plan>('GET', `/api/admin/lines/${line.id}/convert?to=${to}`), staleTime: 0, gcTime: 0 });
  const [mac, setMac] = useState('');
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const p = plan.data;
  const n = (c: number) => (c === 0 ? '∞' : String(c));
  const submit = async () => {
    if (to === 'mag' && !mac.trim()) { setError(t('admin.mag_need_mac')); return; }
    setBusy(true);
    setError(null);
    try {
      const r = await api<{ line: User; sessions_ended: number }>('POST', `/api/admin/lines/${line.id}/convert`, { to, mac: mac.trim(), confirm_package: confirmed });
      toast(t(to === 'mag' ? 'admin.convert_done_mag' : 'admin.convert_done_line'));
      void qc.invalidateQueries({ queryKey: ['users'] });
      onDone(r.line);
    } catch (e) { setError(errorMessage(e)); } finally { setBusy(false); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={() => { void submit(); }} title={t(to === 'mag' ? 'admin.convert_to_mag' : 'admin.convert_to_line')}
      description={t('admin.convert_keeps')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="danger" loading={busy} disabled={!p || !!p.refused || (p.confirm_package && !confirmed)}>{t(to === 'mag' ? 'admin.convert_to_mag' : 'admin.convert_to_line')}</Button></>}>
      <div className="space-y-4">
        {plan.isLoading && <p className="text-[13px] text-muted" role="status">{t('ui.loading')}</p>}
        {plan.error && <Alert tone="danger">{errorMessage(plan.error)}</Alert>}
        {error && <Alert tone="danger">{error}</Alert>}
        {p?.refused && <Alert tone="danger" title={t('admin.convert_refused')}>{p.message}</Alert>}
        {p && !p.refused && (
          <>
            <Alert tone="warning" title={t('admin.convert_stops')}>
              <ul className="mt-1 list-disc space-y-0.5 pl-4">
                {p.stops.includes('login') && <li>{t('admin.convert_stop_login')}</li>}
                {p.stops.includes('connections') && <li>{t('admin.convert_stop_connections', { from: n(p.connections[0]) })}</li>}
                {p.stops.includes('box') && <li>{t('admin.convert_stop_box')}</li>}
                <li>{p.sessions > 0 ? t('admin.convert_sessions', { n: p.sessions }) : t('admin.convert_sessions_none')}</li>
              </ul>
            </Alert>
            {to === 'mag' ? (
              <Field label={t('admin.stb_macs')} required hint={t('admin.stb_macs_hint')}>
                {(id) => <Input id={id} value={mac} onChange={(e) => setMac(e.target.value.trim())} placeholder="00:1A:79:12:34:56" autoComplete="off" className="font-mono text-[13px]" />}
              </Field>
            ) : (
              <p className="text-[13px] text-muted">{t('admin.convert_line_login', { n: n(p.connections[1]) })}</p>
            )}
            {p.confirm_package && (
              <Alert tone="warning">
                <p className="mb-2">{t(to === 'mag' ? 'admin.convert_package_line_only' : 'admin.convert_package_mag_only')}</p>
                <Checkbox checked={confirmed} onChange={setConfirmed} label={t('admin.convert_package_confirm')} />
              </Alert>
            )}
            <p className="text-[13px] text-muted">{t('admin.convert_no_money')}</p>
          </>
        )}
      </div>
    </Modal>
  );
}
