import { useQuery } from '@tanstack/react-query';
import { api } from './api';
import { formatLocale } from './format';
import type { TranscodeProfile, TranscodeSpec } from './types';

// The transcoding profiles: three built-in ones and the operator's own
// (Settings › Transcoding). A channel names one in its option `transcode`.

export const TRANSCODE_KEY = ['transcode-profiles'];

export interface TranscodeProfileList { profiles: TranscodeProfile[]; builtin: Record<string, number> }

export const useTranscodeProfiles = (enabled = true) => useQuery({
  queryKey: TRANSCODE_KEY, enabled, queryFn: () => api<TranscodeProfileList>('GET', '/api/admin/transcode-profiles'),
});

/** A new profile: what the built-in 720p does (store.DefaultTranscodeSpec). */
export const DEFAULT_SPEC: TranscodeSpec = {
  codec: 'h264', height: 720, fps: 0, quality: 23, max_kbps: 3500, keyframe: 2, deinterlace: true,
  audio_codec: 'aac', audio_kbps: 160, audio_channels: 2, normalize: false, hardware: 'auto',
  logo_corner: 'tr', logo_size: 10, logo_margin: 2, logo_opacity: 100,
};

/** The built-in profiles (ffsrc.Profiles): H.264 and AAC stereo, a graphics card if the server has one. */
export const BUILTIN: { key: string; spec: TranscodeSpec }[] = [
  { key: '1080p', spec: { ...DEFAULT_SPEC, height: 1080, max_kbps: 6000 } },
  { key: '720p', spec: { ...DEFAULT_SPEC } },
  { key: '480p', spec: { ...DEFAULT_SPEC, height: 480, max_kbps: 1500 } },
];

export const LIMITS = { quality: [16, 35], kbps: [200, 50000], keyframe: [1, 10], logoSize: [1, 50], logoMargin: [0, 20], logoOpacity: [10, 100] } as const;
export const HEIGHTS = [2160, 1440, 1080, 720, 576, 480, 360, 240];
export const FRAME_RATES = [24, 25, 30, 50, 60];
export const AUDIO_RATES = [64, 96, 128, 160, 192, 256, 320, 384, 448, 640];

/** The highest bit rate a codec makes of so many channels (store.MaxAudioKbps). */
export function maxAudioKbps(codec: TranscodeSpec['audio_codec'], channels: number): number {
  if (codec === 'ac3' || channels === 6) return 640;
  if (channels === 1) return 192;
  return codec === 'mp2' ? 384 : 320;
}

/** The lowest one (store.MinAudioKbps): AC-3's encoder refuses 5.1 sound below it. */
export function minAudioKbps(codec: TranscodeSpec['audio_codec'], channels: number): number {
  return codec === 'ac3' && channels === 6 ? 192 : 32;
}

/** The spec with what cannot go together put right: MP2 has no 5.1, a codec has a highest and a lowest bit rate. */
export function fitSpec(s: TranscodeSpec): TranscodeSpec {
  const audio_channels = s.audio_codec === 'mp2' && s.audio_channels === 6 ? 2 : s.audio_channels;
  const audio_kbps = Math.max(Math.min(s.audio_kbps, maxAudioKbps(s.audio_codec, audio_channels)), minAudioKbps(s.audio_codec, audio_channels));
  return { ...s, audio_channels, audio_kbps };
}

type T = (key: string, vars?: Record<string, string | number>) => string;

export const codecName = (c: string) => (c === 'hevc' ? 'H.265' : 'H.264');
export const audioName = (c: string) => (c === 'ac3' ? 'AC-3' : c === 'mp2' ? 'MP2' : 'AAC');

/** One line for lists and menus: "H.264, up to 720p, 3500 kbit/s". */
export function specLine(s: TranscodeSpec, t: T): string {
  return [codecName(s.codec), s.height ? t('admin.tc_up_to', { p: `${s.height}p` }) : t('admin.tc_source_size'), `${s.max_kbps} kbit/s`].join(', ');
}

/** What comes out, in plain sentences (the profile form's preview). */
export function specWords(s: TranscodeSpec, hasLogo: boolean, t: T): string[] {
  const out = [
    t('admin.tc_w_picture', {
      codec: codecName(s.codec),
      size: s.height ? t('admin.tc_w_height', { n: s.height }) : t('admin.tc_w_height_src'),
      fps: s.fps ? t('admin.tc_w_fps', { n: s.fps }) : t('admin.tc_w_fps_src'),
      kbps: s.max_kbps,
    }),
    t('admin.tc_w_keyframe', { n: s.keyframe }),
  ];
  if (s.deinterlace) out.push(t('admin.tc_w_deinterlace'));
  out.push(t('admin.tc_w_sound', { codec: audioName(s.audio_codec), channels: t(`admin.tc_ch_${s.audio_channels}`), kbps: s.audio_kbps }));
  if (s.normalize) out.push(t('admin.tc_w_normalize'));
  out.push(t(`admin.tc_w_hw_${s.hardware}`));
  if (hasLogo) out.push(t('admin.tc_w_logo', { corner: t(`admin.tc_corner_${s.logo_corner}`), size: s.logo_size, opacity: s.logo_opacity }));
  // what a viewer pulls at most: picture and sound at their highest rate
  out.push(t('admin.tc_w_data', { gb: (((s.max_kbps + s.audio_kbps) * 3600) / 8 / 1e6).toLocaleString(formatLocale(), { maximumFractionDigits: 1 }) }));
  return out;
}

/** The name a channel's transcode option shows: a built-in one, an own one, or "deleted". */
export function profileLabel(key: string, list: TranscodeProfile[] | undefined, t: T): string {
  if (BUILTIN.some((b) => b.key === key)) return t('admin.adv_transcode_to', { p: key });
  return list?.find((p) => p.key === key)?.name ?? t('admin.tc_unknown');
}
