package convoruntime

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convo/convomodel"
	"github.com/sneat-co/sneat-go-core/convospec"
)

// countingLLM records how many round trips a turn cost and what was offered.
type countingLLM struct {
	calls    int
	lastReq  convollm.Request
	response convollm.Response
}

func (c *countingLLM) Complete(_ context.Context, request convollm.Request) (convollm.Response, error) {
	c.calls++
	c.lastReq = request
	return c.response, nil
}

// pilotRuntime mirrors the SneatBot configuration: Listus and Trackus both
// registered, so they genuinely compete for the same message. "buy" is a Listus
// trigger and "kg" a Trackus one, which is what makes the multi-match case real.
func pilotRuntime(t *testing.T, llm convollm.Client) *Runtime {
	t.Helper()
	listusDecl := convospec.Catalog{
		ID: "listus", Title: "Lists",
		Triggers: []string{"buy", "bought", "shopping list"},
		Actions:  []convospec.ActionDef{{ID: "lists.add_items", Extension: "listus"}, {ID: "lists.view", Extension: "listus"}},
	}
	trackusDecl := convospec.Catalog{
		ID: "trackus", Title: "Trackers",
		Triggers: []string{"push-ups", "pull-ups", "km", "kg"},
		Actions:  []convospec.ActionDef{{ID: "trackers.add_entry", Extension: "trackus"}},
	}
	listus, err := Bind(listusDecl, handlers("lists.add_items", "lists.view"))
	if err != nil {
		t.Fatalf("bind listus: %v", err)
	}
	trackus, err := Bind(trackusDecl, handlers("trackers.add_entry"))
	if err != nil {
		t.Fatalf("bind trackus: %v", err)
	}
	runtime, err := New(llm, listus, trackus)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return runtime
}

// offeredActionIDs runs one turn and reports what the model was actually
// offered — the observable the acceptance criteria are written against.
func offeredActionIDs(t *testing.T, text string) []string {
	t.Helper()
	llm := &countingLLM{}
	runtime := pilotRuntime(t, llm)
	if _, err := runtime.HandleText(context.Background(), convomodel.Request{
		UserID: "user1", SpaceID: "space1", Text: text,
	}); err != nil {
		t.Fatalf("HandleText(%q): %v", text, err)
	}
	if llm.calls != 1 {
		t.Fatalf("interpretation must cost exactly one LLM round trip, got %d", llm.calls)
	}
	ids := make([]string, 0, len(llm.lastReq.Actions))
	for _, def := range llm.lastReq.Actions {
		ids = append(ids, def.ID)
	}
	sort.Strings(ids)
	return ids
}

func TestPrefilter_narrowsOnSingleMatch(t *testing.T) {
	got := offeredActionIDs(t, "20 push-ups")
	want := []string{"clarify", "trackers.add_entry"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("offered = %v, want %v (Listus actions must not be offered)", got, want)
	}
}

// A bare item name claims no trigger. The model must still see everything,
// because narrowing here would make Listus unreachable for its own core case.
func TestPrefilter_failsOpenOnNoMatch(t *testing.T) {
	got := offeredActionIDs(t, "milk 2 liters")
	want := []string{"clarify", "lists.add_items", "lists.view", "trackers.add_entry"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("offered = %v, want the full in-scope set %v", got, want)
	}
}

// Two extensions claim part of this message; neither may win by ordering.
func TestPrefilter_failsOpenOnMultiMatch(t *testing.T) {
	got := offeredActionIDs(t, "buy 2 kg of protein powder")
	want := []string{"clarify", "lists.add_items", "lists.view", "trackers.add_entry"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("offered = %v, want the full in-scope set %v", got, want)
	}
}

// clarify must survive every branch, or an ambiguous message has no safe exit.
func TestPrefilter_clarifyAlwaysOffered(t *testing.T) {
	for _, text := range []string{"20 push-ups", "milk 2 liters", "buy 2 kg of protein powder", "bought milk"} {
		offered := offeredActionIDs(t, text)
		found := false
		for _, id := range offered {
			if id == ClarifyActionID {
				found = true
			}
		}
		if !found {
			t.Errorf("%q: clarify was not offered (got %v)", text, offered)
		}
	}
}

