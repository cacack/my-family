package repository

import (
	"context"
	"errors"
	"fmt"
)

// ReadModelSchemaVersion is the read-model schema this binary projects into
// (#680, ADR-006). The read model is derived from the event log, so a schema
// change is applied by `myfamily rebuild`, which re-creates the read-model
// tables and replays the log, not by migrating rows in place.
//
// Bump it for any read-model change that an additive ALTER TABLE ADD COLUMN at
// startup cannot apply: a primary key, constraint or column type, a dropped
// column, or a change to what an existing event projects. `serve` then refuses
// a database stamped with another version until it is rebuilt.
//
// Versions:
//   - 0: no stamp. Every database from before #680, whatever its schema.
//   - 1: the first stamped version (#680).
//   - 2: persons store the living rule's inputs, derived from existing events
//     (death evidence and reference date, ADR-008 / #1412).
//   - 3: each place text has its matching key beside it, derived from existing
//     events (ADR-009 §1 / #1733).
//   - 4: a person's living reference date falls back to a dated birth life
//     event before christening and baptism (ADR-008 / #1920).
//   - 5: persons and families store the xref they were imported under, from
//     existing events (#1849).
//   - 6: an association's owner is a person or a family, so its person_id
//     may be NULL, a constraint SQLite cannot drop in place (#1981).
//   - 7: a field an update sets to nil, as a rollback does, is cleared; before,
//     most kept their old value (#1613).
//   - 8: a child link a person merge moves to the survivor keeps its
//     relationship type and details (#1935), and the survivor also gets the
//     merged person's REFNs, UIDs and EXIDs (#1937).
//   - 9: where both people of a person merge are children of one family, the
//     survivor's link takes what only the merged person's says, and the survivor
//     takes a private mark or living override the merged person got after the
//     merge was recorded on a branch (#2283).
//   - 10: the survivor of a person merge gets the merged person's LDS
//     ordinances, associations and kept GEDCOM extensions (#2282).
//   - 11: an interpreted (INT) date is read in its own calendar, so one with a
//     calendar escape has a sort date (#1906).
const ReadModelSchemaVersion = 11

// ErrReadModelSchemaMismatch is returned by CheckReadModelSchema when the
// database's read model is not at ReadModelSchemaVersion.
var ErrReadModelSchemaMismatch = errors.New("the read model's schema version does not match this version of myfamily")

// CheckReadModelSchema fails, wrapping ErrReadModelSchemaMismatch, unless the
// read model is stamped with ReadModelSchemaVersion (#680). It never rebuilds:
// a rebuild needs every server stopped, so the error tells the operator to run
// `myfamily rebuild`, which stamps the version when it re-creates the tables.
//
// A database with no stamp and an empty event log is new: its tables were just
// created at this version, so it is stamped and passes. One with no stamp but
// with events predates the stamp, and its schema is unknown.
func CheckReadModelSchema(ctx context.Context, events EventStore, rs ReadModelStore) error {
	version, err := rs.GetSchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("read the read model's schema version: %w", err)
	}
	if version == ReadModelSchemaVersion {
		return nil
	}
	if version == 0 {
		head, err := events.ReadAll(ctx, 0, 1)
		if err != nil {
			return fmt.Errorf("read the event log: %w", err)
		}
		if len(head) == 0 {
			if err := rs.SetSchemaVersion(ctx, ReadModelSchemaVersion); err != nil {
				return fmt.Errorf("stamp the read model's schema version: %w", err)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: the database is at version %d and this binary needs version %d; "+
		"stop every server and run `myfamily rebuild` to rebuild the read model from the event log",
		ErrReadModelSchemaMismatch, version, ReadModelSchemaVersion)
}
