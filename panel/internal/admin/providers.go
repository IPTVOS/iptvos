package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/probe"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

//	GET    /api/admin/providers                  list with connections in use, account, last diff, missing sources
//	POST   /api/admin/providers                  create {name, url, max_connections, enforce_limit, user_agent, proxy, enabled, notes}
//	PATCH  /api/admin/providers/{id}             update (url / proxy only when sent; proxy "" removes it); proxy_id or proxy_group_id choose a proxy entry or a group (0: none)
//	DELETE /api/admin/providers/{id}             delete (channels keep their source, lose the link)
//	GET    /api/admin/providers/{id}/entries     browse the playlist: ?q=&group=&filter=all|unused|used|match&page=&per_page=
//	GET    /api/admin/providers/entries          search the cached playlists of all enabled providers: ?q=&type=live|vod|all&provider=&filter=all|unused|working&page=&per_page=
//	POST   /api/admin/providers/{id}/refresh     download the playlist again, read the account
//	POST   /api/admin/providers/{id}/check       {url} check one entry (one connection, never above the limit)
//	POST   /api/admin/providers/{id}/apply       {url, stream_id | create, take_logo, restart} replace a channel's source or add a channel
//	POST   /api/admin/providers/{id}/add         {urls, server_ids, name_sync, category_id | category_name, bouquet_ids} add several entries as channels
//	POST   /api/admin/streams/{id}/check         check a channel's main source, or {url}: one of its stored sources
//	GET    /api/admin/providers/accounts         provider account state (status, expiry, connections) per provider id
//	GET    /api/admin/providers/{id}/account     one provider (?refresh=1 reads it now)

func (h *Handler) registerProviders(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/providers", h.protect(h.listProviders))
	mux.HandleFunc("POST /api/admin/providers", h.protect(h.createProvider))
	mux.HandleFunc("PATCH /api/admin/providers/{id}", h.protect(h.updateProvider))
	mux.HandleFunc("DELETE /api/admin/providers/{id}", h.protect(h.deleteProvider))
	// Entries contain the provider's credentials in their URLs: admins only.
	mux.HandleFunc("GET /api/admin/providers/{id}/entries", h.guard.Protect("admin", h.providerEntries))
	mux.HandleFunc("GET /api/admin/providers/entries", h.guard.Protect("admin", h.catalogEntries))
	h.registerProviderAuto(mux)
	mux.HandleFunc("POST /api/admin/providers/{id}/refresh", h.protect(h.refreshProvider))
	mux.HandleFunc("POST /api/admin/providers/{id}/check", h.protect(h.checkProviderEntry))
	mux.HandleFunc("POST /api/admin/providers/{id}/apply", h.protect(h.applyProviderEntry))
	mux.HandleFunc("POST /api/admin/providers/{id}/add", h.protect(h.addProviderEntries))
	mux.HandleFunc("POST /api/admin/streams/{id}/check", h.protect(h.checkStream))
	mux.HandleFunc("GET /api/admin/providers/accounts", h.protect(h.providerAccounts))
	mux.HandleFunc("GET /api/admin/providers/{id}/account", h.protect(h.providerAccount))
	h.registerProviderLogins(mux) // the account pool (provider_logins.go)
	h.registerSourceProxies(mux)  // what their sources go out through (sourceproxies.go)
}

// providerAccounts: the provider lines' own account state (Xtream Codes
// user_info: status, expiry, connections) for every provider, from the cache
// the background check fills (refreshed when older than a few minutes).
func (h *Handler) providerAccounts(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListProviders(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string]*provider.Account{}
	for i := range list {
		out[strconv.FormatInt(list[i].ID, 10)] = h.prov.Account(r.Context(), &list[i], false)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// providerAccount reads one provider's account now (?refresh=1) or from the cache.
func (h *Handler) providerAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	p, err := h.st.ProviderByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, h.prov.Account(r.Context(), p, r.URL.Query().Get("refresh") == "1"))
}

type providerView struct {
	store.Provider
	InUse          []string              `json:"in_use"`          // channels currently pulling from it
	MissingSources []store.MissingSource `json:"missing_sources"` // channels whose entry left the playlist
	NewUnimported  int                   `json:"new_unimported"`  // entries new at the last reload and not imported yet
}

// newView builds the list row of a provider.
func newView(p store.Provider) providerView {
	return providerView{Provider: p, InUse: []string{}, MissingSources: []store.MissingSource{}}
}

