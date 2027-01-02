import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Zap } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import type { EngineCertificate } from './EngineCertificateCard';
import { START_BUFFERS, type StartBuffer } from '../lib/types';
import type { CertView, HostLoad, PreferMode, ServerDetail, ServerIP, ServerIssue } from '../lib/serverPage';
import { Button, Card, CardActions, CardBody, CardHeader, Field, Select, Switch, useConfirmAction, useToast } from '../components/ui';

// The stream servers' settings (#143, K-227): the viewer distribution, the
// bridge without the panel (K-251) and the play certificate. They sat folded on the Servers page; they live in
// Settings › Streaming now, so the Servers page is the server list alone.

export interface EngineServer {
  id: number; name: string; play_url: string; relay_addr: string; capacity: number; status: 'pending' | 'active' | 'cancelled';
  enrolled: boolean; connected: boolean; agent_version: string; protocol: number; viewers: number; sessions: number;
  channels_running: number; draining: boolean; last_report_at?: string | null; created_at: string;
  role: 'main' | 'lb' | 'proxy'; ssh_host: string; ssh_port: number;
  address_distribution?: 'failover' | 'round_robin'; proxy_direct?: boolean; // #190, #191
  prefer_mode?: PreferMode; prefer_countries?: string[] | null; prefer_asns?: number[] | null; // which viewers it prefers
  ssh_pinned?: boolean; // its SSH host key is saved: "Update agent" asks for no fingerprint
  ssh_key_first_use?: boolean; // the saved key was accepted on first use, not checked against a fingerprint
  play_at: string; // the play address in use (Main: its own, else the panel's)
  host: HostLoad | null; // the server's load (protocol 17); null: an older agent or no report
  // #145: Mbit/s (0: not set), the operator's drain, its addresses, its fullest disk, the data it sends to
  // viewers, and on the server page its details (lib/serverPage.ts)
  max_mbps: number; nic_mbps: number; drain: boolean; ips: ServerIP[] | null; disk_pct: number | null; out_bps: number;
  detail?: ServerDetail;
  // #156: the control stream's round trip in ms (protocol 19; null: away, an older agent or none yet) and an agent older than the panel
  ping_ms: number | null; behind: boolean;
  // #183: what the panel sees wrong with it; #182: on the server page, its certificate
  issues?: ServerIssue[] | null; cert?: CertView;
}
export type { HostLoad };
export interface EngineSettingsValues {
  distribution: 'weighted' | 'strict_rr'; link_url: string;
  bridge_minutes: number; // K-251: running viewers play on this long once a load balancer loses the panel (0–10)
  early_backup: boolean; // a main source that sends nothing at a start: the backup is opened beside it
  leave_poor: boolean; // a source with a still picture or without its sound is left for a better one
  live_pictures: boolean; // small still pictures of the running channels (components/LivePicture)
  start_buffer: StartBuffer; // what a new viewer of a running channel gets at once
  vod_pace: number; // movies and episodes go out at this multiple of their bitrate (0: as fast as the player reads)
}
export interface EngineOverview { settings: EngineSettingsValues; servers: EngineServer[]; certificate?: EngineCertificate; protocol: number }

export const ENGINE_KEY = ['engine-servers'];

/** The stream servers and their settings; `off` when the 2.0 engine is off on this panel (404). */
export function useEngineOverview(refetchInterval: number | false = 5_000) {
  const q = useQuery({ queryKey: ENGINE_KEY, queryFn: () => api<EngineOverview>('GET', '/api/admin/engine'), refetchInterval, retry: false });
  const off = q.error instanceof ApiError && q.error.status === 404;
  return { ...q, off };
}

/** The choices of a start buffer, for Settings and a channel's advanced options. */
export function StartBufferOptions() {
  const { t } = useI18n();
  return <>{START_BUFFERS.map((v) => (
    <option key={v} value={v}>{v === 'auto' ? t('admin.start_buffer_auto') : v === 'off' ? t('admin.off') : t('admin.start_buffer_seconds', { n: v })}</option>
  ))}</>;
}

/** The pace's choices: off, then multiples of a film's bitrate (the panel takes 3–10). */
const VOD_PACES = [0, 3, 5, 8];

/** The bridge's choices in minutes (K-251: 0–10, default 5). */
const BRIDGE_MINUTES = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10];

