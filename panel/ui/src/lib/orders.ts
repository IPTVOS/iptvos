/**
 * A manual order that is closed: cancelled (invalid) or not paid in time (expired). Nobody paid
 * wrongly, so it reads as closed; an 11Pay order keeps the text of its invoice.
 */
export const closedManual = (o: { method: string; status: string }) => o.method === 'manual' && (o.status === 'invalid' || o.status === 'expired');

/** The parts of a delivery note: codes, comma separated, one with an amount in cents (too_much:1500). */
export const deliveryNotes = (note: string) => note.split(',').filter(Boolean).map((n) => {
  const [code, cents] = n.split(':');
  return { code, cents: Number(cents ?? 0) };
});

type SellerOrder = { kind: string; method: string; status: string; user_id: number | null; invoice_id: string };

/** A renewal, or an order of add-ons for a line, whose line was deleted: there is nothing left to deliver it to. */
export const lineGone = (o: Pick<SellerOrder, 'kind' | 'user_id'>) => (o.kind === 'renew' || o.kind === 'line_addons') && !o.user_id;

/**
 * What the seller can do with an order: confirm a payment by hand (manual ones, also closed ones for a
 * late payment, and unpaid ones of BTCPay, which the panel no longer asks), cancel it, or deliver a paid
 * one that failed (a reseller lacked credits, a package was gone) once that is solved.
 */
export function sellerActions(o: SellerOrder): ('confirm' | 'cancel' | 'deliver')[] {
  const btcpay = o.method === 'btcpay' && o.status !== 'paid';
  const byHand = btcpay || (o.method === 'manual' && ['pending', 'invalid', 'expired'].includes(o.status));
  const open = o.status === 'pending' || o.status === 'failed';
  if (lineGone(o)) return open && (btcpay || o.method === 'manual') ? ['cancel'] : [];
  return [
    ...(byHand ? ['confirm' as const, ...(open ? ['cancel' as const] : [])] : []),
    ...(o.status === 'failed' && (o.method === '11pay' ? !!o.invoice_id : o.method !== 'btcpay') ? ['deliver' as const] : []),
  ];
}
