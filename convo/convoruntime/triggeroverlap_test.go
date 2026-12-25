package convoruntime

import (
	"testing"

	"github.com/sneat-co/sneat-go-core/convospec"
)

func catalogWithTriggers(t *testing.T, id string, triggers ...string) Catalog {
	t.Helper()
	decl := convospec.Catalog{
		ID: id, Title: id, Triggers: triggers,
		Actions: []convospec.ActionDef{{ID: id + ".action", Extension: id}},
	}
	catalog, err := Bind(decl, handlers(id+".action"))
	if err != nil {
		t.Fatalf("Bind %s: %v", id, err)
	}
	return catalog
}

func TestTriggerConflicts(t *testing.T) {
	registry, err := NewRegistry(
		catalogWithTriggers(t, "listus", "buy", "bought", "kg"),
		catalogWithTriggers(t, "trackus", "push-ups", "kg", "km"),
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	conflicts := registry.TriggerConflicts(nil)
	if len(conflicts) != 1 {
		t.Fatalf("want 1 conflict, got %+v", conflicts)
	}
	if conflicts[0].Trigger != "kg" {
		t.Errorf("conflicting trigger = %q, want kg", conflicts[0].Trigger)
	}
	if len(conflicts[0].Catalogs) != 2 || conflicts[0].Catalogs[0] != "listus" || conflicts[0].Catalogs[1] != "trackus" {
		t.Errorf("catalogs = %v", conflicts[0].Catalogs)
	}
}

func TestTriggerConflicts_noneWhenDisjoint(t *testing.T) {
	registry, err := NewRegistry(
		catalogWithTriggers(t, "listus", "buy", "bought"),
		catalogWithTriggers(t, "trackus", "push-ups", "km"),
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if conflicts := registry.TriggerConflicts(nil); len(conflicts) != 0 {
		t.Errorf("expected no conflicts, got %+v", conflicts)
	}
}

// A catalog repeating its own trigger is not a cross-catalog conflict.
func TestTriggerConflicts_ignoresSelfDuplicates(t *testing.T) {
	registry, err := NewRegistry(catalogWithTriggers(t, "listus", "buy", "buy", "BUY"))
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if conflicts := registry.TriggerConflicts(nil); len(conflicts) != 0 {
		t.Errorf("expected no conflicts, got %+v", conflicts)
	}
}

// The subtle case: a shorter trigger owned by another catalog matches every
// message the longer one does, so the longer one can never narrow.
func TestShadowedTriggers(t *testing.T) {
	registry, err := NewRegistry(
		catalogWithTriggers(t, "listus", "shopping list"),
		catalogWithTriggers(t, "other", "list"),
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	shadowed := registry.ShadowedTriggers(nil)
	if len(shadowed) != 1 {
		t.Fatalf("want 1 shadowed trigger, got %+v", shadowed)
	}
	if shadowed[0].Trigger != "shopping list" {
		t.Errorf("shadowed = %q, want %q", shadowed[0].Trigger, "shopping list")
	}
}

func TestShadowedTriggers_noneWhenIndependent(t *testing.T) {
	registry, err := NewRegistry(
		catalogWithTriggers(t, "listus", "shopping list"),
		catalogWithTriggers(t, "trackus", "push-ups"),
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if shadowed := registry.ShadowedTriggers(nil); len(shadowed) != 0 {
		t.Errorf("expected none, got %+v", shadowed)
	}
}
