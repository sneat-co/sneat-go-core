package facade

import (
	"context"
	"reflect"
	"slices"
	"sync"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/dal-go/record/update"
)

// WriteObserver observes records written through databases returned by GetSneatDB.
//
// An observer sees only databases obtained from GetSneatDB after SetSneatDBWriteObserver
// is called, so a host must set it before taking any database handle.
//
// This hook is for the Firestore host: dalgo's in-memory database can hold its lock
// during a transaction callback, so a read through db in BeforeCommit would wait forever.
//
// Multi-record writes (SetMulti, InsertMulti, UpdateMulti, DeleteMulti) can stage
// earlier items before returning an error. If a caller ignores that error and commits,
// every key from the call that has an ID is reported. A key too many is harmless for
// the observer; a missing committed key is not.
//
// The observer's reads and writes are checked against the same access policies as
// the caller's. A caller that narrows its context with access.WithPolicy must also
// allow what the observer reads and writes, or its transaction is refused.
//
// Do not use access.BindDB on a database from GetSneatDB while an observer is set.
// It does not recognise the wrapper and adds a guard of its own around it: requests
// without any policy are refused, and a bound policy does not cover the observer.
// Pass policies in the context of each operation with access.WithPolicy instead.
//
// A database that supports direct writes (Firestore does not) runs each of them in
// a transaction of its own, so a direct write inside a transaction callback is
// refused as a nested transaction.
//
// A wrapper around an already-observed database can cause the same write to be
// reported twice, so observers must tolerate duplicate notifications.
type WriteObserver interface {
	// BeforeCommit runs once per transaction attempt, after the caller's function
	// succeeded and before the commit. keys are distinct copies of the keys written
	// in this attempt, in first-written order. BeforeCommit may read through db with
	// Get and queries, must not start a transaction on db, and must not read through
	// tx because Firestore refuses reads after writes. Writes made through tx here
	// join the same commit, count toward the transaction's size limit, and are not
	// observed again. An error aborts the transaction.
	BeforeCommit(ctx context.Context, db dal.DB, tx dal.ReadwriteTransaction, keys []*record.Key) error
	// AfterCommit runs once after a successful commit with the keys of the committed attempt.
	AfterCommit(ctx context.Context, keys []*record.Key)
}

var (
	writeObserverMu sync.RWMutex
	writeObserver   WriteObserver
)

// SetSneatDBWriteObserver configures the process-wide write observer for
// databases returned by GetSneatDB. Passing nil removes it.
func SetSneatDBWriteObserver(o WriteObserver) {
	writeObserverMu.Lock()
	writeObserver = o
	writeObserverMu.Unlock()
}

func getSneatDBWriteObserver() WriteObserver {
	writeObserverMu.RLock()
	o := writeObserver
	writeObserverMu.RUnlock()
	return o
}

func unwrapObservedDB(db dal.DB) (dal.DB, WriteObserver, bool) {
	switch v := db.(type) {
	case *observedDB:
		return v.DB, v.observer, true
	case *observedWriteDB:
		return v.DB, v.observer, true
	default:
		return db, nil, false
	}
}

func sameWriteObserver(a, b WriteObserver) bool {
	if b == nil {
		return false
	}
	ta := reflect.TypeOf(a)
	if ta != reflect.TypeOf(b) || !ta.Comparable() {
		return false
	}
	return a == b
}

func observeSneatDB(db dal.DB, observer WriteObserver) dal.DB {
	if observer == nil {
		return db
	}
	base := &observedDB{DB: db, observer: observer}
	if _, ok := db.(dal.WriteSession); ok {
		return &observedWriteDB{observedDB: base}
	}
	return base
}

type selectQueryExecutor interface {
	Select(ctx context.Context, query dal.Query) (dal.Reader, error)
}

// observedDB embeds dal.DB to preserve the sealed interface while intercepting
// read-write transactions. Reads, queries, and readonly transactions pass through.
type observedDB struct {
	dal.DB
	observer WriteObserver
}

// Select preserves the optional legacy query surface kept by dal.NewDB and access.SecureDB.
func (db *observedDB) Select(ctx context.Context, query dal.Query) (dal.Reader, error) {
	if selector, ok := db.DB.(selectQueryExecutor); ok {
		return selector.Select(ctx, query)
	}
	return db.ExecuteQueryToRecordsReader(ctx, query)
}

