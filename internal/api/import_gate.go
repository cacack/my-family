package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/repository"
)

// WithTreeTransactor stores each GEDCOM import's records in one transaction
// of t (ADR-018), so that an import that fails or is stopped leaves the tree
// as it was. While an import stores its records, the requests that change
// the tree are refused with 409 import_running. Without it imports store on
// the server's stores directly, with no rollback, as the in-memory backend's
// transactor does, and the same changes are refused meanwhile.
func WithTreeTransactor(t repository.TreeTransactor) ServerOption {
	return func(s *Server) {
		s.treeTransactor = t
	}
}

// importGatedTransactor is the server's tree transactor: each transaction
// takes the write gate's tree lock exclusively before it begins and holds it
// until it ends, so no change to the tree commits while an import stores its
// records, and the changes refused meanwhile are refused at once (ADR-018 §3).
type importGatedTransactor struct {
	repository.TreeTransactor
	writes *writeGate
}

// InTreeTransaction waits for the changes to the tree already running to
// finish, refusing new ones meanwhile, then runs the transaction.
func (t importGatedTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) error {
	t.writes.tree.Lock()
	defer t.writes.tree.Unlock()
	return t.TreeTransactor.InTreeTransaction(ctx, fn)
}

// allowedDuringImport reports whether the request to path, a route template
// that changes something, may run while an import stores its records: the
// account and sign-in routes, which do not change the tree; the routes that
// start an import or empty the tree, which refuse for themselves; and the
// ones that only compute an answer.
func allowedDuringImport(method, path string) bool {
	for _, prefix := range []string{"/auth/", "/users/", "/invites", "/password-resets/"} {
		if strings.HasPrefix(path, apiBase+prefix) {
			return true
		}
	}
	if _, isImport := importRoutePaths[path]; isImport {
		return true
	}
	switch routeKey(method, path) {
	case emptyTreeRoute,
		routeKey(http.MethodPost, apiBase+"/demo/reset"),
		routeKey(http.MethodPost, apiBase+"/citation-templates/:id/preview"),
		routeKey(http.MethodPost, apiBase+"/branches/:id/merge/precheck"),
		routeKey(http.MethodPost, apiBase+"/branches/:id/merge/revert/precheck"):
		return true
	}
	return false
}

// refuseDuringImport answers a change to the tree made while an import
// stores its records: 409 import_running, naming the import.
func (s *Server) refuseDuringImport(c echo.Context) error {
	filename := s.imports.runningFilename()
	return c.JSON(http.StatusConflict, Error{
		Code: importRunning,
		Message: fmt.Sprintf("An import of %q is storing its records, and the tree cannot be changed until it finishes. "+
			"Try again once it is done.", filename),
	})
}

// refuseAccountChangeDuringImport answers an account change, such as a
// sign-in, that the account store refused with repository.ErrImportStoring:
// on SQLite it would otherwise wait for the import's write lock (ADR-018 §3).
// It is 409 import_running, not naming the import: these routes include public
// ones, and the filename is not for anonymous callers. created is a setup or invite
// whose account was created before its sign-in was refused, so the caller is
// told to sign in rather than to try again.
func (s *Server) refuseAccountChangeDuringImport(c echo.Context, created bool) error {
	next := "Signing in and changes to accounts are refused until it finishes; try again once it is done."
	if created {
		next = "Your account was created, but signing in is refused until it finishes; sign in once it is done."
	}
	return c.JSON(http.StatusConflict, Error{Code: importRunning, Message: "An import is storing its records. " + next})
}
