package epg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"io"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	keepPast   = store.EPGKeepPast
	keepFuture = 8 * 24 * time.Hour // and ahead
)

// downloadLimit: the time one guide may take from the request to its last
// byte. A guide is stored while it is read, so this covers the database's
// work on it too – 5 minutes, as it was for the download alone, would be
// short for the largest guides on a busy database.
const downloadLimit = 30 * time.Minute

// The size limits of a guide: as it is sent (packed or not) and as XML once
// unpacked (what a small packed file may turn into). Past either the import
// fails with ErrTooLarge and the guide before stays. They bound the download
// and the rows of one guide – not the panel's memory, which no longer follows
// the size of a guide (ParseEach).
var (
	maxGuide    int64 = 512 << 20
	maxUnpacked int64 = 8 << 30
)

type Service struct {
	st     *store.Store
	log    *i18n.Logger
	client *http.Client
	via    GuideClient // SetGuideClient
	mu     sync.Mutex
	busy   map[int]bool

	uploads   string           // the folder of uploaded guides (upload.go)
	autoMapOn func() bool      // map channels without EPG id after imports
	keepLangs func() []string  // the languages texts are kept in besides the first (SetLanguages)
	iptvos    iptvosState      // IPTV OS EPG (iptvos.go)
	partial   map[int][]string // source id -> the countries its last pack import had to leave out (packs.go)
	noteMu    sync.Mutex       // the note of the imports that run (settingImporting): one writer at a time
	cutOffOK  bool             // the imports the process before did not live to finish are recorded (interrupted)
	stopping  bool             // the panel stops in order: nothing is noted any more (Stopping)
}

func New(st *store.Store, log *i18n.Logger) *Service {
	return &Service{st: st, log: log, client: webhooks.SourceClient(downloadLimit, nil), busy: map[int]bool{}, partial: map[int][]string{}}
}

// GuideClient gives the client for a guide that is a provider's and goes out
// through the provider's proxies (nil: none of them; done ends its use).
type GuideClient func(ctx context.Context, url string, timeout time.Duration) (c *http.Client, done func(), err error)

// SetGuideClient plugs in the providers.
func (s *Service) SetGuideClient(f GuideClient) { s.via = f }

var (
	ErrBusy       = errors.New("this source is already being imported")
	ErrNoChannels = errors.New("the guide contains no channels")
	// ErrInterrupted: the panel ended while the import ran and could not note
	// why (killed for its memory, a crash, the power). Recorded at the next start.
	ErrInterrupted = errors.New("the import was cut off: the panel stopped while it ran")
)

// settingImporting: [source ids] whose import runs now. Written before an
// import begins and after it ends, whatever its end, and emptied when the
// panel stops in order (Stopping: an update, a restart – such an import is
// simply due again). An id still there when the panel starts belongs to an
// import that took the process with it (#551: a guide too large for the
// panel's memory) or went with it (a crash, the power): it is recorded as
// failed, so it waits the hour a failed import waits (store.DueEPGSources)
// instead of starting again with every start of the panel.
const settingImporting = "epg.importing"

// noteImporting writes the imports running now. As well as it can: without
// the note an import cut off is due again at once, as it was before.
func (s *Service) noteImporting(ctx context.Context) {
	s.noteMu.Lock()
	defer s.noteMu.Unlock()
	s.mu.Lock()
	ids := make([]int, 0, len(s.busy))
	for id := range s.busy {
		ids = append(ids, id)
	}
	stopping := s.stopping
	s.mu.Unlock()
	if stopping {
		return
	}
	sort.Ints(ids)
	b, _ := json.Marshal(ids)
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = s.st.SetSetting(wctx, settingImporting, string(b))
}

// Stopping is called when the panel stops in order, before it ends: the
// imports that run end with it and are no failures, so their note goes.
func (s *Service) Stopping(ctx context.Context) {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	s.noteMu.Lock() // after a write that is on its way
	defer s.noteMu.Unlock()
	_ = s.st.SetSetting(ctx, settingImporting, "[]")
}

