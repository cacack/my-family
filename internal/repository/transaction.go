package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

// TreeTransactor runs a GEDCOM import's store step in one transaction that
// spans the event store and the read model (ADR-018): the step commits whole
// or leaves the tree as it was. The SQL backends implement it over their
// database; the in-memory one runs the step on its stores with no rollback.
type TreeTransactor interface {
	// InTreeTransaction begins a transaction, runs fn with stores bound to
	// it, and commits it when fn returns nil. It rolls it back when fn
	// returns an error, which it returns, or when ctx ends first. The
	// in-memory transactor rolls nothing back.
	InTreeTransaction(ctx context.Context, fn func(TreeTx) error) error
}

// TreeTx is a transaction a TreeTransactor opened, with the event store and
// the read model bound to it. It is used from one goroutine.
type TreeTx interface {
	Events() EventStore
	ReadModel() ReadModelStore
	// Savepoint runs fn in a savepoint of the transaction: when fn returns an
	// error, every write fn made is undone and the transaction goes on. The
	// in-memory transactor's undoes nothing.
	Savepoint(ctx context.Context, fn func() error) error
}

// DBTX is what a SQL store runs its statements on: its database, or the
// transaction a TreeTransactor binds it to. *sql.DB and *sql.Tx satisfy it.
type DBTX interface {
	Exec(query string, args ...any) (sql.Result, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// StoreTx is a SQL store's own transaction, as BeginStoreTx begins it.
type StoreTx interface {
	DBTX
	Commit() error
	Rollback() error
}

// SQLTreeTx is the transaction of a SQL TreeTransactor. Stores bound to it
// run their statements in it, and BeginStoreTx turns their own transactions
// into savepoints of it. Savepoint names are numbered per transaction, so a
// nested one never shadows another.
type SQLTreeTx struct {
	*sql.Tx
	savepoints int
	events     EventStore
	readModel  ReadModelStore
}

// NewSQLTreeTx wraps tx, which the caller began and ends through RunTreeTx,
// and binds a backend's stores to it: bind returns its event store and read
// model running their statements on the SQLTreeTx it is given.
func NewSQLTreeTx(tx *sql.Tx, bind func(*SQLTreeTx) (EventStore, ReadModelStore)) *SQLTreeTx {
	t := &SQLTreeTx{Tx: tx}
	t.events, t.readModel = bind(t)
	return t
}

// Events is the event store bound to t.
func (t *SQLTreeTx) Events() EventStore { return t.events }

// ReadModel is the read model bound to t.
func (t *SQLTreeTx) ReadModel() ReadModelStore { return t.readModel }

// Savepoint runs fn in a savepoint of t: released when fn returns nil, and
// rolled back to, undoing fn's writes, when it returns an error.
func (t *SQLTreeTx) Savepoint(ctx context.Context, fn func() error) error {
	sp, err := t.savepoint(ctx)
	if err != nil {
		return err
	}
	if err := fn(); err != nil {
		return errors.Join(err, sp.Rollback())
	}
	return sp.Commit()
}

// savepoint begins a savepoint of t.
func (t *SQLTreeTx) savepoint(ctx context.Context) (*savepoint, error) {
	t.savepoints++
	name := "sp_" + strconv.Itoa(t.savepoints)
	if _, err := t.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		return nil, fmt.Errorf("begin savepoint: %w", err)
	}
	return &savepoint{SQLTreeTx: t, name: name}, nil
}

// BeginStoreTx begins a store's own transaction on db: a transaction of the
// database, or, when db is a SQLTreeTx, a savepoint in it, so that the
// store's rollback undoes its own writes and nothing of the transaction's.
func BeginStoreTx(ctx context.Context, db DBTX) (StoreTx, error) {
	switch db := db.(type) {
	case *sql.DB:
		return db.BeginTx(ctx, nil)
	case *SQLTreeTx:
		return db.savepoint(ctx)
	case *savepoint:
		return db.savepoint(ctx)
	default:
		return nil, fmt.Errorf("begin a transaction on %T: not a database or a tree transaction", db)
	}
}

// savepoint is a store's transaction inside a SQLTreeTx. Like *sql.Tx, it
// ends once: a Rollback after its Commit, as a deferred one is, does nothing
// and returns sql.ErrTxDone.
type savepoint struct {
	*SQLTreeTx
	name string
	done bool
}

// Commit releases the savepoint, keeping its writes in the transaction. A
// savepoint it cannot release, as PostgreSQL cannot one whose statement
// failed, is rolled back to instead, so the transaction can go on.
func (s *savepoint) Commit() error {
	if s.done {
		return sql.ErrTxDone
	}
	s.done = true
	if _, err := s.ExecContext(context.Background(), "RELEASE SAVEPOINT "+s.name); err != nil {
		return errors.Join(err, s.rollback())
	}
	return nil
}

// Rollback undoes the savepoint's writes and releases it.
func (s *savepoint) Rollback() error {
	if s.done {
		return sql.ErrTxDone
	}
	s.done = true
	return s.rollback()
}

// rollback rolls back to the savepoint and releases it.
func (s *savepoint) rollback() error {
	ctx := context.Background()
	if _, err := s.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+s.name); err != nil {
		return err
	}
	_, err := s.ExecContext(ctx, "RELEASE SAVEPOINT "+s.name)
	return err
}

// RunTreeTx runs fn in tx and ends it: it commits when fn returns nil and
// rolls back otherwise. It is the one place the SQL TreeTransactors end their
// transaction.
func RunTreeTx(tx *SQLTreeTx, fn func(TreeTx) error) error {
	// A panic rolls back too, so it never leaves the transaction, and the
	// write lock it holds, open.
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(err, fmt.Errorf("roll back the tree transaction: %w", rbErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit the tree transaction: %w", err)
	}
	return nil
}
