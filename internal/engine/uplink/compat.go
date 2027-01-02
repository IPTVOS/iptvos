package uplink

import "time"

// ProtocolVersion is the version of the link's messages an agent speaks.
//
// Compatibility rule (N-1): Main and its agents may differ by one version
// during an update, in either direction. So the link only grows:
//   - message types and fields are only added, never removed, renamed or
//     given another meaning or type; a new field has a zero value that
//     means what the older version did
//   - a receiver ignores message types and fields it does not know (the
//     LB skips unknown control messages; JSON decoding drops unknown fields)
//   - a feature that needs both sides waits until every agent reports a
//     protocol (and agent_version) that has it; Main reads the version from
//     every report
//
// Version 2 (#32) added Report.Protocol and Report.Draining; version 3 (#45)
// the `channels` message (Main's channel list) and ReportSession.IP; version 4
// (#52) the `routes` message (the seed tree) and Report.Relays; version 5
// (#31) the recording fields of Channel and Report.Record; version 6 (#73)
// Report.ChannelStates, Processes, InBps and OutBps (the dashboard); version 7
// (#82) the `control` message, ReportSession.Bytes and UserAgent, and
// ChannelState.Failures, FailedSource and Tracks (the panel's admin views);
// version 8 (#81) the source schemes udp, rtmp(s), srt, MP4/FLV/MOV over
// http(s) and playout lists (Source.Playout): Main sends them only to agents
// of version 8; version 9 (#89) HLS sources (.m3u8) and
// Source.HLSMaxBandwidth: Main sends them only to agents of version 9; version
// 10 (#102) the channel settings of plan §8 (Channel.GenPTS … RestartOnEdit):
// an older agent ignores them and runs the channel as before; version 11
// (#108) the fingerprint: Channel.Fingerprint, the `fingerprint` message and
// Report.Overlays (an older agent ignores them: no marks, no visible text);
// version 12 (#114) Source.Provider, the `providers` message and
// Report.Providers (the provider connection limit for Direct Stream
// viewers), and Direct Stream channels in ChannelStates;
// version 13 (#113) added the `download_call` message, POST
// /lb/v1/download-reply and Report.DownloadClient; they were removed with
// the Usenet downloads (K-262) and the version number stays: Main sends no
// download call, and an older agent's Report.DownloadClient is ignored.
// version 14 (#119) the provider account pool: Source.Pool, the slot request
// (POST /lb/v1/slot, SlotRequest/SlotGrant) and Report.Slots. An older agent
// ignores Source.Pool and opens the source as Main sent it (counted, never
// refused, as on 12); version 15 (#122) larger download call bodies (removed
// with the Usenet downloads, K-262; the version number stays).
// version 16 (#131) ChannelState.Quality: frozen picture, no audio, silence
// and loops of a running channel (an older agent sends none: no flags).
// version 17 (#143) Report.Host (the server's CPU, memory, network and
// uptime; an older agent sends none: the Servers page shows "–") and the
// `agent_restart` message (Main offers "Restart agent" only to agents of
// version 17).
// version 18 (#145) HostLoad.Disks and HostLoad.Addrs (the server page's
// disks per mount and the server's addresses; an older agent sends none:
// the panel shows "–").
// version 19 (#156) Message.Seq on pings and POST /lb/v1/pong: the agent
// answers every numbered ping at once and Main keeps the round trip (the
// Servers page's ping). Main of 18 sends no number, so the agent does not
// answer; an agent of 18 does not answer either: the panel shows "–".
// version 20 (#181, #182) the `agent_update` message and Report.Update (the
// agent updates itself through the updater the installer set up; Main asks
// only agents of 20 whose report has Update) and Report.Cert (the
// certificate the agent serves; an older agent sends none: "–").
// version 21 (K-251, #188) the `policy` message (the bridge: how long running
// viewers play on once Main is gone; an older agent ignores it and keeps its
// own K-158 rule), Route.Fallback and RelayHop.Fallback (a relay whose parent
// cannot be reached reads the provider itself; an older agent waits for the
// parent). An agent of 21 admits no line login without Main and ignores
// `cache`, which Main no longer sends.
// version 22 (#189) HostLoad.NICMbps: the network card's link speed the
// agent detects (an older agent sends none: the panel uses the speed the
// operator typed, else shows none).
// version 23 (#190, #191) Message.CertName (a certificate for one play
// address, served by its name beside the play certificate), the `proxy`
// message (proxy servers: the stream servers behind a proxy, the proxies a
// stream server trusts with ViewerHeader), Report.NamedCerts and
// Report.Proxy. Main sends named certificates and proxied viewers only to
// agents of 23.
// version 24 (#147) the `main_moved` message: Main moved to another server,
// signed with its token key (moved.go); the agent checks the new address
// against its link CA, keeps it and connects there. An older agent ignores
// it and is re-pointed by hand (iptvos main-address).
// Version 25 adds peer enrollment pins, grant nonces and scoped archives.
// Version 26 adds Source.Proxy (a provider that is read through its HTTP
// proxy; an older agent reads it directly) and remote titles: a stream server
// passes a movie or an episode of a playlist on under /vod/remote/ and asks
// Main for its source (POST /lb/v1/vod-source, VODSourceRequest). Main sends
// viewers of remote titles only to agents of 26. VODFile.WantMedia and
// Report.VODMedia: what is in a home node's files (an older agent sends none).
// Version 27 adds ReportSession.QuietMS, SessionClose.Nonce and the control
// `yield`: Main tells sooner which channel a viewer left, ends a session no
// report shows yet, and takes the provider connection of a channel nobody
// watches. An older agent gets neither.
// Version 28 adds VODImport.Record: a part of a channel's recording becomes a
// library file. MsgPushes and Report.Pushes: channels sent on to other
// platforms. Playout.Zone: 24/7 channels with titles at fixed times.
// Channel.Transcode (an older agent passes the channel on as it is), the
// operator's own profiles and the server's limits (Message.Transcoding) and
// what a server converts with (Report.Transcode).
// Channel.KeepRunning (an older agent starts the channel on demand). Main
// asks only agents of 28 for these. VODFile.SubsRev, SubsURL and SubsAsk,
// Report.VODSubs: subtitles Main adds to a ready file (an older agent leaves
// the file as it is and reports none, and Main names no set to its mirrors).
// ChannelState.Input: damaged packets of
// the playing source (an agent that does not count them sends none).
// Channel.StartBuffer (an older agent starts viewers at the newest keyframe).
// Message.VODPace, VODFile.DurationMS and VODSource.DurationMS: films go out
// at about watching speed (an older agent sends them as fast as they are
// read). ReportSession.Size and Parts: the size of a playlist's title and the
// parts of a title's file that went out (an older agent sends none).
// ReportSession.Away: a live HLS player has left (an older agent does not say
// it, and Main waits a little longer).
// MsgVODWatch, VODStatus.Watch and VODReady.Folder: the panel manages a
// server's Watch Folders (an agent without VODStatus.Watch gets none of it
// and scans its config's folders).
// Channel.Ingest and Report.Ingest: a channel whose source is the operator's
// own encoder (Main sends one only to an agent whose report has Ingest).
// Channel.RecordMinutes, Channel.RecordYields and VODRecord.Partial: planned
// recordings. Main asks only agents of 28 for these.
// MsgVODCopies, VODStatus.Copies, PlayoutFile.Copy and PlayoutFile.Audio:
// 24/7 channels of titles in several formats and with a chosen sound
// language (an older agent gets none of it, plays the first sound track and
// leaves out the titles that differ from the first).
// MsgSourceProxies,
// Source.Via and Report.SourceProxies: sources go out through the operator's
// proxies, one or a group with failover (an agent whose report has no
// SourceProxies gets neither and keeps the single HTTP proxy of Source.Proxy;
// a source whose proxies it cannot use is not sent to it). POST
// /lb/v1/source-proxy: such an agent asks for one more connection of a proxy
// with a limit.
// MsgReachCheck and Report.ReachCheck: this server looks at the other servers'
// play addresses when Main asks. Report.TellsArrivals and Arrivals: which
// viewer tokens came to it (of an older agent Main does not say who arrives).
// MsgLogs and Report.Logs: the panel shows
// the last lines of an agent's log (an agent that does not say Logs is not
// asked). ReportSession.LagMS, StartMS, NeedBytes, Late and Missed: how well
// a viewer's connection keeps up (an older agent sends none).
// MPEG-DASH sources (an address ending in .mpd): an agent of 28 reads them;
// Main gives such a source to no older agent, which would read it as
// MPEG-TS, and says in the channel's state that the agent is too old.
// Channel.Qualities, ChannelState.Qualities and ReportSession.Quality: lower
// qualities of a channel in its HLS output (an older agent offers the channel
// as it comes and reports none).
const ProtocolVersion = 28

// SetLastContact carries the last contact with Main over an agent upgrade,
// so the new process applies the same rule for Main being away (and is not
// "never connected") until its own control stream is up.
func (c *Client) SetLastContact(t time.Time) {
	if t.IsZero() {
		return
	}
	// keep the monotonic reading: measured from now, not from the wall clock
	mono := time.Now().Add(-time.Since(t))
	if mono.After(time.Now()) {
		mono = time.Now()
	}
	c.lastContact.Store(&mono)
}
