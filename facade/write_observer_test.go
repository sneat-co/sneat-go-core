package facade

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/dal-go/dalgo/access"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/dal-go/record/update"
	"github.com/sneat-co/sneat-go-core/sneatmemdb"
)

type spyObserver struct {
	mu          sync.Mutex
	beforeCalls [][]*record.Key
	afterCalls  [][]*record.Key
	beforeHook  func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error
	afterHook   func(ctx context.Context, keys []*record.Key)
}

func (s *spyObserver) BeforeCommit(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
	s.mu.Lock()
	s.beforeCalls = append(s.beforeCalls, slices.Clone(keys))
	hook := s.beforeHook
	s.mu.Unlock()
	if hook != nil {
		return hook(ctx, db, tx, keys)
	}
	return nil
}

func (s *spyObserver) AfterCommit(ctx context.Context, keys []*record.Key) {
	s.mu.Lock()
	s.afterCalls = append(s.afterCalls, slices.Clone(keys))
	hook := s.afterHook
	s.mu.Unlock()
	if hook != nil {
		hook(ctx, keys)
	}
}

func keyStrings(keys []*record.Key) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k.String()
	}
	return out
}

func setTestObserver(t *testing.T, o WriteObserver) {
	t.Helper()
	SetSneatDBWriteObserver(o)
	t.Cleanup(func() { SetSneatDBWriteObserver(nil) })
}

// stubTxDB wraps a dal.DB with a customizable RunReadwriteTransaction seam so
// tests can inject retries, commit errors, or failing write methods cleanly.
type stubTxDB struct {
	dal.DB
	runRW func(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error
}

func (s *stubTxDB) RunReadwriteTransaction(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
	if s.runRW != nil {
		return s.runRW(ctx, f, options...)
	}
	return s.DB.RunReadwriteTransaction(ctx, f, options...)
}

type failingWriteTx struct {
	dal.ReadwriteTransaction
	id         string
	opts       dal.TransactionOptions
	failMethod string
	failErr    error
}

func (t *failingWriteTx) ID() string {
	if t.id != "" {
		return t.id
	}
	return t.ReadwriteTransaction.ID()
}

func (t *failingWriteTx) Options() dal.TransactionOptions {
	if t.opts != nil {
		return t.opts
	}
	return t.ReadwriteTransaction.Options()
}

func (t *failingWriteTx) Set(ctx context.Context, rec record.Record) error {
	if t.failMethod == "Set" {
		return t.failErr
	}
	return t.ReadwriteTransaction.Set(ctx, rec)
}

func (t *failingWriteTx) SetMulti(ctx context.Context, records []record.Record) error {
	if t.failMethod == "SetMulti" {
		return t.failErr
	}
	return t.ReadwriteTransaction.SetMulti(ctx, records)
}

func (t *failingWriteTx) Insert(ctx context.Context, rec record.Record, opts ...dal.InsertOption) error {
	if t.failMethod == "Insert" {
		return t.failErr
	}
	return t.ReadwriteTransaction.Insert(ctx, rec, opts...)
}

func (t *failingWriteTx) InsertMulti(ctx context.Context, records []record.Record, opts ...dal.InsertOption) error {
	if t.failMethod == "InsertMulti" {
		return t.failErr
	}
	return t.ReadwriteTransaction.InsertMulti(ctx, records, opts...)
}

func (t *failingWriteTx) Update(ctx context.Context, key *record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	if t.failMethod == "Update" {
		return t.failErr
	}
	return t.ReadwriteTransaction.Update(ctx, key, updates, preconditions...)
}

func (t *failingWriteTx) UpdateRecord(ctx context.Context, rec record.Record, updates []update.Update, preconditions ...dal.Precondition) error {
	if t.failMethod == "UpdateRecord" {
		return t.failErr
	}
	return t.ReadwriteTransaction.UpdateRecord(ctx, rec, updates, preconditions...)
}

func (t *failingWriteTx) UpdateMulti(ctx context.Context, keys []*record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	if t.failMethod == "UpdateMulti" {
		return t.failErr
	}
	return t.ReadwriteTransaction.UpdateMulti(ctx, keys, updates, preconditions...)
}

func (t *failingWriteTx) Delete(ctx context.Context, key *record.Key) error {
	if t.failMethod == "Delete" {
		return t.failErr
	}
	return t.ReadwriteTransaction.Delete(ctx, key)
}

func (t *failingWriteTx) DeleteMulti(ctx context.Context, keys []*record.Key) error {
	if t.failMethod == "DeleteMulti" {
		return t.failErr
	}
	return t.ReadwriteTransaction.DeleteMulti(ctx, keys)
}

type firestoreWriteNamedDB struct {
	dal.DB
	dal.WriteSession
}

func (firestoreWriteNamedDB) Adapter() dal.Adapter { return dal.NewAdapter("firestore", "test") }

func TestWriteObserver_NoObserverReturnsUnwrappedDB(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()

	SetSneatDBWriteObserver(nil)
	got, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	if got != raw {
		t.Fatalf("expected unwrapped DB when no observer is set, got %T", got)
	}

	// Setting then clearing returns to unwrapped DB.
	SetSneatDBWriteObserver(&spyObserver{})
	wrapped, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	if wrapped == raw {
		t.Fatal("expected wrapped DB when observer is set")
	}

	SetSneatDBWriteObserver(nil)
	got, err = GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	if got != raw {
		t.Fatalf("expected unwrapped DB after clearing observer, got %T", got)
	}
}

func TestWriteObserver_EachWriteMethodInTransaction(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}

	// Seed records for Update, UpdateRecord, UpdateMulti, Delete, DeleteMulti.
	seedKeys := []*record.Key{
		record.NewKeyWithID("items", "u1"),
		record.NewKeyWithID("items", "u2"),
		record.NewKeyWithID("items", "um1"),
		record.NewKeyWithID("items", "um2"),
		record.NewKeyWithID("items", "d1"),
		record.NewKeyWithID("items", "dm1"),
		record.NewKeyWithID("items", "dm2"),
	}
	if err := raw.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		recs := make([]record.Record, len(seedKeys))
		for i, k := range seedKeys {
			recs[i] = record.NewRecordWithData(k, map[string]any{"n": 1})
		}
		return tx.SetMulti(ctx, recs)
	}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		run  func(ctx context.Context, tx dal.ReadwriteTransaction) error
		want []string
	}{
		{
			name: "Set",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "s1"), map[string]any{"n": 1}))
			},
			want: []string{"items/s1"},
		},
		{
			name: "SetMulti",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.SetMulti(ctx, []record.Record{
					record.NewRecordWithData(record.NewKeyWithID("items", "sm1"), map[string]any{"n": 1}),
					record.NewRecordWithData(record.NewKeyWithID("items", "sm2"), map[string]any{"n": 2}),
				})
			},
			want: []string{"items/sm1", "items/sm2"},
		},
		{
			name: "Insert",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Insert(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "i1"), map[string]any{"n": 1}))
			},
			want: []string{"items/i1"},
		},
		{
			name: "InsertMulti",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.InsertMulti(ctx, []record.Record{
					record.NewRecordWithData(record.NewKeyWithID("items", "im1"), map[string]any{"n": 1}),
					record.NewRecordWithData(record.NewKeyWithID("items", "im2"), map[string]any{"n": 2}),
				})
			},
			want: []string{"items/im1", "items/im2"},
		},
		{
			name: "Update",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Update(ctx, record.NewKeyWithID("items", "u1"), []update.Update{update.ByFieldName("n", 2)})
			},
			want: []string{"items/u1"},
		},
		{
			name: "UpdateRecord",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				rec := record.NewRecordWithData(record.NewKeyWithID("items", "u2"), map[string]any{"n": 1})
				return tx.UpdateRecord(ctx, rec, []update.Update{update.ByFieldName("n", 2)})
			},
			want: []string{"items/u2"},
		},
		{
			name: "UpdateMulti",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.UpdateMulti(ctx, []*record.Key{
					record.NewKeyWithID("items", "um1"),
					record.NewKeyWithID("items", "um2"),
				}, []update.Update{update.ByFieldName("n", 2)})
			},
			want: []string{"items/um1", "items/um2"},
		},
		{
			name: "Delete",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(ctx, record.NewKeyWithID("items", "d1"))
			},
			want: []string{"items/d1"},
		},
		{
			name: "DeleteMulti",
			run: func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.DeleteMulti(ctx, []*record.Key{
					record.NewKeyWithID("items", "dm1"),
					record.NewKeyWithID("items", "dm2"),
				})
			},
			want: []string{"items/dm1", "items/dm2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obs.beforeCalls = nil
			obs.afterCalls = nil
			if err := db.RunReadwriteTransaction(ctx, tc.run); err != nil {
				t.Fatalf("%s failed: %v", tc.name, err)
			}
			if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), tc.want) {
				t.Fatalf("%s BeforeCommit = %v, want [%v]", tc.name, obs.beforeCalls, tc.want)
			}
			if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), tc.want) {
				t.Fatalf("%s AfterCommit = %v, want [%v]", tc.name, obs.afterCalls, tc.want)
			}
		})
	}
}

