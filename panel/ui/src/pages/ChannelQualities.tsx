import { useI18n } from '../lib/i18n';
import { BUILTIN, profileLabel, specLine, useTranscodeProfiles } from '../lib/transcode';
import type { ChannelQuality } from '../lib/types';
import { Badge, MultiSelect } from '../components/ui';

// A channel's lower qualities (docs/stream-engine.md, "Several qualities of
// one channel"): which ones, and which ones run.

/** How many a channel may have (store.MaxQualities). */
export const MAX_QUALITIES = 3;

/** Picks the lower qualities from the profiles that make a picture smaller. */
export function QualitiesPicker({ value, onChange, disabled }: { value: string[]; onChange: (keys: string[]) => void; disabled?: boolean }) {
  const { t } = useI18n();
  const list = useTranscodeProfiles().data?.profiles;
  // the field works with numbers: an own profile's id, a built-in one's place below 0
  const builtin = BUILTIN.map((b, i) => ({ id: -1 - i, key: b.key, label: b.key, hint: specLine(b.spec, t) }));
  const own = (list ?? []).filter((p) => p.spec.height > 0 || value.includes(p.key)).map((p) => ({ id: p.id, key: p.key, label: p.name, hint: specLine(p.spec, t) }));
  const known = [...builtin, ...own];
  const gone = value.filter((k) => !known.some((o) => o.key === k)).map((k, i) => ({ id: -100 - i, key: k, label: profileLabel(k, list, t), hint: '' }));
  const all = [...known, ...gone];
  const full = value.length >= MAX_QUALITIES;
  return (
    <MultiSelect disabled={disabled} placeholder={t('admin.q_none')} removeLabel={t('admin.remove')} emptyLabel={t(full ? 'admin.q_full' : 'admin.q_no_more')}
      options={full ? all.filter((o) => value.includes(o.key)) : all}
      value={value.map((k) => all.find((o) => o.key === k)!.id)}
      onChange={(ids) => onChange(ids.slice(0, MAX_QUALITIES).map((id) => all.find((o) => o.id === id)!.key))} />
  );
}

/** Why a lower quality is not offered, or runs on the processor. */
const OWN_NOTES = ['limit', 'failed', 'slow', 'not_smaller', 'no_picture', 'keyframes', 'space', 'old_agent'];
export const qualityNote = (note: string) => (OWN_NOTES.includes(note) ? `admin.q_note_${note}` : `admin.tc_note_${note}`);

/** The lower qualities of a running channel, server by server. */
export function QualitiesStatus({ list }: { list: ChannelQuality[] }) {
  const { t } = useI18n();
  const profiles = useTranscodeProfiles().data?.profiles;
  return (
    <ul className="space-y-1.5">
      {list.map((q) => (
        <li key={`${q.server}/${q.key}`}>
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            {q.key && <Badge tone={q.on ? 'success' : 'warning'}>{q.height ? `${q.height}p` : BUILTIN.some((b) => b.key === q.key) ? q.key : profileLabel(q.key, profiles, t)}</Badge>}
            {!!q.kbps && <span className="tabular-nums text-text-2">{q.kbps} kbit/s</span>}
            {q.encoder && <span className="text-text-2">{t(`admin.tc_enc_${q.encoder}`)}</span>}
            {q.encoder && <span className="tabular-nums text-text-2">{t('admin.tc_cpu_share', { pct: (q.cpu_pct ?? 0).toFixed(1) })}</span>}
            <span className="text-text-2">{q.server}</span>
          </span>
          {q.note && <p className="mt-1 text-xs text-text-2">{t(qualityNote(q.note))}{q.detail ? ` (${q.detail})` : ''}</p>}
        </li>
      ))}
    </ul>
  );
}
