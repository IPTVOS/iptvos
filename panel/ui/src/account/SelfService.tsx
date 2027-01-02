import { track } from '../lib/track';
import { useEffect, useState, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Gift, KeyRound, Languages, Lock, MonitorPlay, PlugZap, RotateCcw, Settings2, Smartphone, Wand2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { LANGUAGES } from '../lib/languages';
import { Alert, Button, Card, CardBody, CardHeader, Field, Input, Segmented, Select, Switch, buttonClass, useConfirm, useToast } from '../components/ui';
import { AccessView } from './AccountPage';
import type { Access, AgeLockInfo, LineDetail } from './types';

// SelfService: what customers change on their line without a ticket.
export function SelfService({ base, me }: { base: string; me: LineDetail }) {
  const { t } = useI18n();
  const toast = useToast();
  const confirm = useConfirm();
  const qc = useQueryClient();
  const [own, setOwn] = useState('');
  const ask = (title: string, confirmLabel: string) => confirm({ title, confirmLabel, cancelLabel: t('account.cancel'), danger: true });
  const [mac, setMac] = useState('');
  const [fresh, setFresh] = useState<Access | null>(null);
  const done = (a?: Access) => {
    if (a) setFresh(a);
    qc.invalidateQueries({ queryKey: ['account-line-access', base] });
    qc.invalidateQueries({ queryKey: ['account-line', base.split('/').pop()] });
  };
  const password = useMutation({
    mutationFn: (pw: string) => api<{ password: string; access?: Access }>('POST', `${base}/password`, { password: pw }),
    onSuccess: (r) => { setOwn(''); done(r.access); toast(t('account.self_pw_done')); },
  });
  const kick = useMutation({
    mutationFn: () => api('POST', `${base}/disconnect`),
    onSuccess: () => { done(); toast(t('account.self_kick_done')); },
  });
  const device = useMutation({
    mutationFn: () => api<{ access?: Access }>('PUT', `${base}/device`, { mac }),
    onSuccess: (r) => { setMac(''); done(r.access); toast(t('account.self_device_done')); },
  });
  const reset = useMutation({
    mutationFn: () => api<{ access?: Access }>('POST', `${base}/device/reset`),
    onSuccess: (r) => { done(r.access); toast(t('account.self_reset_done')); },
  });
  // the content language: the provider's until the customer chooses one
  const [vodLang, setVodLang] = useState(me.vod_language ?? '');
  useEffect(() => setVodLang(me.vod_language ?? ''), [me.vod_language]);
  const language = useMutation({
    mutationFn: () => api('PUT', `${base}/language`, { vod_language: vodLang }),
    onSuccess: () => { done(); toast(t('account.self_lang_done')); },
  });
  const err = (password.error || kick.error || device.error || reset.error || language.error) as Error | null;
  const submitPw = async (e: FormEvent) => {
    e.preventDefault();
    if (await ask(t('account.self_pw_confirm'), t(own ? 'account.self_pw_set' : 'account.self_pw_generate'))) password.mutate(own);
  };
  const submitMac = async (e: FormEvent) => {
    e.preventDefault();
    if (await ask(t('account.self_device_confirm'), t('account.self_device_set'))) device.mutate();
  };
  return (
    <Card>
      <CardHeader icon={<Settings2 />} accent="violet" title={t('account.self_title')} description={t('account.self_sub')} />
      <CardBody className="space-y-5">
        {err && <Alert tone="danger">{err.message}</Alert>}
        {fresh && (
          <Alert tone="success" title={t('account.self_new_access')}>
            <div className="mt-3"><AccessView a={fresh} /></div>
          </Alert>
        )}
        {me.kind !== 'mag' && (
          <form className="space-y-3" onSubmit={submitPw}>
            <div className="text-sm font-medium text-text">{t('account.self_pw')}</div>
            <p className="text-[13px] text-muted">{t('account.self_pw_desc')}</p>
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-48 flex-1">
                <Field label={t('account.self_pw_own')} hint={t('account.self_pw_hint')}>
                  {(id) => <Input id={id} value={own} onChange={(e) => setOwn(e.target.value)} minLength={8} maxLength={64} autoComplete="new-password" />}
                </Field>
              </div>
              <Button type="submit" icon={own ? <KeyRound /> : <Wand2 />} loading={password.isPending}>
                {t(own ? 'account.self_pw_set' : 'account.self_pw_generate')}
              </Button>
            </div>
          </form>
        )}
        {me.kind === 'mag' && (
          <form className="space-y-3" onSubmit={submitMac}>
            <div className="text-sm font-medium text-text">{t('account.self_device')}</div>
            <p className="text-[13px] text-muted">{t('account.self_device_desc')}</p>
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-48 flex-1">
                <Field label={t('account.self_new_mac')}>
                  {(id) => <Input id={id} value={mac} onChange={(e) => setMac(e.target.value)} placeholder="00:1A:79:12:34:56" className="font-mono" required />}
                </Field>
              </div>
              <Button type="submit" icon={<MonitorPlay />} loading={device.isPending}>{t('account.self_device_set')}</Button>
            </div>
            <div className="flex flex-wrap items-center gap-2 border-t border-border pt-3">
              <Button variant="ghost" size="sm" icon={<RotateCcw />} loading={reset.isPending}
                onClick={async () => { if (await ask(t('account.self_reset_confirm'), t('account.self_reset'))) reset.mutate(); }}>{t('account.self_reset')}</Button>
              <span className="text-xs text-muted">{t('account.self_reset_desc')}</span>
            </div>
          </form>
        )}
        {me.kind !== 'restream' && me.vod_listing === 'work' && (
          <form className="space-y-3 border-t border-border pt-4" onSubmit={(e) => { e.preventDefault(); language.mutate(); }}>
            <div className="text-sm font-medium text-text">{t('account.self_lang')}</div>
            <p className="text-[13px] text-muted">{t('account.self_lang_desc')}</p>
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-48 flex-1">
                <Field label={t('ui.language')}>
                  {(id) => (
                    <Select id={id} value={vodLang} onChange={(e) => setVodLang(e.target.value)}>
                      <option value="">{t('account.self_lang_provider')}</option>
                      {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
                    </Select>
                  )}
                </Field>
              </div>
              <Button type="submit" icon={<Languages />} loading={language.isPending} disabled={vodLang === (me.vod_language ?? '')}>{t('account.self_lang_save')}</Button>
            </div>
          </form>
        )}
        {me.age_lock && <AgeLock key={JSON.stringify(me.age_lock)} base={base} lock={me.age_lock} onDone={() => done()} />}
        <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
          <Button variant="ghost" size="sm" icon={<PlugZap />} loading={kick.isPending}
            onClick={async () => { if (await ask(t('account.self_kick_confirm'), t('account.self_kick'))) kick.mutate(); }}>{t('account.self_kick')}</Button>
          <span className="text-xs text-muted">{t('account.self_kick_desc')}</span>
        </div>
      </CardBody>
    </Card>
  );
}

/** The age lock of the line: from which age its players ask for the PIN, and the PIN itself. */
function AgeLock({ base, lock, onDone }: { base: string; lock: AgeLockInfo; onDone: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [age, setAge] = useState(lock.age_pin);
  const [unrated, setUnrated] = useState(lock.age_unrated);
  const [leaveOut, setLeaveOut] = useState(lock.age_leave_out);
  const [pin, setPin] = useState('');
  const [newPin, setNewPin] = useState('');
  const digits = (v: string) => v.replace(/[^0-9]/g, '').slice(0, 8);
  const save = useMutation({
    mutationFn: () => api('PUT', `${base}/age-lock`, { age_pin: age, age_unrated: age > 0 && unrated, age_leave_out: age > 0 && leaveOut, pin, new_pin: newPin }),
    onSuccess: () => { setPin(''); setNewPin(''); onDone(); toast(t('account.age_saved')); },
  });
  const changed = age !== lock.age_pin || (age > 0 && (unrated !== lock.age_unrated || leaveOut !== lock.age_leave_out)) || newPin !== '';
  const ready = changed && (lock.pin_set ? pin.length >= 4 : age === 0 || newPin.length >= 4) && (newPin === '' || newPin.length >= 4);
  return (
    <form className="space-y-3 border-t border-border pt-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      <div className="text-sm font-medium text-text">{t('account.age_title')}</div>
      <p className="text-[13px] text-muted">{t('account.age_desc')}</p>
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      <Field label={t('account.age_from')}>
        {(id) => (
          <Select id={id} value={age} onChange={(e) => setAge(Number(e.target.value))}>
            <option value={0}>{t('account.age_off')}</option>
            {[...new Set([6, 12, 16, 18, age])].filter((n) => n > 0).sort((a, b) => a - b).map((n) => <option key={n} value={n}>{t('account.age_from_n', { n })}</option>)}
          </Select>
        )}
      </Field>
      {age > 0 && <>
        <Switch checked={unrated} onChange={setUnrated} label={t('account.age_unrated')} description={t('account.age_unrated_desc')} />
        <Switch checked={leaveOut} onChange={setLeaveOut} label={t('account.age_leave_out')} description={t('account.age_leave_out_desc')} />
        {lock.box_pin_default && <Alert tone="warning">{t('account.age_box_pin')}</Alert>}
      </>}
      <div className="flex flex-wrap items-end gap-2">
        {lock.pin_set && (
          <div className="min-w-32 flex-1">
            <Field label={t('account.age_pin_current')}>
              {(id) => <Input id={id} type="password" inputMode="numeric" autoComplete="off" className="font-mono tracking-widest" value={pin} onChange={(e) => setPin(digits(e.target.value))} />}
            </Field>
          </div>
        )}
        <div className="min-w-32 flex-1">
          <Field label={t(lock.pin_set ? 'account.age_pin_new' : 'account.age_pin_choose')}>
            {(id) => <Input id={id} type="password" inputMode="numeric" autoComplete="off" className="font-mono tracking-widest" value={newPin} onChange={(e) => setNewPin(digits(e.target.value))} />}
          </Field>
        </div>
        <Button type="submit" icon={<Lock />} loading={save.isPending} disabled={!ready}>{t('account.age_save')}</Button>
      </div>
      <p className="text-xs text-muted">{t('account.age_pin_hint')}</p>
    </form>
  );
}

export interface TrialInfo { id?: number; name: string; days: number; hours?: number | null; max_connections: number; /** a package for one kind of line only */ line_kinds?: 'all' | 'line' | 'mag' }

// TrialCard: the customer's one free trial line in the shop. A storefront
// may offer several trial packages: the customer picks one of them.
export function TrialCard({ trials, verified, signedIn, signup }: { trials: TrialInfo[]; verified: boolean; signedIn: boolean; signup: boolean }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const qc = useQueryClient();
  const [chosen, setKind] = useState<'line' | 'mag'>('line');
  const [mac, setMac] = useState('');
  const [picked, setPicked] = useState(trials[0]?.id ?? 0);
  const trial = trials.find((x) => x.id === picked) ?? trials[0];
  // a trial package for one kind of line offers no choice of device
  const only = trial.line_kinds === 'line' || trial.line_kinds === 'mag' ? trial.line_kinds : null;
  const kind = only ?? chosen;
  const length = (x: TrialInfo) => (x.hours ? t('account.sf_trial_hours', { n: x.hours }) : t('account.n_days', { n: x.days }));
  const start = useMutation({
    mutationFn: () => api<{ line_id: number; access: Access }>('POST', '/api/shop/trial', { kind, mac, ...(trial.id ? { package_id: trial.id } : {}) }),
    onSuccess: (r) => {
      track('trial', { item: kind });
      qc.invalidateQueries({ queryKey: ['account-session'] });
      qc.invalidateQueries({ queryKey: ['account-lines'] });
      nav(`/account/lines/${r.line_id}`);
    },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); start.mutate(); };
  return (
    <Card>
      <CardHeader icon={<Gift />} accent="pink" title={t('account.trial_title')}
        description={trial.hours ? t('account.sf_trial_sub_hours', { hours: trial.hours, n: trial.max_connections || '∞' }) : t('account.trial_sub', { days: trial.days, n: trial.max_connections || '∞' })} />
      <CardBody>
        {!signedIn ? (
          <div className="space-y-3">
            <p className="text-sm text-text-2">{t('account.shop_need_account')}</p>
            <div className="flex flex-wrap gap-2">
              {signup && <Link to={'/account/register?next=' + encodeURIComponent('/shop')} className={buttonClass({ variant: 'primary' })}>{t('account.register')}</Link>}
              <Link to={'/account?next=' + encodeURIComponent('/shop')} className={buttonClass()}>{t('account.login')}</Link>
            </div>
          </div>
        ) : (
        <form className="space-y-4" onSubmit={submit}>
          {!verified && <Alert tone="warning">{t('account.verify_before_buy')}</Alert>}
          {start.error && <Alert tone="danger">{(start.error as Error).message}</Alert>}
          {trials.length > 1 && (
            <Field label={t('account.sf_trial_pick')}>
              {(id) => (
                <Select id={id} value={trial.id ?? 0} onChange={(e) => setPicked(Number(e.target.value))} className="max-w-md">
                  {trials.map((x) => <option key={x.id} value={x.id}>{x.name} · {length(x)} · {t('account.sf_trial_conn', { n: x.max_connections || '∞' })}</option>)}
                </Select>
              )}
            </Field>
          )}
          {!only && <Segmented<'line' | 'mag'> value={kind} onChange={setKind} options={[
            { value: 'line', label: <span className="flex items-center gap-1.5"><Smartphone className="size-4" />{t('account.kind_line')}</span> },
            { value: 'mag', label: <span className="flex items-center gap-1.5"><MonitorPlay className="size-4" />{t('account.kind_mag')}</span> },
          ]} />}
          {kind === 'mag' && (
            <Field label={t('account.mac')} required hint={t('account.mac_hint')}>
              {(id) => <Input id={id} value={mac} onChange={(e) => setMac(e.target.value)} placeholder="00:1A:79:12:34:56" className="font-mono" required />}
            </Field>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <Button type="submit" variant="primary" icon={<Gift />} loading={start.isPending} disabled={!verified}>{t('account.trial_start')}</Button>
            <span className="text-xs text-muted">{t('account.trial_once')}</span>
          </div>
        </form>
        )}
      </CardBody>
    </Card>
  );
}