func TestWriteObserver_DirectWriteSessionObservedInTransaction(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	pendingKey := record.NewKeyWithID("pending", "note")
	obs := &spyObserver{
		beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
			return tx.Set(ctx, record.NewRecordWithData(pendingKey, map[string]any{"count": len(keys)}))
		},
	}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	ws, ok := db.(dal.WriteSession)
	if !ok {
		t.Fatal("expected observed DB to preserve dal.WriteSession")
	}

	// Non-WriteSession DB must not gain dal.WriteSession.
	nonWSDB, err := GetSneatDB(WithSneatDB(ctx, &stubTxDB{DB: raw}))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nonWSDB.(dal.WriteSession); ok {
		t.Fatal("non-WriteSession DB should not implement dal.WriteSession")
	}

	// Seed records for update/delete methods.
	for _, id := range []string{"u1", "u2", "um1", "d1", "dm1"} {
		if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(record.NewKeyWithID("direct", id), map[string]any{"n": 1})); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name string
		run  func() error
		want []string
	}{
		{
			name: "Set",
			run: func() error {
				return ws.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("direct", "s1"), map[string]any{"n": 1}))
			},
			want: []string{"direct/s1"},
		},
		{
			name: "SetMulti",
			run: func() error {
				return ws.SetMulti(ctx, []record.Record{
					record.NewRecordWithData(record.NewKeyWithID("direct", "sm1"), map[string]any{"n": 1}),
				})
			},
			want: []string{"direct/sm1"},
		},
		{
			name: "Insert",
			run: func() error {
				return ws.Insert(ctx, record.NewRecordWithData(record.NewKeyWithID("direct", "i1"), map[string]any{"n": 1}))
			},
			want: []string{"direct/i1"},
		},
		{
			name: "InsertMulti",
			run: func() error {
				return ws.InsertMulti(ctx, []record.Record{
					record.NewRecordWithData(record.NewKeyWithID("direct", "im1"), map[string]any{"n": 1}),
				})
			},
			want: []string{"direct/im1"},
		},
		{
			name: "Update",
			run: func() error {
				return ws.Update(ctx, record.NewKeyWithID("direct", "u1"), []update.Update{update.ByFieldName("n", 2)})
			},
			want: []string{"direct/u1"},
		},
		{
			name: "UpdateRecord",
			run: func() error {
				rec := record.NewRecordWithData(record.NewKeyWithID("direct", "u2"), map[string]any{"n": 1})
				return ws.UpdateRecord(ctx, rec, []update.Update{update.ByFieldName("n", 2)})
			},
			want: []string{"direct/u2"},
		},
		{
			name: "UpdateMulti",
			run: func() error {
				return ws.UpdateMulti(ctx, []*record.Key{record.NewKeyWithID("direct", "um1")}, []update.Update{update.ByFieldName("n", 2)})
			},
			want: []string{"direct/um1"},
		},
		{
			name: "Delete",
			run:  func() error { return ws.Delete(ctx, record.NewKeyWithID("direct", "d1")) },
			want: []string{"direct/d1"},
		},
		{
			name: "DeleteMulti",
			run:  func() error { return ws.DeleteMulti(ctx, []*record.Key{record.NewKeyWithID("direct", "dm1")}) },
			want: []string{"direct/dm1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obs.beforeCalls = nil
			obs.afterCalls = nil
			if err := tc.run(); err != nil {
				t.Fatalf("direct %s failed: %v", tc.name, err)
			}
			if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), tc.want) {
				t.Fatalf("direct %s BeforeCommit = %v, want [%v]", tc.name, obs.beforeCalls, tc.want)
			}
			if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), tc.want) {
				t.Fatalf("direct %s AfterCommit = %v, want [%v]", tc.name, obs.afterCalls, tc.want)
			}
		})
	}

	// Verify observer's write in BeforeCommit committed atomically.
	exists, err := raw.Exists(ctx, pendingKey)
	if err != nil || !exists {
		t.Fatalf("expected observer write to commit atomically, exists=%v err=%v", exists, err)
	}
}

func TestWriteObserver_GeneratedID(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}

	rec1 := record.NewRecordWithData(record.NewIncompleteKey("items", reflect.String, nil), map[string]any{"n": 1})
	rec2 := record.NewRecordWithData(record.NewIncompleteKey("items", reflect.String, nil), map[string]any{"n": 2})
	rec3 := record.NewRecordWithData(record.NewIncompleteKey("items", reflect.String, nil), map[string]any{"n": 3})

	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Insert(ctx, rec1, dal.WithAdapterGeneratedID()); err != nil {
			return err
		}
		return tx.InsertMulti(ctx, []record.Record{rec2, rec3}, dal.WithAdapterGeneratedID())
	}); err != nil {
		t.Fatal(err)
	}

	for i, rec := range []record.Record{rec1, rec2, rec3} {
		if rec.Key().ID == nil || rec.Key().ID == "" {
			t.Fatalf("rec%d ID not generated", i+1)
		}
	}
	want := []string{rec1.Key().String(), rec2.Key().String(), rec3.Key().String()}
	if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), want) {
		t.Fatalf("BeforeCommit = %v, want %v", obs.beforeCalls, want)
	}
	if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
		t.Fatalf("AfterCommit = %v, want %v", obs.afterCalls, want)
	}
}

func TestWriteObserver_DuplicatesPreserveFirstWrittenOrder(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}

	p1 := record.NewKeyWithID("spaces", "s1")
	p2 := record.NewKeyWithID("spaces", "s2")
	kA1 := record.NewKeyWithParentAndID(p1, "lists", "l1")
	kA2 := record.NewKeyWithParentAndID(record.NewKeyWithID("spaces", "s1"), "lists", "l1") // distinct pointer, same path
	kB := record.NewKeyWithParentAndID(p2, "lists", "l1")                                   // same leaf ID, different parent
	kC := record.NewKeyWithID("items", "c")

	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, record.NewRecordWithData(kA1, map[string]any{"v": 1})); err != nil {
			return err
		}
		if err := tx.Set(ctx, record.NewRecordWithData(kB, map[string]any{"v": 1})); err != nil {
			return err
		}
		if err := tx.Set(ctx, record.NewRecordWithData(kA2, map[string]any{"v": 2})); err != nil {
			return err
		}
		if err := tx.Set(ctx, record.NewRecordWithData(kC, map[string]any{"v": 1})); err != nil {
			return err
		}
		return tx.Delete(ctx, kA2)
	}); err != nil {
		t.Fatal(err)
	}

	want := []string{"spaces/s1/lists/l1", "spaces/s2/lists/l1", "items/c"}
	if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), want) {
		t.Fatalf("BeforeCommit = %v, want %v", keyStrings(obs.beforeCalls[0]), want)
	}
	if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
		t.Fatalf("AfterCommit = %v, want %v", keyStrings(obs.afterCalls[0]), want)
	}
}

