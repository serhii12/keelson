package web_test

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/foundation/web"
)

type broken struct{}

func (broken) Encode() ([]byte, string, error) { return nil, "", errors.New("cannot encode") }

func TestEncodeFailureIsGenericWithTraceID(t *testing.T) {
	t.Parallel()
	tid := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	ctx := trace.ContextWithSpanContext(t.Context(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: trace.SpanID{1}}))
	w := httptest.NewRecorder()

	if err := web.Respond(ctx, w, broken{}); err == nil {
		t.Fatal("the encode error must reach the caller for the log")
	}
	var p web.Problem
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusInternalServerError || p.TraceID != tid.String() || p.Detail != "" {
		t.Fatalf("got %d %s, want a generic 500 with trace_id %s", w.Code, w.Body, tid)
	}
}
