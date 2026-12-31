package xuiimport

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Schemas a backup can have.
const (
	SchemaXUIOne   = "xui.one"   // XUI.one: lines in `lines`, resellers in `users`
	SchemaXtreamUI = "xtream-ui" // Xtream UI / XC: lines in `users`, resellers in `reg_users` (not supported yet)
)

var (
	// ErrUnknownSchema: a MySQL dump, but not of a panel this importer knows.
	ErrUnknownSchema = errors.New("not an XUI.one database backup")
	// ErrXtreamUI: an Xtream UI / XC backup; not supported yet.
	ErrXtreamUI = errors.New("an Xtream UI / XC backup: not supported yet (only XUI.one)")
)

// XUI stream types (streams.type, see streams_types).
const (
	TypeLive    = 1
	TypeMovie   = 2
	TypeCreated = 3 // channel XUI builds from files ("Created Channels")
	TypeRadio   = 4
	TypeEpisode = 5 // a series episode
)

// Category is a row of streams_categories.
type Category struct {
	ID       int
	Type     string // live, movie, series, radio
	Name     string
	ParentID int
	Order    int
	Adult    bool
}

// Stream is a row of streams (channels, movies, episodes).
type Stream struct {
	ID              int
	Type            int
	CategoryIDs     []int
	Name            string
	Sources         []string
	Icon            string
	Notes           string
	Transcode       bool
	TranscodeID     int
	CustomFFmpeg    string
	Properties      string // movie_properties JSON
	Subtitles       string
	Container       string
	DirectSource    bool
	DirectProxy     bool
	EPGChannelID    string
	EPGID           int
	EPGOffset       int
	Order           int
	ArchiveDays     int
	ArchiveServerID int
	Added           int64
	TMDB            int
	Year            int
	Rating          float64
	TitleSync       string
	CustomMap       string
	ExternalPush    string
	DelayMinutes    int
	RTMPOutput      bool
	AllowRecord     bool
	FPSRestart      bool
	FPSThreshold    int    // percent of the expected frame rate
	LLOD            int    // Low Latency On-Demand (0 off, else its version)
	CustomSID       string // MPEG-TS service id
	AutoRestart     string // XUI's auto-restart time, as stored
}

// Series is a row of streams_series.
type Series struct {
	ID          int
	Title       string
	CategoryIDs []int
	Cover       string
	CoverBig    string
	Genre       string
	Plot        string
	Cast        string
	Rating      float64
	Director    string
	ReleaseDate string
	TMDB        int
	Seasons     string // JSON
	RunTime     int
	Backdrop    string
	Trailer     string
	Year        int
}

// Episode is a row of streams_episodes.
type Episode struct {
	ID       int
	Season   int
	Episode  int
	SeriesID int
	StreamID int
}

// Bouquet is a row of bouquets.
type Bouquet struct {
	ID       int
	Name     string
	Channels []int
	Movies   []int
	Radios   []int
	Series   []int
	Order    int
}

// Line is a row of lines (a subscriber).
type Line struct {
	ID             int
	MemberID       int
	Username       string
	Password       string
	ExpDate        int64 // unix; 0 = never
	AdminEnabled   bool
	Enabled        bool
	AdminNotes     string
	ResellerNotes  string
	Bouquets       []int
	AllowedOutputs []int
	MaxConnections int
	Restreamer     bool
	Trial          bool
	MAG            bool
	E2             bool
	ISPLock        bool
	AllowedIPs     []string
	AllowedUAs     []string
	CreatedAt      int64
	ForceServerID  int
	ASNumber       string
	ISPDesc        string
	ForcedCountry  string
	BypassUA       bool
	PackageID      int
	Contact        string
}

// MagDevice is a row of mag_devices.
type MagDevice struct {
	ID       int
	LineID   int
	MAC      string
	SN       string
	STBType  string
	DeviceID string
	Lock     bool
}

// E2Device is a row of enigma2_devices.
type E2Device struct {
	ID     int
	LineID int
	MAC    string
}

// Member is a row of users: an admin or reseller account.
type Member struct {
	ID         int
	Username   string
	Email      string
	GroupID    int
	Credits    float64
	Notes      string
	Enabled    bool
	DNS        string
	OwnerID    int
	Registered int64
}

// Group is a row of users_groups.
type Group struct {
	ID         int
	Name       string
	Admin      bool
	Reseller   bool
	SubResell  bool // may create sub-resellers
	TrialsMax  int
	TrialsSet  bool // the backup has total_allowed_gen_trials
	DeleteUser bool
}