func TestWriteObserver_FailedSingleWritesAreNotReported(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	writeErr := errors.New("write failed")

	methods := []struct {
		name string
		call func(ctx context.Context, tx dal.ReadwriteTransaction) error
	}{
		{"Set", func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "bad"), map[string]any{"n": 1}))
		}},
		{"Insert", func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Insert(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "bad"), map[string]any{"n": 1}))
		}},
		{"Update", func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Update(ctx, record.NewKeyWithID("items", "bad"), []update.Update{update.ByFieldName("n", 2)})
		}},
		{"UpdateRecord", func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.UpdateRecord(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "bad"), map[string]any{"n": 1}), []update.Update{update.ByFieldName("n", 2)})
		}},
		{"Delete", func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(ctx, record.NewKeyWithID("items", "bad"))
		}},
	}

	for _, m := range methods {
		t.Run(m.name, func(t *testing.T) {
			obs := &spyObserver{}
			setTestObserver(t, obs)

			stub := &stubTxDB{
				DB: raw,
				runRW: func(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
					return raw.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
						return f(ctx, &failingWriteTx{ReadwriteTransaction: tx, failMethod: m.name, failErr: writeErr})
					}, options...)
				},
			}
			db, err := GetSneatDB(WithSneatDB(ctx, stub))
			if err != nil {
				t.Fatal(err)
			}

			// Caller swallows the write error and commits: failed single write must not be reported.
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				if err := m.call(ctx, tx); !errors.Is(err, writeErr) {
					t.Fatalf("expected %v, got %v", writeErr, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if len(obs.beforeCalls) != 0 || len(obs.afterCalls) != 0 {
				t.Fatalf("failed %s was reported: before=%v after=%v", m.name, obs.beforeCalls, obs.afterCalls)
			}
		})
	}
}

type partialMultiWriteTx struct {
	dal.ReadwriteTransaction
	partialErr error
}

func (t *partialMultiWriteTx) SetMulti(ctx context.Context, records []record.Record) error {
	if err := t.Set(ctx, records[0]); err != nil {
		return err
	}
	return t.partialErr
}

func (t *partialMultiWriteTx) InsertMulti(ctx context.Context, records []record.Record, opts ...dal.InsertOption) error {
	if err := t.Insert(ctx, records[0], opts...); err != nil {
		return err
	}
	return t.partialErr
}

func (t *partialMultiWriteTx) UpdateMulti(ctx context.Context, keys []*record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	if err := t.Update(ctx, keys[0], updates, preconditions...); err != nil {
		return err
	}
	return t.partialErr
}

func (t *partialMultiWriteTx) DeleteMulti(ctx context.Context, keys []*record.Key) error {
	if err := t.Delete(ctx, keys[0]); err != nil {
		return err
	}
	return t.partialErr
}

func TestWriteObserver_PartialMultiWritesWithIgnoredError(t *testing.T) {
	ctx := context.Background()
	partialErr := errors.New("partial multi write failed")

	newPartialDB := func(raw dal.DB) dal.DB {
		return &stubTxDB{
			DB: raw,
			runRW: func(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
				return raw.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
					return f(ctx, &partialMultiWriteTx{ReadwriteTransaction: tx, partialErr: partialErr})
				}, options...)
			},
		}
	}

	t.Run("SetMulti", func(t *testing.T) {
		raw := sneatmemdb.New()
		obs := &spyObserver{}
		setTestObserver(t, obs)

		db, err := GetSneatDB(WithSneatDB(ctx, newPartialDB(raw)))
		if err != nil {
			t.Fatal(err)
		}
		k1 := record.NewKeyWithID("items", "sm1")
		k2 := record.NewKeyWithID("items", "sm2")
		recs := []record.Record{
			record.NewRecordWithData(k1, map[string]any{"n": 1}),
			record.NewRecordWithData(k2, map[string]any{"n": 2}),
			nil,
			record.NewRecordWithoutKey(map[string]any{"n": 3}),
		}
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			if err := tx.SetMulti(ctx, recs); !errors.Is(err, partialErr) {
				t.Fatalf("expected %v, got %v", partialErr, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if exists, err := raw.Exists(ctx, k1); err != nil || !exists {
			t.Fatalf("staged record %s missing: exists=%v err=%v", k1, exists, err)
		}
		want := []string{"items/sm1", "items/sm2"}
		if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), want) {
			t.Fatalf("BeforeCommit = %v, want [%v]", obs.beforeCalls, want)
		}
		if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
			t.Fatalf("AfterCommit = %v, want [%v]", obs.afterCalls, want)
		}
	})

	t.Run("InsertMulti", func(t *testing.T) {
		raw := sneatmemdb.New()
		obs := &spyObserver{}
		setTestObserver(t, obs)

		db, err := GetSneatDB(WithSneatDB(ctx, newPartialDB(raw)))
		if err != nil {
			t.Fatal(err)
		}
		rec1 := record.NewRecordWithData(record.NewIncompleteKey("items", reflect.String, nil), map[string]any{"n": 1})
		rec2 := record.NewRecordWithData(record.NewIncompleteKey("items", reflect.String, nil), map[string]any{"n": 2})
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			if err := tx.InsertMulti(ctx, []record.Record{rec1, rec2}, dal.WithAdapterGeneratedID()); !errors.Is(err, partialErr) {
				t.Fatalf("expected %v, got %v", partialErr, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if rec1.Key().ID == nil || rec1.Key().ID == "" {
			t.Fatal("rec1 ID was not generated")
		}
		if rec2.Key().ID != nil {
			t.Fatalf("expected rec2 key to remain incomplete, got %v", rec2.Key().ID)
		}
		if exists, err := raw.Exists(ctx, rec1.Key()); err != nil || !exists {
			t.Fatalf("staged insert %s missing: exists=%v err=%v", rec1.Key(), exists, err)
		}
		want := []string{rec1.Key().String()}
		if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), want) {
			t.Fatalf("BeforeCommit = %v, want [%v]", obs.beforeCalls, want)
		}
		if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
			t.Fatalf("AfterCommit = %v, want [%v]", obs.afterCalls, want)
		}
	})

	t.Run("UpdateMulti", func(t *testing.T) {
		raw := sneatmemdb.New()
		obs := &spyObserver{}
		setTestObserver(t, obs)

		k1 := record.NewKeyWithID("items", "um1")
		k2 := record.NewKeyWithID("items", "um2")
		for _, k := range []*record.Key{k1, k2} {
			if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(k, map[string]any{"n": 1})); err != nil {
				t.Fatal(err)
			}
		}

		db, err := GetSneatDB(WithSneatDB(ctx, newPartialDB(raw)))
		if err != nil {
			t.Fatal(err)
		}
		keys := []*record.Key{k1, k2, nil, record.NewKeyWithID("items", "")}
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			if err := tx.UpdateMulti(ctx, keys, []update.Update{update.ByFieldName("n", 2)}); !errors.Is(err, partialErr) {
				t.Fatalf("expected %v, got %v", partialErr, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var got struct{ N int }
		if err := raw.Get(ctx, record.NewRecordWithData(k1, &got)); err != nil || got.N != 2 {
			t.Fatalf("staged update %s not committed: data=%+v err=%v", k1, got, err)
		}
		want := []string{"items/um1", "items/um2"}
		if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), want) {
			t.Fatalf("BeforeCommit = %v, want [%v]", obs.beforeCalls, want)
		}
		if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
			t.Fatalf("AfterCommit = %v, want [%v]", obs.afterCalls, want)
		}
	})

	t.Run("DeleteMulti", func(t *testing.T) {
		raw := sneatmemdb.New()
		obs := &spyObserver{}
		setTestObserver(t, obs)

		k1 := record.NewKeyWithID("items", "dm1")
		k2 := record.NewKeyWithID("items", "dm2")
		for _, k := range []*record.Key{k1, k2} {
			if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(k, map[string]any{"n": 1})); err != nil {
				t.Fatal(err)
			}
		}

		db, err := GetSneatDB(WithSneatDB(ctx, newPartialDB(raw)))
		if err != nil {
			t.Fatal(err)
		}
		incompleteParentKey := record.NewKeyWithParentAndID(record.NewIncompleteKey("spaces", reflect.String, nil), "items", "orphan")
		if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			if err := tx.DeleteMulti(ctx, []*record.Key{k1, k2, incompleteParentKey}); !errors.Is(err, partialErr) {
				t.Fatalf("expected %v, got %v", partialErr, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if exists, err := raw.Exists(ctx, k1); err != nil || exists {
			t.Fatalf("staged delete %s still exists: exists=%v err=%v", k1, exists, err)
		}
		want := []string{"items/dm1", "items/dm2"}
		if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), want) {
			t.Fatalf("BeforeCommit = %v, want [%v]", obs.beforeCalls, want)
		}
		if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
			t.Fatalf("AfterCommit = %v, want [%v]", obs.afterCalls, want)
		}
	})
}

