package admin

import (
	"cmp"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Automatic additions: once a day the new entries of a provider's playlist
// are added beside what was imported from the same group before. A new entry
// takes over what most of its group has now – category, servers, catch-up,
// title sync, series library; the mode is a setting of the provider – so what the operator changed since the import
// counts, not the import. Only additions: an entry that is gone is flagged
// (provider.afterFetch) and a person removes the channel. More new entries
// than the provider's limit wait for a person too.
//
//	PATCH /api/admin/providers/{id}               {auto_add, auto_add_limit, auto_add_mode}
//	POST /api/admin/providers/{id}/auto-add/run   {approve} as an import job → store.ProviderAutoResult
//	POST /api/admin/providers/{id}/auto-add/skip  the waiting entries stay out for good

const (
	autoAddEvery = 24 * time.Hour
	autoAddRetry = time.Hour // after a failed run
	autoAddNames = 20
	autoAddGroup = 50 // new groups named
)

func (h *Handler) registerProviderAuto(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/providers/{id}/auto-add/run", h.protect(h.importJob(h.runAutoAdd)))
	mux.HandleFunc("POST /api/admin/providers/{id}/auto-add/skip", h.protect(h.skipAutoAdd))
}

// RunProviderAutoAdd runs the additions of every provider that has them on.
func (h *Handler) RunProviderAutoAdd(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		list, err := h.st.ListProviders(ctx)
		if err != nil {
			continue
		}
		for i := range list {
			p, err := h.st.ProviderByID(ctx, list[i].ID) // the one before may have taken long
			if err == nil && autoAddDue(p, time.Now()) {
				_, _ = h.autoAdd(ctx, p, false) // the error is in its result
			}
		}
	}
}

func autoAddDue(p *store.Provider, now time.Time) bool {
	if !p.Enabled || !p.AutoAdd {
		return false
	}
	switch last := p.AutoAddResult; {
	case last == nil:
		return true
	case last.Error != "":
		return now.Sub(last.At) >= autoAddRetry
	default:
		return now.Sub(last.At) >= autoAddEvery
	}
}

func shortHash(s string) uint64 {
	sum := sha1.Sum([]byte(s))
	return binary.BigEndian.Uint64(sum[:])
}

// entryHashes: an entry is known by its URL, or by its name in its group
// (the provider changed its host or the credentials).
func entryHashes(key, name, group string) [2]uint64 {
	return [2]uint64{shortHash("u" + key), shortHash("n" + group + "\x00" + name)}
}

func isKnown(known map[uint64]bool, e *store.ImportEntry) bool {
	h := entryHashes(provider.EntryKey(e.URL), e.Name, e.Group)
	return known[h[0]] || known[h[1]]
}

func addKnown(known map[uint64]bool, entries []store.ImportEntry) {
	for i := range entries {
		h := entryHashes(provider.EntryKey(entries[i].URL), entries[i].Name, entries[i].Group)
		known[h[0]], known[h[1]] = true, true
	}
}

// startAutoAdd is called when the additions are turned on: what the playlist
// has had until now is not new.
func (h *Handler) startAutoAdd(ctx context.Context, id int64) error {
	snap, _, ok, err := h.st.ProviderSnapshot(ctx, id)
	if err != nil {
		return err
	}
	if ok { // else the first run records it
		known := make(map[uint64]bool, 2*len(snap))
		for _, e := range snap {
			k := entryHashes(e.Key, e.Name, e.Group)
			known[k[0]], known[k[1]] = true, true
		}
		if err := h.st.SaveProviderKnownEntries(ctx, id, known, nil); err != nil {
			return err
		}
	}
	return h.st.SaveProviderAutoResult(ctx, id, nil)
}