// interrupted records the imports the process before left unfinished as
// failed: once per process, before its first import (tried again until the
// note could be read).
func (s *Service) interrupted(ctx context.Context) {
	s.noteMu.Lock()
	defer s.noteMu.Unlock()
	if s.cutOffOK {
		return
	}
	raw, err := s.st.Setting(ctx, settingImporting, "")
	if err != nil {
		return
	}
	s.cutOffOK = true
	var ids []int
	if raw == "" || json.Unmarshal([]byte(raw), &ids) != nil || len(ids) == 0 {
		return
	}
	for _, id := range ids {
		src, err := s.st.EPGSourceByID(ctx, id)
		if err != nil {
			continue // deleted since
		}
		_ = s.st.EPGFetchFailed(ctx, id, ErrInterrupted.Error())
		s.log.Warn("log.epg_import_interrupted", "source", src.Name)
	}
	_ = s.st.SetSetting(ctx, settingImporting, "[]")
}

const downloadFailed = "download failed: " // + HTTP status ("404 Not Found")

// Reason names a failed import, as stored in a source's last_error, by its
// translation key (and the key's arguments), so the panel shows it in the
// admin's language. The stored text stays as it is for the log; anything not
// recognized is error.epg_failed.
func Reason(msg string) (string, []string) {
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(msg, p) {
				return true
			}
		}
		return false
	}
	switch {
	case msg == ErrNotEntitled.Error():
		return "error.epg_not_entitled", nil
	case msg == ErrNotLinked.Error():
		return "error.epg_not_linked", nil
	case msg == ErrIPTVOSOff.Error():
		return "error.epg_iptvos_off", nil
	case msg == ErrUploadGone.Error():
		return "error.epg_upload_gone", nil
	case msg == ErrNotGuide.Error():
		return "error.epg_not_xmltv", nil
	case has(ErrNoChannels.Error()):
		return "error.epg_no_channels", nil
	case has(ErrNoProgrammes.Error()):
		return "error.epg_no_programmes", nil
	case has(ErrCharset.Error()):
		return "error.epg_charset", nil
	case msg == ErrInterrupted.Error():
		return "error.epg_interrupted", nil
	case has(ErrTooLarge.Error()):
		return "error.epg_too_large", nil
	case strings.HasPrefix(msg, downloadFailed):
		code, _, _ := strings.Cut(strings.TrimPrefix(msg, downloadFailed), " ")
		return "error.epg_http", []string{"status", code}
	case has("deadline exceeded", "Client.Timeout", "i/o timeout"):
		return "error.epg_timeout", nil
	case has("no such host", "connection refused", "network is unreachable", "no route to host", "connection reset"):
		return "error.epg_unreachable", nil
	case has("x509:", "tls:"):
		return "error.epg_tls", nil
	case has("the download broke off"):
		return "error.epg_broke_off", nil
	case has("XML syntax error", "gzip:", "unexpected EOF"):
		return "error.epg_not_xmltv", nil
	}
	return "error.epg_failed", nil
}

