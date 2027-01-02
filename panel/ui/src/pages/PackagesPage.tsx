import { useMemo } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { Boxes, Pencil, Plus, Puzzle, Radio, Trash2 } from 'lucide-react';
import { RestreamPackagesTab } from './RestreamPackages';
import { AddonsTab } from './Addons';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useBillingSetup, useBouquets, useDeletePackage, usePackages } from '../lib/queries';
import { fmtMoney } from '../lib/money';
import type { Package } from '../lib/types';
import {
  Badge, Button, Card, DataTable, actionsColumn, EmptyState, Menu, PageHeader, Tabs, useDeleteAction, type Column,
} from '../components/ui';

/** Line packages (resellers, shop, renewals) and restream packages: two kinds, two tables. */
export function PackagesPage() {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const tab = params.get('tab') === 'restream' ? 'restream' : params.get('tab') === 'addons' ? 'addons' : 'lines';
  return (
    <>
      <PageHeader title={t('admin.nav_packages')} description={t(tab === 'lines' ? 'admin.packages_sub' : tab === 'addons' ? 'admin.addons_sub' : 'admin.restream_sub')} />
      <Tabs<'lines' | 'addons' | 'restream'> value={tab} onChange={(v) => setParams(v === 'lines' ? {} : { tab: v })} className="mb-4" items={[
        { value: 'lines', label: t('admin.line_packages'), icon: <Boxes /> },
        { value: 'addons', label: t('admin.addons'), icon: <Puzzle /> },
        { value: 'restream', label: t('admin.restream_title'), icon: <Radio /> },
      ]} />
      {tab === 'lines' ? <LinePackages /> : tab === 'addons' ? <AddonsTab /> : <RestreamPackagesTab />}
    </>
  );
}

/** The line packages as a table; creating and editing happen on their own page (/packages/new, /packages/:id). */
function LinePackages() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const nav = useNavigate();
  const currency = useBillingSetup().data?.currency ?? 'EUR';
  const packages = usePackages();
  const bouquets = useBouquets();
  const del = useDeletePackage();
  const deleteWith = useDeleteAction();
  const bouquetName = useMemo(() => new Map((bouquets.data ?? []).map((b) => [b.id, b.name])), [bouquets.data]);
  const open = (p: Package) => nav(`/packages/${p.id}`);

  const remove = (p: Package) => deleteWith({
    title: t('admin.delete_package_title', { name: p.name }), description: p.line_count ? t('admin.delete_package_desc', { n: p.line_count }) : undefined,
    action: () => del.mutateAsync(p.id),
  });

  const columns: Column<Package>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (p) => p.name,
      cell: (p) => (
        <div className="flex items-center gap-2">
          <span className="font-medium">{p.name}</span>
          {p.is_trial && <Badge tone="info">{t('admin.trial_package')}</Badge>}
          {!p.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}
          {p.in_shop && p.price_cents > 0 && <Badge tone="success">{t('admin.in_shop')}</Badge>}
        </div>
      ),
    },
    { key: 'duration', header: t('admin.duration'), sortValue: (p) => (p.trial_hours ? p.trial_hours / 24 : p.duration_days), cell: (p) => (p.is_trial && p.trial_hours ? t('admin.trial_n_hours', { n: p.trial_hours }) : t('admin.n_days', { n: p.duration_days })) },
    { key: 'conn', header: t('admin.col_connections'), align: 'right', cell: (p) => p.max_connections || '∞' },
    { key: 'credits', header: t('admin.col_credits'), align: 'right', sortValue: (p) => p.credits, cell: (p) => (p.credits === 0 ? <span className="text-muted">{t('admin.free')}</span> : p.credits) },
    { key: 'price', header: t('admin.col_price'), align: 'right', sortValue: (p) => p.price_cents, cell: (p) => (p.price_cents ? <span className="tabular">{fmtMoney(p.price_cents, currency, lang)}</span> : <span className="text-muted">–</span>) },
    {
      // the count only: the names are the tooltip, the full list is on the package's page
      key: 'bouquets', header: t('admin.nav_bouquets'), hideBelow: 'md', sortValue: (p) => p.bouquet_ids.length,
      cell: (p) => p.bouquet_ids.length === 0 ? <span className="text-muted">{t('admin.all_channels')}</span>
        : <span title={p.bouquet_ids.map((id) => bouquetName.get(id) ?? '#' + id).join(', ')}><Badge tone="info">{t(p.bouquet_ids.length === 1 ? 'admin.pkg_bouquets_count_one' : 'admin.pkg_bouquets_count', { n: p.bouquet_ids.length })}</Badge></span>,
    },
    { key: 'lines', header: t('admin.nav_lines'), align: 'right', hideBelow: 'sm', sortValue: (p) => p.line_count, cell: (p) => p.line_count },
    actionsColumn(t('admin.actions'), (p) => canWrite && (
        <Menu label={t('admin.actions')} items={[
          { label: t('admin.edit'), icon: <Pencil />, onSelect: () => open(p) }, 'separator',
          { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(p) },
        ]} />
      ),
    ),
  ];

  return (
    <Card>
      {canWrite && <div className="flex justify-end border-b border-border px-4 py-3"><Button variant="primary" size="sm" icon={<Plus />} onClick={() => nav('/packages/new')}>{t('admin.new_package')}</Button></div>}
      <DataTable rows={packages.data} columns={columns} rowKey={(p) => p.id} loading={packages.isLoading}
        onRowClick={canWrite ? open : undefined}
        empty={<EmptyState icon={<Boxes />} title={t('admin.empty_packages')} description={t('admin.packages_sub')}
          action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => nav('/packages/new')}>{t('admin.new_package')}</Button>} />} />
    </Card>
  );
}