func TestWriteObserver_NoWritesCallsNeitherMethod(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		_, err := tx.Exists(ctx, record.NewKeyWithID("items", "missing"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs.beforeCalls) != 0 || len(obs.afterCalls) != 0 {
		t.Fatalf("expected no observer calls for read-only tx, got before=%v after=%v", obs.beforeCalls, obs.afterCalls)
	}
}

func TestWriteObserver_CallerErrorCallsNeitherMethod(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	callerErr := errors.New("caller failed")
	k := record.NewKeyWithID("items", "rolled-back")
	err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, record.NewRecordWithData(k, map[string]any{"n": 1})); err != nil {
			return err
		}
		return callerErr
	})
	if !errors.Is(err, callerErr) {
		t.Fatalf("expected %v, got %v", callerErr, err)
	}
	if len(obs.beforeCalls) != 0 || len(obs.afterCalls) != 0 {
		t.Fatalf("expected no observer calls on caller error, got before=%v after=%v", obs.beforeCalls, obs.afterCalls)
	}
	if exists, _ := raw.Exists(ctx, k); exists {
		t.Fatal("write should have been rolled back")
	}
}

func TestWriteObserver_RetryStartsWithEmptyList(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	// Seed a key to trigger a real deterministic optimistic-concurrency conflict
	// on attempt 1 in sneatmemdb without sleeps.
	sharedKey := record.NewKeyWithID("items", "shared")
	if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(sharedKey, map[string]any{"v": 0})); err != nil {
		t.Fatal(err)
	}

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		attempts++
		var data map[string]any
		if err := tx.Get(txCtx, record.NewRecordWithData(sharedKey, &data)); err != nil {
			return err
		}
		if attempts == 1 {
			// Advance sharedKey outside the transaction so commit conflicts and retries.
			if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(sharedKey, map[string]any{"v": 1})); err != nil {
				return err
			}
			return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("items", "attempt-1"), map[string]any{"n": 1}))
		}
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("items", "attempt-2"), map[string]any{"n": 2}))
	}); err != nil {
		t.Fatal(err)
	}

	if attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
	if len(obs.beforeCalls) != 2 {
		t.Fatalf("expected 2 BeforeCommit calls, got %d: %v", len(obs.beforeCalls), obs.beforeCalls)
	}
	if !slices.Equal(keyStrings(obs.beforeCalls[0]), []string{"items/attempt-1"}) {
		t.Fatalf("attempt 1 BeforeCommit = %v", keyStrings(obs.beforeCalls[0]))
	}
	if !slices.Equal(keyStrings(obs.beforeCalls[1]), []string{"items/attempt-2"}) {
		t.Fatalf("attempt 2 BeforeCommit = %v (must not include attempt 1 keys)", keyStrings(obs.beforeCalls[1]))
	}
	if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), []string{"items/attempt-2"}) {
		t.Fatalf("AfterCommit = %v, want [[items/attempt-2]]", obs.afterCalls)
	}
	if exists, _ := raw.Exists(ctx, record.NewKeyWithID("items", "attempt-1")); exists {
		t.Fatal("aborted attempt-1 key should not exist")
	}
	if exists, _ := raw.Exists(ctx, record.NewKeyWithID("items", "attempt-2")); !exists {
		t.Fatal("committed attempt-2 key should exist")
	}

	// Retry where attempt 1 wrote a key and attempt 2 makes no writes:
	// AfterCommit must not fire with stale keys from attempt 1.
	obs.beforeCalls = nil
	obs.afterCalls = nil
	attempts = 0
	if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		attempts++
		var data map[string]any
		if err := tx.Get(txCtx, record.NewRecordWithData(sharedKey, &data)); err != nil {
			return err
		}
		if attempts == 1 {
			if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(sharedKey, map[string]any{"v": 2})); err != nil {
				return err
			}
			return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("items", "stale-1"), map[string]any{"n": 1}))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs.beforeCalls) != 1 || len(obs.afterCalls) != 0 {
		t.Fatalf("expected 1 BeforeCommit and 0 AfterCommit, got before=%v after=%v", obs.beforeCalls, obs.afterCalls)
	}
}

func TestWriteObserver_ObserverErrorAbortsAndSkipsAfterCommit(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obsErr := errors.New("observer rejected")
	userKey := record.NewKeyWithID("items", "u1")
	obsKey := record.NewKeyWithID("pending", "p1")

	obs := &spyObserver{
		beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
			if err := tx.Set(ctx, record.NewRecordWithData(obsKey, map[string]any{"n": 1})); err != nil {
				return err
			}
			return obsErr
		},
	}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(userKey, map[string]any{"n": 1}))
	})
	if !errors.Is(err, obsErr) {
		t.Fatalf("expected %v, got %v", obsErr, err)
	}
	if len(obs.beforeCalls) != 1 {
		t.Fatalf("expected 1 BeforeCommit call, got %d", len(obs.beforeCalls))
	}
	if len(obs.afterCalls) != 0 {
		t.Fatalf("AfterCommit must not be called on observer error, got %v", obs.afterCalls)
	}
	if exists, _ := raw.Exists(ctx, userKey); exists {
		t.Fatal("user write was committed despite observer error")
	}
	if exists, _ := raw.Exists(ctx, obsKey); exists {
		t.Fatal("observer write was committed despite observer error")
	}
}

func TestWriteObserver_CommitErrorSkipsAfterCommit(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	commitErr := errors.New("commit failed")
	stub := &stubTxDB{
		DB: raw,
		runRW: func(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
			return raw.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				if err := f(ctx, tx); err != nil {
					return err
				}
				return commitErr
			}, options...)
		},
	}

	db, err := GetSneatDB(WithSneatDB(ctx, stub))
	if err != nil {
		t.Fatal(err)
	}
	err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "k1"), map[string]any{"n": 1}))
	})
	if !errors.Is(err, commitErr) {
		t.Fatalf("expected %v, got %v", commitErr, err)
	}
	if len(obs.beforeCalls) != 1 {
		t.Fatalf("expected 1 BeforeCommit call, got %d", len(obs.beforeCalls))
	}
	if len(obs.afterCalls) != 0 {
		t.Fatalf("AfterCommit must not be called on commit error, got %v", obs.afterCalls)
	}
}

