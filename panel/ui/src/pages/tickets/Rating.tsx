import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Star } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { Button, Card, CardBody, Textarea, cn, useToast } from '../../components/ui';

export function Stars({ value, onChange, size = 'sm' }: { value: number; onChange?: (v: number) => void; size?: 'sm' | 'lg' }) {
  const { t } = useI18n();
  const [hover, setHover] = useState(0);
  const shown = hover || value;
  return (
    <span className="inline-flex items-center gap-0.5" onMouseLeave={() => setHover(0)} role={onChange ? 'radiogroup' : undefined} aria-label={t('ui.rating')}>
      {[1, 2, 3, 4, 5].map((n) => {
        const icon = <Star className={cn(size === 'lg' ? 'size-7' : 'size-4', n <= shown ? 'fill-warning text-warning' : 'text-border-strong')} />;
        return onChange ? (
          <button key={n} type="button" role="radio" aria-checked={value === n} aria-label={t('ui.rating_n', { n })}
            onMouseEnter={() => setHover(n)} onClick={() => onChange(n)} className="rounded p-0.5 focus-visible:ring-2">{icon}</button>
        ) : <span key={n}>{icon}</span>;
      })}
    </span>
  );
}

/** Rating of a resolved ticket by the one who asked (1–5 stars and a comment). */
export function RateBox({ url, onDone, prefix = 'admin' }: { url: string; onDone?: () => void; prefix?: 'admin' | 'account' }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [rating, setRating] = useState(0);
  const [comment, setComment] = useState('');
  const [sent, setSent] = useState(false);
  const save = useMutation({
    mutationFn: () => api('POST', url, { rating, comment }),
    onSuccess: () => { setSent(true); qc.invalidateQueries(); onDone?.(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  if (sent) return <Card><CardBody className="text-center text-[14px] text-text-2">{t(`${prefix}.tk_rate_thanks`)}</CardBody></Card>;
  return (
    <Card>
      <CardBody className="space-y-3 scroll-mt-20"><span id="rate" />
        <div className="text-[14px] font-medium text-text">{t(`${prefix}.tk_rate_title`)}</div>
        <Stars value={rating} onChange={setRating} size="lg" />
        {rating > 0 && (
          <>
            <Textarea rows={2} maxLength={1000} value={comment} onChange={(e) => setComment(e.target.value)} placeholder={t(rating <= 2 ? `${prefix}.tk_rate_bad_ph` : `${prefix}.tk_rate_ph`)} />
            <div className="flex justify-end"><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{t(`${prefix}.tk_rate_send`)}</Button></div>
          </>
        )}
      </CardBody>
    </Card>
  );
}
