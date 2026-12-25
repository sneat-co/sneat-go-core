package convoruntime

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"sort"

	"github.com/sneat-co/sneat-go-core/convospec"
)

// Registry holds the conversational catalogs a host has composed, keyed by
// catalog ID and preserving registration order (which is prompt order).
//
// It replaces the hardcoded catalog slice hosts used to pass around: a host
// registers what it hosts, and the registry — not the host's source code — is
// what answers "which extensions are registered, and what is each listening
// for".
type Registry struct {
	catalogs []Catalog
	byID     map[string]Catalog
}

// NewRegistry builds a registry from catalogs. Registration order defines
// prompt order. It fails on an invalid catalog or a duplicate catalog ID rather
// than letting one extension silently shadow another.
func NewRegistry(catalogs ...Catalog) (*Registry, error) {
	r := &Registry{byID: make(map[string]Catalog, len(catalogs))}
	for _, c := range catalogs {
		if err := r.Register(c); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Register adds one catalog. Two catalogs claiming the same ID is a
// composition error, not a last-one-wins.
func (r *Registry) Register(c Catalog) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if r.byID == nil {
		r.byID = make(map[string]Catalog, 1)
	}
	if _, exists := r.byID[c.ID]; exists {
		return fmt.Errorf("duplicate catalog ID %q", c.ID)
	}
	r.byID[c.ID] = c
	r.catalogs = append(r.catalogs, c)
	return nil
}

// Catalogs returns the catalogs selected by scope (all when scope is empty),
// preserving registration order. IDs in scope that are not registered are
// ignored — scope comes from client identity and may name a catalog this host
// does not compose.
func (r *Registry) Catalogs(scope []string) []Catalog {
	if r == nil {
		return nil
	}
	if len(scope) == 0 {
		return r.catalogs
	}
	inScope := make(map[string]bool, len(scope))
	for _, id := range scope {
		inScope[id] = true
	}
	selected := make([]Catalog, 0, len(scope))
	for _, c := range r.catalogs {
		if inScope[c.ID] {
			selected = append(selected, c)
		}
	}
	return selected
}

// IDs returns every registered catalog ID in registration order.
func (r *Registry) IDs() []string {
	if r == nil {
		return nil
	}
	ids := make([]string, 0, len(r.catalogs))
	for _, c := range r.catalogs {
		ids = append(ids, c.ID)
	}
	return ids
}

// CatalogDescription is the introspectable summary of one registered catalog:
// what it is, what it is listening for, and what it can do.
type CatalogDescription struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Triggers  []string `json:"triggers,omitempty"`
	ActionIDs []string `json:"actionIDs"`
}

// Describe reports the catalogs in scope together with the trigger vocabulary
// each one declared, so a host, CLI or test can answer "what is registered and
// what is it looking for" without reading composition source.
func (r *Registry) Describe(scope []string) []CatalogDescription {
	catalogs := r.Catalogs(scope)
	descriptions := make([]CatalogDescription, 0, len(catalogs))
	for _, c := range catalogs {
		actionIDs := make([]string, 0, len(c.Actions))
		for _, a := range c.Actions {
			actionIDs = append(actionIDs, a.Def.ID)
		}
		descriptions = append(descriptions, CatalogDescription{
			ID:        c.ID,
			Title:     c.Title,
			Triggers:  c.Triggers,
			ActionIDs: actionIDs,
		})
	}
	return descriptions
}

// SpecJSON returns the action specification of every catalog in scope as
// indented JSON — the same data a model is given, so it can be inspected,
// diffed in review, or fed to an MCP/tool-definition generator.
func (r *Registry) SpecJSON(scope []string) ([]byte, error) {
	catalogs := r.Catalogs(scope)
	specs := make([]convospec.Catalog, 0, len(catalogs))
	for _, c := range catalogs {
		specs = append(specs, c.Spec())
	}
	return json.Marshal(specs, jsonv1.DefaultOptionsV1(), jsontext.WithIndent("  "))
}

// Handler is the behaviour a host binds to one declared action. Execute is
// required; Resolve is optional and runs first to resolve entity references and
// describe what the action will do.
type Handler struct {
	Execute NeutralActionFunc
	Resolve NeutralResolveFunc
}