// Package is a row of users_packages.
type Package struct {
	ID               int
	Name             string
	Addon            bool
	Trial            bool
	Official         bool
	TrialCredits     float64
	OfficialCredits  float64
	TrialDuration    int
	TrialUnit        string
	OfficialDuration int
	OfficialUnit     string
	Groups           []int
	Bouquets         []int
	MaxConnections   int
	Line, MAG, E2    bool
	Restreamer       bool
}

// Server is a row of servers.
type Server struct {
	ID      int
	Name    string
	Domain  string
	IP      string
	Main    bool
	Enabled bool
	Version string
}

// StreamServer is a row of streams_servers: a stream on a server.
type StreamServer struct {
	StreamID int
	ServerID int
	ParentID int // the server this one pulls the stream from (0: from the source)
	OnDemand bool
}

// WatchFolder is a row of watch_folders: a folder on an XUI server scanned for movies or series.
type WatchFolder struct {
	ID        int
	Type      string // movie, series
	Directory string
	ServerID  int
	Active    bool
}

// EPG is a row of epg (an XMLTV source).
type EPG struct {
	ID     int
	Name   string
	URL    string
	Offset int
}

// Provider is a row of providers (an upstream Xtream account).
type Provider struct {
	ID       int
	Name     string
	Host     string
	Port     int
	Username string
	Password string
	SSL      bool
	HLS      bool
	Enabled  bool
}

// StreamOption is a row of streams_options with its argument's key (user_agent, proxy …).
type StreamOption struct {
	StreamID int
	Key      string
	Value    string
}

// TableInfo is a table of the backup and its number of rows.
type TableInfo struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
}

// Panel is what the importer reads from a backup.
type Panel struct {
	Schema        string
	Tables        []TableInfo
	Categories    []Category
	Streams       []Stream
	Series        []Series
	Episodes      []Episode
	Bouquets      []Bouquet
	Lines         []Line
	MagDevices    []MagDevice
	E2Devices     []E2Device
	Members       []Member
	Groups        []Group
	Packages      []Package
	Servers       []Server
	StreamServers []StreamServer
	EPGs          []EPG
	Providers     []Provider
	Options       []StreamOption
	WatchFolders  []WatchFolder

	arguments map[int]string // streams_arguments: id → key
	options   []rawOption
}

type rawOption struct {
	streamID, argID int
	value           string
}

// columns the importer reads, per table
var spec = map[string][]string{
	"streams_categories": {"id", "category_type", "category_name", "parent_id", "cat_order", "is_adult"},
	"streams": {"id", "type", "category_id", "stream_display_name", "stream_source", "stream_icon", "notes",
		"enable_transcode", "transcode_profile_id", "custom_ffmpeg", "movie_properties", "movie_subtitles",
		"target_container", "direct_source", "direct_proxy", "channel_id", "epg_id", "epg_offset", "order",
		"tv_archive_duration", "tv_archive_server_id", "added", "tmdb_id", "year", "rating", "title_sync",
		"custom_map", "external_push", "delay_minutes", "rtmp_output", "allow_record", "fps_restart",
		"fps_threshold", "llod", "custom_sid", "auto_restart"},
	"streams_series": {"id", "title", "category_id", "cover", "cover_big", "genre", "plot", "cast", "rating",
		"director", "release_date", "tmdb_id", "seasons", "episode_run_time", "backdrop_path", "youtube_trailer", "year"},
	"streams_episodes": {"id", "season_num", "episode_num", "series_id", "stream_id"},
	"bouquets":         {"id", "bouquet_name", "bouquet_channels", "bouquet_movies", "bouquet_radios", "bouquet_series", "bouquet_order"},
	"lines": {"id", "member_id", "username", "password", "exp_date", "admin_enabled", "enabled", "admin_notes",
		"reseller_notes", "bouquet", "allowed_outputs", "max_connections", "is_restreamer", "is_trial", "is_mag",
		"is_e2", "is_isplock", "allowed_ips", "allowed_ua", "created_at", "force_server_id", "as_number",
		"isp_desc", "forced_country", "bypass_ua", "package_id", "contact"},
	"mag_devices":     {"mag_id", "user_id", "mac", "sn", "stb_type", "device_id", "lock_device"},
	"enigma2_devices": {"device_id", "user_id", "mac"},
	"users": {"id", "username", "email", "member_group_id", "credits", "notes", "status", "reseller_dns",
		"owner_id", "date_registered"},
	"users_groups": {"group_id", "group_name", "is_admin", "is_reseller", "create_sub_resellers",
		"total_allowed_gen_trials", "delete_users"},
	"users_packages": {"id", "package_name", "is_addon", "is_trial", "is_official", "trial_credits",
		"official_credits", "trial_duration", "trial_duration_in", "official_duration", "official_duration_in",
		"groups", "bouquets", "max_connections", "is_line", "is_mag", "is_e2", "is_restreamer"},
	"servers":           {"id", "server_name", "domain_name", "server_ip", "is_main", "enabled", "xui_version"},
	"streams_servers":   {"stream_id", "server_id", "parent_id", "on_demand"},
	"watch_folders":     {"id", "type", "directory", "server_id", "active"},
	"epg":               {"id", "epg_name", "epg_file", "offset"},
	"providers":         {"id", "name", "ip", "port", "username", "password", "ssl", "hls", "enabled"},
	"streams_options":   {"stream_id", "argument_id", "value"},
	"streams_arguments": {"id", "argument_key"},
}

