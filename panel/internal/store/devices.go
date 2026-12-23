package store

import (
	"context"
	"crypto/rand"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Device is a set-top box (MAG …) of a MAG line, known by its MAC address.
// On the first sign-in it is bound to the box's serial number and hardware
// ID (BoundAt). The box reaches the panel only over the line's own portal
// URL (User.PortalToken); there is no activation code.
type Device struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	MAC        string     `json:"mac"`
	Serial     string     `json:"serial"`
	DeviceID   string     `json:"-"` // hardware ID hash, never shown
	Model      string     `json:"model"`
	BoundAt    *time.Time `json:"bound_at"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	LastIP     string     `json:"last_ip"`
	CreatedAt  time.Time  `json:"created_at"`
}

const deviceCols = `id, user_id, mac, serial, device_id, model, bound_at, last_seen_at, last_ip, created_at`

func scanDevice(row interface{ Scan(...any) error }) (*Device, error) {
	var d Device
	if err := row.Scan(&d.ID, &d.UserID, &d.MAC, &d.Serial, &d.DeviceID, &d.Model, &d.BoundAt,
		&d.LastSeenAt, &d.LastIP, &d.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	return &d, nil
}

const portalTokenLen = 12
const portalTokenAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// NewPortalToken is the random secret of a MAG line's portal URL: 12 base62
// characters (~71 bits) from crypto/rand, e.g. "Gu4XUC9hT2kq".
func NewPortalToken() string {
	out := make([]byte, portalTokenLen)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(portalTokenAlphabet))))
		if err != nil {
			panic(err)
		}
		out[i] = portalTokenAlphabet[n.Int64()]
	}
	return string(out)
}

var portalTokenRe = regexp.MustCompile(`^[0-9A-Za-z]{12}$`)

// ValidPortalToken tells whether s has the shape of a portal token (so that
// garbage never reaches the database).
func ValidPortalToken(s string) bool { return portalTokenRe.MatchString(s) }

// PortalURL is the portal address of a MAG line: <base>/s/<token>/c/.
func PortalURL(base, token string) string {
	return strings.TrimRight(base, "/") + "/s/" + token + "/c/"
}

func (s *Store) DeviceByMAC(ctx context.Context, mac string) (*Device, error) {
	return scanDevice(s.pool.QueryRow(ctx, `SELECT `+deviceCols+` FROM stb_devices WHERE mac = $1`, mac))
}

func (s *Store) LineDevices(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+deviceCols+` FROM stb_devices WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// LineMACs returns the MAC addresses of every line (for the line list).
func (s *Store) LineMACs(ctx context.Context) (map[int64][]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, mac FROM stb_devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var mac string
		if err := rows.Scan(&id, &mac); err != nil {
			return nil, err
		}
		out[id] = append(out[id], mac)
	}
	return out, rows.Err()
}

// insertDevices adds MACs to a line; a MAC of another line gives ErrConflict.
func insertDevices(ctx context.Context, tx pgx.Tx, userID int64, macs []string) error {
	for _, m := range macs {
		tag, err := tx.Exec(ctx, `INSERT INTO stb_devices (user_id, mac) VALUES ($1, $2)
			ON CONFLICT (mac) DO UPDATE SET user_id = stb_devices.user_id WHERE stb_devices.user_id = $1`, userID, m)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict // registered to another line
		}
	}
	return nil
}

// SetLineDevices replaces the MACs of a line and returns the removed devices
// (their sessions end); kept MACs keep their binding.
func (s *Store) SetLineDevices(ctx context.Context, userID int64, macs []string) (list []Device, removed []int64, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `DELETE FROM stb_devices WHERE user_id = $1 AND NOT (mac = ANY($2)) RETURNING id`, userID, macs)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		removed = append(removed, id)
	}
	rows.Close()
	if err := insertDevices(ctx, tx, userID, macs); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	list, err = s.LineDevices(ctx, userID)
	return list, removed, err
}

// RenameLine changes the login name of a line (ErrConflict when it is taken).
func (s *Store) RenameLine(ctx context.Context, userID int64, username string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET username = $2, updated_at = now() WHERE id = $1`, userID, username)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// BindDevice binds a box on its first sign-in.
func (s *Store) BindDevice(ctx context.Context, id int64, serial, deviceID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE stb_devices SET serial = $2, device_id = $3, bound_at = now()
		WHERE id = $1 AND bound_at IS NULL`, id, serial, deviceID)
	return err
}

// TouchDevice records a sign-in.
func (s *Store) TouchDevice(ctx context.Context, id int64, model, ip string) error {
	_, err := s.pool.Exec(ctx, `UPDATE stb_devices SET last_seen_at = now(), last_ip = $3,
		model = CASE WHEN $2 <> '' THEN $2 ELSE model END WHERE id = $1`, id, model, ip)
	return err
}

// ResetDevice unbinds a device (the box was replaced).
func (s *Store) ResetDevice(ctx context.Context, userID, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE stb_devices SET serial = '', device_id = '', bound_at = NULL
		WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
