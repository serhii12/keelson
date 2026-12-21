// Package logger builds a JSON slog logger that adds the trace ID to every
// record and redacts values under sensitive keys.
package logger

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"log/slog"
	"strings"
)

var sensitiveKeys = map[string]bool{
	"authorization": true,
	"cookie":        true,
	"set-cookie":    true,
	"password":      true,
	"token":         true,
	"access_token":  true,
	"id_token":      true,
	"refresh_token": true,
	"secret":        true,
	"client_secret": true,
	"code_verifier": true,
	"x-api-key":     true,
}

// TraceIDFunc returns the trace ID for a context, or "".
type TraceIDFunc func(ctx context.Context) string

// New returns a JSON logger for the service.
func New(w io.Writer, level slog.Level, service string, traceID TraceIDFunc) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redact,
	})

	return slog.New(&traceHandler{Handler: h, traceID: traceID}).With("service", service)
}

func redact(_ []string, a slog.Attr) slog.Attr {
	if sensitiveKeys[strings.ToLower(a.Key)] {
		return slog.String(a.Key, "[REDACTED]")
	}
	return a
}

type traceHandler struct {
	slog.Handler
	traceID TraceIDFunc
}

func (h *traceHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.traceID != nil {
		if id := h.traceID(ctx); id != "" {
			r.AddAttrs(slog.String("trace_id", id))
		}
	}
	return h.Handler.Handle(ctx, r)
}

func (h *traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceHandler{Handler: h.Handler.WithAttrs(attrs), traceID: h.traceID}
}

func (h *traceHandler) WithGroup(name string) slog.Handler {
	return &traceHandler{Handler: h.Handler.WithGroup(name), traceID: h.traceID}
}

// RedactJSON replaces the values under sensitive keys in a JSON object, at
// any depth, with the same rule the logger uses. Text that is not a JSON
// object comes back as an empty object, so nothing unchecked leaks.
func RedactJSON(v jsontext.Value) jsontext.Value {
	v = bytes.TrimSpace(v)
	if v.Kind() != '{' {
		return jsontext.Value("{}")
	}
	out, ok := redactValue(v)
	if !ok {
		return jsontext.Value("{}")
	}
	return out
}

func redactValue(v jsontext.Value) (jsontext.Value, bool) {
	v = bytes.TrimSpace(v)
	switch v.Kind() {
	case '{':
		var obj map[string]jsontext.Value
		if json.Unmarshal(v, &obj) != nil {
			return nil, false
		}
		for k, val := range obj {
			if sensitiveKeys[strings.ToLower(k)] {
				obj[k] = jsontext.Value(`"[REDACTED]"`)
				continue
			}
			r, ok := redactValue(val)
			if !ok {
				return nil, false
			}
			obj[k] = r
		}
		data, err := json.Marshal(obj, json.Deterministic(true))
		return data, err == nil
	case '[':
		var arr []jsontext.Value
		if json.Unmarshal(v, &arr) != nil {
			return nil, false
		}
		for i, val := range arr {
			r, ok := redactValue(val)
			if !ok {
				return nil, false
			}
			arr[i] = r
		}
		data, err := json.Marshal(arr)
		return data, err == nil
	default:
		return v, true
	}
}
