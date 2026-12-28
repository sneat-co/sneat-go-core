// Copyright 2026 Sneat Co.
package firestorepolicy

import (
	"slices"
	"testing"

	"github.com/dal-go/dalgo/access"
	"github.com/dal-go/record"
)

func TestHextlersExtensionPlacement(t *testing.T) {
	registry, _, err := DefaultRootRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(registry.Extensions, "hextlers") || slices.Contains(registry.SpaceOnlyExtensions, "hextlers") {
		t.Fatal("global Hextlers placement must be registered")
	}
	policy, err := registry.RootPolicy()
	if err != nil {
		t.Fatal(err)
	}
	global := record.NewKeyWithID("ext", "hextlers")
	game := record.NewKeyWithParentAndID(global, "hextlersGames", "g7")
	unknown := record.NewKeyWithID("ext", "unknown-hextlers")
	tests := []struct {
		name    string
		key     *record.Key
		allowed bool
	}{
		{"game", game, true},
		{"game command", record.NewKeyWithParentAndID(game, "hextlersCommands", "commandHash"), true},
		{"public view", record.NewKeyWithParentAndID(game, "hextlersViews", "public"), true},
		{"seat view", record.NewKeyWithParentAndID(game, "hextlersViews", "p2"), true},
		{"seat presence", record.NewKeyWithParentAndID(game, "hextlersPresence", "u2"), true},
		{"lookup", record.NewKeyWithParentAndID(global, "hextlersLookups", "lookupHash"), true},
		{"archive", record.NewKeyWithParentAndID(global, "hextlersArchives", "g7"), true},
		{"participant history", record.NewKeyWithParentAndID(global, "hextlersHistory", "g7"), true},
		{"unknown extension", record.NewKeyWithParentAndID(unknown, "hextlersGames", "g7"), false},
		{"extension as root", record.NewKeyWithID("hextlers", "g7"), false},
		{"game as root", record.NewKeyWithID("hextlersGames", "g7"), false},
		{"command as root", record.NewKeyWithID("hextlersCommands", "commandHash"), false},
		{"lookup as root", record.NewKeyWithID("hextlersLookups", "lookupHash"), false},
		{"archive as root", record.NewKeyWithID("hextlersArchives", "g7"), false},
		{"history as root", record.NewKeyWithID("hextlersHistory", "g7"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, op := range []access.Operations{access.Insert, access.Set, access.Update, access.Delete, access.Truncate} {
				request := access.Request{Operation: op, Resources: []access.Resource{access.RecordResourceForKey(tc.key)}}
				want := tc.allowed && op != access.Truncate
				if got := policy.Decide(t.Context(), request).Allowed; got != want {
					t.Errorf("%s %s allowed=%v, want %v", op, tc.key, got, want)
				}
			}
		})
	}
}