func TestWriteObserver_ObserverWritesSameCommitAndNotObservedAgain(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()

	// Pre-populate a config record so BeforeCommit proves db reads work outside the transaction
	// even after the caller has already written to tx (which would fail on tx under FirestoreProfile).
	cfgKey := record.NewKeyWithID("spaces", "s1")
	if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(cfgKey, map[string]any{"connected": true})); err != nil {
		t.Fatal(err)
	}

	userKey := record.NewKeyWithID("items", "milk")
	pendingKey1 := record.NewKeyWithID("pending", "p1")
	pendingKey2 := record.NewKeyWithID("pending", "p2")
	var readConnected bool

	obs := &spyObserver{
		beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
			// Read outside the transaction via db.
			var cfg map[string]any
			if err := db.Get(ctx, record.NewRecordWithData(cfgKey, &cfg)); err != nil {
				return fmt.Errorf("db.Get in BeforeCommit failed: %w", err)
			}
			readConnected, _ = cfg["connected"].(bool)

			// Write directly through tx and through the tx stored in ctx.
			if err := tx.Set(ctx, record.NewRecordWithData(pendingKey1, map[string]any{"k": keys[0].String()})); err != nil {
				return err
			}
			gotTx := dal.GetTransaction(ctx)
			if gotTx != tx {
				return fmt.Errorf("dal.GetTransaction(ctx) = %T, want raw tx %T", gotTx, tx)
			}
			if _, isObserved := gotTx.(*observedTx); isObserved {
				return errors.New("BeforeCommit ctx transaction must be the raw tx, not *observedTx")
			}
			ctxTx, ok := gotTx.(dal.ReadwriteTransaction)
			if !ok {
				return errors.New("BeforeCommit ctx missing ReadwriteTransaction")
			}
			if err := ctxTx.Set(ctx, record.NewRecordWithData(pendingKey2, map[string]any{"k": keys[0].String()})); err != nil {
				return err
			}
			// Mutating the slice passed to BeforeCommit must not corrupt AfterCommit's keys.
			keys[0] = record.NewKeyWithID("mutated", "x")
			return nil
		},
	}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(userKey, map[string]any{"title": "Milk"}))
	}); err != nil {
		t.Fatal(err)
	}

	if !readConnected {
		t.Fatal("BeforeCommit did not read connected=true from db")
	}
	for _, k := range []*record.Key{userKey, pendingKey1, pendingKey2} {
		if exists, err := raw.Exists(ctx, k); err != nil || !exists {
			t.Fatalf("expected %s to exist in same commit, exists=%v err=%v", k, exists, err)
		}
	}
	if len(obs.beforeCalls) != 1 || !slices.Equal(keyStrings(obs.beforeCalls[0]), []string{"items/milk"}) {
		t.Fatalf("BeforeCommit calls = %v, want [[items/milk]]", obs.beforeCalls)
	}
	if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), []string{"items/milk"}) {
		t.Fatalf("AfterCommit calls = %v, want [[items/milk]]", obs.afterCalls)
	}
}

func TestWriteObserver_DefaultAndContextProviders(t *testing.T) {
	ctx := context.Background()
	defaultSneatDBProviderMu.RLock()
	prevProvider := defaultSneatDBProvider
	defaultSneatDBProviderMu.RUnlock()
	t.Cleanup(func() { SetDefaultSneatDBProvider(prevProvider) })

	obs := &spyObserver{}
	setTestObserver(t, obs)

	defaultRaw := sneatmemdb.New()
	SetDefaultSneatDBProvider(func(context.Context) (dal.DB, error) { return defaultRaw, nil })

	dbDefault, err := GetSneatDB(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := dbDefault.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "default"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}

	ctxRaw := sneatmemdb.New()
	dbCtx, err := GetSneatDB(WithSneatDBProvider(ctx, func(context.Context) (dal.DB, error) { return ctxRaw, nil }))
	if err != nil {
		t.Fatal(err)
	}
	if err := dbCtx.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("items", "ctx"), map[string]any{"n": 2}))
	}); err != nil {
		t.Fatal(err)
	}

	if len(obs.afterCalls) != 2 {
		t.Fatalf("expected 2 AfterCommit calls, got %d", len(obs.afterCalls))
	}
	if !slices.Equal(keyStrings(obs.afterCalls[0]), []string{"items/default"}) {
		t.Fatalf("default provider keys = %v", obs.afterCalls[0])
	}
	if !slices.Equal(keyStrings(obs.afterCalls[1]), []string{"items/ctx"}) {
		t.Fatalf("context provider keys = %v", obs.afterCalls[1])
	}
}

func TestWriteObserver_FirestoreGuardStillRefusesUnapprovedRoot(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	firestoreDB := firestoreWriteNamedDB{DB: raw, WriteSession: raw.(dal.WriteSession)}
	db, err := GetSneatDB(WithSneatDB(ctx, firestoreDB))
	if err != nil {
		t.Fatal(err)
	}

	badRec := record.NewRecordWithData(record.NewKeyWithID("unapprovedRoot", "bad"), map[string]any{"n": 1})
	err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, badRec)
	})
	if !errors.Is(err, access.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied via tx, got %v", err)
	}
	if err := db.(dal.WriteSession).Set(ctx, badRec); !errors.Is(err, access.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied via WriteSession, got %v", err)
	}
	if len(obs.beforeCalls) != 0 || len(obs.afterCalls) != 0 {
		t.Fatalf("denied writes must not trigger observer, before=%v after=%v", obs.beforeCalls, obs.afterCalls)
	}

	// Approved write succeeds and is observed.
	goodKey := record.NewKeyWithID("spaces", "s1")
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(goodKey, map[string]any{"title": "Family"}))
	}); err != nil {
		t.Fatalf("approved write failed: %v", err)
	}
	if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), []string{"spaces/s1"}) {
		t.Fatalf("approved write not observed: %v", obs.afterCalls)
	}

	// Observer writing to an unapproved root inside BeforeCommit is also refused.
	obs.beforeCalls = nil
	obs.afterCalls = nil
	obs.beforeHook = func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
		return tx.Set(ctx, badRec)
	}
	err = db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("spaces", "s2"), map[string]any{"title": "Personal"}))
	})
	if !errors.Is(err, access.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for observer unapproved write, got %v", err)
	}
	if len(obs.afterCalls) != 0 {
		t.Fatalf("AfterCommit must not run when observer write is denied: %v", obs.afterCalls)
	}
}

// Pins the documented contract: a caller's narrower policy also covers what the
// observer reads through db and writes through tx, and a refusal aborts the
// caller's transaction instead of losing the observer's record.
func TestWriteObserver_CallerPolicyAlsoCoversObserver(t *testing.T) {
	ctx := context.Background()
	callerKey := record.NewKeyWithID("spaces", "s1")
	readKey := record.NewKeyWithID("users", "u1")
	writtenKey := record.NewKeyWithID("users", "u2")
	for _, tc := range []struct {
		name          string
		observerMay   access.Operations
		wantReadError bool
		refused       bool
	}{
		{"read_refused", access.Set, true, true},
		{"write_refused", access.Get, false, true},
		{"both_allowed", access.Get | access.Set, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := sneatmemdb.New()
			if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(readKey, map[string]any{"n": 1})); err != nil {
				t.Fatal(err)
			}
			var readErr error
			obs := &spyObserver{beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, _ []*record.Key) error {
				var data map[string]any
				if readErr = db.Get(ctx, record.NewRecordWithData(readKey, &data)); readErr != nil {
					return readErr
				}
				return tx.Set(ctx, record.NewRecordWithData(writtenKey, map[string]any{"n": 2}))
			}}
			setTestObserver(t, obs)
			db, err := GetSneatDB(WithSneatDB(ctx, firestoreWriteNamedDB{DB: raw, WriteSession: raw.(dal.WriteSession)}))
			if err != nil {
				t.Fatal(err)
			}
			policy, err := access.NewPolicy("caller",
				access.Collection("spaces", access.Allow(access.Set)),
				access.Collection("users", access.Allow(tc.observerMay)))
			if err != nil {
				t.Fatal(err)
			}
			err = db.RunReadwriteTransaction(access.WithPolicy(ctx, policy), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Set(ctx, record.NewRecordWithData(callerKey, map[string]any{"title": "Family"}))
			})
			if errors.Is(err, access.ErrAccessDenied) != tc.refused || !tc.refused && err != nil {
				t.Fatalf("err = %v, want refused = %v", err, tc.refused)
			}
			if (readErr != nil) != tc.wantReadError {
				t.Fatalf("observer read error = %v, want one = %v", readErr, tc.wantReadError)
			}
			for _, key := range []*record.Key{callerKey, writtenKey} {
				if exists, err := raw.Exists(ctx, key); err != nil || exists == tc.refused {
					t.Fatalf("%s: exists = %v, err = %v, want exists = %v", key, exists, err, !tc.refused)
				}
			}
			if committed := len(obs.afterCalls) == 1; committed == tc.refused {
				t.Fatalf("AfterCommit calls = %d, refused = %v", len(obs.afterCalls), tc.refused)
			}
		})
	}
}

