package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ImportStore keeps the report of each GEDCOM import the server ran or is
// running (#2120), so an import's outcome outlives the request that started
// it and a restart. A report is opaque JSON to the store: the API decides its
// shape. Like accounts and settings it is neither event log nor read model,
// so a `myfamily rebuild` leaves it in place and a backup leaves it out. Its
// warnings can quote the file, so Empty tree removes every report (#2164).
type ImportStore interface {
	// SaveImport saves the report of the import id, started at startedAt,
	// replacing any report saved for it before.
	SaveImport(ctx context.Context, id uuid.UUID, startedAt time.Time, report []byte) error
	// Import returns the report saved for the import id.
	Import(ctx context.Context, id uuid.UUID) (report []byte, ok bool, err error)
	// LatestImport returns the report of the import started last.
	LatestImport(ctx context.Context) (report []byte, ok bool, err error)
	// PruneImports removes every report but those of the keep imports
	// started last; with keep 0 it removes them all.
	PruneImports(ctx context.Context, keep int) error
}
