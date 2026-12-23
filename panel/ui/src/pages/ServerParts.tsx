import { useI18n } from '../lib/i18n';
import { countryName, flag } from '../lib/countries';
import { mainIP, serverHost, type ServerIP } from '../lib/serverPage';
import type { EngineServer } from './EngineSettings';

// Pieces the Servers list and the server page share (#145, K-228): the address with its
// country. The state and the load are in ServerVitals.tsx (the 2.0 design language, #156).

/** The agents that restart on the panel's request (protocol 17). */
export const RESTART_PROTOCOL = 17;

/** The server's address: its SSH host, else the host of its play address (lib/serverPage serverHost). */
export const serverAddress = (s: EngineServer) => serverHost(s);

/** A flag and the ISO code; the country's name on hover. */
export function Country({ code }: { code?: string }) {
  const { lang } = useI18n();
  if (!code) return null;
  const name = countryName(code, lang);
  return <span title={name} className="whitespace-nowrap"><span aria-hidden className="mr-1">{flag(code)}</span><abbr title={name} className="no-underline">{code}</abbr></span>;
}

/** One address: the IP, its country, or "private" for an address inside its network. */
export function IPLine({ ip }: { ip: ServerIP }) {
  const { t } = useI18n();
  return (
    <span className="inline-flex min-w-0 flex-wrap items-center gap-x-2">
      <span className={ip.private ? 'tabular-nums text-muted' : 'tabular-nums text-text'}>{ip.ip}</span>
      {ip.private ? <span className="text-xs text-muted">{t('admin.srv_ip_private')}</span> : <span className="text-xs text-text-2"><Country code={ip.country} /></span>}
    </span>
  );
}

/** The list's address cell: the first public address with its country, how many more; all of them on hover. */
export function IPCell({ s }: { s: EngineServer }) {
  const { t, lang } = useI18n();
  const { ip, more } = mainIP(s.ips);
  if (!ip) { // an older agent, or not connected yet: the name it was added with
    const a = serverAddress(s);
    return <span className="tabular-nums text-text-2">{a || '–'}</span>;
  }
  const all = (s.ips ?? []).map((x) => `${x.ip}${x.country ? ` (${countryName(x.country, lang)})` : x.private ? ` (${t('admin.srv_ip_private')})` : ''}`).join('\n');
  return (
    <div className="min-w-0" title={all}>
      <p className="flex items-center gap-1.5 truncate">
        <span className={ip.private ? 'tabular-nums text-muted' : 'tabular-nums text-text'}>{ip.ip}</span>
        {more > 0 && <span className="rounded-full bg-surface-3 px-1.5 text-xs text-muted tabular-nums">+{more}</span>}
      </p>
      <p className="truncate text-xs text-text-2">{ip.private ? <span className="text-muted">{t('admin.srv_ip_private')}</span> : ip.country ? <Country code={ip.country} /> : '–'}</p>
    </div>
  );
}
