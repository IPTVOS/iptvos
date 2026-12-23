package i18n

import (
	"context"
	"log/slog"
)

// Logger writes structured logs whose message is translated into the system
// log language ("" = the bundle's default language, which may change). The raw message key is kept as the "msg_key" attribute so log
// pipelines can filter on it regardless of language.
type Logger struct {
	b    *Bundle
	lang string
	l    *slog.Logger
}

func NewLogger(b *Bundle, lang string, l *slog.Logger) *Logger {
	return &Logger{b: b, lang: lang, l: l}
}

// T translates key into the log language (for translated attribute values).
func (lg *Logger) T(key string, args ...string) string { return lg.b.T(lg.lang, key, args...) }

func (lg *Logger) Debug(key string, kv ...string) { lg.log(slog.LevelDebug, key, kv) }
func (lg *Logger) Info(key string, kv ...string)  { lg.log(slog.LevelInfo, key, kv) }
func (lg *Logger) Warn(key string, kv ...string)  { lg.log(slog.LevelWarn, key, kv) }
func (lg *Logger) Error(key string, kv ...string) { lg.log(slog.LevelError, key, kv) }

func (lg *Logger) log(level slog.Level, key string, kv []string) {
	ctx := context.Background()
	if !lg.l.Enabled(ctx, level) {
		return
	}
	attrs := make([]any, 0, len(kv)/2+1)
	attrs = append(attrs, slog.String("msg_key", key))
	for i := 0; i+1 < len(kv); i += 2 {
		attrs = append(attrs, slog.String(kv[i], kv[i+1]))
	}
	lg.l.Log(ctx, level, lg.b.T(lg.lang, key, kv...), attrs...)
}