// Import downloads and stores one source.
func (s *Service) Import(ctx context.Context, src *store.EPGSource) (int, int, error) {
	s.interrupted(ctx)
	s.mu.Lock()
	if s.busy[src.ID] {
		s.mu.Unlock()
		return 0, 0, ErrBusy
	}
	s.busy[src.ID] = true
	s.mu.Unlock()
	s.noteImporting(ctx) // before the first byte: an import that ends the process is known at the next start
	defer func() {
		s.mu.Lock()
		delete(s.busy, src.ID)
		s.mu.Unlock()
		s.noteImporting(ctx)
	}()

	failed := func(err error) (int, int, error) {
		if ctx.Err() != nil { // the panel is stopping (an update): not a failure of the guide; it is due again at the next start
			return 0, 0, err
		}
		_ = s.st.EPGFetchFailed(context.WithoutCancel(ctx), src.ID, err.Error())
		if !(errors.Is(err, ErrNotEntitled) && src.LastError == err.Error()) { // a module that ended: logged once, not hourly
			s.log.Warn("log.epg_import_failed", "source", src.Name, "error", err.Error())
		}
		return 0, 0, err
	}
	// IPTV OS EPG without the module (the trial or the subscription ended):
	// no request at all, the guide imported before stays
	if _, ok := IPTVOSCountry(src.URL); ok {
		if _, err := s.iptvosAccess(ctx); err != nil {
			return failed(err)
		}
	}
	// The guide goes to the database part by part while it is read (ParseEach,
	// store.ReplaceEPGParts), a pack country after country: neither a guide nor
	// a country of one is ever in memory as a whole. The guide before stays
	// until the last part is in.
	packCode := ""
	if code, ok := IPTVOSCountry(src.URL); ok && IsPack(code) {
		packCode = code
	}
	var pack packRead
	var fetchErr, storeErr error // the guide's (recorded as a failed import) and the database's (returned, never recorded)
	var read Parsed
	anything := false
	var until time.Time // the end of the last programme read
	nc, np, err := s.st.ReplaceEPGParts(ctx, src.ID, func(parts *store.EPGParts) error {
		put := func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
			anything = anything || len(cs) > 0
			for i := range ps {
				if ps[i].Stop.After(until) {
					until = ps[i].Stop
				}
			}
			storeErr = parts.Add(cs, ps)
			return storeErr
		}
		var err error
		if packCode != "" {
			pack, err = s.eachPackCountry(ctx, packCode, put, parts.Group, func(ids map[string]bool, damage error, until time.Time) error {
				return s.worthIt(ctx, src, damage, until, parts, ids)
			})
			if parts.Partial = len(pack.skipped)+len(pack.damaged) > 0; parts.Partial {
				parts.Keep = pack.keep
			}
		} else {
			read, err = s.fetch(ctx, src.URL, put)
			parts.Zone, parts.UnknownZone = read.Zone, read.Unknown
		}
		if err == nil && anything && packCode == "" {
			parts.Partial = read.Damage != nil
			err = s.worthIt(ctx, src, read.Damage, until, parts, nil)
		}
		if storeErr == nil {
			fetchErr = err
		}
		return err
	})
	switch {
	case err == nil && nc == 0:
		return failed(ErrNoChannels)
	case err != nil && fetchErr != nil:
		return failed(fetchErr)
	case err != nil:
		return 0, 0, err
	}
	s.mu.Lock()
	if len(pack.skipped) > 0 { // imported without these countries: the log says so
		s.partial[src.ID] = pack.skipped
	} else {
		delete(s.partial, src.ID) // complete, no longer a pack, or never one
	}
	s.mu.Unlock()
	if len(pack.skipped) > 0 {
		s.log.Warn("log.epg_pack_partial", "source", src.Name, "countries", strings.Join(pack.skipped, ", "))
	}
	if read.Damage != nil {
		s.log.Warn("log.epg_damaged_used", "source", src.Name, "error", read.Damage.Error())
	}
	if now := time.Now().Add(-offsetOf(src)); !until.After(now) { // used, for want of a better one: the source says that it has run out
		if ahead, err := s.st.EPGReach(ctx, src.ID, now); err == nil && len(ahead) == 0 { // of a pack another country may have stayed
			_ = s.st.EPGFetchFailed(context.WithoutCancel(ctx), src.ID, ErrNoProgrammes.Error())
		}
	}
	s.log.Info("log.epg_imported", "source", src.Name, "channels", fmt.Sprint(nc), "programmes", fmt.Sprint(np))
	s.MapNew(ctx)
	return nc, np, nil
}

