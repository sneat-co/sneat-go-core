package llmanthropic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convospec"
)

func TestToolNameEncoding(t *testing.T) {
	for _, id := range []string{"lists.add_items", "clarify", "calendar.create_event"} {
		name := actionIDToToolName(id)
		if strings.Contains(name, ".") {
			t.Errorf("tool name %q must not contain dots", name)
		}
		if got := toolNameToActionID(name); got != id {
			t.Errorf("round trip: want %q, got %q", id, got)
		}
	}
}

func TestBuildTools(t *testing.T) {
	tools := buildTools([]convospec.ActionDef{{
		ID:      "lists.add_items",
		Summary: "Add items to a list",
		Args: []convospec.ArgDef{
			{Name: "items", Type: convospec.ArgTypeStringSlice, Required: true, Description: "Item titles"},
			{Name: "listID", Type: convospec.ArgTypeString, Enum: []string{"a", "b"}},
			{Name: "count", Type: convospec.ArgTypeInt},
			{Name: "isDone", Type: convospec.ArgTypeBool},
		},
	}})
	if len(tools) != 1 {
		t.Fatalf("want 1 tool, got %d", len(tools))
	}
	tool := tools[0].OfTool
	if tool.Name != "lists__add_items" {
		t.Errorf("tool name: %q", tool.Name)
	}
	properties := tool.InputSchema.Properties.(map[string]any)
	if properties["items"].(map[string]any)["type"] != "array" {
		t.Errorf("items property: %#v", properties["items"])
	}
	if properties["count"].(map[string]any)["type"] != "integer" {
		t.Errorf("count property: %#v", properties["count"])
	}
	if enum := properties["listID"].(map[string]any)["enum"].([]string); len(enum) != 2 {
		t.Errorf("listID enum: %#v", enum)
	}
	if required := tool.InputSchema.Required; len(required) != 1 || required[0] != "items" {
		t.Errorf("required: %#v", required)
	}
}

func TestNewClientFromEnv_requiresKey(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	if _, err := NewClientFromEnv(); err == nil {
		t.Fatal("expected error when API key is missing")
	}
}

func TestNewClientFromEnv_models(t *testing.T) {
	t.Setenv(EnvAPIKey, "test-key")
	t.Setenv(EnvModel, "")
	c1, err := NewClientFromEnv()
	if err != nil || c1.model != DefaultModel {
		t.Fatalf("expected DefaultModel, got %v (err: %v)", c1, err)
	}

	t.Setenv(EnvModel, "claude-custom")
	c2, err := NewClientFromEnv()
	if err != nil || c2.model != "claude-custom" {
		t.Fatalf("expected claude-custom, got %v (err: %v)", c2, err)
	}
}

func TestBuildTools_descriptionFallback(t *testing.T) {
	tools := buildTools([]convospec.ActionDef{
		{ID: "test.action", Summary: "Action summary"},
	})
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}
	if tools[0].OfTool.Description.Value != "Action summary" {
		t.Fatalf("expected fallback to Summary, got %q", tools[0].OfTool.Description.Value)
	}
}

