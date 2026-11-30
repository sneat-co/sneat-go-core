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

// Sneat Dev Console (github.com/sneat-co/console/backend) keeps its device grants
// and machine credentials under ext/console, and machines, snapshots and audit
// events under spaces/{space}/ext/console. Its former top-level collection
// names stay unapproved.
func TestConsoleExtensionPlacement(t *testing.T) {
	raw := sneatmemdb.New()
	db, err := ProtectRootCollections(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	global := record.NewKeyWithID("ext", "console")
	space := record.NewKeyWithParentAndID(record.NewKeyWithID("spaces", "space1"), "ext", "console")
	machine := record.NewKeyWithParentAndID(space, "machines", "owner1-machine1")
	for _, key := range []*record.Key{
		record.NewKeyWithParentAndID(global, "console_grants", "grant1"),
		record.NewKeyWithParentAndID(global, "console_credentials", "credential1"),
		machine,
		record.NewKeyWithParentAndID(machine, "console_snapshot_history", "snapshot1"),
	} {
		row := record.NewRecordWithData(key, map[string]any{"v": 1})
		if err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, row)
		}); err != nil {
			t.Fatalf("registered console placement refused %s: %v", key, err)
		}
	}
	for _, key := range []*record.Key{
		record.NewKeyWithID("console_grants", "grant1"),
		record.NewKeyWithID("console_credentials", "credential1"),
	} {
		row := record.NewRecordWithData(key, map[string]any{"v": 1})
		err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, row)
		})
		if !errors.Is(err, access.ErrAccessDenied) {
			t.Fatalf("top-level console placement accepted %s: %v", key, err)
		}
	}
}
