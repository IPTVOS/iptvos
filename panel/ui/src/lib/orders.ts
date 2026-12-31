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