// newUnimported counts the entries the last reload found new whose URL no
// channel or library title uses yet (from the up to 50 names the diff keeps; beyond that the
// count stays as recorded).
func newUnimported(p *store.Provider, usedKeys map[string]bool) int {
	if len(p.LastDiff) == 0 {
		return 0
	}
	var d struct {
		AddedCount int `json:"added_count"`
		Added      []struct {
			Key string `json:"key"`
		} `json:"added"`
	}
	if json.Unmarshal(p.LastDiff, &d) != nil || d.AddedCount == 0 {
		return 0
	}
	n := d.AddedCount
	for _, e := range d.Added {
		if usedKeys[e.Key] {
			n--
		}
	}
	return max(n, 0)
}

// slugNames maps stream slugs to display names.
func (h *Handler) slugNames(r *http.Request) map[string]string {
	refs, _ := h.st.StreamRefs(r.Context())
	m := make(map[string]string, len(refs))
	for _, s := range refs {
		m[s.Slug] = s.Name
	}
	return m
}

func (h *Handler) channelNames(r *http.Request, slugs []string) []string {
	out := []string{}
	if len(slugs) == 0 {
		return out
	}
	m := h.slugNames(r)
	for _, s := range slugs {
		if n, ok := m[s]; ok {
			out = append(out, n)
		} else {
			out = append(out, s)
		}
	}
	return out
}