func TestWriteObserver_ContextTransactionReadsSelectAndNestedUse(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	// Seed one record to exercise reads, queries, and Select.
	seedKey := record.NewKeyWithID("spaces", "s1")
	if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(seedKey, map[string]any{"title": "Family"})); err != nil {
		t.Fatal(err)
	}

	// 1. Optional Select on DB and tx (both when underlying implements Select and when it does not).
	dbWithSelect, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	q := dal.From(dal.NewRootCollectionRef("spaces", "")).NewQuery().SelectKeysOnly(reflect.String)
	type selector interface {
		Select(context.Context, dal.Query) (dal.Reader, error)
	}
	if r, err := dbWithSelect.(selector).Select(ctx, q); err != nil {
		t.Fatalf("dbWithSelect.Select failed: %v", err)
	} else {
		_ = r.Close()
	}

	// A DB that embeds dal.DB (interface) does not implement Select -> fallback to ExecuteQueryToRecordsReader.
	dbWithoutSelect, err := GetSneatDB(WithSneatDB(ctx, &stubTxDB{
		DB: raw,
		runRW: func(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
			return raw.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return f(ctx, &failingWriteTx{ReadwriteTransaction: tx, id: "tx-42", opts: dal.NewTransactionOptions(options...)})
			}, options...)
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := dbWithoutSelect.(selector).Select(ctx, q); err != nil {
		t.Fatalf("dbWithoutSelect.Select fallback failed: %v", err)
	} else {
		_ = r.Close()
	}

	// Reads & readonly tx pass through unchanged without calling observer.
	if exists, err := dbWithSelect.Exists(ctx, seedKey); err != nil || !exists {
		t.Fatalf("db.Exists failed: exists=%v err=%v", exists, err)
	}
	if err := dbWithSelect.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		_, err := tx.Exists(ctx, seedKey)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs.beforeCalls) != 0 || len(obs.afterCalls) != 0 {
		t.Fatalf("reads should not trigger observer: before=%v after=%v", obs.beforeCalls, obs.afterCalls)
	}

	// 2. Transaction in context, ID(), Options(), tx.Select (with and without underlying Select),
	//    nested transaction rejection, and independent nested transaction.
	if err := dbWithSelect.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		if dal.GetTransaction(txCtx) != tx {
			t.Fatal("dal.GetTransaction(txCtx) did not return observed tx")
		}
		if r, err := tx.(selector).Select(txCtx, q); err != nil {
			return err
		} else {
			_ = r.Close()
		}
		// Nested tx on txCtx must still be rejected by the underlying DB.
		if err := dbWithSelect.RunReadwriteTransaction(txCtx, func(context.Context, dal.ReadwriteTransaction) error {
			return nil
		}); !errors.Is(err, sneatmemdb.ErrNestedTransaction) {
			t.Fatalf("expected ErrNestedTransaction, got %v", err)
		}
		// Independent transaction on non-transactional ctx is observed independently.
		if err := dbWithSelect.RunReadwriteTransaction(ctx, func(innerCtx context.Context, innerTx dal.ReadwriteTransaction) error {
			return innerTx.Set(innerCtx, record.NewRecordWithData(record.NewKeyWithID("other", "independent"), map[string]any{"n": 1}))
		}); err != nil {
			return err
		}
		// Write via dal.GetTransaction(txCtx) must be observed.
		ctxTx := dal.GetTransaction(txCtx).(dal.ReadwriteTransaction)
		return ctxTx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "from-ctx"), map[string]any{"n": 2}))
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs.afterCalls) != 2 {
		t.Fatalf("expected 2 AfterCommit calls (independent + outer), got %v", obs.afterCalls)
	}
	if !slices.Equal(keyStrings(obs.afterCalls[0]), []string{"other/independent"}) ||
		!slices.Equal(keyStrings(obs.afterCalls[1]), []string{"spaces/from-ctx"}) {
		t.Fatalf("unexpected independent/outer keys: %v", obs.afterCalls)
	}

	// tx.ID(), tx.Options(), and tx.Select fallback when underlying tx lacks Select.
	if err := dbWithoutSelect.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		if tx.ID() != "tx-42" {
			t.Fatalf("tx.ID() = %q, want tx-42", tx.ID())
		}
		if tx.Options().Message() != "hello" {
			t.Fatalf("tx.Options().Message() = %q, want hello", tx.Options().Message())
		}
		if r, err := tx.(selector).Select(txCtx, q); err != nil {
			return err
		} else {
			_ = r.Close()
		}
		return nil
	}, dal.TxWithMessage("hello")); err != nil {
		t.Fatal(err)
	}

	// 3. Re-wrapping an already-observed Firestore DB via WithSneatDB returns it
	//    as-is, observes once, and keeps the root-placement guard active.
	obs.beforeCalls = nil
	obs.afterCalls = nil
	firestoreDB := firestoreWriteNamedDB{DB: raw, WriteSession: raw.(dal.WriteSession)}
	firstWrapped, err := GetSneatDB(WithSneatDB(ctx, firestoreDB))
	if err != nil {
		t.Fatal(err)
	}
	doubleWrapped, err := GetSneatDB(WithSneatDB(ctx, firstWrapped))
	if err != nil {
		t.Fatal(err)
	}
	if doubleWrapped != firstWrapped {
		t.Fatalf("expected already-observed Firestore DB to be returned as-is: %T -> %T", firstWrapped, doubleWrapped)
	}
	if err := doubleWrapped.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "once"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs.beforeCalls) != 1 || len(obs.afterCalls) != 1 {
		t.Fatalf("double-wrapped DB observed %d/%d times, want 1/1", len(obs.beforeCalls), len(obs.afterCalls))
	}
	if err := doubleWrapped.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("unapprovedRoot", "bad"), map[string]any{"n": 1}))
	}); !errors.Is(err, access.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied on re-used observed Firestore DB, got %v", err)
	}
}

func TestWriteObserver_ConcurrentTransactionsUnderRace(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()

	var (
		mu       sync.Mutex
		seenKeys = make(map[string]int)
	)
	obs := &spyObserver{
		beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
			if len(keys) != 1 {
				return fmt.Errorf("expected 1 key, got %d", len(keys))
			}
			noteKey := record.NewKeyWithID("pending", fmt.Sprintf("%v", keys[0].ID))
			return tx.Set(ctx, record.NewRecordWithData(noteKey, map[string]any{"src": keys[0].String()}))
		},
		afterHook: func(ctx context.Context, keys []*record.Key) {
			mu.Lock()
			for _, k := range keys {
				seenKeys[k.String()]++
			}
			mu.Unlock()
		},
	}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// Exercise concurrent GetSneatDB reads alongside transactions.
			localDB, err := GetSneatDB(WithSneatDB(ctx, raw))
			if err != nil {
				errs <- err
				return
			}
			key := record.NewKeyWithID("items", fmt.Sprintf("w-%d", id))
			target := db
			if id%2 == 1 {
				target = localDB
			}
			if err := target.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Set(ctx, record.NewRecordWithData(key, map[string]any{"worker": id}))
			}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent tx failed: %v", err)
	}

	if len(seenKeys) != workers {
		t.Fatalf("expected %d distinct observed keys, got %d", workers, len(seenKeys))
	}
	for i := range workers {
		k := fmt.Sprintf("items/w-%d", i)
		if seenKeys[k] != 1 {
			t.Fatalf("key %s observed %d times, want 1", k, seenKeys[k])
		}
		exists, err := raw.Exists(ctx, record.NewKeyWithID("pending", fmt.Sprintf("w-%d", i)))
		if err != nil || !exists {
			t.Fatalf("pending note for %s missing: exists=%v err=%v", k, exists, err)
		}
	}
}

func TestWriteObserver_ConcurrentSetAndGetUnderRace(t *testing.T) {
	t.Cleanup(func() { SetSneatDBWriteObserver(nil) })
	ctx := context.Background()
	raw := sneatmemdb.New()
	obs := &spyObserver{}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func(id int) {
			defer wg.Done()
			if id%2 == 0 {
				SetSneatDBWriteObserver(obs)
			} else {
				SetSneatDBWriteObserver(nil)
			}
		}(i)
		go func() {
			defer wg.Done()
			_, _ = GetSneatDB(WithSneatDB(ctx, raw))
		}()
	}
	wg.Wait()
}

