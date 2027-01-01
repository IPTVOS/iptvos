import { useState } from 'react';
import { Film } from 'lucide-react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fromLocalInput, toLocalInput } from '../lib/statuspage';
import { Alert, Button, Field, FormModal, Input, Select } from '../components/ui';

// Keep a programme (streamlink/keep.go): a part of the channel's catch-up
// recording becomes a title of a library, on the server that recorded it.

interface Span { server: number; name: string; from: string; to: string; why: '' | 'update' | 'library'; missing: number }
interface Programme { title: string; sub_title: string; start: string; stop: string; missing: number }
interface Recording { spans: Span[]; programmes: Programme[]; libraries: { id: number; name: string; kind: 'movie' | 'series' }[] }

const MAX_HOURS = 12;
const when = (iso: string, lang: string) => new Date(iso).toLocaleString(lang, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

/** How much is missing in the gaps of a recording ("": less than a minute). */
const gaps = (t: ReturnType<typeof useI18n>['t'], seconds: number) => (seconds < 60 ? '' : ` · ${t('admin.keep_gaps', { n: Math.round(seconds / 60) })}`);

/** The recordings of a channel; null while loading, or when they may not be read. */
function useRecording(streamId: number) {
  return useQuery({ queryKey: ['engine-channel-recording', streamId], retry: false,
    queryFn: () => api<Recording>('GET', `/api/admin/engine/channels/${streamId}/recording`) }).data ?? null;
}

/** The line in the Catch-up card: what is recorded, and the button. */
export function KeepProgramme({ streamId, disabled }: { streamId: number; disabled?: boolean }) {
  const { t, lang } = useI18n();
  const rec = useRecording(streamId);
  const [open, setOpen] = useState(false);
  if (!rec || rec.spans.length === 0) return null;
  const usable = rec.spans.filter((s) => s.why === '');
  const shown = usable.length > 0 ? usable : rec.spans.slice(0, 1);
  const first = shown[0];
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0 space-y-1.5">
          <div className="text-[13px] font-medium text-text-2">{t('admin.keep_recorded')}</div>
          {shown.map((s) => <p key={s.server} className="text-[13px] text-text">
            {t('admin.keep_span', { from: when(s.from, lang), to: when(s.to, lang), server: s.name })}{gaps(t, s.missing)}
          </p>)}
        </div>
        <Button icon={<Film />} disabled={disabled || usable.length === 0 || rec.libraries.length === 0} onClick={() => setOpen(true)}>{t('admin.keep_button')}</Button>
      </div>
      {usable.length === 0 && <Alert tone="info">{t(first.why === 'update' ? 'admin.keep_why_update' : 'admin.keep_why_library', { server: first.name })}</Alert>}
      {usable.length > 0 && rec.libraries.length === 0 && <Alert tone="info">{t('admin.keep_no_library')}</Alert>}
      {open && <KeepModal streamId={streamId} rec={rec} spans={usable} onClose={() => setOpen(false)} />}
    </div>
  );
}

function KeepModal({ streamId, rec, spans, onClose }: { streamId: number; rec: Recording; spans: Span[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  // from the oldest to the newest of all servers; which one keeps the part is the panel's choice
  const span = { from: spans.map((s) => s.from).sort((a, b) => Date.parse(a) - Date.parse(b))[0],
    to: spans.map((s) => s.to).sort((a, b) => Date.parse(b) - Date.parse(a))[0] };
  const [pick, setPick] = useState(''); // the programme's start: the list grows while the dialog is open
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const [title, setTitle] = useState('');
  const [year, setYear] = useState('');
  const [library, setLibrary] = useState(String(rec.libraries[0].id));
  const [season, setSeason] = useState('1');
  const [episode, setEpisode] = useState('');
  const series = rec.libraries.find((l) => String(l.id) === library)?.kind === 'series';
  const choose = (v: string) => {
    setPick(v);
    const p = rec.programmes.find((x) => x.start === v);
    if (!p) return;
    setFrom(toLocalInput(p.start)); setTo(toLocalInput(p.stop)); setTitle(p.title);
  };
  const start = fromLocalInput(from), end = fromLocalInput(to);
  const length = start && end ? Date.parse(end) - Date.parse(start) : 0;
  const wrong = start && end && (length <= 0 || length > MAX_HOURS * 3_600_000);
  const whole = (v: string, min: number, max: number) => /^\d+$/.test(v) && Number(v) >= min && Number(v) <= max;
  const ready = !!start && !!end && !wrong && !!title.trim() && (year === '' || whole(year, 1900, 2100)) &&
    (!series || (whole(season, 0, 999) && whole(episode, 1, 9999)));
  return (
    <FormModal onClose={onClose} title={t('admin.keep_title')} submitLabel={t('admin.keep_submit')} submitDisabled={!ready} success={t('admin.keep_done')}
      description={t('admin.keep_desc', { from: when(span.from, lang), to: when(span.to, lang) })}
      onSubmit={async () => {
        await api('POST', `/api/admin/engine/channels/${streamId}/recording`, { library_id: Number(library), from: start, to: end, title: title.trim(),
          year: Number(year || 0), season: series ? Number(season) : 0, episode: series ? Number(episode) : 0 });
        onClose();
      }}>
      {rec.programmes.length > 0 && <Field label={t('admin.keep_programme')}>
        {(id) => <Select id={id} value={pick} onChange={(e) => choose(e.target.value)}>
          <option value="">{t('admin.keep_own_time')}</option>
          {rec.programmes.map((p) => <option key={p.start} value={p.start}>{when(p.start, lang)} · {p.title}{p.sub_title ? ` · ${p.sub_title}` : ''}{gaps(t, p.missing)}</option>)}
        </Select>}
      </Field>}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('admin.keep_from')}>
          {(id) => <Input id={id} type="datetime-local" value={from} min={toLocalInput(span.from)} max={toLocalInput(span.to)} onChange={(e) => setFrom(e.target.value)} />}
        </Field>
        <Field label={t('admin.keep_to')} error={wrong ? t('admin.keep_too_long', { n: MAX_HOURS }) : undefined}>
          {(id) => <Input id={id} type="datetime-local" value={to} min={toLocalInput(span.from)} max={toLocalInput(span.to)} onChange={(e) => setTo(e.target.value)} />}
        </Field>
      </div>
      <p className="text-xs text-muted">{t('admin.keep_time_hint')}</p>
      <Field label={t('admin.evod_library')}>
        {(id) => <Select id={id} value={library} onChange={(e) => setLibrary(e.target.value)}>
          {rec.libraries.map((l) => <option key={l.id} value={l.id}>{l.name} · {t(l.kind === 'series' ? 'admin.evod_kind_series' : 'admin.evod_kind_movie')}</option>)}
        </Select>}
      </Field>
      <div className="grid gap-3 sm:grid-cols-[1fr_7rem]">
        <Field label={t('admin.keep_name')}>{(id) => <Input id={id} value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} />}</Field>
        <Field label={t('admin.keep_year')}>{(id) => <Input id={id} value={year} inputMode="numeric" maxLength={4} onChange={(e) => setYear(e.target.value)} />}</Field>
      </div>
      {series && <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('admin.keep_season')}>{(id) => <Input id={id} value={season} inputMode="numeric" maxLength={3} onChange={(e) => setSeason(e.target.value)} />}</Field>
        <Field label={t('admin.keep_episode')}>{(id) => <Input id={id} value={episode} inputMode="numeric" maxLength={4} onChange={(e) => setEpisode(e.target.value)} />}</Field>
      </div>}
    </FormModal>
  );
}