func TestComplete_AllCases(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		request    convollm.Request
		wantErr    string
		wantText   string
		wantCalls  int
	}{
		{
			name:       "api error",
			statusCode: 500,
			body:       `{"type":"error","error":{"type":"api_error","message":"internal error"}}`,
			request: convollm.Request{
				Messages: []convollm.Message{{Role: convollm.RoleUser, Text: "hi"}},
			},
			wantErr: "anthropic API call failed",
		},
		{
			name:       "refusal",
			statusCode: 200,
			body: `{
				"id": "msg_1",
				"type": "message",
				"role": "assistant",
				"model": "claude-haiku-4-5",
				"content": [],
				"stop_reason": "refusal",
				"usage": {"input_tokens": 1, "output_tokens": 1}
			}`,
			request: convollm.Request{
				Messages: []convollm.Message{{Role: convollm.RoleUser, Text: "hi"}},
			},
			wantText: "Sorry, I can't help with that request.",
		},
		{
			name:       "text and tool use with assistant message",
			statusCode: 200,
			body: `{
				"id": "msg_2",
				"type": "message",
				"role": "assistant",
				"model": "claude-haiku-4-5",
				"content": [
					{"type": "text", "text": "Here is what I found:"},
					{"type": "tool_use", "id": "t1", "name": "lists__add_items", "input": {"items": ["apple"]}}
				],
				"stop_reason": "tool_use",
				"usage": {"input_tokens": 1, "output_tokens": 1}
			}`,
			request: convollm.Request{
				System: "You are a helpful bot",
				Messages: []convollm.Message{
					{Role: convollm.RoleUser, Text: "add apple"},
					{Role: convollm.RoleAssistant, Text: "adding apple"},
				},
				Actions: []convospec.ActionDef{
					{ID: "lists.add_items", Summary: "add items"},
				},
			},
			wantText:  "Here is what I found:",
			wantCalls: 1,
		},
		{
			name:       "tool use with null input",
			statusCode: 200,
			body: `{
				"id": "msg_3",
				"type": "message",
				"role": "assistant",
				"model": "claude-haiku-4-5",
				"content": [
					{"type": "tool_use", "id": "t2", "name": "lists__clear", "input": null}
				],
				"stop_reason": "tool_use",
				"usage": {"input_tokens": 1, "output_tokens": 1}
			}`,
			request: convollm.Request{
				Messages: []convollm.Message{{Role: convollm.RoleUser, Text: "clear"}},
			},
			wantCalls: 1,
		},
		{
			name:       "tool use with invalid json input",
			statusCode: 200,
			body: `{
				"id": "msg_4",
				"type": "message",
				"role": "assistant",
				"model": "claude-haiku-4-5",
				"content": [
					{"type": "tool_use", "id": "t3", "name": "lists__add", "input": "not an object"}
				],
				"stop_reason": "tool_use",
				"usage": {"input_tokens": 1, "output_tokens": 1}
			}`,
			request: convollm.Request{
				Messages: []convollm.Message{{Role: convollm.RoleUser, Text: "add"}},
			},
			wantErr: "failed to parse tool input for lists__add",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			client := &Client{
				api: anthropic.NewClient(
					option.WithAPIKey("test-key"),
					option.WithBaseURL(server.URL),
				),
				model: DefaultModel,
			}

			resp, err := client.Complete(context.Background(), tt.request)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantText != "" && resp.Text != tt.wantText {
				t.Fatalf("got text %q, want %q", resp.Text, tt.wantText)
			}
			if len(resp.Calls) != tt.wantCalls {
				t.Fatalf("got %d calls, want %d", len(resp.Calls), tt.wantCalls)
			}
		})
	}
}

// TestLive_toolCall exercises the real Anthropic API; it is skipped unless
// ANTHROPIC_API_KEY is set (and LLMANTHROPIC_LIVE_TEST=1 to avoid burning
// tokens on every local run).
func TestLive_toolCall(t *testing.T) {
	if os.Getenv(EnvAPIKey) == "" || os.Getenv("LLMANTHROPIC_LIVE_TEST") != "1" {
		t.Skip("set ANTHROPIC_API_KEY and LLMANTHROPIC_LIVE_TEST=1 to run")
	}
	client, err := NewClientFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	response, err := client.Complete(ctx, convollm.Request{
		System: "You translate user messages into typed actions. Use the tools; never guess.",
		Messages: []convollm.Message{
			{Role: convollm.RoleUser, Text: "buy milk and bread"},
		},
		Actions: []convospec.ActionDef{
			{
				ID:      "lists.add_items",
				Summary: "Add items to a shopping list",
				Args: []convospec.ArgDef{
					{Name: "items", Type: convospec.ArgTypeStringSlice, Required: true, Description: "Item titles to add"},
				},
			},
			{
				ID:      "clarify",
				Summary: "Ask the user a clarifying question",
				Args: []convospec.ArgDef{
					{Name: "question", Type: convospec.ArgTypeString, Required: true},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Calls) == 0 {
		t.Fatalf("expected a tool call, got text only: %q", response.Text)
	}
	if response.Calls[0].ActionID != "lists.add_items" {
		t.Errorf("action: %q", response.Calls[0].ActionID)
	}
	items, _ := response.Calls[0].Args["items"].([]any)
	if len(items) != 2 {
		t.Errorf("items: %#v", response.Calls[0].Args["items"])
	}
	t.Logf("live response: %+v", response)
}