// Load reads an XUI.one backup.
func Load(r io.Reader) (*Panel, error) {
	p := &Panel{arguments: map[int]string{}}
	idx := map[string]map[string]int{}
	want := func(table string, cols []string) []string {
		w := spec[table]
		if w == nil {
			return nil
		}
		// `users` holds resellers in XUI.one but lines in Xtream UI: only the former is read
		if table == "users" && indexOf(cols, "member_group_id") < 0 {
			return nil
		}
		m := make(map[string]int, len(w))
		for i, c := range w {
			m[c] = i
		}
		idx[table] = m
		return w
	}
	d, err := Read(r, want, func(table string, row []Value) error {
		return p.add(table, rec{idx[table], row})
	})
	if err != nil {
		return nil, err
	}
	p.Schema = detect(d)
	switch p.Schema {
	case SchemaXtreamUI:
		return nil, ErrXtreamUI
	case "":
		return nil, ErrUnknownSchema
	}
	for _, name := range d.Order {
		p.Tables = append(p.Tables, TableInfo{Name: name, Rows: d.Tables[name].Rows})
	}
	for _, o := range p.options {
		if key := p.arguments[o.argID]; key != "" {
			p.Options = append(p.Options, StreamOption{StreamID: o.streamID, Key: key, Value: o.value})
		}
	}
	p.options, p.arguments = nil, nil
	return p, nil
}

// detect tells the panel the dump comes from by its tables.
func detect(d *Dump) string {
	has := func(table string, cols ...string) bool {
		t := d.Tables[table]
		if t == nil {
			return false
		}
		for _, c := range cols {
			if indexOf(t.Columns, c) < 0 {
				return false
			}
		}
		return true
	}
	switch {
	case has("lines", "username", "password", "exp_date") && has("streams", "stream_source") && has("users", "member_group_id"):
		return SchemaXUIOne
	case has("users", "username", "password", "exp_date") && has("reg_users") && has("streams", "stream_source"):
		return SchemaXtreamUI
	}
	return ""
}

// rec reads a kept row by column name.
type rec struct {
	idx map[string]int
	row []Value
}

func (r rec) v(col string) Value {
	if i, ok := r.idx[col]; ok && i < len(r.row) {
		return r.row[i]
	}
	return Value{Null: true}
}

func (r rec) s(col string) string { return strings.TrimSpace(r.v(col).S) }

func (r rec) raw(col string) string { return r.v(col).S }

func (r rec) i(col string) int { return int(r.i64(col)) }

func (r rec) i64(col string) int64 {
	v := r.v(col)
	if v.Null {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v.S), 10, 64)
	if err != nil {
		f, err := strconv.ParseFloat(strings.TrimSpace(v.S), 64)
		if err != nil {
			return 0
		}
		return int64(f)
	}
	return n
}

func (r rec) f(col string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimSpace(r.v(col).S), 64)
	return n
}

func (r rec) b(col string) bool { return r.i(col) != 0 }

func (r rec) ints(col string) []int { return intList(r.v(col).S) }

func (r rec) strs(col string) []string { return strList(r.v(col).S) }

