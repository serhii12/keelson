package action_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/serhii12/keelson/business/sdk/action"
)

type listItems struct {
	Limit  int    `json:"limit,omitzero" schema:"minimum=1,maximum=100"`
	Cursor string `json:"cursor,omitzero" schema:"maxLength=20"`
}

type item struct {
	N   int    `json:"n"`
	Pad string `json:"pad"`
}

type itemPage struct {
	Items      []item `json:"items"`
	NextCursor string `json:"next_cursor,omitzero"`
	HasMore    bool   `json:"has_more"`
}

// listFrom serves 50 items of about 100 tokens each, by an integer cursor.
func listFrom(_ context.Context, _ action.Caller, in listItems) (itemPage, error) {
	start, err := strconv.Atoi(in.Cursor)
	if err != nil {
		start = 0
	}
	var p itemPage
	for n := start; n < 50 && len(p.Items) < in.Limit; n++ {
		p.Items = append(p.Items, item{N: n, Pad: strings.Repeat("x", 400)})
	}
	if end := start + len(p.Items); end < 50 {
		p.NextCursor, p.HasMore = strconv.Itoa(end), true
	}
	return p, nil
}

func TestCallWithinCutsPagesOnItemBoundary(t *testing.T) {
	t.Parallel()
	c := action.Caller{Scopes: []string{"items:read", "items:write"}}
	reg, err := action.NewRegistry(
		&action.Action[listItems, itemPage]{
			Name: "list_items", Title: "List items", Description: "List items.",
			Class: action.Read, Risk: action.Risk{Stakes: action.Low, Reversible: true}, Scope: "items:read", Run: listFrom,
		},
		&action.Action[listItems, itemPage]{
			Name: "create_items", Title: "Create items", Description: "Create items.",
			Class: action.Create, Risk: action.Risk{Stakes: action.Low, Reversible: true}, Scope: "items:write", Run: listFrom,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := reg.Lookup("list_items")
	const budget = 2000

	data, truncated, err := list.CallWithin(t.Context(), c, jsontext.Value(`{"limit":50}`), budget)
	if err != nil {
		t.Fatal(err)
	}
	var first struct {
		itemPage
		Truncated bool `json:"truncated"`
	}
	if uerr := json.Unmarshal(data, &first); uerr != nil {
		t.Fatalf("a cut page must stay valid JSON: %v", uerr)
	}
	if !truncated || !first.Truncated || action.Tokens(data) > budget || len(first.Items) == 0 || len(first.Items) == 50 {
		t.Fatalf("want a page cut under %d tokens with truncated true, got %d items, %d tokens", budget, len(first.Items), action.Tokens(data))
	}

	data, _, err = list.CallWithin(t.Context(), c, jsontext.Value(`{"limit":50,"cursor":"`+first.NextCursor+`"}`), budget)
	if err != nil {
		t.Fatal(err)
	}
	var next itemPage
	if uerr := json.Unmarshal(data, &next); uerr != nil {
		t.Fatal(uerr)
	}
	if want := first.Items[len(first.Items)-1].N + 1; len(next.Items) == 0 || next.Items[0].N != want {
		t.Fatalf("next_cursor of a cut page must continue at item %d", want)
	}

	create, _ := reg.Lookup("create_items")
	_, _, err = create.CallWithin(t.Context(), c, jsontext.Value(`{"limit":50}`), budget)
	if ae, ok := errors.AsType[*action.Error](err); !ok || ae.Code != action.ResultTooLarge {
		t.Fatalf("a write must not run twice to fit the cap: want result_too_large, got %v", err)
	}
}

type auth struct {
	APIKey string `json:"api_key" schema:"maxLength=64"`
}

type connect struct {
	Auth auth `json:"auth"`
}

func TestRegistryRefusesSecretArgumentsAtAnyDepth(t *testing.T) {
	t.Parallel()
	_, err := action.NewRegistry(&action.Action[connect, item]{
		Name: "create_link", Title: "Create a link", Description: "Create a link.", Class: action.Create,
		Risk: action.Risk{Stakes: action.Low, Reversible: true}, Scope: "links:write",
		Run: func(context.Context, action.Caller, connect) (item, error) { return item{}, nil },
	})
	if err == nil || !strings.Contains(err.Error(), "auth.api_key") {
		t.Fatalf("a secret-like argument inside a nested object must stop the registry, got %v", err)
	}
}
