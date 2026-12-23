import { useState, type ReactNode } from 'react';
import { Check, Copy, Eye, EyeOff } from 'lucide-react';
import { copyText } from '../../lib/clipboard';
import { useI18n } from '../../lib/i18n';
import { cn } from './cn';

/** Read-only value with a copy button (and optional reveal for secrets). */
export function CopyField({ label, value, secret, mono = true, copyLabel, copiedLabel, actions }: {
  label: ReactNode;
  value: string;
  secret?: boolean;
  mono?: boolean;
  copyLabel: string;
  copiedLabel: string;
  actions?: ReactNode;
}) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const [shown, setShown] = useState(!secret);
  const copy = async () => {
    if (await copyText(value)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    }
  };
  return (
    <div className="min-w-0 space-y-1.5">
      <div className="text-[13px] font-medium text-text-2">{label}</div>
      <div className="flex items-stretch overflow-hidden rounded-md border border-border-strong bg-surface-2">
        <div className={cn('min-w-0 flex-1 truncate px-3 py-2 text-[13px] text-text select-all', mono && 'font-mono')} title={shown ? value : undefined}>
          {shown ? value : '•'.repeat(Math.min(16, value.length))}
        </div>
        {secret && (
          <button type="button" onClick={() => setShown((s) => !s)} className="border-l border-border px-2.5 text-muted hover:bg-surface-3 hover:text-text" aria-label={t(shown ? 'ui.hide_secret' : 'ui.show_secret')} aria-pressed={shown}>
            {shown ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
          </button>
        )}
        <button type="button" onClick={copy}
          className={cn('inline-flex items-center gap-1.5 border-l border-border px-3 text-[13px] font-medium whitespace-nowrap transition-colors hover:bg-surface-3',
            copied ? 'text-success' : 'text-text-2')}>
          {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
          {copied ? copiedLabel : copyLabel}
        </button>
        {actions}
      </div>
    </div>
  );
}