func (h *Handler) listProviders(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListProviders(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	running, _ := h.prov.Running(r.Context())
	missing, _ := h.st.MissingSources(r.Context(), 0)
	var names map[string]string
	var usedKeys map[string]bool
	refs, _ := h.st.StreamRefs(r.Context())
	var since time.Time // the oldest list a provider's last reload was compared with
	for i := range list {
		var d struct {
			Previous time.Time `json:"previous"`
		}
		if json.Unmarshal(list[i].LastDiff, &d) == nil && !d.Previous.IsZero() && (since.IsZero() || d.Previous.Before(since)) {
			since = d.Previous
		}
	}
	out := make([]providerView, len(list))
	for i, p := range list {
		out[i] = newView(p)
		if m := missing[p.ID]; m != nil {
			out[i].MissingSources = m
		}
		if len(p.LastDiff) > 0 {
			if usedKeys == nil {
				usedKeys = make(map[string]bool, len(refs))
				for _, s := range refs {
					usedKeys[provider.EntryKey(s.SourceURL)] = true
				}
				titles, _ := h.st.TitleURLsSince(r.Context(), since) // films and episodes are library titles
				for u := range titles {
					usedKeys[provider.EntryKey(u)] = true
				}
			}
			out[i].NewUnimported = newUnimported(&list[i], usedKeys)
		}
		for _, slug := range running[p.ID] {
			if names == nil {
				names = h.slugNames(r)
			}
			n := names[slug]
			if n == "" {
				n = slug
			}
			out[i].InUse = append(out[i].InUse, n)
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

type providerInput struct {
	Name           *string `json:"name"`
	URL            *string `json:"url"`
	MaxConnections *int    `json:"max_connections"`
	EnforceLimit   *bool   `json:"enforce_limit"`
	UserAgent      *string `json:"user_agent"`
	Proxy          *string `json:"proxy"`
	ProxyID        *int64  `json:"proxy_id"`       // a proxy entry or a group of them (sourceproxies.go);
	ProxyGroupID   *int64  `json:"proxy_group_id"` // 0: none
	Enabled        *bool   `json:"enabled"`
	Notes          *string `json:"notes"`
	AutoAdd        *bool   `json:"auto_add"`       // changing a provider only (providerauto.go)
	AutoAddLimit   *int    `json:"auto_add_limit"` // 1-10000
	AutoAddMode    *string `json:"auto_add_mode"`  // the new live channels' mode (store/runmode.go)
}

// toStore validates the input and seals URL / proxy.
func (h *Handler) providerToStore(in providerInput, create bool) (store.ProviderInput, string) {
	out := store.ProviderInput{MaxConnections: in.MaxConnections, EnforceLimit: in.EnforceLimit, Enabled: in.Enabled, AutoAdd: in.AutoAdd, AutoAddLimit: in.AutoAddLimit, AutoAddMode: in.AutoAddMode}
	if in.AutoAddMode != nil && !store.ValidRunMode(*in.AutoAddMode) {
		return out, "auto_add_mode must be live, on_demand or stopped"
	}
	if in.AutoAddLimit != nil && (*in.AutoAddLimit < 1 || *in.AutoAddLimit > 10000) {
		return out, "auto_add_limit must be between 1 and 10000"
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || utf8.RuneCountInString(n) > 100 {
			return out, "name is required (max 100 characters)"
		}
		out.Name = &n
	} else if create {
		return out, "name is required"
	}
	if in.URL != nil {
		u := strings.TrimSpace(*in.URL)
		if !provider.ValidPlaylistURL(u) {
			return out, "url must be an http(s) M3U playlist URL"
		}
		sealed, host := h.prov.Seal(u), provider.Host(u)
		out.URLEnc, out.Host = &sealed, &host
	} else if create {
		return out, "url is required"
	}
	if in.MaxConnections != nil && (*in.MaxConnections < 0 || *in.MaxConnections > 10000) {
		return out, "max_connections must be between 0 and 10000"
	}
	if in.UserAgent != nil {
		ua := strings.TrimSpace(*in.UserAgent)
		if len(ua) > 300 || strings.ContainsAny(ua, "\r\n") {
			return out, "invalid user_agent"
		}
		out.UserAgent = &ua
	}
	if in.Proxy != nil {
		p := strings.TrimSpace(*in.Proxy)
		if _, _, _, _, _, ok := provider.ParseProxyURL(p); p != "" && (!ok || !provider.ValidProxy(p)) {
			return out, "proxy must look like http://user:pass@host:port"
		}
	}
	if in.ProxyID != nil && in.ProxyGroupID != nil && *in.ProxyID > 0 && *in.ProxyGroupID > 0 {
		return out, "a provider uses one proxy or one group, not both"
	}
	if in.Notes != nil {
		n := strings.TrimSpace(*in.Notes)
		out.Notes = &n
	}
	return out, ""
}

func (h *Handler) createProvider(w http.ResponseWriter, r *http.Request) {
	var in providerInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	si, msg := h.providerToStore(in, true)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if err := h.proxyChoice(r, 0, in, &si); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.st.CreateProvider(r.Context(), si)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.readAccountOnSave(r, p)
	h.log.Info("log.provider_saved", "provider", p.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusCreated, newView(*p))
}

// readAccountOnSave asks an Xtream Codes line for its account right after the
// URL was saved (status, expiry, connections); the limit it reports replaces
// ours. Bounded so a slow provider panel does not hold the save.
func (h *Handler) readAccountOnSave(r *http.Request, p *store.Provider) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 8*time.Second)
	defer cancel()
	h.prov.Forget(p.ID)
	a := h.prov.Account(ctx, p, true)
	p.Account = store.ProviderAccount{Supported: a.Supported, Auth: a.Auth, Status: a.Status, MaxConnections: a.Max, ActiveCons: a.Active,
		ExpDate: a.ExpDate, Unlimited: a.Supported && a.Auth && a.Error == "" && a.ExpDate == nil, IsTrial: a.IsTrial, CheckedAt: &a.CheckedAt, Error: a.Error}
}

func (h *Handler) updateProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in providerInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	si, msg := h.providerToStore(in, false)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if in.AutoAdd != nil && *in.AutoAdd {
		before, err := h.st.ProviderByID(r.Context(), id)
		if err == nil && !before.AutoAdd {
			err = h.startAutoAdd(r.Context(), id)
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if err := h.proxyChoice(r, id, in, &si); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.st.UpdateProvider(r.Context(), id, si)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.URL != nil || in.UserAgent != nil || in.Proxy != nil || in.ProxyID != nil || in.ProxyGroupID != nil {
		h.readAccountOnSave(r, p)
	}
	h.log.Info("log.provider_saved", "provider", p.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, newView(*p))
}

func (h *Handler) deleteProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteProvider(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.prov.Forget(id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) providerFromPath(w http.ResponseWriter, r *http.Request) (*store.Provider, bool) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return nil, false
	}
	p, err := h.st.ProviderByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return p, true
}

// playlistOrFail loads (or downloads) the playlist and reports download errors.
func (h *Handler) playlistOrFail(w http.ResponseWriter, r *http.Request, p *store.Provider, force bool) (*provider.Playlist, bool) {
	pl, err := h.prov.Playlist(r.Context(), p, force)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.provider_fetch", "detail", err.Error())
		return nil, false
	}
	return pl, true
}

func (h *Handler) refreshProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	// The line's account first (connection limit, expiry), as the background
	// pass does; also when the download fails, which it often does because the
	// line expired. Not cancelled with the request: a closed tab must not be
	// stored as "unreachable".
	h.prov.Account(context.WithoutCancel(r.Context()), p, true)
	pl, ok := h.playlistOrFail(w, r, p, true)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"entries": len(pl.Entries), "fetched_at": pl.FetchedAt})
}

