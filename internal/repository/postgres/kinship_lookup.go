package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Batched kinship lookups (#829): the set-based reads the descendancy and
// relationship services walk a tree with, one statement per generation rather
// than one per person. Each resolves the branch overlay in SQL exactly as the
// matching single-row read does. The ids travel as one uuid[] parameter (see
// batch_lookup.go), so every statement's text is a package constant whatever
// the set size.

const (
	// pedigreeEdgesByPersonIDsQuery binds (branch, main, ids). On main the two
	// branch parameters are equal and the query degenerates to main's rows.
	pedigreeEdgesByPersonIDsQuery = `
		SELECT ` + pedigreeSelectCols + ` FROM (
			SELECT DISTINCT ON (person_id) ` + pedigreeSelectCols + `, deleted
			FROM pedigree_edges WHERE person_id = ANY($3::uuid[]) AND branch_id IN ($1, $2)
			ORDER BY person_id, (branch_id = $1) DESC
		) o WHERE NOT deleted
		ORDER BY person_id`

	// familyChildrenByFamilyIDsQuery binds (branch, main, ids). The rows are put
	// in the cross-backend order of GetFamilyChildrenByFamilyIDs once their names
	// are resolved (repository.CompareFamilyChildren).
	familyChildrenByFamilyIDsQuery = `
		SELECT ` + familyChildSelectCols + ` FROM (
			SELECT DISTINCT ON (family_id, person_id) ` + familyChildSelectCols + `, deleted
			FROM family_children WHERE family_id = ANY($3::uuid[]) AND branch_id IN ($1, $2)
			ORDER BY family_id, person_id, (branch_id = $1) DESC
		) o WHERE NOT deleted`

	// partnerSetFilter narrows the families overlay to those with a partner in
	// one bound uuid[]. %[1]d is its placeholder number (see idSetFilter).
	partnerSetFilter = `(partner1_id = ANY($%[1]d::uuid[]) OR partner2_id = ANY($%[1]d::uuid[]))`

	// childFamiliesByPersonIDsQuery binds (branch, main, ids).
	childFamiliesByPersonIDsQuery = `
		WITH rc AS (
			SELECT family_id, person_id, relationship_type FROM (
				SELECT DISTINCT ON (family_id, person_id) family_id, person_id, relationship_type, deleted
				FROM family_children WHERE person_id = ANY($3::uuid[]) AND branch_id IN ($1, $2)
				ORDER BY family_id, person_id, (branch_id = $1) DESC
			) o WHERE NOT deleted
		), rf AS (
			SELECT ` + familySelectCols + ` FROM (
				SELECT DISTINCT ON (id) ` + familySelectCols + `, deleted
				FROM families WHERE id IN (SELECT DISTINCT family_id FROM rc) AND branch_id IN ($1, $2)
				ORDER BY id, (branch_id = $1) DESC
			) o WHERE NOT deleted
		), pe AS (
			SELECT person_id, father_id, mother_id FROM (
				SELECT DISTINCT ON (person_id) person_id, father_id, mother_id, deleted
				FROM pedigree_edges WHERE person_id = ANY($3::uuid[]) AND branch_id IN ($1, $2)
				ORDER BY person_id, (branch_id = $1) DESC
			) o WHERE NOT deleted
		)
		SELECT DISTINCT ON (rc.person_id)
			   rc.person_id, f.id, f.partner1_id, f.partner2_id,
			   f.relationship_type, f.marriage_date_raw, f.marriage_date_sort, f.marriage_place,
			   f.marriage_place_lat, f.marriage_place_long, f.marriage_place_origin, f.marriage_notes, f.marriage_type_detail, f.notes, f.restriction, f.gedcom_xref, f.reference_numbers, f.uids, f.gedcom_extensions,
			   f.child_count, f.version, f.updated_at
		FROM rc
		JOIN rf f ON f.id = rc.family_id
		LEFT JOIN pe ON pe.person_id = rc.person_id
		ORDER BY
			rc.person_id,
			CASE
				WHEN pe.person_id IS NOT NULL AND (
					(f.partner1_id IS NOT DISTINCT FROM pe.father_id AND f.partner2_id IS NOT DISTINCT FROM pe.mother_id)
					OR (f.partner1_id IS NOT DISTINCT FROM pe.mother_id AND f.partner2_id IS NOT DISTINCT FROM pe.father_id)
				) THEN 0
				WHEN pe.person_id IS NOT NULL AND (pe.father_id IS NOT NULL OR pe.mother_id IS NOT NULL) AND
					 (pe.father_id IS NULL OR f.partner1_id = pe.father_id OR f.partner2_id = pe.father_id) AND
					 (pe.mother_id IS NULL OR f.partner1_id = pe.mother_id OR f.partner2_id = pe.mother_id)
				THEN 1
				ELSE 2
			END ASC,
			CASE rc.relationship_type
				WHEN 'biological' THEN 0
				WHEN 'adopted' THEN 1
				WHEN 'foster' THEN 2
				ELSE 3
			END ASC,
			f.id ASC`
)

// uuidArray binds ids as one uuid[] parameter.
func uuidArray(ids []uuid.UUID) any {
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = id.String()
	}
	return pq.Array(strs)
}

