// Package config loads runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr string // public API (XC endpoints, admin API, web player)
	LogLevel slog.Level

	DatabaseURL string
	DBMaxConns  int32
	DBMinConns  int32
	DBMaxIdle   time.Duration // a connection unused this long is closed (down to DBMinConns)

	RedisAddr     string
	RedisPassword string
	RedisDB       int

	// Taken over into the database on the first start, then set in the panel
	// (Settings › General): read them through the settings, not here.
	DefaultLang string
	ServerName  string
	Timezone    string

	AdminToken string
	// AdminTokenFrom: the addresses ADMIN_TOKEN is accepted from (comma
	// separated IPs or CIDRs, "any" = everywhere). The default is the server
	// itself: the host command (sudo iptvos …) calls 127.0.0.1, while a request
	// through Caddy carries its client's address. The first-run setup page is
	// not limited by it.
	AdminTokenFrom string

	// CloudflareAPI overrides the Cloudflare API address (tests only; "" = the real API).
	CloudflareAPI string
	// TrustedProxies whose X-Forwarded-For / -Proto headers are believed
	// (comma separated IPs or CIDRs, e.g. "127.0.0.1,::1" for a local Caddy).
	TrustedProxies string
	// Version of this build (set by main, shown in the panel).
	Version string

	TokenTTL         time.Duration
	UserCacheTTL     time.Duration
	ConnWindow       time.Duration
	ConnSyncInterval time.Duration

	SecretKey  string        // encrypts secrets at rest (TOTP); keep stable across restarts
	DataDir    string        // writable directory (logo library cache)
	PublicURL  string        // panel base URL used in e-mail links, e.g. https://panel.example.com
	AdminPath  string        // default access code of the admin panel (ADMIN_PATH, set by install.sh)
	SessionTTL time.Duration // admin session idle timeout

	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string
	SMTPTLS  string // starttls | tls | none

	// Updates from the release channel (written by install.sh): server, channel
	// (taken over once, then Settings › General) and the release public key
	// the channel file is signed with.
	UpdateURL     string
	UpdateChannel string
	ReleasePubKey string
	// With the release token (a private repository) the host reads the
	// channel for the panel: its answer's directory and the panel's request
	// file (RELEASE_CHANNELS_DIR, RELEASE_CHECK_FILE; updates.SetHost).
	ReleaseChannelsDir string
	ReleaseCheckFile   string
	// ReleaseDistDir holds the release files Main keeps for its load
	// balancers (RELEASE_DIST_DIR, <dir>/<version>/; streamlink).
	ReleaseDistDir string
	// DocsDir holds CHANGELOG.md and ROADMAP.md (default: the release directory
	// next to bin/, where the installer puts them).
	DocsDir string
	// The IPTV OS account link (internal/hqlink): where a panel links to when its
	// owner asks (HQ_URL, default https://iptv-os.com) and, for a dev machine
	// only, plain http (HQ_ALLOW_HTTP=1). Nothing is sent before the owner links.
	HQURL       string
	HQAllowHTTP bool
	// HQEntitlementKey: the key a development HQ signs module entitlements with
	// (HQ_ENTITLEMENT_KEY, PEM or base64); ignored for iptv-os.com, whose key is built in.
	HQEntitlementKey string

	DockerAPIURL   string // read-only Docker socket proxy for resource stats ("" = off)
	ComposeProject string
	// SysmonUnits: native installations, "name=unit,…" (e.g.
	// core=iptvos-core.service,agent=iptvos-agent.service) for the resource view.
	SysmonUnits map[string]string
}

