package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/repository"
)

// TreeEmptier removes every genealogy record and keeps the accounts, API
// tokens and settings (#1869), as storage.Stores.EmptyTree does. It returns
// repository.ErrTreeBusy, with nothing changed, while the tree's media files
// are in use. Otherwise it calls before and, if that succeeds, empties the
// tree and returns how many media files it could not delete.
type TreeEmptier func(ctx context.Context, before func() error) (filesLeft int, err error)

// WithEmptyTree supplies what empties the tree for the owner's Empty tree
// action (#1869). It is optional: without it the action is refused.
func WithEmptyTree(empty TreeEmptier) ServerOption {
	return func(s *Server) {
		s.emptyTree = empty
	}
}

// emptyTreeConfirmation is what the owner types, and the request carries, to
// confirm that the tree should be emptied.
const emptyTreeConfirmation = "empty tree"

// emptyTreeRoute is the Empty tree action's route, which takes the write gate
// for itself rather than through gateTreeWrites.
var emptyTreeRoute = routeKey(http.MethodPost, apiBase+"/tree/empty")

// defaultEmptyTreeWait is how long the Empty tree action waits for the changes
// already running, such as an import, before it refuses with tree_busy.
const defaultEmptyTreeWait = 10 * time.Second

// writeGate keeps the tree's writes out while it is emptied (#1869). Every
// request that may change the tree holds it shared for its whole run, the
// projection after its append included, so the empty never lands between an
// append and its projection, which would leave a read-model row the emptied
// log does not record. The empty holds it exclusively.
//
// tree keeps the tree's changes out while an import stores its records
// (ADR-018 §3): each change to the tree holds it shared, and the import's
// transaction holds it exclusively (importGatedTransactor). A change that
// cannot take it at once is refused rather than left waiting for the import.
type writeGate struct {
	mu   sync.RWMutex
	tree sync.RWMutex
}

// lockExclusive takes the gate exclusively, waiting up to wait for the
// writes already running to finish. It never blocks the writes that start
// meanwhile, which a waiting sync.RWMutex.Lock would, so a long import does
// not stall every other change. It reports whether it got the gate.
func (g *writeGate) lockExclusive(ctx context.Context, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if g.mu.TryLock() {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// gateTreeWrites holds the write gate shared for every request that may change
// the tree: every API method but GET, HEAD and OPTIONS. Reads are not gated, so
// the tree keeps serving while it is emptied, and while an import stores its
// records. Those that change the tree are refused while an import stores its
// records (allowedDuringImport), and so is an account change that the
// database refused for the import (refuseAccountChangeDuringImport).
func (s *Server) gateTreeWrites(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		switch c.Request().Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			return next(c)
		}
		if !strings.HasPrefix(c.Path(), apiBase+"/") || routeKey(c.Request().Method, c.Path()) == emptyTreeRoute {
			return next(c)
		}
		if !allowedDuringImport(c.Request().Method, c.Path()) {
			if !s.writes.tree.TryRLock() {
				return s.refuseDuringImport(c)
			}
			defer s.writes.tree.RUnlock()
		}
		s.writes.mu.RLock()
		defer s.writes.mu.RUnlock()
		err := next(c)
		if !errors.Is(err, repository.ErrImportStoring) {
			return err
		}
		return s.refuseAccountChangeDuringImport(c, errors.Is(err, auth.ErrCreatedNotSignedIn))
	}
}

// treeBusy refuses the Empty tree action while the tree is in use.
var treeBusy = EmptyTree409JSONResponse{
	Code:    "tree_busy",
	Message: "Another change, such as an import, or a backup is still running. Try again once it finishes.",
}

// EmptyTree implements StrictServerInterface (#1869).
func (ss *StrictServer) EmptyTree(ctx context.Context, request EmptyTreeRequestObject) (EmptyTreeResponseObject, error) {
	if request.Body == nil || !strings.EqualFold(strings.TrimSpace(request.Body.Confirm), emptyTreeConfirmation) {
		return EmptyTree400JSONResponse{BadRequestJSONResponse{
			Code:    "confirmation_required",
			Message: `To empty the tree, confirm with the words "` + emptyTreeConfirmation + `"`,
		}}, nil
	}
	if ss.server.emptyTree == nil {
		return EmptyTree409JSONResponse{
			Code:    "empty_tree_unavailable",
			Message: "This server cannot empty the tree",
		}, nil
	}
	wait := ss.server.emptyTreeWait
	if wait == 0 {
		wait = defaultEmptyTreeWait
	}
	if !ss.server.writes.lockExclusive(ctx, wait) {
		return treeBusy, nil
	}
	defer ss.server.writes.mu.Unlock()

	held, err := ss.countTree(ctx)
	if err != nil {
		return nil, err
	}
	// The import reports go first: the empty cannot be undone, so a failure
	// after it would leave an empty tree unaudited and answered as failed.
	// They go only once nothing refuses the empty, or a refusal would lose them.
	held.MediaFilesLeft, err = ss.server.emptyTree(ctx, func() error {
		if err := ss.server.imports.removeAll(ctx); err != nil {
			return fmt.Errorf("remove the import reports: %w", err)
		}
		return nil
	})
	if errors.Is(err, repository.ErrTreeBusy) {
		return treeBusy, nil
	}
	if err != nil {
		return nil, fmt.Errorf("empty the tree: %w", err)
	}
	detail := fmt.Sprintf("%d people, %d families, %d sources", held.Persons, held.Families, held.Sources)
	by := actorFrom(ctx)
	slog.Info("tree emptied", "by", by.UserID, "client_ip", by.ClientIP, "held", detail)
	if ss.server.auth != nil {
		ss.server.auth.AuditTreeEmptied(ctx, by, detail)
	}
	return EmptyTree200JSONResponse(held), nil
}

// countTree counts the mainline people, families and sources, every one of
// them whatever the requester may see.
func (ss *StrictServer) countTree(ctx context.Context) (EmptyTreeResult, error) {
	store := ss.server.rawReadStore
	all := repository.ListOptions{Limit: 1}
	_, persons, err := store.ListPersons(ctx, all)
	if err != nil {
		return EmptyTreeResult{}, fmt.Errorf("count people: %w", err)
	}
	_, families, err := store.ListFamilies(ctx, all)
	if err != nil {
		return EmptyTreeResult{}, fmt.Errorf("count families: %w", err)
	}
	_, sources, err := store.ListSources(ctx, all)
	if err != nil {
		return EmptyTreeResult{}, fmt.Errorf("count sources: %w", err)
	}
	return EmptyTreeResult{Persons: persons, Families: families, Sources: sources}, nil
}
