import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { ArrowRight, Coins, Gift, Landmark, Store, TicketPercent } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Alert, buttonClass, Card, CardBody, CardGrid, CardHeader, type Accent } from '../components/ui';

function LinkCard({ icon, accent, title, text, tab }: { icon: ReactNode; accent: Accent; title: string; text: string; tab: string }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={icon} accent={accent} title={title} description={text} />
      <CardBody className="flex justify-end">
        <Link to={`/storefronts?tab=${tab}`} className={buttonClass({ size: 'sm' })}>{t('admin.set_shop_open')}<ArrowRight /></Link>
      </CardBody>
    </Card>
  );
}

/** Settings › Shop & Payment: these settings are pages of the shop; here is the way to each. */
export function ShopSettingsLinks() {
  const { t } = useI18n();
  return (
    <div className="space-y-5">
      <Alert tone="info">{t('admin.set_shop_intro')}</Alert>
      <CardGrid cols={3}>
        <LinkCard icon={<Landmark />} accent="blue" title={t('admin.shop_tab_payments')} text={t('admin.set_shop_payments')} tab="setup" />
        <LinkCard icon={<Coins />} accent="teal" title={t('admin.sfb_currencies')} text={t('admin.set_shop_currencies')} tab="setup" />
        <LinkCard icon={<Store />} accent="violet" title={t('admin.sf_title')} text={t('admin.set_shop_fronts')} tab="storefronts" />
        <LinkCard icon={<TicketPercent />} accent="amber" title={t('admin.coupons')} text={t('admin.set_shop_coupons')} tab="coupons" />
        <LinkCard icon={<Gift />} accent="green" title={t('admin.rw_tab')} text={t('admin.set_shop_rewards')} tab="rewards" />
        <LinkCard icon={<Coins />} accent="orange" title={t('admin.credit_packs')} text={t('admin.set_shop_packs')} tab="packs" />
      </CardGrid>
    </div>
  );
}