func Load() (*Config, error) {
	c := &Config{
		HTTPAddr:         env("HTTP_ADDR", ":8080"),
		DatabaseURL:      env("DATABASE_URL", ""),
		DBMaxConns:       int32(envInt("DB_MAX_CONNS", 20)),
		DBMinConns:       int32(envInt("DB_MIN_CONNS", 2)),
		DBMaxIdle:        envDuration("DB_MAX_CONN_IDLE", 5*time.Minute),
		RedisAddr:        env("REDIS_ADDR", "iptv-cache:6379"),
		RedisPassword:    env("REDIS_PASSWORD", ""),
		RedisDB:          envInt("REDIS_DB", 0),
		DefaultLang:      env("DEFAULT_LANG", "en"),
		ServerName:       env("SERVER_NAME", "IPTVOS"),
		Timezone:         env("TIMEZONE", "UTC"),
		AdminToken:       env("ADMIN_TOKEN", ""),
		AdminTokenFrom:   env("ADMIN_TOKEN_FROM", "127.0.0.1,::1"),
		TrustedProxies:   env("TRUSTED_PROXIES", ""),
		TokenTTL:         envDuration("TOKEN_TTL", 24*time.Hour),
		UserCacheTTL:     envDuration("USER_CACHE_TTL", 60*time.Second),
		ConnWindow:       envDuration("CONN_WINDOW", 30*time.Second),
		ConnSyncInterval: envDuration("CONN_SYNC_INTERVAL", 10*time.Second),
		DockerAPIURL:     strings.TrimRight(env("DOCKER_API_URL", ""), "/"),
		SecretKey:        env("SECRET_KEY", ""),
		CloudflareAPI:    env("CLOUDFLARE_API_URL", ""),
		DataDir:          env("DATA_DIR", "/data"),
		PublicURL:        strings.TrimRight(env("PUBLIC_URL", ""), "/"),
		AdminPath:        strings.ToLower(strings.Trim(env("ADMIN_PATH", "admin"), "/ ")),
		SessionTTL:       envDuration("ADMIN_SESSION_TTL", 12*time.Hour),
		SMTPHost:         env("SMTP_HOST", ""),
		SMTPPort:         envInt("SMTP_PORT", 587),
		SMTPUser:         env("SMTP_USER", ""),
		SMTPPass:         env("SMTP_PASS", ""),
		SMTPFrom:         env("SMTP_FROM", ""),
		SMTPTLS:          env("SMTP_TLS", "starttls"),
		UpdateURL:        strings.TrimRight(env("UPDATE_URL", ""), "/"),
		UpdateChannel:    env("UPDATE_CHANNEL", "stable"),
		ReleasePubKey:    env("RELEASE_PUBKEY", "/opt/iptvos/release-signing.pub"),
		DocsDir:          env("DOCS_DIR", ""),
		HQURL:            strings.TrimRight(env("HQ_URL", ""), "/"),
		HQAllowHTTP:      env("HQ_ALLOW_HTTP", "") == "1",
		HQEntitlementKey: env("HQ_ENTITLEMENT_KEY", ""),
		ComposeProject:   env("COMPOSE_PROJECT", "iptvos"),
		SysmonUnits:      map[string]string{},
	}
	c.ReleaseChannelsDir, c.ReleaseCheckFile = env("RELEASE_CHANNELS_DIR", ""), env("RELEASE_CHECK_FILE", "")
	c.ReleaseDistDir = env("RELEASE_DIST_DIR", "")
	for _, kv := range strings.Split(env("SYSMON_UNITS", ""), ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(kv), "="); ok && k != "" && v != "" {
			c.SysmonUnits[k] = v
		}
	}
	if err := c.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); err != nil {
		return nil, fmt.Errorf("LOG_LEVEL: %w", err)
	}

	var missing []string
	for name, v := range map[string]string{
		"DATABASE_URL": c.DatabaseURL,
		"ADMIN_TOKEN":  c.AdminToken,
		"SECRET_KEY":   c.SecretKey,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, errors.New("missing required environment variables: " + strings.Join(missing, ", "))
	}
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(env(key, "")); err == nil {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(env(key, "")); err == nil {
		return v
	}
	return def
}
