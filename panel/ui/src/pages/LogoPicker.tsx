import { useEffect, useRef, useState } from 'react';
import { ChevronLeft, ChevronRight, ImageOff, ImageUp, Sparkles } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useLogoSearch, useLogoSuggest } from '../lib/queries';
import { uploadFile } from '../lib/upload';
import type { LibraryLogo } from '../lib/types';
import { Alert, Button, Modal, EmptyState, SearchInput, Select, cn } from '../components/ui';
import { formatLocale } from '../lib/format';

export const libraryURL = (l: LibraryLogo) => `/logos/${l.path.split('/').map(encodeURIComponent).join('/')}`;

function Tile({ logo, selected, onPick }: { logo: LibraryLogo; selected: boolean; onPick: () => void }) {
  const [broken, setBroken] = useState(false);
  return (
    <button type="button" onClick={onPick} title={logo.path}
      className={cn('group flex flex-col items-center gap-1.5 rounded-lg border p-2 text-center transition-colors',
        selected ? 'border-primary bg-primary-soft' : 'border-border hover:border-primary/50 hover:bg-surface-2')}>
      <div className="flex h-16 w-full items-center justify-center rounded-md bg-[#2a2d33] p-1.5">
        {broken ? <ImageOff className="size-5 text-muted" />
          : <img src={libraryURL(logo)} alt="" loading="lazy" onError={() => setBroken(true)} className="max-h-full max-w-full object-contain" />}
      </div>
      <span className="line-clamp-2 w-full text-xs leading-tight text-text">{logo.name}</span>
      <span className="text-[11px] text-muted">{logo.country}{logo.path.includes('/hd/') ? ' · HD' : ''}</span>
    </button>
  );
}

/** Pick a logo from the hosted tv-logos library (suggestions first, then search) or upload one. */
export function LogoPicker({ channelName, current, onPick, onClose }: {
  channelName: string; current: string; onPick: (url: string) => void; onClose: () => void;
}) {
  const { t } = useI18n();
  const suggest = useLogoSuggest(channelName);
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  const [country, setCountry] = useState('');
  const [page, setPage] = useState(1);
  useEffect(() => { const h = setTimeout(() => setDebounced(q), 250); return () => clearTimeout(h); }, [q]);
  useEffect(() => setPage(1), [debounced, country]);
  const browsing = !!debounced || !!country;
  const search = useLogoSearch(debounced, country, page);
  const data = search.data;
  const pages = data ? Math.max(1, Math.ceil(data.total / data.per_page)) : 1;
  const pick = (l: LibraryLogo) => { onPick(libraryURL(l)); onClose(); };
  const file = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const upload = async (img: File) => {
    setBusy(true); setError('');
    try {
      onPick((await uploadFile<{ url: string }>('/api/admin/logos', img)).url);
      onClose();
    } catch (e) { setError((e as Error).message); setBusy(false); }
  };

  return (
    <Modal open onClose={onClose} width={760} title={t('admin.logo_library')} description={t('admin.logo_library_sub')}
      footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      <div className="flex flex-wrap items-center gap-3">
        <input ref={file} type="file" accept="image/png,image/jpeg" className="hidden"
          onChange={(e) => { const x = e.target.files?.[0]; if (x) upload(x); e.target.value = ''; }} />
        <Button icon={<ImageUp />} loading={busy} onClick={() => file.current?.click()}>{t('admin.logo_upload')}</Button>
        <p className="min-w-56 flex-1 text-xs text-muted">{t('admin.logo_upload_hint')}</p>
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
      {!browsing && (
        <section className="space-y-3">
          <h3 className="flex items-center gap-1.5 text-xs font-semibold tracking-wide text-muted uppercase"><Sparkles className="size-3.5" />{t('admin.logo_suggestions', { name: channelName })}</h3>
          {suggest.data && suggest.data.length === 0 && <p className="text-[13px] text-muted">{t('admin.logo_no_suggestions')}</p>}
          <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-6">
            {(suggest.data ?? []).map((l) => <Tile key={l.path} logo={l} selected={current === libraryURL(l)} onPick={() => pick(l)} />)}
          </div>
        </section>
      )}

      <section className="space-y-3 border-t border-border pt-5">
        <div className="flex flex-wrap items-center gap-2">
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.logo_search')} className="w-full sm:w-72" />
          <div className="w-full sm:w-56">
            <Select value={country} onChange={(e) => setCountry(e.target.value)} aria-label={t('admin.country')}>
              <option value="">{t('admin.all_countries')}</option>
              {(data?.countries ?? []).map((c) => <option key={c.name} value={c.name}>{c.name} ({c.count})</option>)}
            </Select>
          </div>
          {data && <span className="ml-auto text-xs text-muted">{t('admin.n_logos', { n: data.total.toLocaleString(formatLocale()) })}</span>}
        </div>
        {data && data.total === 0 && <EmptyState title={t('admin.no_results')} />}
        {data?.total === undefined && search.isError && <Alert tone="danger">{(search.error as Error).message}</Alert>}
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-6">
          {(data?.logos ?? []).map((l) => <Tile key={l.path} logo={l} selected={current === libraryURL(l)} onPick={() => pick(l)} />)}
        </div>
        {pages > 1 && (
          <div className="flex items-center justify-end gap-2 text-[13px] text-muted">
            <span className="tabular">{page} / {pages}</span>
            <Button size="icon-sm" icon={<ChevronLeft />} aria-label={t('ui.prev_page')} disabled={page <= 1} onClick={() => setPage(page - 1)} />
            <Button size="icon-sm" icon={<ChevronRight />} aria-label={t('ui.next_page')} disabled={page >= pages} onClick={() => setPage(page + 1)} />
          </div>
        )}
        <p className="text-xs text-muted">{t('admin.logo_hosting_hint')}</p>
      </section>
    </Modal>
  );
}
