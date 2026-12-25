// Package llmmock is a deterministic convollm.Client used until cloud LLM
// API keys are provisioned, and by tests forever after. It has two layers:
//
//  1. Script: exact-match (normalized) user text → canned Response, loaded
//     from fixtures; used by tests to pin down runtime behaviour.
//  2. Catalog rules: the deterministic interpretation an extension declares
//     alongside its own action catalog (convospec.Rule / convospec.RuleFunc /
//     convospec.ScopedRuleFunc), supplied by the host via WithCatalogRules and
//     WithScopedCatalogRules — see catalogrules.go. This is how a catalog's
//     own vocabulary ("buy milk", "add Jane to contacts", "meet Sarah
//     tomorrow at 15:00", ...) reaches the mock without this package knowing
//     that vocabulary itself. Every extension's grammar — including listus,
//     the last one migrated — lives beside its own action catalog; this
//     package holds none of it. See convo/README.md.
//
// Catalog rules only fire for actions present in the request scope, so an
// extension-specific bot (e.g. ListusBot) never produces out-of-scope actions.
package llmmock

import (
	"context"
	"strings"
	"time"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convospec"
)

// Client is a deterministic mock implementation of convollm.Client.
type Client struct {
	script map[string]convollm.Response
	now    func() time.Time

	// catalogRules / catalogRuleFuncs / catalogScopedRules are supplied by the
	// extensions themselves, via WithCatalogRules / WithScopedCatalogRules —
	// this package holds no grammar of its own.
	catalogRules     []convospec.Rule
	catalogRuleFuncs []convospec.RuleFunc

	catalogScopedRules []convospec.ScopedRuleFunc
}

var _ convollm.Client = (*Client)(nil)

// Option configures the mock client.
type Option func(*Client)

// WithScript adds exact-match responses keyed by normalized user text
// (lower-cased, trimmed, inner whitespace collapsed).
func WithScript(script map[string]convollm.Response) Option {
	return func(c *Client) {
		for k, v := range script {
			c.script[Normalize(k)] = v
		}
	}
}

// WithNow overrides the clock used to resolve relative dates ("tomorrow").
func WithNow(now func() time.Time) Option {
	return func(c *Client) {
		c.now = now
	}
}

// NewClient creates a mock LLM client.
func NewClient(options ...Option) *Client {
	c := &Client{
		script: make(map[string]convollm.Response),
		now:    time.Now,
	}
	for _, o := range options {
		o(c)
	}
	return c
}

// Complete implements convollm.Client.
func (c *Client) Complete(_ context.Context, request convollm.Request) (convollm.Response, error) {
	if len(request.Messages) == 0 {
		return convollm.Response{Text: "How can I help you?"}, nil
	}
	text := Normalize(request.Messages[len(request.Messages)-1].Text)
	if response, ok := c.script[text]; ok {
		return response, nil
	}
	// Every catalog's grammar lives beside its own action declarations and
	// reaches the mock only through what the host composed into it.
	if response, ok := c.matchCatalogRules(text, request); ok {
		return response, nil
	}
	return convollm.Response{
		Calls: []convollm.ToolCall{{
			ActionID: "clarify",
			Args:     map[string]any{"question": "Sorry, I did not understand that. Could you rephrase?"},
		}},
	}, nil
}

// Normalize lower-cases, trims and collapses whitespace.
func Normalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}
