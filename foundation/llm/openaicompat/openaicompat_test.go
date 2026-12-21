package openaicompat_test

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/serhii12/keelson/foundation/llm"
	"github.com/serhii12/keelson/foundation/llm/openaicompat"
	"github.com/serhii12/keelson/foundation/secret"
)

func TestChatAssemblesToolCalls(t *testing.T) {
	t.Parallel()
	fixture, err := os.ReadFile("testdata/tool_calls.json")
	if err != nil {
		t.Fatal(err)
	}

	var sent struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				Function struct {
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		body, rerr := io.ReadAll(r.Body)
		if rerr != nil || json.Unmarshal(body, &sent) != nil || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	}))
	t.Cleanup(srv.Close)

	c := openaicompat.New(openaicompat.Config{BaseURL: srv.URL + "/v1/", APIKey: secret.New("sk-test"), Model: "gpt-4.1-mini", Client: srv.Client()})
	resp, err := c.Chat(t.Context(), llm.Request{
		System: "be brief",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "hi"},
			{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call_0", Name: "list_projects", Arguments: `{"limit":1}`}}},
			{Role: llm.RoleTool, ToolCallID: "call_0", Content: `{"status":"SUCCESS","data":[]}`},
		},
		MaxTokens: 100,
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []llm.ToolCall{
		{ID: "call_Wq1", Name: "list_projects", Arguments: `{"name_contains":"apollo","limit":5}`},
		{ID: "call_1", Name: "get_project", Arguments: `{"id": "0193b5c4-6a1e-7b2a-9c3d-4e5f6a7b8c9d"}`},
	}
	got := resp.Message.ToolCalls
	if len(got) != len(want) {
		t.Fatalf("tool calls = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("tool call %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if resp.Usage != (llm.Usage{InputTokens: 412, OutputTokens: 58, CacheReadTokens: 256}) || resp.StopReason != "tool_calls" {
		t.Errorf("usage = %+v, stop = %q", resp.Usage, resp.StopReason)
	}

	if auth != "Bearer sk-test" {
		t.Errorf("Authorization = %q", auth)
	}
	if len(sent.Messages) != 4 || sent.Messages[0].Role != "system" || sent.Messages[3].ToolCallID != "call_0" ||
		len(sent.Messages[2].ToolCalls) != 1 || sent.Messages[2].ToolCalls[0].Function.Arguments != `{"limit":1}` {
		t.Errorf("sent messages = %+v, want system, user, assistant tool call with string arguments, tool result with its call id", sent.Messages)
	}
}
