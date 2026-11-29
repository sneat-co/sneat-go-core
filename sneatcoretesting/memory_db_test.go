package sneatcoretesting_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestSetupMemoryDB(t *testing.T) {
	t.Parallel()
	ctx, db := sneatcoretesting.SetupMemoryDB(t)
	got, err := facade.GetSneatDB(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != db {
		t.Error("SetupMemoryDB did not install the created database")
	}
}

func TestSetupMemoryDB_ParallelIsolation(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, db := sneatcoretesting.SetupMemoryDB(t)
			got, err := facade.GetSneatDB(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != db {
				t.Error("parallel test did not resolve its database")
			}
		})
	}
}

func TestNewInMemoryTestDB_RejectsReadsAfterWrites(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewInMemoryTestDB()
	key := record.NewKeyWithID("records", "firestore-ordering")
	err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, record.NewRecordWithData(key, new(struct{}))); err != nil {
			return err
		}
		return tx.Get(ctx, record.NewRecordWithData(key, new(struct{})))
	})
	if !errors.Is(err, sneatcoretesting.ErrReadAfterWriteInTransaction) {
		t.Fatalf("NewInMemoryTestDB read-after-write error = %v, want %v (Firestore's transaction ordering)", err, sneatcoretesting.ErrReadAfterWriteInTransaction)
	}
}

func TestNewMemoryDB_RejectsReadsAfterWrites(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewMemoryDB()
	key := record.NewKeyWithID("records", "strict-ordering")
	err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, record.NewRecordWithData(key, new(struct{}))); err != nil {
			return err
		}
		return tx.Get(ctx, record.NewRecordWithData(key, new(struct{})))
	})
	if !errors.Is(err, sneatcoretesting.ErrReadAfterWriteInTransaction) {
		t.Fatalf("strict test DB read-after-write error = %v, want %v", err, sneatcoretesting.ErrReadAfterWriteInTransaction)
	}
}

func TestNewStrictSchemaMemoryDB_RejectsUndefinedCollections(t *testing.T) {
	t.Parallel()
	db := sneatcoretesting.NewStrictSchemaMemoryDB()
	err := db.Get(context.Background(), record.NewRecordWithData(
		record.NewKeyWithID("undefined", "record"),
		new(struct{}),
	))
	if err == nil {
		t.Fatal("strict schema test DB accepted an undefined collection")
	}
}

// NewInMemoryTestDB uses Firestore's optimistic concurrency bundle: a
// read-write transaction whose read is overtaken by another transaction's
// commit retries, rather than blocking behind a single-writer lock.
//
// Behavioral proof that SneatProfile and WithSneatProfile apply Firestore's
// full bundle and reset a non-Firestore dalgo2memory base profile lives in
// sneatmemdb_test.TestSneatProfileAndWithSneatProfile_IsFirestore (since CI
// restricts direct dalgo2memory imports to package sneatmemdb).
func TestNewInMemoryTestDB_OptimisticConcurrencyRetries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base := ctx
	key := record.NewKeyWithID("c", "a")
	db := sneatcoretesting.NewInMemoryTestDB()

	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(key, map[string]any{"v": 0}))
	}); err != nil {
		t.Fatal(err)
	}
	runs := 0
	var pendingDone chan error
	err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		runs++
		read := map[string]any{}
		if err := tx.Get(ctx, record.NewRecordWithData(key, &read)); err != nil {
			return err
		}
		if runs == 1 {
			done := make(chan error, 1)
			go func() {
				// A separate transaction, not one nested in this callback.
				done <- db.RunReadwriteTransaction(base, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
					return tx.Set(ctx, record.NewRecordWithData(key, map[string]any{"v": 2}))
				})
			}()
			select {
			case err := <-done: // the other commit went through: ours must retry
				if err != nil {
					return err
				}
			case <-time.After(300 * time.Millisecond): // it waits for us: one writer
				pendingDone = done
			}
		}
		return tx.Set(ctx, record.NewRecordWithData(key, map[string]any{"v": 1}))
	})
	if pendingDone != nil {
		if bgErr := <-pendingDone; bgErr != nil {
			t.Fatalf("background transaction failed: %v", bgErr)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Errorf("an overtaken read-write transaction ran %d times, want 2 (Firestore retries it)", runs)
	}
}

func TestNewInMemoryTestDB_TimePrecisionIsMicroseconds(t *testing.T) {
	t.Parallel()
	type stamped struct {
		At time.Time
	}
	db := sneatcoretesting.NewInMemoryTestDB()
	ctx := context.Background()
	key := record.NewKeyWithID("timestamps", "micro")
	want := time.Date(2026, 11, 28, 9, 30, 45, 123456789, time.UTC)

	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(key, &stamped{At: want}))
	}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	var got stamped
	if err := db.Get(ctx, record.NewRecordWithData(key, &got)); err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	wantTruncated := want.Truncate(time.Microsecond)
	if !got.At.Equal(wantTruncated) {
		t.Fatalf("stored time = %v, want %v", got.At, wantTruncated)
	}
	if got.At.Equal(want) {
		t.Fatalf("stored time preserved nanoseconds (%v), expected microsecond truncation", got.At)
	}
}

