import { useRef, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Copy, Film, ImageUp, Pencil, Plus, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import {
  AUDIO_RATES, BUILTIN, DEFAULT_SPEC, FRAME_RATES, HEIGHTS, LIMITS, TRANSCODE_KEY, audioName, fitSpec, maxAudioKbps, minAudioKbps, profileLabel, specLine, specWords,
  useTranscodeProfiles,
} from '../lib/transcode';
import type { TranscodeProfile, TranscodeSpec } from '../lib/types';
import {
  Alert, Badge, Button, Card, DataTable, EmptyState, Field, FormModal, Input, Menu, NumberInput, Segmented, Select, Switch, actionsColumn, useDeleteAction,
  type Column,
} from '../components/ui';

// Settings › Transcoding: the built-in profiles and the operator's own. A
// profile is numbers and words of short lists; nothing of it is typed text
// that reaches FFmpeg. A change restarts only the channels of that profile,
// one after another (the stream servers do that).

type Row = { key: string; name: string; spec: TranscodeSpec; channels: number; own?: TranscodeProfile };
/** The form's start: a new profile, a copy (from) or an own one to edit. */
type Draft = { own?: TranscodeProfile; from?: Row };

const uploadLogo = async (id: number, img: File) => {
  const res = await fetch(`/api/admin/transcode-profiles/${id}/logo`, { method: 'PUT', body: img, credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos', 'Content-Type': img.type } });
  if (!res.ok) throw new Error((await res.json().catch(() => null))?.error?.message ?? res.statusText);
};

export function TranscodeProfilesSection() {
  const { t } = useI18n();
  const canWrite = useAuth().can('channels', 'write');
  const list = useTranscodeProfiles();
  const qc = useQueryClient();
  const deleteWith = useDeleteAction();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [replace, setReplace] = useState<TranscodeProfile | null>(null);
  const rows: Row[] | undefined = list.data && [
    ...BUILTIN.map((b) => ({ key: b.key, name: t('admin.adv_transcode_to', { p: b.key }), spec: b.spec, channels: list.data.builtin[b.key] ?? 0 })),
    ...list.data.profiles.map((p) => ({ key: p.key, name: p.name, spec: p.spec, channels: p.channels, own: p })),
  ];
  const remove = (p: TranscodeProfile) => (p.channels > 0 ? setReplace(p) : deleteWith({
    title: t('admin.tc_delete_title', { name: p.name }),
    action: async () => { await api('DELETE', `/api/admin/transcode-profiles/${p.id}`); await qc.invalidateQueries({ queryKey: TRANSCODE_KEY }); },
  }));
  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (r) => r.name,
      cell: (r) => (
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{r.name}</span>
          {!r.own && <Badge>{t('admin.tc_builtin')}</Badge>}
          {r.own?.has_logo && <Badge tone="info">{t('admin.tc_logo')}</Badge>}
        </div>
      ),
    },
    { key: 'out', header: t('admin.tc_col_out'), hideBelow: 'sm', cell: (r) => <span className="text-text-2">{specLine(r.spec, t)} · {audioName(r.spec.audio_codec)}</span> },
    { key: 'hw', header: t('admin.tc_hardware'), hideBelow: 'md', cell: (r) => t(`admin.tc_hw_${r.spec.hardware}`) },
    { key: 'channels', header: t('admin.nav_streams'), align: 'right', sortValue: (r) => r.channels, cell: (r) => <span className="tabular">{r.channels}</span> },
    actionsColumn(t('admin.actions'), (r) => canWrite && <Menu label={t('admin.actions')} items={[
      ...(r.own ? [{ label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDraft({ own: r.own }) }] : []),
      { label: t('admin.copy'), icon: <Copy />, onSelect: () => setDraft({ from: r }) },
      ...(r.own ? ['separator' as const, { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(r.own!) }] : []),
    ]} />),
  ];
  return (
    <>
      <Card>
        <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
          <p className="flex-1 text-[13px] text-muted">{t('admin.tc_sub')}</p>
          {canWrite && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setDraft({})}>{t('admin.tc_new')}</Button>}
        </div>
        <DataTable rows={rows} columns={columns} rowKey={(r) => r.key} loading={list.isLoading}
          onRowClick={canWrite ? (r) => setDraft(r.own ? { own: r.own } : { from: r }) : undefined}
          empty={<EmptyState icon={<Film />} title={t('admin.tc_title')} description={t('admin.tc_sub')} />} />
      </Card>
      {draft && <ProfileForm draft={draft} onClose={() => setDraft(null)} />}
      {replace && <DeleteInUse profile={replace} others={list.data?.profiles ?? []} onClose={() => setReplace(null)} />}
    </>
  );
}

