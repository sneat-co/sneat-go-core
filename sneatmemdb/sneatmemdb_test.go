package sneatmemdb_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/branching"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/sneat-go-core/sneatmemdb"
)

func TestNew_FirestoreReadAfterWriteRejected(t *testing.T) {
	t.Parallel()
	db := sneatmemdb.New()
	key := record.NewKeyWithID("records", "firestore-ordering")
	err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, record.NewRecordWithData(key, new(struct{}))); err != nil {
			return err
		}
		return tx.Get(ctx, record.NewRecordWithData(key, new(struct{})))
	})
	if !errors.Is(err, sneatmemdb.ErrReadAfterWriteInTransaction) {
		t.Fatalf("New() read-after-write error = %v, want %v", err, sneatmemdb.ErrReadAfterWriteInTransaction)
	}
}

func TestNew_TimePrecisionIsMicroseconds(t *testing.T) {
	t.Parallel()
	type stamped struct {
		At time.Time
	}
	db := sneatmemdb.New()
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

func TestWithSchemaAndWithCollection(t *testing.T) {
	t.Parallel()
	type item struct {
		Name string
	}
	db := sneatmemdb.New(
		sneatmemdb.WithSchema(
			false,
			sneatmemdb.WithCollection("items", func() *item { return &item{} }),
		),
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

// SneatProfile and WithSneatProfile (both in sneatmemdb and re-exported by
// sneatcoretesting) must apply Firestore's full bundle — optimistic concurrency
// with conflict retry, strict read-before-write transaction ordering, and
// microsecond timestamp precision — and WithSneatProfile must reset all three
// properties on a database started from a different base profile.
func TestSneatProfileAndWithSneatProfile_IsFirestore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base := ctx

	// attempts runs a transaction that reads key while another transaction
	// writes it, and returns how many times the first transaction ran.
	attempts := func(t *testing.T, db dal.DB) int {
		t.Helper()
		key := record.NewKeyWithID("c", "a")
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
		return runs
	}

	readAfterWrite := func(db dal.DB) error {
		key := record.NewKeyWithID("records", "read-after-write")
		return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			if err := tx.Set(ctx, record.NewRecordWithData(key, new(struct{}))); err != nil {
				return err
			}
			return tx.Get(ctx, record.NewRecordWithData(key, new(struct{})))
		})
	}

	roundTripTime := func(t *testing.T, db dal.DB, in time.Time) time.Time {
		t.Helper()
		type stamped struct {
			At time.Time
		}
		key := record.NewKeyWithID("timestamps", "precision")
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, record.NewRecordWithData(key, &stamped{At: in}))
		}); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
		var got stamped
		if err := db.Get(ctx, record.NewRecordWithData(key, &got)); err != nil {
			t.Fatalf("Get failed: %v", err)
		}
		return got.At
	}

	subMicroTime := time.Date(2026, 11, 28, 9, 30, 45, 123456789, time.UTC)
	truncatedTime := subMicroTime.Truncate(time.Microsecond)

	// Control: prove the non-Firestore base profile differs on all three
	// properties (single-writer concurrency, interleaved read-after-write
	// allowed, and nanosecond timestamp precision preserved) so the
	// WithSneatProfile reset checks below cannot pass vacuously.
	t.Run("control/non-Firestore base", func(t *testing.T) {
		db := dalgo2memory.New(
			dalgo2memory.SingleWriterProfile(),
			dalgo2memory.WithInterleavedReadsAndWritesInTransaction(),
		)
		if got := attempts(t, db); got != 1 {
			t.Fatalf("control: a single-writer transaction ran %d times, want 1", got)
		}
		if err := readAfterWrite(db); err != nil {
			t.Fatalf("control: interleaved read-after-write error = %v, want nil", err)
		}
		if got := roundTripTime(t, db, subMicroTime); !got.Equal(subMicroTime) {
			t.Fatalf("control: stored time = %v, want full precision %v", got, subMicroTime)
		}
	})

	assertFirestoreSemantics := func(t *testing.T, db dal.DB) {
		t.Helper()
		if got := attempts(t, db); got != 2 {
			t.Errorf("an overtaken read-write transaction ran %d times, want 2 (Firestore retries it)", got)
		}
		if err := readAfterWrite(db); !errors.Is(err, sneatmemdb.ErrReadAfterWriteInTransaction) {
			t.Errorf("read-after-write error = %v, want %v", err, sneatmemdb.ErrReadAfterWriteInTransaction)
		}
		gotTime := roundTripTime(t, db, subMicroTime)
		if !gotTime.Equal(truncatedTime) {
			t.Errorf("stored time = %v, want microsecond-truncated %v", gotTime, truncatedTime)
		}
		if gotTime.Equal(subMicroTime) {
			t.Errorf("stored time preserved nanoseconds (%v), expected microsecond truncation", gotTime)
		}
	}

	cases := []struct {
		name string
		db   dal.DB
	}{
		{
			name: "sneatmemdb.SneatProfile",
			db:   dalgo2memory.New(sneatmemdb.SneatProfile()),
		},
		{
			name: "sneatmemdb.WithSneatProfile resets non-Firestore base",
			db: dalgo2memory.New(
				dalgo2memory.SingleWriterProfile(),
				dalgo2memory.WithInterleavedReadsAndWritesInTransaction(),
				sneatmemdb.WithSneatProfile(),
			),
		},
		{
			name: "sneatmemdb.New",
			db:   sneatmemdb.New(),
		},
		{
			name: "sneatcoretesting.SneatProfile",
			db:   dalgo2memory.New(sneatcoretesting.SneatProfile()),
		},
		{
			name: "sneatcoretesting.WithSneatProfile resets non-Firestore base",
			db: dalgo2memory.New(
				dalgo2memory.SingleWriterProfile(),
				dalgo2memory.WithInterleavedReadsAndWritesInTransaction(),
				sneatcoretesting.WithSneatProfile(),
			),
		},
		{
			name: "sneatcoretesting.NewInMemoryTestDB",
			db:   sneatcoretesting.NewInMemoryTestDB(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFirestoreSemantics(t, tc.db)
		})
	}
	// A branch of a checkpoint must keep the same Firestore semantics:
	// tests that branch a seeded database get optimistic retries, not a
	// whole-database lock (dal-go/dalgo#251).
	branchOf := func(t *testing.T, provider branching.Provider, db dal.DB) dal.DB {
		t.Helper()
		checkpoint, err := provider.Capture(ctx, db)
		if err != nil {
			t.Fatalf("Capture failed: %v", err)
		}
		branch, err := checkpoint.Branch(ctx)
		if err != nil {
			t.Fatalf("Branch failed: %v", err)
		}
		return branch.DB()
	}
	t.Run("branch of sneatmemdb.New", func(t *testing.T) {
		assertFirestoreSemantics(t, branchOf(t, sneatmemdb.NewBranchingProvider(), sneatmemdb.New()))
	})
	t.Run("branch of sneatcoretesting.NewInMemoryTestDB", func(t *testing.T) {
		assertFirestoreSemantics(t, branchOf(t, sneatcoretesting.NewBranchingProvider(), sneatcoretesting.NewInMemoryTestDB()))
	})
}

