// Copyright 2026 Sneat Co.
package firestorepolicy

import (
	"context"
	"errors"
	"testing"

	"github.com/dal-go/dalgo/access"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/sneatmemdb"
)

// Sneat Cockpit (github.com/sneat-dev/cockpit/backend) keeps its device grants
// and machine credentials under ext/cockpit, and machines, snapshots and audit
// events under spaces/{space}/ext/cockpit. Top-level collection names remain
// unapproved.
func TestCockpitExtensionPlacement(t *testing.T) {
	raw := sneatmemdb.New()
	db, err := ProtectRootCollections(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	global := record.NewKeyWithID("ext", "cockpit")
	space := record.NewKeyWithParentAndID(record.NewKeyWithID("spaces", "space1"), "ext", "cockpit")
	machine := record.NewKeyWithParentAndID(space, "machines", "owner1-machine1")
	for _, key := range []*record.Key{
		record.NewKeyWithParentAndID(global, "cockpit_grants", "grant1"),
		record.NewKeyWithParentAndID(global, "cockpit_credentials", "credential1"),
		machine,
		record.NewKeyWithParentAndID(machine, "cockpit_snapshot_history", "snapshot1"),
	} {
		row := record.NewRecordWithData(key, map[string]any{"v": 1})
		if err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, row)
		}); err != nil {
			t.Fatalf("registered cockpit placement refused %s: %v", key, err)
		}
	}
	for _, key := range []*record.Key{
		record.NewKeyWithID("cockpit_grants", "grant1"),
		record.NewKeyWithID("cockpit_credentials", "credential1"),
	} {
		row := record.NewRecordWithData(key, map[string]any{"v": 1})
		err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, row)
		})
		if !errors.Is(err, access.ErrAccessDenied) {
			t.Fatalf("top-level cockpit placement accepted %s: %v", key, err)
		}
	}
}
