package convoruntime

import (
	"context"
	"strings"
	"testing"

	"github.com/sneat-co/sneat-go-core/convo/convomodel"
	"github.com/sneat-co/sneat-go-core/convospec"
)

func noopExecute(_ context.Context, _, _ string, _ map[string]any) (convomodel.ActionResult, error) {
	return convomodel.ActionResult{Summary: "ok"}, nil
}

func declaration(id string, actionIDs ...string) convospec.Catalog {
	c := convospec.Catalog{ID: id, Title: strings.ToUpper(id), Triggers: []string{id + "-word"}}
	for _, actionID := range actionIDs {
		c.Actions = append(c.Actions, convospec.ActionDef{ID: actionID, Extension: id})
	}
	return c
}

func handlers(actionIDs ...string) map[string]Handler {
	h := make(map[string]Handler, len(actionIDs))
	for _, actionID := range actionIDs {
		h[actionID] = Handler{Execute: noopExecute}
	}
	return h
}

// A declared action that the host forgot to bind must be caught at
// construction. Before Bind existed, such an action was advertised to the model
// and only failed when a user's message finally selected it.
func TestBind_declaredActionWithoutHandler(t *testing.T) {
	_, err := Bind(declaration("listus", "lists.add_items", "lists.view"), handlers("lists.add_items"))
	if err == nil {
		t.Fatal("expected an error for the unbound action")
	}
	if !strings.Contains(err.Error(), "lists.view") {
		t.Errorf("error should name the unbound action, got: %v", err)
	}
}

// A handler entry present but nil is the same failure as a missing entry.
func TestBind_nilExecuteIsUnbound(t *testing.T) {
	_, err := Bind(declaration("listus", "lists.view"), map[string]Handler{"lists.view": {}})
	if err == nil || !strings.Contains(err.Error(), "lists.view") {
		t.Fatalf("expected unbound-action error naming lists.view, got: %v", err)
	}
}

// A handler for an action nobody declares is dead code — usually a rename
// applied on one side of the contract boundary only.
func TestBind_handlerWithoutDeclaration(t *testing.T) {
	_, err := Bind(declaration("listus", "lists.add_items"), handlers("lists.add_items", "lists.remove_all"))
	if err == nil {
		t.Fatal("expected an error for the undeclared handler")
	}
	if !strings.Contains(err.Error(), "lists.remove_all") {
		t.Errorf("error should name the undeclared action, got: %v", err)
	}
}

func TestBind_carriesDeclarationThrough(t *testing.T) {
	decl := declaration("listus", "lists.add_items")
	decl.PromptHints = []string{"a bare item name means add to groceries"}
	catalog, err := Bind(decl, handlers("lists.add_items"))
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if catalog.ID != "listus" || catalog.Title != "LISTUS" {
		t.Errorf("identity lost: %+v", catalog)
	}
	if len(catalog.PromptHints) != 1 || len(catalog.Triggers) != 1 {
		t.Errorf("hints/triggers lost: hints=%v triggers=%v", catalog.PromptHints, catalog.Triggers)
	}
	if len(catalog.Actions) != 1 || catalog.Actions[0].Def.ID != "lists.add_items" {
		t.Errorf("actions lost: %+v", catalog.Actions)
	}
	if catalog.Actions[0].NeutralExecute == nil {
		t.Error("handler was not bound")
	}
}

func TestBind_duplicateDeclaredAction(t *testing.T) {
	decl := declaration("listus", "lists.view", "lists.view")
	if _, err := Bind(decl, handlers("lists.view")); err == nil {
		t.Fatal("expected an error for the twice-declared action")
	}
}

func TestBind_missingCatalogID(t *testing.T) {
	if _, err := Bind(convospec.Catalog{}, nil); err == nil {
		t.Fatal("expected an error for a declaration with no ID")
	}
}

