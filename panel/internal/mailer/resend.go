package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// resendURL: Resend's API (https://resend.com/docs/api-reference/emails/send-email).
var resendURL = "https://api.resend.com/emails"

var resendClient = &http.Client{Timeout: 30 * time.Second}

// BatchMax: Resend takes up to 100 e-mails per batch request.
const BatchMax = 100

// RateLimitError: Resend answered 429; wait RetryAfter before the next request.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return "Resend: rate limit (retry after " + e.RetryAfter.String() + ")"
}

// tag names and values: ASCII letters, digits, _ and - (Resend's rule)
var tagRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func resendBody(cfg Config, msg Message) (map[string]any, error) {
	sender := cfg.From
	if msg.From != "" {
		sender = msg.From
	}
	from, err := mail.ParseAddress(sender)
	if err != nil {
		return nil, fail(FailServer, fmt.Errorf("sender address: %w", err))
	}
	if msg.FromName != "" {
		from = &mail.Address{Name: msg.FromName, Address: from.Address}
	}
	to, err := mail.ParseAddress(msg.To)
	if err != nil {
		return nil, fail(FailRecipient, err)
	}
	body := map[string]any{"from": from.String(), "to": []string{to.Address}, "subject": msg.Subject, "text": msg.Text}
	if msg.HTML != "" {
		body["html"] = msg.HTML
	}
	if msg.ReplyTo != "" {
		body["reply_to"] = msg.ReplyTo
	}
	headers := map[string]string{}
	if msg.InReplyTo != "" {
		headers["In-Reply-To"], headers["References"] = "<"+msg.InReplyTo+">", "<"+msg.InReplyTo+">"
	}
	if msg.Unsubscribe != "" {
		headers["List-Unsubscribe"] = "<" + msg.Unsubscribe + ">"
		headers["List-Unsubscribe-Post"] = "List-Unsubscribe=One-Click"
	}
	if len(headers) > 0 {
		body["headers"] = headers
	}
	if len(msg.Tags) > 0 {
		tags := []map[string]string{}
		for k, v := range msg.Tags {
			tags = append(tags, map[string]string{"name": tagRe.ReplaceAllString(k, "_"), "value": tagRe.ReplaceAllString(v, "_")})
		}
		body["tags"] = tags
	}
	return body, nil
}

func resendPost(ctx context.Context, cfg Config, url, idem string, payload any, out any) error {
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem) // a repeated request within 24 hours is not sent twice
	}
	resp, err := post(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 == 2 {
		if out != nil {
			_ = json.Unmarshal(b, out)
		}
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := time.Second
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			wait = time.Duration(n) * time.Second
		} else if n, err := strconv.Atoi(resp.Header.Get("Ratelimit-Reset")); err == nil && n > 0 {
			wait = time.Duration(n) * time.Second
		}
		return &RateLimitError{RetryAfter: wait}
	}
	var e struct {
		Message string `json:"message"`
		Name    string `json:"name"`
	}
	_ = json.Unmarshal(b, &e)
	if e.Message == "" {
		e.Message = string(b)
	}
	return statusFailure(resp.StatusCode, strings.Contains(e.Message, "`to`"), fmt.Errorf("Resend: %s (%d)", e.Message, resp.StatusCode))
}

// sendResend sends one message through Resend's HTTP API.
func sendResend(ctx context.Context, cfg Config, msg Message) error {
	_, err := sendResendID(ctx, cfg, msg)
	return err
}

func sendResendID(ctx context.Context, cfg Config, msg Message) (string, error) {
	body, err := resendBody(cfg, msg)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	err = resendPost(ctx, cfg, resendURL, "", body, &out)
	return out.ID, err
}

// SendBatch sends up to BatchMax messages in one request (Resend; with SMTP
// one after the other). It returns each message's id (Resend) in order; idem
// makes a repeated batch harmless. An invalid address fails the whole batch
// with Resend – check them before.
func (m *Mailer) SendBatch(ctx context.Context, msgs []Message, idem string) ([]string, error) {
	cfg := m.Config()
	if len(msgs) > BatchMax {
		return nil, errors.New("too many messages in one batch")
	}
	for i, msg := range msgs {
		msgs[i] = msg.clean()
		if err := m.before(ctx, msgs[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", msg.To, err)
		}
	}
	if cfg.Provider == "plunk" { // no batch endpoint: one request each, the batch key per message
		ids := make([]string, len(msgs))
		for i, msg := range msgs {
			key := ""
			if idem != "" {
				key = idem + "-" + strconv.Itoa(i)
			}
			id, err := sendPlunkID(ctx, cfg, msg, key)
			if err != nil {
				return ids[:i], err
			}
			ids[i] = id
			m.after(ctx, msg, id)
		}
		return ids, nil
	}
	if cfg.Provider != "resend" {
		ids := make([]string, len(msgs))
		for i, msg := range msgs {
			if err := SendWith(ctx, cfg, msg); err != nil {
				return ids[:i], err
			}
			m.after(ctx, msg, "")
		}
		return ids, nil
	}
	list := make([]map[string]any, 0, len(msgs))
	for _, msg := range msgs {
		b, err := resendBody(cfg, msg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", msg.To, err)
		}
		list = append(list, b)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := resendPost(ctx, cfg, resendURL+"/batch", idem, list, &out); err != nil {
		return nil, err
	}
	ids := make([]string, len(msgs))
	for i := range out.Data {
		if i < len(ids) {
			ids[i] = out.Data[i].ID
			m.after(ctx, msgs[i], ids[i])
		}
	}
	return ids, nil
}
