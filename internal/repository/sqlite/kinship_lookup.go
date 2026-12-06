package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Batched kinship lookups (#829): the set-based reads the descendancy and
// relationship services walk a tree with, one statement per generation rather
// than one per person. Each resolves the branch overlay in SQL exactly as the
// matching single-row read does. The ids travel as one JSON-array parameter
// unpacked by json_each (see batch_lookup.go), so every statement's text is a
// package constant whatever the set size.

const (
	// pedigreeEdgesByPersonIDsQuery binds (branch, ids JSON, branch, main).
	pedigreeEdgesByPersonIDsQuery = `
		SELECT person_id, father_id, mother_id
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY person_id ORDER BY (branch_id = ?) DESC) AS rn
			FROM pedigree_edges
			WHERE person_id IN (SELECT value FROM json_each(?)) AND branch_id IN (?, ?)
		)
		WHERE rn = 1 AND deleted = 0
		ORDER BY person_id`

	// familyChildrenByFamilyIDsQuery binds (branch, ids JSON, branch, main). The
	// rows are put in the cross-backend order of GetFamilyChildrenByFamilyIDs
	// once their names are resolved (repository.CompareFamilyChildren).
	familyChildrenByFamilyIDsQuery = `
		SELECT ` + familyChildSelectCols + `
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY family_id, person_id ORDER BY (branch_id = ?) DESC) AS rn
			FROM family_children
			WHERE family_id IN (SELECT value FROM json_each(?)) AND branch_id IN (?, ?)
		)
		WHERE rn = 1 AND deleted = 0`

	// partnerSetFilter narrows the families overlay to those with a partner in
	// the one bound JSON array (bound twice: once per partner column).
	partnerSetFilter = `(partner1_id IN (SELECT value FROM json_each(?)) OR partner2_id IN (SELECT value FROM json_each(?)))`

	// childFamiliesByPersonIDsQuery binds (branch, ids JSON, branch, main,
	// branch, branch, main, branch, ids JSON, branch, main).
	childFamiliesByPersonIDsQuery = `
		WITH fc AS (
			SELECT person_id, family_id, relationship_type FROM (
				SELECT person_id, family_id, relationship_type, deleted,
					   ROW_NUMBER() OVER (PARTITION BY family_id, person_id ORDER BY (branch_id = ?) DESC) AS rn
				FROM family_children
				WHERE person_id IN (SELECT value FROM json_each(?)) AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		), rf AS (
			SELECT ` + familySelectCols + ` FROM (
				SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
				FROM families
				WHERE id IN (SELECT DISTINCT family_id FROM fc) AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		), pe AS (
			SELECT person_id, father_id, mother_id FROM (
				SELECT person_id, father_id, mother_id, deleted,
					   ROW_NUMBER() OVER (PARTITION BY person_id ORDER BY (branch_id = ?) DESC) AS rn
				FROM pedigree_edges
				WHERE person_id IN (SELECT value FROM json_each(?)) AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		)
		SELECT person_id, ` + familySelectCols + ` FROM (
			SELECT fc.person_id, f.id, f.partner1_id, f.partner2_id,
				   f.relationship_type, f.marriage_date_raw, f.marriage_date_sort, f.marriage_place,
				   f.marriage_place_lat, f.marriage_place_long, f.marriage_place_origin, f.marriage_notes, f.marriage_type_detail, f.notes, f.restriction, f.gedcom_xref, f.reference_numbers, f.uids, f.gedcom_extensions,
				   f.child_count, f.version, f.updated_at,
				   ROW_NUMBER() OVER (
					   PARTITION BY fc.person_id
					   ORDER BY
						   CASE
							   WHEN pe.person_id IS NOT NULL AND (
								   (COALESCE(f.partner1_id, '') = COALESCE(pe.father_id, '') AND COALESCE(f.partner2_id, '') = COALESCE(pe.mother_id, ''))
								   OR (COALESCE(f.partner1_id, '') = COALESCE(pe.mother_id, '') AND COALESCE(f.partner2_id, '') = COALESCE(pe.father_id, ''))
							   ) THEN 0
							   WHEN pe.person_id IS NOT NULL AND (pe.father_id IS NOT NULL OR pe.mother_id IS NOT NULL) AND
									(pe.father_id IS NULL OR f.partner1_id = pe.father_id OR f.partner2_id = pe.father_id) AND
									(pe.mother_id IS NULL OR f.partner1_id = pe.mother_id OR f.partner2_id = pe.mother_id)
							   THEN 1
							   ELSE 2
						   END ASC,
						   CASE fc.relationship_type
							   WHEN 'biological' THEN 0
							   WHEN 'adopted' THEN 1
							   WHEN 'foster' THEN 2
							   ELSE 3
						   END ASC,
						   f.id ASC
				   ) AS pick_rn
			FROM fc
			JOIN rf f ON f.id = fc.family_id
			LEFT JOIN pe ON pe.person_id = fc.person_id
		) WHERE pick_rn = 1`
)

// idsJSON encodes ids as the JSON array json_each unpacks.
func idsJSON(ids []uuid.UUID) (string, error) {
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = id.String()
	}
	encoded, err := json.Marshal(strs)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// GetPedigreeEdgesByPersonIDs retrieves the edges visible on branchID for
// personIDs, ordered by person id (#829).
func (s *ReadModelStore) GetPedigreeEdgesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.PedigreeEdge, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	ids, err := idsJSON(personIDs)
	if err != nil {
		return nil, fmt.Errorf("encode pedigree edge ids: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, pedigreeEdgesByPersonIDsQuery,
		branchID.String(), ids, branchID.String(), mainBranchID)
	if err != nil {
		return nil, fmt.Errorf("query pedigree edges by person ids: %w", err)
	}
	defer rows.Close()

	var edges []repository.PedigreeEdge
	for rows.Next() {
		var personID, fatherID, motherID sql.NullString
		if err := rows.Scan(&personID, &fatherID, &motherID); err != nil {
			return nil, fmt.Errorf("scan pedigree edge: %w", err)
		}
		pID, err := uuid.Parse(personID.String)
		if err != nil {
			return nil, fmt.Errorf("parse pedigree edge person id: %w", err)
		}
		edge := repository.PedigreeEdge{PersonID: pID}
		if edge.FatherID, err = parseNullUUID(fatherID); err != nil {
			return nil, fmt.Errorf("parse pedigree edge father id: %w", err)
		}
		if edge.MotherID, err = parseNullUUID(motherID); err != nil {
			return nil, fmt.Errorf("parse pedigree edge mother id: %w", err)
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
	ids, err := idsJSON(personIDs)
	if err != nil {
		return nil, fmt.Errorf("encode family partner ids: %w", err)
	}
	sub, args := factOverlaySubquery("families", partnerSetFilter, []any{ids, ids}, branchID)
	// #nosec G202 -- familySelectCols and sub are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+familySelectCols+" FROM "+sub+" r ORDER BY id", args...)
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
	ids, err := idsJSON(familyIDs)
	if err != nil {
		return nil, fmt.Errorf("encode family child ids: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, familyChildrenByFamilyIDsQuery,
		branchID.String(), ids, branchID.String(), mainBranchID)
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
	ids, err := idsJSON(personIDs)
	if err != nil {
		return nil, fmt.Errorf("encode child family person ids: %w", err)
	}
	bStr := branchID.String()
	rows, err := s.db.QueryContext(ctx, childFamiliesByPersonIDsQuery,
		bStr, ids, bStr, mainBranchID,
		bStr, bStr, mainBranchID,
		bStr, ids, bStr, mainBranchID,
	)
	if err != nil {
		return nil, fmt.Errorf("query child families by person ids: %w", err)
	}
	defer rows.Close()

	var personKeys []uuid.UUID
	var families []repository.FamilyReadModel
	for rows.Next() {
		var personIDStr string
		f, err := scanFamily(prefixRowScanner{rows: rows, prefix: []any{&personIDStr}})
		if err != nil {
			return nil, fmt.Errorf("scan child family by person id: %w", err)
		}
		pID, err := uuid.Parse(personIDStr)
		if err != nil {
			return nil, fmt.Errorf("parse child family person id: %w", err)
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

// parseNullUUID parses an optional uuid column; NULL is nil.
func parseNullUUID(v sql.NullString) (*uuid.UUID, error) {
	if !v.Valid {
		return nil, nil
	}
	id, err := uuid.Parse(v.String)
	if err != nil {
		return nil, err
	}
	return &id, nil
}
