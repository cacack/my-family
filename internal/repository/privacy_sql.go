package repository

import (
	"strings"
	"time"
)

// PrivacySQL builds the SQL form of the privacy rule (ADR-008 §5): conditions
// that keep only the rows a Privacy shows, built from the same fields its Go
// methods read. Its fields are what the databases write differently; each SQL
// store supplies one value. The integration suite's shared table of cases
// holds the SQL and Go forms to the same answers.
//
// The conditions name columns unqualified, so they go where one table's (or
// overlay's) columns are in scope. They carry no placeholders: the only value,
// the living cutoff, is a date the server computes, written as a literal so
// the conditions slot into statements without changing what binds where.
type PrivacySQL struct {
	// DeathEvidence is the condition that the death_evidence column is true.
	DeathEvidence string
	// DateLiteral writes a date as a literal that compares with living_ref_date.
	DateLiteral func(time.Time) string
}

// The owner rule (ADR-008 §3) over two CTEs the statement defines,
// shown_persons (the ids of the people shown in full) and shown_families (the
// ids of the families whose own facts are shown): a life event is shown when
// its person, or its family, is; an attribute when its person is. The
// conditions name owner columns unqualified.
const (
	ShownEventOwnerSQL = " AND ((owner_type = 'person' AND owner_id IN (SELECT id FROM shown_persons))" +
		" OR (owner_type = 'family' AND owner_id IN (SELECT id FROM shown_families)))"
	ShownAttributeOwnerSQL = " AND person_id IN (SELECT id FROM shown_persons)"
)

const (
	// restrictionValuesSQL is the restriction column's comma-separated values,
	// lowercased with spaces removed, with a comma on each side.
	restrictionValuesSQL = "',' || REPLACE(LOWER(COALESCE(restriction, '')), ' ', '') || ','"
	// notPrivateSQL is the negation of domain.Restriction.IsPrivate: the values
	// hold neither "confidential" nor "privacy".
	notPrivateSQL = "NOT (" + restrictionValuesSQL + " LIKE '%,confidential,%' OR " + restrictionValuesSQL + " LIKE '%,privacy,%')"
)

// Record returns " AND " and the condition that keeps only records p does not
// hide (Privacy.Hides), or "" when p hides none.
func (s PrivacySQL) Record(p Privacy) string {
	if !p.HidePrivate {
		return ""
	}
	return " AND " + notPrivateSQL
}

// PersonConds returns the conditions that keep only the people p does not
// protect (Privacy.Protects). A person is not living when the override says
// deceased, or else, with no override saying living, when there is death
// evidence or the reference date is before the cutoff; a NULL reference date
// is no date, so living.
func (s PrivacySQL) PersonConds(p Privacy) []string {
	var conds []string
	if p.HidePrivate {
		conds = append(conds, notPrivateSQL)
	}
	if p.HideLiving {
		conds = append(conds, "(COALESCE(living_override, '') = 'deceased' OR (COALESCE(living_override, '') <> 'living' AND "+
			"("+s.DeathEvidence+" OR living_ref_date < "+s.DateLiteral(p.LivingCutoff)+")))")
	}
	return conds
}

// Person is PersonConds as " AND "-prefixed SQL, or "" when p protects no one.
func (s PrivacySQL) Person(p Privacy) string {
	conds := s.PersonConds(p)
	if len(conds) == 0 {
		return ""
	}
	return " AND " + strings.Join(conds, " AND ")
}

// ShownFamily returns the conditions, " AND "-prefixed, that keep only the
// families whose own facts p shows: not private, and each partner in the
// shown_persons CTE. It names family columns unqualified.
func (s PrivacySQL) ShownFamily(p Privacy) string {
	return s.Record(p) +
		" AND (partner1_id IS NULL OR partner1_id IN (SELECT id FROM shown_persons))" +
		" AND (partner2_id IS NULL OR partner2_id IN (SELECT id FROM shown_persons))"
}
