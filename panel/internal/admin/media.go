package admin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/logos"
	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

//	GET  /logos/<path>                         public: library logo (downloaded on first use)
//	GET  /api/admin/logos?q=&country=&page=    browse the library
//	POST /api/admin/logos                      upload a logo of one's own → {url}
//	GET  /api/admin/logos/suggest?name=        best logos for a channel name
//	GET  /api/admin/logos/status               index size, cache, download job
//	POST /api/admin/logos/sync                 reload the index from GitHub
//	POST /api/admin/logos/download             download every logo (background)
//	POST /api/admin/logos/auto-assign          {mode: missing|all, apply} logos for channels by name
//
//	GET/POST /api/admin/epg/sources, PATCH/DELETE /api/admin/epg/sources/{id}
//	POST /api/admin/epg/sources/{id}/refresh   import now
//	GET  /api/admin/epg/channels?q=            search guide channels (channel picker)
//	GET  /api/admin/epg/programmes?channel_id= listings of one guide channel (now + next)
//	POST /api/admin/epg/auto-map               {apply} map channels to guide ids by name

func (h *Handler) registerMedia(mux *http.ServeMux) {
	// Library paths are 3–6 levels deep (countries/germany/hd/zdf-hd-de.png). A
	// catch-all would collide with the XC short form /{username}/{password}/{id}.
	for _, p := range []string{"{a}/{b}/{f}", "{a}/{b}/{c}/{f}", "{a}/{b}/{c}/{d}/{f}", "{a}/{b}/{c}/{d}/{e}/{f}"} {
		mux.Handle("GET /logos/"+p, h.logos)
	}
	mux.HandleFunc("GET /api/admin/logos", h.protect(h.searchLogos))
	mux.HandleFunc("POST /api/admin/logos", h.protect(h.uploadLogo))
	mux.HandleFunc("GET /api/admin/logos/suggest", h.protect(h.suggestLogos))
	mux.HandleFunc("GET /api/admin/logos/status", h.protect(h.logoStatus))
	mux.HandleFunc("POST /api/admin/logos/sync", h.protect(h.syncLogos))
	mux.HandleFunc("POST /api/admin/logos/download", h.protect(h.downloadLogos))
	mux.HandleFunc("POST /api/admin/logos/auto-assign", h.protect(h.autoAssignLogos))

	mux.HandleFunc("GET /api/admin/epg/sources", h.protect(h.listEPGSources))
	mux.HandleFunc("POST /api/admin/epg/sources", h.protect(h.createEPGSource))
	mux.HandleFunc("POST /api/admin/epg/upload", h.protect(h.uploadEPG)) // an XMLTV file for a source
	mux.HandleFunc("PATCH /api/admin/epg/sources/{id}", h.protect(h.updateEPGSource))
	mux.HandleFunc("DELETE /api/admin/epg/sources/{id}", h.protect(h.deleteEPGSource))
	mux.HandleFunc("POST /api/admin/epg/sources/{id}/refresh", h.protect(h.refreshEPGSource))
	mux.HandleFunc("GET /api/admin/epg/channels", h.protect(h.searchEPGChannels))
	mux.HandleFunc("GET /api/admin/epg/programmes", h.protect(h.epgProgrammes))
	mux.HandleFunc("POST /api/admin/epg/auto-map", h.protect(h.epgAutoMap))
	mux.HandleFunc("GET /api/admin/epg/suggestions", h.protect(h.epgSuggestions)) // what the matcher is not sure of (epgreview.go)
	mux.HandleFunc("POST /api/admin/epg/suggestions/refresh", h.protect(h.epgSuggest))
	mux.HandleFunc("POST /api/admin/epg/suggestions/decide", h.protect(h.epgDecide))
	mux.HandleFunc("GET /api/admin/epg/decisions", h.protect(h.epgDecisions))
	mux.HandleFunc("POST /api/admin/epg/decisions/forget", h.protect(h.epgForget))
	mux.HandleFunc("GET /api/admin/epg/iptvos", h.protect(h.epgIPTVOS)) // IPTV OS EPG (epgiptvos.go)
}

// ---- logos -------------------------------------------------------------------------

// uploadLogo: POST /api/admin/logos (PNG / JPEG body) → {"url"}, a channel
// logo of one's own. It is used once a channel is saved with it.
func (h *Handler) uploadLogo(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, logos.MaxUpload))
	if err != nil {
		h.badRequest(w, r, logos.ErrImage.Error())
		return
	}
	u, err := h.logos.SaveOwn(data)
	if errors.Is(err, logos.ErrImage) {
		h.badRequest(w, r, err.Error())
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]string{"url": u})
}

func (h *Handler) searchLogos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	const per = 60
	list, total, err := h.st.SearchLogos(r.Context(), strings.TrimSpace(q.Get("q")), q.Get("country"), per, (page-1)*per)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	countries, _ := h.st.LogoCountries(r.Context())
	type cv struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	cl := make([]cv, 0, len(countries))
	for c, n := range countries {
		cl = append(cl, cv{c, n})
	}
	sort.Slice(cl, func(i, j int) bool { return cl[i].Name < cl[j].Name })
	httpx.JSON(w, http.StatusOK, map[string]any{"logos": list, "total": total, "page": page, "per_page": per, "countries": cl})
}

