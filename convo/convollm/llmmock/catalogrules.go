package llmmock

import (
	"sort"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convospec"
)

// WithCatalogRules supplies interpretation rules declared by the extensions
// themselves, instead of this package holding a grammar per extension.
//
// Collect them from a composed registry (convoruntime.Registry.Rules /
// .RuleFuncs) so the interpreter covers exactly what the host registered.
// Rules are still filtered by the actions present in the request, so an
// extension-specific bot can never produce an out-of-scope action.
func WithCatalogRules(rules []convospec.Rule, ruleFuncs []convospec.RuleFunc) Option {
	return func(c *Client) {
		c.catalogRules = append(c.catalogRules, rules...)
		c.catalogRuleFuncs = append(c.catalogRuleFuncs, ruleFuncs...)
	}
}

// WithScopedCatalogRules supplies rules that need to know which actions are on
// offer — a bare item name means "add to the shopping list" only when Listus is
// the sole extension listening.
func WithScopedCatalogRules(scoped []convospec.ScopedRuleFunc) Option {
	return func(c *Client) {
		c.catalogScopedRules = append(c.catalogScopedRules, scoped...)
	}
}

// matchCatalogRules runs the extension-declared interpretation for one message.
//
// Imperative RuleFuncs run first: they exist precisely for the cases a
// declarative rule cannot express (several calls from one message, relative
// dates, conditional targets), so a declarative rule must not pre-empt them.
// Declarative rules then run in descending Priority, declaration order breaking
// ties, so a specific phrasing can be made to beat a general one.
//
// A rule whose action is absent from the request is skipped, and a rule whose
// captures cannot be typed against that action's declaration does not match —
// so a mistyped capture falls through to a lower-priority rule or to clarify
// rather than emitting a malformed call.
func (c *Client) matchCatalogRules(text string, request convollm.Request) (convollm.Response, bool) {
	// Catalog-declared patterns are written against convospec.NormalizeText,
	// which strips chat punctuation ("Push-ups: 20" -> "push-ups 20") while
	// preserving decimal separators. This package's own Normalize only
	// lower-cases and collapses whitespace, so matching declared rules against
	// that form left the punctuation in and silently failed every rule.
	text = convospec.NormalizeText(text)

	defs := make(map[string]convospec.ActionDef, len(request.Actions))
	for _, def := range request.Actions {
		defs[def.ID] = def
	}

	for _, ruleFunc := range c.catalogRuleFuncs {
		calls, matched := ruleFunc(text, c.now())
		if !matched || len(calls) == 0 {
			continue
		}
		// Every call a func emits must be in scope, or the whole match is
		// discarded — emitting only the in-scope half would silently drop part
		// of what the user asked for.
		toolCalls := make([]convollm.ToolCall, 0, len(calls))
		inScope := true
		for _, call := range calls {
			if _, ok := defs[call.ActionID]; !ok {
				inScope = false
				break
			}
			toolCalls = append(toolCalls, convollm.ToolCall{ActionID: call.ActionID, Args: call.Args})
		}
		if inScope {
			return convollm.Response{Calls: toolCalls}, true
		}
	}

	// Scope-dependent rules run LAST: they are catch-alls by nature ("a bare
	// noun is a shopping item"), so any specific rule must get first refusal.

	ordered := make([]convospec.Rule, len(c.catalogRules))
	copy(ordered, c.catalogRules)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Priority > ordered[j].Priority })

	for _, rule := range ordered {
		def, ok := defs[rule.ActionID]
		if !ok {
			continue // out of scope for this request
		}
		args, matched := rule.Match(text, def)
		if !matched {
			continue
		}
		return convollm.Response{Calls: []convollm.ToolCall{{ActionID: rule.ActionID, Args: args}}}, true
	}

	availableIDs := make([]string, 0, len(request.Actions))
	for _, def := range request.Actions {
		availableIDs = append(availableIDs, def.ID)
	}
	for _, scoped := range c.catalogScopedRules {
		calls, matched := scoped(text, c.now(), availableIDs)
		if !matched || len(calls) == 0 {
			continue
		}
		toolCalls := make([]convollm.ToolCall, 0, len(calls))
		inScope := true
		for _, call := range calls {
			if _, ok := defs[call.ActionID]; !ok {
				inScope = false
				break
			}
			toolCalls = append(toolCalls, convollm.ToolCall{ActionID: call.ActionID, Args: call.Args})
		}
		if inScope {
			return convollm.Response{Calls: toolCalls}, true
		}
	}
	return convollm.Response{}, false
}