// ---- browsing --------------------------------------------------------------

type streamLink struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type entryView struct {
	Name   string        `json:"name"`
	Group  string        `json:"group"`
	Type   string        `json:"type"`
	Logo   string        `json:"logo"`
	TvgID  string        `json:"tvg_id"`
	URL    string        `json:"url"`
	UsedBy []streamLink  `json:"used_by"` // channels with exactly this source; a library title with its player id (store.MovieIDBase)
	Match  *streamLink   `json:"match"`   // channel with the same name but another source
	Check  *probe.Result `json:"check"`   // last check result (kept 7 days)
}

// matchKey: "DE: Sky Sport 1 HD" and "DE | SKY SPORT 1 FHD" give the same key;
// the country prefix is kept so "DE: ZDF" never matches "AT: ZDF".
func matchKey(name string) string { return names.Match(name) }

func (h *Handler) providerEntries(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	pl, ok := h.playlistOrFail(w, r, p, false)
	if !ok {
		return
	}
	q := r.URL.Query()
	needle := strings.ToLower(strings.TrimSpace(q.Get("q")))
	group, filter := q.Get("group"), q.Get("filter")
	page, _ := strconv.Atoi(q.Get("page"))
	per, _ := strconv.Atoi(q.Get("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 200 {
		per = 50
	}

	refs, err := h.st.StreamRefs(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	byURL := map[string][]streamLink{}
	byKey := map[string][]store.StreamRef{}
	for _, s := range refs {
		byURL[s.SourceURL] = append(byURL[s.SourceURL], streamLink{s.ID, s.Name})
		if k := matchKey(s.Name); k != "" {
			byKey[k] = append(byKey[k], s)
		}
	}

	var vodURLs []string
	for _, e := range pl.Entries {
		if e.Type == "vod" {
			vodURLs = append(vodURLs, e.URL)
		}
	}
	if len(vodURLs) > 0 {
		titles, err := h.st.TitleOfURLs(r.Context(), vodURLs)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for u, t := range titles {
			byURL[u] = append(byURL[u], streamLink{store.MovieIDBase + t.ID, t.Title})
		}
	}

	groupCount := map[string]int{}
	var hits []entryView
	for _, e := range pl.Entries {
		groupCount[e.Group]++
		if group != "" && e.Group != group {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(e.Name), needle) && !strings.Contains(strings.ToLower(e.Group), needle) {
			continue
		}
		v := entryView{Name: e.Name, Group: e.Group, Type: e.Type, Logo: e.Logo, TvgID: e.TvgID, URL: e.URL, UsedBy: byURL[e.URL]}
		if v.UsedBy == nil {
			v.UsedBy = []streamLink{}
		}
		for _, s := range byKey[matchKey(e.Name)] {
			if s.SourceURL != e.URL {
				v.Match = &streamLink{s.ID, s.Name}
				break
			}
		}
		switch filter {
		case "unused":
			if len(v.UsedBy) > 0 {
				continue
			}
		case "used":
			if len(v.UsedBy) == 0 {
				continue
			}
		case "match":
			if v.Match == nil || len(v.UsedBy) > 0 {
				continue
			}
		}
		hits = append(hits, v)
	}

	total := len(hits)
	from := min((page-1)*per, total)
	to := min(from+per, total)
	pageItems := hits[from:to]
	urls := make([]string, len(pageItems))
	for i := range pageItems {
		urls[i] = pageItems[i].URL
	}
	results := h.prov.LastResults(r.Context(), urls)
	for i := range pageItems {
		if res, ok := results[pageItems[i].URL]; ok {
			pageItems[i].Check = &res
		}
	}

	type groupView struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	groups := make([]groupView, 0, len(groupCount))
	for g, n := range groupCount {
		groups = append(groups, groupView{g, n})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	if pageItems == nil {
		pageItems = []entryView{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"fetched_at": pl.FetchedAt, "total": total, "page": page, "per_page": per,
		"groups": groups, "entries": pageItems,
	})
}

// ---- all providers at once (the channel editor's picker) ---------------------

// catalogEntry is one playlist entry with the provider it comes from.
type catalogEntry struct {
	ProviderID   int64         `json:"provider_id"`
	ProviderName string        `json:"provider_name"`
	Name         string        `json:"name"`
	Group        string        `json:"group"`
	Type         string        `json:"type"`
	Logo         string        `json:"logo"`
	URL          string        `json:"url"`
	UserAgent    string        `json:"user_agent,omitempty"` // the request headers its playlist names for it
	Referer      string        `json:"referer,omitempty"`
	UsedBy       []streamLink  `json:"used_by"` // channels with exactly this source
	Check        *probe.Result `json:"check"`   // the provider's last check of this URL
	rank         int           // 0 same name key, 1 name prefix, 2 name substring, 3 group substring
}

// maxWorkingScan bounds how many candidates "working only" looks up in the
// result store: the best-ranked ones come first, so a search finds its match.
const maxWorkingScan = 5000

// catalogEntries searches the playlists of every enabled provider as they
// are held in memory (nothing is downloaded; providers without a cached
// playlist are listed under "missing"). Entries whose normalised name equals
// the query's come first, then name prefixes, then substrings.
func (h *Handler) catalogEntries(w http.ResponseWriter, r *http.Request) {
	if !canSeeSources(r) { // the URLs carry provider logins
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	q := r.URL.Query()
	rawQ := strings.TrimSpace(q.Get("q"))
	needle := strings.ToLower(rawQ)
	key := ""
	if rawQ != "" {
		key = matchKey(rawQ)
	}
	typ := q.Get("type")
	if typ == "" {
		typ = "live"
	}
	if typ != "live" && typ != "vod" && typ != "all" {
		h.badRequest(w, r, "type must be live, vod or all")
		return
	}
	filter := q.Get("filter")
	if filter != "" && filter != "all" && filter != "unused" && filter != "working" {
		h.badRequest(w, r, "filter must be all, unused or working")
		return
	}
	provID, _ := strconv.ParseInt(q.Get("provider"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	per, _ := strconv.Atoi(q.Get("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 200 {
		per = 50
	}

	ctx := r.Context()
	list, err := h.st.ListProviders(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	refs, err := h.st.StreamRefs(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	byURL := map[string][]streamLink{}
	for _, s := range refs {
		byURL[s.SourceURL] = append(byURL[s.SourceURL], streamLink{s.ID, s.Name})
	}

	missing := []string{}
	hasVOD := false
	var hits []catalogEntry
	for i := range list {
		p := &list[i]
		if !p.Enabled || (provID > 0 && p.ID != provID) {
			continue
		}
		pl := h.prov.Cached(p.ID)
		if pl == nil {
			missing = append(missing, p.Name)
			continue
		}
		for _, e := range pl.Entries {
			if e.Type == "vod" {
				hasVOD = true
			}
			if typ != "all" && e.Type != typ {
				continue
			}
			rank := 0
			if needle != "" {
				lname := strings.ToLower(e.Name)
				switch {
				case key != "" && matchKey(e.Name) == key:
					rank = 0
				case strings.HasPrefix(lname, needle):
					rank = 1
				case strings.Contains(lname, needle):
					rank = 2
				case strings.Contains(strings.ToLower(e.Group), needle):
					rank = 3
				default:
					continue
				}
			}
			used := byURL[e.URL]
			if filter == "unused" && len(used) > 0 {
				continue
			}
			if used == nil {
				used = []streamLink{}
			}
			hits = append(hits, catalogEntry{ProviderID: p.ID, ProviderName: p.Name, Name: e.Name, Group: e.Group, Type: e.Type, Logo: e.Logo, URL: e.URL, UserAgent: e.UserAgent, Referer: e.Referer, UsedBy: used, rank: rank})
		}
	}
	if needle != "" {
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].rank < hits[j].rank })
	}

	if filter == "working" {
		if len(hits) > maxWorkingScan {
			hits = hits[:maxWorkingScan]
		}
		urls := make([]string, len(hits))
		for i := range hits {
			urls[i] = hits[i].URL
		}
		results := h.prov.LastResults(ctx, urls)
		kept := hits[:0]
		for i := range hits {
			if res, ok := results[hits[i].URL]; ok && res.OK {
				hits[i].Check = &res
				kept = append(kept, hits[i])
			}
		}
		hits = kept
	}

	total := len(hits)
	from := min((page-1)*per, total)
	to := min(from+per, total)
	pageItems := hits[from:to]
	if filter != "working" {
		urls := make([]string, len(pageItems))
		for i := range pageItems {
			urls[i] = pageItems[i].URL
		}
		results := h.prov.LastResults(ctx, urls)
		for i := range pageItems {
			if res, ok := results[pageItems[i].URL]; ok {
				pageItems[i].Check = &res
			}
		}
	}
	if pageItems == nil {
		pageItems = []catalogEntry{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"total": total, "page": page, "per_page": per, "has_vod": hasVOD,
		"missing": missing, "entries": pageItems,
	})
}

// findEntry returns the playlist entry with this exact URL.
func findEntry(pl *provider.Playlist, u string) (store.ImportEntry, bool) {
	for _, e := range pl.Entries {
		if e.URL == u {
			return e, true
		}
	}
	return store.ImportEntry{}, false
}

// ---- checks -------------------------------------------------------------------

func (h *Handler) checkFailed(w http.ResponseWriter, r *http.Request, err error) {
	var busy *provider.BusyError
	switch {
	case errors.As(err, &busy):
		slugs := make([]string, 0, len(busy.Running))
		for _, s := range busy.Running {
			if !strings.HasPrefix(s, "(") {
				slugs = append(slugs, s)
			}
		}
		httpx.Error(w, r, h.b, http.StatusConflict, "error.provider_busy", "channels", strings.Join(h.channelNames(r, slugs), ", "))
	case errors.Is(err, provider.ErrCheckRunning):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.check_running")
	case errors.Is(err, provider.ErrDisabled):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.provider_disabled")
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) checkProviderEntry(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	pl, ok := h.playlistOrFail(w, r, p, false)
	if !ok {
		return
	}
	// Only URLs from this provider's playlist can be checked through it.
	e, ok := findEntry(pl, in.URL)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	res, err := h.prov.Check(r.Context(), p, in.URL, e.UserAgent, e.Referer, h.checkTimeout())
	if err != nil {
		h.checkFailed(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) checkStream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Optional body {url}: one of the channel's stored sources (main or a
	// backup) – never an arbitrary URL. Without a body: the main source.
	var in struct {
		URL string `json:"url"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &in); err != nil && !errors.Is(err, io.EOF) {
			h.badRequest(w, r, err.Error())
			return
		}
	}
	target := strings.TrimSpace(in.URL)
	var ua, referer string
	main := target == "" || target == strings.TrimSpace(s.SourceURL)
	providerID, row := s.ProviderID, 0 // row: its place in the channel's sources (0 the main one)
	maxBW := s.SourceHLSMaxBandwidth   // the row's highest bandwidth
	if !main {
		if !canSeeSources(r) { // backup URLs are hidden from the viewer role
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
			return
		}
		backups, err := h.st.StreamSources(r.Context(), s.ID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		found := false
		for i, b := range backups {
			if strings.TrimSpace(b.URL) == target {
				found, providerID, row, maxBW = true, b.ProviderID, i+1, b.HLSMaxBandwidth
				break
			}
		}
		if !found {
			h.badRequest(w, r, "url is not a source of this stream")
			return
		}
	} else {
		target = s.SourceURL
		ua, referer = s.SourceUserAgent, s.SourceReferer // the playlist's headers belong to the main source
	}
	var p *store.Provider
	if providerID != nil {
		if p, err = h.st.ProviderByID(r.Context(), *providerID); err != nil && !errors.Is(err, store.ErrNotFound) {
			h.fail(w, r, err)
			return
		}
	}
	// A channel that is running on this source already has its upstream open:
	// the check would be a second connection – it works, that is the answer.
	// (Running on another source says nothing about this one.)
	if h.playsRow(s.ID, row) {
		if main {
			h.recordCheck(r, s.ID, true, "")
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "running": true})
		return
	}
	limit := int64(0)
	if maxBW != nil {
		limit = *maxBW
	}
	res, err := h.prov.CheckSource(r.Context(), p, target, ua, referer, h.checkTimeout(), limit) // stores the result by URL (LastResults)
	if err != nil {
		h.checkFailed(w, r, err) // busy / limit: not checked, nothing recorded
		return
	}
	if main { // the stream's health follows its main source only
		h.recordCheck(r, s.ID, res.OK, res.Error)
	}
	httpx.JSON(w, http.StatusOK, res)
}

// playsRow: the channel plays its source row now (0 the main one, n backup n).
func (h *Handler) playsRow(id int64, row int) bool {
	if h.engine2 == nil {
		return false
	}
	l := h.engine2.LiveChannels()[id]
	return l.Online && l.Source == row
}

// ---- replace / add ---------------------------------------------------------------

func (h *Handler) applyProviderEntry(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		URL      string `json:"url"`
		StreamID int64  `json:"stream_id"` // replace this channel's source
		Create   *struct {
			Name        string `json:"name"`
			CategoryIDs []int  `json:"category_ids"`
			NameSync    bool   `json:"name_sync"`  // keep the name in sync with the provider
			RunMode     string `json:"run_mode"`   // a live channel's mode ("" = on_demand)
			ServerIDs   []int  `json:"server_ids"` // a live channel's stream servers, or those a film plays from (enrolled ones; others are dropped)
		} `json:"create"` // or add a new channel
		TakeLogo bool `json:"take_logo"`
		Restart  bool `json:"restart"` // restart a running channel right away
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	pl, ok := h.playlistOrFail(w, r, p, false)
	if !ok {
		return
	}
	e, ok := findEntry(pl, in.URL)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	pid := p.ID
	ctx := r.Context()

	if in.Create != nil {
		if in.Create.RunMode != "" && !store.ValidRunMode(in.Create.RunMode) {
			h.badRequest(w, r, badRunMode)
			return
		}
		if e.Type == "live" {
			if ok, err := h.liveServersOK(ctx, in.Create.ServerIDs); err != nil {
				h.fail(w, r, err)
				return
			} else if !ok {
				h.noServer(w, r)
				return
			}
		}
		name := strings.TrimSpace(in.Create.Name)
		if name == "" {
			name = e.Name
		}
		slug, err := h.st.UniqueSlug(ctx, store.Slugify(name))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		s, err := h.st.CreateStream(ctx, store.NewStream{
			Name: name, Slug: slug, SourceURL: e.URL, StreamType: e.Type,
			CategoryIDs: in.Create.CategoryIDs, LogoURL: e.Logo, EPGChannelID: e.TvgID, ProviderID: &pid,
			NameSync: in.Create.NameSync, SourceUserAgent: e.UserAgent, SourceReferer: e.Referer, Radio: e.Radio,
		})
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if len(in.Create.ServerIDs) > 0 && e.Type == "live" {
			if _, err := h.st.SetChannelStreamServers(ctx, s.ID, in.Create.ServerIDs); err != nil {
				_ = h.st.DeleteStream(context.WithoutCancel(ctx), s.ID)
				h.fail(w, r, err)
				return
			}
		}
		if e.Type == "live" && in.Create.RunMode != "" && in.Create.RunMode != store.RunOnDemand {
			if s, err = h.st.UpdateStream(ctx, s.ID, store.StreamPatch{RunMode: &in.Create.RunMode, RunModeBy: adminID(r)}); err != nil {
				h.fail(w, r, err)
				return
			}
			h.runModeSet(ctx, s.RunMode, []int64{s.ID})
		}
		if e.Type == "vod" && len(in.Create.ServerIDs) > 0 { // its title in the library keeps them
			known, err := h.st.EnrolledStreamServers(ctx)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			d := s.Delivery
			d.ServerIDs = slices.DeleteFunc(slices.Clone(in.Create.ServerIDs), func(id int) bool { return !known[id] })
			if s, err = h.st.UpdateStream(ctx, s.ID, store.StreamPatch{Delivery: &d}); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		h.log.Info("log.stream_added_from_provider", "stream", s.Name, "provider", p.Name, "by", h.guard.PrincipalName(r))
		httpx.JSON(w, http.StatusCreated, map[string]any{"stream": s, "restarted": false})
		return
	}

	if in.StreamID <= 0 {
		h.badRequest(w, r, "stream_id or create is required")
		return
	}
	old, err := h.st.StreamByID(ctx, in.StreamID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// the request headers go with the source: the new one's, not the old one's
	patch := store.StreamPatch{SourceURL: &e.URL, ProviderID: &pid, SourceUserAgent: &e.UserAgent, SourceReferer: &e.Referer}
	if !store.SameHost(old.SourceURL, e.URL) {
		patch.SourceHeaders = &map[string]string{}
	}
	if in.TakeLogo && e.Logo != "" {
		patch.LogoURL = &e.Logo
	}
	s, err := h.st.UpdateStream(ctx, in.StreamID, patch)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.st.ClearSourceMissing(ctx, s.ID) // it has a source from the playlist again
	restarted := false
	if in.Restart {
		h.refreshChannels(ctx) // the servers read the new source, not the old list again
		restarted, _ = h.restartPath(ctx, "live/"+s.Slug)
	}
	h.log.Info("log.stream_source_replaced", "stream", s.Name, "provider", p.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"stream": s, "restarted": restarted})
}

// checkTimeout is how long a source check may take (Settings › General).
func (h *Handler) checkTimeout() time.Duration {
	sec := h.set.Get().StreamCheckSeconds
	if sec <= 0 {
		sec = 15
	}
	return time.Duration(sec) * time.Second
}

// recordCheck stores a manual check as working / not working.
func (h *Handler) recordCheck(r *http.Request, id int64, ok bool, msg string) {
	if h.streamHealth != nil {
		h.streamHealth.Record(context.WithoutCancel(r.Context()), id, ok, msg)
	}
}

// addProviderEntries adds several entries of a provider's playlist as
// channels at once – the import's rules: each into the category of its group
// (created when missing), the chosen start mode (live channels; required) and
// servers (required, [] = the main server), entries whose source is a channel
// already skipped, films into the library. Answers the import's result.
func (h *Handler) addProviderEntries(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		URLs      []string `json:"urls"`
		ServerIDs []int    `json:"server_ids"` // the live channels' stream servers (enrolled ones; others are dropped)
		NameSync  bool     `json:"name_sync"`
		// the category of the channels: an existing one (its type's entries go
		// in; the others keep their group's), a new one by name, or neither:
		// each entry's group (created when missing)
		CategoryID   int    `json:"category_id"`
		CategoryName string `json:"category_name"`
		// bouquets that get the channels' categories (a bouquet holds categories)
		BouquetIDs []int `json:"bouquet_ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.URLs) == 0 || len(in.URLs) > 5000 {
		h.badRequest(w, r, "urls: 1 to 5000 entries")
		return
	}
	pl, ok := h.playlistOrFail(w, r, p, false)
	if !ok {
		return
	}
	byURL := make(map[string]store.ImportEntry, len(pl.Entries))
	for _, e := range pl.Entries {
		byURL[e.URL] = e
	}
	entries := make([]store.ImportEntry, 0, len(in.URLs))
	for _, u := range in.URLs {
		if e, ok := byURL[u]; ok {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	ctx := r.Context()
	if slices.ContainsFunc(entries, func(e store.ImportEntry) bool { return e.Type == "live" }) { // #188: no live channel without a server
		if ok, err := h.liveServersOK(ctx, in.ServerIDs); err != nil {
			h.fail(w, r, err)
			return
		} else if !ok {
			h.noServer(w, r)
			return
		}
	}
	// the chosen category: by its name (the import finds or creates categories by name and type)
	catName, catType := strings.TrimSpace(in.CategoryName), ""
	if in.CategoryID > 0 {
		cats, err := h.st.ListCategories(ctx)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, c := range cats {
			if c.ID == in.CategoryID {
				catName, catType = c.Name, c.Type
			}
		}
		if catType == "" {
			h.badRequest(w, r, "category_id: unknown category")
			return
		}
	} else if catName != "" {
		if n, ok := cleanName(catName); ok {
			catName = n
		} else {
			h.badRequest(w, r, "category_name: at most 100 characters")
			return
		}
	}
	if catName != "" {
		for i := range entries {
			if catType == "" || entries[i].Type == catType {
				entries[i].Group = catName
			}
		}
	}
	pid := p.ID
	opt := store.ImportOptions{ProviderID: &pid, SkipExisting: true, ServerIDs: in.ServerIDs,
		NameSync: in.NameSync, DefaultLanguage: h.defaultContentLanguage(), Bouquets: map[string][]store.CategoryRef{}}
	if len(in.BouquetIDs) > 0 {
		bqs, err := h.st.ListBouquets(ctx)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		refs := []store.CategoryRef{}
		for _, e := range entries {
			if ref := (store.CategoryRef{Name: e.Group, Type: e.Type}); !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
		for _, id := range in.BouquetIDs {
			found := false
			for _, b := range bqs {
				if b.ID == id {
					opt.Bouquets[b.Name], found = refs, true
				}
			}
			if !found {
				h.badRequest(w, r, "bouquet_ids: unknown bouquet")
				return
			}
		}
	}
	res := h.runImport(w, r, entries, opt)
	if res == nil {
		return
	}
	h.log.Info("log.import_done", "created", strconv.Itoa(res.Created), "skipped", strconv.Itoa(res.Skipped), "updated", "0")
	httpx.JSON(w, http.StatusOK, res)
}