// Two extensions claiming one ID must not silently shadow each other.
func TestRegistry_duplicateCatalogID(t *testing.T) {
	first := MustBind(declaration("listus", "lists.view"), handlers("lists.view"))
	second := MustBind(declaration("listus", "lists.add_items"), handlers("lists.add_items"))
	_, err := NewRegistry(first, second)
	if err == nil {
		t.Fatal("expected a duplicate-ID error")
	}
	if !strings.Contains(err.Error(), "listus") {
		t.Errorf("error should name the duplicate ID, got: %v", err)
	}
}

// Runtime construction must surface the same composition errors, since that is
// where a real host discovers them.
func TestRuntimeNew_rejectsDuplicateCatalogID(t *testing.T) {
	first := MustBind(declaration("listus", "lists.view"), handlers("lists.view"))
	second := MustBind(declaration("listus", "lists.add_items"), handlers("lists.add_items"))
	if _, err := New(&fakeLLM{}, first, second); err == nil {
		t.Fatal("expected Runtime construction to reject the duplicate catalog ID")
	}
}

func TestRuntimeNew_rejectsUnboundAction(t *testing.T) {
	// Built by hand rather than via Bind, to model a catalog literal that
	// declares an action and forgets its handler.
	broken := Catalog{ID: "broken", Actions: []BoundAction{{Def: convospec.ActionDef{ID: "broken.action"}}}}
	if _, err := New(&fakeLLM{}, broken); err == nil {
		t.Fatal("expected Runtime construction to reject the unbound action")
	}
}

func TestRegistry_describeReportsTriggers(t *testing.T) {
	listus := MustBind(declaration("listus", "lists.add_items", "lists.view"), handlers("lists.add_items", "lists.view"))
	trackusDecl := declaration("trackus", "trackers.add_entry")
	trackusDecl.Triggers = []string{"push-ups", "pull-ups", "km"}
	trackus := MustBind(trackusDecl, handlers("trackers.add_entry"))

	registry, err := NewRegistry(listus, trackus)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	described := registry.Describe(nil)
	if len(described) != 2 {
		t.Fatalf("want 2 described catalogs, got %d", len(described))
	}
	if described[0].ID != "listus" || described[1].ID != "trackus" {
		t.Errorf("registration order not preserved: %+v", described)
	}
	if got := strings.Join(described[1].Triggers, ","); got != "push-ups,pull-ups,km" {
		t.Errorf("trackus triggers = %q", got)
	}
	if len(described[0].ActionIDs) != 2 {
		t.Errorf("listus action IDs = %v", described[0].ActionIDs)
	}
	if got := strings.Join(registry.IDs(), ","); got != "listus,trackus" {
		t.Errorf("IDs() = %q", got)
	}
}

// A catalog may legitimately declare nothing to listen for; introspection must
// still report it, just with no triggers.
func TestRegistry_describeCatalogWithoutTriggers(t *testing.T) {
	decl := declaration("quiet", "quiet.action")
	decl.Triggers = nil
	registry, err := NewRegistry(MustBind(decl, handlers("quiet.action")))
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	described := registry.Describe(nil)
	if len(described) != 1 || described[0].ID != "quiet" {
		t.Fatalf("described = %+v", described)
	}
	if len(described[0].Triggers) != 0 {
		t.Errorf("expected no triggers, got %v", described[0].Triggers)
	}
}

func TestRegistry_scopeSelection(t *testing.T) {
	listus := MustBind(declaration("listus", "lists.view"), handlers("lists.view"))
	trackus := MustBind(declaration("trackus", "trackers.add_entry"), handlers("trackers.add_entry"))
	registry, err := NewRegistry(listus, trackus)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if got := len(registry.Catalogs(nil)); got != 2 {
		t.Errorf("empty scope should select all, got %d", got)
	}
	only := registry.Catalogs([]string{"trackus"})
	if len(only) != 1 || only[0].ID != "trackus" {
		t.Errorf("scoped selection = %+v", only)
	}
	// Scope comes from client identity and may name a catalog this host does
	// not compose; that must not error or fabricate a catalog.
	if got := registry.Catalogs([]string{"nosuch"}); len(got) != 0 {
		t.Errorf("unknown scope ID should select nothing, got %+v", got)
	}
}