func offsetOf(src *store.EPGSource) time.Duration { return time.Duration(src.TimeOffset) * time.Minute }

// worthIt decides whether the guide just read (damage: why it could not be
// read to its end, until: its last programme's end, ids: the channels of the
// country of a pack, nil = every one) replaces the one before;
// nil = yes. A whole one with programmes from now on always does. While the
// one before still has some, a guide that has run out never does, and a
// damaged one only when it reaches as far: 9 of 10 channels that have
// listings ahead keep them as long. When the one before has run out, whatever
// could be read is more than nothing.
func (s *Service) worthIt(ctx context.Context, src *store.EPGSource, damage error, until time.Time, parts *store.EPGParts, ids map[string]bool) error {
	now := time.Now().Add(-offsetOf(src)) // as the source counts it
	ahead := until.After(now)
	if ahead && damage == nil {
		return nil
	}
	before, err := s.st.EPGReach(ctx, src.ID, now)
	if err != nil {
		return err
	}
	if ids != nil {
		maps.DeleteFunc(before, func(id string, _ time.Time) bool { return !ids[id] })
	}
	if len(before) == 0 {
		return nil
	}
	if !ahead {
		return ErrNoProgrammes
	}
	if errors.Is(damage, ErrCharset) {
		return damage
	}
	reach, err := parts.Reach(now)
	if err != nil {
		return err
	}
	kept := 0
	for ch, end := range before {
		if !reach[ch].Before(end) {
			kept++
		}
	}
	if kept*10 < len(before)*9 {
		return damage
	}
	return nil
}

// bodyReader remembers how a download ended: one that breaks off (the
// connection, the time limit, the panel stopping) is recorded as that, not as
// the damaged file it looks like to the parser.
type bodyReader struct {
	r   io.Reader
	err error
}

