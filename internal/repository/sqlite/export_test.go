package sqlite

import (
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// GlobalHistoryPlan returns SQLite's query plan for ReadGlobalHistory's page
// and count queries, so a test can pin that they walk an index (#739 review).
func (s *EventStore) GlobalHistoryPlan(q repository.GlobalHistoryQuery) (page, count []string, err error) {
	countQuery, pageQuery, countArgs, pageArgs := globalHistorySQL(q)
	explain := func(query string, args ...any) ([]string, error) {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var steps []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				return nil, err
			}
			steps = append(steps, detail)
		}
		return steps, rows.Err()
	}
	if page, err = explain(pageQuery, append(pageArgs, 20, 0)...); err != nil {
		return nil, nil, err
	}
	count, err = explain(countQuery, countArgs...)
	return page, count, err
}

// SearchPersonsPlan returns SQLite's query plan for a plain (substring) name
// search, so a test can pin that alternate names are not rescanned per person.
func (s *ReadModelStore) SearchPersonsPlan(opts repository.SearchOptions) ([]string, error) {
	query, args := searchPersonsLikeSQL(opts)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return nil, err
		}
		steps = append(steps, detail)
	}
	return steps, rows.Err()
}

// ReadModelTables exposes the tables ResetReadModel empties to the external tests.
var ReadModelTables = readModelTables

// CleanupDeletes exposes the session and audit cleanup deletes, by table, so
// a test can pin that an index serves each (#1433).
var CleanupDeletes = map[string]string{
	"sessions":      deleteExpiredSessionsSQL,
	"auth_audit":    deleteOldAuthAuditSQL,
	"geocode_cache": deleteOldGeocodeAnswersSQL,
}

// TreeTables exposes the tables EmptyTree clears to the external tests.
var TreeTables = treeTables

// MaxHeldWrites is how many writes a tree transaction's guarded stores hold.
const MaxHeldWrites = maxHeldWrites

// ReadBranchTypesPlan returns SQLite's query plan for ReadBranchTypes, so a
// test can pin that a page walks an index in order (#1613).
func (s *EventStore) ReadBranchTypesPlan(filter repository.EventTypeFilter) (string, error) {
	query, args := readBranchTypesSQL(domain.MainBranchID, filter, 7, 8)
	var id, parent, unused int
	var detail string
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return "", err
		}
		plan += detail + " | "
	}
	return plan, rows.Err()
}
