package postgres

import (
	"time"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// privacySQL is the SQL form of the privacy rule as PostgreSQL writes it.
var privacySQL = repository.PrivacySQL{
	DeathEvidence: "death_evidence",
	DateLiteral:   func(t time.Time) string { return "DATE '" + t.UTC().Format(time.DateOnly) + "'" },
}

// shownFactsScope returns what keeps a fact list over branchID's overlay to
// the rows whose owner p shows: a WITH clause to lead the statement, naming
// shown_persons (the ids of the people p shows in full) and shown_families
// (the ids of the families whose own facts it shows), and the WHERE clause
// owner, one of the repository.Shown*OwnerSQL conditions, makes of them. The
// WITH clause binds the same leading args as overlaySrc (overlayArgs). When p
// hides nothing both are empty.
func shownFactsScope(p repository.Privacy, branchID domain.BranchID, owner string) (with, where string) {
	if p.SeesAll() {
		return "", ""
	}
	persons, _, _ := resolvedPersonsSrc("id", branchID, p)
	families := overlaySrc("families", "id, partner1_id, partner2_id, restriction", "", branchID)
	with = "WITH shown_persons AS (SELECT id FROM " + persons + " p), " +
		"shown_families AS (SELECT id FROM " + families + " f WHERE TRUE" + privacySQL.ShownFamily(p) + ") "
	return with, " WHERE TRUE" + owner
}
