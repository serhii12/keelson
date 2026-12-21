package tests

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/domain/activityapp"
	"github.com/serhii12/keelson/app/domain/agentapp"
	"github.com/serhii12/keelson/app/domain/authapp"
	"github.com/serhii12/keelson/app/domain/projectapp"
	"github.com/serhii12/keelson/app/domain/webhookapp"
	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/business/domain/memorybus"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/types/name"
	"github.com/serhii12/keelson/foundation/web"
)

const specPath = "../../../openapi.json"

type spec struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas   map[string]schema   `json:"schemas"`
		Responses map[string]response `json:"responses"`
	} `json:"components"`
}

type schema struct {
	Properties map[string]schema `json:"properties"`
	MaxLength  *int              `json:"maxLength"`
	MaxItems   *int              `json:"maxItems"`
	Maximum    *int              `json:"maximum"`
	Enum       []string          `json:"enum"`
}

type media struct {
	Example  json.RawMessage            `json:"example"`
	Examples map[string]json.RawMessage `json:"examples"`
}

func (m media) hasExample() bool { return len(m.Example) > 0 || len(m.Examples) > 0 }

type response struct {
	Ref     string           `json:"$ref"`
	Content map[string]media `json:"content"`
}

type documented struct {
	Summary     string `json:"summary"`
	Description string `json:"description"`
	RequestBody *struct {
		Content map[string]media `json:"content"`
	} `json:"requestBody"`
	Responses map[string]response `json:"responses"`
}

type operation struct {
	Parameters []struct {
		Name   string `json:"name"`
		Schema schema `json:"schema"`
	} `json:"parameters"`
}

var httpMethods = []string{"get", "put", "post", "delete", "patch", "head", "options"}

func loadSpec(t *testing.T) spec {
	t.Helper()
	data, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	var s spec
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	return s
}

func jsonFields(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	var out []string
	for f := range typ.Fields() {
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == "" || tag == "-" {
			t.Fatalf("%s.%s has no json name", typ, f.Name)
		}
		out = append(out, tag)
	}
	slices.Sort(out)
	return out
}

