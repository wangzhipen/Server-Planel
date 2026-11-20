// Package logctx carries a request's identity through the panel so every log
// line about it can be found by its request ID (delivery plan 1.5). The
// gateway puts the request ID, the user and the module into the request
// context; handlers add the host; Agent sessions take the request ID along.
//
// Lines are written with log/slog. The default handler writes through the
// standard logger, so they reach the panel log ring and stderr like every
// other line, as "LEVEL message key=value ...".
package logctx

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// Fields is what a log line says about the request it belongs to.
type Fields struct {
	RequestID string
	User      string
	Host      string
	Module    string
}

type fieldsKey struct{}

// With adds the non-empty fields to the context; empty ones keep the value
// the context already has.
func With(ctx context.Context, fields Fields) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	current := From(ctx)
	if fields.RequestID != "" {
		current.RequestID = fields.RequestID
	}
	if fields.User != "" {
		current.User = fields.User
	}
	if fields.Host != "" {
		current.Host = fields.Host
	}
	if fields.Module != "" {
		current.Module = fields.Module
	}
	return context.WithValue(ctx, fieldsKey{}, current)
}

// From returns the fields in the context.
func From(ctx context.Context) Fields {
	if ctx == nil {
		return Fields{}
	}
	fields, _ := ctx.Value(fieldsKey{}).(Fields)
	return fields
}

// RequestID returns the context's request ID, or "".
func RequestID(ctx context.Context) string { return From(ctx).RequestID }

var idPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,80}$`)

// AcceptID keeps a client's request ID when it is safe to log (a bounded
// run of plain characters, so it can't forge log lines) and makes a new
// one otherwise.
func AcceptID(provided string) string {
	provided = strings.TrimSpace(provided)
	if idPattern.MatchString(provided) {
		return provided
	}
	return uuid.NewString()
}

// ModuleOf names the module of an API path: the first segment after
// /api/v8/, or after /api/v8/hosts/{id}/ for host pages.
func ModuleOf(path string) string {
	rest, ok := strings.CutPrefix(path, "/api/v8/")
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "hosts" && len(parts) > 2 && parts[2] != "" {
		return parts[2]
	}
	return parts[0]
}

// Attrs are the context's fields as log attributes, empty ones left out.
func Attrs(ctx context.Context) []any {
	fields := From(ctx)
	out := []any{}
	for _, pair := range [][2]string{{"request_id", fields.RequestID}, {"user", fields.User}, {"host", fields.Host}, {"module", fields.Module}} {
		if pair[1] != "" {
			out = append(out, slog.String(pair[0], pair[1]))
		}
	}
	return out
}

// Logger is the default logger with the context's fields attached.
func Logger(ctx context.Context) *slog.Logger { return slog.Default().With(Attrs(ctx)...) }

// Error, Warn and Info log one line with the context's fields.
func Error(ctx context.Context, message string, args ...any) {
	// A request the browser gave up on (page switched, window closed) is not
	// a failure of the panel; keep it out of the error log (O-02).
	if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
		Logger(ctx).Info(message+" (request canceled)", args...)
		return
	}
	Logger(ctx).Error(message, args...)
}

func Warn(ctx context.Context, message string, args ...any) {
	Logger(ctx).Warn(message, args...)
}

func Info(ctx context.Context, message string, args ...any) {
	Logger(ctx).Info(message, args...)
}