func TestEffectiveScope(t *testing.T) {
	runtime := pilotRuntime(t, &countingLLM{})
	for _, tt := range []struct {
		text string
		want []string
	}{
		{"20 push-ups", []string{"trackus"}},
		{"Push-ups: 20", []string{"trackus"}}, // punctuation normalized
		{"10 PULL-UPS!", []string{"trackus"}}, // case normalized
		{"bought milk", []string{"listus"}},   // single Listus trigger
		{"milk 2 liters", nil},                // no match -> unchanged (nil) scope
		{"buy 2 kg of protein powder", nil},   // two catalogs -> unchanged
		{"ran 10 km and bought milk", nil},    // two catalogs -> unchanged
	} {
		got := runtime.EffectiveScope(nil, tt.text)
		if strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("EffectiveScope(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

// A catalog may legitimately declare nothing to listen for. It must never be
// narrowed to on its own (it claims nothing), must still be reachable whenever
// the prefilter fails open, and must register and introspect cleanly.
func TestPrefilter_catalogWithoutTriggers(t *testing.T) {
	quietDecl := convospec.Catalog{
		ID: "quiet", Title: "Quiet",
		Actions: []convospec.ActionDef{{ID: "quiet.action", Extension: "quiet"}},
	}
	loudDecl := convospec.Catalog{
		ID: "loud", Title: "Loud", Triggers: []string{"push-ups"},
		Actions: []convospec.ActionDef{{ID: "loud.action", Extension: "loud"}},
	}
	quiet, err := Bind(quietDecl, handlers("quiet.action"))
	if err != nil {
		t.Fatalf("Bind quiet: %v", err)
	}
	loud, err := Bind(loudDecl, handlers("loud.action"))
	if err != nil {
		t.Fatalf("Bind loud: %v", err)
	}
	llm := &countingLLM{}
	runtime, err := New(llm, quiet, loud)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// The trigger-bearing catalog wins its own message outright.
	if got := runtime.EffectiveScope(nil, "20 push-ups"); strings.Join(got, ",") != "loud" {
		t.Errorf("EffectiveScope on a loud message = %v, want [loud]", got)
	}
	// Nothing matches, so the trigger-free catalog is still reachable.
	if got := runtime.EffectiveScope(nil, "something else entirely"); got != nil {
		t.Errorf("EffectiveScope on an unclaimed message = %v, want the scope unchanged", got)
	}
	offered := make(map[string]bool)
	if _, err := runtime.HandleText(context.Background(), convomodel.Request{
		UserID: "user1", SpaceID: "space1", Text: "something else entirely",
	}); err != nil {
		t.Fatalf("HandleText: %v", err)
	}
	for _, def := range llm.lastReq.Actions {
		offered[def.ID] = true
	}
	if !offered["quiet.action"] {
		t.Error("trigger-free catalog was not offered on a fail-open turn")
	}

	// Introspection reports it, with no triggers.
	described := runtime.Registry().Describe([]string{"quiet"})
	if len(described) != 1 || described[0].ID != "quiet" {
		t.Fatalf("Describe = %+v", described)
	}
	if len(described[0].Triggers) != 0 {
		t.Errorf("expected no triggers reported, got %v", described[0].Triggers)
	}
}

// An extension-specific bot has one catalog in scope; there is nothing to
// narrow and the prefilter must be a no-op rather than an empty set.
func TestEffectiveScope_singleCatalogScopeIsUntouched(t *testing.T) {
	runtime := pilotRuntime(t, &countingLLM{})
	scope := []string{"listus"}
	if got := runtime.EffectiveScope(scope, "20 push-ups"); strings.Join(got, ",") != "listus" {
		t.Errorf("EffectiveScope = %v, want the caller's scope untouched", got)
	}
}

// A confirmation turn's text is "yes", which claims no trigger. Prefiltering it
// would be harmless here but wrong in principle: the pending action was staged
// under the original scope, so ResolvePending must use the caller's scope.
func TestResolvePending_isNotPrefiltered(t *testing.T) {
	executed := false
	decl := convospec.Catalog{
		ID: "listus", Title: "Lists", Triggers: []string{"buy"},
		Actions: []convospec.ActionDef{{
			ID: "lists.remove_all", Extension: "listus", Confirm: true,
			Args: []convospec.ArgDef{{Name: "listID", Type: convospec.ArgTypeString}},
		}},
	}
	catalog, err := Bind(decl, map[string]Handler{
		"lists.remove_all": {Execute: func(_ context.Context, _, _ string, _ map[string]any) (convomodel.ActionResult, error) {
			executed = true
			return convomodel.ActionResult{Summary: "cleared"}, nil
		}},
	})
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	trackus, err := Bind(convospec.Catalog{
		ID: "trackus", Title: "Trackers", Triggers: []string{"km"},
		Actions: []convospec.ActionDef{{ID: "trackers.add_entry", Extension: "trackus"}},
	}, handlers("trackers.add_entry"))
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	runtime, err := New(&countingLLM{}, catalog, trackus)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	pending := convomodel.PendingAction{
		ID:   "p1",
		Call: convomodel.ActionCall{ActionID: "lists.remove_all", Args: map[string]any{"listID": "buy!groceries"}},
	}
	response, err := runtime.ResolvePending(context.Background(), convomodel.Request{
		UserID: "user1", SpaceID: "space1", Text: "yes",
	}, pending, true)
	if err != nil {
		t.Fatalf("ResolvePending: %v", err)
	}
	if !executed {
		t.Error("confirmed action did not execute")
	}
	if response.ReplyText != "cleared" {
		t.Errorf("ReplyText = %q", response.ReplyText)
	}
}