func (h *Handler) suggestLogos(w http.ResponseWriter, r *http.Request) {
	prefix, key := names.Split(r.URL.Query().Get("name"))
	list, err := h.st.SuggestLogos(r.Context(), prefix, key, 12)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) logoStatus(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, h.logos.Status(r.Context()))
}

func (h *Handler) syncLogos(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	n, err := h.logos.SyncIndex(ctx)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.logo_sync", "detail", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"indexed": n})
}

func (h *Handler) downloadLogos(w http.ResponseWriter, r *http.Request) {
	h.logos.DownloadAll()
	httpx.JSON(w, http.StatusAccepted, h.logos.Status(r.Context()))
}

func (h *Handler) autoAssignLogos(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode  string `json:"mode"` // missing (default) | all
		Apply bool   `json:"apply"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	m, err := h.logos.Matcher(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	streams, err := h.st.StreamMetas(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type sample struct {
		Stream string `json:"stream"`
		Logo   string `json:"logo"`
	}
	res := struct {
		Checked  int      `json:"checked"`
		Matched  int      `json:"matched"`
		Skipped  int      `json:"skipped"`  // already has a (library) logo
		Rehosted int      `json:"rehosted"` // GitHub links switched to the panel copy
		Samples  []sample `json:"samples"`
		Applied  bool     `json:"applied"`
	}{Samples: []sample{}, Applied: in.Apply}
	changes := map[int64]string{}
	for _, s := range streams {
		res.Checked++
		// Logos linked straight to the GitHub library are served from the panel instead.
		if p, ok := strings.CutPrefix(s.Logo, logos.RawBase); ok {
			if exists, _ := h.st.LogoExists(r.Context(), p); exists {
				changes[s.ID] = logos.URL(p)
				res.Matched++
				res.Rehosted++
				continue
			}
		}
		if strings.HasPrefix(s.Logo, logos.URLPrefix) || (in.Mode != "all" && s.Logo != "") {
			res.Skipped++
			continue
		}
		lg, ok := m.Best(s.Name, s.Category)
		if !ok {
			continue
		}
		u := logos.URL(lg.Path)
		changes[s.ID] = u
		res.Matched++
		if len(res.Samples) < 40 {
			res.Samples = append(res.Samples, sample{s.Name, u})
		}
	}
	if in.Apply {
		if err := h.st.SetStreamLogos(r.Context(), changes); err != nil {
			h.fail(w, r, err)
			return
		}
		h.log.Info("log.logos_assigned", "count", strconv.Itoa(len(changes)), "by", h.guard.PrincipalName(r))
	}
	httpx.JSON(w, http.StatusOK, res)
}

// ---- EPG ------------------------------------------------------------------------------

func (h *Handler) listEPGSources(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListEPGSources(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for i := range list {
		if !canSeeSources(r) { // the address often carries the provider login
			list[i].URL = secure.MaskURLs(list[i].URL)
		}
		if list[i].LastError != "" { // shown in the status column: in the admin's language
			list[i].LastError = h.epgReason(r, list[i].LastError)
		}
	}
	known, _ := h.st.KnownEPGIDs(r.Context())
	metas, _ := h.st.StreamMetas(r.Context())
	mapped, withID := 0, 0
	for _, m := range metas {
		if m.EPGID != "" {
			withID++
			if known[m.EPGID] {
				mapped++
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"sources": list,
		"stats":   map[string]int{"live_channels": len(metas), "with_epg_id": withID, "with_guide": mapped},
	})
}

type epgSourceInput struct {
	Name         *string `json:"name"`
	URL          *string `json:"url"`
	Enabled      *bool   `json:"enabled"`
	Priority     *int    `json:"priority"`
	RefreshHours *int    `json:"refresh_hours"`
	TimeOffset   *int    `json:"time_offset"` // minutes
}

// uploadEPG takes an XMLTV file (the request's body, plain or gzip; ?name= is
// its file name) and answers the address a source is made with or changed to.
func (h *Handler) uploadEPG(w http.ResponseWriter, r *http.Request) {
	u, err := h.epg.Upload(r.Context(), r.URL.Query().Get("name"), http.MaxBytesReader(w, r.Body, epg.MaxUpload+1))
	switch {
	case errors.Is(err, epg.ErrTooLarge):
		httpx.Error(w, r, h.b, http.StatusRequestEntityTooLarge, "error.epg_too_large")
	case errors.Is(err, epg.ErrNotGuide):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.epg_not_xmltv")
	case err != nil:
		h.fail(w, r, err)
	default:
		httpx.JSON(w, http.StatusOK, map[string]string{"url": u})
	}
}

func (in epgSourceInput) toStore(create bool) (store.EPGSourceInput, string) {
	out := store.EPGSourceInput{Enabled: in.Enabled, Priority: in.Priority, RefreshHours: in.RefreshHours, TimeOffset: in.TimeOffset}
	if in.TimeOffset != nil && (*in.TimeOffset < -1440 || *in.TimeOffset > 1440) {
		return out, "time_offset must be between -1440 and 1440 minutes"
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 100 {
			return out, "name is required (max 100 characters)"
		}
		out.Name = &n
	} else if create {
		return out, "name is required"
	}
	if in.URL != nil {
		u := strings.TrimSpace(*in.URL)
		p, err := url.Parse(u)
		if _, ok := epg.IPTVOSCountry(u); !ok && !epg.IsUpload(u) && (err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "") { // or IPTV OS EPG: iptvos-epg:<country or pack>
			return out, "url must be an http(s) XMLTV URL"
		}
		out.URL = &u
	} else if create {
		return out, "url is required"
	}
	if in.RefreshHours != nil && (*in.RefreshHours < 1 || *in.RefreshHours > 168) {
		return out, "refresh_hours must be between 1 and 168"
	}
	return out, ""
}

func (h *Handler) createEPGSource(w http.ResponseWriter, r *http.Request) {
	var in epgSourceInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.URL != nil && in.Priority == nil {
		if _, ok := epg.IPTVOSCountry(strings.TrimSpace(*in.URL)); ok {
			prio := epg.IPTVOSPriority
			in.Priority = &prio
		}
	}
	si, msg := in.toStore(true)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if si.URL != nil && epg.IsUpload(*si.URL) && !h.epg.HasUpload(*si.URL) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.epg_upload_gone")
		return
	}
	src, err := h.st.CreateEPGSource(r.Context(), si)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// First import in the background; the list shows the progress.
	go func(s store.EPGSource) { _, _, _ = h.epg.Import(context.Background(), &s) }(*src)
	httpx.JSON(w, http.StatusCreated, src)
}

func epgID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	return id, err == nil && id > 0
}

func (h *Handler) updateEPGSource(w http.ResponseWriter, r *http.Request) {
	id, ok := epgID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in epgSourceInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	si, msg := in.toStore(false)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	old, err := h.st.EPGSourceByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	changed := si.URL != nil && *si.URL != old.URL
	if changed && epg.IsUpload(*si.URL) && !h.epg.HasUpload(*si.URL) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.epg_upload_gone")
		return
	}
	src, err := h.st.UpdateEPGSource(r.Context(), id, si)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if changed {
		h.epg.DropUpload(r.Context(), old.URL)
	}
	if changed && epg.IsUpload(src.URL) && src.Enabled { // a new file is read at once
		go h.epg.ImportUpload(context.Background(), *src)
	}
	httpx.JSON(w, http.StatusOK, src)
}

func (h *Handler) deleteEPGSource(w http.ResponseWriter, r *http.Request) {
	id, ok := epgID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	old, err := h.st.EPGSourceByID(r.Context(), id)
	if err == nil {
		err = h.st.DeleteEPGSource(r.Context(), id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.epg.DropUpload(r.Context(), old.URL)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) refreshEPGSource(w http.ResponseWriter, r *http.Request) {
	id, ok := epgID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	src, err := h.st.EPGSourceByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
	defer cancel()
	chans, progs, err := h.epg.Import(ctx, src)
	if errors.Is(err, epg.ErrBusy) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.epg_busy")
		return
	}
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.epg_import", "detail", h.epgReason(r, err.Error()))
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"channels": chans, "programmes": progs})
}

// epgReason is a failed import's message in the admin's language (the raw
// text is in the log).
func (h *Handler) epgReason(r *http.Request, msg string) string {
	key, args := epg.Reason(msg)
	return h.b.T(i18n.LangFrom(r.Context()), key, args...)
}

func (h *Handler) searchEPGChannels(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.SearchEPGChannels(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), 30)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) epgProgrammes(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("channel_id"))
	if id == "" {
		httpx.JSON(w, http.StatusOK, []store.EPGProgramme{})
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	from, to := previewWindow(time.Now(), offset)
	list, err := h.play.Programmes(r.Context(), []string{id}, from, to, 12)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if list == nil {
		list = []store.EPGProgramme{}
	}
	httpx.JSON(w, http.StatusOK, list)
}

// previewWindow is the guide window of the channel editor's preview: the next
// 48 hours as the channel shows them, a time offset of minutes (±24 h) moving it
// back on the source's clock, so the programme on air with the offset is in it.
func previewWindow(now time.Time, offset int) (from, to time.Time) {
	if offset < -1440 || offset > 1440 {
		offset = 0
	}
	from = now.Add(-time.Duration(offset) * time.Minute)
	return from, from.Add(48 * time.Hour)
}

func (h *Handler) epgAutoMap(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Apply bool `json:"apply"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	res, err := h.epg.AutoMap(r.Context(), in.Apply)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}
