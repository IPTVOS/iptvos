// Package admin is a minimal token-protected management API.
//
//	GET    /api/admin/users          list users (with live connection count)
//	POST   /api/admin/users          create user
//	PATCH  /api/admin/users/{id}     update user (partial)
//	DELETE /api/admin/users/{id}     delete user
//	GET    /api/admin/streams        list streams
//	POST   /api/admin/streams        create stream
//	PATCH  /api/admin/streams/{id}   update stream (partial)
//	DELETE /api/admin/streams/{id}   delete stream
//	GET    /api/admin/stats            dashboard
//	GET    /api/admin/system           CPU / RAM / network per service + history
//	GET    /api/admin/connections      live sessions; POST .../{id}/kick disconnects one
//	/api/admin/categories, /api/admin/bouquets  see catalog.go
//
// Access control (session cookie or API token, roles, CSRF) is provided by
// the Guard (adminauth.Service).
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"

	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/domains/dns"
	"github.com/IPTVOS/iptvos/panel/internal/emailblock"
	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"github.com/IPTVOS/iptvos/panel/internal/hostops"
	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/ledger"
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
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/restream"
	"github.com/IPTVOS/iptvos/panel/internal/retention"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamhealth"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
	"github.com/IPTVOS/iptvos/panel/internal/titlesync"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

type Handler struct {
	worksSeen      worksPreview        // what One title per film would do, counted now and then (titleworks.go)
	toolCounts     toolCounts          // the counts of the tools that delete lines (tools.go)
	brands         *branding.Service   // the panel's logo upload
	clips          *statusclip.Service // videos instead of playback errors
	cards          *cards.Service      // cards over the picture (cards.go)
	cardEngine     CardEngine
	cfg            *config.Config
	b              *i18n.Bundle
	log            *i18n.Logger
	auth           *auth.Service
	st             *store.Store
	c              *cache.Cache
	sys            *sysmon.Monitor
	guard          *adminauth.Service // authentication, roles, reseller scope, password sealing
	prov           *provider.Service  // upstream M3U lines, checks, connection limits
	set            *settings.Service  // runtime panel settings
	logos          *logos.Library     // hosted TV logo library
	epg            *epg.Service       // XMLTV guide import and mapping
	vod            *vod.Service       // VOD library: metadata, categories
	secretBox      *secure.Box        // seals secrets (mail account, webhooks)
	req            *requests.Service  // requests and problem reports
	play           *playout.Service   // 24/7 channels from VOD files
	retention      *retention.Service // log cleanup
	notify         *notify.Service    // notification channels
	mail           *mailer.Mailer     // SMTP (Settings › E-mail or SMTP_* of the server)
	updates        *updates.Checker   // release channel (update available)
	hqLink         *hqlink.Service    // the IPTV OS account link (hqlink.go)
	packageNeeds   func() []string    // tests: the modules that need the package with modules (else hqLink's)
	uses           *lastuse.Tracker   // the external services' last use (integrations.go)
	backups        *backup.Service    // the panel's own backups (maintenance.go)
	move           *mainmove.Service  // the move of Main to another server (mainmove.go, #147)
	mover          MainMover          // its link part (the stream engine); nil: off
	hostops        *hostops.Service   // this server's host jobs: its updates (updates.go)
	links          *secure.PlayBox    // encrypted /play/ links
	previews       *secure.Previews   // signed admin preview tokens
	relay          *vodremote.Relay   // titles the panel passes on to the team's browser (vodplay.go)
	passes         startPasses        // bulk starts the panel follows (startpass.go)
	ng             *netguard.Service  // VPN / proxy detection
	streamHealth   *streamhealth.Service
	engine2        StreamEngine       // the stream engine's admin views (engine2.go); nil: off
	subs           *subtitles.Service // subtitles added to titles (subtitles.go)
	subsNeedUpdate func(itemID, episodeID int64) string
	titleSync      *titlesync.Service // provider names (see titlesync.go)
	restream       *restream.Service  // restream suspects (see restream.go)
	ledger         *ledger.Service    // daily credit ledger check (see ledger.go)
	plans          *plans.Service     // unlimited reseller plans (see plans.go)
	hooks          *webhooks.Service
	inviteCustomer CustomerInviter    // mails customers created in the panel
	newsWake       chan struct{}      // starts the newsletter round at once (newsletter.go)
	vodWake        chan struct{}      // VOD streams came in: RunVODLibrary moves them now (vodlibrary.go)
	autoTitles     autoTitles         // the bouquets' counts with automatic categories (titleplace.go)
	autoAddMu      sync.Mutex         // one run of the automatic additions at a time (providerauto.go)
	providerLocks  sync.Map           // provider id → *sync.Mutex: its additions and a manual import never overlap
	vodMoveMu      sync.Mutex         // one move of VOD streams into the library at a time
	pick           pickCache          // Pick from a provider: the playlists' films and series (providerpick.go)
	tpl            *mailtpl.Service   // the customer e-mails as templates (mailtemplates.go)
	openAs         CustomerAreaOpener // "view as customer"
	geo            *geoip.Service     // client IP -> country
	networks       networkCache       // Security › Networks (refusals.go)
	an             *analytics.Service // the shop's visitors
	doms           *domains.Service   // domains of the installation
	dns            *dns.Service       // their records at Cloudflare
	origin         *origin.Service    // Cloudflare mode, host firewall, leak check
	tickets        *tickets.Service   // support tickets
	status         statusRun          // the status page's checks (statuspage.go)
	altcha         *altcha.Service    // ALTCHA on the public forms
	emailGuard     *emailblock.Guard  // throwaway e-mail protection of the shop's free trial

	// content: the player API's content of a line, for the modules (modules.go)
	content modules.LineContent

	openEvents openEvents    // how many problems are open now (events.go)
	logRing    *logring.Ring // the panel's own last log lines (serverlogs.go)
	bundle     madeBundle    // the support bundle last made (supportbundle.go)
}

