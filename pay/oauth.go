package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var callbackPath = regexp.MustCompile(`^/[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*(/[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*)*/?$`)
var oauthState = regexp.MustCompile(`^[A-Za-z0-9_-]{22,128}$`)
var pkceVerifier = regexp.MustCompile(`^[a-zA-Z0-9._~-]{43,128}$`)

func validCallback(site, redirect string) bool {
	return len(redirect) <= 512 && strings.HasPrefix(redirect, site+"/") && callbackPath.MatchString(strings.TrimPrefix(redirect, site))
}

func pkceChallenge(verifier string) string {
	d := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(d[:])
}

// Reject partial parses and duplicate fields, including escaped duplicates.
func oauthFields(raw string, names ...string) url.Values {
	if len(raw) > 4096 {
		return nil
	}
	q, err := url.ParseQuery(raw)
	if err != nil || len(q) != len(names) {
		return nil
	}
	for _, k := range names {
		if len(q[k]) != 1 || q.Get(k) == "" {
			return nil
		}
	}
	return q
}

func (s *server) authorization(raw string) url.Values {
	q := oauthFields(raw, "response_type", "client_id", "redirect_uri", "state", "scope", "code_challenge_method", "code_challenge")
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || !oauthState.MatchString(q.Get("state")) {
		return nil
	}
	challenge := q.Get("code_challenge")
	b, err := base64.RawURLEncoding.Strict().DecodeString(challenge)
	if len(challenge) != 43 || err != nil || len(b) != 32 {
		return nil
	}
	id := q.Get("client_id")
	var a registeredApp
	if !upstreamID.MatchString(id) || !s.j.get("app/"+id, &a) || a.ID != id || !a.permits(q.Get("scope")) || a.Redirect != q.Get("redirect_uri") || !validCallback(a.Site, a.Redirect) || a.Site == s.console.Origin {
		return nil
	}
	return q
}

func (s *server) authorize(w http.ResponseWriter, r *http.Request) {
	if !s.console.appsEnabled() {
		http.NotFound(w, r)
		return
	}
	q := s.authorization(r.URL.RawQuery)
	if q == nil {
		http.Error(w, "Invalid authorization request. Return to the application and try again.", 400)
		return
	}
	// Keep public parameters in this tab only. Consent revalidates the entire request.
	w.Header().Set("Location", "/console/#authorize="+q.Encode())
	w.WriteHeader(http.StatusSeeOther)
}

func (c *console) callback(a registeredApp, q url.Values, code string) map[string]string {
	params := url.Values{"state": {q.Get("state")}, "iss": {c.Origin}}
	if code == "" {
		params.Set("error", "access_denied")
	} else {
		params.Set("code", code)
	}
	return map[string]string{"redirect": a.Redirect + "?" + params.Encode()}
}

func (s *server) oauthEndpoint(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if !s.console.appsEnabled() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	client, secret, ok := r.BasicAuth()
	var a registeredApp
	if !ok || len(r.Header.Values("Authorization")) != 1 || !upstreamID.MatchString(client) || !s.j.get("app/"+client, &a) || a.ID != client || a.Redirect == "" || !same(hash(secret), a.Digest) {
		w.Header().Set("WWW-Authenticate", `Basic realm="11Pay"`)
		fail(401, "invalid_client")
		return
	}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		fail(400, "invalid_request")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		fail(400, "invalid_request")
		return
	}
	if r.Pattern == "POST /v1/oauth/revoke" {
		q := oauthFields(string(body), "token")
		if q == nil {
			// The optional hint does not affect client or grant ownership checks.
			q = oauthFields(string(body), "token", "token_type_hint")
		}
		if q == nil {
			fail(400, "invalid_request")
			return
		}
		if err := s.revokeOAuth(a, q.Get("token")); err != nil {
			fail(500, "server_error")
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	q := oauthFields(string(body), "grant_type", "code", "redirect_uri", "code_verifier")
	if q == nil {
		fail(400, "invalid_request")
		return
	}
	if q.Get("grant_type") != "authorization_code" {
		fail(400, "unsupported_grant_type")
		return
	}
	if q.Get("redirect_uri") != a.Redirect || !pkceVerifier.MatchString(q.Get("code_verifier")) {
		fail(400, "invalid_grant")
		return
	}
	out, err := s.redeemApplication(a, q.Get("code"), pkceChallenge(q.Get("code_verifier")))
	if err == errAuth {
		fail(400, "invalid_grant")
		return
	}
	if err != nil {
		fail(500, "server_error")
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

// Revocation is idempotent and never confirms ownership of another client's token.
func (s *server) revokeOAuth(a registeredApp, key string) error {
	raw, ok := strings.CutPrefix(key, "ipk_")
	store, suffix, found := strings.Cut(raw, ".")
	if !ok || !found || !upstreamID.MatchString(store) || len(suffix) != 43 {
		return nil
	}
	err := s.change(store, func(st *payStore) error {
		for i, v := range st.Integrations {
			if v.App != nil && v.App.Client == a.ID && v.App.Redirect == a.Redirect && same(v.App.Digest, hash(key)) {
				st.Integrations = append(st.Integrations[:i], st.Integrations[i+1:]...)
				return nil
			}
		}
		return errNotFound
	})
	if err == errNotFound {
		return nil
	}
	if err == nil {
		s.logAction("", store, "Disconnected application · "+a.Name, "Success")
	}
	return err
}
