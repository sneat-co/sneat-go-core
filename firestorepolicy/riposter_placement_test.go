// Copyright 2026 Sneat Co.
package firestorepolicy

import (
	"context"
	"slices"
	"testing"

	"github.com/dal-go/dalgo/access"
	"github.com/dal-go/record"
)

// Riposter stores items, dedupe markers, and events under ext/riposter
// (default global layout) or spaces/{space}/ext/riposter.
func TestRiposterExtensionPlacement(t *testing.T) {
	r, _, err := DefaultRootRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Extensions, "riposter") {
		t.Fatal("riposter is not a registered extension")
	}
	if slices.Contains(r.SpaceOnlyExtensions, "riposter") {
		t.Fatal("riposter must not be space-only: it owns global records under ext/riposter")
	}
	policy, err := r.RootPolicy()
	if err != nil {
		t.Fatal(err)
	}
	global := record.NewKeyWithID("ext", "riposter")
	spaceExt := record.NewKeyWithParentAndID(record.NewKeyWithID("spaces", "s1"), "ext", "riposter")
	tests := []struct {
		name    string
		key     *record.Key
		allowed bool
	}{
		{"global item", record.NewKeyWithParentAndID(global, "items", "it_01"), true},
		{"global dedupe", record.NewKeyWithParentAndID(global, "dedupe", "hn:12345"), true},
		{"global event", record.NewKeyWithParentAndID(global, "events", "ev_01"), true},
		{"space item", record.NewKeyWithParentAndID(spaceExt, "items", "it_01"), true},
		{"space dedupe", record.NewKeyWithParentAndID(spaceExt, "dedupe", "hn:12345"), true},
		{"space event", record.NewKeyWithParentAndID(spaceExt, "events", "ev_01"), true},
		{"unknown extension", record.NewKeyWithParentAndID(record.NewKeyWithID("ext", "unknown-riposter"), "items", "it_01"), false},
		{"unapproved riposter root", record.NewKeyWithID("riposter", "x"), false},
		{"unapproved items root", record.NewKeyWithID("items", "it_01"), false},
		{"unapproved dedupe root", record.NewKeyWithID("dedupe", "hn:12345"), false},
		{"unapproved events root", record.NewKeyWithID("events", "ev_01"), false},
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