func (b *bodyReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

// fetch downloads a guide and hands it to emit part by part as it arrives
// (ParseEach says what emit gets). Parts may have been handed over when it
// fails: the download broke off, the guide is too large, or emit failed.
func (s *Service) fetch(ctx context.Context, url string, emit func([]store.EPGChannel, []store.EPGProgramme) error) (read Parsed, err error) {
	if IsUpload(url) {
		return s.readUpload(url, emit)
	}
	cc, iptvos := IPTVOSCountry(url)
	if iptvos && IsPack(cc) {
		return read, errors.New("a pack of IPTV OS EPG is imported country by country") // Import does (packs.go)
	}
	if iptvos { // IPTV OS EPG: the signed address now
		u, err := s.iptvosURL(ctx, cc+".xml.gz")
		if err != nil {
			return read, err
		}
		url = u
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return read, err
	}
	req.Header.Set("User-Agent", "IPTVOS-EPG/1.0")
	req.Header.Set("Accept-Encoding", "gzip") // Parse handles gzip itself
	client := s.client
	if iptvos {
		client = s.noRedirect() // the signature goes nowhere but the address IPTV OS named
	} else if s.via != nil {
		c, done, err := s.via(ctx, url, downloadLimit)
		if err != nil {
			return read, err
		}
		if c != nil {
			client = c
			defer done()
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		if iptvos {
			err = withoutAddress(err) // the signed address is not stored with the error
		}
		return read, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if iptvos && resp.StatusCode == http.StatusForbidden {
			s.forgetIPTVOSAccess() // a signature the Worker no longer takes: a new one next time
		}
		return read, errors.New(downloadFailed + resp.Status)
	}
	now := time.Now()
	body := &bodyReader{r: resp.Body}
	var emitErr error
	read, err = ParseEachIn(&capReader{r: body, left: maxGuide}, now.Add(-keepPast), now.Add(keepFuture), s.languages(), func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
		emitErr = emit(cs, ps)
		return emitErr
	})
	if body.err != nil && emitErr == nil && !errors.Is(err, ErrTooLarge) {
		return read, fmt.Errorf("the download broke off: %w", body.err)
	}
	return read, err
}

// Run imports due sources every few minutes (after start-up as well).
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	s.interrupted(ctx) // before the first round: an import that ended the process before is not due at once
	for {
		s.resumeIPTVOS(ctx) // the EPG module just started: its sources at once
		due, err := s.st.DueEPGSources(ctx)
		if err == nil {
			for i := range due {
				if ctx.Err() != nil {
					return
				}
				_, _, _ = s.Import(ctx, &due[i])
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---- mapping ----------------------------------------------------------------------

// countryOf reads the country from an EPG id: "ZDF.de" -> de, "CNN.HD.us2"
// -> us (epgshare01 numbers its regional lists), "BBC.One.gb" -> uk.
func countryOf(id string) string {
	i := strings.LastIndex(id, ".")
	if i <= 0 {
		return ""
	}
	code := strings.TrimRight(strings.ToLower(id[i+1:]), "0123456789")
	if len(code) != 2 && code != "int" {
		return ""
	}
	if code == "gb" {
		code = "uk"
	}
	return code
}

// channelKeys: "ZDF" with id "ZDF.de" -> ["de:zdf"]; the first key is the
// exact one, further keys drop filler words ("Fox News Channel" -> foxnews).
// Ids without a country suffix give bare name keys, a name without a letter
// or digit an empty one.
func channelKeys(c store.EPGChannel) []string {
	uhd := names.IsUHD(c.Name) || names.IsUHD(strings.ReplaceAll(c.ChannelID, ".", " "))
	code := countryOf(c.ChannelID)
	var out []string
	for _, k := range names.Variants(c.Name) {
		if k == "" {
			return []string{""}
		}
		if uhd {
			k += "uhd"
		}
		if code != "" {
			k = code + ":" + k
		}
		out = append(out, k)
	}
	return out
}

func channelKey(c store.EPGChannel) string { return channelKeys(c)[0] }

// streamKeys are the lookup keys of a channel name, exact first ("" = none).
func streamKeys(name string) []string {
	prefix, _ := names.Split(name)
	bare := name
	if prefix != "" {
		if i := strings.IndexAny(name, ":|"); i >= 0 {
			bare = name[i+1:]
		}
	}
	var out []string
	for _, k := range names.Variants(bare) {
		if k == "" {
			return []string{""}
		}
		if names.IsUHD(name) {
			k += "uhd"
		}
		if prefix != "" {
			k = prefix + ":" + k
		}
		out = append(out, k)
	}
	return out
}

// tvgCountry is the country an EPG id names ("sport1.fr" -> fr), "" for an
// ending that is none ("sport1.4k") or usually means something else (hd is no
// country, sd and tv are).
func tvgCountry(id string) string {
	c := countryOf(id)
	if packOf[c] == "" || c == "sd" || c == "tv" {
		return ""
	}
	return c
}

type MapResult struct {
	Checked   int            `json:"checked"`
	Mapped    int            `json:"mapped"`
	Already   int            `json:"already"`   // id already correct (or kept: no better name match)
	Corrected int            `json:"corrected"` // had an id of another channel (wrong provider tvg-id)
	NoMatch   int            `json:"no_match"`
	Samples   []MapSample    `json:"samples"`
	BySource  map[string]int `json:"by_source"`
	Applied   bool           `json:"applied"`
	Unmatched []string       `json:"unmatched"`
	// Unsure: channels the matcher found a guide for without being sure
	// (match.go). They are suggestions: nothing is linked.
	Unsure int `json:"unsure"`
}

type MapSample struct {
	Stream    string `json:"stream"`
	OldID     string `json:"old_id,omitempty"`
	ChannelID string `json:"channel_id"`
	EPGName   string `json:"epg_name"`
	Source    string `json:"source"`
}

// AutoMap assigns EPG ids to live channels by country prefix + normalized
// name. A name match wins over an existing id: provider playlists often carry
// wrong tvg-ids (a Sky channel pointing at Das.Erste.de). Channels without a
// name match keep a known id, and an id chosen by hand always stays. The
// country of the id counts where the name has none; without the admin
// (AutoMapNew) a guide whose id names another country is no match, whatever the
// name says. With apply false it only reports.
func (s *Service) AutoMap(ctx context.Context, apply bool) (*MapResult, error) {
	return s.autoMap(ctx, apply, false, apply)
}

// Suggest looks for suggestions again and links nothing.
func (s *Service) Suggest(ctx context.Context) (*MapResult, error) {
	return s.autoMap(ctx, false, false, true)
}

// AutoMapNew maps only channels without a guide (after an import): those
// without an EPG id, and those whose id, usually the tvg-id of a playlist, no
// source has. An id some source has, a disabled one too, or had until lately
// (store.AllEPGIDs) is never changed without the admin's preview.
func (s *Service) AutoMapNew(ctx context.Context) (*MapResult, error) {
	return s.autoMap(ctx, true, true, true)
}

// autoMap: suggest = what the matcher is not sure of replaces the list of
// suggestions.
func (s *Service) autoMap(ctx context.Context, apply, onlyNew, suggest bool) (*MapResult, error) {
	chans, err := s.st.AllEPGChannels(ctx) // best source first
	if err != nil {
		return nil, err
	}
	byKey := map[string]store.EPGChannel{}
	known := map[string]bool{}
	keyOf := map[string]string{}            // channel id -> name key (best source)
	folded := map[string]store.EPGChannel{} // by the id in lower case
	for _, c := range chans {
		known[c.ChannelID] = true
		if low := strings.ToLower(c.ChannelID); folded[low].ChannelID == "" {
			folded[low] = c
		}
		if _, ok := keyOf[c.ChannelID]; !ok {
			keyOf[c.ChannelID] = channelKey(c)
		}
		if k := channelKey(c); k != "" {
			if _, ok := byKey[k]; !ok {
				byKey[k] = c
			}
		}
	}
	// Loose keys (without filler words) only where no exact key exists.
	for _, c := range chans {
		for _, k := range channelKeys(c)[1:] {
			if _, ok := byKey[k]; !ok && k != "" {
				byKey[k] = c
			}
		}
	}
	streams, err := s.st.StreamMetas(ctx)
	if err != nil {
		return nil, err
	}
	var anywhere map[string]bool // the ids of the disabled sources too, and those of the last days
	if onlyNew {
		if anywhere, err = s.st.AllEPGIDs(ctx); err != nil {
			return nil, err
		}
	}
	decided, err := s.decided(ctx)
	if err != nil {
		return nil, err
	}
	elsewhere := map[string]string{}                      // by name without country: a guide chosen by hand
	for _, k := range slices.Sorted(maps.Keys(decided)) { // of several countries' the first, every time
		if _, has := elsewhere[bareKey(k)]; !has && decided[k].chosen != "" {
			elsewhere[bareKey(k)] = decided[k].chosen
		}
	}
	rules := newMatcher(chans)
	byID := map[string]store.EPGChannel{}
	for _, c := range chans {
		if _, ok := byID[c.ChannelID]; !ok {
			byID[c.ChannelID] = c
		}
	}
	res := &MapResult{BySource: map[string]int{}, Applied: apply, Samples: []MapSample{}, Unmatched: []string{}}
	changes := map[int64]string{}
	var unsure []store.EPGSuggestion
	for _, st := range streams {
		if onlyNew && (anywhere[st.EPGID] || st.EPGHand) {
			continue
		}
		res.Checked++
		if st.EPGHand {
			res.Already++
			continue
		}
		var c store.EPGChannel
		ok := false
		match := ""
		lookup, country := streamKeys(st.Name), tvgCountry(st.EPGID)
		if prefix, _ := names.Split(st.Name); prefix == "" && country != "" && lookup[0] != "" { // the name has no country, but the id does
			var with []string
			for _, k := range lookup {
				with = append(with, country+":"+k)
			}
			lookup = append(with, lookup...)
		}
		nk := nameKey(st.Name, st.EPGID, st.Category)
		mind := decided[nk] // what a person decided for channels of this name in this country
		for _, k := range lookup {
			if c, ok = byKey[k]; ok && !mind.refused[c.ChannelID] {
				match = channelKey(c)
				break
			}
			ok = false
		}
		if hand, has := byID[mind.chosen]; has { // chosen by hand before: that one, whatever the names say
			c, ok, match = hand, true, keyOf[hand.ChannelID]
		}
		if same := folded[strings.ToLower(st.EPGID)]; st.EPGID != "" && !known[st.EPGID] && same.ChannelID != "" && !mind.refused[same.ChannelID] {
			c, ok, match = same, true, keyOf[same.ChannelID] // the channel's own id, written with other capitals
		}
		if ok && onlyNew && country != "" && c.ChannelID != mind.chosen { // nobody looks at it: rather no guide than another country's
			if other := tvgCountry(c.ChannelID); other != "" && other != country {
				ok = false
			}
		}
		if !ok {
			match = streamKeys(st.Name)[0]
		}
		// Keep the current id when it is right (same channel, maybe another
		// variant such as ATV.tr vs ATV.HD.tr).
		if ok && (c.ChannelID == st.EPGID || (known[st.EPGID] && keyOf[st.EPGID] == match)) {
			res.Already++
			continue
		}
		if !ok && st.EPGID != "" && known[st.EPGID] {
			res.Already++
			continue
		}
		if !ok { // no guide by the exact keys: the rules (match.go)
			found, is := rules.match(st.Name, country, func(id string) bool { return mind.refused[id] })
			if other, has := byID[elsewhere[bareKey(nk)]]; !(is && found.Sure) && has && mind.chosen == "" && !mind.refused[other.ChannelID] {
				// chosen by hand for a channel of this name in another country, or
				// where one of the two names none: a person looks at it first
				found, is = Match{Channel: other, Why: WhyOther, Score: scoreOther}, true
			}
			if is && found.Sure {
				c, ok = found.Channel, true
			} else if is {
				res.Unsure++
				unsure = append(unsure, store.EPGSuggestion{StreamID: st.ID, ChannelID: found.Channel.ChannelID, Why: found.Why, Score: found.Score})
				continue
			}
		}
		if !ok {
			res.NoMatch++
			if len(res.Unmatched) < 50 {
				res.Unmatched = append(res.Unmatched, st.Name)
			}
			continue
		}
		changes[st.ID] = c.ChannelID
		res.Mapped++
		old := ""
		if st.EPGID != "" && known[st.EPGID] {
			res.Corrected++
			old = st.EPGID
		}
		res.BySource[c.SourceName]++
		if len(res.Samples) < 300 {
			res.Samples = append(res.Samples, MapSample{Stream: st.Name, OldID: old, ChannelID: c.ChannelID, EPGName: c.Name, Source: c.SourceName})
		}
	}
	if apply {
		if err := s.st.SetStreamEPGIDs(ctx, changes); err != nil {
			return nil, err
		}
		s.log.Info("log.epg_automapped", "count", fmt.Sprint(len(changes)))
	}
	if suggest {
		if err := s.st.ReplaceEPGSuggestions(ctx, unsure); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// nameKey is what a decision by hand is remembered under: the channel's
// country and its name as the exact keys compare them ("de:samplesport1";
// "" = a name without a letter: nothing is remembered). The country is the
// one its name begins with, else the one its own EPG id ends in, else the
// one its category's name begins with; a channel nothing tells the country
// of has a key without one. A decision holds for its key only: the same name
// in another country is another channel (autoMap suggests the choice there).
func nameKey(name, epgID, category string) string {
	country, tag, rest := nameCountry(name)
	if tag != "" {
		rest = tag + " " + rest
	}
	bare := names.Variants(rest)[0]
	if bare == "" {
		return ""
	}
	if names.IsUHD(rest) {
		bare += "uhd"
	}
	if country == "" {
		country = tvgCountry(epgID)
	}
	if country == "" {
		country, _, _ = nameCountry(category)
	}
	if country == "" {
		return bare
	}
	return country + ":" + bare
}

// bareKey is a nameKey without its country.
func bareKey(key string) string {
	if _, bare, ok := strings.Cut(key, ":"); ok {
		return bare
	}
	return key
}

// mind is what a person decided for channels of one name.
type mind struct {
	chosen  string          // its guide ("" = none chosen)
	refused map[string]bool // guide channels that are not it
}

func (s *Service) decided(ctx context.Context) (map[string]mind, error) {
	list, err := s.st.EPGAliases(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]mind{}
	for _, a := range list {
		m := out[a.NameKey]
		if !a.Refused {
			m.chosen = a.ChannelID
		} else {
			if m.refused == nil {
				m.refused = map[string]bool{}
			}
			m.refused[a.ChannelID] = true
		}
		out[a.NameKey] = m
	}
	return out, nil
}

// Suggestion is a suggestion with what its guide channel shows now.
type Suggestion struct {
	store.EPGSuggestion
	Now string `json:"now"`
}

// Decide carries out what a person decided for channels with a suggestion:
// accept (the proposed guide becomes the channel's), refuse, or choose
// another guide channel (other; the proposed one is refused with it). Both
// answers are remembered under the channel's name, so a playlist imported
// again gets the same guide and is not asked again. It tells how many
// channels were decided.
func (s *Service) Decide(ctx context.Context, ids []int64, accept bool, other string) (int, error) {
	list, err := s.st.EPGSuggestionsOf(ctx, ids, "")
	if err != nil {
		return 0, err
	}
	ds := make([]store.EPGDecision, 0, len(list))
	for _, g := range list {
		d := store.EPGDecision{StreamID: g.StreamID, NameKey: nameKey(g.Stream, g.OwnID, g.Category), Name: g.Stream}
		switch {
		case other != "":
			d.Chosen, d.Refused = other, g.ChannelID
		case accept:
			d.Chosen = g.ChannelID
		default:
			d.Refused = g.ChannelID
		}
		ds = append(ds, d)
	}
	return len(ds), s.st.DecideEPG(ctx, ds)
}

// Remember notes the guide a person chose for a channel in its editor, for
// channels of the same name and country that come later. was: the EPG id the
// channel had before (its provider's, which may tell the country).
func (s *Service) Remember(ctx context.Context, streamID int64, name, was, category, channelID string) {
	if k := nameKey(name, was, category); k != "" && channelID != "" {
		_ = s.st.DecideEPG(ctx, []store.EPGDecision{{StreamID: streamID, NameKey: k, Name: name, Chosen: channelID}})
	}
}

// MapNew links channels without a guide after a guide or channel import
// (setting).
func (s *Service) MapNew(ctx context.Context) {
	if s.autoMapOn != nil && !s.autoMapOn() {
		return
	}
	if res, err := s.AutoMapNew(ctx); err == nil && res.Mapped > 0 {
		s.log.Info("log.epg_automapped_new", "count", fmt.Sprint(res.Mapped))
	}
}

// SetLanguages tells which languages the texts of programmes are kept in
// besides their first title (settings): what is imported from now on.
func (s *Service) SetLanguages(keep func() []string) { s.keepLangs = keep }

func (s *Service) languages() []string {
	if s.keepLangs == nil {
		return nil
	}
	return s.keepLangs()
}

// SetAutoMap switches automatic mapping of new channels on/off (settings).
func (s *Service) SetAutoMap(on func() bool) { s.autoMapOn = on }
