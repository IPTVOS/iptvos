import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { Download, FileArchive, FileText, ShieldCheck } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtBytes } from '../lib/format';
import { Alert, Button, Card, CardBody, CardHeader, EmptyState, PageHeader, cn } from '../components/ui';

// Settings › Maintenance › Support bundle: one file for support, shown whole
// before it is downloaded. The panel sends it nowhere.

interface Bundle { id: string; files: { name: string; text: string }[]; bytes: number; made_at: string; replaced_values: number; keeps_minutes: number }

export function SupportBundlePage() {
  const { t, lang } = useI18n();
  const { isOwner } = useAuth();
  const [open, setOpen] = useState(0);
  const make = useMutation({ mutationFn: () => api<Bundle>('POST', '/api/admin/support-bundle'), onSuccess: () => setOpen(0) });
  const b = make.data;
  const file = b?.files[open];
  if (!isOwner) return (
    <>
      <PageHeader title={t('admin.nav_support_bundle')} description={t('admin.sb_sub')} />
      <Alert tone="info">{t('admin.sb_owner_only')}</Alert>
    </>
  );
  return (
    <>
      <PageHeader title={t('admin.nav_support_bundle')} description={t('admin.sb_sub')}
        actions={<Button variant={b ? 'secondary' : 'primary'} icon={<FileArchive />} loading={make.isPending} onClick={() => make.mutate()}>{t(b ? 'admin.sb_make_again' : 'admin.sb_make')}</Button>} />
      <div className="space-y-5">
        {make.isError && <Alert tone="danger">{(make.error as Error).message}</Alert>}
        <div className="grid items-stretch gap-5 lg:grid-cols-2">
          <Card className="h-full">
            <CardHeader icon={<FileText />} title={t('admin.sb_in_title')} />
            <CardBody><ul className="list-disc space-y-1.5 pl-5 text-sm text-text-2">{[1, 2, 3, 4, 5, 6].map((n) => <li key={n}>{t(`admin.sb_in_${n}`)}</li>)}</ul></CardBody>
          </Card>
          <Card className="h-full">
            <CardHeader icon={<ShieldCheck />} title={t('admin.sb_out_title')} />
            <CardBody><ul className="list-disc space-y-1.5 pl-5 text-sm text-text-2">{[1, 2, 3, 4, 5].map((n) => <li key={n}>{t(`admin.sb_out_${n}`)}</li>)}</ul></CardBody>
          </Card>
        </div>
        <Card>
          <CardHeader icon={<FileArchive />} title={t('admin.sb_preview_title')}
            description={b ? t('admin.sb_preview_sub', { n: b.files.length, size: fmtBytes(b.bytes), values: b.replaced_values.toLocaleString(lang), min: b.keeps_minutes }) : t('admin.sb_preview_none')}
            actions={b && <Button variant="primary" icon={<Download />} onClick={() => { location.href = `/api/admin/support-bundle/${b.id}/download`; }}>{t('admin.download')}</Button>} />
          {!b ? <EmptyState icon={<FileArchive />} title={t('admin.sb_empty')} description={t('admin.sb_empty_sub')} /> : (
            <div className="grid gap-0 md:grid-cols-[16rem_1fr]">
              <ul className="border-b border-border p-2 md:border-r md:border-b-0">
                {b.files.map((x, i) => (
                  <li key={x.name}>
                    <button type="button" onClick={() => setOpen(i)} aria-current={i === open}
                      className={cn('flex w-full items-center justify-between gap-2 rounded-md px-3 py-2 text-left text-sm hover:bg-surface-2', i === open ? 'bg-surface-2 font-medium text-text' : 'text-text-2')}>
                      <span className="truncate">{x.name}</span>
                      <span className="tabular shrink-0 text-xs text-muted">{fmtBytes(new Blob([x.text]).size)}</span>
                    </button>
                  </li>
                ))}
              </ul>
              <pre className="max-h-[32rem] min-w-0 overflow-auto p-4 text-xs leading-relaxed whitespace-pre-wrap text-text" tabIndex={0} aria-label={file?.name}>{file?.text || t('admin.sb_file_empty')}</pre>
            </div>
          )}
        </Card>
        <Alert tone="info" title={t('admin.sb_help_title')}>{t('admin.sb_help')}</Alert>
      </div>
    </>
  );
}