// SetGeo enables countries in the connection list.
func (h *Handler) SetGeo(g *geoip.Service) { h.geo = g }

// SetAnalytics: the shop's visitor statistics (Shop → Statistics).
func (h *Handler) SetAnalytics(a *analytics.Service) { h.an = a }

// SetNotifier enables the notification channel API.
func (h *Handler) SetNotifier(n *notify.Service) {
	h.notify = n
}

func New(cfg *config.Config, b *i18n.Bundle, log *i18n.Logger, a *auth.Service, st *store.Store, c *cache.Cache, sys *sysmon.Monitor, g *adminauth.Service, prov *provider.Service, set *settings.Service, lib *logos.Library, guide *epg.Service, library *vod.Service, box *secure.Box, req *requests.Service, play *playout.Service, ret *retention.Service) *Handler {
	links, _ := secure.NewPlayBox(cfg.SecretKey) // decodes encrypted stream links
	pk, _ := secure.PreviewKey(cfg.SecretKey)
	previews, _ := secure.NewPreviews(pk)
	h := &Handler{cfg: cfg, b: b, log: log, auth: a, st: st, c: c, sys: sys, guard: g, prov: prov, set: set, logos: lib, epg: guide, vod: library, secretBox: box, req: req, play: play, retention: ret, links: links, previews: previews,
		relay:    vodremote.New(secure.VODLinkKey(cfg.SecretKey)),
		newsWake: make(chan struct{}, 1), vodWake: make(chan struct{}, 1), status: statusRun{kick: make(chan struct{}, 1)}}
	if g != nil {
		g.SetResellerReadOnly(h.ResellerReadOnly) // a maintenance window may leave the reseller panel read only
	}
	if prov != nil {
		h.relay.Proxies = prov.Pool() // a title of a provider with source proxies (sourceproxies.go)
	}
	return h
}

