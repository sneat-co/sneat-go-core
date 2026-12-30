package facade

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/dal-go/record/update"
)

// WriteObserver observes records written through databases returned by GetSneatDB.
type WriteObserver interface {
	// BeforeCommit runs once per transaction attempt, after the caller's function succeeded and before the commit. keys are the distinct records written in this attempt, in first-written order. db is for reads outside the transaction. Writes made through tx here are part of the same commit and are not observed again. An error aborts the transaction.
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

func observeSneatDB(db dal.DB) dal.DB {
	observer := getSneatDBWriteObserver()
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

type enteringObservedTxKey struct{}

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

// RunReadwriteTransaction observes every successful write in each attempt and
// runs BeforeCommit before commit and AfterCommit once after a successful commit.
func (db *observedDB) RunReadwriteTransaction(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
	// Skip double-observation when an already-observed DB is wrapped again
	// (directly or across ProtectSneatDB) during entry into the same transaction.
	if entering, ok := ctx.Value(enteringObservedTxKey{}).(*atomic.Bool); ok && entering.Load() {
		return db.DB.RunReadwriteTransaction(ctx, f, options...)
	}

	var entering atomic.Bool
	entering.Store(true)
	callCtx := context.WithValue(ctx, enteringObservedTxKey{}, &entering)

	var committedKeys []*record.Key
	err := db.DB.RunReadwriteTransaction(callCtx, func(workerCtx context.Context, tx dal.ReadwriteTransaction) error {
		entering.Store(false)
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
		if err := db.observer.BeforeCommit(beforeCtx, db.DB, tx, slices.Clone(keys)); err != nil {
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

func (t *observedTx) recordKey(key *record.Key) {
	id := key.String()
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.seen[id]; exists {
		return
	}
	t.seen[id] = struct{}{}
	t.keys = append(t.keys, key)
}

func (t *observedTx) recordRecords(records []record.Record) {
	for _, rec := range records {
		t.recordKey(rec.Key())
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

func (t *observedTx) Set(ctx context.Context, rec record.Record) error {
	if err := t.tx.Set(ctx, rec); err != nil {
		return err
	}
	t.recordKey(rec.Key())
	return nil
}

func (t *observedTx) SetMulti(ctx context.Context, records []record.Record) error {
	if err := t.tx.SetMulti(ctx, records); err != nil {
		return err
	}
	t.recordRecords(records)
	return nil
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
	if err := t.tx.InsertMulti(ctx, records, opts...); err != nil {
		return err
	}
	t.recordRecords(records)
	return nil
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
	if err := t.tx.UpdateMulti(ctx, keys, updates, preconditions...); err != nil {
		return err
	}
	t.recordKeys(keys)
	return nil
}

func (t *observedTx) Delete(ctx context.Context, key *record.Key) error {
	if err := t.tx.Delete(ctx, key); err != nil {
		return err
	}
	t.recordKey(key)
	return nil
}

func (t *observedTx) DeleteMulti(ctx context.Context, keys []*record.Key) error {
	if err := t.tx.DeleteMulti(ctx, keys); err != nil {
		return err
	}
	t.recordKeys(keys)
	return nil
}

var (
	_ dal.DB                   = (*observedDB)(nil)
	_ dal.DB                   = (*observedWriteDB)(nil)
	_ dal.WriteSession         = (*observedWriteDB)(nil)
	_ dal.ReadwriteTransaction = (*observedTx)(nil)
)
