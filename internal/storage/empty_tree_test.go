package storage

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// noBefore is an EmptyTree with nothing to do first.
func noBefore() error { return nil }

// TestEmptyTree removes the tree on each backend and keeps its accounts and
// settings (#1869).
func TestEmptyTree(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			server := newServer(stores)
			createPerson(t, server, "Ada", "Empty")
			createPerson(t, server, "Grace", "Empty")
			branch := &domain.Branch{ID: uuid.New(), Name: "research", Status: domain.BranchStatusActive}
			if err := stores.Branches.Create(ctx, branch); err != nil {
				t.Fatalf("create branch: %v", err)
			}
			user := &repository.User{ID: uuid.New(), Username: "owner", DisplayName: "Owner", PasswordHash: "x"}
			if err := stores.Accounts.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleOwner); err != nil {
				t.Fatalf("create user: %v", err)
			}
			settings := repository.DefaultTreeSettings()
			settings.LivingThresholdYears = 95
			if err := stores.Accounts.SaveTreeSettings(ctx, repository.DefaultTreeID, settings); err != nil {
				t.Fatalf("save tree settings: %v", err)
			}

			if _, err := stores.EmptyTree(ctx, noBefore); err != nil {
				t.Fatalf("EmptyTree: %v", err)
			}

			if n := countPersons(t, server); n != 0 {
				t.Errorf("person count = %d, want 0", n)
			}
			if events, err := stores.Events.ReadAll(ctx, 0, 100); err != nil || len(events) != 0 {
				t.Errorf("the log holds %d events, %v; want none", len(events), err)
			}
			if branches, err := stores.Branches.List(ctx); err != nil || len(branches) != 0 {
				t.Errorf("branches = %d, %v; want none", len(branches), err)
			}
			if got, err := stores.Accounts.GetUser(ctx, user.ID); err != nil || got.Username != "owner" {
				t.Errorf("the owner after the empty = %+v, %v", got, err)
			}
			if got, err := stores.Accounts.GetTreeSettings(ctx, repository.DefaultTreeID); err != nil || got != settings {
				t.Errorf("tree settings after the empty = %+v, %v; want %+v", got, err, settings)
			}

			// The emptied tree takes new records as a new one does.
			createPerson(t, server, "Ada", "Again")
			if n := countPersons(t, server); n != 1 {
				t.Errorf("person count after a new person = %d, want 1", n)
			}
		})
	}
}

func TestEmptyTree_Fails(t *testing.T) {
	ctx := context.Background()
	stores := accountBackends()[BackendSQLite](t)
	t.Cleanup(func() { _ = stores.Close() })
	if err := stores.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := stores.EmptyTree(ctx, noBefore); err == nil {
		t.Error("EmptyTree on a closed database succeeded")
	}

	unknown := &Stores{Backend: "floppy"}
	if _, err := unknown.EmptyTree(ctx, noBefore); err == nil {
		t.Error("EmptyTree on an unknown backend succeeded")
	}
}
