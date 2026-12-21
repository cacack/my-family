package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/importstoretest"
)

func TestSQLiteImportStore(t *testing.T) {
	db := setupBranchTestDB(t)
	defer db.Close()

	store, err := sqlite.NewImportStore(db)
	if err != nil {
		t.Fatalf("NewImportStore() error = %v", err)
	}
	importstoretest.Run(t, store)
}

func TestSQLiteImportStore_ClosedDB(t *testing.T) {
	db := setupBranchTestDB(t)
	store, err := sqlite.NewImportStore(db)
	if err != nil {
		t.Fatalf("NewImportStore() error = %v", err)
	}
	db.Close()
	ctx := context.Background()
	if err := store.SaveImport(ctx, uuid.New(), time.Time{}, []byte(`{}`)); err == nil {
		t.Error("SaveImport on a closed database: want an error")
	}
	if _, _, err := store.LatestImport(ctx); err == nil {
		t.Error("LatestImport on a closed database: want an error")
	}
	if _, err := sqlite.NewImportStore(db); err == nil {
		t.Error("NewImportStore on a closed database: want an error")
	}
}