// SneatProfile and WithSneatProfile delegate to sneatmemdb; full Firestore
// bundle and non-Firestore profile-reset proofs live in
// sneatmemdb_test.TestSneatProfileAndWithSneatProfile_IsFirestore.
func TestSneatProfileAndWithSneatProfile_Reexports(t *testing.T) {
	t.Parallel()
	profile := asProfile(sneatcoretesting.SneatProfile())
	if profile == nil {
		t.Fatal("SneatProfile() returned nil")
	}
	opt := asOption(sneatcoretesting.WithSneatProfile())
	if opt == nil {
		t.Fatal("WithSneatProfile() returned nil")
	}
}

func TestWithSchemaAndWithCollection(t *testing.T) {
	t.Parallel()
	type item struct {
		Name string
	}
	var colOpts []sneatcoretesting.CollectionOption
	colDef := asCollectionDef(sneatcoretesting.WithCollection(
		"items",
		func() *item { return &item{} },
		colOpts...,
	))
	db := sneatcoretesting.NewInMemoryTestDB(
		sneatcoretesting.WithSchema(false, colDef),
	)
	ctx := context.Background()

	declaredKey := record.NewKeyWithID("items", "item-1")
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(declaredKey, &item{Name: "declared"}))
	}); err != nil {
		t.Fatalf("Set on declared collection failed: %v", err)
	}
	var got item
	if err := db.Get(ctx, record.NewRecordWithData(declaredKey, &got)); err != nil {
		t.Fatalf("Get on declared collection failed: %v", err)
	}
	if got.Name != "declared" {
		t.Fatalf("got Name = %q, want %q", got.Name, "declared")
	}

	undeclaredKey := record.NewKeyWithID("undeclared", "record-1")
	if err := db.Get(ctx, record.NewRecordWithData(undeclaredKey, new(struct{}))); err == nil {
		t.Fatal("strict schema accepted an undeclared collection")
	}
}

func TestNewBranchingProvider_Capture(t *testing.T) {
	t.Parallel()
	provider := sneatcoretesting.NewBranchingProvider()
	if provider == nil {
		t.Fatal("NewBranchingProvider() returned nil")
	}
	db := sneatcoretesting.NewInMemoryTestDB()
	ctx := context.Background()
	key := record.NewKeyWithID("items", "branch-1")
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(key, map[string]any{"v": 1}))
	}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	checkpoint, err := provider.Capture(ctx, db)
	if err != nil {
		t.Fatalf("Capture failed: %v", err)
	}
	if checkpoint == nil {
		t.Fatal("Capture returned nil checkpoint")
	}
}

func TestErrorVarsAndIsTransactionConflict(t *testing.T) {
	t.Parallel()
	if sneatcoretesting.ErrReadAfterWriteInTransaction == nil {
		t.Fatal("ErrReadAfterWriteInTransaction is nil")
	}
	if sneatcoretesting.ErrTransactionConflict == nil {
		t.Fatal("ErrTransactionConflict is nil")
	}
	if sneatcoretesting.ErrNestedTransaction == nil {
		t.Fatal("ErrNestedTransaction is nil")
	}
	if !sneatcoretesting.IsTransactionConflict(sneatcoretesting.ErrTransactionConflict) {
		t.Fatal("IsTransactionConflict(ErrTransactionConflict) = false, want true")
	}
	if !sneatcoretesting.IsTransactionConflict(fmt.Errorf("wrapped: %w", sneatcoretesting.ErrTransactionConflict)) {
		t.Fatal("IsTransactionConflict(wrapped ErrTransactionConflict) = false, want true")
	}
	if sneatcoretesting.IsTransactionConflict(errors.New("unrelated")) {
		t.Fatal("IsTransactionConflict(unrelated) = true, want false")
	}

	// Verify ErrNestedTransaction matches the error returned on nested transactions.
	db := sneatcoretesting.NewInMemoryTestDB()
	err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, _ dal.ReadwriteTransaction) error {
		return db.RunReadwriteTransaction(ctx, func(context.Context, dal.ReadwriteTransaction) error {
			return nil
		})
	})
	if !errors.Is(err, sneatcoretesting.ErrNestedTransaction) {
		t.Fatalf("nested transaction error = %v, want %v", err, sneatcoretesting.ErrNestedTransaction)
	}
}

// The as* helpers pin the re-exported types at compile time: each call fails
// to build if the value is not of the named sneatcoretesting type.
func asProfile(p sneatcoretesting.Profile) sneatcoretesting.Profile { return p }

func asOption(o sneatcoretesting.Option) sneatcoretesting.Option { return o }

func asCollectionDef(d sneatcoretesting.CollectionDef) sneatcoretesting.CollectionDef { return d }
