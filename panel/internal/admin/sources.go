package admin

import (
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/probe"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Backup sources of a channel (failover):
//
//	GET /api/admin/streams/{id}/sources   backup sources in order, each with its last check
//	PUT /api/admin/streams/{id}/sources   replace them: [{source_url, provider_id, hls_max_bandwidth}]
//	GET /api/admin/streams/{id}/checks    last probe per source URL (main + backups): {url: probe.Result}

const maxBackupSources = store.MaxBackupSources

// errHLSMaxBandwidth: hls_max_bandwidth is bits/s, 0 (or null) = the
// highest variant; at most 1 Tbit/s.
const errHLSMaxBandwidth = "hls_max_bandwidth: bits per second, 0 to 1000000000000 (0 = the highest variant)"

func validHLSMaxBandwidth(v int64) bool { return v >= 0 && v <= 1e12 }

// canSeeSources: source URLs carry provider logins – the read-only viewer role does not get them.
func canSeeSources(r *http.Request) bool {
	p := principal(r)
	return p != nil && p.Role != "viewer"
}

func (h *Handler) streamSources(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if !canSeeSources(r) { // the sources carry provider logins
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	list, err := h.st.StreamSources(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Each backup with the last probe of its URL (nil = never checked).
	type sourceView struct {
		store.StreamSource
		Check *probe.Result `json:"check"`
	}
	urls := make([]string, len(list))
	for i, b := range list {
		urls[i] = b.URL
	}
	last := h.prov.LastResults(r.Context(), urls)
	out := make([]sourceView, len(list))
	for i, b := range list {
		out[i] = sourceView{StreamSource: b}
		if res, ok := last[b.URL]; ok {
			out[i].Check = &res
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// streamChecks: the last probe result of every source URL of a channel – the
// main source and its backups – as stored by the checks (provider.LastResults).
// URLs that were never checked are left out.
func (h *Handler) streamChecks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if !canSeeSources(r) { // the keys are source URLs with provider logins
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	urls := []string{s.SourceURL}
	if !strings.HasPrefix(s.SourceURL, playout.SourcePrefix) {
		list, err := h.st.StreamSources(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, b := range list {
			urls = append(urls, b.URL)
		}
	}
	httpx.JSON(w, http.StatusOK, h.prov.LastResults(r.Context(), urls))
}

func (h *Handler) setStreamSources(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in []store.StreamSource
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if strings.HasPrefix(s.SourceURL, playout.SourcePrefix) {
		h.badRequest(w, r, "24/7 channels have no backup sources")
		return
	}
	out, msg := cleanBackups(s.SourceURL, in)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	list, err := h.st.SetStreamSources(r.Context(), id, out)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// cleanBackups checks a channel's backup sources next to its main one and
// leaves out URLs named twice; msg says what is wrong ("" = nothing).
func cleanBackups(main string, in []store.StreamSource) (out []store.StreamSource, msg string) {
	if len(in) > maxBackupSources {
		return nil, "at most 10 backup sources"
	}
	seen := map[string]bool{strings.TrimSpace(main): true}
	out = make([]store.StreamSource, 0, len(in))
	for _, src := range in {
		src.URL = strings.TrimSpace(src.URL)
		if err := store.SourceURLError(src.URL); err != nil {
			return nil, err.Error()
		}
		if seen[src.URL] {
			continue // the same URL twice adds nothing
		}
		seen[src.URL] = true
		if src.ProviderID != nil && *src.ProviderID == 0 {
			src.ProviderID = nil
		}
		if src.HLSMaxBandwidth != nil && !validHLSMaxBandwidth(*src.HLSMaxBandwidth) {
			return nil, errHLSMaxBandwidth
		}
		if src.HLSMaxBandwidth != nil && *src.HLSMaxBandwidth == 0 {
			src.HLSMaxBandwidth = nil
		}
		out = append(out, src)
	}
	return out, ""
}