// lockProvider keeps the additions of a provider and a manual import from it
// apart: a run in the middle of an import would add what it leaves out.
func (h *Handler) lockProvider(id int64) (unlock func()) {
	l, _ := h.providerLocks.LoadOrStore(id, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// markKnown: these entries were offered to a person, who chose. The provider is locked.
func (h *Handler) markKnown(ctx context.Context, p *store.Provider, entries []store.ImportEntry) {
	if !p.AutoAdd {
		return
	}
	known, waiting, ok, err := h.st.ProviderKnownEntries(ctx, p.ID)
	if err == nil && ok {
		addKnown(known, entries)
		err = h.st.SaveProviderKnownEntries(ctx, p.ID, known, waiting)
	}
	if err != nil {
		h.log.Warn("log.provider_auto_failed", "provider", p.Name, "error", err.Error())
	}
}

// learnTargets reads per playlist group where its imported entries are now:
// the category most of them are in, and what most of those have. Films and
// episodes of one group each have their own category.
func learnTargets(entries []store.ImportEntry, matches []*dupMatch, placed []store.ProviderPlacement, cats []store.Category) map[gkey]importTarget {
	byURL, byID := map[string]*store.ProviderPlacement{}, map[int64]*store.ProviderPlacement{}
	for i := range placed {
		p := &placed[i]
		byURL[p.URL] = p
		if p.StreamID > 0 {
			byID[p.StreamID] = p
		}
	}
	catByID := map[int]store.Category{}
	for _, c := range cats {
		catByID[c.ID] = c
	}
	type slot struct {
		g    gkey
		kind string
	}
	groups := map[slot][]*store.ProviderPlacement{}
	for i := range entries {
		e := &entries[i]
		p := byURL[e.URL]
		if m := matches[i]; p == nil && m != nil && (m.By == "url" || m.By == "stream") {
			p = byID[m.ID]
		}
		if p != nil && catByID[p.CategoryID].Type == p.Kind {
			k := slot{gkey{e.Group, e.Type}, p.Kind}
			groups[k] = append(groups[k], p)
		}
	}
	out := map[gkey]importTarget{}
	for k, list := range groups {
		cat := most(list, func(p *store.ProviderPlacement) int { return p.CategoryID })
		list = slices.DeleteFunc(list, func(p *store.ProviderPlacement) bool { return p.CategoryID != cat })
		type delivery struct {
			servers       string
			days, archive int
			sync          bool
			library       int
			language      string
		}
		of := func(p *store.ProviderPlacement) delivery {
			return delivery{fmt.Sprint(p.ServerIDs), p.ArchiveDays, p.ArchiveServer, p.NameSync, p.LibraryID, p.Language}
		}
		common := most(list, of)
		like := list[slices.IndexFunc(list, func(p *store.ProviderPlacement) bool { return of(p) == common })]
		ref := store.CategoryRef{Name: catByID[cat].Name, Type: k.kind}
		t := out[k.g]
		d := store.ImportDelivery{ServerIDs: slices.Clone(like.ServerIDs), ArchiveDays: like.ArchiveDays, ArchiveServerID: like.ArchiveServer, NameSync: like.NameSync}
		if k.kind == "series" {
			t.asSeries, t.seriesRef, t.library = true, ref, like.LibraryID
			t.language = like.Language
			t.seriesServers = d.ServerIDs
		} else {
			t.ref, t.delivery = ref, d
		}
		out[k.g] = t
	}
	return out
}

// most is the value most items have; the smallest printed one of a tie.
func most[T any, K comparable](items []T, key func(T) K) K {
	n := map[K]int{}
	for _, it := range items {
		n[key(it)]++
	}
	var best K
	found := false
	for k, c := range n {
		if !found || c > n[best] || c == n[best] && fmt.Sprint(k) < fmt.Sprint(best) {
			best, found = k, true
		}
	}
	return best
}

// takes: a new entry of the group has a place to go.
func (t *importTarget) takes(e *store.ImportEntry) bool {
	if t.asSeries {
		if _, ok := seriesEpisode(*e, e.Name); ok {
			return true
		}
	}
	return t.ref.Name != ""
}

// autoAdd looks for new entries of p's playlist and adds them (see the top).
// approved: a person said yes to more than the limit.
func (h *Handler) autoAdd(ctx context.Context, p *store.Provider, approved bool) (*store.ProviderAutoResult, error) {
	h.autoAddMu.Lock()
	defer h.autoAddMu.Unlock()
	defer h.lockProvider(p.ID)()
	p, err := h.st.ProviderByID(ctx, p.ID) // as it is now: an import may have kept us waiting
	if err != nil {
		return nil, err
	}
	last := p.AutoAddResult
	if last == nil {
		last = &store.ProviderAutoResult{}
	}
	res := &store.ProviderAutoResult{Names: []string{}, NewGroups: []store.ProviderAutoGroup{}}
	err = h.autoAddRun(ctx, p, approved, last, res)
	if ctx.Err() != nil {
		return nil, ctx.Err() // the panel stops: the next start looks again
	}
	res.At = time.Now()
	if err != nil {
		res.Error, res.NewGroups = err.Error(), last.NewGroups
		h.log.Warn("log.provider_auto_failed", "provider", p.Name, "error", res.Error)
	}
	if e := h.st.SaveProviderAutoResult(ctx, p.ID, res); e != nil && err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	h.tellAutoAdd(ctx, p, last, res)
	return res, nil
}

func (h *Handler) autoAddRun(ctx context.Context, p *store.Provider, approved bool, last, res *store.ProviderAutoResult) error {
	importPhase(ctx, phaseDownload)
	pl, err := h.prov.Playlist(ctx, p, false)
	if err != nil {
		return err
	}
	entries := pl.Entries
	known, waiting, ok, err := h.st.ProviderKnownEntries(ctx, p.ID)
	if err != nil {
		return err
	}
	// Entries that are gone stay known: a short list, sent for a day by mistake,
	// must not make everything left out new again.
	remember := func() error {
		if known == nil {
			known = make(map[uint64]bool, 2*len(entries))
		}
		addKnown(known, entries)
		return h.st.SaveProviderKnownEntries(ctx, p.ID, known, nil)
	}
	if !ok {
		return remember() // the first look
	}
	importPhase(ctx, phaseReview)
	existing, err := h.st.ListStreams(ctx)
	if err != nil {
		return err
	}
	placed, err := h.st.ProviderPlacements(ctx, p.ID)
	if err != nil {
		return err
	}
	cats, err := h.st.ListCategories(ctx)
	if err != nil {
		return err
	}
	matches := matchExisting(entries, existing, p.ID)
	targets := learnTargets(entries, matches, placed, cats)
	for k, t := range targets { // the mode is the provider's setting, not its neighbours': Live takes a connection each
		t.delivery.RunMode = p.AutoAddMode
		targets[k] = t
	}
	have := make(map[string]bool, len(placed))
	for i := range placed {
		have[placed[i].URL] = true
	}

	var fresh []store.ImportEntry
	count := map[gkey]int{} // entries per group without a place
	isNew := map[gkey]bool{}
	for _, g := range last.NewGroups {
		isNew[gkey{g.Name, g.Type}] = true // named until something is imported from it
	}
	old := map[gkey]bool{}
	for i := range entries {
		e := &entries[i]
		k := gkey{e.Group, e.Type}
		t, ok := targets[k]
		seen := isKnown(known, e)
		if !ok {
			count[k]++
			old[k] = old[k] || seen
			continue
		}
		if seen || have[e.URL] || !t.takes(e) || !store.ValidSourceURL(e.URL) {
			continue
		}
		if m := matches[i]; m == nil {
			fresh = append(fresh, *e)
		} else if m.By == "tvg" || m.By == "name" {
			res.Similar++
		}
	}
	for k, n := range count {
		if isNew[k] || !old[k] {
			res.NewGroups = append(res.NewGroups, store.ProviderAutoGroup{Name: k.name, Type: k.typ, Count: n})
		}
	}
	slices.SortFunc(res.NewGroups, func(a, b store.ProviderAutoGroup) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type))
	})
	res.NewGroups = res.NewGroups[:min(len(res.NewGroups), autoAddGroup)]
	if approved && len(waiting) > 0 { // the answer is about those shown; what came since stays new
		var since []store.ImportEntry
		fresh = slices.DeleteFunc(fresh, func(e store.ImportEntry) bool {
			if isKnown(waiting, &e) {
				return false
			}
			since = append(since, e)
			return true
		})
		if len(since) > 0 {
			later := map[string]bool{}
			for i := range since {
				later[since[i].URL] = true
			}
			entries = slices.DeleteFunc(slices.Clone(entries), func(e store.ImportEntry) bool { return later[e.URL] })
		}
	} else if len(fresh) > p.AutoAddLimit {
		res.Waiting = len(fresh)
		res.Names = entryNames(fresh)
		waiting = make(map[uint64]bool, 2*len(fresh))
		addKnown(waiting, fresh)
		return h.st.SaveProviderKnownEntries(ctx, p.ID, known, waiting) // still new, for the answer
	}
	if len(fresh) == 0 {
		return remember()
	}

	plan := planImport(fresh, make([]*dupMatch, len(fresh)), targets, nil, nil, true)
	opt := store.ImportOptions{ProviderID: &p.ID, DefaultLanguage: h.defaultContentLanguage()}
	var added []store.ImportEntry
	if len(plan.create) > 0 {
		importPhase(ctx, phaseStore)
		byChannelNumber(plan.create)
		if _, err := h.storeImport(ctx, plan.create, opt); err != nil {
			return err
		}
		for _, e := range plan.create {
			if e.Type == "live" {
				res.Channels++
			} else {
				res.Movies++
			}
		}
		added = plan.create
	}
	byLib := map[int][]seriesTitle{}
	for _, s := range plan.series {
		byLib[s.library] = append(byLib[s.library], s)
	}
	for lib, series := range byLib {
		importPhase(ctx, phaseSeries)
		ir := &store.ImportResult{}
		// what is in already is matched by its URL when this is tried again
		if _, err := h.importSeries(ctx, lib, series, nil, opt, ir); err != nil {
			return err
		}
		res.Episodes += ir.Episodes
		for _, s := range series {
			for _, e := range s.title.Episodes {
				added = append(added, store.ImportEntry{Name: e.SourceName})
			}
		}
	}
	if err := h.st.RecordSourceNames(ctx, entries); err != nil {
		return err
	}
	res.Names = entryNames(added)
	return remember()
}

