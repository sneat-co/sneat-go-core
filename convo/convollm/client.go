// Package convollm abstracts the cloud LLM used by the conversational
// runtime. The runtime depends only on the Client interface; implementations
// live in subpackages (llmmock now, an Anthropic client once API keys are
// provisioned — see listus/backend/movius/aiclient for the env conventions).
package convollm

import (
	"context"

	"github.com/sneat-co/sneat-go-core/convospec"
)

// Role of a conversation message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one turn of conversation context.
type Message struct {
	Role Role   `json:"role"`
	Text string `json:"text"`
}

// Request asks the LLM to interpret the latest user message given the
// system prompt and the typed actions available in the current scope.
type Request struct {
	System   string                `json:"system"`
	Messages []Message             `json:"messages"`
	Actions  []convospec.ActionDef `json:"actions"`
}

// ToolCall is a typed action invocation produced by the LLM.
type ToolCall struct {
	ActionID string         `json:"actionID"`
	Args     map[string]any `json:"args,omitempty"`
}

// Response is the LLM output: free text, typed action calls, or both.
type Response struct {
	Text  string     `json:"text,omitempty"`
	Calls []ToolCall `json:"calls,omitempty"`
}

// Client is a provider-agnostic LLM client.
type Client interface {
	Complete(ctx context.Context, request Request) (Response, error)
}
