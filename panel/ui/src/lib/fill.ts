// A message's placeholders ({name}) filled in – the part of useI18n().t that needs no React.

export type MessageVars = Record<string, string | number>;

/**
 * `msg` with every {key} replaced by the caller's `vars` or, where they have none, by the
 * provider's `globals` (the sales site's {price_from}, {tb_price} …; a getter is read at the
 * moment, so a price follows the language shown). A key nobody gives stays as it is written.
 */
export function fillMessage(msg: string, vars?: MessageVars, globals?: MessageVars): string {
  if ((!vars && !globals) || !msg.includes('{')) return msg;
  return msg.replace(/\{(\w+)\}/g, (whole, k: string) => (vars && k in vars ? String(vars[k]) : globals && k in globals ? String(globals[k]) : whole));
}