// RunReadwriteTransaction observes every write in each attempt and runs
// BeforeCommit before commit and AfterCommit once after a successful commit.
func (db *observedDB) RunReadwriteTransaction(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
	var committedKeys []*record.Key
	err := db.DB.RunReadwriteTransaction(ctx, func(workerCtx context.Context, tx dal.ReadwriteTransaction) error {
		committedKeys = nil
		obsTx := newObservedTx(tx)
		if err := f(dal.NewContextWithTransaction(workerCtx, obsTx), obsTx); err != nil {
			return err
		}
		keys := obsTx.writtenKeys()
		if len(keys) == 0 {
			return nil
		}
		// Hand BeforeCommit the raw inner tx in both argument and context so
		// observer writes join this commit without being observed again.
		beforeCtx := dal.NewContextWithTransaction(workerCtx, tx)
		if err := db.observer.BeforeCommit(beforeCtx, db.DB, tx, cloneKeys(keys)); err != nil {
			return err
		}
		committedKeys = keys
		return nil
	}, options...)
	if err != nil {
		return err
	}
	if len(committedKeys) > 0 {
		db.observer.AfterCommit(ctx, committedKeys)
	}
	return nil
}

// observedWriteDB preserves the optional dal.WriteSession capability of a DB by
// running each direct write inside a read-write transaction so BeforeCommit
// notes stay atomic with the write.
type observedWriteDB struct {
	*observedDB
}

func (db *observedWriteDB) Set(ctx context.Context, rec record.Record) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, rec)
	})
}

func (db *observedWriteDB) SetMulti(ctx context.Context, records []record.Record) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.SetMulti(ctx, records)
	})
}

func (db *observedWriteDB) Insert(ctx context.Context, rec record.Record, opts ...dal.InsertOption) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Insert(ctx, rec, opts...)
	})
}

func (db *observedWriteDB) InsertMulti(ctx context.Context, records []record.Record, opts ...dal.InsertOption) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.InsertMulti(ctx, records, opts...)
	})
}

func (db *observedWriteDB) Update(ctx context.Context, key *record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Update(ctx, key, updates, preconditions...)
	})
}

func (db *observedWriteDB) UpdateRecord(ctx context.Context, rec record.Record, updates []update.Update, preconditions ...dal.Precondition) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.UpdateRecord(ctx, rec, updates, preconditions...)
	})
}

func (db *observedWriteDB) UpdateMulti(ctx context.Context, keys []*record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.UpdateMulti(ctx, keys, updates, preconditions...)
	})
}

func (db *observedWriteDB) Delete(ctx context.Context, key *record.Key) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Delete(ctx, key)
	})
}

func (db *observedWriteDB) DeleteMulti(ctx context.Context, keys []*record.Key) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.DeleteMulti(ctx, keys)
	})
}

// observedTx embeds dal.ReadTransaction (not ReadwriteTransaction) so the
// compiler enforces that every dal.WriteSession method is intercepted.
type observedTx struct {
	dal.ReadTransaction
	tx   dal.ReadwriteTransaction
	mu   sync.Mutex
	seen map[string]struct{}
	keys []*record.Key
}

func newObservedTx(tx dal.ReadwriteTransaction) *observedTx {
	return &observedTx{
		ReadTransaction: tx,
		tx:              tx,
		seen:            make(map[string]struct{}),
	}
}

func (t *observedTx) ID() string { return t.tx.ID() }

// Select preserves the optional legacy query surface kept by dal.NewDB and access.SecureDB.
func (t *observedTx) Select(ctx context.Context, query dal.Query) (dal.Reader, error) {
	if selector, ok := t.tx.(selectQueryExecutor); ok {
		return selector.Select(ctx, query)
	}
	return t.tx.ExecuteQueryToRecordsReader(ctx, query)
}

func hasKeyID(key *record.Key) bool {
	if key == nil || key.Validate() != nil {
		return false
	}
	for k := key; k != nil; k = k.Parent() {
		if k.ID == nil || k.ID == "" {
			return false
		}
	}
	return true
}

