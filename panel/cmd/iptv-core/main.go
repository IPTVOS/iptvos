// Command iptv-core is the IPTVOS management API and Xtream Codes emulator.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // TIMEZONE works in minimal images without zoneinfo

	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/emailblock"
	"github.com/IPTVOS/iptvos/panel/internal/events"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/apiv1"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/ctl"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/domains/dns"
	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"github.com/IPTVOS/iptvos/panel/internal/hostops"
	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/ledger"
	"github.com/IPTVOS/iptvos/panel/internal/linewatch"
	"github.com/IPTVOS/iptvos/panel/internal/logos"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
	"github.com/IPTVOS/iptvos/panel/internal/modules"
	"github.com/IPTVOS/iptvos/panel/internal/netguard"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/origin"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/restream"
	"github.com/IPTVOS/iptvos/panel/internal/retention"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/server"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/stats"
	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/storefront/manage"
	"github.com/IPTVOS/iptvos/panel/internal/storefront/site"
	"github.com/IPTVOS/iptvos/panel/internal/streamhealth"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
	"github.com/IPTVOS/iptvos/panel/internal/titlesync"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
	"github.com/IPTVOS/iptvos/panel/internal/xtream/account"
	"io/fs"
)

var version = "dev" // set at build time: -ldflags "-X main.version=1.0.0"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-restore" {
		os.Exit(backupRestore(os.Args[2:])) // the installer's --restore (internal/backup)
	}
	if len(os.Args) > 1 && os.Args[1] == "ctl" {
		// the host command's panel commands (iptvos url, admin, servers, maintenance …; internal/ctl)
		st, _ := os.Stdout.Stat()
		os.Exit(ctl.Main(ctl.FromEnv(os.Stdout, st != nil && st.Mode()&os.ModeCharDevice != 0), os.Args[2:], os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "module-package" {
		os.Exit(modulePackage(os.Args[2:])) // the host command's package with modules (modulepackage.go)
	}
	if len(os.Args) > 1 && os.Args[1] == "ledger-reset" {
		// Go-live after testing: empty the credit ledger (see store.ResetLedger).
		if err := ledgerReset(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ledger-reset:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "docker-proxy" {
		// Read-only Docker API gateway for resource stats (see sysmon.ProxyHandler).
		srv := &http.Server{Addr: ":2375", Handler: sysmon.ProxyHandler("/var/run/docker.sock"),
			ReadHeaderTimeout: 5 * time.Second}
		fmt.Fprintln(os.Stderr, "docker-proxy listening on :2375 (read-only)")
		if err := srv.ListenAndServe(); err != nil {
			fmt.Fprintln(os.Stderr, "fatal:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

// healthcheck is used by the Docker HEALTHCHECK (the image has no shell/curl).
func healthcheck() int {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	// ":8080" or "127.0.0.1:8080": always ask over loopback on that port.
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cfg.Version = version
	if err := httpx.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	bundle, err := i18n.Load(cfg.DefaultLang) // until the settings are loaded (Settings › General)
	if err != nil {
		if bundle, err = i18n.Load("en"); err != nil {
			return err
		}
	}
	if err := modules.AddLocales(bundle); err != nil { // the paid modules' own texts (m.<key>.…)
		return err
	}
	base := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == "error" && a.Value.Kind() == slog.KindString { // a source's address carries its login
			a.Value = slog.StringValue(secure.MaskURLs(a.Value.String()))
		}
		return a
	}}))
	// The panel's last log lines, kept in memory without access data (Maintenance › Logs).
	panelLog := logring.New(logring.Size)
	base = slog.New(logring.Handler(base.Handler(), panelLog))
	log := i18n.NewLogger(bundle, "", base) // logs follow the default language
	log.Info("log.starting", "version", version)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, db.PoolOptions{
		URL: cfg.DatabaseURL, MaxConns: cfg.DBMaxConns, MinConns: cfg.DBMinConns, MaxConnIdleTime: cfg.DBMaxIdle,
		OnRetry: func(err error) { log.Warn("log.db_waiting", "error", err.Error()) },
	})
	if err != nil {
		return err
	}
	defer pool.Close()
	log.Info("log.db_connected")

	n, err := db.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	log.Info("log.migrations_applied", "count", fmt.Sprint(n))
	// the paid modules' own tables (the package with modules; none in the open package)
	if _, err := modules.Migrate(ctx, func(ctx context.Context, fsys fs.FS) (int, error) { return db.MigrateFS(ctx, pool, fsys, ".") }); err != nil {
		return err
	}

	c, err := cache.New(ctx, cache.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword, DB: cfg.RedisDB,
		UserTTL: cfg.UserCacheTTL, ConnWindow: cfg.ConnWindow,
	})
	if err != nil {
		return fmt.Errorf("connect to redis: %w", err)
	}
	defer c.Close()
	log.Info("log.cache_connected")

	st := store.New(pool)
	// The move of Main to another server (#147, Maintenance › Move Main): a
	// panel that moved away stays read only and takes no viewers, and its
	// background work stops (workers: every runner below goes through it;
	// the web server, the stream engine's link port, the settings reload,
	// the update check and the host's metrics keep the process context).
	moveSvc := mainmove.New(st, cfg.DataDir)
	if err := moveSvc.Load(ctx); err != nil {
		base.Warn("the move of Main could not be read", "err", err)
	}
	workers := moveSvc.Workers(ctx)
	authSvc := auth.NewService(st, c)
	if pk, err := secure.PreviewKey(cfg.SecretKey); err == nil {
		previews, _ := secure.NewPreviews(pk)
		authSvc.SetPreviews(previews)
	}
	box, err := secure.NewBox(cfg.SecretKey)
	if err != nil {
		return err
	}
	sysMon := sysmon.New(sysmon.Options{
		DockerURL: cfg.DockerAPIURL, Project: cfg.ComposeProject,
		Units: cfg.SysmonUnits, Interval: 5 * time.Second, History: 120, DataDir: cfg.DataDir,
	})
	go sysMon.Run(ctx)
	workers.Go("connection sync", func(ctx context.Context) { authSvc.RunConnectionSync(ctx, cfg.ConnSyncInterval, log) })

	mail := mailer.New(mailer.Config{
		Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Pass: cfg.SMTPPass, From: cfg.SMTPFrom, TLS: cfg.SMTPTLS,
	})
	if err := admin.LoadMailSettings(ctx, st, box, mail, mail.Config()); err != nil { // Settings › E-mail (SMTP_* taken over once)
		log.Warn("log.mail_settings_failed", "error", err.Error())
	}
	uses := lastuse.New(st) // how the external services answered last (Settings › Integrations)
	admin.WatchMail(mail, st, uses)
	adminAuth, err := adminauth.New(cfg, st, c, bundle, log, mail)
	if err != nil {
		return err
	}

	// Runtime settings (Settings page); the default language
	// follows them.
	set := settings.New(st)
	settings.SetDefaultAdminPath(cfg.AdminPath)
	settings.SetLanguages(bundle.Supported())
	set.SetBanCheck(c.IPBanned)
	set.OnChange(func(v *settings.Values) {
		bundle.SetDefault(v.DefaultLang)
	})
	if err := set.Load(ctx); err != nil {
		return err
	}
	// Server name, language, timezone and update channel live in the database
	// (Settings › General); the .env values are taken over on the first start.
	if err := set.ImportEnv(ctx, map[string]string{"server_name": cfg.ServerName, "default_lang": cfg.DefaultLang,
		"timezone": cfg.Timezone, "update_channel": cfg.UpdateChannel}); err != nil {
		log.Warn("log.settings_import_failed", "error", err.Error())
	}
	go set.Run(ctx, 30*time.Second)

	providers := provider.New(st, box, c, log)
	play := playout.New(st, box, log)  // 24/7 channels
	workers.Go("24/7 lists", play.Run) // their folders, series and categories follow what these have
	logoLib := logos.New(st, cfg.DataDir, log)
	workers.Go("logo index", logoLib.EnsureIndex) // first start: load the logo index from GitHub
	guide := epg.New(st, log)
	guide.SetUploadDir(filepath.Join(cfg.DataDir, "epg"))
	guide.SetAutoMap(func() bool { return set.Get().EPGAutoMap })
	guide.SetLanguages(func() []string { return set.Get().GuideLanguages() })
	play.SetGuideLanguages(func() []string { return set.Get().GuideLanguages() })
	play.SetGuideZone(func() *time.Location { return set.Get().Location() })
	library := vod.New(st, box, log)
	library.SetUses(uses)
	library.SetLimits(func() (int, int) { v := set.Get(); return v.TMDBRate, v.MetadataRefreshDays }) // TMDB rate, periodic refresh
	library.SetRatingCountry(func() string {                                                          // whose age ratings the titles get
		v := set.Get()
		return cmp.Or(v.RatingCountry, vod.RatingCountryOf(v.DefaultContentLanguage, bundle.Default()))
	})
	workers.Go("auto categories", library.RunAutoCategories) // the libraries' automatic categories
	workers.Go("metadata", library.RunMetadata)              // TMDB metadata for new titles
	workers.Go("title works", library.RunWorks)              // versions of one film: open runs of the tool, languages of the files' tracks
	cleanup := retention.New(st, set, log)
	cleanup.SetSweep(logoLib.SweepTitlePictures) // uploaded title pictures nothing shows any more
	workers.Go("retention", cleanup.Run)         // keeps audit and credit history within the retention
	reqs := requests.New(st, set, library, log)

	// Countries of client IPs (line country rules, connection list).
	geo := geoip.New(cfg.DataDir, log)
	workers.Go("geoip", geo.Run)
	set.SetASNLookup(func(ip string) int64 { asn, _ := geo.ASN(ip); return int64(asn) }) // blocked / never-block networks
	authSvc.SetCountries(geo)
	authSvc.SetPanelRule(set) // Security › Countries: the rule for every line without countries of its own
	// What was refused, over all lines (Monitor › Refusals): counts per hour, written in batches.
	refused := refusals.New(st, geo, log)
	workers.Go("refusals", refused.Run) // a panel that moved away counts nothing: without Run the log drops
	moveSvc.OnMoved(refused.Stop)
	authSvc.SetRefusalLog(refused)
	// Providers of client IPs: ISP lock and VPN / proxy / data centre block.
	nets := netguard.New(geo, set, st, c, box)
	nets.SetUses(uses)
	authSvc.SetNetworkGuard(nets)

	// Notifications (Telegram / e-mail / webhook) for problems and events.
	serverName := func() string { return set.Get().ServerName }
	alerts := notify.New(st, box, bundle, log, mail, serverName, cfg.PublicURL)
	workers.Go("notifications", alerts.Run)
	providers.SetNotifier(alerts)
	guide.SetGuideClient(providers.GuideClient) // a provider's guide goes out through its proxies too
	// a provider's single proxy of before becomes an entry under Proxies (0334), once
	if n, err := providers.AdoptLegacyProxies(ctx); err != nil {
		base.Warn("the providers' proxies were not taken over", "err", err)
	} else if n > 0 {
		base.Info("the providers' proxies are entries now", "providers", n)
	}
	workers.Go("provider accounts", providers.RunAccounts) // provider lines: status, expiry, connections (player_api.php)
	reqs.SetNotifier(alerts)
	tz := func() *time.Location { return set.Get().Location() } // Settings › General
	usage := stats.New(st, c, sysMon, log, tz)                  // usage statistics
	usage.SetHistory(func() bool { return set.Get().WatchHistory })
	workers.Go("usage", usage.Run)
	workers.Go("daily report", func(ctx context.Context) { alerts.WatchDaily(ctx, tz) }) // the daily channel report by e-mail
	workers.Go("expiry mail", func(ctx context.Context) {
		alerts.WatchExpiring(ctx, tz, func() notify.ExpiryConfig {
			v := set.Get()
			return notify.ExpiryConfig{NoticeDays: v.ExpiryNoticeDays, ResellerMail: v.ResellerExpiryMail}
		})
	})
	lines := linewatch.New(st, c, set, geo, alerts, log)
	authSvc.SetObserver(lines)                     // IP history, account sharing
	workers.Go("line networks", lines.RunNetworks) // the networks of addresses stored before they were kept
	xc := xtream.New(cfg, bundle, log, authSvc, st, c, set, library.Catalog, play)
	acc := account.New(xc, cfg, bundle, log, authSvc, st, c, set) // customer area and shop
	acc.SetRequests(reqs)
	acc.SetNetworks(func(ip string) (int64, string) { asn, _ := geo.ASN(ip); return int64(asn), geo.Country(ip) }) // whose notes on the status page a visitor sees
	xc.SetNotifier(alerts)
	xc.SetTitleSources(providers)
	xc.SetSourceProxies(providers.Pool())
	adm := admin.New(cfg, bundle, log, authSvc, st, c, sysMon, adminAuth, providers, set, logoLib, guide, library, box, reqs, play, cleanup)
	adm.SetModuleContent(xc) // a paid module's app shows a line's content (modules.LineContent)
	adm.SetNotifier(alerts)
	adm.SetLogRing(panelLog)
	// The events of all channels and servers (Streams › Events): written in batches, a flapping channel is one row.
	eventLog := events.New(st, log)
	workers.Go("events", eventLog.Run)
	adm.SetMailer(mail)
	upd := updates.New(cfg.UpdateURL, func() string { return set.Get().UpdateChannel }, cfg.ReleasePubKey, version) // "update available" in the panel
	upd.SetHost(cfg.ReleaseChannelsDir, cfg.ReleaseCheckFile)                                                       // a private repository: the host reads the channel
	// the release channel (stable or beta, Maintenance › Updates) is read every 2 hours and the dashboard
	// shows a newer version (K-250: every panel during development; narrowed to linked panels per K-117
	// before the public 2.0 release)
	go upd.Run(ctx, 2*time.Hour)
	adm.SetUpdates(upd)
	// the IPTV OS account link (Settings › IPTV OS account): nothing is sent before the owner links (K-03, K-117)
	link := hqlink.New(cfg.HQURL, cfg.HQAllowHTTP, cfg.DataDir, box, version, func(ctx context.Context) (hqlink.Usage, error) {
		var u hqlink.Usage
		var err error
		u.Lines, u.LinesActive, u.Resellers, u.StreamServers, u.Viewers, err = st.LinkUsage(ctx)
		return u, err
	})
	if err := link.SetEntitlementKey(cfg.HQEntitlementKey); err != nil { // a development HQ's key (HQ_ENTITLEMENT_KEY)
		log.Warn("log.hq_link_failed", "error", err.Error())
	}
	adm.SetHQLink(link)
	workers.Go("hq link", link.Run)
	// IPTV OS EPG (K-232): the client is the panel's; the signed address comes from IPTV OS, asked only
	// while the entitlement document lists the EPG module (trial or paid)
	guide.SetIPTVOS(epg.IPTVOS{
		Active: func() bool { _, ok := link.Module(hqlink.ModuleEPG); return ok },
		Resolve: func(ctx context.Context) (*epg.Access, error) {
			a, err := link.EPGSource(ctx)
			switch {
			case errors.Is(err, hqlink.ErrNoEPG):
				return nil, epg.ErrNotEntitled
			case errors.Is(err, hqlink.ErrNotLinked):
				return nil, epg.ErrNotLinked
			case errors.Is(err, hqlink.ErrEPGOff):
				return nil, epg.ErrIPTVOSOff
			case err != nil:
				return nil, err
			}
			return &epg.Access{Base: a.Base, Exp: a.Exp, Sig: a.Sig, ExpiresAt: a.ExpiresAt}, nil
		},
		AllowHTTP: cfg.HQAllowHTTP,
	})
	// imports the due EPG sources – only now: an IPTV OS EPG source needs the link
	workers.Go("epg", guide.Run)
	adm.SetHostOps(hostops.New(cfg.DataDir)) // the update itself: a job for the host (deploy/panel/iptvos)
	// The panel's own backups (Maintenance › Backups): kept on this server, encrypted with the owner's passphrase.
	backups := backup.New(st, box, filepath.Join(cfg.DataDir, "backups"), backup.Source{
		DatabaseURL: cfg.DatabaseURL, PgBinDir: os.Getenv("PG_BIN_DIR"), Settings: backupSettings(), DataDir: cfg.DataDir, Version: version,
	}, tz, log)
	adm.SetBackups(backups)
	workers.Go("backups", backups.Run)
	workers.Go("restart scheduler", adm.RunRestartScheduler) // scheduled automatic restarts of channels
	workers.Go("xui sweep", adm.RunXUISweep)                 // uploaded XUI backups (lines' passwords) go after 24 hours
	workers.Go("vod library", adm.RunVODLibrary)             // every VOD stream becomes a title of Movies or Series on its own
	adm.SetGeo(geo)
	// the check of a source proxy: its exit address is seen at the panel's own address
	providers.SetProxyCheck(func() string {
		if cfg.PublicURL != "" {
			return cfg.PublicURL
		}
		return set.Get().PanelURL
	}, geo.Country)
	workers.Go("source proxy checks", providers.RunProxyChecks)
	shopStats := analytics.New(pool, "shop", geo.Country) // the shop's visitors (first party, no cookies)
	shopStats.Hosting = func(ip string) bool {            // visits from data-centre networks are kept apart
		asn, org := geo.ASN(ip)
		return asn != 0 && geoip.HostingNetwork(int64(asn), org)
	}
	shopStats.Extras = admin.ShopExtras(st) // the paid orders and the revenue of the same storefronts
	acc.SetAnalytics(shopStats)
	adm.SetAnalytics(shopStats)
	workers.Go("shop stats", func(ctx context.Context) {
		for {
			shopStats.Sweep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(24 * time.Hour):
			}
		}
	})
	adm.SetNetGuard(nets)
	// Stream health: running channels, failed ingests, scheduled source checks.
	health := streamhealth.New(st, set, log)
	health.SetNotifier(alerts)
	workers.Go("stream health", health.Run)
	adm.SetStreamHealth(health)
	workers.Go("provider additions", adm.RunProviderAutoAdd) // new playlist entries, once a day where it is on
	// Title sync: channel names follow their provider (opt-in per channel).
	titles := titlesync.New(st, providers, set, log)
	titles.SetNotifier(alerts)
	workers.Go("title sync", titles.Run)
	adm.SetTitleSync(titles)
	// Restream suspects: lines that look re-sold or re-streamed (hourly, no connections).
	restreams := restream.New(st, nets, c, log, tz)
	restreams.SetNotifier(alerts)
	fetches := restream.NewFetches(c) // what the lines fetch of the library: a line that copies it is a suspect
	restreams.SetFetches(fetches)
	xc.SetFetches(fetches)
	workers.Go("library fetches", fetches.Run)
	workers.Go("restreams", restreams.Run)
	adm.SetRestream(restreams)
	// Unlimited plans: monthly fee from the balance; unpaid trees stop playing.
	planSvc := plans.New(st, set, log)
	planSvc.SetNotifier(alerts)
	auth.SuspendedOwner = planSvc.Suspended
	adminAuth.SetLinesPausedHook(planSvc.Refresh)
	workers.Go("plans", planSvc.Run)
	adm.SetPlans(planSvc)
	// Credit ledger: hash chain and balances checked daily.
	ledgerCheck := ledger.New(st, log)
	ledgerCheck.SetNotifier(alerts)
	workers.Go("ledger", ledgerCheck.Run)
	adm.SetLedger(ledgerCheck)
	// Origin protection: Cloudflare mode, leak check.
	orig := origin.New(set, st, log, cfg.PublicURL)
	workers.Go("origin", orig.Run)
	adm.SetOrigin(orig)
	workers.Go("health mail", func(ctx context.Context) { alerts.WatchHealth(ctx, adm.HealthIssues) })
	// Payments (11Pay, manual): reseller credits, renewals in the customer area, shop.
	bill := billing.New(st, c, box, set, bundle, log, mail, cfg.PublicURL)
	bill.SetNotifier(alerts)
	// Storefronts: the shops of the panel, each on its own domains.
	fronts := storefront.NewResolver(st)
	bill.SetStorefronts(fronts)
	// the shop's free trial: no throwaway e-mail addresses – the panel's own
	// lists (synced daily)
	emailGuard := emailblock.New(pool, st, func(source, e string) { log.Warn("log.email_sync_failed", "source", source, "error", e) })
	if err := emailGuard.Load(ctx); err != nil {
		log.Warn("log.email_sync_failed", "source", "load", "error", err.Error())
	}
	workers.Go("e-mail lists", func(ctx context.Context) {
		for {
			emailGuard.Sync(ctx, false)
			emailGuard.Prune(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	})
	bill.SetEmailCheck(func(ctx context.Context, email string) error {
		cfg := emailGuard.Config(ctx)
		if cfg.Enabled {
			var rf *emailblock.Refusal
			if err := emailGuard.Check(ctx, email); errors.As(err, &rf) {
				emailGuard.Note(ctx, err, "shop")
				return err
			}
		}
		return nil
	})
	adm.SetEmailGuard(emailGuard)
	workers.Go("billing", bill.Run) // checks open invoices every minute
	acc.SetBilling(bill)
	acc.SetMailer(mail)
	adminAuth.SetSettings(set)
	// ALTCHA on the public forms (proof of work, no third party).
	forms := altcha.New(cfg.SecretKey, c, bundle, func() bool { return set.Get().AltchaEnabled })
	adminAuth.SetAltcha(forms)
	acc.SetAltcha(forms)
	adm.SetAltcha(forms)
	// Reseller white label under their own domains.
	brands := branding.New(st, cfg.DataDir, cfg.PublicURL)
	// Domains of the installation (panel, customer area, shop, login DNS, delivery).
	doms := domains.New(st, cfg.PublicURL)
	doms.SetNotifier(alerts)
	bill.SetLoginURL(doms.LoginURL)
	doms.SetNetwork(orig.IsCloudflare, orig.MainIPs)
	records := dns.New(st, doms, box, cfg.CloudflareAPI, cfg.PublicURL) // Cloudflare
	records.SetUses(uses)
	adm.SetDNS(records)
	orig.SetToken(records.DNSConnected)
	adm.SetUses(uses)
	// Subtitles added to movies and episodes later: uploaded, or from OpenSubtitles with the operator's own account.
	subs := subtitles.New(st, box, log, uses, version)
	var subsOld func(itemID, episodeID int64) string // set with the stream engine
	adm.SetSubtitles(subs, func(itemID, episodeID int64) string {
		if subsOld == nil {
			return ""
		}
		return subsOld(itemID, episodeID)
	})
	workers.Go("subtitles", subs.Run)
	workers.Go("domains", doms.Run)
	brands.SetExtraDomains(doms.Known)
	brands.SetOperator(func() (string, string) { v := set.Get(); return v.ServerName, v.ServerLogo })
	brands.SetStorefront(func(r *http.Request) *branding.Brand {
		f := storefront.From(r.Context())
		if f == nil || f.IsDefault {
			return nil // the shop of before: the panel's or the reseller's brand
		}
		support := f.Support.Text
		if support == "" {
			support = f.Support.Email
		}
		return &branding.Brand{Name: f.Name, Logo: f.Logo, Color: storefront.Tokens(f.ThemeID, f.Tokens)["primary"], Support: support}
	})
	adm.SetBranding(brands)
	// The panel's API for storefronts, and their hourly jobs.
	sfManage := manage.New(manage.Deps{Store: st, Cache: c, Billing: bill, Domains: doms, Mailer: mail, I18n: bundle, Log: log,
		DataDir: cfg.DataDir, Analytics: shopStats, Zone: func() *time.Location { return set.Get().Location() }})
	// Their rendered pages (on a storefront's own domains) and the visitor
	// figures per storefront.
	sfSite := site.New(site.Deps{Store: st, Fronts: fronts, Billing: bill, Bundle: bundle, Cache: c, Altcha: forms, Mail: mail, DataDir: cfg.DataDir})
	shopStats.SiteOf = site.SiteOf
	shopStats.OwnHosts = sfSite.OwnHosts // a storefront's own domains are no referrers
	shopStats.OnMark = sfSite.MarkSeen   // a hero test's version is seen once per session
	sfManage.OnChange(func() { fronts.Invalidate(); sfSite.InvalidateCache() })
	workers.Go("storefronts", sfManage.Run)
	adm.SetDomains(doms)
	// Adult Content is no longer part of the panel: the libraries it made stay
	// off, with their files and titles (as the module switched off left them)
	if err := st.DisableAdultLibraries(ctx); err != nil {
		log.Warn("log.adult_libraries_off_failed", "error", err.Error())
	}
	xc.SetDomains(doms)
	acc.SetDomains(doms)
	adminAuth.SetBranding(brands)
	xc.SetBranding(brands)
	acc.SetBranding(brands)
	// Webhooks of the public API (line, order and customer events).
	apiHooks := webhooks.New(st, box, log)
	workers.Go("api hooks", apiHooks.Run)
	workers.Go("api hooks expiry", apiHooks.RunExpiry)
	adm.SetWebhooks(apiHooks)
	acc.SetWebhooks(apiHooks)
	bill.SetWebhooks(apiHooks)
	health.SetWebhooks(apiHooks)
	lines.SetWebhooks(apiHooks)
	alerts.OnHealth(apiHooks.Health) // the stream servers
	alerts.SetPanelURL(func() string { return set.Get().PanelURL })
	alerts.SetPanelPaths(func() (string, string) { v := set.Get(); return v.AdminPath, v.ResellerPath })
	adm.SetCustomerInviter(acc.InviteCustomer)
	tpls := mailtpl.New(st, bundle, set) // the customer e-mails as templates (Settings › E-mail templates)
	adm.SetMailTemplates(tpls)
	acc.SetTemplates(tpls)
	bill.SetTemplates(tpls)
	workers.Go("newsletters", adm.RunNewsletters) // the panel's newsletter
	adm.SetCustomerAreaOpener(acc.OpenAs)
	// Support tickets: customers → their reseller, each account → the one above, e-mail in and out.
	support := tickets.New(st, box, mail, bundle, log, set, c, cfg.PublicURL)
	support.SetNotifier(alerts)
	support.SetWebhooks(apiHooks)
	support.SetActiveConnections(authSvc.ActiveConnections)
	support.SetTimezone(tz) // support hours of the SLA
	workers.Go("tickets", support.Run)
	adm.SetTickets(support)
	acc.SetTickets(support)
	// The stream engine: the panel is Main of its stream servers (#45).
	engine2, err := streamlink.FromEnv(ctx, streamlink.Options{Pool: pool, Box: box, DataDir: cfg.DataDir, Log: base, Notify: alerts, Move: moveSvc,
		Lease: streamlink.NewRedisLease(c.Redis()), // the channels' source nodes (#52)
		// a load balancer gets this panel's release, from Main only (#65; the files the host keeps)
		ReleaseDir: cfg.ReleaseDistDir, Version: version,
		// "Keep running" between two times of day: the panel's clock
		Location: func() *time.Location { return set.Get().Location() },
		// ...and follows it by itself after an update (#181; Maintenance › Updates)
		AutoUpdateAgents: func() bool { return set.Get().AutoUpdateAgents },
		Country:          geo.Country, // the servers' countries on the Servers page (#145)
		ASN:              geoASN(geo), // the reach watch's networks (#193)
		GeoReady:         func() (bool, bool) { return geo.Ready(), geo.ASNReady() },
		Events:           eventLog, // Streams › Events
		ReachAlerts: func() bool {
			rules, err := adm.AlertRules(ctx)
			return err == nil && rules.Reach.On
		},
		Suspended: func(owner int64) bool { return auth.SuspendedOwner != nil && auth.SuspendedOwner(owner) },
		// the operator's source proxies: the same set and pool as the panel's own requests to a provider
		SourceProxies: providers.ProxySet, OwnProxies: providers.Pool()}, cfg.PublicURL)
	engineOff := "" // why its API answers 404: Servers says what is missing (#170)
	if err != nil {
		base.Warn("the stream engine is off", "err", err)
		if errors.Is(err, streamlink.ErrNoLinkHost) {
			engineOff = "error.engine_no_link_host"
		}
	} else if engine2 != nil {
		xc.SetStreamEngine(engine2)
		acc.SetStreamEngine(engine2)
		// the admin views (#82): connections and kick, live states and
		// tracks, start / stop / restart, start history, stream health,
		// statistics and the lines' connection counts from the servers' reports
		adm.SetStreamEngine(engine2)
		// The alert thresholds (Streams › Events): off until the operator switches one on, but for the networks that do not arrive.
		thresholds := &events.Watcher{Notify: alerts, Rules: func() (events.Rules, error) { return adm.AlertRules(ctx) },
			Past: func(ctx context.Context) ([]store.OpsIncident, error) {
				return st.OpsIncidentsWith(ctx, events.IncidentPrefix, events.PastSince(time.Now()))
			},
			Facts: func(channels []int64) events.Facts {
				f := engine2.AlertFacts(channels)
				f.Now = f.Now.In(set.Get().Location()) // the quiet hours are the panel's time of day
				return f
			},
			Names: func(ctx context.Context) map[int64]string { names, _ := st.ProviderNames(ctx); return names }}
		alerts.SetReminderRules(notify.ReminderRules{Prefix: events.IncidentPrefix, Rule: func(key string) ([]int, bool) {
			rules, err := adm.AlertRules(ctx)
			if err != nil { // the next round has them
				return nil, true
			}
			return rules.Reminder(key, time.Now().In(set.Get().Location()))
		}})
		workers.Go("alert thresholds", thresholds.Run)
		subs.OnChange(engine2.SubsChanged) // the stream servers take a title's added subtitles
		subsOld = engine2.SubtitlesNeedUpdate
		health.SetEngine(engine2)
		engine2.SetHealth(health)
		usage.SetEngine(engine2)
		// what the lines fetch of the titles the stream servers send
		engine2.SetVODFetch(fetches.Observe)
		engine2.SetPanelConnections(func(ctx context.Context, line int64, ip string) int { // titles the panel passes on
			n, _ := c.ConnectionsElsewhere(ctx, line, ip)
			return n
		})
		engine2.SetPanelSessions(func(ctx context.Context, line int64) []streamlink.PanelHeld { // for the lines' rules (streamlink/linerule.go)
			held, _ := c.HeldConnections(ctx, line)
			out := make([]streamlink.PanelHeld, len(held))
			for i, h := range held {
				out[i] = streamlink.PanelHeld{ID: h.ID, IP: h.IP, Since: h.Since}
			}
			return out
		}, func(ctx context.Context, line int64, id string) {
			_ = c.EndConnection(ctx, line, id)
		})
		engine2.SetRemoteTitles(func(ctx context.Context, itemID, episodeID int64) (streamlink.RemoteTitle, error) {
			f, err := st.BestFile(ctx, itemID, episodeID)
			if errors.Is(err, store.ErrNotFound) || (err == nil && (f.SourceURL == "" || strings.HasPrefix(f.SourceURL, "engine://"))) {
				return streamlink.RemoteTitle{}, streamlink.ErrNoRemote
			}
			if err != nil {
				return streamlink.RemoteTitle{}, err
			}
			return streamlink.RemoteTitle{ItemID: f.ItemID, Servers: f.ServerIDs, Provider: f.ProviderID, Container: f.Container, MeasuredMS: f.MeasuredMS(),
				Source: func(ctx context.Context) (vodremote.Source, error) {
					return providers.TitleSource(ctx, f.SourceURL, f.SourceRequest, f.ProviderID)
				}}, nil
		})
		orig.SetMainStreams(engine2.MainStreams)     // the leak check
		orig.SetPlayHosts(func() []origin.PlayHost { // the Cloudflare check: the stream servers' names
			var out []origin.PlayHost
			for _, p := range engine2.PlayHosts() {
				out = append(out, origin.PlayHost(p))
			}
			return out
		})
		authSvc.SetExtraConnections(engine2.LineConnections) // the lines' connections on the stream servers
		providers.SetTitles(engine2.ProviderTitles)
		providers.SetRunning(engine2.RunningChannels) // the provider connections the channels hold (a backup: its provider)
		workers.Go("channel checks", func(ctx context.Context) {
			health.RunIdle(ctx, engine2, func(ctx context.Context, id, ch int64) (int, bool, error) {
				if free, ok := engine2.PoolRoom(id, ch); ok {
					return free, true, nil
				}
				return providers.Room(ctx, id)
			})
		})
	}
	if engine2 != nil {
		adm.SetMainMove(moveSvc, engine2)
	} else {
		adm.SetMainMove(moveSvc, nil)
	}
	// Cards over the picture: announcements and the renewal reminder on top of a live channel.
	cardSvc := cards.New(st, bundle, base, func() string { return set.Get().DefaultLang }, func(ctx context.Context, account int64) bool {
		a, err := st.AdminByID(ctx, account)
		if err != nil {
			return false
		}
		r, err := st.EffectiveRights(ctx, a, adminAuth.TrialDefaults())
		return err == nil && r.Cards
	})
	xc.SetCards(cardSvc, geo.Country)
	if engine2 != nil {
		adm.SetCards(cardSvc, engine2)
		workers.Go("cards", func(ctx context.Context) { engine2.RunCards(ctx, cardSvc) })
	} else {
		adm.SetCards(cardSvc, nil)
	}
	workers.Go("status watch", adm.RunStatusWatch) // incidents when channels freeze (status page, customer area; #131)
	workers.Go("status page", adm.RunStatusPage)   // the status page's checks and maintenance windows (#187)
	// Videos instead of playback errors (expired, blocked, too many devices, offline …).
	clips := statusclip.New(cfg.DataDir, st)
	xc.SetStatusClips(clips)
	adm.SetStatusClips(clips)
	// Reseller API v1: its line writes run through the panel's handlers.
	apiV1 := apiv1.New(adminAuth, st, bundle, log, version)
	apiV1.SetLines(adm.Lines())
	if engine2 != nil {
		apiV1.SetEngine(engine2) // the channels' states and the servers
	}
	apiV1.SetWHMCSModule(adm.WHMCSModuleDir) // the module's own updates come from its panel
	apiV1.SetStorefronts(sfManage)           // the setup wizard's external-shop addresses

	deps := server.Deps{
		Auth:      adminAuth,
		Bundle:    bundle,
		Log:       log,
		Store:     st,
		Cache:     c,
		Xtream:    xc,
		Account:   acc,
		Admin:     adm,
		APIv1:     apiV1,
		Billing:   bill,
		Set:       set,
		Brands:    brands,
		Domains:   doms,
		Fronts:    fronts,
		SFManage:  sfManage,
		Site:      sfSite,
		Altcha:    forms,
		PublicURL: cfg.PublicURL,
		Move:      moveSvc,
	}
	if engine2 != nil {
		deps.Engine = engine2
	} else {
		deps.EngineOff = engineOff
	}
	servers := []*http.Server{
		{Addr: cfg.HTTPAddr, Handler: server.Public(deps), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second},
	}
	errCh := make(chan error, len(servers))
	for _, srv := range servers {
		log.Info("log.http_listening", "addr", srv.Addr)
		go func(srv *http.Server) {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}(srv)
	}

	select {
	case <-ctx.Done():
	case err := <-errCh:
		return err
	}
	log.Info("log.shutdown")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	guide.Stopping(shutdownCtx) // a guide import that ends with the panel now is no failed import (epg.settingImporting)
	for _, srv := range servers {
		_ = srv.Shutdown(shutdownCtx)
	}
	workers.Wait(shutdownCtx)  // the database stays open until they are done
	refused.Close(shutdownCtx) // what the web server refused while it stopped
	return nil
}

// backupSettings: the server's settings a backup carries (backup.SettingKeys), from the environment.
func backupSettings() map[string]string {
	out := map[string]string{}
	for _, k := range backup.SettingKeys {
		if v, ok := os.LookupEnv(k); ok {
			out[k] = v
		}
	}
	return out
}

// geoASN is the GeoIP ASN lookup for the stream engine's reach watch
// (streamlink.Options.ASN, #193).
func geoASN(geo *geoip.Service) func(string) (int64, string) {
	return func(ip string) (int64, string) {
		n, org := geo.ASN(ip)
		return int64(n), org
	}
}
