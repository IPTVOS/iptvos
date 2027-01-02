package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The operator's own transcoding profiles. A channel names one in
// ChannelOptions.Transcode by its key, "p<id>"; the built-in ones keep their
// names ("1080p", "720p", "480p").

// TranscodeSpec is what a profile converts to. Every field is a number or a
// word of a short list: an operator who could type arguments for FFmpeg
// could read files on a stream server with them.
type TranscodeSpec struct {
	Codec         string `json:"codec"`          // "h264" or "hevc"
	Height        int    `json:"height"`         // at most; 0: the source's
	FPS           int    `json:"fps"`            // 0: the source's
	Quality       int    `json:"quality"`        // 16 (best) to 35
	MaxKbps       int    `json:"max_kbps"`       // the picture's highest bit rate
	Keyframe      int    `json:"keyframe"`       // seconds between keyframes
	Deinterlace   bool   `json:"deinterlace"`    // interlaced pictures become progressive
	AudioCodec    string `json:"audio_codec"`    // "aac", "mp2" or "ac3"
	AudioKbps     int    `json:"audio_kbps"`     //
	AudioChannels int    `json:"audio_channels"` // 1, 2 or 6
	Normalize     bool   `json:"normalize"`      // even out the loudness
	Hardware      string `json:"hardware"`       // "auto", "card" or "cpu"
	// The logo's place; the picture itself is the profile's logo column.
	LogoCorner  string `json:"logo_corner"`  // "tl", "tr", "bl" or "br"
	LogoSize    int    `json:"logo_size"`    // percent of the picture's width
	LogoMargin  int    `json:"logo_margin"`  // percent of the picture's width
	LogoOpacity int    `json:"logo_opacity"` // percent
}

// DefaultTranscodeSpec is a new profile: what the built-in 720p does.
func DefaultTranscodeSpec() TranscodeSpec {
	return TranscodeSpec{Codec: "h264", Height: 720, Quality: 23, MaxKbps: 3500, Keyframe: 2, Deinterlace: true,
		AudioCodec: "aac", AudioKbps: 160, AudioChannels: 2, Hardware: "auto", LogoCorner: "tr", LogoSize: 10, LogoMargin: 2, LogoOpacity: 100}
}

// Clean applies the limits (the stream server's are the same: ffsrc.Profile).
func (s *TranscodeSpec) Clean() error {
	in := func(v, lo, hi int) bool { return v >= lo && v <= hi }
	one := func(v string, of ...string) bool {
		for _, o := range of {
			if v == o {
				return true
			}
		}
		return false
	}
	switch {
	case !one(s.Codec, "h264", "hevc"):
		return errors.New("codec: h264 or hevc")
	case s.Height != 0 && !in(s.Height, 144, 2160):
		return errors.New("height: 0 (the source's) or 144 to 2160")
	case s.FPS != 0 && !in(s.FPS, 10, 60):
		return errors.New("fps: 0 (the source's) or 10 to 60")
	case !in(s.Quality, 16, 35):
		return errors.New("quality: 16 to 35")
	case !in(s.MaxKbps, 200, 50000):
		return errors.New("max_kbps: 200 to 50000")
	case !in(s.Keyframe, 1, 10):
		return errors.New("keyframe: 1 to 10 seconds")
	case !one(s.AudioCodec, "aac", "mp2", "ac3"):
		return errors.New("audio_codec: aac, mp2 or ac3")
	case !in(s.AudioKbps, 32, 640):
		return errors.New("audio_kbps: 32 to 640")
	case !one(strconv.Itoa(s.AudioChannels), "1", "2", "6"):
		return errors.New("audio_channels: 1, 2 or 6")
	case s.AudioCodec == "mp2" && s.AudioChannels == 6:
		return errors.New("audio_channels: MP2 carries one or two")
	case s.AudioKbps > MaxAudioKbps(s.AudioCodec, s.AudioChannels):
		return fmt.Errorf("audio_kbps: at most %d for this sound", MaxAudioKbps(s.AudioCodec, s.AudioChannels))
	case s.AudioKbps < MinAudioKbps(s.AudioCodec, s.AudioChannels):
		return fmt.Errorf("audio_kbps: at least %d for this sound", MinAudioKbps(s.AudioCodec, s.AudioChannels))
	case !one(s.Hardware, "auto", "card", "cpu"):
		return errors.New("hardware: auto, card or cpu")
	case !one(s.LogoCorner, "tl", "tr", "bl", "br"):
		return errors.New("logo_corner: tl, tr, bl or br")
	case !in(s.LogoSize, 1, 50):
		return errors.New("logo_size: 1 to 50 percent")
	case !in(s.LogoMargin, 0, 20):
		return errors.New("logo_margin: 0 to 20 percent")
	case !in(s.LogoOpacity, 10, 100):
		return errors.New("logo_opacity: 10 to 100 percent")
	}
	return nil
}