func (h *Handler) Register(mux *http.ServeMux) {
	h.registerLines(mux)
	h.registerAddons(mux)
	h.registerLineRules(mux)
	h.registerAccessText(mux)
	h.registerLineConvert(mux)
	h.registerCustomers(mux)
	h.registerFingerprint(mux)
	h.registerStreamControl(mux)
	h.registerNetGuard(mux)
	h.registerStreamHealth(mux)
	h.registerTitleSync(mux)
	h.registerRestream(mux)
	h.registerLedger(mux)
	h.registerPlans(mux)
	h.registerRestreamPackages(mux)
	h.registerShop(mux)
	h.registerStatusClips(mux)
	h.registerCards(mux)
	h.registerMaintenance(mux)
	h.registerMainMove(mux)
	h.registerEmailGuard(mux)
	h.registerReports(mux)
	h.registerWebhooks(mux)
	h.registerPreview(mux)
	h.registerPlayout(mux)
	h.registerTranscodeProfiles(mux)
	h.registerGeo(mux)
	h.registerAudit(mux)
	h.registerNotify(mux)
	h.registerOpsIncidents(mux)
	h.registerStatusPage(mux)
	h.registerStatusNotes(mux) // for the customers of one network (statusnotes.go)
	h.registerMailSettings(mux)
	h.registerNewsletters(mux)
	h.registerMailTemplates(mux)
	h.registerIntegrations(mux)
	if h.subs != nil {
		h.registerSubtitles(mux)
	}
	h.registerUpdates(mux)
	h.registerHQLink(mux)  // Settings › IPTV OS account (hqlink.go)
	h.registerStore(mux)   // Settings › IPTV OS store (store.go)
	h.registerModules(mux) // the paid modules of the package with modules (modules.go)
	h.registerWHMCS(mux)
	h.registerOrdering(mux)
	h.registerTools(mux)
	h.registerTickets(mux)
	mux.HandleFunc("GET /api/admin/statistics", h.protect(h.statistics))
	mux.HandleFunc("GET /api/admin/statistics/ranking", h.protect(h.statisticsRanking))
	mux.HandleFunc("GET /api/admin/streams", h.protect(h.listStreams))
	mux.HandleFunc("POST /api/admin/streams", h.protect(h.createStream))
	mux.HandleFunc("PATCH /api/admin/streams/{id}", h.protect(h.updateStream))
	mux.HandleFunc("DELETE /api/admin/streams/{id}", h.protect(h.deleteStream))
	mux.HandleFunc("POST /api/admin/streams/bulk", h.protect(h.bulkStreams))
	mux.HandleFunc("POST /api/admin/streams/bulk/preview", h.protect(h.previewBulkStreams))
	mux.HandleFunc("POST /api/admin/streams/bulk/jobs", h.protect(h.bulkJob("streams", h.bulkStreams)))
	mux.HandleFunc("GET /api/admin/streams/bulk/jobs", h.protect(h.bulkJobsOf("streams")))
	mux.HandleFunc("GET /api/admin/streams/bulk/jobs/{id}", h.protect(h.bulkJobStatus("streams")))
	mux.HandleFunc("POST /api/admin/streams/replace-url", h.protect(h.replaceSourceURLs))
	mux.HandleFunc("GET /api/admin/streams/run-states", h.protect(h.runStates))
	mux.HandleFunc("GET /api/admin/streams/{id}/bouquets", h.protect(h.streamBouquets))
	mux.HandleFunc("PUT /api/admin/streams/{id}/bouquets", h.protect(h.setStreamBouquets))
	mux.HandleFunc("GET /api/admin/streams/{id}/sources", h.protect(h.streamSources))
	mux.HandleFunc("PUT /api/admin/streams/{id}/sources", h.protect(h.setStreamSources))
	mux.HandleFunc("GET /api/admin/streams/{id}/checks", h.protect(h.streamChecks))
	mux.HandleFunc("GET /api/admin/stats", h.protect(h.stats))
	mux.HandleFunc("GET /api/admin/setup", h.protect(h.setupState)) // the dashboard's setup checklist (setup.go)
	mux.HandleFunc("GET /api/admin/system", h.protect(h.system))
	mux.HandleFunc("GET /api/admin/connections", h.guard.ProtectAny(h.listConnections))
	mux.HandleFunc("POST /api/admin/connections/{id}/kick", h.guard.ProtectAny(h.kickConnection))
	mux.HandleFunc("GET /api/admin/connections/quality", h.guard.Protect("viewer", h.connectionQuality))
	h.registerCatalog(mux)
	h.registerCatalogTemplates(mux)
	h.registerProviders(mux)
	h.registerSettings(mux)
	h.registerSettingsStatus(mux)
	h.registerSecurity(mux)
	h.registerRefusals(mux)
	h.registerEvents(mux)
	h.registerServerLogs(mux)
	h.registerSupportBundle(mux)
	h.registerDomains(mux)
	h.registerOrigin(mux)
	h.registerTrials(mux)
	h.registerAltcha(mux)
	h.registerLegacyUsage(mux)
	h.registerMedia(mux)
	h.registerVOD(mux)
	mux.HandleFunc("GET /api/admin/health", h.protect(h.health))
	h.registerTitles(mux)
	h.registerProviderPick(mux)
	h.registerXUI(mux)
	h.registerVODOS(mux)
	h.registerRequests(mux)
}