export function DistributionCard({ s }: { s: EngineSettingsValues }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const [dist, setDist] = useState(s.distribution);
  const [bridge, setBridge] = useState(s.bridge_minutes);
  const [early, setEarly] = useState(s.early_backup);
  const [poor, setPoor] = useState(s.leave_poor);
  const [pics, setPics] = useState(s.live_pictures);
  const [start, setStart] = useState(s.start_buffer);
  useEffect(() => { setStart(s.start_buffer); }, [s.start_buffer]);
  const [pace, setPace] = useState(s.vod_pace);
  const [busy, setBusy] = useState(false);
  useEffect(() => { setPace(s.vod_pace); }, [s.vod_pace]);
  useEffect(() => { setPics(s.live_pictures); }, [s.live_pictures]);
  useEffect(() => { setPoor(s.leave_poor); }, [s.leave_poor]);
  useEffect(() => { setEarly(s.early_backup); }, [s.early_backup]);
  useEffect(() => { setDist(s.distribution); }, [s.distribution]);
  useEffect(() => { setBridge(s.bridge_minutes); }, [s.bridge_minutes]);
  const viewers = dist !== s.distribution || bridge !== s.bridge_minutes || early !== s.early_backup || poor !== s.leave_poor; // what viewers notice
  const changed = viewers || pics !== s.live_pictures || start !== s.start_buffer || pace !== s.vod_pace;
  const confirmAction = useConfirmAction();
  const toast = useToast();
  const put = async () => {
    setBusy(true);
    try {
      await api('PUT', '/api/admin/engine/settings', { distribution: dist, bridge_minutes: bridge, early_backup: early, leave_poor: poor, live_pictures: pics, start_buffer: start, vod_pace: pace });
      void qc.invalidateQueries({ queryKey: ['live-pictures'] });
      await qc.invalidateQueries({ queryKey: ENGINE_KEY });
    }
    finally { setBusy(false); }
  };
  // the question is about the viewers; the pictures, the start buffer (the next viewer's) and the films' pace need none
  const save = () => (viewers
    ? confirmAction({ title: t('admin.es_settings_save'), description: t('admin.es_settings_save_desc'), action: put })
    : put().then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error')));
  return (
    <Card>
      <CardHeader icon={<Zap />} accent="blue" title={t('admin.es_settings')} description={t('admin.es_settings_sub')} />
      <CardBody className="space-y-5">
        <Field label={t('admin.es_distribution')} hint={t('admin.es_distribution_hint')}>
          {(id) => <Select id={id} value={dist} disabled={!canWrite} onChange={(e) => setDist(e.target.value as EngineSettingsValues['distribution'])}>
            <option value="weighted">{t('admin.es_dist_weighted')}</option>
            <option value="strict_rr">{t('admin.es_dist_strict')}</option>
          </Select>}
        </Field>
        <Field label={t('admin.es_bridge')} hint={t('admin.es_bridge_hint')}>
          {(id) => <Select id={id} value={String(bridge)} disabled={!canWrite} onChange={(e) => setBridge(Number(e.target.value))}>
            {BRIDGE_MINUTES.map((n) => <option key={n} value={n}>{n === 0 ? t('admin.es_bridge_now') : t('admin.es_bridge_min', { n })}</option>)}
          </Select>}
        </Field>
        <Field label={t('admin.es_pace')} hint={t('admin.es_pace_hint')}>
          {(id) => <Select id={id} value={String(pace)} disabled={!canWrite} onChange={(e) => setPace(Number(e.target.value))}>
            {[...new Set([...VOD_PACES, pace])].sort((a, b) => a - b).map((n) => <option key={n} value={n}>{n === 0 ? t('admin.es_pace_off') : t('admin.es_pace_x', { n })}</option>)}
          </Select>}
        </Field>
        <Switch checked={early} onChange={setEarly} disabled={!canWrite} label={t('admin.es_early')} description={t('admin.es_early_hint')} />
        <Switch checked={poor} onChange={setPoor} disabled={!canWrite} label={t('admin.es_poor')} description={t('admin.es_poor_hint')} />
        <Field label={t('admin.es_start_buffer')} hint={t('admin.es_start_buffer_hint')}>
          {(id) => <Select id={id} value={start} disabled={!canWrite} onChange={(e) => setStart(e.target.value as StartBuffer)}>
            <StartBufferOptions />
          </Select>}
        </Field>
        <Switch checked={pics} onChange={setPics} disabled={!canWrite} label={t('admin.es_pictures')} description={t('admin.es_pictures_hint')} />
      </CardBody>
      {canWrite && <CardActions><Button variant="primary" disabled={!changed} loading={busy} onClick={save}>{t('admin.save')}</Button></CardActions>}
    </Card>
  );
}
