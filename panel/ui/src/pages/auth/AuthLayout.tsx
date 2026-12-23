import { CoreCredit } from '../../components/CoreCredit';
import type { ReactNode } from 'react';
import { LanguageMenu } from '../../components/LanguageMenu';
import { BrandMark } from '../../components/BrandMark';

/** Centered card used by every signed-out page. */
export function AuthLayout({ title, subtitle, children, footer }: {
  title: ReactNode; subtitle?: ReactNode; children: ReactNode; footer?: ReactNode;
}) {
  return (
    <div className="relative flex min-h-full items-center justify-center bg-bg px-4 py-12">
      <div className="absolute top-3 right-3"><LanguageMenu /></div>
      <div className="w-full max-w-sm">
        <div className="mb-8 flex justify-center"><BrandMark size="lg" /></div>
        <div className="rounded-xl border border-border bg-surface p-6 shadow-sm">
          <h1 className="text-lg font-semibold">{title}</h1>
          {subtitle && <p className="mt-1 text-sm text-muted">{subtitle}</p>}
          <div className="mt-5">{children}</div>
        </div>
        {footer && <div className="mt-5 text-center text-sm text-muted">{footer}</div>}
        <div className="mt-5 text-center"><CoreCredit /></div>
      </div>
    </div>
  );
}