// protect: readable by every role, writable by admins and owners.
func (h *Handler) protect(next http.HandlerFunc) http.HandlerFunc {
	return h.guard.Protect("viewer", next)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
	case errors.Is(err, store.ErrUsernameTaken):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.username_taken")
	case errors.Is(err, store.ErrExternalRefTaken):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.external_ref_taken")
	case errors.Is(err, store.ErrConflict):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.conflict")
	case errors.Is(err, store.ErrInvalidRef):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.invalid_reference")
	case runModeCode(err) != "":
		httpx.Error(w, r, h.b, http.StatusConflict, runModeCode(err))
	case errors.Is(err, store.ErrInvalid):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "invalid value")
	default:
		h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		httpx.Error(w, r, h.b, http.StatusInternalServerError, "error.internal")
	}
}

func (h *Handler) badRequest(w http.ResponseWriter, r *http.Request, detail string) {
	httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", detail)
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// ---- streams -------------------------------------------------------------

var slugRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (h *Handler) listStreams(w http.ResponseWriter, r *http.Request) {
	streams, err := h.st.ListStreams(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if streams == nil {
		streams = []store.Stream{}
	}
	all := make([]*store.Stream, len(streams))
	for i := range streams {
		s := &streams[i]
		all[i] = s
		_, s.Episode, _ = streamEpisode(s) // the VOD list's Movies / Series filter
	}
	h.withRunState(all...)
	if !canSeeSources(r) { // provider logins live in the URLs
		for i := range streams {
			streams[i].SourceURL, streams[i].SourceReferer, streams[i].SourceHeaders = "", "", nil
		}
	}
	httpx.JSON(w, http.StatusOK, streams)
}

func (h *Handler) createStream(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         string `json:"name"`
		Slug         string `json:"stream_slug"`
		SourceURL    string `json:"source_url"`
		StreamType   string `json:"stream_type"`
		Category     string `json:"category"`
		CategoryID   *int   `json:"category_id"`  // 0 = no category; takes precedence over "category"
		CategoryIDs  []int  `json:"category_ids"` // several categories, first = primary
		LogoURL      string `json:"logo_url"`
		EPGChannelID string `json:"epg_channel_id"`
		SortOrder    int    `json:"sort_order"`
		ProviderID   int64  `json:"provider_id"` // 0 = none
		Notes        string `json:"notes"`
		Radio        bool   `json:"radio"` // a radio station (live channels)
		// RestartSchedule: automatic restarts of the ingest (nil / off = none).
		RestartSchedule *store.RestartSchedule `json:"restart_schedule"`
		// What the editor sets with the rest: catch-up, VOD delivery and
		// title sync (the stream servers are the Servers card's).
		ArchiveDays *int                  `json:"archive_days"`
		Delivery    *store.StreamDelivery `json:"delivery"`
		NameSync    *bool                 `json:"name_sync"`
		RunMode     *string               `json:"run_mode"` // a live channel's mode ("on_demand" when missing; runmode.go)
		// ServerIDs: a live channel's stream servers, in order (#188: at
		// least one while the panel has any)
		ServerIDs []int `json:"server_ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.StreamType == "" || in.StreamType == "live" {
		if ok, err := h.liveServersOK(r.Context(), in.ServerIDs); err != nil {
			h.fail(w, r, err)
			return
		} else if !ok {
			h.noServer(w, r)
			return
		}
	}
	if in.RestartSchedule != nil {
		if err := in.RestartSchedule.Validate(); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
	}
	name, ok := cleanName(in.Name)
	if !ok {
		h.badRequest(w, r, "name is required (up to 100 characters, no control characters)")
		return
	}
	in.Name = name
	if !slugRe.MatchString(in.Slug) {
		h.badRequest(w, r, "stream_slug must match "+slugRe.String())
		return
	}
	if in.StreamType == "" {
		in.StreamType = "live"
	}
	check := store.SourceURLError
	if in.StreamType == "live" {
		check = store.ChannelSourceError // or the operator's own encoder
	}
	if err := check(in.SourceURL); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.StreamType != "live" && in.StreamType != "vod" {
		h.badRequest(w, r, "stream_type must be live or vod")
		return
	}
	if msg := validDelivery(in.Delivery); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if in.ArchiveDays != nil && (*in.ArchiveDays < 0 || *in.ArchiveDays > 30) {
		h.badRequest(w, r, "archive_days must be 0-30")
		return
	}
	if in.RunMode != nil && !store.ValidRunMode(*in.RunMode) {
		h.badRequest(w, r, badRunMode)
		return
	}
	var categoryID *int
	switch {
	case len(in.CategoryIDs) > 0:
		in.Category = ""
	case in.CategoryID != nil && *in.CategoryID > 0:
		categoryID, in.Category = in.CategoryID, ""
	case in.CategoryID != nil:
		in.Category = "" // explicitly uncategorized
	case in.Category == "":
		in.Category = "General"
	}
	var providerID *int64
	if in.ProviderID > 0 {
		providerID = &in.ProviderID
	}
	s, err := h.st.CreateStream(r.Context(), store.NewStream{
		Name: in.Name, Slug: in.Slug, SourceURL: in.SourceURL, StreamType: in.StreamType,
		Category: in.Category, CategoryID: categoryID, CategoryIDs: in.CategoryIDs, LogoURL: in.LogoURL, EPGChannelID: in.EPGChannelID, EPGByHand: in.EPGChannelID != "", SortOrder: in.SortOrder,
		ProviderID: providerID, Notes: strings.TrimSpace(in.Notes), RestartSchedule: in.RestartSchedule, Radio: in.Radio,
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// catch-up, delivery: the same rules as an edit; a refusal removes the new channel again
	newID := s.ID
	if s, err = h.st.UpdateStream(r.Context(), newID, store.StreamPatch{ArchiveDays: in.ArchiveDays,
		Delivery: in.Delivery, NameSync: in.NameSync, RunMode: in.RunMode, RunModeBy: adminID(r)}); err != nil {
		_ = h.st.DeleteStream(context.WithoutCancel(r.Context()), newID)
		h.fail(w, r, err)
		return
	}
	if in.StreamType == "live" && len(in.ServerIDs) > 0 {
		if _, err := h.st.SetChannelStreamServers(r.Context(), newID, in.ServerIDs); err != nil {
			_ = h.st.DeleteStream(context.WithoutCancel(r.Context()), newID)
			h.fail(w, r, err)
			return
		}
	}
	if s.RunMode == store.RunLive { // on its servers now, not on their next tick
		h.runModeSet(r.Context(), s.RunMode, []int64{s.ID})
	}
	h.saidWithRunState(w, s)
	httpx.JSON(w, http.StatusCreated, s)
}

func (h *Handler) deleteStream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteStream(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
