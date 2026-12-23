import { useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ImageUp, Images, LoaderCircle, Sparkles } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Alert, Badge, Button, EmptyState, Modal, Segmented, Skeleton, cn, useToastError } from '../../components/ui';
import { sfApi, type AssetKind, type DemoImage, type DemoPurpose, type StorefrontAsset } from './api';

// The image library of an image field: the pictures the storefront has
// already uploaded, a new upload that is picked at once, and the panel's
// demo pictures (the ones drawn for the field first, then the ones of the
// storefront's theme). Whatever is picked becomes the field's value; nothing
// has to be uploaded twice.

/** The wide kinds a demo picture may become (the server's list). */
const DEMO_KINDS: AssetKind[] = ['hero', 'section', 'og', 'post'];
export const MAX_IMAGE = 2 * 1024 * 1024;

export const assetsKey = (sfID: number) => ['storefront-assets', sfID];

export function ImageLibrary({ sfID, kind, value, svg, theme: themeID, purposes, onPick, onClose }: {
  sfID: number; kind: AssetKind; value: string;
  /** the storefront's theme as edited (else as last loaded) */
  theme?: string;
  /** the demo pictures that suit the field, the best first: they are listed first */
  purposes?: DemoPurpose[];
  /** SVG files may be picked and uploaded (logos, favicons) */
  svg?: boolean;
  onPick: (path: string) => void; onClose: () => void;
}) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toastError = useToastError();
  const demo = DEMO_KINDS.includes(kind);
  const [tab, setTab] = useState<'mine' | 'demo'>('mine');
  const [busy, setBusy] = useState<string | null>(null); // the picture being taken in, or 'upload'
  const file = useRef<HTMLInputElement>(null);
  const assets = useQuery({ queryKey: assetsKey(sfID), queryFn: () => sfApi.assets(sfID) });
  const demos = useQuery({ queryKey: ['storefront-demo-images'], queryFn: sfApi.demoImages, enabled: demo && tab === 'demo', staleTime: Infinity });
  // the storefront's theme: its demo pictures come first
  const theme = themeID || (qc.getQueryData<{ storefront?: { theme_id?: string } }>(['storefront', sfID])?.storefront?.theme_id ?? '');

  const own = (assets.data ?? [])
    .filter((a) => svg || !a.path.endsWith('.svg'))
    .sort((a, b) => Number(b.kind === kind) - Number(a.kind === kind) || b.created_at.localeCompare(a.created_at));
  const ours = (d: DemoImage) => d.themes.includes(theme);
  const rank = (d: DemoImage) => { const i = purposes?.indexOf(d.purpose) ?? -1; return i < 0 ? (purposes?.length ?? 0) : i; };
  // the purpose that suits the field, then the theme's, then the server's order (stable sort)
  const demoList = [...(demos.data ?? [])].sort((a, b) => rank(a) - rank(b) || Number(ours(b)) - Number(ours(a)));

  const pick = (a: StorefrontAsset) => { onPick(a.path); onClose(); };
  const upload = async (f: File) => {
    if (f.size > MAX_IMAGE) { toastError(new Error(t('admin.sf_asset_too_big'))); return; }
    setBusy('upload');
    try {
      const a = await sfApi.upload(sfID, f, kind);
      qc.invalidateQueries({ queryKey: assetsKey(sfID) });
      pick(a);
    } catch (e) { toastError(e); setBusy(null); }
  };
  const takeDemo = async (name: string) => {
    setBusy(name);
    try {
      const a = await sfApi.addDemoImage(sfID, name, kind);
      qc.invalidateQueries({ queryKey: assetsKey(sfID) });
      pick(a);
    } catch (e) { toastError(e); setBusy(null); }
  };

  const tile = (key: string, src: string, label: string, on: boolean, onClick: () => void, extra?: ReactNode) => (
    <li key={key}>
      <button type="button" disabled={busy !== null} onClick={onClick} aria-pressed={on} title={label}
        className={cn('group relative block w-full overflow-hidden rounded-lg border bg-surface-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-primary disabled:opacity-60',
          on ? 'border-primary ring-2 ring-primary/40' : 'border-border hover:border-border-strong')}>
        <span className="grid aspect-video place-items-center bg-[repeating-conic-gradient(var(--surface-3)_0_25%,transparent_0_50%)] bg-[length:16px_16px]">
          <img src={src} alt="" loading="lazy" className="max-h-full max-w-full object-contain" />
        </span>
        <span className="flex items-center gap-1.5 px-2 py-1.5 text-xs text-text-2">
          <span className="min-w-0 flex-1 truncate">{label}</span>{extra}
          {on && <Check className="size-3.5 shrink-0 text-primary" aria-label={t('admin.sf_lib_current')} />}
        </span>
        {busy === key && <span className="absolute inset-0 grid place-items-center bg-surface/60"><LoaderCircle className="size-5 animate-spin text-primary" /></span>}
      </button>
    </li>
  );

  return (
    <Modal open onClose={onClose} width={860} title={t('admin.sf_lib_title')} description={t('admin.sf_lib_sub')}
      footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          {demo
            ? <Segmented size="sm" value={tab} onChange={setTab} options={[
              { value: 'mine', label: t('admin.sf_lib_mine'), count: assets.data?.length },
              { value: 'demo', label: t('admin.sf_lib_demo') },
            ]} />
            : <span />}
          <input ref={file} type="file" accept={`image/png,image/jpeg,image/webp${svg ? ',image/svg+xml' : ''}`} className="hidden"
            onChange={(e) => { const x = e.target.files?.[0]; if (x) void upload(x); e.target.value = ''; }} />
          <Button size="sm" icon={<ImageUp />} loading={busy === 'upload'} disabled={busy !== null} onClick={() => file.current?.click()}>{t('admin.sf_lib_upload')}</Button>
        </div>

        {tab === 'mine' && (
          assets.isError ? <Alert tone="danger">{(assets.error as Error).message}</Alert>
            : assets.isPending ? <Skeleton className="h-40" />
              : own.length === 0 ? (
                <EmptyState icon={<Images />} title={t('admin.sf_lib_empty')} description={t(demo ? 'admin.sf_lib_empty_demo' : 'admin.sf_lib_empty_desc')}
                  action={demo ? <Button size="sm" icon={<Sparkles />} onClick={() => setTab('demo')}>{t('admin.sf_lib_demo')}</Button> : undefined} />
              ) : (
                <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4">
                  {own.map((a) => tile(`a${a.id}`, a.path, a.width && a.height ? `${a.width}×${a.height} · ${t(`admin.sf_lib_kind_${a.kind}`)}` : t(`admin.sf_lib_kind_${a.kind}`), a.path === value, () => pick(a)))}
                </ul>
              )
        )}

        {tab === 'demo' && (
          demos.isError ? <Alert tone="danger">{(demos.error as Error).message}</Alert>
            : demos.isPending ? <Skeleton className="h-40" />
              : (
                <>
                  <p className="text-[13px] text-muted">{t('admin.sf_lib_demo_desc')}</p>
                  <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4">
                    {demoList.map((d) => tile(d.name, d.url, d.name, false, () => void takeDemo(d.name),
                      ours(d) ? <Badge tone="info">{t('admin.sf_lib_theme')}</Badge> : undefined))}
                  </ul>
                </>
              )
        )}
      </div>
    </Modal>
  );
}
