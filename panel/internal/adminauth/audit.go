package adminauth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Audit log: protect() records every successful (and refused) change made
// through the panel API; sign-ins are recorded by the auth handlers.

const maxAuditBody = 64 << 10

// Not changes: previews, checks of input, lookups.
var auditSkip = map[string]bool{
	"streams.preview": true, "lists.preview": true, "providers.check": true, "import.preview": true, "lines.quote": true, "playout.check": true, "streams.bulk_preview": true, "providers.proxies_check": true,
	"engine.recordings_check": true, "engine.recordings_rules_preview": true, // planned recordings: nothing is saved
	"engine.reach_servers_check": true, // a look at a server's play addresses
	"titles.bulk_preview":        true,
	"lines.bulk_preview":         true,
	"titles.subtitles_search":    true, // asks the subtitle service, changes nothing
	"auth.touch":                 true, // activity ping of the panel
	// the Cloudflare check changes nothing; a change it offers is recorded by
	// its handler, with the zone and the old and new value
	"origin.cloudflare": true, "origin.cloudflare_fix": true,
	"access_text.preview": true, // the text as typed, filled in for an invented line
}

// auditByMethod are resources below another one's path that are made,
// changed and removed on the same path: their action says which it was
// (vod.watch_folders_create, _update, _delete).
var auditByMethod = map[string]bool{"vod.watch_folders": true, "status_page.notes": true, "providers.proxies": true, "providers.proxy_groups": true}

var secretKey = regexp.MustCompile(`(?i)pass|secret|token|(^|_|api)key$|private|totp|otp|code|recovery|(^|_)pin$|cookie|authorization|^(find|replace)$`)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// actionOf turns the route pattern into resource, verb and target id:
// "PATCH /api/admin/lines/{id}" -> lines, update, <id>.
func actionOf(r *http.Request) (resource, verb, id string) {
	pattern := r.Pattern
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		pattern = pattern[i+1:]
	}
	auth := strings.HasPrefix(pattern, "/api/auth/")
	pattern = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(pattern, "/api/admin/"), "/api/auth/"), "/api/v1/") // v1: same names as the panel
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	resource, rest := segs[0], segs[1:]
	if auth { // own account: auth.password, auth.2fa_enable …
		resource, rest = "auth", segs
	}
	var tail []string
	for _, s := range rest {
		if strings.HasPrefix(s, "{") {
			name := strings.Trim(s, "{}.")
			if v := r.PathValue(name); v != "" && id == "" {
				id = v
			}
			continue
		}
		tail = append(tail, s)
	}
	switch {
	case len(tail) > 0:
		verb = strings.ReplaceAll(strings.Join(tail, "_"), "-", "_")
		if auditByMethod[strings.ReplaceAll(resource, "-", "_")+"."+verb] {
			switch r.Method {
			case http.MethodDelete:
				verb += "_delete"
			case http.MethodPatch, http.MethodPut:
				verb += "_update"
			default:
				verb += "_create"
			}
		}
	case r.Method == http.MethodDelete:
		verb = "delete"
	case r.Method == http.MethodPatch || r.Method == http.MethodPut:
		verb = "update"
	default:
		verb = "create"
	}
	return strings.ReplaceAll(resource, "-", "_"), verb, id
}

// sanitize keeps the request fields for the log, without secrets and
// without huge lists.
func sanitize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if secretKey.MatchString(k) {
				if val != nil && val != "" {
					out[k] = "***"
				}
				continue
			}
			if h, ok := val.(map[string]any); ok && strings.HasSuffix(k, "headers") {
				for name := range h { // request headers sign in to a source
					h[name] = "***"
				}
			}
			out[k] = sanitize(val)
		}
		return out
	case []any:
		if len(t) > 50 {
			return map[string]any{"items": len(t)}
		}
		for i := range t {
			t[i] = sanitize(t[i])
		}
		return t
	case string:
		t = secure.MaskURLs(t) // addresses carry logins
		if len(t) > 500 {
			t = t[:500] + "…"
		}
		return t
	}
	return v
}

// ReadableDetails is a stored entry's details for the log: entries of before
// 2.0.5 still hold whole addresses.
func ReadableDetails(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	out, err := json.Marshal(sanitize(v))
	if err != nil {
		return raw
	}
	return out
}

func nameOf(m map[string]any) string {
	for _, k := range []string{"name", "username", "title", "stream_slug", "login", "host", "url"} {
		if v, ok := m[k].(string); ok && v != "" {
			return secure.MaskURLs(v)
		}
	}
	return ""
}