// cloneKey copies a record.Key and its parent chain because record.Key has no
// built-in copy method and callers may reuse or mutate keys after writing.
func cloneKey(key *record.Key) *record.Key {
	if key == nil {
		return nil
	}
	copied := record.NewKeyWithParentAndID(cloneKey(key.Parent()), key.Collection(), "")
	if fields, ok := key.ID.([]record.FieldVal); ok {
		copied.ID = slices.Clone(fields)
	} else {
		copied.ID = key.ID
	}
	copied.IDKind = key.IDKind
	return copied
}

func cloneKeys(keys []*record.Key) []*record.Key {
	out := make([]*record.Key, len(keys))
	for i, key := range keys {
		out[i] = cloneKey(key)
	}
	return out
}

func (t *observedTx) recordKey(key *record.Key) {
	if !hasKeyID(key) {
		return
	}
	copied := cloneKey(key)
	id := copied.String()
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.seen[id]; exists {
		return
	}
	t.seen[id] = struct{}{}
	t.keys = append(t.keys, copied)
}

func (t *observedTx) recordRecords(records []record.Record) {
	for _, rec := range records {
		if rec != nil {
			t.recordKey(rec.Key())
		}
	}
}

func (t *observedTx) recordKeys(keys []*record.Key) {
	for _, key := range keys {
		t.recordKey(key)
	}
}

func (t *observedTx) writtenKeys() []*record.Key {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.keys)
}

// Single-record writes in dalgo2firestore only append to the transaction buffer
// after validation succeeds, so a failed single write stages nothing and is not reported.
func (t *observedTx) Set(ctx context.Context, rec record.Record) error {
	if err := t.tx.Set(ctx, rec); err != nil {
		return err
	}
	t.recordKey(rec.Key())
	return nil
}

// Multi-record writes can stage earlier items before failing; report every key
// with an ID even on error so an ignored error cannot hide committed writes.
func (t *observedTx) SetMulti(ctx context.Context, records []record.Record) error {
	err := t.tx.SetMulti(ctx, records)
	t.recordRecords(records)
	return err
}

func (t *observedTx) Insert(ctx context.Context, rec record.Record, opts ...dal.InsertOption) error {
	if err := t.tx.Insert(ctx, rec, opts...); err != nil {
		return err
	}
	// Take key after Insert so adapter- or generator-assigned IDs are captured.
	t.recordKey(rec.Key())
	return nil
}

func (t *observedTx) InsertMulti(ctx context.Context, records []record.Record, opts ...dal.InsertOption) error {
	err := t.tx.InsertMulti(ctx, records, opts...)
	t.recordRecords(records)
	return err
}

func (t *observedTx) Update(ctx context.Context, key *record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	if err := t.tx.Update(ctx, key, updates, preconditions...); err != nil {
		return err
	}
	t.recordKey(key)
	return nil
}

func (t *observedTx) UpdateRecord(ctx context.Context, rec record.Record, updates []update.Update, preconditions ...dal.Precondition) error {
	if err := t.tx.UpdateRecord(ctx, rec, updates, preconditions...); err != nil {
		return err
	}
	t.recordKey(rec.Key())
	return nil
}

func (t *observedTx) UpdateMulti(ctx context.Context, keys []*record.Key, updates []update.Update, preconditions ...dal.Precondition) error {
	err := t.tx.UpdateMulti(ctx, keys, updates, preconditions...)
	t.recordKeys(keys)
	return err
}

func (t *observedTx) Delete(ctx context.Context, key *record.Key) error {
	if err := t.tx.Delete(ctx, key); err != nil {
		return err
	}
	t.recordKey(key)
	return nil
}

func (t *observedTx) DeleteMulti(ctx context.Context, keys []*record.Key) error {
	err := t.tx.DeleteMulti(ctx, keys)
	t.recordKeys(keys)
	return err
}

var (
	_ dal.DB                   = (*observedDB)(nil)
	_ dal.DB                   = (*observedWriteDB)(nil)
	_ dal.WriteSession         = (*observedWriteDB)(nil)
	_ dal.ReadwriteTransaction = (*observedTx)(nil)
)
