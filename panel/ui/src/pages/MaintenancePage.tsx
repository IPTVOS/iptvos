import { Link } from 'react-router';
import { ArrowRight, DatabaseBackup, PackageCheck } from 'lucide-react';
import { UpdatePanel } from './Updates';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { Alert, Card, CardBody, CardGrid, CardHeader, PageHeader, buttonClass } from '../components/ui';

/** Maintenance › Updates (owner): the panel's version, its release channel and the update. The backups have their own page (BackupsPage). */
export function MaintenancePage() {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  return (
    <>
      <PageHeader title={t('admin.maint_title')} description={t('admin.maint_sub')} />
      {!isOwner ? <Alert tone="info">{t('admin.maint_owner_only')}</Alert> : <div className="space-y-5">
        <CardGrid cols={1}>
          <Card>
            <CardHeader icon={<PackageCheck />} accent="violet" title={t('admin.maint_update')} />
            <CardBody><UpdatePanel /></CardBody>
          </Card>
        </CardGrid>
        <Alert tone="info" action={<Link to="/backups" className={buttonClass({ size: 'sm' })}><DatabaseBackup className="size-4" aria-hidden />{t('admin.maint_backups_link')}<ArrowRight className="size-4" aria-hidden /></Link>}>
          {t('admin.updp_backup_first')}
        </Alert>
      </div>}
    </>
  );
}