type auditAsKey struct{}

// AuditAs names the running request in the audit log ("engine.recording_update"),
// for routes whose pattern does not tell creating, changing and deleting apart.
func AuditAs(r *http.Request, action string) {
	if as, ok := r.Context().Value(auditAsKey{}).(*string); ok {
		*as = action
	}
}

// auditWrite runs a write request and records it.
func (s *Service) auditWrite(w http.ResponseWriter, r *http.Request, p *Principal, next http.HandlerFunc) {
	var body []byte
	if auditBodyAllowed(r) && r.Body != nil && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		body, _ = io.ReadAll(io.LimitReader(r.Body, maxAuditBody+1))
		rest := io.Reader(bytes.NewReader(body))
		if len(body) > maxAuditBody {
			rest = io.MultiReader(bytes.NewReader(body), r.Body) // handler still gets everything
		}
		r.Body = io.NopCloser(rest)
	}
	rec := &statusRecorder{ResponseWriter: w}
	var as string
	r = r.WithContext(context.WithValue(r.Context(), auditAsKey{}, &as))
	next(rec, r)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	resource, verb, id := actionOf(r)
	if auditSkip[resource+"."+verb] || rec.status == http.StatusUnauthorized {
		return
	}
	if res, v, ok := strings.Cut(as, "."); ok { // the handler named it (AuditAs)
		resource, verb = res, v
	}
	e := store.AuditEntry{Action: resource + "." + verb, TargetType: resource, TargetID: id, Status: rec.status, IP: httpx.ClientIP(r),
		Method: r.Method, Path: r.URL.Path, UserAgent: r.UserAgent()}
	s.fillActor(&e, p)
	if len(body) > 0 && len(body) <= maxAuditBody {
		var parsed any
		if json.Unmarshal(body, &parsed) == nil {
			if m, ok := parsed.(map[string]any); ok {
				e.TargetName = nameOf(m)
			}
			e.Details, _ = json.Marshal(sanitize(parsed))
		}
	}
	s.recordAudit(e)
}

func (s *Service) fillActor(e *store.AuditEntry, p *Principal) {
	switch {
	case p == nil:
	case p.Admin != nil:
		id := p.Admin.ID
		e.ActorID, e.Actor, e.Role = &id, p.Admin.Username, p.Role
		if p.KeyID != 0 {
			e.Actor += " (API: " + p.KeyName + ")"
		}
		if p.Impersonator != nil {
			e.Actor += " (" + p.Impersonator.Username + ")"
		}
		if p.SSOKeyID != 0 {
			e.Actor += " (sign-in link: " + p.SSOKeyName + ")"
		}
	case p.APIKey:
		e.Actor, e.Role = "API token", p.Role
	}
}

// recordAudit stores an entry without delaying the response.
func (s *Service) recordAudit(e store.AuditEntry) {
	if e.Actor == "" {
		e.Actor = "-"
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.st.InsertAudit(ctx, e); err != nil {
			s.log.Warn("log.audit_failed", "error", err.Error())
		}
	}()
}

// Audit records an entry made by the caller of r, for work that goes on after
// its request (bulk jobs: the request only says the job started).
func (s *Service) Audit(r *http.Request, e store.AuditEntry) {
	e.IP, e.Method, e.Path, e.UserAgent = httpx.ClientIP(r), r.Method, r.URL.Path, r.UserAgent()
	s.fillActor(&e, PrincipalFrom(r.Context()))
	s.recordAudit(e)
}

// AuditEvent records a sign-in related event (login, logout, 2FA …).
func (s *Service) AuditEvent(r *http.Request, a *store.Admin, login, action string, status int) {
	e := store.AuditEntry{Action: "auth." + action, TargetType: "auth", Status: status, IP: httpx.ClientIP(r), Actor: login,
		Method: r.Method, Path: r.URL.Path, UserAgent: r.UserAgent()}
	if a != nil {
		id := a.ID
		e.ActorID, e.Actor, e.Role, e.TargetID, e.TargetName = &id, a.Username, a.Role, "", a.Username
	}
	s.recordAudit(e)
}

// Keep action, actor and result for connection changes without capturing
// credentials, including rejected or incorrectly named fields.
func auditBodyAllowed(r *http.Request) bool {
	return !strings.HasSuffix(r.URL.Path, "/11pay") && !strings.HasSuffix(r.Pattern, "/11pay")
}