// MaxAudioKbps is the highest bit rate a codec makes of so many channels.
func MaxAudioKbps(codec string, channels int) int {
	switch {
	case codec == "ac3" || channels == 6:
		return 640
	case channels == 1:
		return 192
	case codec == "mp2":
		return 384
	}
	return 320
}

// MinAudioKbps is the lowest bit rate a codec makes of so many channels
// (ffsrc.MinAudioKbps): AC-3's encoder refuses 5.1 sound below it.
func MinAudioKbps(codec string, channels int) int {
	if codec == "ac3" && channels == 6 {
		return 192
	}
	return 32
}

// TranscodeProfile is an own profile.
type TranscodeProfile struct {
	ID        int64         `json:"id"`
	Key       string        `json:"key"` // what a channel's transcode option names
	Name      string        `json:"name"`
	Spec      TranscodeSpec `json:"spec"`
	HasLogo   bool          `json:"has_logo"`
	Channels  int           `json:"channels"` // that use it
	UpdatedAt time.Time     `json:"updated_at"`
}

var profileKeyRe = regexp.MustCompile(`^p[1-9][0-9]{0,17}$`)

// TranscodeKey is the key of own profile id.
func TranscodeKey(id int64) string { return "p" + strconv.FormatInt(id, 10) }

// OwnTranscode tells whether a channel's transcode option names an own
// profile, and which.
func OwnTranscode(key string) (int64, bool) {
	if !profileKeyRe.MatchString(key) {
		return 0, false
	}
	id, err := strconv.ParseInt(key[1:], 10, 64)
	return id, err == nil
}

// BuiltinTranscode tells whether key is a built-in profile.
func BuiltinTranscode(key string) bool { return key == "1080p" || key == "720p" || key == "480p" }

// ErrProfileName: another profile has the name.
var ErrProfileName = errors.New("store: a transcoding profile has this name")

// ErrProfileInUse: channels use the profile and no other was given for them.
var ErrProfileInUse = errors.New("store: the transcoding profile is in use")

// CleanProfileName tidies a profile's name; false: none, too long or with
// control characters.
func CleanProfileName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > 60 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", false
	}
	return s, true
}

var profileCols = `p.id, p.name, p.spec, p.logo IS NOT NULL, p.updated_at,
	(SELECT count(*) FROM streams s WHERE ` + usesProfile("s.engine_options", "'p' || p.id") + `)`

// usesProfile is the SQL condition that a channel's options name the profile
// key: what the channel is converted to, or one of its lower qualities.
func usesProfile(options, key string) string {
	return `(` + options + `->>'transcode' = ` + key + ` OR ` + options + `->'qualities' ? (` + key + `))`
}

// profileUse lists the profiles the channels name, each once per channel.
const profileUse = `SELECT s.id, k.key FROM streams s CROSS JOIN LATERAL (
		SELECT s.engine_options->>'transcode' AS key WHERE s.engine_options->>'transcode' <> ''
		UNION SELECT jsonb_array_elements_text(s.engine_options->'qualities') WHERE jsonb_typeof(s.engine_options->'qualities') = 'array') k`

func scanProfile(row pgx.Row) (TranscodeProfile, error) {
	var p TranscodeProfile
	err := row.Scan(&p.ID, &p.Name, &p.Spec, &p.HasLogo, &p.UpdatedAt, &p.Channels)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	p.Key = TranscodeKey(p.ID)
	return p, err
}

