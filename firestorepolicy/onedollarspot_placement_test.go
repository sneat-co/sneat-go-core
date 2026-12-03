// Copyright 2026 Sneat Co.
package firestorepolicy

import (
	"context"
	"slices"
	"testing"

	"github.com/dal-go/dalgo/access"
	"github.com/dal-go/record"
)

// 1dollar.spot spots belong to nobody, so the module owns global records under
// ext/onedollarspot (spots and their public queue, allocations, ads,
// placements and their viewer marks, daily stats, config) plus the per-user
// account at users/{uid}/ext/onedollarspot (owner-approved layout,
// 2026-12-03). It must not be space-only.
func TestOnedollarspotExtensionPlacement(t *testing.T) {
	r, _, err := DefaultRootRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Extensions, "onedollarspot") {
		t.Fatal("onedollarspot is not a registered extension")
	}
	if slices.Contains(r.SpaceOnlyExtensions, "onedollarspot") {
		t.Fatal("onedollarspot must not be space-only: it owns global and user records")
	}
	policy, err := r.RootPolicy()
	if err != nil {
		t.Fatal(err)
	}
	global := record.NewKeyWithID("ext", "onedollarspot")
	spot := record.NewKeyWithParentAndID(global, "spots", "coffee")
	placement := record.NewKeyWithParentAndID(global, "placements", "p_8Kq2")
	tests := []struct {
		name    string
		key     *record.Key
		allowed bool
	}{
		{"spot", spot, true},
		{"queue entry", record.NewKeyWithParentAndID(spot, "queue", "al_1"), true},
		{"allocation", record.NewKeyWithParentAndID(global, "allocations", "al_1"), true},
		{"ad", record.NewKeyWithParentAndID(global, "ads", "a_Zx91"), true},
		{"placement", placement, true},
		{"viewer mark", record.NewKeyWithParentAndID(placement, "viewers", "v_hash"), true},
		{"daily stats", record.NewKeyWithParentAndID(global, "stats", "2026-12-20"), true},
		{"public config", record.NewKeyWithParentAndID(global, "config", "public"), true},
		{"account", record.NewKeyWithParentAndID(record.NewKeyWithID("users", "u_123"), "ext", "onedollarspot"), true},
		{"unknown extension", record.NewKeyWithParentAndID(record.NewKeyWithID("ext", "unknown-onedollarspot"), "spots", "coffee"), false},
		{"unapproved onedollarspot root", record.NewKeyWithID("onedollarspot", "x"), false},
		{"unapproved spots root", record.NewKeyWithID("spots", "coffee"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, op := range []access.Operations{access.Insert, access.Set, access.Update, access.Delete, access.Truncate} {
				request := access.Request{Operation: op, Resources: []access.Resource{access.RecordResourceForKey(tc.key)}}
				if got := policy.Decide(context.Background(), request).Allowed; got != (tc.allowed && op != access.Truncate) {
					t.Fatalf("%s %s allowed=%v", op, tc.key, got)
				}
			}
		})
	}
}
