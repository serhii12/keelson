package mcpapp

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/sdk/action"
)

// visible returns the tools this caller can call, in registry order: toolset,
// then name. Each filter only removes tools: features, then the token's
// scopes and role, then ?read_only=true, then ?toolsets= (default core).
func (s *server) visible(ctx context.Context, r *http.Request) []action.Entry {
	p, _ := auth.GetPrincipal(ctx)
	q := r.URL.Query()
	readOnly := q.Get("read_only") == "true"
	sets := []string{"core"}
	if v := q.Get("toolsets"); v != "" {
		sets = strings.Split(v, ",")
	}
	all := slices.Contains(sets, "all")

	var out []action.Entry
	for _, e := range s.cfg.Actions.All() {
		i := e.Info
		switch {
		case !i.Serves(action.MCP),
			!i.On(s.cfg.Features),
			!p.HasScope(i.Scope),
			i.Admin && !p.Role.CanAdmin(),
			readOnly && !i.Hints().ReadOnly,
			!all && !slices.Contains(sets, i.Toolset):
			continue
		}
		out = append(out, e)
	}
	mid.AddEvent(ctx, attribute.Int("app.mcp.visible_tools", len(out)))
	return out
}

type tool struct {
	Name         string         `json:"name"`
	Title        string         `json:"title"`
	Description  string         `json:"description"`
	InputSchema  jsontext.Value `json:"inputSchema"`
	OutputSchema jsontext.Value `json:"outputSchema"`
	Annotations  annotations    `json:"annotations"`
}

// annotations sets all four hints, because a missing hint means the most
// dangerous value to a client.
type annotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type listResult struct {
	ResultType string     `json:"resultType"`
	Tools      []tool     `json:"tools"`
	TTLMs      int        `json:"ttlMs"`
	CacheScope string     `json:"cacheScope"`
	Meta       resultMeta `json:"_meta"`
}

func (s *server) listTools(ctx context.Context, c call) reply {
	entries := s.visible(ctx, c.request)
	tools := make([]tool, 0, len(entries))
	for _, e := range entries {
		h := e.Info.Hints()
		tools = append(tools, tool{
			Name: e.Info.Name, Title: e.Info.Title, Description: e.Info.Description,
			InputSchema: e.Info.Input, OutputSchema: e.Info.Output,
			Annotations: annotations{ReadOnlyHint: h.ReadOnly, DestructiveHint: h.Destructive, IdempotentHint: h.Idempotent, OpenWorldHint: h.OpenWorld},
		})
	}
	return rpcOK(c.id, listResult{ResultType: "complete", Tools: tools, TTLMs: cacheTTL, CacheScope: "private", Meta: s.meta()})
}

func names(entries []action.Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Info.Name)
	}
	return out
}