function ProfileForm({ draft, onClose }: { draft: Draft; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const own = draft.own;
  const [name, setName] = useState(own?.name ?? (draft.from ? t('admin.tc_copy_of', { name: draft.from.name }) : ''));
  const [s, setS] = useState<TranscodeSpec>(() => fitSpec({ ...DEFAULT_SPEC, ...(own?.spec ?? draft.from?.spec) }));
  // the logo: the stored one (own, or the copied profile's), a new file, or none
  const stored = own?.has_logo ? own : draft.from?.own?.has_logo ? draft.from.own : undefined;
  const [file, setFile] = useState<File | null>(null);
  const [dropLogo, setDropLogo] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const picker = useRef<HTMLInputElement>(null);
  const readAt = useRef(own?.updated_at);
  const put = (v: Partial<TranscodeSpec>) => setS((x) => fitSpec({ ...x, ...v }));
  const hasLogo = !!file || (!!stored && !dropLogo);
  const used = useQuery({
    queryKey: [...TRANSCODE_KEY, own?.id, 'channels'], enabled: !!own && own.channels > 0,
    queryFn: () => api<{ channels: { id: number; name: string }[]; total: number }>('GET', `/api/admin/transcode-profiles/${own!.id}/channels`),
  });
  const pick = (img: File) => {
    if (img.size > 4 << 20) { setError(t('admin.tc_logo_too_big')); return; }
    setError(null); setFile(img); setDropLogo(false);
  };
  const submit = async () => {
    if (!name.trim()) throw new Error(t('admin.required'));
    const body = { name: name.trim(), spec: s, ...(!own && stored && !dropLogo && !file && { copy_logo_of: stored.id }) };
    // updated_at: as this form read the profile; changed by somebody else since, the panel saves nothing (409)
    const p = own ? await api<TranscodeProfile>('PUT', `/api/admin/transcode-profiles/${own.id}`, { ...body, ...(readAt.current && { updated_at: readAt.current }) })
      : await api<TranscodeProfile>('POST', '/api/admin/transcode-profiles', body);
    readAt.current = undefined; // saved: what follows in this form (a logo that did not upload) is this operator's own
    try {
      if (file) await uploadLogo(p.id, file);
      else if (own?.has_logo && dropLogo) await api('DELETE', `/api/admin/transcode-profiles/${p.id}/logo`);
    } finally { await qc.invalidateQueries({ queryKey: TRANSCODE_KEY }); }
  };
  const heights = s.height && !HEIGHTS.includes(s.height) ? [s.height, ...HEIGHTS].sort((a, b) => b - a) : HEIGHTS;
  const rates = FRAME_RATES.includes(s.fps) || !s.fps ? FRAME_RATES : [...FRAME_RATES, s.fps].sort((a, b) => a - b);
  const maxAudio = maxAudioKbps(s.audio_codec, s.audio_channels);
  const minAudio = minAudioKbps(s.audio_codec, s.audio_channels);
  const audioRates = (AUDIO_RATES.includes(s.audio_kbps) ? AUDIO_RATES : [...AUDIO_RATES, s.audio_kbps].sort((a, b) => a - b)).filter((r) => r <= maxAudio && r >= minAudio);
  const num = (k: 'quality' | 'max_kbps' | 'keyframe' | 'logo_size' | 'logo_margin' | 'logo_opacity', [min, max]: readonly [number, number], unit?: string) =>
    (id: string) => <NumberInput id={id} value={s[k]} min={min} max={max} fallback={min} integer className="tabular" onChange={(n) => put({ [k]: n })}
      trailing={unit ? <span className="text-xs text-muted">{unit}</span> : undefined} />;
  return (
    <FormModal onClose={onClose} onSubmit={submit} width={680} error={error} title={own ? own.name : t('admin.tc_new')} description={t('admin.tc_form_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />}</Field>

      <Group title={t('admin.tc_group_picture')}>
        <Field label={t('admin.tc_codec')} hint={t(`admin.tc_codec_${s.codec}_hint`)}>
          {() => <Segmented<TranscodeSpec['codec']> value={s.codec} onChange={(v) => put({ codec: v })} options={[{ value: 'h264', label: 'H.264' }, { value: 'hevc', label: 'H.265' }]} />}
        </Field>
        <Field label={t('admin.tc_height')} hint={t('admin.tc_height_hint')}>
          {(id) => (
            <Select id={id} value={s.height} onChange={(e) => put({ height: Number(e.target.value) })}>
              <option value={0}>{t('admin.tc_as_source')}</option>
              {heights.map((h) => <option key={h} value={h}>{t('admin.tc_up_to', { p: `${h}p` })}</option>)}
            </Select>
          )}
        </Field>
        <Field label={t('admin.tc_fps')} hint={t('admin.tc_fps_hint')}>
          {(id) => (
            <Select id={id} value={s.fps} onChange={(e) => put({ fps: Number(e.target.value) })}>
              <option value={0}>{t('admin.tc_as_source')}</option>
              {rates.map((f) => <option key={f} value={f}>{f}</option>)}
            </Select>
          )}
        </Field>
        <Field label={t('admin.tc_max_kbps')} hint={t('admin.tc_max_kbps_hint', { min: LIMITS.kbps[0], max: LIMITS.kbps[1] })}>{num('max_kbps', LIMITS.kbps, 'kbit/s')}</Field>
        <Field label={t('admin.tc_quality')} hint={t('admin.tc_quality_hint', { min: LIMITS.quality[0], max: LIMITS.quality[1] })}>{num('quality', LIMITS.quality)}</Field>
        <Field label={t('admin.tc_keyframe')} hint={t('admin.tc_keyframe_hint', { min: LIMITS.keyframe[0], max: LIMITS.keyframe[1] })}>{num('keyframe', LIMITS.keyframe, 's')}</Field>
        <Switch checked={s.deinterlace} onChange={(v) => put({ deinterlace: v })} label={t('admin.tc_deinterlace')} description={t('admin.tc_deinterlace_hint')} />
      </Group>

      <Group title={t('admin.tc_group_sound')}>
        <Field label={t('admin.tc_audio_codec')} hint={t(`admin.tc_audio_${s.audio_codec}_hint`)}>
          {(id) => (
            <Select id={id} value={s.audio_codec} onChange={(e) => put({ audio_codec: e.target.value as TranscodeSpec['audio_codec'] })}>
              <option value="aac">AAC</option><option value="mp2">MP2</option><option value="ac3">AC-3</option>
            </Select>
          )}
        </Field>
        <Field label={t('admin.tc_audio_channels')}>
          {(id) => (
            <Select id={id} value={s.audio_channels} onChange={(e) => put({ audio_channels: Number(e.target.value) as TranscodeSpec['audio_channels'] })}>
              <option value={1}>{t('admin.tc_ch_1')}</option><option value={2}>{t('admin.tc_ch_2')}</option>
              {s.audio_codec !== 'mp2' && <option value={6}>{t('admin.tc_ch_6')}</option>}
            </Select>
          )}
        </Field>
        <Field label={t('admin.tc_audio_kbps')}>
          {(id) => <Select id={id} value={s.audio_kbps} onChange={(e) => put({ audio_kbps: Number(e.target.value) })}>{audioRates.map((r) => <option key={r} value={r}>{r} kbit/s</option>)}</Select>}
        </Field>
        <Switch checked={s.normalize} onChange={(v) => put({ normalize: v })} label={t('admin.tc_normalize')} description={t('admin.tc_normalize_hint')} />
      </Group>

      <Group title={t('admin.tc_hardware')}>
        <Field label={t('admin.tc_hardware_by')} hint={t(`admin.tc_hw_${s.hardware}_hint`)} className="sm:col-span-2">
          {() => (
            <div className="overflow-x-auto">
              <Segmented<TranscodeSpec['hardware']> value={s.hardware} onChange={(v) => put({ hardware: v })} options={[
                { value: 'auto', label: t('admin.tc_hw_auto') }, { value: 'card', label: t('admin.tc_hw_card') }, { value: 'cpu', label: t('admin.tc_hw_cpu') }]} />
            </div>
          )}
        </Field>
      </Group>

      <Group title={t('admin.tc_group_logo')}>
        <Field label={t('admin.tc_logo_file')} hint={t('admin.tc_logo_file_hint')} className="sm:col-span-2">
          {() => (
            <div className="flex flex-wrap items-center gap-3">
              <div className="flex h-14 min-w-36 items-center justify-center rounded-md border border-border bg-surface-2 px-3">
                {file ? <span className="max-w-40 truncate text-xs text-text-2">{file.name}</span>
                  : stored && !dropLogo ? <img src={`/api/admin/transcode-profiles/${stored.id}/logo?v=${encodeURIComponent(stored.updated_at)}`} alt="" className="h-8 max-w-32 object-contain" />
                    : <span className="text-xs text-muted">{t('admin.tc_logo_none')}</span>}
              </div>
              <input ref={picker} type="file" accept="image/png,image/jpeg" className="hidden" onChange={(e) => { const x = e.target.files?.[0]; if (x) pick(x); e.target.value = ''; }} />
              <Button icon={<ImageUp />} onClick={() => picker.current?.click()}>{t('admin.brand_upload')}</Button>
              {hasLogo && <Button variant="ghost" icon={<Trash2 />} onClick={() => { setFile(null); setDropLogo(true); }}>{t('admin.remove')}</Button>}
            </div>
          )}
        </Field>
        {hasLogo && <>
          <Field label={t('admin.tc_logo_corner')}>
            {(id) => (
              <Select id={id} value={s.logo_corner} onChange={(e) => put({ logo_corner: e.target.value as TranscodeSpec['logo_corner'] })}>
                {(['tl', 'tr', 'bl', 'br'] as const).map((c) => <option key={c} value={c}>{t(`admin.tc_corner_${c}`)}</option>)}
              </Select>
            )}
          </Field>
          <Field label={t('admin.tc_logo_size')} hint={t('admin.tc_logo_size_hint')}>{num('logo_size', LIMITS.logoSize, '%')}</Field>
          <Field label={t('admin.tc_logo_margin')} hint={t('admin.tc_logo_size_hint')}>{num('logo_margin', LIMITS.logoMargin, '%')}</Field>
          <Field label={t('admin.tc_logo_opacity')}>{num('logo_opacity', LIMITS.logoOpacity, '%')}</Field>
        </>}
      </Group>

      <Group title={t('admin.tc_preview')} plain>
        <ul className="list-disc space-y-1 pl-5 text-[13px] text-text-2">
          {specWords(s, hasLogo, t).map((w) => <li key={w}>{w}</li>)}
        </ul>
      </Group>

      {own && own.channels > 0 && (
        <Alert tone="info" title={t('admin.tc_used_by', { n: own.channels })}>
          <p>{t('admin.tc_used_restart')}</p>
          {used.data && <p className="mt-1 text-text-2">{used.data.channels.map((c) => c.name).join(', ')}{used.data.total > used.data.channels.length ? ' …' : ''}</p>}
        </Alert>
      )}
    </FormModal>
  );
}

function Group({ title, children, plain }: { title: string; children: ReactNode; plain?: boolean }) {
  return (
    <section className="space-y-3 border-t border-border pt-4">
      <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{title}</h3>
      {plain ? children : <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">{children}</div>}
    </section>
  );
}

/** Deleting a profile channels use: what they get instead is chosen first. */
function DeleteInUse({ profile, others, onClose }: { profile: TranscodeProfile; others: TranscodeProfile[]; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [to, setTo] = useState('');
  const del = useMutation({
    mutationFn: () => api('DELETE', `/api/admin/transcode-profiles/${profile.id}?replace=${encodeURIComponent(to)}`),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: TRANSCODE_KEY }), qc.invalidateQueries({ queryKey: ['streams'] })]),
  });
  return (
    <FormModal onClose={onClose} onSubmit={() => del.mutateAsync()} saving={del.isPending} width={480} submitVariant="danger" submitLabel={t('admin.delete')} success={false}
      title={t('admin.tc_delete_title', { name: profile.name })} description={t('admin.tc_delete_in_use', { n: profile.channels })}>
      <Field label={t('admin.tc_delete_replace')} hint={t('admin.tc_used_restart')}>
        {(id) => (
          <Select id={id} value={to} onChange={(e) => setTo(e.target.value)}>
            <option value="">{t('admin.tc_delete_off')}</option>
            {BUILTIN.map((b) => <option key={b.key} value={b.key}>{profileLabel(b.key, others, t)}</option>)}
            {others.filter((p) => p.id !== profile.id).map((p) => <option key={p.key} value={p.key}>{p.name}</option>)}
          </Select>
        )}
      </Field>
    </FormModal>
  );
}

/** The profiles as the options of a select: the built-in ones, then the own ones (`current`: shown even before the list is read). */
export function TranscodeChoices({ current }: { current?: string }) {
  const { t } = useI18n();
  const list = useTranscodeProfiles().data?.profiles;
  const known = !current || BUILTIN.some((b) => b.key === current) || list?.some((p) => p.key === current);
  return (
    <>
      {BUILTIN.map((b) => <option key={b.key} value={b.key}>{t('admin.adv_transcode_to', { p: b.key })}</option>)}
      {list?.map((p) => <option key={p.key} value={p.key}>{p.name} ({specLine(p.spec, t)})</option>)}
      {!known && <option value={current}>{profileLabel(current!, list, t)}</option>}
    </>
  );
}
