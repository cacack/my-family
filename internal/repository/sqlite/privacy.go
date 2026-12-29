package sqlite

import (
	"time"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// privacySQL is the SQL form of the privacy rule as SQLite writes it:
// booleans are integers and dates are text in formatSortDate's form.
var privacySQL = repository.PrivacySQL{
	DeathEvidence: "death_evidence = 1",
	DateLiteral:   func(t time.Time) string { return "'" + formatSortDate(t, sortDateLayout) + "'" },
}

// shownFactsScope returns what keeps a fact list over branchID's overlay to
// the rows whose owner p shows: a WITH clause to lead the statement, naming
// shown_persons (the ids of the people p shows in full) and shown_families
// (the ids of the families whose own facts it shows); the WHERE clause owner,
// one of the repository.Shown*OwnerSQL conditions, makes of them; and the WITH
// clause's args, which bind first. When p hides nothing all three are empty.
func shownFactsScope(p repository.Privacy, branchID domain.BranchID, owner string) (with, where string, args []any) {
	if p.SeesAll() {
		return "", "", nil
	}
	persons, args := personOverlaySubquery(branchID, p)
	families, familyArgs := familyOverlaySubquery(branchID)
	with = "WITH shown_persons AS (SELECT id FROM " + persons + "), " +
		"shown_families AS (SELECT id FROM " + families + " WHERE 1 = 1" + privacySQL.ShownFamily(p) + ") "
	return with, " WHERE 1 = 1" + owner, append(args, familyArgs...)
}