func TestWriteObserver_DoesNotRewrapObservedDB(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	setTestObserver(t, &spyObserver{})

	firstWS, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	secondWS, err := GetSneatDB(WithSneatDB(ctx, firstWS))
	if err != nil {
		t.Fatal(err)
	}
	if secondWS != firstWS {
		t.Fatalf("expected already-observed WriteSession DB not to be wrapped again: %T -> %T", firstWS, secondWS)
	}

	firstNonWS, err := GetSneatDB(WithSneatDB(ctx, &stubTxDB{DB: raw}))
	if err != nil {
		t.Fatal(err)
	}
	secondNonWS, err := GetSneatDB(WithSneatDB(ctx, firstNonWS))
	if err != nil {
		t.Fatal(err)
	}
	if secondNonWS != firstNonWS {
		t.Fatalf("expected already-observed DB not to be wrapped again: %T -> %T", firstNonWS, secondNonWS)
	}
}

func TestWriteObserver_SeparateTxFromNonTransactionalContextUnderFirestoreGuard(t *testing.T) {
	ctx := context.Background()
	raw1 := sneatmemdb.New()
	raw2 := sneatmemdb.New()
	obs := &spyObserver{}
	setTestObserver(t, obs)

	// Emulate a backend that passes callCtx into access.SecureDB's callback without
	// dalgo2memory's global nested-tx marker, so access.SecureDB stores callCtx as
	// the non-transactional context (as happens on Firestore).
	firestoreDB1 := firestoreWriteNamedDB{
		DB: &stubTxDB{
			DB: raw1,
			runRW: func(callCtx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
				return raw1.RunReadwriteTransaction(callCtx, func(_ context.Context, tx dal.ReadwriteTransaction) error {
					return f(callCtx, tx)
				}, options...)
			},
		},
		WriteSession: raw1.(dal.WriteSession),
	}
	firestoreDB2 := firestoreWriteNamedDB{DB: raw2, WriteSession: raw2.(dal.WriteSession)}

	db1, err := GetSneatDB(WithSneatDB(ctx, firestoreDB1))
	if err != nil {
		t.Fatal(err)
	}
	db2, err := GetSneatDB(WithSneatDB(ctx, firestoreDB2))
	if err != nil {
		t.Fatal(err)
	}

	if err := db1.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		nonTxCtx := dal.GetNonTransactionalContext(txCtx)
		if err := db2.RunReadwriteTransaction(nonTxCtx, func(otherCtx context.Context, otherTx dal.ReadwriteTransaction) error {
			return otherTx.Set(otherCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "other"), map[string]any{"n": 1}))
		}); err != nil {
			return err
		}
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "primary"), map[string]any{"n": 2}))
	}); err != nil {
		t.Fatal(err)
	}

	want := [][]string{
		{"spaces/other"},
		{"spaces/primary"},
	}
	if len(obs.beforeCalls) != len(want) {
		t.Fatalf("BeforeCommit calls = %v, want %v", obs.beforeCalls, want)
	}
	if len(obs.afterCalls) != len(want) {
		t.Fatalf("AfterCommit calls = %v, want %v", obs.afterCalls, want)
	}
	for i, w := range want {
		if !slices.Equal(keyStrings(obs.beforeCalls[i]), w) {
			t.Fatalf("BeforeCommit[%d] = %v, want %v", i, keyStrings(obs.beforeCalls[i]), w)
		}
		if !slices.Equal(keyStrings(obs.afterCalls[i]), w) {
			t.Fatalf("AfterCommit[%d] = %v, want %v", i, keyStrings(obs.afterCalls[i]), w)
		}
	}
}

type funcObserver struct {
	before func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error
	after  func(ctx context.Context, keys []*record.Key)
}

func (f funcObserver) BeforeCommit(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
	if f.before != nil {
		return f.before(ctx, db, tx, keys)
	}
	return nil
}

func (f funcObserver) AfterCommit(ctx context.Context, keys []*record.Key) {
	if f.after != nil {
		f.after(ctx, keys)
	}
}

func TestWriteObserver_ObserverChangedOrRemovedAfterFirstWrapping(t *testing.T) {
	ctx := context.Background()
	rawWS := sneatmemdb.New()
	rawNonWS := sneatmemdb.New()
	firestoreWS := firestoreWriteNamedDB{DB: rawWS, WriteSession: rawWS.(dal.WriteSession)}
	firestoreNonWS := firestoreNamedDB{DB: &stubTxDB{DB: rawNonWS}}

	obs1 := &spyObserver{}
	setTestObserver(t, obs1)

	firstWS, err := GetSneatDB(WithSneatDB(ctx, firestoreWS))
	if err != nil {
		t.Fatal(err)
	}
	firstNonWS, err := GetSneatDB(WithSneatDB(ctx, firestoreNonWS))
	if err != nil {
		t.Fatal(err)
	}

	assertDenied := func(t *testing.T, db dal.DB) {
		t.Helper()
		err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("unapprovedRoot", "bad"), map[string]any{"n": 1}))
		})
		if !errors.Is(err, access.ErrAccessDenied) {
			t.Fatalf("expected ErrAccessDenied, got %v", err)
		}
	}

	// Same observer: both *observedWriteDB and *observedDB are returned as-is and stay guarded.
	reusedNonWS, err := GetSneatDB(WithSneatDB(ctx, firstNonWS))
	if err != nil {
		t.Fatal(err)
	}
	if reusedNonWS != firstNonWS {
		t.Fatalf("expected already-observed non-WriteSession Firestore DB to be returned as-is: %T -> %T", firstNonWS, reusedNonWS)
	}
	assertDenied(t, reusedNonWS)

	// Change observer to another instance of the same type: obs2 observes once, obs1 does not.
	obs2 := &spyObserver{}
	SetSneatDBWriteObserver(obs2)

	replacedWS, err := GetSneatDB(WithSneatDB(ctx, firstWS))
	if err != nil {
		t.Fatal(err)
	}
	replacedNonWS, err := GetSneatDB(WithSneatDB(ctx, firstNonWS))
	if err != nil {
		t.Fatal(err)
	}
	if err := replacedWS.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "obs2-ws"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}
	if err := replacedNonWS.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "obs2-nonws"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs1.beforeCalls) != 0 || len(obs1.afterCalls) != 0 {
		t.Fatalf("old observer should not be called after replacement: before=%v after=%v", obs1.beforeCalls, obs1.afterCalls)
	}
	wantObs2 := [][]string{{"spaces/obs2-ws"}, {"spaces/obs2-nonws"}}
	if len(obs2.beforeCalls) != 2 || len(obs2.afterCalls) != 2 {
		t.Fatalf("new observer calls = before:%v after:%v, want %v", obs2.beforeCalls, obs2.afterCalls, wantObs2)
	}
	for i, w := range wantObs2 {
		if !slices.Equal(keyStrings(obs2.afterCalls[i]), w) {
			t.Fatalf("obs2 AfterCommit[%d] = %v, want %v", i, keyStrings(obs2.afterCalls[i]), w)
		}
	}
	assertDenied(t, replacedWS)
	assertDenied(t, replacedNonWS)

	// Uncomparable observer value (struct with func fields) must not panic when reused
	// and must still observe once and stay guarded.
	var funcAfter [][]string
	uncompObs := funcObserver{
		after: func(_ context.Context, keys []*record.Key) {
			funcAfter = append(funcAfter, keyStrings(keys))
		},
	}
	SetSneatDBWriteObserver(uncompObs)

	firstUncomp, err := GetSneatDB(WithSneatDB(ctx, firstWS))
	if err != nil {
		t.Fatal(err)
	}
	secondUncomp, err := GetSneatDB(WithSneatDB(ctx, firstUncomp))
	if err != nil {
		t.Fatal(err)
	}
	if err := secondUncomp.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "uncomp"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}
	if len(funcAfter) != 1 || !slices.Equal(funcAfter[0], []string{"spaces/uncomp"}) {
		t.Fatalf("uncomparable observer AfterCommit = %v, want [[spaces/uncomp]]", funcAfter)
	}
	assertDenied(t, secondUncomp)

	// Remove observer: neither obs1 nor obs2 is called, and guard stays in place.
	obs1.beforeCalls = nil
	obs1.afterCalls = nil
	obs2.beforeCalls = nil
	obs2.afterCalls = nil
	SetSneatDBWriteObserver(nil)

	removedWS, err := GetSneatDB(WithSneatDB(ctx, firstWS))
	if err != nil {
		t.Fatal(err)
	}
	removedNonWS, err := GetSneatDB(WithSneatDB(ctx, firstNonWS))
	if err != nil {
		t.Fatal(err)
	}
	if err := removedWS.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "no-obs-ws"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}
	if err := removedNonWS.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(txCtx, record.NewRecordWithData(record.NewKeyWithID("spaces", "no-obs-nonws"), map[string]any{"n": 1}))
	}); err != nil {
		t.Fatal(err)
	}
	if len(obs1.beforeCalls) != 0 || len(obs1.afterCalls) != 0 || len(obs2.beforeCalls) != 0 || len(obs2.afterCalls) != 0 {
		t.Fatalf("removed observer must not be called: obs1=%v/%v obs2=%v/%v", obs1.beforeCalls, obs1.afterCalls, obs2.beforeCalls, obs2.afterCalls)
	}
	assertDenied(t, removedWS)
	assertDenied(t, removedNonWS)

	// Non-Firestore DB unwraps back to the original raw handle when observer is removed.
	rawPlain := sneatmemdb.New()
	SetSneatDBWriteObserver(obs1)
	wrappedPlain, err := GetSneatDB(WithSneatDB(ctx, rawPlain))
	if err != nil {
		t.Fatal(err)
	}
	SetSneatDBWriteObserver(nil)
	unwrappedPlain, err := GetSneatDB(WithSneatDB(ctx, wrappedPlain))
	if err != nil {
		t.Fatal(err)
	}
	if unwrappedPlain != rawPlain {
		t.Fatalf("expected unwrapped non-Firestore DB %T, got %T", rawPlain, unwrappedPlain)
	}
}