func Test_OpenAPI(t *testing.T) {
	t.Parallel()
	s := loadSpec(t)

	t.Run("routes-match", func(t *testing.T) {
		t.Parallel()
		env := apitest.New(t)

		inventory := map[string]bool{}
		for _, rt := range env.App.Routes() {
			if rt.Method != "" {
				inventory[strings.ToLower(rt.Method)+" "+rt.Path] = true
			}
		}

		documented := map[string]bool{}
		for path, item := range s.Paths {
			for method := range item {
				if slices.Contains(httpMethods, method) {
					documented[method+" "+path] = true
				}
			}
		}

		for k := range inventory {
			if !documented[k] {
				t.Errorf("route %q is missing from the spec", k)
			}
		}
		for k := range documented {
			if !inventory[k] {
				t.Errorf("spec operation %q has no route", k)
			}
		}
	})

	t.Run("schemas-match", func(t *testing.T) {
		t.Parallel()
		types := map[string]reflect.Type{
			"Project":          reflect.TypeFor[projectapp.Project](),
			"ProjectPage":      reflect.TypeFor[projectapp.ProjectPage](),
			"NewProject":       reflect.TypeFor[projectapp.NewProject](),
			"UpdateProject":    reflect.TypeFor[projectapp.UpdateProject](),
			"Me":               reflect.TypeFor[authapp.Me](),
			"Membership":       reflect.TypeFor[authapp.Membership](),
			"SwitchTenant":     reflect.TypeFor[authapp.SwitchTenant](),
			"Problem":          reflect.TypeFor[web.Problem](),
			"FieldError":       reflect.TypeFor[web.FieldError](),
			"AgentRun":         reflect.TypeFor[agentapp.AgentRun](),
			"AgentRunPage":     reflect.TypeFor[agentapp.AgentRunPage](),
			"AgentRunDetail":   reflect.TypeFor[agentapp.AgentRunDetail](),
			"AgentStep":        reflect.TypeFor[agentapp.Step](),
			"AgentApproval":    reflect.TypeFor[agentapp.Approval](),
			"AgentUsage":       reflect.TypeFor[agentapp.Usage](),
			"NewAgentRun":      reflect.TypeFor[agentapp.NewAgentRun](),
			"AgentRunContext":  reflect.TypeFor[agentapp.RunContext](),
			"MemoryNote":       reflect.TypeFor[agentapp.MemoryNote](),
			"MemoryPage":       reflect.TypeFor[agentapp.MemoryPage](),
			"MemoryValue":      reflect.TypeFor[agentapp.MemoryValue](),
			"Activity":         reflect.TypeFor[activityapp.Activity](),
			"ActivityPage":     reflect.TypeFor[activityapp.ActivityPage](),
			"ApprovalDecision": reflect.TypeFor[agentapp.Decision](),
			"AgentRisk":        reflect.TypeFor[agentapp.Risk](),
			"RunRating":        reflect.TypeFor[agentapp.RunRating](),
			"AgentFeedback":    reflect.TypeFor[agentapp.Feedback](),

			"WebhookSubscription":        reflect.TypeFor[webhookapp.Subscription](),
			"CreatedWebhookSubscription": reflect.TypeFor[webhookapp.CreatedSubscription](),
			"WebhookSubscriptionPage":    reflect.TypeFor[webhookapp.SubscriptionPage](),
			"NewWebhookSubscription":     reflect.TypeFor[webhookapp.NewSubscription](),
		}
		for name, typ := range types {
			sc, ok := s.Components.Schemas[name]
			if !ok {
				t.Errorf("schema %s is missing", name)
				continue
			}
			var got []string
			for p := range sc.Properties {
				got = append(got, p)
			}
			slices.Sort(got)
			if want := jsonFields(t, typ); !slices.Equal(got, want) {
				t.Errorf("schema %s properties = %v, Go fields = %v", name, got, want)
			}
		}
	})

	t.Run("operations-documented", func(t *testing.T) {
		t.Parallel()
		for path, item := range s.Paths {
			for method, raw := range item {
				if !slices.Contains(httpMethods, method) {
					continue
				}
				name := method + " " + path
				var op documented
				if err := json.Unmarshal(raw, &op); err != nil {
					t.Fatal(err)
				}
				if op.Summary == "" || op.Description == "" {
					t.Errorf("%s needs a summary and a description", name)
				}
				if op.RequestBody != nil {
					for mt, m := range op.RequestBody.Content {
						if !m.hasExample() {
							t.Errorf("%s request %s needs an example", name, mt)
						}
					}
				}
				examples := 0
				for code, r := range op.Responses {
					if ref, ok := strings.CutPrefix(r.Ref, "#/components/responses/"); ok {
						r = s.Components.Responses[ref]
					}
					for mt, m := range r.Content {
						if !m.hasExample() {
							t.Errorf("%s response %s %s needs an example", name, code, mt)
							continue
						}
						examples++
					}
				}
				if examples == 0 {
					t.Errorf("%s needs at least one response example", name)
				}
			}
		}
	})

	t.Run("problem-codes-documented", func(t *testing.T) {
		t.Parallel()
		got := slices.Sorted(slices.Values(s.Components.Schemas["Problem"].Properties["code"].Enum))
		if want := web.ProblemCodes(); !slices.Equal(got, want) {
			t.Errorf("Problem.code enum = %v, codes the server sends = %v", got, want)
		}
	})

	t.Run("limits-match", func(t *testing.T) {
		t.Parallel()
		check := func(what string, got *int, want int) {
			t.Helper()
			if got == nil || *got != want {
				t.Errorf("%s: spec = %v, code = %d", what, got, want)
			}
		}

		for _, n := range []string{"RunRating", "AgentFeedback"} {
			check(n+".corrected_output maxLength", s.Components.Schemas[n].Properties["corrected_output"].MaxLength, agentapp.MaxCorrection)
		}

		for _, n := range []string{"AgentRun", "AgentRunDetail", "NewAgentRun"} {
			check(n+".input maxLength", s.Components.Schemas[n].Properties["input"].MaxLength, agentapp.MaxInput)
		}
		runCtx := s.Components.Schemas["AgentRunContext"].Properties
		check("AgentRunContext.q maxLength", runCtx["q"].MaxLength, agentapp.MaxContextQuery)
		check("AgentRunContext.selected_ids maxItems", runCtx["selected_ids"].MaxItems, agentapp.MaxContextSelected)
		for _, n := range []string{"MemoryNote", "MemoryValue"} {
			check(n+".value maxLength", s.Components.Schemas[n].Properties["value"].MaxLength, memorybus.MaxValue)
		}

		for _, n := range []string{"Project", "NewProject", "UpdateProject"} {
			props := s.Components.Schemas[n].Properties
			check(n+".name maxLength", props["name"].MaxLength, name.MaxLen)
			check(n+".description maxLength", props["description"].MaxLength, projectapp.MaxDescription)
		}

		var list operation
		if err := json.Unmarshal(s.Paths["/api/v1/projects"]["get"], &list); err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, p := range list.Parameters {
			found[p.Name] = true
			switch p.Name {
			case "limit":
				check("limit maximum", p.Schema.Maximum, page.MaxLimit)
			case "q":
				check("q maxLength", p.Schema.MaxLength, name.MaxLen)
			}
		}
		for _, n := range []string{"limit", "q"} {
			if !found[n] {
				t.Errorf("query parameter %s is missing", n)
			}
		}
	})
}
