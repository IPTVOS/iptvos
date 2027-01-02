// Package logsafe is the log of the engine's programs: of a source's address
// it keeps only scheme and host, as a provider's login often sits in the rest.
package logsafe

import (
	"io"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
)

// A URL ends at a blank or a double quote; a single quote may be part of a
// password in it, and closes it only where the text goes on after it.
var (
	urlRe     = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"]+`)
	urlEndRe  = regexp.MustCompile(`(?:\\+|'[:,;.)\]}]*|[:.,;)}]+)$`)
	urlHostRe = regexp.MustCompile(`^[\pL\pN._\-\[\]:%]+$`)
)

// URLs shortens the URLs in a text to scheme and host.
func URLs(text string) string {
	return urlRe.ReplaceAllStringFunc(text, func(s string) string {
		end := urlEndRe.FindString(s)
		u, err := url.Parse(strings.TrimSuffix(s, end))
		if err != nil || !urlHostRe.MatchString(u.Host) {
			return "(url)" + end
		}
		return u.Scheme + "://" + u.Host + end
	})
}

// New is a JSON log that shortens the URLs in every error it writes.
func New(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if err, ok := a.Value.Any().(error); ok && err != nil {
			a.Value = slog.StringValue(URLs(err.Error()))
		} else if a.Key == "err" && a.Value.Kind() == slog.KindString {
			a.Value = slog.StringValue(URLs(a.Value.String()))
		}
		return a
	}}))
}