// Bind couples a data-only capability declaration — the convospec.Catalog an
// extension publishes from its contract lib — with the handlers a host provides
// for it, keyed by action ID.
//
// This is the seam that makes the declaration authoritative. It fails when the
// two sides disagree in either direction:
//
//   - a declared action with no handler would otherwise be advertised to the
//     model and only fail when a user's message finally reached it;
//   - a handler for an undeclared action is dead code, and usually a rename
//     that was applied on one side of the boundary and not the other.
//
// Both are composition errors, caught at construction.
func Bind(declaration convospec.Catalog, handlers map[string]Handler) (Catalog, error) {
	catalog := Catalog{
		ID:          declaration.ID,
		Title:       declaration.Title,
		PromptHints: declaration.PromptHints,
		Triggers:    declaration.Triggers,
		Actions:     make([]BoundAction, 0, len(declaration.Actions)),
	}
	if catalog.ID == "" {
		return Catalog{}, fmt.Errorf("catalog declaration is missing an ID")
	}
	declared := make(map[string]bool, len(declaration.Actions))
	for _, def := range declaration.Actions {
		if def.ID == "" {
			return Catalog{}, fmt.Errorf("catalog %s declares an action without an ID", catalog.ID)
		}
		if declared[def.ID] {
			return Catalog{}, fmt.Errorf("catalog %s declares action %s twice", catalog.ID, def.ID)
		}
		declared[def.ID] = true
		handler, ok := handlers[def.ID]
		if !ok || handler.Execute == nil {
			return Catalog{}, fmt.Errorf("catalog %s declares action %s but binds no handler for it", catalog.ID, def.ID)
		}
		catalog.Actions = append(catalog.Actions, BoundAction{
			Def:            def,
			NeutralExecute: handler.Execute,
			NeutralResolve: handler.Resolve,
		})
	}
	// Sorted so the message is stable when several handlers are unmatched.
	var unmatched []string
	for actionID := range handlers {
		if !declared[actionID] {
			unmatched = append(unmatched, actionID)
		}
	}
	if len(unmatched) > 0 {
		sort.Strings(unmatched)
		return Catalog{}, fmt.Errorf("catalog %s binds handler(s) for undeclared action(s) %v", catalog.ID, unmatched)
	}
	return catalog, nil
}

// MustBind is Bind for package-level catalog constructors, where a mismatch
// between an extension's declaration and this host's bindings is a programmer
// error that must stop the process rather than degrade the conversation.
func MustBind(declaration convospec.Catalog, handlers map[string]Handler) Catalog {
	catalog, err := Bind(declaration, handlers)
	if err != nil {
		panic(err)
	}
	return catalog
}

// WithScopedRules attaches interpretations that need to know which actions are
// on offer — see convospec.ScopedRuleFunc. They are a small minority; prefer
// WithRules.
func (c Catalog) WithScopedRules(scoped ...convospec.ScopedRuleFunc) Catalog {
	c.ScopedRules = append(append([]convospec.ScopedRuleFunc(nil), c.ScopedRules...), scoped...)
	return c
}

// WithRules attaches an extension's deterministic interpretation rules to the
// bound catalog, returning a copy.
//
// Rules are attached HERE rather than carried on convospec.Catalog because that
// type is the JSON wire format of the specification, and neither *regexp.Regexp
// nor a func is serializable. The declaration stays pure data; the rules ride
// alongside it in the host's composed catalog.
//
// Every declarative rule is validated against the declaration, so a rule naming
// a renamed action fails at construction instead of silently never matching.
func (c Catalog) WithRules(rules []convospec.Rule, ruleFuncs []convospec.RuleFunc) (Catalog, error) {
	if err := c.Spec().ValidateRules(rules); err != nil {
		return Catalog{}, err
	}
	c.Rules = rules
	c.RuleFuncs = ruleFuncs
	return c, nil
}

// MustWithRules is WithRules for package-level catalog constructors.
func (c Catalog) MustWithRules(rules []convospec.Rule, ruleFuncs []convospec.RuleFunc) Catalog {
	catalog, err := c.WithRules(rules, ruleFuncs)
	if err != nil {
		panic(err)
	}
	return catalog
}

// Rules collects the declarative rules of every catalog in scope, so a
// deterministic interpreter can be built from what the extensions declared
// rather than from a central grammar.
func (r *Registry) Rules(scope []string) []convospec.Rule {
	var rules []convospec.Rule
	for _, c := range r.Catalogs(scope) {
		rules = append(rules, c.Rules...)
	}
	return rules
}

// RuleFuncs collects the imperative rules of every catalog in scope.
func (r *Registry) RuleFuncs(scope []string) []convospec.RuleFunc {
	var funcs []convospec.RuleFunc
	for _, c := range r.Catalogs(scope) {
		funcs = append(funcs, c.RuleFuncs...)
	}
	return funcs
}

// ScopedRuleFuncs collects the scope-dependent rules of every catalog in scope.
func (r *Registry) ScopedRuleFuncs(scope []string) []convospec.ScopedRuleFunc {
	var funcs []convospec.ScopedRuleFunc
	for _, c := range r.Catalogs(scope) {
		funcs = append(funcs, c.ScopedRules...)
	}
	return funcs
}