// TranscodeProfiles lists the own profiles by name.
func (s *Store) TranscodeProfiles(ctx context.Context) ([]TranscodeProfile, error) {
	// the channels are counted once for all profiles, not once for each
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.name, p.spec, p.logo IS NOT NULL, p.updated_at, COALESCE(u.n, 0)
		FROM transcode_profiles p
		LEFT JOIN (SELECT key, count(*) AS n FROM (`+profileUse+`) c GROUP BY 1) u ON u.key = 'p' || p.id
		ORDER BY lower(p.name), p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TranscodeProfile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// BuiltinTranscodeUse counts the channels of each built-in profile.
func (s *Store) BuiltinTranscodeUse(ctx context.Context) (map[string]int, error) {
	out := map[string]int{"1080p": 0, "720p": 0, "480p": 0}
	rows, err := s.pool.Query(ctx, `SELECT key, count(*) FROM (`+profileUse+`) c
		WHERE key IN ('1080p', '720p', '480p') GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// TranscodeProfile reads one.
func (s *Store) TranscodeProfile(ctx context.Context, id int64) (TranscodeProfile, error) {
	return scanProfile(s.pool.QueryRow(ctx, `SELECT `+profileCols+` FROM transcode_profiles p WHERE p.id = $1`, id))
}

// TranscodeKnown tells whether key can be a channel's transcode option: "",
// a built-in profile, or an own one that exists.
func (s *Store) TranscodeKnown(ctx context.Context, key string) (bool, error) {
	if key == "" || BuiltinTranscode(key) {
		return true, nil
	}
	id, ok := OwnTranscode(key)
	if !ok {
		return false, nil
	}
	var known bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM transcode_profiles WHERE id = $1)`, id).Scan(&known)
	return known, err
}

func profileErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrProfileName
	}
	return err
}

// CreateTranscodeProfile makes a profile; logoOf (0: none) is a profile whose
// logo it takes over (a copy).
func (s *Store) CreateTranscodeProfile(ctx context.Context, name string, spec TranscodeSpec, logoOf int64) (TranscodeProfile, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO transcode_profiles (name, spec, logo)
		VALUES ($1, $2, (SELECT logo FROM transcode_profiles WHERE id = $3)) RETURNING id`, name, spec, logoOf).Scan(&id)
	if err != nil {
		return TranscodeProfile{}, profileErr(err)
	}
	return s.TranscodeProfile(ctx, id)
}

// UpdateTranscodeProfile changes a profile's name and what it converts to.
// was (nil: not asked) is the profile's updated_at as the caller read it:
// changed by another since then, nothing is saved (ErrChangedMeanwhile).
func (s *Store) UpdateTranscodeProfile(ctx context.Context, id int64, name string, spec TranscodeSpec, was *time.Time) (TranscodeProfile, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE transcode_profiles SET name = $2, spec = $3, updated_at = now()
		WHERE id = $1 AND ($4::timestamptz IS NULL OR updated_at = $4)`, id, name, spec, was)
	if err != nil {
		return TranscodeProfile{}, profileErr(err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.TranscodeProfile(ctx, id); err != nil {
			return TranscodeProfile{}, err
		}
		return TranscodeProfile{}, ErrChangedMeanwhile
	}
	return s.TranscodeProfile(ctx, id)
}

