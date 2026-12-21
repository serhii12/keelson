// Package llm holds the chat types that model adapters share and the
// gen_ai span every adapter records. Adapters live in subpackages and use
// net/http with no provider SDK.
package llm

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Role is the author of a message.
type Role string

// Message roles.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one chat message. A tool message answers the call with ToolCallID.
type Message struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall is a request from the model to run a tool. Arguments is the JSON
// text exactly as the model wrote it, which can be invalid.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Tool describes a tool to the model. Schema is a JSON Schema object.
type Tool struct {
	Name        string
	Description string
	Schema      jsontext.Value
}

// Request is one chat call.
type Request struct {
	System    string
	Messages  []Message
	Tools     []Tool
	MaxTokens int
}

// Response is the model's answer to one Request.
type Response struct {
	Message    Message
	StopReason string
	Model      string
	ID         string
	Usage      Usage
}

// Usage counts tokens. InputTokens includes cached input tokens.
type Usage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
}

// Add returns the sum of u and o.
func (u Usage) Add(o Usage) Usage {
	return Usage{
		InputTokens:      u.InputTokens + o.InputTokens,
		OutputTokens:     u.OutputTokens + o.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens + o.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens + o.CacheWriteTokens,
	}
}

// StatusError is a non-2xx answer from the provider. It never holds the
// response body, which can echo the prompt.
type StatusError struct {
	Code int
}

func (e *StatusError) Error() string { return "llm: provider answered HTTP " + strconv.Itoa(e.Code) }

// Span records one model call as a gen_ai client span.
type Span struct {
	span trace.Span
}

// StartSpan starts the gen_ai span for a chat call. It never records prompt
// or completion content.
func StartSpan(ctx context.Context, provider, model, baseURL string, maxTokens int) (context.Context, Span) {
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.provider.name", provider),
		attribute.String("gen_ai.request.model", model),
		attribute.Int("gen_ai.request.max_tokens", maxTokens),
	}
	if u, err := url.Parse(baseURL); err == nil && u.Hostname() != "" {
		attrs = append(attrs, attribute.String("server.address", u.Hostname()))
	}
	ctx, span := otel.Tracer("llm").Start(ctx, "chat "+model,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attrs...))
	return ctx, Span{span: span}
}

// End records the response or the error and ends the span.
func (s Span) End(resp Response, err error) {
	defer s.span.End()
	if err != nil {
		kind := "error"
		if se, ok := errors.AsType[*StatusError](err); ok {
			kind = strconv.Itoa(se.Code)
		}
		s.span.SetAttributes(attribute.String("error.type", kind))
		s.span.SetStatus(codes.Error, kind)
		return
	}
	s.span.SetAttributes(
		attribute.String("gen_ai.response.model", resp.Model),
		attribute.String("gen_ai.response.id", resp.ID),
		attribute.StringSlice("gen_ai.response.finish_reasons", []string{resp.StopReason}),
		attribute.Int("gen_ai.usage.input_tokens", resp.Usage.InputTokens),
		attribute.Int("gen_ai.usage.output_tokens", resp.Usage.OutputTokens),
	)
	if resp.Usage.CacheReadTokens > 0 {
		s.span.SetAttributes(attribute.Int("gen_ai.usage.cache_read.input_tokens", resp.Usage.CacheReadTokens))
	}
	if resp.Usage.CacheWriteTokens > 0 {
		s.span.SetAttributes(attribute.Int("gen_ai.usage.cache_write.input_tokens", resp.Usage.CacheWriteTokens))
	}
}

const maxResponseBytes = 8 << 20

// PostJSON sends in as JSON to endpoint and decodes a 2xx answer into out.
func PostJSON[Req, Resp any](ctx context.Context, client *http.Client, endpoint string, header http.Header, in Req, out *Resp) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("llm: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("llm: build request: %w", err)
	}
	req.Header = header.Clone()
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("llm: send: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if cerr := resp.Body.Close(); err == nil {
		err = cerr
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &StatusError{Code: resp.StatusCode}
	}
	if err != nil {
		return fmt.Errorf("llm: read: %w", err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("llm: decode response: %w", err)
	}
	return nil
}