// intList reads a JSON list of ids ([1,2], ["1","2"]); anything else: none.
func intList(s string) []int {
	raw, _ := jsonList(s)
	out := make([]int, 0, len(raw))
	for _, m := range raw {
		var n int
		if json.Unmarshal(m, &n) == nil {
			out = append(out, n)
			continue
		}
		var str string
		if json.Unmarshal(m, &str) == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(str)); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// strList reads a JSON list of strings; a bare string counts as one.
func strList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || s == "[]" {
		return nil
	}
	raw, ok := jsonList(s)
	if !ok {
		if strings.HasPrefix(s, "[") {
			return nil
		}
		return []string{s}
	}
	out := make([]string, 0, len(raw))
	for _, m := range raw {
		var x string
		if json.Unmarshal(m, &x) == nil {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
	}
	return out
}

// jsonList reads a JSON list. PHP writes one with gaps in its positions (an
// entry was removed) as an object with the positions as keys: the same list,
// in the order it is written.
func jsonList(s string) ([]json.RawMessage, bool) {
	var list []json.RawMessage
	if json.Unmarshal([]byte(s), &list) == nil {
		return list, true
	}
	d := json.NewDecoder(strings.NewReader(s))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, false
		}
		if key, _ := k.(string); key == "" || strings.Trim(key, "0123456789") != "" {
			return nil, false
		}
		var m json.RawMessage
		if d.Decode(&m) != nil {
			return nil, false
		}
		list = append(list, m)
	}
	_, err := d.Token()
	return list, err == nil
}