// holdTranscodeProfile keeps the own profiles a channel's options name from
// being deleted until tx ends (DeleteTranscodeProfile locks the row before
// it looks for the profile's channels). A profile that is gone:
// ErrInvalidRef. Call it before the channel's row is locked: the delete
// takes the two in this order as well.
func holdTranscodeProfile(ctx context.Context, tx pgx.Tx, o *ChannelOptions) error {
	if o == nil {
		return nil
	}
	want := map[int64]bool{}
	for _, key := range append([]string{o.Transcode}, o.Qualities...) {
		if id, own := OwnTranscode(key); own {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `SELECT 1 FROM transcode_profiles WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, slices.Collect(maps.Keys(want)))
	if err == nil && tag.RowsAffected() != int64(len(want)) {
		return fmt.Errorf("%w: the transcoding profile is gone", ErrInvalidRef)
	}
	return err
}

// SetTranscodeLogo stores a profile's logo (nil: none).
func (s *Store) SetTranscodeLogo(ctx context.Context, id int64, png []byte) error {
	tag, err := s.pool.Exec(ctx, `UPDATE transcode_profiles SET logo = $2, updated_at = now() WHERE id = $1`, id, png)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// TranscodeLogo is a profile's logo, a PNG.
func (s *Store) TranscodeLogo(ctx context.Context, id int64) ([]byte, error) {
	var png []byte
	err := s.pool.QueryRow(ctx, `SELECT logo FROM transcode_profiles WHERE id = $1`, id).Scan(&png)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && png == nil {
		return nil, ErrNotFound
	}
	return png, err
}

// ProfileChannel is a channel that uses a profile.
type ProfileChannel struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TranscodeProfileChannels lists the channels that use profile key, at most
// limit of them, in the order of the channel list.
func (s *Store) TranscodeProfileChannels(ctx context.Context, key string, limit int) ([]ProfileChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM streams WHERE `+usesProfile("engine_options", "$1")+` ORDER BY sort_order, id LIMIT $2`, key, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ProfileChannel])
	if out == nil {
		out = []ProfileChannel{}
	}
	return out, err
}

// DeleteTranscodeProfile deletes a profile. Its channels get replace ("":
// they are no longer converted; a built-in profile, or another own one that
// exists), in the place of a lower quality too: one that has none left keeps
// none ready. replace nil with channels that use it is ErrProfileInUse. It
// returns how many channels were changed.
func (s *Store) DeleteTranscodeProfile(ctx context.Context, id int64, replace *string) (int64, error) {
	key := TranscodeKey(id)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // nothing to do after a commit
	// the row is locked first: no channel takes the profile while it goes
	var name string
	if err := tx.QueryRow(ctx, `SELECT name FROM transcode_profiles WHERE id = $1 FOR UPDATE`, id).Scan(&name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	var moved int64
	if replace == nil {
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams WHERE `+usesProfile("engine_options", "$1")+`)`, key).Scan(&used); err != nil {
			return 0, err
		}
		if used {
			return 0, ErrProfileInUse
		}
	} else {
		if *replace == key {
			return 0, fmt.Errorf("%w: the profile cannot replace itself", ErrInvalid)
		}
		if other, own := OwnTranscode(*replace); own {
			var there bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM transcode_profiles WHERE id = $1 FOR SHARE)`, other).Scan(&there); err != nil {
				return 0, err
			}
			if !there {
				return 0, ErrInvalidRef
			}
		} else if *replace != "" && !BuiltinTranscode(*replace) {
			return 0, ErrInvalidRef
		}
		tag, err := tx.Exec(ctx, `UPDATE streams SET engine_options = engine_options
				|| CASE WHEN engine_options->>'transcode' = $1 THEN jsonb_build_object('transcode', $2::text) ELSE '{}' END
				|| CASE WHEN engine_options->'qualities' ? $1 THEN jsonb_build_object('qualities', (
					SELECT COALESCE(jsonb_agg(DISTINCT q), '[]') FROM (
						SELECT CASE WHEN e = $1 THEN $2::text ELSE e END AS q FROM jsonb_array_elements_text(engine_options->'qualities') e) x
					WHERE q <> '')) ELSE '{}' END
				|| CASE WHEN engine_options->'qualities' = jsonb_build_array($1::text) AND $2 = '' THEN '{"qualities_ready": false}'::jsonb ELSE '{}' END
			WHERE `+usesProfile("engine_options", "$1"), key, *replace)
		if err != nil {
			return 0, err
		}
		moved = tag.RowsAffected()
	}
	if _, err := tx.Exec(ctx, `DELETE FROM transcode_profiles WHERE id = $1`, id); err != nil {
		return 0, err
	}
	return moved, tx.Commit(ctx)
}
