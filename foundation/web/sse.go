package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// SSE is a text/event-stream response. Stream runs after the middleware
// and writes events until it returns or the client goes away.
type SSE struct {
	Stream func(ctx context.Context, w *EventWriter) error
}

// Encode implements Encoder. Respond streams an SSE instead of encoding it.
func (SSE) Encode() ([]byte, string, error) { return nil, "text/event-stream", nil }

// EventWriter writes server-sent events. Each write moves the write
// deadline, so a long stream outlives the server's WriteTimeout.
type EventWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// writeWindow is how long one event may take to reach the client.
const writeWindow = 30 * time.Second

// Send writes one event. data must be one line, such as compact JSON. An
// empty id leaves the client's last event id unchanged.
func (e *EventWriter) Send(id, event string, data []byte) error {
	var b strings.Builder
	if id != "" {
		b.WriteString("id: " + id + "\n")
	}
	b.WriteString("event: " + event + "\ndata: " + string(data) + "\n\n")
	return e.write(b.String())
}

// KeepAlive writes a comment line, so proxies keep an idle stream open.
func (e *EventWriter) KeepAlive() error { return e.write(":\n\n") }

func (e *EventWriter) write(s string) error {
	if err := e.rc.SetWriteDeadline(time.Now().Add(writeWindow)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := e.w.Write([]byte(s)); err != nil {
		return err
	}
	return e.rc.Flush()
}

func (s SSE) serve(ctx context.Context, w http.ResponseWriter) error {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx and similar proxies would hold events back
	w.WriteHeader(http.StatusOK)
	ew := &EventWriter{w: w, rc: http.NewResponseController(w)}
	if err := ew.rc.Flush(); err != nil {
		return err
	}
	return s.Stream(ctx, ew)
}
