package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

// plunkURL: Plunk's API (https://docs.useplunk.com; POST /v1/send, the schema
// is ActionSchemas.send in github.com/useplunk/plunk). Config.Host overrides it
// (a self-hosted Plunk).
var plunkURL = "https://next-api.useplunk.com"

func plunkBase(cfg Config) string {
	if cfg.Host != "" {
		return cfg.Host
	}
	return plunkURL
}

func plunkBody(cfg Config, msg Message) (map[string]any, error) {
	sender := cfg.From
	if msg.From != "" {
		sender = msg.From
	}
	from, err := mail.ParseAddress(sender)
	if err != nil {
		return nil, fail(FailServer, fmt.Errorf("sender address: %w", err))
	}
	if msg.FromName != "" {
		from.Name = msg.FromName
	}
	to, err := mail.ParseAddress(msg.To)
	if err != nil {
		return nil, fail(FailRecipient, err)
	}
	// Plunk sends one body (HTML); without one the text goes as preformatted HTML.
	body := msg.HTML
	if body == "" {
		body = "<pre style=\"font-family:inherit;white-space:pre-wrap\">" + html.EscapeString(msg.Text) + "</pre>"
	}
	sendr := map[string]string{"email": from.Address}
	if from.Name != "" {
		sendr["name"] = from.Name
	}
	b := map[string]any{"to": to.Address, "subject": msg.Subject, "body": body, "from": sendr}
	if msg.ReplyTo != "" {
		b["reply"] = msg.ReplyTo
	}
	headers := map[string]string{}
	if msg.MessageID != "" {
		headers["Message-ID"] = "<" + msg.MessageID + ">"
	}
	if msg.InReplyTo != "" {
		headers["In-Reply-To"], headers["References"] = "<"+msg.InReplyTo+">", "<"+msg.InReplyTo+">"
	}
	if msg.Unsubscribe != "" {
		headers["List-Unsubscribe"] = "<" + msg.Unsubscribe + ">"
		headers["List-Unsubscribe-Post"] = "List-Unsubscribe=One-Click"
	}
	if len(headers) > 0 {
		b["headers"] = headers
	}
	return b, nil
}

// sendPlunkID sends one message and returns Plunk's email id (the "emailId"
// of its webhook events).
func sendPlunkID(ctx context.Context, cfg Config, msg Message, idem string) (string, error) {
	body, err := plunkBody(cfg, msg)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, plunkBase(cfg)+"/v1/send", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	resp, err := post(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := time.Second
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			wait = time.Duration(n) * time.Second
		}
		return "", &RateLimitError{RetryAfter: wait}
	}
	var out struct {
		Success bool `json:"success"`
		Data    struct {
			Emails []struct {
				Email  *string `json:"email"`
				Status string  `json:"status"`
			} `json:"emails"`
		} `json:"data"`
		Error struct {
			Code    string     `json:"code"`
			Message string     `json:"message"`
			Errors  []struct { // a 422: which fields (zod issues)
				Field   string `json:"field"`
				Message string `json:"message"`
			} `json:"errors"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &out); err != nil && resp.StatusCode/100 == 2 {
		return "", fail(FailUnclear, fmt.Errorf("Plunk: %w", err))
	}
	if resp.StatusCode/100 != 2 || !out.Success {
		msg := out.Error.Message
		if msg == "" {
			msg = string(b)
		}
		recipient := false
		for i, e := range out.Error.Errors {
			recipient = recipient || e.Field == "to" || strings.HasPrefix(e.Field, "to.")
			if i == 0 {
				msg += ":"
			} else {
				msg += ";"
			}
			msg += " " + e.Field + " " + e.Message
		}
		return "", statusFailure(resp.StatusCode, recipient, fmt.Errorf("Plunk: %s (%d)", msg, resp.StatusCode))
	}
	if len(out.Data.Emails) > 0 && out.Data.Emails[0].Email != nil {
		return *out.Data.Emails[0].Email, nil
	}
	return "", nil
}
