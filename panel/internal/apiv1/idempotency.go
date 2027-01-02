package apiv1

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Idempotency-Key (header) on v1 writes. The module builds it as
// whmcs:<serviceid>:<action>:<invoiceid or timestamp>.
//
//   - first call: runs; a 2xx response is kept for 48 hours (store.IdempotencyTTL);
//   - same key, same request (method, path, query, body): the kept response
//     again, with Idempotent-Replayed: true – nothing runs, nothing is charged;
//   - same key, other request: 422 idempotency_key_reused;
//   - same key while the first call still runs: 409 idempotency_in_progress;
//   - a call that fails (4xx, 5xx) is not kept: nothing changed, so the
//     retry with the same key runs again (after topping up credits, say);
//   - a 2xx response larger than 1 MB keeps its status and a short marker
//     body instead (truncatedBody): the write happened, so the key is never
//     released and a retry never runs it again;
//   - a call whose write was booked but whose answer could not be made
//     (booked) counts as done too: the caller gets the error, the retry a
//     marker body (unreadBody);
//   - the kept response is stored sealed (it may carry a line's login) and
//     is repeated only for the API key that made the first call: another key
//     of the account learns that the call succeeded (otherKeyBody), nothing
//     runs again;
//   - with a key the call runs to its end even when the caller hangs up;
//   - a call that never finished (the panel stopped, the handler panicked)
//     keeps answering 409 until the key expires: it may have charged, so it
//     is never run a second time – the module finds the line by external_ref.
//
// Keys belong to the account: two accounts may use the same key.

const (
	idemHeader   = "Idempotency-Key"
	maxIdemKey   = 200
	maxKeptBody  = 1 << 20 // larger responses are kept as truncatedBody
	replayHeader = "Idempotent-Replayed"
)

// truncatedBody is kept instead of a 2xx response larger than maxKeptBody:
// the retry learns the write succeeded and reads the resource again.
const truncatedBody = `{"idempotent_replay":"truncated","message":"The first response to this Idempotency-Key was larger than 1 MB and is not kept. The request succeeded; read the resource again."}`

// unreadBody is kept when the write is done but its answer failed (the line
// could not be read back, say): running it again would charge again.
const unreadBody = `{"idempotent_replay":"unread","message":"The first request with this Idempotency-Key succeeded, but its answer could not be made. Read the resource again."}`

// otherKeyBody answers a repeated key that another API key of the account
// used first: the write is done and is not run again, its answer stays with
// the key that made it.
const otherKeyBody = `{"idempotent_replay":"other_key","message":"The first request with this Idempotency-Key was made with another API key and succeeded. Its answer is repeated for that key only. Read the resource again."}`

// booked marks the write of a call as done: from here on its key is never
// released, whatever becomes of the answer.
func booked(w http.ResponseWriter) {
	if k, ok := w.(*keeper); ok {
		k.booked = true
	}
}

// validIdemKey: printable ASCII without spaces, 1–200 characters.
func validIdemKey(k string) bool {
	if k == "" || len(k) > maxIdemKey {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] <= ' ' || k[i] > '~' {
			return false
		}
	}
	return true
}

// requestHash identifies a request for its key: method, path with query, body.
func requestHash(r *http.Request, body []byte) string {
	h := sha256.New()
	io.WriteString(h, r.Method+" "+r.URL.RequestURI()+"\n")
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// keeper passes the response through and keeps a copy of it.
type keeper struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
	over   bool
	booked bool // the write is done (booked)
}

func (k *keeper) WriteHeader(code int) {
	if k.status == 0 {
		k.status = code
	}
	k.ResponseWriter.WriteHeader(code)
}

func (k *keeper) Write(b []byte) (int, error) {
	if k.status == 0 {
		k.status = http.StatusOK
	}
	if !k.over {
		if k.buf.Len()+len(b) > maxKeptBody {
			k.over, k.buf = true, bytes.Buffer{}
		} else {
			k.buf.Write(b)
		}
	}
	return k.ResponseWriter.Write(b)
}

// idempotent wraps a v1 write (inside the guard: the principal is known).
func (a *API) idempotent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get(idemHeader)
		if key == "" {
			next(w, r)
			return
		}
		if !validIdemKey(key) {
			a.fail(w, r, http.StatusBadRequest, "error.idempotency_key_invalid")
			return
		}
		var body []byte
		if r.Body != nil {
			b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil || len(b) > maxBody {
				a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "request body too large")
				return
			}
			body = b
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		p := adminauth.PrincipalFrom(r.Context())
		account := p.ID()
		hash := requestHash(r, body)
		prev, claimed, err := a.st.ClaimIdempotency(r.Context(), account, p.KeyID, key, hash)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		if !claimed {
			a.replay(w, r, prev, hash, p.KeyID)
			return
		}
		// The outcome is saved even when the caller hung up meanwhile: that
		// is exactly the retry this is for.
		save := func(fn func(ctx context.Context) error) {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			defer cancel()
			if err := fn(ctx); err != nil {
				a.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", "idempotency: "+err.Error())
			}
		}
		release := func(ctx context.Context) error { return a.st.ReleaseIdempotency(ctx, account, key) }
		k := &keeper{ResponseWriter: w}
		// A caller that hangs up (a timeout) must not break the call off
		// halfway: what was booked would come back as an error.
		next(k, r.WithContext(context.WithoutCancel(r.Context())))
		if k.status == 0 {
			k.status = http.StatusOK
		}
		if k.status < 200 || k.status > 299 {
			if k.booked {
				save(func(ctx context.Context) error {
					return a.st.FinishIdempotency(ctx, account, key, http.StatusOK, "application/json", a.sealBody([]byte(unreadBody)))
				})
				return
			}
			save(release)
			return
		}
		ctype, body := k.Header().Get("Content-Type"), k.buf.Bytes()
		if k.over {
			ctype, body = "application/json", []byte(truncatedBody)
		}
		save(func(ctx context.Context) error {
			return a.st.FinishIdempotency(ctx, account, key, k.status, ctype, a.sealBody(body))
		})
	}
}

// sealBody is a kept answer as it is stored.
func (a *API) sealBody(body []byte) []byte { return []byte(a.guard.SealPassword(string(body))) }

// replay answers a repeated key with the kept response (keyID: the API key
// that asks now).
func (a *API) replay(w http.ResponseWriter, r *http.Request, prev *store.IdempotentResponse, hash string, keyID int64) {
	switch {
	case prev.RequestHash != hash:
		a.fail(w, r, http.StatusUnprocessableEntity, "error.idempotency_key_reused")
	case prev.Status == 0:
		w.Header().Set("Retry-After", "5")
		a.fail(w, r, http.StatusConflict, "error.idempotency_in_progress")
	default:
		ctype, status, body := prev.ContentType, prev.Status, prev.Body
		if prev.Sealed {
			switch plain, err := a.guard.OpenPassword(string(prev.Body)); {
			case prev.KeyID != keyID:
				ctype, status, body = "application/json", http.StatusOK, []byte(otherKeyBody)
			case err != nil: // sealed with another SECRET_KEY
				ctype, status, body = "application/json", http.StatusOK, []byte(unreadBody)
			default:
				body = []byte(plain)
			}
		}
		if ctype != "" {
			w.Header().Set("Content-Type", ctype)
		}
		w.Header().Set(replayHeader, "true")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}
}
