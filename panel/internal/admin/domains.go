package admin

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/cloudflare"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/domains/dns"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Domains of the installation (Settings › Domains):
//
//	GET    /api/admin/domains              domains + the host you use
//	POST   /api/admin/domains              {host, roles[], enabled, note}
//	PUT    /api/admin/domains/{id}
//	DELETE /api/admin/domains/{id}         204, or 200 {dns_error} when its record at Cloudflare is left over
//	POST   /api/admin/domains/{id}/check   check DNS and certificate now
//
// They decide where the panels answer, so changing them is the owner's.
func (h *Handler) registerDomains(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/domains", h.guard.Protect("admin", h.listDomains))
	mux.HandleFunc("POST /api/admin/domains", h.guard.Protect("owner", func(w http.ResponseWriter, r *http.Request) { h.saveDomain(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/domains/{id}", h.guard.Protect("owner", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			h.badRequest(w, r, "invalid id")
			return
		}
		h.saveDomain(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/domains/{id}", h.guard.Protect("owner", h.deleteDomain))
	mux.HandleFunc("POST /api/admin/domains/{id}/check", h.guard.Protect("admin", h.checkDomain))
	mux.HandleFunc("POST /api/admin/domains/{id}/dns", h.guard.Protect("owner", h.syncDomainDNS))
	mux.HandleFunc("GET /api/admin/domains/dns", h.guard.Protect("admin", h.getDNS))
	mux.HandleFunc("PUT /api/admin/domains/dns", h.guard.Protect("owner", h.putDNS))
}

// SetDomains plugs in the domain service.
func (h *Handler) SetDomains(d *domains.Service) { h.doms = d }

// SetDNS plugs in the Cloudflare records of the domains.
func (h *Handler) SetDNS(d *dns.Service) { h.dns = d }

func (h *Handler) listDomains(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListDomains(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"domains": list, "roles": domains.Roles,
		"your_host": domains.HostOnly(r.Host), "public_host": h.doms.PublicHost(),
	})
}

func (h *Handler) saveDomain(w http.ResponseWriter, r *http.Request, id int64) {
	var in store.Domain
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Host = domains.HostOnly(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(in.Host), "https://"), "http://")))
	in.Host = strings.TrimSuffix(strings.SplitN(in.Host, "/", 2)[0], ".")
	in.Note = strings.TrimSpace(in.Note)
	roles, seen := []string{}, map[string]bool{}
	for _, x := range in.Roles {
		if !seen[x] {
			seen[x] = true
			roles = append(roles, x)
		}
	}
	in.Roles = roles
	valid := map[string]bool{}
	for _, x := range domains.Roles {
		valid[x] = true
	}
	switch {
	case !domains.ValidHost(in.Host):
		h.badRequest(w, r, "host must be a domain name like tv.example.com")
		return
	case utf8.RuneCountInString(in.Note) > 300:
		h.badRequest(w, r, "note: max 300 characters")
		return
	case seen["shop"] && seen["panel"]:
		h.badRequest(w, r, "a shop domain cannot serve the panels")
		return
	}
	for _, x := range in.Roles {
		if !valid[x] {
			h.badRequest(w, r, "unknown role "+x)
			return
		}
	}
	in.OwnerID = nil // a reseller's DNS is set on the reseller (Resellers › DNS)
	in.NodeID = nil  // the 1.x servers are gone: every domain is on this server
	// Never lock yourself out: the host you use must still serve the panels.
	list, err := h.st.ListDomains(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	next := []store.Domain{}
	for _, d := range list {
		if d.ID != id {
			next = append(next, d)
		}
	}
	next = append(next, in)
	if !domains.PanelAllowed(next, r.Host, h.doms.PublicHost()) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.domain_lockout", "host", domains.HostOnly(r.Host))
		return
	}
	newID, err := h.st.SaveDomain(r.Context(), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.doms.Invalidate()
	h.lookAtNames()
	// DNS record through Cloudflare (created, moved to the new server, or removed).
	dnsErr := ""
	if d := h.domainByID(r, newID); d != nil && (d.DNSManaged || d.CFRecordID != "") {
		if err := h.dns.SyncDNS(r.Context(), d); err != nil {
			dnsErr = err.Error()
		}
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, map[string]any{"id": newID, "dns_error": dnsErr})
}

func (h *Handler) deleteDomain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	list, err := h.st.ListDomains(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	next := []store.Domain{}
	for _, d := range list {
		if d.ID != id {
			next = append(next, d)
		}
	}
	if !domains.PanelAllowed(next, r.Host, h.doms.PublicHost()) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.domain_lockout", "host", domains.HostOnly(r.Host))
		return
	}
	dnsErr := ""
	if d := h.domainByID(r, id); d != nil && d.CFRecordID != "" {
		if err := h.dns.RemoveDNS(r.Context(), d); err != nil {
			h.log.Warn("log.dns_remove_failed", "host", d.Host, "error", err.Error())
			dnsErr = err.Error()
		}
	}
	if err := h.st.DeleteDomain(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.doms.Invalidate()
	h.lookAtNames()
	if dnsErr != "" { // the operator has to delete the record
		httpx.JSON(w, http.StatusOK, map[string]any{"dns_error": dnsErr})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) checkDomain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	list, err := h.st.ListDomains(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for i := range list {
		if list[i].ID == id {
			st, detail, exp := h.doms.Check(r.Context(), &list[i])
			if err := h.st.SetDomainStatus(r.Context(), id, st, detail, exp); err != nil {
				h.fail(w, r, err)
				return
			}
			h.doms.Report(&list[i], st, detail, exp)
			h.doms.Invalidate()
			httpx.JSON(w, http.StatusOK, map[string]any{"status": st, "status_detail": detail, "cert_expires": exp})
			return
		}
	}
	h.fail(w, r, store.ErrNotFound)
}

func (h *Handler) domainByID(r *http.Request, id int64) *store.Domain {
	list, err := h.st.ListDomains(r.Context())
	if err != nil {
		return nil
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// Cloudflare DNS:
//
//	GET  /api/admin/domains/dns   connected?, zones, main server IP
//	PUT  /api/admin/domains/dns   {token} ("" disconnects; checked first) and / or {main_ip}
//	POST /api/admin/domains/{id}/dns  create / update the record now
func (h *Handler) getDNS(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, h.dns.DNSStatus(r.Context()))
}

func (h *Handler) putDNS(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  *string `json:"token"`
		MainIP *string `json:"main_ip"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Token != nil {
		if err := h.dns.SetDNSToken(r.Context(), *in.Token); err != nil {
			if ip := cloudflare.BlockedIP(err); ip != "" {
				httpx.Error(w, r, h.b, http.StatusBadRequest, "error.cloudflare_ip", "ip", ip)
				return
			}
			if p := cloudflare.Problem(err); p != "" {
				httpx.Error(w, r, h.b, http.StatusBadRequest, "error.cloudflare_"+p, "error", err.Error())
				return
			}
			h.badRequest(w, r, err.Error())
			return
		}
	}
	if in.MainIP != nil {
		if err := h.dns.SetMainIP(r.Context(), *in.MainIP); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
	}
	httpx.JSON(w, http.StatusOK, h.dns.DNSStatus(r.Context()))
}

func (h *Handler) syncDomainDNS(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	d := h.domainByID(r, id)
	if d == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.dns.SyncDNS(r.Context(), d); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
