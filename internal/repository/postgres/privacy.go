package postgres

import (
	"strings"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// The SQL form of the privacy rule (ADR-008 §5): conditions that keep only the
// rows a repository.Privacy shows, built from the same fields its Go methods
// read. The integration suite's shared table of cases holds the two forms to
// the same answers. The conditions name columns unqualified, so they go where
// one table's (or overlay's) columns are in scope. They carry no placeholders:
// the only value, the living cutoff, is a date the server computes, written as
// a literal so the conditions slot into statements without renumbering $n.

// notPrivateSQL is the negation of domain.Restriction.IsPrivate on col: the
// comma-separated values, lowercased with spaces removed, hold neither
// "confidential" nor "privacy".
func notPrivateSQL(col string) string {
	norm := "',' || REPLACE(LOWER(COALESCE(" + col + ", '')), ' ', '') || ','"
	return "NOT (" + norm + " LIKE '%,confidential,%' OR " + norm + " LIKE '%,privacy,%')"
}

// recordPrivacySQL returns " AND " and the condition that keeps only records
// p does not hide, or "" when p hides none.
func recordPrivacySQL(p repository.Privacy) string {
	if !p.HidePrivate {
		return ""
	}
	return " AND " + notPrivateSQL("restriction")
}

// personPrivacyConds returns the conditions that keep only the people p does
// not protect (repository.Privacy.Protects). A person is not living when the
// override says deceased, or else, with no override saying living, when there
// is death evidence or the reference date is before the cutoff; a NULL
// reference date is no date, so living.
func personPrivacyConds(p repository.Privacy) []string {
	var conds []string
	if p.HidePrivate {
		conds = append(conds, notPrivateSQL("restriction"))
	}
	if p.HideLiving {
		cutoff := p.LivingCutoff.UTC().Format("2006-01-02")
		conds = append(conds, "(COALESCE(living_override, '') = 'deceased' OR (COALESCE(living_override, '') <> 'living' AND "+
			"(death_evidence OR living_ref_date < DATE '"+cutoff+"')))")
	}
	return conds
}

// personPrivacySQL is personPrivacyConds as " AND "-prefixed SQL, or "" when
// p protects no one.
func personPrivacySQL(p repository.Privacy) string {
	conds := personPrivacyConds(p)
	if len(conds) == 0 {
		return ""
	}
	return " AND " + strings.Join(conds, " AND ")
}

// The owner rule (ADR-008 §3) over the CTEs shownFactsScope names: a life
// event is shown when its person, or its family, is; an attribute when its
// person is. The conditions name owner columns unqualified.
const (
	shownEventOwnerSQL = " AND ((owner_type = 'person' AND owner_id IN (SELECT id FROM shown_persons))" +
		" OR (owner_type = 'family' AND owner_id IN (SELECT id FROM shown_families)))"
	shownAttributeOwnerSQL = " AND person_id IN (SELECT id FROM shown_persons)"
)

// shownFamilySQL returns the conditions, " AND "-prefixed, that keep only the
// families whose own facts p shows: not private, and each partner in
// shown_persons. It names family columns unqualified.
func shownFamilySQL(p repository.Privacy) string {
	return recordPrivacySQL(p) +
		" AND (partner1_id IS NULL OR partner1_id IN (SELECT id FROM shown_persons))" +
		" AND (partner2_id IS NULL OR partner2_id IN (SELECT id FROM shown_persons))"
}

// shownFactsScope returns what keeps a fact list over branchID's overlay to
// the rows whose owner p shows: a WITH clause to lead the statement, naming
// shown_persons (the ids of the people p shows in full) and shown_families
// (the ids of the families whose own facts it shows), and the WHERE clause
// owner, one of the shown*OwnerSQL conditions, makes of them. The WITH clause
// binds the same leading args as overlaySrc (overlayArgs). When p hides
// nothing both are empty.
func shownFactsScope(p repository.Privacy, branchID domain.BranchID, owner string) (with, where string) {
	if p.SeesAll() {
		return "", ""
	}
	persons, _, _ := resolvedPersonsSrc("id", branchID, p)
	families := overlaySrc("families", "id, partner1_id, partner2_id, restriction", "", branchID)
	with = "WITH shown_persons AS (SELECT id FROM " + persons + " p), " +
		"shown_families AS (SELECT id FROM " + families + " f WHERE TRUE" + shownFamilySQL(p) + ") "
	return with, " WHERE TRUE" + owner
}