func TestNewBranchingProvider_Capture(t *testing.T) {
	t.Parallel()
	provider := sneatmemdb.NewBranchingProvider()
	if provider == nil {
		t.Fatal("NewBranchingProvider() returned nil")
	}
	db := sneatmemdb.New()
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
	first, err := checkpoint.Branch(ctx)
	if err != nil {
		t.Fatalf("Branch failed: %v", err)
	}
	second, err := checkpoint.Branch(ctx)
	if err != nil {
		t.Fatalf("second Branch failed: %v", err)
	}
	var seeded map[string]any
	if err := first.DB().Get(ctx, record.NewRecordWithData(key, &seeded)); err != nil {
		t.Fatalf("seeded record missing on branch: %v", err)
	}
	if fmt.Sprint(seeded["v"]) != "1" {
		t.Fatalf("seeded v = %v, want 1", seeded["v"])
	}
	if err := first.DB().RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(key, map[string]any{"v": 2}))
	}); err != nil {
		t.Fatalf("write on branch failed: %v", err)
	}
	var other map[string]any
	if err := second.DB().Get(ctx, record.NewRecordWithData(key, &other)); err != nil {
		t.Fatalf("Get on second branch failed: %v", err)
	}
	if fmt.Sprint(other["v"]) != "1" {
		t.Fatalf("second branch sees v = %v, want 1: a write on one branch leaked into another", other["v"])
	}
}

func TestErrorVarsAndIsTransactionConflict(t *testing.T) {
	t.Parallel()
	if sneatmemdb.ErrReadAfterWriteInTransaction != dalgo2memory.ErrReadAfterWriteInTransaction {
		t.Fatal("ErrReadAfterWriteInTransaction does not match dalgo2memory.ErrReadAfterWriteInTransaction")
	}
	if sneatmemdb.ErrTransactionConflict != dalgo2memory.ErrTransactionConflict {
		t.Fatal("ErrTransactionConflict does not match dalgo2memory.ErrTransactionConflict")
	}
	if sneatmemdb.ErrNestedTransaction != dalgo2memory.ErrNestedTransaction {
		t.Fatal("ErrNestedTransaction does not match dalgo2memory.ErrNestedTransaction")
	}
	if sneatcoretesting.ErrReadAfterWriteInTransaction != sneatmemdb.ErrReadAfterWriteInTransaction {
		t.Fatal("sneatcoretesting.ErrReadAfterWriteInTransaction does not match sneatmemdb.ErrReadAfterWriteInTransaction")
	}
	if sneatcoretesting.ErrTransactionConflict != sneatmemdb.ErrTransactionConflict {
		t.Fatal("sneatcoretesting.ErrTransactionConflict does not match sneatmemdb.ErrTransactionConflict")
	}
	if sneatcoretesting.ErrNestedTransaction != sneatmemdb.ErrNestedTransaction {
		t.Fatal("sneatcoretesting.ErrNestedTransaction does not match sneatmemdb.ErrNestedTransaction")
	}
	if !sneatmemdb.IsTransactionConflict(sneatmemdb.ErrTransactionConflict) {
		t.Fatal("IsTransactionConflict(ErrTransactionConflict) = false, want true")
	}
	if !sneatmemdb.IsTransactionConflict(fmt.Errorf("wrapped: %w", sneatmemdb.ErrTransactionConflict)) {
		t.Fatal("IsTransactionConflict(wrapped ErrTransactionConflict) = false, want true")
	}
	if sneatmemdb.IsTransactionConflict(errors.New("unrelated")) {
		t.Fatal("IsTransactionConflict(unrelated) = true, want false")
	}
}