// GetPedigreeEdgesByPersonIDs retrieves the edges visible on branchID for
// personIDs, ordered by person id (#829).
func (s *ReadModelStore) GetPedigreeEdgesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.PedigreeEdge, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, pedigreeEdgesByPersonIDsQuery,
		branchID.UUID(), domain.MainBranchID.UUID(), uuidArray(personIDs))
	if err != nil {
		return nil, fmt.Errorf("query pedigree edges by person ids: %w", err)
	}
	defer rows.Close()

	var edges []repository.PedigreeEdge
	for rows.Next() {
		var (
			edge               repository.PedigreeEdge
			fatherID, motherID uuid.NullUUID
		)
		if err := rows.Scan(&edge.PersonID, &fatherID, &motherID); err != nil {
			return nil, fmt.Errorf("scan pedigree edge: %w", err)
		}
		if fatherID.Valid {
			edge.FatherID = &fatherID.UUID
		}
		if motherID.Valid {
			edge.MotherID = &motherID.UUID
		}
		edges = append(edges, edge)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := repository.ResolvePedigreeEdgeNames(ctx, s.GetPersonsByIDs, branchID, edges); err != nil {
		return nil, err
	}
	return edges, nil
}

// GetFamiliesForPersons retrieves every family visible on branchID in which any
// of personIDs is a partner, each once, ordered by id (#829).
func (s *ReadModelStore) GetFamiliesForPersons(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.FamilyReadModel, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	args, n := overlayArgs(branchID)
	src := overlaySrc("families", familySelectCols, fmt.Sprintf(partnerSetFilter, n), branchID)
	// #nosec G202 -- familySelectCols and src are built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+familySelectCols+" FROM "+src+" r ORDER BY id",
		append(args, uuidArray(personIDs))...)
	if err != nil {
		return nil, fmt.Errorf("query families for persons: %w", err)
	}
	defer rows.Close()
	families, err := drainRows(rows, scanFamilyRow)
	if err != nil {
		return nil, fmt.Errorf("scan families for persons: %w", err)
	}
	return s.withFamilyNames(ctx, branchID, families)
}

// GetFamilyChildrenByFamilyIDs retrieves the child links visible on branchID of
// every family in familyIDs (#829), in the order the interface documents.
func (s *ReadModelStore) GetFamilyChildrenByFamilyIDs(ctx context.Context, branchID domain.BranchID, familyIDs []uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	if len(familyIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, familyChildrenByFamilyIDsQuery,
		branchID.UUID(), domain.MainBranchID.UUID(), uuidArray(familyIDs))
	if err != nil {
		return nil, fmt.Errorf("query family children by family ids: %w", err)
	}
	defer rows.Close()
	children, err := scanFamilyChildRows(rows)
	if err != nil {
		return nil, err
	}
	if children, err = s.withFamilyChildNames(ctx, branchID, children); err != nil {
		return nil, err
	}
	slices.SortStableFunc(children, repository.CompareFamilyChildren)
	return children, nil
}

type prefixRowScanner struct {
	rows   *sql.Rows
	prefix []any
}

func (p prefixRowScanner) Scan(dest ...any) error {
	return p.rows.Scan(append(p.prefix, dest...)...)
}

// GetChildFamiliesByPersonIDs retrieves the primary child family visible on
// branchID for each person in personIDs, ordered per person by
// CompareChildFamilies.
func (s *ReadModelStore) GetChildFamiliesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) (map[uuid.UUID]repository.FamilyReadModel, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, childFamiliesByPersonIDsQuery,
		branchID.UUID(), domain.MainBranchID.UUID(), uuidArray(personIDs))
	if err != nil {
		return nil, fmt.Errorf("query child families by person ids: %w", err)
	}
	defer rows.Close()

	var personKeys []uuid.UUID
	var families []repository.FamilyReadModel
	for rows.Next() {
		var pID uuid.UUID
		f, err := scanFamily(prefixRowScanner{rows: rows, prefix: []any{&pID}})
		if err != nil {
			return nil, fmt.Errorf("scan child family by person id: %w", err)
		}
		personKeys = append(personKeys, pID)
		families = append(families, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(families) == 0 {
		return map[uuid.UUID]repository.FamilyReadModel{}, nil
	}
	families, err = s.withFamilyNames(ctx, branchID, families)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]repository.FamilyReadModel, len(personKeys))
	for i, pID := range personKeys {
		out[pID] = families[i]
	}
	return out, nil
}
