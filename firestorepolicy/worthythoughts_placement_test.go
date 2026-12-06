// Copyright 2026 Sneat Co.
package firestorepolicy

import (
	"context"
	"slices"
	"testing"

	"github.com/dal-go/dalgo/access"
	"github.com/dal-go/record"
)

// WorthyThoughts stores global keyword pages, thoughts, waitlist records,
// subscriptions, and rate-limit buckets under ext/worthythoughts.
func TestWorthyThoughtsExtensionPlacement(t *testing.T) {
	r, _, err := DefaultRootRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Extensions, "worthythoughts") {
		t.Fatal("worthythoughts is not a registered extension")
	}
	if slices.Contains(r.SpaceOnlyExtensions, "worthythoughts") {
		t.Fatal("worthythoughts must not be space-only: it owns global records under ext/worthythoughts")
	}
	policy, err := r.RootPolicy()
	if err != nil {
		t.Fatal(err)
	}
	global := record.NewKeyWithID("ext", "worthythoughts")
	keyword := record.NewKeyWithParentAndID(global, "keywords", "ai")
	tests := []struct {
		name    string
		key     *record.Key
		allowed bool
	}{
		{"keyword", keyword, true},
		{"thought", record.NewKeyWithParentAndID(keyword, "thoughts", "t_01"), true},
		{"subscription", record.NewKeyWithParentAndID(global, "subscriptions", "sha256_abc"), true},
		{"waitlist", record.NewKeyWithParentAndID(global, "waitlist", "sha256_abc"), true},
		{"ratelimit", record.NewKeyWithParentAndID(global, "ratelimits", "sha256_ip"), true},
		{"unknown extension", record.NewKeyWithParentAndID(record.NewKeyWithID("ext", "unknown-worthythoughts"), "keywords", "ai"), false},
		{"unapproved worthythoughts root", record.NewKeyWithID("worthythoughts", "x"), false},
		{"unapproved keywords root", record.NewKeyWithID("keywords", "ai"), false},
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
