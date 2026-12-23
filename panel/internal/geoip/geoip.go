// Package geoip maps client IPs to countries and networks (ASN / ISP) with
// the free DB-IP "IP to Country Lite" and "IP to ASN Lite" databases
// (CC BY 4.0, https://db-ip.com). They are downloaded on first start and
// refreshed monthly into DATA_DIR/geoip.
//
// Without a database every lookup returns "" / 0 – country and ISP rules are
// then not enforced (a missing download must not lock every customer out).
package geoip

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

const (
	refreshAge  = 32 * 24 * time.Hour
	checkEvery  = 12 * time.Hour
	maxDownload = 64 << 20
	// Attribution required by the CC BY 4.0 licence of the databases.
	Attribution = "IP Geolocation by DB-IP (https://db-ip.com)"
)

// dbFile is one downloadable database.
type dbFile struct {
	name string // file in DATA_DIR/geoip
	url  string // %s = YYYY-MM

	mu     sync.RWMutex
	db     *maxminddb.Reader
	built  time.Time
	errMsg string
}

var (
	countryURL = "https://download.db-ip.com/free/dbip-country-lite-%s.mmdb.gz"
	asnURL     = "https://download.db-ip.com/free/dbip-asn-lite-%s.mmdb.gz"
)

type Service struct {
	dir     string
	log     *i18n.Logger
	client  *http.Client
	country *dbFile
	asn     *dbFile
}

func New(dataDir string, log *i18n.Logger) *Service {
	return &Service{
		dir: filepath.Join(dataDir, "geoip"), log: log, client: &http.Client{Timeout: 2 * time.Minute},
		country: &dbFile{name: countryName, url: countryURL},
		asn:     &dbFile{name: "dbip-asn-lite.mmdb", url: asnURL},
	}
}

// Status describes the loaded databases for the UI.
type Status struct {
	Loaded      bool      `json:"loaded"`
	Built       time.Time `json:"built,omitempty"`
	Error       string    `json:"error,omitempty"`
	ASNLoaded   bool      `json:"asn_loaded"`
	ASNBuilt    time.Time `json:"asn_built,omitempty"`
	Attribution string    `json:"attribution"`
}

func (s *Service) Status() Status {
	if s == nil {
		return Status{Attribution: Attribution}
	}
	st := Status{Attribution: Attribution}
	s.country.mu.RLock()
	st.Loaded, st.Built, st.Error = s.country.db != nil, s.country.built, s.country.errMsg
	s.country.mu.RUnlock()
	s.asn.mu.RLock()
	st.ASNLoaded, st.ASNBuilt = s.asn.db != nil, s.asn.built
	if st.Error == "" {
		st.Error = s.asn.errMsg
	}
	s.asn.mu.RUnlock()
	return st
}

func (f *dbFile) reader() *maxminddb.Reader {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.db
}

func parseIP(ip string) net.IP { return net.ParseIP(strings.TrimSpace(ip)) }

// Country returns the ISO 3166 code of ip ("" when unknown or private).
func (s *Service) Country(ip string) string {
	if s == nil {
		return ""
	}
	addr, db := parseIP(ip), s.country.reader()
	if addr == nil || db == nil {
		return ""
	}
	var rec struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := db.Lookup(addr, &rec); err != nil {
		return ""
	}
	return rec.Country.ISOCode
}

// ASN returns the network (autonomous system) of ip: its number and the
// organisation (ISP, hoster). 0 when unknown or private.
func (s *Service) ASN(ip string) (uint, string) {
	if s == nil {
		return 0, ""
	}
	addr, db := parseIP(ip), s.asn.reader()
	if addr == nil || db == nil {
		return 0, ""
	}
	var rec struct {
		Number uint   `maxminddb:"autonomous_system_number"`
		Org    string `maxminddb:"autonomous_system_organization"`
	}
	if err := db.Lookup(addr, &rec); err != nil {
		return 0, ""
	}
	return rec.Number, rec.Org
}

// Ready reports whether country lookups can answer.
func (s *Service) Ready() bool { return s != nil && s.country.reader() != nil }

// ASNReady reports whether network lookups can answer.
func (s *Service) ASNReady() bool { return s != nil && s.asn.reader() != nil }

// Load opens the databases that are on disk now, without downloading
// (Run does this first; tests and tools use it alone).
func (s *Service) Load() {
	for _, f := range []*dbFile{s.country, s.asn} {
		_ = s.open(f)
	}
}

// CountryFile is the country database's path under DATA_DIR (tests and
// local panels put a database of their own there).
func CountryFile(dataDir string) string { return filepath.Join(dataDir, "geoip", countryName) }

// countryName is the country database's file name in DATA_DIR/geoip.
const countryName = "dbip-country-lite.mmdb"

// Run loads the databases from disk, downloads them when missing or old, and
// checks for a new month's edition twice a day.
func (s *Service) Run(ctx context.Context) {
	for _, f := range []*dbFile{s.country, s.asn} {
		if err := s.open(f); err == nil {
			s.log.Info("log.geoip_loaded", "built", f.built.Format("2006-01-02"))
		}
	}
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		for _, f := range []*dbFile{s.country, s.asn} {
			path := filepath.Join(s.dir, f.name)
			if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) > refreshAge {
				if err := s.download(ctx, f); err != nil {
					f.mu.Lock()
					f.errMsg = err.Error()
					f.mu.Unlock()
					s.log.Warn("log.geoip_failed", "error", err.Error())
				} else if err := s.open(f); err == nil {
					s.log.Info("log.geoip_loaded", "built", f.built.Format("2006-01-02"))
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) open(f *dbFile) error {
	db, err := maxminddb.Open(filepath.Join(s.dir, f.name))
	if err != nil {
		return err
	}
	f.mu.Lock()
	old := f.db
	f.db, f.errMsg = db, ""
	f.built = time.Unix(int64(db.Metadata.BuildEpoch), 0).UTC()
	f.mu.Unlock()
	if old != nil {
		go func() { time.Sleep(time.Minute); old.Close() }() // let running lookups finish
	}
	return nil
}

// download fetches this month's edition (or last month's, early in a month).
func (s *Service) download(ctx context.Context, f *dbFile) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	now := time.Now().UTC()
	var lastErr error
	for _, month := range []time.Time{now, now.AddDate(0, -1, 0)} {
		url := fmt.Sprintf(f.url, month.Format("2006-01"))
		if lastErr = s.fetch(ctx, url, filepath.Join(s.dir, f.name)); lastErr == nil {
			return nil
		}
	}
	return lastErr
}

func (s *Service) fetch(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "IPTVOS")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("download " + resp.Status)
	}
	gz, err := gzip.NewReader(io.LimitReader(resp.Body, maxDownload))
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "geoip-*.mmdb")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, io.LimitReader(gz, maxDownload)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Only a database that opens replaces the current one.
	db, err := maxminddb.Open(tmp.Name())
	if err != nil {
		return fmt.Errorf("downloaded file is not a valid database: %w", err)
	}
	db.Close()
	return os.Rename(tmp.Name(), path)
}
