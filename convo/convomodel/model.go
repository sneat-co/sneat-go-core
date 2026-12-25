// Package convomodel defines the transport-independent request/response model
// of the Sneat conversational runtime. It must not depend on botsfw or on any
// extension facade.
package convomodel

import (
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/strongo/validation"
)

// Request is a single user turn handed to the runtime by a transport
// (Telegram bot profile, CLI, web chat, ...).
type Request struct {
	// UserID is the Sneat app user ID (not a platform user ID).
	UserID string `json:"userID"`

	// SpaceID is the space the conversation operates on.
	SpaceID coretypes.SpaceID `json:"spaceID"`

	// Text is the raw user message.
	Text string `json:"text"`

	// Scope lists the IDs of action catalogs available to this conversation.
	// It is derived from the client identity: extension-specific bots pass
	// only their own catalog (e.g. ["listus"] for ListusBot), SneatBot passes
	// all registered catalogs. Empty means all catalogs.
	Scope []string `json:"scope,omitempty"`

	// TimeZone is the user's IANA timezone (e.g. "Europe/Dublin") when known —
	// used to resolve relative dates like "tomorrow". Empty means unknown;
	// the runtime falls back to server time.
	TimeZone string `json:"timeZone,omitempty"`
}

// Validate returns an error if the request is not valid.
func (v Request) Validate() error {
	if v.UserID == "" {
		return validation.NewErrRequestIsMissingRequiredField("userID")
	}
	if v.SpaceID == "" {
		return validation.NewErrRequestIsMissingRequiredField("spaceID")
	}
	if v.Text == "" {
		return validation.NewErrRequestIsMissingRequiredField("text")
	}
	return nil
}

// ActionCall is a typed action produced by the LLM (or a mock) and validated
// by the runtime against the action specification before execution.
type ActionCall struct {
	ActionID string         `json:"actionID"`
	Args     map[string]any `json:"args,omitempty"`
}

// ActionResult describes the outcome of one executed action.
type ActionResult struct {
	ActionID string `json:"actionID"`
	// Summary is a short human-readable statement of what was done,
	// e.g. `Added "milk" to the Groceries list.`
	Summary string `json:"summary"`
	// Data optionally carries structured results (e.g. created record ID).
	Data any `json:"data,omitempty"`
}

// PendingAction is a confirmation-required action staged by the runtime.
// It is JSON-serializable so transports can persist it in their own
// conversation state (e.g. Telegram chat vars) between turns.
type PendingAction struct {
	// ID identifies this pending action within the conversation.
	ID string `json:"id"`
	// Call is the fully resolved action to execute upon confirmation.
	Call ActionCall `json:"call"`
	// Prompt is the question to ask the user, e.g. `Delete contact "John Smith"?`
	Prompt string `json:"prompt"`
}

// Clarification is a question the runtime needs answered before it can act.
type Clarification struct {
	Question string `json:"question"`
}

// Response is the runtime's reply to one user turn.
type Response struct {
	// ReplyText is plain text (no platform markup); transports apply their
	// own formatting/escaping.
	ReplyText string `json:"replyText"`

	// Executed lists actions that were performed for this turn.
	Executed []ActionResult `json:"executed,omitempty"`

	// Pending, if set, is a staged action awaiting user confirmation.
	// The transport renders it (e.g. Yes/Cancel inline buttons) and calls
	// Runtime.ResolvePending with the user's decision.
	Pending *PendingAction `json:"pending,omitempty"`

	// Clarification, if set, is a question the user should answer;
	// no state is staged for it in MVP.
	Clarification *Clarification `json:"clarification,omitempty"`
}
