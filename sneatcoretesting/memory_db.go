// Package sneatcoretesting contains test-only infrastructure shared by Sneat
// extensions and applications.
package sneatcoretesting

import (
	"context"
	"testing"

	"github.com/dal-go/dalgo/branching"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/sneatmemdb"
)

// Option configures an in-memory Sneat database created by NewInMemoryTestDB.
type Option = sneatmemdb.Option

// Profile selects the backend semantics emulated by an in-memory database.
type Profile = sneatmemdb.Profile

// CollectionDef describes a collection registered in an in-memory database
// schema via WithCollection and passed to WithSchema.
type CollectionDef = sneatmemdb.CollectionDef

// CollectionOption configures a single collection definition created by
// WithCollection.
type CollectionOption = sneatmemdb.CollectionOption

var (
	// ErrReadAfterWriteInTransaction is returned when a transaction attempts a
	// read after staging a write, matching Firestore's transaction ordering.
	ErrReadAfterWriteInTransaction = sneatmemdb.ErrReadAfterWriteInTransaction

	// ErrTransactionConflict is returned when an optimistic read-write
	// transaction conflicts with a concurrent commit.
	ErrTransactionConflict = sneatmemdb.ErrTransactionConflict

	// ErrNestedTransaction is returned when a transaction starts another
	// transaction using its own transaction context.
	ErrNestedTransaction = sneatmemdb.ErrNestedTransaction
)

// NewInMemoryTestDB creates an in-memory database configured for Sneat's
// production backend (Firestore) by delegating to sneatmemdb.New — the fleet's
// single door to dalgo2memory. dal-go/dalgo v0.74.0 made the emulated backend
// an explicit, compile-enforced parameter of dalgo2memory.New — dalgo itself is
// platform-independent, with adapters for Firestore, Datastore, MySQL,
// Postgres, SQLite and more, so no single vendor's transaction semantics can be
// a neutral default. The Sneat fleet's production backend IS Firestore, so its
// tests must exercise Firestore's transaction semantics: genuine contention
// between concurrent read-write transactions, snapshot reads, bounded
// auto-retry, and strict read-before-write ordering within a transaction. Call
// sites elsewhere in the fleet should use this helper (or sneatmemdb directly
// for non-test runtime sandboxes) instead of importing dalgo2memory or choosing
// a profile ad hoc — that keeps the "our production backend is Firestore"
// decision made once, in sneatmemdb, rather than repeated (and potentially
// gotten wrong) at every call site in every repo.
func NewInMemoryTestDB(options ...Option) dal.DB {
	return sneatmemdb.New(options...)
}

// SneatProfile returns sneatmemdb.SneatProfile, the profile of Sneat's
// production backend: Firestore. It brings Firestore's transaction semantics
// and, from dalgo with profile-set time precision (dal-go/dalgo#248),
// Firestore's microsecond timestamps, so a time kept elsewhere at full
// precision and compared with its stored copy fails in a test as it fails in
// production. dalgo itself is backend-neutral and keeps times exactly without a
// named backend; naming it is Sneat's responsibility, owned once in sneatmemdb.
//
// NewInMemoryTestDB and SetupMemoryDB already apply this profile via
// sneatmemdb.New.
func SneatProfile() Profile {
	return sneatmemdb.SneatProfile()
}

// WithSneatProfile is SneatProfile as an Option, delegating to
// sneatmemdb.WithSneatProfile: it resets a database built with another profile
// to Sneat's backend bundle (options apply after the profile, last-wins).
func WithSneatProfile() Option {
	return sneatmemdb.WithSneatProfile()
}

// WithSchema configures collection schema enforcement and registered
// collection definitions on an in-memory Sneat test database.
func WithSchema(allowUndefinedCollections bool, collections ...CollectionDef) Option {
	return sneatmemdb.WithSchema(allowUndefinedCollections, collections...)
}

// WithCollection defines a typed collection for use with WithSchema.
func WithCollection[T any](name string, newRecord func() *T, opts ...CollectionOption) CollectionDef {
	return sneatmemdb.WithCollection[T](name, newRecord, opts...)
}

// NewBranchingProvider returns the branching provider for serialized in-memory
// Sneat databases.
func NewBranchingProvider() branching.Provider {
	return sneatmemdb.NewBranchingProvider()
}

// IsTransactionConflict reports whether err represents an optimistic
// transaction conflict.
func IsTransactionConflict(err error) bool {
	return sneatmemdb.IsTransactionConflict(err)
}

// NewMemoryDB creates a strict in-memory database for Sneat tests.
//
// The strict transaction mode mirrors Firestore: a transaction cannot read
// after its first write. Tests should use this instead of constructing an
// in-memory database directly.
func NewMemoryDB() dal.DB {
	return NewInMemoryTestDB()
}

// NewStrictSchemaMemoryDB creates an empty strict-schema in-memory database
// for tests that must reject accesses to undeclared collections. It retains the
// Firestore-compatible transaction ordering enforced by NewMemoryDB.
func NewStrictSchemaMemoryDB() dal.DB {
	return NewInMemoryTestDB(WithSchema(false))
}

// ContextWithMemoryDB returns a child context with a new strict in-memory
// database installed as its facade DB.
func ContextWithMemoryDB(parent context.Context) (context.Context, dal.DB) {
	db := NewMemoryDB()
	return facade.WithSneatDB(parent, db), db
}

// SetupMemoryDB creates a strict in-memory database and installs it as the
// facade DB in a new context. It does not mutate application-wide state, so
// tests using it can call t.Parallel safely.
func SetupMemoryDB(t *testing.T) (context.Context, dal.DB) {
	t.Helper()
	return ContextWithMemoryDB(context.Background())
}