func entryNames(entries []store.ImportEntry) []string {
	out := make([]string, 0, autoAddNames)
	for _, e := range entries[:min(len(entries), autoAddNames)] {
		out = append(out, e.Name)
	}
	return out
}

// tellAutoAdd: log, audit log and notification of a run.
func (h *Handler) tellAutoAdd(ctx context.Context, p *store.Provider, last, res *store.ProviderAutoResult) {
	id := strconv.FormatInt(p.ID, 10)
	n := res.Channels + res.Movies + res.Episodes
	key := "notify.provider_auto_added"
	level := notify.LevelInfo
	switch {
	case res.Waiting > 0:
		if last.Waiting > 0 {
			return // said already
		}
		key, level, n = "notify.provider_auto_waiting", notify.LevelWarning, res.Waiting
	case n == 0:
		return
	default:
		h.log.Info("log.provider_auto_added", "provider", p.Name, "count", strconv.Itoa(n))
		details, _ := json.Marshal(map[string]any{"channels": res.Channels, "movies": res.Movies, "episodes": res.Episodes, "names": res.Names})
		_ = h.st.InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "providers.auto_add", TargetType: "providers",
			TargetID: id, TargetName: p.Name, Status: 200, Details: details})
	}
	if h.notify == nil {
		return
	}
	list := strings.Join(res.Names[:min(len(res.Names), 5)], ", ")
	if n > 5 {
		list += " …"
	}
	h.notify.Notify(notify.Event{Type: notify.TypeStream, Level: level, Key: key,
		Args: map[string]string{"provider": p.Name, "n": strconv.Itoa(n), "list": list}, Link: "/providers/" + id})
}

func (h *Handler) runAutoAdd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approve bool `json:"approve"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	if !p.AutoAdd || !p.Enabled {
		h.badRequest(w, r, "automatic additions are off for this provider")
		return
	}
	res, err := h.autoAdd(r.Context(), p, in.Approve)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) skipAutoAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	defer h.lockProvider(p.ID)()
	known, waiting, ok, err := h.st.ProviderKnownEntries(r.Context(), p.ID)
	if err == nil && ok { // those shown, not what came since
		maps.Copy(known, waiting)
		err = h.st.SaveProviderKnownEntries(r.Context(), p.ID, known, nil)
	}
	if err == nil {
		p, err = h.st.ProviderByID(r.Context(), p.ID)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	res := p.AutoAddResult
	if res == nil {
		res = &store.ProviderAutoResult{NewGroups: []store.ProviderAutoGroup{}}
	}
	res.Waiting, res.Names = 0, []string{}
	if err := h.st.SaveProviderAutoResult(r.Context(), p.ID, res); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}
