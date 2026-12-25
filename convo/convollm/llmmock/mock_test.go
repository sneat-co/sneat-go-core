package llmmock

import (
	"context"
	"testing"
	"time"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convospec"
)

func complete(t *testing.T, client *Client, text string, actions []convospec.ActionDef) convollm.Response {
	t.Helper()
	response, err := client.Complete(context.Background(), convollm.Request{
		Messages: []convollm.Message{{Role: convollm.RoleUser, Text: text}},
		Actions:  actions,
	})
	if err != nil {
		t.Fatalf("Complete(%q): %v", text, err)
	}
	return response
}

func singleCall(t *testing.T, response convollm.Response, wantActionID string) convollm.ToolCall {
	t.Helper()
	if len(response.Calls) != 1 {
		t.Fatalf("want 1 call, got %d: %#v", len(response.Calls), response)
	}
	if response.Calls[0].ActionID != wantActionID {
		t.Fatalf("want action %s, got %s (args %v)", wantActionID, response.Calls[0].ActionID, response.Calls[0].Args)
	}
	return response.Calls[0]
}

func TestScript(t *testing.T) {
	client := NewClient(WithScript(map[string]convollm.Response{
		"Do The Thing": {Calls: []convollm.ToolCall{{ActionID: "custom.action"}}},
	}))
	singleCall(t, complete(t, client, "do the thing", nil), "custom.action")
}

func TestMockAdditionalCoverage(t *testing.T) {
	client := NewClient(WithScopedCatalogRules([]convospec.ScopedRuleFunc{
		func(text string, now time.Time, availableIDs []string) ([]convospec.ActionCall, bool) {
			return []convospec.ActionCall{{ActionID: "missing.action"}}, true
		},
	}))
	// 1. Empty messages
	resp, err := client.Complete(context.Background(), convollm.Request{})
	if err != nil || resp.Text != "How can I help you?" {
		t.Fatalf("expected 'How can I help you?', got: %#v, err: %v", resp, err)
	}

	// 2. Scoped rule matches action not in request.Actions (line 112 in catalogrules.go)
	resp, err = client.Complete(context.Background(), convollm.Request{
		Messages: []convollm.Message{{Role: convollm.RoleUser, Text: "trigger"}},
		Actions:  []convospec.ActionDef{{ID: "different.action"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Calls) != 1 || resp.Calls[0].ActionID != "clarify" {
		t.Fatalf("expected fallback clarify call, got: %#v", resp.Calls)
	}
}
