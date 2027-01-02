import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { CalendarClock, Check, Unlink } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtTime } from '../lib/format';
import { useEPGChannels, useEPGProgrammes, useEPGSources, useSettings } from '../lib/queries';
import { guideLanguageName, keptGuideLanguages } from '../lib/languages';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, Input, SearchInput, Select, cn } from '../components/ui';

// "DE: ZDF HD | RAW" -> "ZDF" as a first search term.
const searchTerm = (name: string) =>
  name.replace(/^[A-Za-z0-9]{2,4}\s*[:|]\s*/, '').replace(/\b(UHD|FHD|HD|SD|4K|RAW|HEVC)\b/gi, '').replace(/[|[\]()]/g, ' ').replace(/\s+/g, ' ').trim();

/** EPG tab: pick the guide channel (tvg-id) and preview what is on. */
export function EPGPanel({ channelName, value, onChange, offset, onOffset, language, onLanguage, disabled }: {
  channelName: string; value: string; onChange: (id: string) => void; offset: number; onOffset: (min: number) => void;
  /** the language the guide is shown in, of those the panel keeps ('' = the category's) */
  language: string; onLanguage: (code: string) => void; disabled?: boolean;
}) {
  const kept = keptGuideLanguages(useSettings().data?.values.epg_languages);
  const { t, lang } = useI18n();
  const sources = useEPGSources();
  const [q, setQ] = useState(() => searchTerm(channelName));
  const [debounced, setDebounced] = useState(q);
  useEffect(() => { const h = setTimeout(() => setDebounced(q), 250); return () => clearTimeout(h); }, [q]);
  const channels = useEPGChannels(debounced);
  const programmes = useEPGProgrammes(value, offset);
  const now = Date.now();
  const noSources = sources.data && sources.data.sources.length === 0;

  return (
    <>
      <Card>
        <CardHeader icon={<CalendarClock />} title={t('admin.epg_assignment')} description={t('admin.epg_assignment_sub')}
          actions={<Link to="/epg" className="text-xs font-medium text-primary hover:underline">{t('admin.manage_epg')}</Link>} />
        <CardBody className="space-y-4">
          {noSources && <Alert tone="info">{t('admin.epg_no_sources')} <Link to="/epg" className="font-medium text-primary hover:underline">{t('admin.manage_epg')}</Link></Alert>}
          <div className="flex items-center gap-2">
            <Input value={value} onChange={(e) => onChange(e.target.value)} disabled={disabled} className="font-mono text-[13px]"
              placeholder={t('admin.epg_id_placeholder')} aria-label={t('admin.f_epg')} />
            {value && !disabled && <Button icon={<Unlink />} onClick={() => onChange('')}>{t('admin.remove')}</Button>}
          </div>
          <Field label={t('admin.epg_offset')} hint={t('admin.epg_offset_hint')}>
            {(id) => <OffsetSelect id={id} value={offset} onChange={onOffset} disabled={disabled} />}
          </Field>
          {kept.length > 0 && (
            <Field label={t('admin.epg_language')} hint={t('admin.epg_language_hint')}>
              {(id) => (
                <Select id={id} value={kept.includes(language) ? language : ''} onChange={(e) => onLanguage(e.target.value)} disabled={disabled}>
                  <option value="">{t('admin.epg_language_category')}</option>
                  {kept.map((code) => <option key={code} value={code}>{guideLanguageName(code)}</option>)}
                </Select>
              )}
            </Field>
          )}
          {!disabled && (
            <div className="space-y-2">
              <SearchInput value={q} onChange={setQ} placeholder={t('admin.epg_search')} className="sm:w-full" />
              <div className="max-h-72 overflow-y-auto rounded-md border border-border">
                {(channels.data ?? []).length === 0 && <div className="px-3 py-4 text-center text-[13px] text-muted">{t('admin.no_results')}</div>}
                {(channels.data ?? []).map((c) => {
                  const on = c.channel_id === value;
                  return (
                    <button key={`${c.source_id}:${c.channel_id}`} type="button" onClick={() => onChange(c.channel_id)}
                      className={cn('flex w-full items-center gap-3 border-b border-border px-3 py-2 text-left text-sm last:border-0 hover:bg-surface-2', on && 'bg-primary-soft')}>
                      <span className="min-w-0 flex-1">
                        <span className="block truncate font-medium">{c.name}</span>
                        <code className="block truncate text-xs text-muted">{c.channel_id}</code>
                      </span>
                      <Badge>{c.source_name}</Badge>
                      {on && <Check className="size-4 text-primary" />}
                    </button>
                  );
                })}
              </div>
            </div>
          )}
        </CardBody>
      </Card>

      {value && <Card>
        <CardHeader icon={<CalendarClock />} title={t('admin.epg_preview')} />
        <CardBody>
          {(programmes.data ?? []).length === 0 ? <EmptyState title={t('admin.epg_no_listings')} description={t('admin.epg_no_listings_sub')} />
            : (
              <ol className="space-y-1">
                {programmes.data!.map((p) => {
                  const start = new Date(p.start).getTime() + offset * 60_000, stop = new Date(p.stop).getTime() + offset * 60_000;
                  const live = start <= now && now < stop;
                  const pct = live ? Math.round(((now - start) / (stop - start)) * 100) : 0;
                  return (
                    <li key={p.start} className={cn('rounded-md px-3 py-2', live && 'bg-primary-soft')}>
                      <div className="flex items-baseline gap-3">
                        <span className="tabular w-24 shrink-0 text-xs text-muted">{fmtTime(start, lang)}–{fmtTime(stop, lang)}</span>
                        <span className="min-w-0 flex-1">
                          <span className="font-medium text-text">{p.title}</span>
                          {p.sub_title && <span className="text-text-2"> · {p.sub_title}</span>}
                          {live && <Badge tone="success" className="ml-2">{t('admin.epg_now')}</Badge>}
                        </span>
                        {p.category && <span className="hidden text-xs text-muted sm:inline">{p.category}</span>}
                      </div>
                      {live && <div className="mt-1.5 ml-27 h-1 overflow-hidden rounded-full bg-surface-3"><div className="h-full bg-primary" style={{ width: `${pct}%` }} /></div>}
                      {live && p.description && <p className="mt-1 ml-27 line-clamp-2 text-xs text-text-2">{p.description}</p>}
                    </li>
                  );
                })}
              </ol>
            )}
        </CardBody>
      </Card>}
    </>
  );
}

/** Guide time correction in 15-minute steps up to ±12 h (0 = none). */
export function OffsetSelect({ id, value, onChange, disabled, className }: { id?: string; value: number; onChange: (min: number) => void; disabled?: boolean; className?: string }) {
  const { t } = useI18n();
  const steps: number[] = [];
  for (let m = -720; m <= 720; m += m >= -120 && m < 120 ? 15 : 60) steps.push(m);
  if (!steps.includes(value)) steps.push(value);
  steps.sort((a, b) => a - b);
  const fmt = (m: number) => {
    if (m === 0) return t('admin.epg_offset_none');
    const a = Math.abs(m);
    return `${m > 0 ? '+' : '−'}${Math.floor(a / 60)}:${String(a % 60).padStart(2, '0')} h`;
  };
  return (
    <Select id={id} value={value} disabled={disabled} className={className} onChange={(e) => onChange(Number(e.target.value))}>
      {steps.map((m) => <option key={m} value={m}>{fmt(m)}</option>)}
    </Select>
  );
}
