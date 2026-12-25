package convoruntime

import (
	"context"
	"fmt"

	"github.com/sneat-co/sneat-go-core/convo/convomodel"
	"github.com/sneat-co/sneat-go-core/convospec"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

// ContextWithUser is the runtime context supplied to conversational actions.
// Extension packages should use this alias instead of importing the persistence
// facade package directly.
type ContextWithUser = facade.ContextWithUser

// NewContextWithUserID creates an action context for hosts and tests that only
// have a user ID. It keeps the facade dependency at the runtime boundary.
func NewContextWithUserID(ctx context.Context, userID string) ContextWithUser {
	return facade.NewContextWithUserID(ctx, userID)
}

// ExecuteFunc performs a typed action by calling application facades.
// It must never access DALgo directly.
type ExecuteFunc func(ctx facade.ContextWithUser, spaceID coretypes.SpaceID, args map[string]any) (convomodel.ActionResult, error)

// ResolveFunc optionally resolves entity references in the arguments
// (e.g. contact name → contactID) BEFORE confirmation staging or execution,
// and returns a human-readable description of what the action will do
// (used as the confirmation prompt). It performs reads via facades only.
type ResolveFunc func(ctx facade.ContextWithUser, spaceID coretypes.SpaceID, args map[string]any) (resolved map[string]any, describe string, err error)

// NeutralActionFunc is the extension-safe action seam. It prevents extension
// catalogs from coupling to Sneat-Go facade/coretypes just to satisfy runtime
// callback signatures.
type NeutralActionFunc func(ctx context.Context, userID, spaceID string, args map[string]any) (convomodel.ActionResult, error)
type NeutralResolveFunc func(ctx context.Context, userID, spaceID string, args map[string]any) (map[string]any, string, error)

// BoundAction couples an action definition with its behaviour.
type BoundAction struct {
	Def            convospec.ActionDef
	Resolve        ResolveFunc // optional
	Execute        ExecuteFunc // required
	NeutralResolve NeutralResolveFunc
	NeutralExecute NeutralActionFunc
}

// Catalog is the set of conversational capabilities contributed by one
// extension (spec + behaviour).
type Catalog struct {
	ID          string
	Title       string
	PromptHints []string
	// Triggers is the lowercase vocabulary this extension is listening for.
	// It is a routing input only — see convospec.Catalog.Triggers. Leaving it
	// empty is legal and means this catalog never narrows the action set.
	Triggers []string
	Actions  []BoundAction

	// Rules and RuleFuncs are the extension's own deterministic interpretation,
	// used by the mock LLM client so tests do not depend on a cloud model.
	// They live here rather than on convospec.Catalog because that type is the
	// specification's JSON wire format and neither a compiled regexp nor a func
	// can be serialized. Attach them with WithRules.
	Rules       []convospec.Rule
	RuleFuncs   []convospec.RuleFunc
	ScopedRules []convospec.ScopedRuleFunc
}

// Spec returns the data-only view of the catalog.
func (c Catalog) Spec() convospec.Catalog {
	spec := convospec.Catalog{
		ID:          c.ID,
		Title:       c.Title,
		PromptHints: c.PromptHints,
		Triggers:    c.Triggers,
		Actions:     make([]convospec.ActionDef, 0, len(c.Actions)),
	}
	for _, a := range c.Actions {
		spec.Actions = append(spec.Actions, a.Def)
	}
	return spec
}

// Validate returns an error if the catalog is not correctly defined.
func (c Catalog) Validate() error {
	if c.ID == "" {
		return fmt.Errorf("catalog ID is required")
	}
	for _, a := range c.Actions {
		if a.Def.ID == "" {
			return fmt.Errorf("catalog %s has an action without ID", c.ID)
		}
		if a.Execute == nil && a.NeutralExecute == nil {
			return fmt.Errorf("action %s has no Execute func", a.Def.ID)
		}
	}
	return nil
}