func TestWriteObserver_ReusedAndChangedKey(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()

	var beforeSnapshots []string
	obs := &spyObserver{
		beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
			beforeSnapshots = keyStrings(keys)
			// Mutate the keys passed to BeforeCommit; AfterCommit must stay intact.
			keys[0].ID = "corrupted-id"
			keys[0].Parent().ID = "corrupted-parent"
			return nil
		},
	}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}

	parent := record.NewKeyWithID("spaces", "s1")
	reused := record.NewKeyWithParentAndID(parent, "items", "first")
	fields := []record.FieldVal{{Name: "a", Value: "1"}}
	compKey := record.NewKeyWithFields("comp", fields...)

	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, record.NewRecordWithData(reused, map[string]any{"n": 1})); err != nil {
			return err
		}
		// Reuse the same key pointer with a different ID for a second write.
		reused.ID = "second"
		if err := tx.Set(ctx, record.NewRecordWithData(reused, map[string]any{"n": 2})); err != nil {
			return err
		}
		// Mutate both the reused key and its parent after writing.
		parent.ID = "s2"
		reused.ID = "third"

		if err := tx.Set(ctx, record.NewRecordWithData(compKey, map[string]any{"n": 3})); err != nil {
			return err
		}
		fields[0].Value = "mutated"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"spaces/s1/items/first",
		"spaces/s1/items/second",
		"comp/%5B{a 1}%5D",
	}
	if !slices.Equal(beforeSnapshots, want) {
		t.Fatalf("BeforeCommit keys = %v, want %v", beforeSnapshots, want)
	}
	if len(obs.afterCalls) != 1 || !slices.Equal(keyStrings(obs.afterCalls[0]), want) {
		t.Fatalf("AfterCommit keys = %v, want [%v]", obs.afterCalls, want)
	}
}

func TestWriteObserver_DirectWriteRolledBackWhenBeforeCommitFails(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	obsErr := errors.New("observer blocked direct write")

	updateKey := record.NewKeyWithID("direct", "u1")
	deleteKey := record.NewKeyWithID("direct", "d1")
	for _, k := range []*record.Key{updateKey, deleteKey} {
		if err := raw.(dal.WriteSession).Set(ctx, record.NewRecordWithData(k, map[string]any{"n": 1})); err != nil {
			t.Fatal(err)
		}
	}

	obs := &spyObserver{
		beforeHook: func(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error {
			return obsErr
		},
	}
	setTestObserver(t, obs)

	db, err := GetSneatDB(WithSneatDB(ctx, raw))
	if err != nil {
		t.Fatal(err)
	}
	ws := db.(dal.WriteSession)

	setKey := record.NewKeyWithID("direct", "s1")
	if err := ws.Set(ctx, record.NewRecordWithData(setKey, map[string]any{"n": 1})); !errors.Is(err, obsErr) {
		t.Fatalf("direct Set err = %v, want %v", err, obsErr)
	}
	if exists, err := raw.Exists(ctx, setKey); err != nil || exists {
		t.Fatalf("direct Set was not rolled back: exists=%v err=%v", exists, err)
	}

	if err := ws.Update(ctx, updateKey, []update.Update{update.ByFieldName("n", 99)}); !errors.Is(err, obsErr) {
		t.Fatalf("direct Update err = %v, want %v", err, obsErr)
	}
	var got struct{ N int }
	if err := raw.Get(ctx, record.NewRecordWithData(updateKey, &got)); err != nil || got.N != 1 {
		t.Fatalf("direct Update was not rolled back: data=%+v err=%v", got, err)
	}

	if err := ws.Delete(ctx, deleteKey); !errors.Is(err, obsErr) {
		t.Fatalf("direct Delete err = %v, want %v", err, obsErr)
	}
	if exists, err := raw.Exists(ctx, deleteKey); err != nil || !exists {
		t.Fatalf("direct Delete was not rolled back: exists=%v err=%v", exists, err)
	}

	if len(obs.afterCalls) != 0 {
		t.Fatalf("AfterCommit must not run when BeforeCommit fails on direct writes: %v", obs.afterCalls)
	}
}

type spySelectDB struct {
	dal.DB
	dbSelectCalled   bool
	dbFallbackCalled bool
	txSelectCalled   bool
	txFallbackCalled bool
}

func (s *spySelectDB) Select(ctx context.Context, query dal.Query) (dal.Reader, error) {
	s.dbSelectCalled = true
	return s.DB.ExecuteQueryToRecordsReader(ctx, query)
}

func (s *spySelectDB) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	s.dbFallbackCalled = true
	return s.DB.ExecuteQueryToRecordsReader(ctx, query)
}

func (s *spySelectDB) RunReadwriteTransaction(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
	return s.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return f(ctx, &spySelectTx{ReadwriteTransaction: tx, parent: s})
	}, options...)
}

type spySelectTx struct {
	dal.ReadwriteTransaction
	parent *spySelectDB
}

func (t *spySelectTx) Select(ctx context.Context, query dal.Query) (dal.Reader, error) {
	t.parent.txSelectCalled = true
	return t.ReadwriteTransaction.ExecuteQueryToRecordsReader(ctx, query)
}

func (t *spySelectTx) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	t.parent.txFallbackCalled = true
	return t.ReadwriteTransaction.ExecuteQueryToRecordsReader(ctx, query)
}

func TestWriteObserver_SelectReachesUnderlyingSelect(t *testing.T) {
	ctx := context.Background()
	raw := sneatmemdb.New()
	setTestObserver(t, &spyObserver{})

	spy := &spySelectDB{DB: raw}
	db, err := GetSneatDB(WithSneatDB(ctx, spy))
	if err != nil {
		t.Fatal(err)
	}

	q := dal.From(dal.NewRootCollectionRef("spaces", "")).NewQuery().SelectKeysOnly(reflect.String)
	type selector interface {
		Select(context.Context, dal.Query) (dal.Reader, error)
	}

	r, err := db.(selector).Select(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if !spy.dbSelectCalled || spy.dbFallbackCalled {
		t.Fatalf("db.Select dispatch wrong: dbSelectCalled=%v dbFallbackCalled=%v", spy.dbSelectCalled, spy.dbFallbackCalled)
	}

	if err := db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		r, err := tx.(selector).Select(txCtx, q)
		if err != nil {
			return err
		}
		_ = r.Close()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !spy.txSelectCalled || spy.txFallbackCalled {
		t.Fatalf("tx.Select dispatch wrong: txSelectCalled=%v txFallbackCalled=%v", spy.txSelectCalled, spy.txFallbackCalled)
	}
}