func (p *Panel) add(table string, r rec) error {
	switch table {
	case "streams_categories":
		p.Categories = append(p.Categories, Category{ID: r.i("id"), Type: r.s("category_type"), Name: r.s("category_name"),
			ParentID: r.i("parent_id"), Order: r.i("cat_order"), Adult: r.b("is_adult")})
	case "streams":
		p.Streams = append(p.Streams, Stream{ID: r.i("id"), Type: r.i("type"), CategoryIDs: r.ints("category_id"),
			Name: r.s("stream_display_name"), Sources: r.strs("stream_source"), Icon: r.s("stream_icon"), Notes: r.s("notes"),
			Transcode: r.b("enable_transcode"), TranscodeID: r.i("transcode_profile_id"), CustomFFmpeg: r.s("custom_ffmpeg"),
			Properties: r.raw("movie_properties"), Subtitles: r.s("movie_subtitles"), Container: r.s("target_container"),
			DirectSource: r.b("direct_source"), DirectProxy: r.b("direct_proxy"), EPGChannelID: r.s("channel_id"),
			EPGID: r.i("epg_id"), EPGOffset: r.i("epg_offset"), Order: r.i("order"), ArchiveDays: r.i("tv_archive_duration"),
			ArchiveServerID: r.i("tv_archive_server_id"), Added: r.i64("added"), TMDB: r.i("tmdb_id"), Year: r.i("year"),
			Rating: r.f("rating"), TitleSync: r.s("title_sync"), CustomMap: r.s("custom_map"), ExternalPush: r.s("external_push"),
			DelayMinutes: r.i("delay_minutes"), RTMPOutput: r.b("rtmp_output"), AllowRecord: r.b("allow_record"), FPSRestart: r.b("fps_restart"),
			FPSThreshold: r.i("fps_threshold"), LLOD: r.i("llod"), CustomSID: r.s("custom_sid"), AutoRestart: r.s("auto_restart")})
	case "streams_series":
		p.Series = append(p.Series, Series{ID: r.i("id"), Title: r.s("title"), CategoryIDs: r.ints("category_id"), Cover: r.s("cover"),
			CoverBig: r.s("cover_big"), Genre: r.s("genre"), Plot: r.s("plot"), Cast: r.s("cast"), Rating: r.f("rating"),
			Director: r.s("director"), ReleaseDate: r.s("release_date"), TMDB: r.i("tmdb_id"), Seasons: r.raw("seasons"),
			RunTime: r.i("episode_run_time"), Backdrop: r.s("backdrop_path"), Trailer: r.s("youtube_trailer"), Year: r.i("year")})
	case "streams_episodes":
		p.Episodes = append(p.Episodes, Episode{ID: r.i("id"), Season: r.i("season_num"), Episode: r.i("episode_num"),
			SeriesID: r.i("series_id"), StreamID: r.i("stream_id")})
	case "bouquets":
		p.Bouquets = append(p.Bouquets, Bouquet{ID: r.i("id"), Name: r.s("bouquet_name"), Channels: r.ints("bouquet_channels"),
			Movies: r.ints("bouquet_movies"), Radios: r.ints("bouquet_radios"), Series: r.ints("bouquet_series"), Order: r.i("bouquet_order")})
	case "lines":
		p.Lines = append(p.Lines, Line{ID: r.i("id"), MemberID: r.i("member_id"), Username: r.raw("username"), Password: r.raw("password"),
			ExpDate: r.i64("exp_date"), AdminEnabled: r.b("admin_enabled"), Enabled: r.b("enabled"), AdminNotes: r.s("admin_notes"),
			ResellerNotes: r.s("reseller_notes"), Bouquets: r.ints("bouquet"), AllowedOutputs: r.ints("allowed_outputs"),
			MaxConnections: r.i("max_connections"), Restreamer: r.b("is_restreamer"), Trial: r.b("is_trial"), MAG: r.b("is_mag"),
			E2: r.b("is_e2"), ISPLock: r.b("is_isplock"), AllowedIPs: r.strs("allowed_ips"), AllowedUAs: r.strs("allowed_ua"),
			CreatedAt: r.i64("created_at"), ForceServerID: r.i("force_server_id"), ASNumber: r.s("as_number"), ISPDesc: r.s("isp_desc"),
			ForcedCountry: r.s("forced_country"), BypassUA: r.b("bypass_ua"), PackageID: r.i("package_id"), Contact: r.s("contact")})
	case "mag_devices":
		p.MagDevices = append(p.MagDevices, MagDevice{ID: r.i("mag_id"), LineID: r.i("user_id"), MAC: r.s("mac"), SN: r.s("sn"),
			STBType: r.s("stb_type"), DeviceID: r.s("device_id"), Lock: r.b("lock_device")})
	case "enigma2_devices":
		p.E2Devices = append(p.E2Devices, E2Device{ID: r.i("device_id"), LineID: r.i("user_id"), MAC: r.s("mac")})
	case "users":
		p.Members = append(p.Members, Member{ID: r.i("id"), Username: r.s("username"), Email: r.s("email"), GroupID: r.i("member_group_id"),
			Credits: r.f("credits"), Notes: r.s("notes"), Enabled: r.b("status"), DNS: r.s("reseller_dns"), OwnerID: r.i("owner_id"),
			Registered: r.i64("date_registered")})
	case "users_groups":
		p.Groups = append(p.Groups, Group{ID: r.i("group_id"), Name: r.s("group_name"), Admin: r.b("is_admin"), Reseller: r.b("is_reseller"),
			SubResell: r.b("create_sub_resellers"), TrialsMax: r.i("total_allowed_gen_trials"), TrialsSet: !r.v("total_allowed_gen_trials").Null,
			DeleteUser: r.b("delete_users")})
	case "users_packages":
		p.Packages = append(p.Packages, Package{ID: r.i("id"), Name: r.s("package_name"), Addon: r.b("is_addon"), Trial: r.b("is_trial"),
			Official: r.b("is_official"), TrialCredits: r.f("trial_credits"), OfficialCredits: r.f("official_credits"),
			TrialDuration: r.i("trial_duration"), TrialUnit: strings.ToLower(r.s("trial_duration_in")),
			OfficialDuration: r.i("official_duration"), OfficialUnit: strings.ToLower(r.s("official_duration_in")),
			Groups: r.ints("groups"), Bouquets: r.ints("bouquets"), MaxConnections: r.i("max_connections"),
			Line: r.b("is_line"), MAG: r.b("is_mag"), E2: r.b("is_e2"), Restreamer: r.b("is_restreamer")})
	case "servers":
		p.Servers = append(p.Servers, Server{ID: r.i("id"), Name: r.s("server_name"), Domain: r.s("domain_name"), IP: r.s("server_ip"),
			Main: r.b("is_main"), Enabled: r.b("enabled"), Version: r.s("xui_version")})
	case "streams_servers":
		p.StreamServers = append(p.StreamServers, StreamServer{StreamID: r.i("stream_id"), ServerID: r.i("server_id"), ParentID: r.i("parent_id"), OnDemand: r.b("on_demand")})
	case "watch_folders":
		p.WatchFolders = append(p.WatchFolders, WatchFolder{ID: r.i("id"), Type: strings.ToLower(r.s("type")), Directory: r.s("directory"),
			ServerID: r.i("server_id"), Active: r.b("active")})
	case "epg":
		p.EPGs = append(p.EPGs, EPG{ID: r.i("id"), Name: r.s("epg_name"), URL: r.s("epg_file"), Offset: r.i("offset")})
	case "providers":
		p.Providers = append(p.Providers, Provider{ID: r.i("id"), Name: r.s("name"), Host: r.s("ip"), Port: r.i("port"),
			Username: r.raw("username"), Password: r.raw("password"), SSL: r.b("ssl"), HLS: r.b("hls"), Enabled: r.b("enabled")})
	case "streams_options":
		p.options = append(p.options, rawOption{streamID: r.i("stream_id"), argID: r.i("argument_id"), value: r.raw("value")})
	case "streams_arguments":
		p.arguments[r.i("id")] = r.s("argument_key")
	default:
		return fmt.Errorf("unexpected table %q", table)
	}
	return nil
}
