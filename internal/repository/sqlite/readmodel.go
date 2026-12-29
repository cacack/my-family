package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ReadModelStore is a SQLite implementation of repository.ReadModelStore.
type ReadModelStore struct {
	db repository.DBTX
	// branchCapable reports whether the branch-scoped tables carry the composite
	// (id, branch_id) PRIMARY KEY that a branch's copy-on-write shadow row needs.
	// A freshly created schema always does; a database created before #669 (or,
	// for the person/family fact tables, before #757, for the evidence tables,
	// before #758, for media, before #759, or for the GPS artifacts, before #760)
	// keeps its pre-branch key
	// (SQLite cannot alter a PK in place), so branch writes
	// are refused with repository.ErrBranchesUnsupported rather than failing later
	// on an opaque constraint violation. See detectBranchCapable and issue #680.
	branchCapable bool
}

// mainBranchID is the string form of domain.MainBranchID (the all-zeros UUID),
// used as the default branch_id for mainline rows and as the fallback branch in
// the overlay resolution (ADR-005 / #669).
var mainBranchID = domain.MainBranchID.String()

// ErrConflictingEventsTables is returned by NewReadModelStore when a database holds
// BOTH a pre-#733 read-model `events` table (one carrying owner_type) and a
// `life_events` table. Which of the two holds the live life facts cannot be decided
// from the schema, so the store refuses to open rather than guess: renaming would
// fail, and silently preferring either one risks serving an empty or stale table
// while the real rows sit orphaned.
var ErrConflictingEventsTables = errors.New(
	`this database holds both a pre-#733 read-model "events" table and a "life_events" table: ` +
		`the migration state is ambiguous — either could hold the live life facts, so the read model ` +
		`refuses to open. Inspect both tables manually, keep the one with the current rows as ` +
		`"life_events", and drop or archive the other (see issue #733)`)

// NewReadModelStore creates a new SQLite read model store.
//
// It can fail at construction. On a pre-#733 database — one whose life-fact table is
// still named `events` — it performs the rename to `life_events` and returns an error
// if that rename cannot be completed, including ErrConflictingEventsTables when both
// table names are already taken. Nothing is served from a half-migrated schema.
//
// On such a pre-#733 database this store must be constructed BEFORE the event store:
// the event store refuses a database whose `events` table is the read model's
// (ErrReadModelEventsTable), and this constructor is what frees the name. On a fresh
// or already-migrated database the construction order does not matter.
func NewReadModelStore(db *sql.DB) (*ReadModelStore, error) {
	store := &ReadModelStore{db: db}
	if err := store.createTables(); err != nil {
		return nil, fmt.Errorf("failed to create tables: %w", err)
	}
	store.branchCapable = store.detectBranchCapable()
	if !store.branchCapable {
		slog.Warn("sqlite read model predates branch support (single-column primary key): " +
			"mainline reads and writes work, branch writes are refused; " +
			"stop the server and run `myfamily rebuild` to enable branches (#680)")
	}
	return store, nil
}

// detectBranchCapable reports whether every table in branchKeyedTables carries
// branch_id in its PRIMARY KEY. persons stands for the seven #669 slice tables,
// which all gained their composite key in the same schema revision; the
// person/family fact tables gained theirs later (#757), the evidence tables
// later still (#758), then media (#759) and last the GPS artifact tables (#760),
// so a database built between two revisions has some
// branch-capable tables and some single-key ones.
// Such a database refuses EVERY branch write, not just the newer tables': a branch
// DeletePerson must tombstone the person's facts too, and letting half the
// branch model write would leave branches that cannot be deleted cleanly. On any
// error it returns false (fail closed — refusing a branch write is safer than
// attempting one the schema can't hold).
func (s *ReadModelStore) detectBranchCapable() bool {
	for _, table := range branchKeyedTables {
		if !s.hasBranchKey(table) {
			return false
		}
	}
	return true
}

// hasBranchKey reports whether branch_id is part of table's PRIMARY KEY. PRAGMA
// table_info marks each primary-key column with a non-zero `pk` ordinal. Checking
// for branch_id itself (rather than for a multi-column key) matters for tables
// such as source_external_ids whose pre-branch key was already composite
// (source_id, sequence). table must be a package constant.
func (s *ReadModelStore) hasBranchKey(table string) bool {
	// #nosec G202 -- table comes from the fixed branchKeyedTables list, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false
	}
	defer func() { _ = rows.Close() }()

	branchInKey := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false
		}
		if pk > 0 && name == "branch_id" {
			branchInKey = true
		}
	}
	if rows.Err() != nil {
		return false
	}
	return branchInKey
}

// guardBranchWrite refuses a write scoped to a non-main branch when the schema
// cannot represent branch rows. Mainline writes are always allowed.
func (s *ReadModelStore) guardBranchWrite(branchID domain.BranchID) error {
	if branchID.IsMain() || s.branchCapable {
		return nil
	}
	return repository.ErrBranchesUnsupported
}

// createTables creates the read model schema if it doesn't exist.
func (s *ReadModelStore) createTables() error {
	// Rename a PRE-EXISTING read-model `events` table to `life_events` FIRST, before
	// the schema block below creates an empty `life_events` — after that the rename
	// would fail and strand the legacy rows in an orphaned table (#733).
	//
	// Its error is FATAL and returned immediately: unlike the ADD COLUMN migrations in
	// this file, this is a DESTRUCTIVE rename, so it must not follow runMigrations'
	// best-effort swallow idiom. See renameLegacyEventsTable for why.
	if err := s.renameLegacyEventsTable(); err != nil {
		return err
	}

	// Add the #669 branch columns to any PRE-EXISTING slice table FIRST. The schema
	// block below creates indexes on branch_id in the same batch as the tables, so on
	// an upgraded database (tables already exist without branch_id) those CREATE INDEX
	// statements would fail with "no such column: branch_id" and abort startup
	// entirely. Running the ALTERs up front makes the batch valid for both a fresh
	// database (the ALTERs no-op because the tables don't exist yet, then CREATE TABLE
	// defines branch_id inline) and an upgraded one.
	s.migrateBranchColumns()

	// Create core tables. personFullNameExpr is a package constant; this DDL
	// takes no external input.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	_, err := s.db.Exec(`
		-- Persons table
		CREATE TABLE IF NOT EXISTS persons (
			id TEXT NOT NULL,
			given_name TEXT NOT NULL,
			surname TEXT NOT NULL,
			full_name TEXT GENERATED ALWAYS AS ` + personFullNameExpr + ` STORED,
			gender TEXT,
			birth_date_raw TEXT,
			birth_date_sort TEXT,
			birth_place TEXT,
			death_date_raw TEXT,
			death_date_sort TEXT,
			death_place TEXT,
			notes TEXT,
			research_status TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			-- Branch scoping (ADR-005 / #669): (id, branch_id) is the row identity so
			-- a branch can hold a copy-on-write shadow row (or a deleted=1 tombstone)
			-- layered over the mainline row. branch_id defaults to MainBranchID (all-zeros).
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		-- Index leading with branch_id for PurgeBranch's DELETE ... WHERE branch_id = ?
		-- and the overlay's branch_id IN filter; the composite PK leads with id, so
		-- branch_id alone is otherwise unindexed (#669). No (id, branch_id) index is
		-- defined: the PK autoindex already serves that prefix.
		CREATE INDEX IF NOT EXISTS idx_persons_branch ON persons(branch_id);
		CREATE INDEX IF NOT EXISTS idx_persons_surname ON persons(surname, given_name);
		CREATE INDEX IF NOT EXISTS idx_persons_birth_date ON persons(birth_date_sort);
		CREATE INDEX IF NOT EXISTS idx_persons_full_name ON persons(full_name);
		CREATE INDEX IF NOT EXISTS idx_persons_research_status ON persons(research_status);

		-- Families table
		CREATE TABLE IF NOT EXISTS families (
			id TEXT NOT NULL,
			partner1_id TEXT,
			-- The partner, child and parent name columns here and in family_children
			-- and pedigree_edges are legacy: unused since #1207 resolved them at read time.
			partner1_given_name TEXT,
			partner1_surname TEXT,
			partner2_id TEXT,
			partner2_given_name TEXT,
			partner2_surname TEXT,
			relationship_type TEXT,
			marriage_date_raw TEXT,
			marriage_date_sort TEXT,
			marriage_place TEXT,
			child_count INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			-- Branch scoping (ADR-005 / #669): identity is (id, branch_id). The partner
			-- foreign keys to persons(id) are dropped because persons is now keyed by
			-- (id, branch_id); read-model referential integrity is guaranteed write-side.
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_families_branch ON families(branch_id);
		CREATE INDEX IF NOT EXISTS idx_families_partner1 ON families(partner1_id);
		CREATE INDEX IF NOT EXISTS idx_families_partner2 ON families(partner2_id);

		-- Family children table
		CREATE TABLE IF NOT EXISTS family_children (
			family_id TEXT NOT NULL,
			person_id TEXT NOT NULL,
			person_given_name TEXT,
			person_surname TEXT,
			relationship_type TEXT NOT NULL DEFAULT 'biological',
			sequence INTEGER,
			-- Branch scoping (ADR-005 / #669): identity is (family_id, person_id, branch_id).
			-- FKs dropped (parents keyed by (id, branch_id)); cascade is done in code.
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (family_id, person_id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_family_children_branch ON family_children(branch_id);
		CREATE INDEX IF NOT EXISTS idx_family_children_person ON family_children(person_id);

		-- Pedigree edges table
		CREATE TABLE IF NOT EXISTS pedigree_edges (
			person_id TEXT NOT NULL,
			father_id TEXT,
			mother_id TEXT,
			father_name TEXT,
			mother_name TEXT,
			-- Branch scoping (ADR-005 / #669): identity is (person_id, branch_id).
			-- FKs to persons(id) dropped (persons keyed by (id, branch_id)).
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (person_id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_pedigree_father ON pedigree_edges(father_id);
		CREATE INDEX IF NOT EXISTS idx_pedigree_mother ON pedigree_edges(mother_id);
		CREATE INDEX IF NOT EXISTS idx_pedigree_edges_branch ON pedigree_edges(branch_id);

		-- Sources table. Branch-aware (#758): (id, branch_id) row identity + deleted
		-- tombstone.
		CREATE TABLE IF NOT EXISTS sources (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			source_type TEXT NOT NULL,
			title TEXT NOT NULL,
			author TEXT,
			publisher TEXT,
			publish_date_raw TEXT,
			publish_date_sort TEXT,
			url TEXT,
			repository_id TEXT,
			repository_name TEXT,
			collection_name TEXT,
			call_number TEXT,
			notes TEXT,
			gedcom_xref TEXT,
			citation_count INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_sources_title ON sources(title);
		CREATE INDEX IF NOT EXISTS idx_sources_type ON sources(source_type);

		-- Citations table. Branch-aware (#758): (id, branch_id) row identity + deleted
		-- tombstone.
		CREATE TABLE IF NOT EXISTS citations (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			source_id TEXT NOT NULL,
			source_title TEXT,
			fact_type TEXT NOT NULL,
			fact_owner_id TEXT NOT NULL,
			page TEXT,
			volume TEXT,
			source_quality TEXT,
			informant_type TEXT,
			evidence_type TEXT,
			quoted_text TEXT,
			analysis TEXT,
			template_id TEXT,
			fields_data TEXT,
			gedcom_xref TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
			-- FK to sources(id) dropped: sources is keyed by (id, branch_id) for branch
			-- scoping (#758). DeleteSource cascades citations in code.
		);

		CREATE INDEX IF NOT EXISTS idx_citations_source ON citations(source_id);
		CREATE INDEX IF NOT EXISTS idx_citations_fact ON citations(fact_type, fact_owner_id);
		CREATE INDEX IF NOT EXISTS idx_citations_owner ON citations(fact_owner_id);

		-- Media table
		-- Branch-aware for METADATA only (#759): (id, branch_id) row identity +
		-- deleted tombstone. file_data/thumbnail_data are nullable because a branch
		-- shadow row of a mainline item carries none: the bytes stay on the item's
		-- origin row and are shared (see the blob rule on repository.ReadModelStore).
		CREATE TABLE IF NOT EXISTS media (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			entity_type TEXT NOT NULL,
			entity_id TEXT NOT NULL,
			title TEXT NOT NULL,
			description TEXT,
			mime_type TEXT NOT NULL,
			media_type TEXT NOT NULL,
			filename TEXT NOT NULL,
			file_size INTEGER NOT NULL,
			file_data BLOB,
			thumbnail_data BLOB,
			crop_left INTEGER,
			crop_top INTEGER,
			crop_width INTEGER,
			crop_height INTEGER,
			gedcom_xref TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			-- GEDCOM 7.0 enhanced fields
			files TEXT,        -- JSON array of file references
			format TEXT,       -- Primary format/MIME type
			translations TEXT, -- JSON array of translated titles
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_media_entity ON media(entity_type, entity_id);
		CREATE INDEX IF NOT EXISTS idx_media_type ON media(media_type);

		-- Person names table (for multiple name variants)
		CREATE TABLE IF NOT EXISTS person_names (
			id TEXT NOT NULL,
			person_id TEXT NOT NULL,
			given_name TEXT NOT NULL,
			surname TEXT NOT NULL,
			-- Written by SavePersonName (PersonNameReadModel.JoinFullName, #1130).
			full_name TEXT NOT NULL DEFAULT '',
			name_prefix TEXT,
			name_suffix TEXT,
			surname_prefix TEXT,
			nickname TEXT,
			name_type TEXT NOT NULL DEFAULT '',
			is_primary INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			-- Branch scoping (ADR-005 / #669): identity is (id, branch_id); FK to
			-- persons(id) dropped (persons keyed by (id, branch_id)).
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_person_names_person ON person_names(person_id, branch_id);
		CREATE INDEX IF NOT EXISTS idx_person_names_primary ON person_names(person_id, is_primary);
		CREATE INDEX IF NOT EXISTS idx_person_names_branch ON person_names(branch_id);

		-- Person external identifiers (GEDCOM 7.0 EXID)
		CREATE TABLE IF NOT EXISTS person_external_ids (
			person_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			-- Branch scoping (ADR-005 / #669): identity is (person_id, sequence, branch_id).
			-- EXIDs resolve per-parent bucket; a single deleted=1 marker row represents an
			-- empty branch bucket (tombstone hiding main's identifiers). FK dropped.
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (person_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_person_external_ids_person ON person_external_ids(person_id, branch_id);
		CREATE INDEX IF NOT EXISTS idx_person_external_ids_branch ON person_external_ids(branch_id);

		-- Notes table (shared GEDCOM NOTE records). Branch-aware (#758): (id,
		-- branch_id) row identity + deleted tombstone.
		CREATE TABLE IF NOT EXISTS notes (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			text TEXT NOT NULL,
			mime TEXT,
			language TEXT,
			translations TEXT,
			gedcom_xref TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_notes_gedcom_xref ON notes(gedcom_xref);

		-- Submitters table (GEDCOM SUBM records for file provenance)
		CREATE TABLE IF NOT EXISTS submitters (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			address TEXT,
			phone TEXT,
			email TEXT,
			language TEXT,
			media_id TEXT,
			gedcom_xref TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);

		CREATE INDEX IF NOT EXISTS idx_submitters_gedcom_xref ON submitters(gedcom_xref);

		-- Repositories table (GEDCOM REPO records for source document locations)
		CREATE TABLE IF NOT EXISTS repositories (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			address TEXT,
			notes TEXT,
			gedcom_xref TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);

		CREATE INDEX IF NOT EXISTS idx_repositories_gedcom_xref ON repositories(gedcom_xref);

		-- Place facts (ADR-009 §2), projected from PlaceUpdated. Main-only
		-- (PL-005): no branch_id, every branch reads main's facts.
		CREATE TABLE IF NOT EXISTS places (
			id TEXT PRIMARY KEY,
			key TEXT NOT NULL UNIQUE,
			name TEXT,
			parent_key TEXT,
			latitude TEXT,
			longitude TEXT,
			coordinates_origin TEXT,
			version INTEGER NOT NULL,
			updated_at TEXT NOT NULL
		);

		-- Place aliases (ADR-009 §3), projected from PlaceAliased and
		-- PlaceUnaliased: an absorbed key, the target its alias states and the
		-- key it resolves to. Main-only (PL-005), like places.
		CREATE TABLE IF NOT EXISTS place_aliases (
			key TEXT PRIMARY KEY,
			target_key TEXT NOT NULL,
			resolved_key TEXT NOT NULL
		);

		-- GEDCOM schema tags (#1852), projected from GedcomImported: the URI
		-- an imported GEDCOM 7.0 file's HEAD.SCHMA gave each extension tag.
		-- Main-only, like the import.
		CREATE TABLE IF NOT EXISTS gedcom_schema_tags (
			tag TEXT PRIMARY KEY,
			uri TEXT NOT NULL
		);

		-- Historical events (#1893): user-entered events, shown beside the
		-- bundled set (ADR-012 §4), and the bundled events hidden for the
		-- tree. Main-only.
		CREATE TABLE IF NOT EXISTS historical_events (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			start_year INTEGER NOT NULL,
			end_year INTEGER,
			category TEXT NOT NULL,
			countries TEXT,
			citations TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);

		CREATE TABLE IF NOT EXISTS hidden_historical_events (
			event_id TEXT PRIMARY KEY
		);

		-- Place dismissals (#1741), projected from PlaceSuggestionDismissed:
		-- two places, by key in order, an editor said are not one place, so
		-- they are not suggested as one again. Main-only (PL-005).
		CREATE TABLE IF NOT EXISTS place_dismissals (
			key TEXT NOT NULL,
			other_key TEXT NOT NULL,
			PRIMARY KEY (key, other_key)
		);

		-- Place forms and external IDs (ADR-009 §2, §8), projected from
		-- PlaceUpdated: a form per part layout (positional key) of a place's
		-- texts, and its GEDCOM 7.0 EXIDs in order. Main-only (PL-005).
		CREATE TABLE IF NOT EXISTS place_forms (
			place_id TEXT NOT NULL,
			positional_key TEXT NOT NULL,
			form TEXT NOT NULL,
			PRIMARY KEY (place_id, positional_key)
		);

		CREATE TABLE IF NOT EXISTS place_external_ids (
			place_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (place_id, sequence)
		);

		-- Family external identifiers (GEDCOM 7.0 EXID)
		CREATE TABLE IF NOT EXISTS family_external_ids (
			family_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			-- Branch scoping (ADR-005 / #669): identity is (family_id, sequence, branch_id).
			-- Same per-parent bucket + empty-marker tombstone model as person_external_ids.
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (family_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_family_external_ids_family ON family_external_ids(family_id, branch_id);
		CREATE INDEX IF NOT EXISTS idx_family_external_ids_branch ON family_external_ids(branch_id);

		-- Source external identifiers (GEDCOM 7.0 EXID)
		CREATE TABLE IF NOT EXISTS source_external_ids (
			source_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			-- Branch scoping (#758): identity is (source_id, sequence, branch_id), the
			-- same per-parent bucket + empty-marker tombstone model as
			-- person_external_ids. The FK to sources(id) is dropped (sources is keyed
			-- by (id, branch_id)); DeleteSource cascades the bucket in code.
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (source_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_source_external_ids_source ON source_external_ids(source_id, branch_id);

		-- Citation external identifiers (#1175), e.g. an Ancestry _APID. Created
		-- branch-aware: the same per-parent bucket + empty-marker tombstone model
		-- as source_external_ids, with no FK; DeleteCitation and DeleteSource
		-- cascade the bucket in code.
		CREATE TABLE IF NOT EXISTS citation_external_ids (
			citation_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (citation_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_citation_external_ids_citation ON citation_external_ids(citation_id, branch_id);

		-- Repository external identifiers (GEDCOM 7.0 EXID)
		CREATE TABLE IF NOT EXISTS repository_external_ids (
			repository_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (repository_id, sequence),
			FOREIGN KEY (repository_id) REFERENCES repositories(id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS idx_repository_external_ids_repository ON repository_external_ids(repository_id);

		-- Associations table (GEDCOM ASSO records for non-family relationships)
		-- Branch-aware (#757): (id, branch_id) row identity + deleted tombstone.
		CREATE TABLE IF NOT EXISTS associations (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person_id TEXT,
			person_name TEXT,
			family_id TEXT,
			fact_type TEXT,
			fact_id TEXT,
			associate_id TEXT NOT NULL,
			associate_name TEXT,
			role TEXT NOT NULL,
			phrase TEXT,
			notes TEXT,
			note_ids TEXT,
			gedcom_xref TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
			-- FKs to persons(id) dropped: persons is now keyed by (id, branch_id) for
			-- branch scoping (#669), which is incompatible with a lone-id foreign key.
			-- DeletePerson cascades associations in code to preserve mainline behavior.
		);

		CREATE INDEX IF NOT EXISTS idx_associations_person ON associations(person_id);
		CREATE INDEX IF NOT EXISTS idx_associations_associate ON associations(associate_id);
		CREATE INDEX IF NOT EXISTS idx_associations_role ON associations(role);

		-- Life events table (life events for persons and families). Named life_events
		-- rather than events so the read model can share one database with the event
		-- log, which owns the events table (#733). Branch-aware (#757): (id,
		-- branch_id) row identity + deleted tombstone.
		CREATE TABLE IF NOT EXISTS life_events (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			owner_type TEXT NOT NULL,
			owner_id TEXT NOT NULL,
			fact_type TEXT NOT NULL,
			date_raw TEXT,
			date_sort TEXT,
			place TEXT,
			place_lat TEXT,
			place_long TEXT,
			address TEXT,
			description TEXT,
			cause TEXT,
			age TEXT,
			research_status TEXT,
			is_negated INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_life_events_owner ON life_events(owner_type, owner_id);
		CREATE INDEX IF NOT EXISTS idx_life_events_fact_type ON life_events(fact_type);

		-- Attributes table (person attributes). Branch-aware (#757): (id, branch_id)
		-- row identity + deleted tombstone.
		CREATE TABLE IF NOT EXISTS attributes (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person_id TEXT NOT NULL,
			fact_type TEXT NOT NULL,
			value TEXT NOT NULL DEFAULT '',
			date_raw TEXT,
			date_sort TEXT,
			place TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
			-- FK to persons(id) dropped: persons is keyed by (id, branch_id) for branch
			-- scoping (#669). Integrity is enforced write-side; the read model is rebuildable.
		);

		CREATE INDEX IF NOT EXISTS idx_attributes_person ON attributes(person_id);
		CREATE INDEX IF NOT EXISTS idx_attributes_fact_type ON attributes(fact_type);

		-- LDS Ordinances table
		CREATE TABLE IF NOT EXISTS lds_ordinances (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			type_label TEXT NOT NULL,
			person_id TEXT,
			person_name TEXT,
			family_id TEXT,
			parent_family_id TEXT,
			date_raw TEXT,
			date_sort TEXT,
			place TEXT,
			place_lat TEXT,
			place_long TEXT,
			temple TEXT,
			status TEXT,
			status_date TEXT,
			status_time TEXT,
			notes TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);

		CREATE INDEX IF NOT EXISTS idx_lds_ordinances_person ON lds_ordinances(person_id);
		CREATE INDEX IF NOT EXISTS idx_lds_ordinances_family ON lds_ordinances(family_id);
		CREATE INDEX IF NOT EXISTS idx_lds_ordinances_type ON lds_ordinances(type);

		-- Evidence analyses table
		-- Branch-aware (#760): (id, branch_id) row identity + deleted tombstone, like
		-- every GPS artifact table below. subject_id has no foreign key; DeletePerson
		-- and DeleteFamily cascade in code.
		CREATE TABLE IF NOT EXISTS evidence_analyses (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			fact_type TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			citation_ids TEXT,
			conclusion TEXT NOT NULL,
			research_status TEXT,
			notes TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_evidence_analyses_subject ON evidence_analyses(subject_id);
		CREATE INDEX IF NOT EXISTS idx_evidence_analyses_fact_type ON evidence_analyses(fact_type);

		-- Evidence conflicts table (branch-aware, #760)
		CREATE TABLE IF NOT EXISTS evidence_conflicts (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			fact_type TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			analysis_ids TEXT,
			description TEXT NOT NULL,
			resolution TEXT,
			status TEXT NOT NULL,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_evidence_conflicts_subject ON evidence_conflicts(subject_id);
		CREATE INDEX IF NOT EXISTS idx_evidence_conflicts_status ON evidence_conflicts(status);

		-- Research logs table (branch-aware, #760)
		CREATE TABLE IF NOT EXISTS research_logs (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			subject_id TEXT NOT NULL,
			subject_type TEXT NOT NULL,
			repository TEXT NOT NULL,
			search_description TEXT NOT NULL,
			outcome TEXT NOT NULL,
			notes TEXT,
			search_date TEXT NOT NULL,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_research_logs_subject ON research_logs(subject_id);
		CREATE INDEX IF NOT EXISTS idx_research_logs_outcome ON research_logs(outcome);

		-- Proof summaries table (branch-aware, #760)
		CREATE TABLE IF NOT EXISTS proof_summaries (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			fact_type TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			conclusion TEXT NOT NULL,
			argument TEXT NOT NULL,
			analysis_ids TEXT,
			research_status TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_proof_summaries_subject ON proof_summaries(subject_id);
		CREATE INDEX IF NOT EXISTS idx_proof_summaries_fact_type ON proof_summaries(fact_type);

		-- Duplicate pairs marked "not a duplicate" (branch-aware, #1036); id is
		-- the pair id (domain.DuplicatePair.ID).
		CREATE TABLE IF NOT EXISTS duplicate_dismissals (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person1_id TEXT NOT NULL,
			person2_id TEXT NOT NULL,
			reason TEXT,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now')),
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		-- Photo tags (ADR-015): a box on a photo in pixels of the original
		-- image, optionally naming the person in it. Branch-aware, created with
		-- its composite key. The box columns are box_* since left is a keyword.
		CREATE TABLE IF NOT EXISTS media_tags (
			id TEXT NOT NULL,
			branch_id TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			media_id TEXT NOT NULL,
			person_id TEXT,
			box_left INTEGER NOT NULL,
			box_top INTEGER NOT NULL,
			box_width INTEGER,
			box_height INTEGER,
			version INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			deleted INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_media_tags_media ON media_tags(media_id);
		CREATE INDEX IF NOT EXISTS idx_media_tags_person ON media_tags(person_id);

		-- Events whose projection failed after they were appended (#845).
		CREATE TABLE IF NOT EXISTS projection_failures (
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			stream_id TEXT NOT NULL,
			branch_id TEXT NOT NULL,
			version INTEGER NOT NULL,
			event_type TEXT NOT NULL,
			error TEXT NOT NULL,
			failed_at TEXT NOT NULL
		);

		-- The state of a rebuild in progress (#845): the values no event
		-- carries, saved before the reset. ResetReadModel keeps it; a row means
		-- a rebuild has not finished.
		CREATE TABLE IF NOT EXISTS rebuild_state (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			state TEXT NOT NULL
		);

		-- The read-model schema version the tables were created at (#680,
		-- repository.ReadModelSchemaVersion). ResetReadModel keeps it.
		CREATE TABLE IF NOT EXISTS read_model_schema (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		);
	`)
	if err != nil {
		return err
	}

	if err := s.dropLegacyFTS5(); err != nil {
		return err
	}

	if err := s.migratePersonFullName(); err != nil {
		return err
	}

	if err := s.migratePersonNameFullName(); err != nil {
		return err
	}

	// Run schema migrations for existing databases
	s.runMigrations()

	return nil
}

// placeKeyColumns are the key columns of the five place-bearing rows: each holds
// repository.PlaceKey of the place text beside it, NULL when the text has none.
var placeKeyColumns = []struct{ table, column string }{
	{"persons", "birth_place_key"},
	{"persons", "death_place_key"},
	{"families", "marriage_place_key"},
	{"life_events", "place_key"},
	{"attributes", "place_key"},
}

// placeKey is the value of a place key column for text: its
// repository.PlaceKey, or NULL when it has none.
func placeKey(text string) sql.NullString {
	return nullableString(repository.PlaceKey(text))
}

// runMigrations applies schema changes for existing databases.
func (s *ReadModelStore) runMigrations() {
	// Add research_status column if it doesn't exist (for databases created before this column was added)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN research_status TEXT`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_persons_research_status ON persons(research_status)`)

	// Add place coordinate columns for geographic features (issue #105)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN birth_place_lat TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN birth_place_long TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN death_place_lat TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN death_place_long TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN marriage_place_lat TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN marriage_place_long TEXT`)

	// Add the origin of each coordinate pair (issue #1563); NULL reads as imported
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN birth_place_origin TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN death_place_origin TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN marriage_place_origin TEXT`)

	// Add brick wall columns for research tracking (issue #61)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN brick_wall_note TEXT DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN brick_wall_since TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN brick_wall_resolved_at TEXT`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_persons_brick_wall ON persons(brick_wall_since)`)

	// Add is_negated column for negative assertions / NO tags (issue #222).
	// Targets life_events, not events: the latter is the event log's table (#733).
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN is_negated INTEGER NOT NULL DEFAULT 0`)

	// Add the NOTEs nested under birth, death, marriage and life events (issue #1250).
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN birth_notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN death_notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN marriage_notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN notes TEXT`)

	// Add the TYPE of an imported life event (issue #1276).
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN type_detail TEXT`)

	// Mark the death life event holding the record DEAT's own detail (issue #1721).
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN holds_record_detail INTEGER NOT NULL DEFAULT 0`)

	// Add the TYPE under birth, death and marriage (issue #1284).
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN birth_type_detail TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN death_type_detail TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN marriage_type_detail TEXT`)

	// Add a family record's own NOTEs (issue #1267).
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN notes TEXT`)

	// Link a citation to the life event or attribute it cites (issue #1294).
	_, _ = s.db.Exec(`ALTER TABLE citations ADD COLUMN fact_id TEXT`)

	// Add the GEDCOM RESN of each record that has one, and the living rule's
	// projected inputs (ADR-008, issue #1412).
	for _, tbl := range []string{"persons", "families", "sources", "citations", "notes", "media"} {
		// #nosec G202 -- tbl comes from the fixed list above, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + tbl + ` ADD COLUMN restriction TEXT`)
	}
	// Link the copies of one imported OBJE record (issue #1478).
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN group_id TEXT`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_media_group ON media(group_id)`)
	// Where on its owner a GEDCOM media link sat (issue #1753).
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN fact_type TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN fact_id TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN citation_id TEXT`)
	// An item's other places, as JSON (issue #1973).
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN more_places TEXT`)
	// The owner's profile photo (issue #1871).
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN profile_photo INTEGER NOT NULL DEFAULT 0`)
	// The files' names in the media directory, in place of their bytes (ADR-020, issue #100).
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN content_hash TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN thumbnail_hash TEXT`)
	// The record's identifiers in other systems, as JSON, and its DATE (issue #1569).
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN external_ids TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN date_raw TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN living_override TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN death_evidence INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN living_ref_date TEXT`)

	// Keep the xref a person or family was imported under (issue #1849).
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN gedcom_xref TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN gedcom_xref TEXT`)

	// Keep an SLGC's family and an ordinance's status date (issue #1857).
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN parent_family_id TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN status_date TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN place_lat TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN place_long TEXT`)

	// Keep the TIME beneath an ordinance's status date (issue #1938).
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN status_time TEXT`)

	// Keep an ordinance's NOTEs (issue #1982).
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN notes TEXT`)

	// Keep a citation's entry date, its GEDCOM DATA.DATE (issue #1853).
	_, _ = s.db.Exec(`ALTER TABLE citations ADD COLUMN entry_date TEXT`)

	// Keep a person's or family's REFNs and UIDs, as JSON lists (issue #1856).
	// No schema bump: no event logged before #1856 carries them, so a rebuild
	// would leave existing rows empty too; only a re-import fills them.
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN reference_numbers TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN uids TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN reference_numbers TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN uids TEXT`)

	// Keep the extension structures an import does not model, as JSON lists
	// (issue #1858).
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN gedcom_extensions TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN gedcom_extensions TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN gedcom_extensions TEXT`)
	// A child link's PEDI PHRASE and NOTEs (issue #1977).
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN pedigree_phrase TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN notes TEXT`)
	// An association under a person's or a family's event (issue #1981). Its
	// owner is a person or a family, so person_id may be NULL; SQLite cannot
	// drop a NOT NULL in place, so an older table gets it from `myfamily
	// rebuild` (ReadModelSchemaVersion 6).
	_, _ = s.db.Exec(`ALTER TABLE associations ADD COLUMN family_id TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE associations ADD COLUMN fact_type TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE associations ADD COLUMN fact_id TEXT`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_associations_family ON associations(family_id)`)
	_, _ = s.db.Exec(`ALTER TABLE citations ADD COLUMN gedcom_extensions TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN gedcom_extensions TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN gedcom_extensions TEXT`)

	// Link an evidence analysis, conflict or proof summary to the life event or
	// attribute it is about (issue #1304).
	_, _ = s.db.Exec(`ALTER TABLE evidence_analyses ADD COLUMN fact_id TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE evidence_conflicts ADD COLUMN fact_id TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE proof_summaries ADD COLUMN fact_id TEXT`)

	// Add an imported attribute's place coordinates, NOTEs and TYPE (issue #1286).
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN place_lat TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN place_long TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN type_detail TEXT`)

	// Add the place matching key beside each place text, filled from the text
	// by repository.PlaceKey on every save (ADR-009 §1, #1733).
	for _, col := range placeKeyColumns {
		// #nosec G202 -- table and column come from the fixed placeKeyColumns list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + col.table + ` ADD COLUMN ` + col.column + ` TEXT`)
		// #nosec G202 -- table and column come from the fixed placeKeyColumns list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_` + col.table + `_` + col.column + ` ON ` + col.table + `(` + col.column + `)`)
	}

	// Add the NOTEs under a person's GEDCOM NAME (issue #1165).
	_, _ = s.db.Exec(`ALTER TABLE person_names ADD COLUMN notes TEXT`)

	// Keep the GEDCOM NAME value a name was imported with (issue #1850).
	_, _ = s.db.Exec(`ALTER TABLE person_names ADD COLUMN gedcom_value TEXT`)

	// Keep a name's type phrase, the GEDCOM 7.0 TYPE PHRASE (issue #1983).
	_, _ = s.db.Exec(`ALTER TABLE person_names ADD COLUMN name_type_phrase TEXT`)

	// Add GEDCOM 7.0 shared-note (SNOTE) metadata columns (issue #225).
	// SQLite ALTER TABLE ADD COLUMN has no IF NOT EXISTS; rely on the _,_ = swallowing.
	_, _ = s.db.Exec(`ALTER TABLE notes ADD COLUMN mime TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE notes ADD COLUMN language TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE notes ADD COLUMN translations TEXT`)

	// Split family partner names and family-child names into given_name / surname (issue #483).
	// SQLite ALTER TABLE ADD COLUMN has no IF NOT EXISTS; rely on the existing _,_ = swallowing.
	// Legacy columns (partner1_name/partner2_name/person_name) are intentionally NOT dropped
	// on SQLite — project convention is to leave dead columns rather than rebuild tables.
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN partner1_given_name TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN partner1_surname TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN partner2_given_name TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN partner2_surname TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN person_given_name TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN person_surname TEXT`)
	// These name columns (and pedigree_edges.father_name/mother_name) are no
	// longer written or read: family reads resolve member names from the person
	// overlay (#1207), so they are not backfilled either.

	// Add repository_id to sources for ID-based source→repository linkage (issue #525).
	_, _ = s.db.Exec(`ALTER TABLE sources ADD COLUMN repository_id TEXT`)

	// A place's explicit parent (ADR-009 §4, #1737).
	_, _ = s.db.Exec(`ALTER TABLE places ADD COLUMN parent_key TEXT`)

	// Branch scoping for the slice entities (ADR-005 / #669), the person/family
	// facts (#757) and the evidence (#758). Add branch_id + deleted to each table in branchScopedTables. SQLite ALTER TABLE ADD COLUMN has no
	// IF NOT EXISTS, so these bare execs swallow the "duplicate column" error on
	// databases that already have the columns (project convention).
	//
	// NOTE: SQLite cannot alter a table's PRIMARY KEY in place, so an existing
	// database created before #669 keeps its lone-id primary key and can only hold
	// mainline rows. Full branch overlay (a shadow row per branch) requires the
	// composite (id, branch_id) primary key defined in createTables above, which
	// only a freshly built read model has. Such a pre-#669 SQLite database therefore
	// stays main-only for these tables until the read model is recreated from the
	// event store; the branch_id/deleted columns below keep mainline reads working in
	// the meantime. `myfamily rebuild` re-creates the tables with the composite key
	// (#680).
	s.migrateBranchColumns()

	// Secondary indexes leading with branch_id so PurgeBranch's DELETE ... WHERE
	// branch_id = ? (and the overlay's branch_id IN filter) is index-driven rather
	// than a full-table scan; the composite PK leads with id (#669). No (id, branch_id)
	// indexes are created: the composite PK's autoindex already covers that prefix
	// (confirmed via EXPLAIN QUERY PLAN), so a separate one would only add write cost.
	for _, tbl := range branchScopedTables {
		// #nosec G202 -- tbl comes from the fixed branchScopedTables list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_` + tbl + `_branch ON ` + tbl + `(branch_id)`)
	}

	// Refresh the collection-table indexes to include branch_id (the overlay filters
	// on parent + branch), matching the postgres schema. Old single-column variants
	// are replaced.
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_person_names_person`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_person_names_person ON person_names(person_id, branch_id)`)
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_person_external_ids_person`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_person_external_ids_person ON person_external_ids(person_id, branch_id)`)
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_family_external_ids_family`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_family_external_ids_family ON family_external_ids(family_id, branch_id)`)
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_source_external_ids_source`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_source_external_ids_source ON source_external_ids(source_id, branch_id)`)

	// Composite UNIQUE indexes matching every ON CONFLICT target used by the slice
	// upserts (SavePerson/SaveFamily/SavePersonName/SaveFamilyChild/SavePedigreeEdge
	// and the branch tombstones). A freshly built read model already gets these from
	// its composite PRIMARY KEY autoindex, but SQLite cannot add that composite PK to
	// a pre-#669 database in place, so an UPGRADED DB keeps its old single-column PK
	// and has no unique index for the (id, branch_id)/(family_id, person_id, branch_id)/
	// (person_id, branch_id) conflict targets — without which even a mainline projection
	// write (ON CONFLICT ... DO UPDATE) fails. Creating them here keeps upgraded DBs
	// writable; on fresh DBs the IF NOT EXISTS duplicate is harmless (a second unique
	// index over the same columns as the PK autoindex). The pre-#669 rows are all
	// branch_id = main and were already unique under the old PK, so uniqueness holds.
	// The *_external_ids tables are omitted: they use plain DELETE+INSERT
	// (no ON CONFLICT) and carry multiple rows per (parent, branch), so a unique index
	// on the parent+branch would be wrong.
	for _, idx := range []struct{ name, table, cols string }{
		{"idx_persons_id_branch", "persons", "id, branch_id"},
		{"idx_families_id_branch", "families", "id, branch_id"},
		{"idx_person_names_id_branch", "person_names", "id, branch_id"},
		{"idx_family_children_fam_person_branch", "family_children", "family_id, person_id, branch_id"},
		{"idx_pedigree_edges_person_branch", "pedigree_edges", "person_id, branch_id"},
		// Person/family facts (#757): same reasoning for a database created before
		// these tables gained their composite key.
		{"idx_life_events_id_branch", "life_events", "id, branch_id"},
		{"idx_attributes_id_branch", "attributes", "id, branch_id"},
		{"idx_associations_id_branch", "associations", "id, branch_id"},
		// Evidence (#758): same reasoning for a database created before these
		// tables gained their composite key.
		{"idx_sources_id_branch", "sources", "id, branch_id"},
		{"idx_citations_id_branch", "citations", "id, branch_id"},
		{"idx_notes_id_branch", "notes", "id, branch_id"},
		// Media (#759): same reasoning for a database created before media gained
		// its composite key.
		{"idx_media_id_branch", "media", "id, branch_id"},
		// GPS artifacts (#760): same reasoning for a database created before
		// these tables gained their composite key.
		{"idx_evidence_analyses_id_branch", "evidence_analyses", "id, branch_id"},
		{"idx_evidence_conflicts_id_branch", "evidence_conflicts", "id, branch_id"},
		{"idx_research_logs_id_branch", "research_logs", "id, branch_id"},
		{"idx_proof_summaries_id_branch", "proof_summaries", "id, branch_id"},
		{"idx_duplicate_dismissals_id_branch", "duplicate_dismissals", "id, branch_id"},
	} {
		// #nosec G201 -- idx fields are internal constants, never user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ` + idx.name + ` ON ` + idx.table + `(` + idx.cols + `)`)
	}
}

// branchScopedTables are every read-model table carrying branch_id/deleted: the
// seven #669 slice tables, the three person/family fact tables (#757), the
// four evidence tables (#758), media (#759) and the four GPS artifact tables
// (#760). PurgeBranch drops a branch's rows from each, and runMigrations gives
// each its branch_id-leading index.
var branchScopedTables = []string{
	"persons", "families", "family_children", "pedigree_edges",
	"person_names", "person_external_ids", "family_external_ids",
	"life_events", "attributes", "associations",
	"sources", "source_external_ids", "citations", "notes",
	"media",
	"evidence_analyses", "evidence_conflicts", "research_logs", "proof_summaries",
	// Duplicate dismissals (#1036), citation external IDs (#1175) and photo
	// tags (ADR-015): created with their composite key, so they need no place
	// in branchKeyedTables.
	"duplicate_dismissals", "citation_external_ids", "media_tags",
}

// branchKeyedTables are the branch-scoped tables whose row identity must include
// branch_id for a branch shadow row to exist. persons stands for the seven #669
// slice tables (they gained their composite key in one schema revision), the
// fact tables for #757, the evidence tables for #758, media for #759 and the GPS
// artifact tables for #760.
// detectBranchCapable
// requires branch_id in every one of their PRIMARY KEYs.
var branchKeyedTables = []string{
	"persons",
	"life_events", "attributes", "associations",
	"sources", "source_external_ids", "citations", "notes",
	"media",
	"evidence_analyses", "evidence_conflicts", "research_logs", "proof_summaries",
}

// migrateBranchColumns adds the #669 branch_id/deleted columns to any slice table
// that predates them. SQLite has no ALTER TABLE ... ADD COLUMN IF NOT EXISTS, so
// (per this file's convention) the duplicate-column error is swallowed; the same
// applies when the table does not exist yet on a fresh database. It is idempotent
// and safe to call more than once, and MUST run before any index on branch_id is
// created — see the note in createTables.
func (s *ReadModelStore) migrateBranchColumns() {
	for _, tbl := range branchScopedTables {
		// #nosec G201 -- tbl comes from the fixed branchScopedTables list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + tbl + ` ADD COLUMN branch_id TEXT NOT NULL DEFAULT '` + mainBranchID + `'`)
		// #nosec G201 -- tbl comes from the fixed branchScopedTables list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + tbl + ` ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0`)
	}
}

// renameLegacyEventsTable renames a pre-#733 read-model `events` table to
// `life_events`, preserving its rows. It is idempotent and MUST run before
// createTables' DDL batch — see the note there.
//
// EVERY failure is reported, none swallowed. This is a DESTRUCTIVE rename, not one of
// this file's additive ADD COLUMN migrations, so it deliberately does NOT follow
// runMigrations' best-effort idiom. If a needed rename is skipped, the DDL batch
// creates an empty `life_events` beside the still-populated legacy table,
// NewReadModelStore returns success, and every GetEvent/ListEvents answers zero rows
// while the real data sits orphaned. Worse, it never recovers: the next open sees
// `life_events` and takes the already-migrated path. A startup failure is
// recoverable; a silently empty read model is not.
//
// The owner_type discriminator (eventsTableBelongsToReadModel) is the load-bearing
// guard: the event log's own `events` table lives in the same database once both
// stores share one SQLITE_PATH (ADR-002), and only the read model's table has that
// column. Without the check this would rename the event log's source of truth out
// from under it. Do not remove it, and do not treat a failed probe as "not legacy".
func (s *ReadModelStore) renameLegacyEventsTable() error {
	legacy, err := eventsTableBelongsToReadModel(context.Background(), s.db)
	if err != nil {
		return fmt.Errorf("check whether the events table belongs to the read model: %w", err)
	}
	if !legacy {
		// Fresh database, already migrated, or the table is the event log's: nothing to do.
		return nil
	}

	var existing int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'life_events'`,
	).Scan(&existing); err != nil {
		return fmt.Errorf("check for an existing life_events table: %w", err)
	}
	if existing > 0 {
		return ErrConflictingEventsTables
	}

	// SQLite carries indexes across ALTER TABLE ... RENAME TO, so the old idx_events_*
	// names would end up attached to life_events beside the new idx_life_events_* ones.
	// Spelled out rather than looped over a slice so each statement is a static string
	// literal: nothing is concatenated into SQL here, which is both simpler to audit and
	// keeps SQL-injection scanners from flagging a query they cannot see is constant.
	if _, err := s.db.Exec(`DROP INDEX IF EXISTS idx_events_owner`); err != nil {
		return fmt.Errorf("drop stale read-model index idx_events_owner: %w", err)
	}
	if _, err := s.db.Exec(`DROP INDEX IF EXISTS idx_events_fact_type`); err != nil {
		return fmt.Errorf("drop stale read-model index idx_events_fact_type: %w", err)
	}
	if _, err := s.db.Exec(`ALTER TABLE events RENAME TO life_events`); err != nil {
		return fmt.Errorf("rename the read model's legacy events table to life_events: %w", err)
	}
	return nil
}

// legacyFTS5Objects are the full-text triggers and tables earlier versions
// created when their SQLite driver had FTS5 compiled in. Search no longer reads
// them (ADR-002, #822), but a trigger left in place would keep writing to its
// index on every person save, so they are dropped. Triggers go first: they
// reference the tables.
var legacyFTS5Objects = []string{
	`DROP TRIGGER IF EXISTS persons_fts_insert`,
	`DROP TRIGGER IF EXISTS persons_fts_delete`,
	`DROP TRIGGER IF EXISTS persons_fts_update`,
	`DROP TRIGGER IF EXISTS person_names_fts_insert`,
	`DROP TRIGGER IF EXISTS person_names_fts_delete`,
	`DROP TRIGGER IF EXISTS person_names_fts_update`,
	`DROP TABLE IF EXISTS persons_fts`,
	`DROP TABLE IF EXISTS person_names_fts`,
}

// dropLegacyFTS5 removes the FTS5 search index an earlier version may have left
// in the database. It is a no-op on a database that never had one.
func (s *ReadModelStore) dropLegacyFTS5() error {
	for _, stmt := range legacyFTS5Objects {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("drop legacy full-text index (%s): %w", stmt, err)
		}
	}
	return nil
}

// personFullNameExpr is the generated persons.full_name expression. It matches
// domain.JoinFullName: the given name and surname joined by one space, with no
// stray space when either is empty (#977).
const personFullNameExpr = `(CASE WHEN surname = '' THEN given_name WHEN given_name = '' THEN surname ELSE given_name || ' ' || surname END)`

// migratePersonFullName swaps an older persons.full_name expression (which always
// joined with a space, leaving "Given " for a person with no surname) for
// personFullNameExpr. Every existing row is recomputed, so no replay is needed.
// SQLite cannot ADD a STORED generated column, so an upgraded database gets a
// VIRTUAL one; reads and the index behave the same. It is a no-op on a database
// whose persons table already uses the current expression. Like dropLegacyFTS5,
// it runs in one transaction, so a failure rolls back cleanly and fails the open;
// Postgres' counterpart only warns (see its comment for why).
func (s *ReadModelStore) migratePersonFullName() error {
	var ddl string
	if err := s.db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'persons'`,
	).Scan(&ddl); err != nil {
		return fmt.Errorf("inspect persons schema: %w", err)
	}
	if strings.Contains(ddl, personFullNameExpr) {
		return nil
	}

	tx, err := repository.BeginStoreTx(context.Background(), s.db)
	if err != nil {
		return fmt.Errorf("begin full_name migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_persons_full_name`,
		`ALTER TABLE persons DROP COLUMN full_name`,
		`ALTER TABLE persons ADD COLUMN full_name TEXT GENERATED ALWAYS AS ` + personFullNameExpr + ` VIRTUAL`,
		`CREATE INDEX idx_persons_full_name ON persons(full_name)`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate persons.full_name (%s): %w", stmt, err)
		}
	}
	return tx.Commit()
}

// migratePersonNameFullName turns an older generated person_names.full_name
// (given_name || ' ' || surname, which dropped the prefixes and suffix and left
// a stray space when a part was empty) into the plain column SavePersonName
// writes, and recomputes every existing row by the same rule (#1130, #985), so
// no replay is needed. Rows are addressed by rowid, which every schema revision
// of the table has. Like migratePersonFullName it runs in one transaction and
// fails the open on error; it is a no-op once the column is no longer generated.
func (s *ReadModelStore) migratePersonNameFullName() error {
	var ddl string
	if err := s.db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'person_names'`,
	).Scan(&ddl); err != nil {
		return fmt.Errorf("inspect person_names schema: %w", err)
	}
	if !strings.Contains(ddl, "GENERATED") {
		return nil
	}

	tx, err := repository.BeginStoreTx(context.Background(), s.db)
	if err != nil {
		return fmt.Errorf("begin person_names.full_name migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range []string{
		`ALTER TABLE person_names DROP COLUMN full_name`,
		`ALTER TABLE person_names ADD COLUMN full_name TEXT NOT NULL DEFAULT ''`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate person_names.full_name (%s): %w", stmt, err)
		}
	}

	rows, err := tx.Query(`SELECT rowid, given_name, surname, COALESCE(name_prefix, ''),
		COALESCE(name_suffix, ''), COALESCE(surname_prefix, '') FROM person_names`)
	if err != nil {
		return fmt.Errorf("read person_names for full_name migration: %w", err)
	}
	type fullNameRow struct {
		rowid    int64
		fullName string
	}
	var updates []fullNameRow
	for rows.Next() {
		var (
			rowid int64
			name  repository.PersonNameReadModel
		)
		if err := rows.Scan(&rowid, &name.GivenName, &name.Surname,
			&name.NamePrefix, &name.NameSuffix, &name.SurnamePrefix); err != nil {
			rows.Close()
			return fmt.Errorf("scan person_names for full_name migration: %w", err)
		}
		updates = append(updates, fullNameRow{rowid, name.JoinFullName()})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read person_names for full_name migration: %w", err)
	}

	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE person_names SET full_name = ? WHERE rowid = ?`, u.fullName, u.rowid); err != nil {
			return fmt.Errorf("recompute person_names.full_name: %w", err)
		}
	}
	return tx.Commit()
}

// personOverlaySubquery returns a parenthesized subquery that resolves the
// branch overlay for persons (ADR-005 / #669): every id resolves to the branch's
// own row when it has one, else the mainline row, with deleted=1 tombstones
// removed. For MainBranchID this is exactly the set of mainline rows, reproducing
// pre-branch behavior. The three placeholders bind (branch, branch, main).
func personOverlaySubquery(branchID domain.BranchID, privacy repository.Privacy) (string, []any) {
	visible := privacySQL.Person(privacy)
	if branchID.IsMain() {
		// Main fast path (issue #669): main never shadows itself, so persons holds
		// exactly one row per id. Skip the ROW_NUMBER window (which materializes and
		// sorts the whole table, defeating index-driven pagination) and filter the
		// table directly; the plain subquery flattens into the caller so its ORDER
		// BY/LIMIT can use the sort indexes and short-circuit.
		return `(SELECT * FROM persons WHERE branch_id = ? AND deleted = 0` + visible + `)`, []any{mainBranchID}
	}
	// The privacy conditions test the resolved row, after the branch row has
	// won: filtering before would let a hidden branch row's main row through.
	sub := `(
			SELECT * FROM (
				SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
				FROM persons
				WHERE branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0` + visible + `
		)`
	return sub, []any{branchID.String(), branchID.String(), mainBranchID}
}

// GetPerson retrieves a person by ID within the branch overlay.
func (s *ReadModelStore) GetPerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.PersonReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("persons", personSelectCols), factGetArgs(branchID, id)...)

	return scanPerson(row)
}

// ListPersons returns a paginated list of persons within the branch overlay.
func (s *ReadModelStore) ListPersons(ctx context.Context, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	// Resolve the branch overlay first, then filter/count/sort/paginate over it.
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)

	// Build WHERE clause for research_status filter
	whereClause := ""
	var whereArgs []any
	if opts.ResearchStatus != nil {
		switch *opts.ResearchStatus {
		case "unset":
			whereClause = "WHERE research_status IS NULL OR research_status = ''"
		case "unassessed":
			whereClause = "WHERE research_status IS NULL OR research_status IN ('', 'unknown')"
		default:
			whereClause = "WHERE research_status = ?"
			whereArgs = append(whereArgs, *opts.ResearchStatus)
		}
	}

	// Count total (with filter if present)
	var total int
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query -- overlay is an internal subquery and whereClause a fixed literal; values stay bound
	countQuery := "SELECT COUNT(*) FROM " + overlay + " " + whereClause
	countArgs := append(append([]any{}, overlayArgs...), whereArgs...)
	err := s.db.QueryRowContext(ctx, countQuery, countArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count persons: %w", err)
	}

	// Build order clause
	orderColumn := "surname"
	switch opts.Sort {
	case "given_name":
		orderColumn = "given_name"
	case "birth_date":
		orderColumn = "birth_date_sort"
	case "updated_at":
		orderColumn = "updated_at"
	}
	orderDir := "ASC"
	if opts.Order == "desc" {
		orderDir = "DESC"
	}

	// Build query with filter
	// #nosec G201 -- orderColumn and orderDir are validated via switch/if above, not user input
	query := fmt.Sprintf(`
		SELECT id, given_name, surname, full_name, gender,
			   birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
			   death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
			   notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
			   restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
			   version, updated_at
		FROM %s
		%s
		ORDER BY %s %s NULLS LAST, given_name %s, id %s
		LIMIT ? OFFSET ?
	`, overlay, whereClause, orderColumn, orderDir, orderDir, orderDir)

	// Build args: overlay args + where args + limit + offset
	queryArgs := append(append(append([]any{}, overlayArgs...), whereArgs...), opts.Limit, opts.Offset)
	rows, err := s.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query persons: %w", err)
	}
	defer rows.Close()

	var persons []repository.PersonReadModel
	for rows.Next() {
		p, err := scanPersonRow(rows)
		if err != nil {
			return nil, 0, err
		}
		persons = append(persons, *p)
	}

	return persons, total, rows.Err()
}

// SearchPersons searches for persons by name (substring, fuzzy or Soundex),
// date ranges, and place filters.
//
// Name matching follows the PostgreSQL store so both databases find the same
// people (DB-005, ADR-002): a plain query is a case-insensitive substring match,
// and a fuzzy query is pg_trgm trigram similarity, computed in Go here because
// SQLite has no trigram operator.
func (s *ReadModelStore) SearchPersons(ctx context.Context, opts repository.SearchOptions) ([]repository.PersonReadModel, int, error) {
	// Normalize limit and offset
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	opts.Offset = max(opts.Offset, 0)

	// Trim the query and places as the PostgreSQL store does: a whitespace-only
	// query is "no query" (a filters-only search), a blank place is no filter, and
	// " London" filters on "London".
	opts.Query = strings.TrimSpace(opts.Query)
	opts.BirthPlace = strings.TrimSpace(opts.BirthPlace)
	opts.DeathPlace = strings.TrimSpace(opts.DeathPlace)
	hasQuery := opts.Query != ""
	hasDateFilter := opts.BirthDateFrom != nil || opts.BirthDateTo != nil ||
		opts.DeathDateFrom != nil || opts.DeathDateTo != nil
	hasPlaceFilter := opts.BirthPlace != "" || opts.DeathPlace != ""

	// Trigram similarity, post-filtered in Go, as PostgreSQL's `%` operator.
	// Checked before Soundex: PostgreSQL gives fuzzy precedence when both are set.
	if hasQuery && opts.Fuzzy {
		return s.searchPersonsFuzzy(ctx, opts, limit)
	}

	// Soundex: fetch candidates with SQL filters, then post-filter in Go
	if hasQuery && opts.Soundex {
		return s.searchPersonsSoundex(ctx, opts, limit)
	}

	// Substring name matching combined with date/place SQL filters.
	if hasQuery {
		return s.searchPersonsLike(ctx, opts, limit)
	}

	// No text query — filter only by date/place
	if hasDateFilter || hasPlaceFilter {
		return s.searchPersonsFiltersOnly(ctx, opts, limit)
	}

	// No criteria at all — return empty
	return nil, 0, nil
}

// searchPersonsLike matches the query as a case-insensitive substring of a
// person's full name or of an alternate name's full name or nickname, with
// date/place filters: PostgreSQL's ILIKE arm (full_name ILIKE '%' || q || '%'),
// matched by ilike_contains so case folding and wildcards agree with it. This
// is the SQLite search strategy (ADR-002): a scan rather than an index, which
// keeps it identical to PostgreSQL's substring arm without a second search index
// to maintain. (Given name and surname need no test of their own: full_name is
// given_name || ' ' || surname, so it contains any substring of either.)
//
// Alternate names are matched in an uncorrelated IN subquery, which SQLite runs
// once, rather than joined per person: a LEFT JOIN against the names overlay
// scans every name for every person, which is quadratic in tree size.
func (s *ReadModelStore) searchPersonsLike(ctx context.Context, opts repository.SearchOptions, limit int) ([]repository.PersonReadModel, int, error) {
	query, args := searchPersonsLikeSQL(opts)
	persons, total, err := s.queryPersonPage(ctx, query, args, limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("search persons: %w", err)
	}
	return persons, total, nil
}

// queryPersonPage runs an ordered person query (personCols, no LIMIT) for one
// page, and counts every row it matches for the total.
func (s *ReadModelStore) queryPersonPage(ctx context.Context, query string, args []any, limit, offset int) ([]repository.PersonReadModel, int, error) {
	var total int
	// #nosec G202 -- query is built from internal SQL fragments with ? placeholders
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ("+query+")", args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, query+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	persons, err := scanPersonRows(rows)
	return persons, total, err
}

// searchPersonsLikeSQL builds searchPersonsLike's statement and arguments,
// ordered but without a LIMIT.
func searchPersonsLikeSQL(opts repository.SearchOptions) (string, []any) {
	filterSQL, filterArgs := buildDatePlaceFilters(opts)
	orderClause := searchOrderClause(opts, "p.")
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)
	namesOverlay, namesArgs := personNamesOverlaySubquery(opts.BranchID)

	var sb strings.Builder
	var args []any
	args = append(args, overlayArgs...)

	sb.WriteString(`
		SELECT p.id, p.given_name, p.surname, p.full_name, p.gender,
			   p.birth_date_raw, p.birth_date_sort, p.birth_place, p.birth_place_lat, p.birth_place_long, p.birth_place_origin,
			   p.death_date_raw, p.death_date_sort, p.death_place, p.death_place_lat, p.death_place_long, p.death_place_origin,
			   p.notes, p.birth_notes, p.death_notes, p.birth_type_detail, p.death_type_detail, p.research_status, p.brick_wall_note, p.brick_wall_since, p.brick_wall_resolved_at,
			   p.restriction, p.living_override, p.death_evidence, p.living_ref_date, p.gedcom_xref, p.reference_numbers, p.uids, p.gedcom_extensions,
			   p.version, p.updated_at
		FROM ` + overlay + ` p
		WHERE (` + containsFoldFunc + `(p.full_name, ?)
		   OR p.id IN (SELECT person_id FROM ` + namesOverlay + `
			   WHERE ` + containsFoldFunc + `(search_name, ?) OR ` + containsFoldFunc + `(nickname, ?)))`)
	args = append(args, opts.Query)
	args = append(args, namesArgs...)
	args = append(args, opts.Query, opts.Query)

	if filterSQL != "" {
		sb.WriteString(" AND " + filterSQL)
		args = append(args, filterArgs...)
	}

	sb.WriteString(" ORDER BY " + orderClause)
	return sb.String(), args
}

// personNamesOverlaySubquery resolves person_names for a branch (partition by
// name id, branch row wins, tombstones excluded) so a branch-overridden name
// does not also match its shadowed mainline value. Search matches an alternate
// name's given name and surname joined as persons.full_name is (search_name),
// not its displayed full_name with prefixes and suffix. Off main the three
// placeholders bind (branch, branch, main); on main the one placeholder binds
// main.
func personNamesOverlaySubquery(branchID domain.BranchID) (string, []any) {
	if branchID.IsMain() {
		// Main fast path, as personOverlaySubquery (#669): main never shadows
		// itself, so person_names holds one row per id and the ROW_NUMBER window
		// over the whole table is unnecessary.
		return `(
			SELECT person_id, ` + personFullNameExpr + ` AS search_name, given_name, surname, nickname, is_primary
			FROM person_names WHERE branch_id = ? AND deleted = 0
		)`, []any{mainBranchID}
	}
	return `(
			SELECT person_id, ` + personFullNameExpr + ` AS search_name, given_name, surname, nickname, is_primary FROM (
				SELECT person_id, given_name, surname, nickname, is_primary, deleted,
					   ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rrn
				FROM person_names WHERE branch_id IN (?, ?)
			) WHERE rrn = 1 AND deleted = 0
		)`, []any{branchID.String(), branchID.String(), mainBranchID}
}

// searchPersonsFuzzy matches names by trigram similarity, the semantics of
// PostgreSQL's pg_trgm `%` operator that the PostgreSQL store uses for fuzzy
// search: a person matches when the query is similar enough to their given
// name, surname or full name, or to the given name, surname, full name or
// nickname of one of their alternate names. SQLite has no trigram operator, so
// every person that passes the date/place filters is read and scored in Go;
// as on the Soundex path there is no candidate cap, so a match is never missed
// because it sorted late. The scan reads only the columns that are scored or
// sorted on; the full rows are fetched for the people that make the limit.
//
// Results are ordered by best similarity (highest first, or lowest with
// order=asc), ties broken by surname, given name and id as on PostgreSQL,
// unless a name or date sort is requested.
func (s *ReadModelStore) searchPersonsFuzzy(ctx context.Context, opts repository.SearchOptions, limit int) ([]repository.PersonReadModel, int, error) {
	filterSQL, filterArgs := buildDatePlaceFilters(opts)
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)
	namesOverlay, namesArgs := personNamesOverlaySubquery(opts.BranchID)

	var sb strings.Builder
	args := append(append([]any{}, overlayArgs...), namesArgs...)
	sb.WriteString(`
		SELECT p.id, p.given_name, p.surname, p.full_name, p.birth_date_sort, p.death_date_sort,
			   pn.given_name, pn.surname, pn.search_name, pn.nickname, pn.is_primary
		FROM ` + overlay + ` p
		LEFT JOIN ` + namesOverlay + ` pn ON p.id = pn.person_id`)
	if filterSQL != "" {
		sb.WriteString(" WHERE " + filterSQL)
		args = append(args, filterArgs...)
	}

	rows, err := s.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("search persons fuzzy: %w", err)
	}
	matched, err := scoreFuzzyRows(rows, repository.NewTrigramQuery(opts.Query))
	rows.Close()
	if err != nil {
		return nil, 0, fmt.Errorf("search persons fuzzy: %w", err)
	}
	all := orderFuzzyMatches(matched, opts)
	results, err := s.loadPersonPage(ctx, opts.BranchID, repository.Page(all, opts.Offset, limit))
	if err != nil {
		return nil, 0, fmt.Errorf("search persons fuzzy: %w", err)
	}
	return results, len(all), nil
}

// loadPersonPage fetches the full rows of a page of ranked search results,
// which carry only the columns they were scored and sorted on, keeping their
// order.
func (s *ReadModelStore) loadPersonPage(ctx context.Context, branchID domain.BranchID, ranked []repository.PersonReadModel) ([]repository.PersonReadModel, error) {
	if len(ranked) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(ranked))
	for i, p := range ranked {
		ids[i] = p.ID
	}
	full, err := s.GetPersonsByIDs(ctx, branchID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]repository.PersonReadModel, len(full))
	for _, p := range full {
		byID[p.ID] = p
	}
	results := make([]repository.PersonReadModel, 0, len(ranked))
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			results = append(results, p)
		}
	}
	return results, nil
}

// fuzzyMatch is a person that matched a fuzzy search, with their best score.
// Only the fields searchPersonsFuzzy scores and sorts on are set.
type fuzzyMatch struct {
	person repository.PersonReadModel
	score  float64
}

// scoreFuzzyRows reads searchPersonsFuzzy's rows (id, given name, surname, full
// name, birth and death sort dates, then one alternate name's given name,
// surname, full name, nickname and primary flag, NULL when the person has none)
// and returns the people who match, in first-seen order.
//
// A person with several alternate names spans several rows; they are merged.
// The score follows PostgreSQL's dedup (DISTINCT ON (id) ORDER BY is_primary
// DESC, rank_score DESC), where the direct match on the person's own names
// counts as primary: the best score among the direct match and the primary
// alternate names, and only when none of those match, the best score among the
// non-primary alternate names.
func scoreFuzzyRows(rows *sql.Rows, query repository.TrigramQuery) ([]fuzzyMatch, error) {
	best := func(names ...string) (float64, bool) {
		top, hit := 0.0, false
		for _, n := range names {
			if sim := query.Similarity(n); sim >= repository.TrigramThreshold {
				hit, top = true, max(top, sim)
			}
		}
		return top, hit
	}
	sortDate := func(v sql.NullString) *time.Time {
		if !v.Valid {
			return nil
		}
		t, err := parseSortDate(v.String, sortDateLayout)
		if err != nil {
			return nil
		}
		return &t
	}

	// Each person keeps a score per tier: primary (the direct match and primary
	// alternate names) and other (non-primary alternate names).
	type entry struct {
		fuzzyMatch
		primary, other       float64
		primaryHit, otherHit bool
	}
	byID := make(map[string]*entry)
	var order []*entry
	for rows.Next() {
		var (
			idStr, given, surname, full          string
			birthSort, deathSort                 sql.NullString
			altGiven, altSurname, altFull, altNk sql.NullString
			altPrimary                           sql.NullBool
		)
		if err := rows.Scan(&idStr, &given, &surname, &full, &birthSort, &deathSort,
			&altGiven, &altSurname, &altFull, &altNk, &altPrimary); err != nil {
			return nil, err
		}
		e, seen := byID[idStr]
		if !seen {
			id, err := uuid.Parse(idStr)
			if err != nil {
				return nil, fmt.Errorf("parse person id %q: %w", idStr, err)
			}
			e = &entry{fuzzyMatch: fuzzyMatch{person: repository.PersonReadModel{
				ID: id, GivenName: given, Surname: surname, FullName: full,
				BirthDateSort: sortDate(birthSort), DeathDateSort: sortDate(deathSort),
			}}}
			e.primary, e.primaryHit = best(given, surname, full)
			byID[idStr] = e
			order = append(order, e)
		}
		if !altGiven.Valid {
			continue
		}
		isPrimary := altPrimary.Valid && altPrimary.Bool
		if !isPrimary && e.primaryHit {
			continue // a primary-tier match already decides the score
		}
		sim, hit := best(altGiven.String, altSurname.String, altFull.String, altNk.String)
		switch {
		case !hit:
		case isPrimary:
			e.primaryHit, e.primary = true, max(e.primary, sim)
		default:
			e.otherHit, e.other = true, max(e.other, sim)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var matched []fuzzyMatch
	for _, e := range order {
		switch {
		case e.primaryHit:
			e.score = e.primary
		case e.otherHit:
			e.score = e.other
		default:
			continue
		}
		matched = append(matched, e.fuzzyMatch)
	}
	return matched, nil
}

// orderFuzzyMatches orders fuzzy results: by the requested name or date sort,
// else by score (best first, or worst first with order=asc) with ties broken by
// surname, given name and id (always ascending), the order PostgreSQL gives
// fuzzy results, so both return the same people when more match than the limit.
func orderFuzzyMatches(matched []fuzzyMatch, opts repository.SearchOptions) []repository.PersonReadModel {
	switch opts.Sort {
	case "name", "birth_date", "death_date":
	default:
		asc := strings.EqualFold(opts.Order, "asc")
		sort.SliceStable(matched, func(i, j int) bool {
			a, b := matched[i], matched[j]
			switch {
			case a.score != b.score && asc:
				return a.score < b.score
			case a.score != b.score:
				return a.score > b.score
			case a.person.Surname != b.person.Surname:
				return a.person.Surname < b.person.Surname
			case a.person.GivenName != b.person.GivenName:
				return a.person.GivenName < b.person.GivenName
			default:
				return bytes.Compare(a.person.ID[:], b.person.ID[:]) < 0
			}
		})
	}
	results := make([]repository.PersonReadModel, 0, len(matched))
	for _, m := range matched {
		results = append(results, m.person)
	}
	switch opts.Sort {
	case "name", "birth_date", "death_date":
		sortPersonResults(results, opts)
	}
	return results
}

// searchPersonsSoundex reads the id, name and sort-date columns of every
// person matching the date/place filters, Soundex-filters them in Go on their
// own and alternate names, sorts and pages them, then fetches the full rows of
// the page only (like searchPersonsFuzzy, #954). Candidates are not capped, so
// the total counts every match.
func (s *ReadModelStore) searchPersonsSoundex(ctx context.Context, opts repository.SearchOptions, limit int) ([]repository.PersonReadModel, int, error) {
	filterSQL, filterArgs := buildDatePlaceFilters(opts)
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)

	var sb strings.Builder
	args := append([]any{}, overlayArgs...)
	sb.WriteString(`
		SELECT p.id, p.given_name, p.surname, p.birth_date_sort, p.death_date_sort
		FROM ` + overlay + ` p`)
	if filterSQL != "" {
		sb.WriteString(" WHERE " + filterSQL)
		args = append(args, filterArgs...)
	}

	rows, err := s.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("search persons soundex: %w", err)
	}
	candidates, err := scanSoundexCandidates(rows)
	rows.Close()
	if err != nil {
		return nil, 0, fmt.Errorf("search persons soundex: %w", err)
	}

	namesByPerson, err := s.loadPersonNamesForSoundex(ctx, opts.BranchID, candidates)
	if err != nil {
		return nil, 0, fmt.Errorf("load person names for soundex: %w", err)
	}

	// Keep persons where any query word Soundex-matches one of their names.
	queryWords := strings.Fields(opts.Query)
	var matched []repository.PersonReadModel
	for _, p := range candidates {
		if personMatchesSoundex(p, queryWords, namesByPerson[p.ID.String()]) {
			matched = append(matched, p)
		}
	}

	// Sort before paging; the total counts every match.
	sortPersonResults(matched, opts)
	results, err := s.loadPersonPage(ctx, opts.BranchID, repository.Page(matched, opts.Offset, limit))
	if err != nil {
		return nil, 0, fmt.Errorf("search persons soundex: %w", err)
	}
	return results, len(matched), nil
}

// scanSoundexCandidates reads searchPersonsSoundex's rows (id, given name,
// surname, birth and death sort dates). Only those fields are set.
func scanSoundexCandidates(rows *sql.Rows) ([]repository.PersonReadModel, error) {
	var candidates []repository.PersonReadModel
	for rows.Next() {
		var (
			idStr, given, surname string
			birthSort, deathSort  sql.NullString
		)
		if err := rows.Scan(&idStr, &given, &surname, &birthSort, &deathSort); err != nil {
			return nil, err
		}
		id, err := uuid.Parse(idStr)
		if err != nil {
			return nil, fmt.Errorf("parse person id %q: %w", idStr, err)
		}
		p := repository.PersonReadModel{ID: id, GivenName: given, Surname: surname}
		// An unparseable date column leaves its field unset, as in scanPerson.
		p.BirthDateSort, _ = parseNullableSortDate(birthSort)
		p.DeathDateSort, _ = parseNullableSortDate(deathSort)
		candidates = append(candidates, p)
	}
	return candidates, rows.Err()
}

// nameEntry holds name fields for Soundex comparison.
type nameEntry struct {
	GivenName string
	Surname   string
	Nickname  string
}

// loadPersonNamesForSoundex loads alternate names for a set of persons.
// Batches queries to stay within SQLite's 999 parameter limit.
func (s *ReadModelStore) loadPersonNamesForSoundex(ctx context.Context, branchID domain.BranchID, persons []repository.PersonReadModel) (map[string][]nameEntry, error) {
	if len(persons) == 0 {
		return nil, nil
	}

	const batchSize = 900 // Stay well under SQLite's 999 parameter limit
	result := make(map[string][]nameEntry)

	for start := 0; start < len(persons); start += batchSize {
		end := start + batchSize
		if end > len(persons) {
			end = len(persons)
		}
		batch := persons[start:end]

		// Include both the branch's own and the mainline name rows (deleted=0) as
		// Soundex candidates; the person set itself is already branch-resolved by the
		// caller, so a loose union of alternate names is sufficient for matching.
		var sb strings.Builder
		var args []any
		sb.WriteString("SELECT person_id, given_name, surname, nickname FROM person_names WHERE deleted = 0 AND branch_id IN (?, ?) AND person_id IN (")
		args = append(args, branchID.String(), mainBranchID)
		for i, p := range batch {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString("?")
			args = append(args, p.ID.String())
		}
		sb.WriteString(")")

		rows, err := s.db.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}

		for rows.Next() {
			var personID, givenName, surname string
			var nickname sql.NullString
			if err := rows.Scan(&personID, &givenName, &surname, &nickname); err != nil {
				rows.Close()
				return nil, err
			}
			result[personID] = append(result[personID], nameEntry{
				GivenName: givenName,
				Surname:   surname,
				Nickname:  nickname.String,
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	return result, nil
}

// personMatchesSoundex checks if any query word Soundex-matches a person's names.
func personMatchesSoundex(p repository.PersonReadModel, queryWords []string, altNames []nameEntry) bool {
	for _, word := range queryWords {
		if repository.SoundexMatch(word, p.GivenName) || repository.SoundexMatch(word, p.Surname) {
			return true
		}
		for _, name := range altNames {
			if repository.SoundexMatch(word, name.GivenName) || repository.SoundexMatch(word, name.Surname) || repository.SoundexMatch(word, name.Nickname) {
				return true
			}
		}
	}
	return false
}

// searchPersonsFiltersOnly searches using only date/place filters (no text query).
func (s *ReadModelStore) searchPersonsFiltersOnly(ctx context.Context, opts repository.SearchOptions, limit int) ([]repository.PersonReadModel, int, error) {
	filterSQL, filterArgs := buildDatePlaceFilters(opts)
	orderClause := searchOrderClause(opts, "p.")
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)

	var sb strings.Builder
	var args []any
	args = append(args, overlayArgs...)

	sb.WriteString(`
		SELECT p.id, p.given_name, p.surname, p.full_name, p.gender,
			   p.birth_date_raw, p.birth_date_sort, p.birth_place, p.birth_place_lat, p.birth_place_long, p.birth_place_origin,
			   p.death_date_raw, p.death_date_sort, p.death_place, p.death_place_lat, p.death_place_long, p.death_place_origin,
			   p.notes, p.birth_notes, p.death_notes, p.birth_type_detail, p.death_type_detail, p.research_status, p.brick_wall_note, p.brick_wall_since, p.brick_wall_resolved_at,
			   p.restriction, p.living_override, p.death_evidence, p.living_ref_date, p.gedcom_xref, p.reference_numbers, p.uids, p.gedcom_extensions,
			   p.version, p.updated_at
		FROM ` + overlay + ` p`)

	if filterSQL != "" {
		sb.WriteString(" WHERE " + filterSQL)
		args = append(args, filterArgs...)
	}

	sb.WriteString(" ORDER BY " + orderClause)

	persons, total, err := s.queryPersonPage(ctx, sb.String(), args, limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("search persons filters: %w", err)
	}
	return persons, total, nil
}

// buildDatePlaceFilters builds SQL WHERE conditions for date range and place filters.
// Returns the SQL fragment (without leading WHERE/AND) and args.
func buildDatePlaceFilters(opts repository.SearchOptions) (string, []any) {
	var conditions []string
	var args []any

	if opts.BirthDateFrom != nil {
		conditions = append(conditions, "p.birth_date_sort >= ?")
		args = append(args, formatSortDate(*opts.BirthDateFrom, sortDateLayout))
	}
	if opts.BirthDateTo != nil {
		conditions = append(conditions, "p.birth_date_sort <= ?")
		args = append(args, formatSortDate(*opts.BirthDateTo, sortDateLayout))
	}
	if opts.DeathDateFrom != nil {
		conditions = append(conditions, "p.death_date_sort >= ?")
		args = append(args, formatSortDate(*opts.DeathDateFrom, sortDateLayout))
	}
	if opts.DeathDateTo != nil {
		conditions = append(conditions, "p.death_date_sort <= ?")
		args = append(args, formatSortDate(*opts.DeathDateTo, sortDateLayout))
	}
	// Places match as PostgreSQL's ILIKE '%' || place || '%' (see containsFoldFunc).
	// SearchPersons has already trimmed them.
	if opts.BirthPlace != "" {
		conditions = append(conditions, containsFoldFunc+"(p.birth_place, ?)")
		args = append(args, opts.BirthPlace)
	}
	if opts.DeathPlace != "" {
		conditions = append(conditions, containsFoldFunc+"(p.death_place, ?)")
		args = append(args, opts.DeathPlace)
	}

	if len(conditions) == 0 {
		return "", nil
	}
	return strings.Join(conditions, " AND "), args
}

// searchOrderClause returns the SQL ORDER BY columns for search results.
// prefix is the table alias prefix (e.g., "p." for JOINed queries, "" for CTEs).
// Relevance (and the default) orders by name: a substring match has no score.
func searchOrderClause(opts repository.SearchOptions, prefix string) string {
	dir := "ASC"
	if strings.EqualFold(opts.Order, "desc") {
		dir = "DESC"
	}

	// Ties break on id so pages never overlap or skip a match (#902).
	tiebreak := ", " + prefix + "id " + dir
	switch opts.Sort {
	case "birth_date":
		return prefix + "birth_date_sort " + dir + " NULLS LAST" + tiebreak
	case "death_date":
		return prefix + "death_date_sort " + dir + " NULLS LAST" + tiebreak
	default: // "name", "relevance" or empty
		return prefix + "surname " + dir + ", " + prefix + "given_name " + dir + tiebreak
	}
}

// sortPersonResults sorts person results in-place for Soundex (Go-level sorting).
func sortPersonResults(persons []repository.PersonReadModel, opts repository.SearchOptions) {
	if len(persons) <= 1 {
		return
	}

	desc := strings.EqualFold(opts.Order, "desc")
	sort.Slice(persons, func(i, j int) bool {
		a, b := persons[i], persons[j]
		var cmp int
		switch opts.Sort {
		case "birth_date", "death_date":
			da, db := a.BirthDateSort, b.BirthDateSort
			if opts.Sort == "death_date" {
				da, db = a.DeathDateSort, b.DeathDateSort
			}
			// No date sorts last in both directions, as NULLS LAST does in
			// searchOrderClause (#1078).
			if (da == nil) != (db == nil) {
				return db == nil
			}
			if da != nil {
				cmp = da.Compare(*db)
			}
		default: // "name", "relevance", or empty
			cmp = strings.Compare(a.Surname, b.Surname)
			if cmp == 0 {
				cmp = strings.Compare(a.GivenName, b.GivenName)
			}
		}
		// Ties break on id so pages never overlap or skip a match (#902).
		if cmp == 0 {
			cmp = bytes.Compare(a.ID[:], b.ID[:])
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

// scanPersonRows scans all rows into PersonReadModel slice.
func scanPersonRows(rows *sql.Rows) ([]repository.PersonReadModel, error) {
	var persons []repository.PersonReadModel
	for rows.Next() {
		p, err := scanPersonRow(rows)
		if err != nil {
			return nil, err
		}
		persons = append(persons, *p)
	}
	return persons, rows.Err()
}

// SavePerson saves or updates a person on the given branch. A non-main branch
// stores its own (id, branch_id) shadow row layered over the mainline.
func (s *ReadModelStore) SavePerson(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	var birthDateSort, deathDateSort sql.NullString
	if person.BirthDateSort != nil {
		birthDateSort = sql.NullString{String: formatSortDate(*person.BirthDateSort, sortDateLayout), Valid: true}
	}
	if person.DeathDateSort != nil {
		deathDateSort = sql.NullString{String: formatSortDate(*person.DeathDateSort, sortDateLayout), Valid: true}
	}
	var livingRefDate sql.NullString
	if person.LivingRefDate != nil {
		livingRefDate = sql.NullString{String: formatSortDate(*person.LivingRefDate, sortDateLayout), Valid: true}
	}

	// Convert coordinate pointers to nullable strings
	var birthPlaceLat, birthPlaceLong, deathPlaceLat, deathPlaceLong sql.NullString
	if person.BirthPlaceLat != nil {
		birthPlaceLat = sql.NullString{String: *person.BirthPlaceLat, Valid: true}
	}
	if person.BirthPlaceLong != nil {
		birthPlaceLong = sql.NullString{String: *person.BirthPlaceLong, Valid: true}
	}
	if person.DeathPlaceLat != nil {
		deathPlaceLat = sql.NullString{String: *person.DeathPlaceLat, Valid: true}
	}
	if person.DeathPlaceLong != nil {
		deathPlaceLong = sql.NullString{String: *person.DeathPlaceLong, Valid: true}
	}

	// Convert brick wall timestamps to nullable strings
	var brickWallSince, brickWallResolvedAt sql.NullString
	if person.BrickWallSince != nil {
		brickWallSince = sql.NullString{String: formatTimestamp(*person.BrickWallSince), Valid: true}
	}
	if person.BrickWallResolvedAt != nil {
		brickWallResolvedAt = sql.NullString{String: formatTimestamp(*person.BrickWallResolvedAt), Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO persons (id, given_name, surname, gender, birth_date_raw, birth_date_sort, birth_place,
							 birth_place_lat, birth_place_long, birth_place_origin, death_date_raw, death_date_sort, death_place,
							 death_place_lat, death_place_long, death_place_origin, notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status,
							 brick_wall_note, brick_wall_since, brick_wall_resolved_at,
							 restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
							 birth_place_key, death_place_key,
							 version, updated_at, branch_id, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			given_name = excluded.given_name,
			surname = excluded.surname,
			gender = excluded.gender,
			birth_date_raw = excluded.birth_date_raw,
			birth_date_sort = excluded.birth_date_sort,
			birth_place = excluded.birth_place,
			birth_place_lat = excluded.birth_place_lat,
			birth_place_long = excluded.birth_place_long,
			birth_place_origin = excluded.birth_place_origin,
			death_date_raw = excluded.death_date_raw,
			death_date_sort = excluded.death_date_sort,
			death_place = excluded.death_place,
			death_place_lat = excluded.death_place_lat,
			death_place_long = excluded.death_place_long,
			death_place_origin = excluded.death_place_origin,
			notes = excluded.notes,
			birth_notes = excluded.birth_notes,
			death_notes = excluded.death_notes,
			birth_type_detail = excluded.birth_type_detail,
			death_type_detail = excluded.death_type_detail,
			research_status = excluded.research_status,
			brick_wall_note = excluded.brick_wall_note,
			brick_wall_since = excluded.brick_wall_since,
			brick_wall_resolved_at = excluded.brick_wall_resolved_at,
			restriction = excluded.restriction,
			living_override = excluded.living_override,
			death_evidence = excluded.death_evidence,
			living_ref_date = excluded.living_ref_date,
			gedcom_xref = excluded.gedcom_xref,
			reference_numbers = excluded.reference_numbers,
			uids = excluded.uids,
			gedcom_extensions = excluded.gedcom_extensions,
			birth_place_key = excluded.birth_place_key,
			death_place_key = excluded.death_place_key,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, person.ID.String(), person.GivenName, person.Surname, string(person.Gender),
		person.BirthDateRaw, birthDateSort, person.BirthPlace, birthPlaceLat, birthPlaceLong,
		nullableString(repository.MarshalCoordinateOrigin(person.BirthPlaceOrigin)),
		person.DeathDateRaw, deathDateSort, person.DeathPlace, deathPlaceLat, deathPlaceLong,
		nullableString(repository.MarshalCoordinateOrigin(person.DeathPlaceOrigin)),
		person.Notes, person.BirthNotes, person.DeathNotes, person.BirthTypeDetail, person.DeathTypeDetail,
		string(person.ResearchStatus),
		person.BrickWallNote, brickWallSince, brickWallResolvedAt,
		string(person.Restriction), string(person.LivingOverride), person.DeathEvidence, livingRefDate, nullableString(person.GedcomXref),
		nullableString(repository.MarshalJSONList(person.ReferenceNumbers)), nullableString(repository.MarshalJSONList(person.UIDs)), nullableString(repository.MarshalJSONList(person.GedcomExtensions)),
		placeKey(person.BirthPlace), placeKey(person.DeathPlace),
		person.Version, formatTimestamp(person.UpdatedAt), branchID.String())

	return err
}

// DeletePerson removes a person. On the mainline this is a real DELETE that
// cascades (in code, since the read-model FKs were dropped for branch scoping) to
// the person's names, external IDs, pedigree edge, and associations. On a
// non-main branch it writes a deleted=1 tombstone for the person plus cascade
// tombstones for its names and external IDs, so the mainline fallback cannot
// resurrect them (mirrors the memory backend).
func (s *ReadModelStore) DeletePerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	if branchID.IsMain() {
		return s.deletePersonMain(ctx, id)
	}
	return s.tombstonePersonBranch(ctx, branchID, id)
}

// deletePersonMain removes the mainline person row and its dependents. This
// reproduces the pre-branch DELETE + ON DELETE CASCADE behavior explicitly, now
// that the read-model foreign keys have been dropped to allow branch scoping.
// person_names, person_external_ids, pedigree_edges and associations (both
// person_id and associate_id) were ON DELETE CASCADE pre-#669. attributes
// referenced persons(id) with NO ON DELETE (RESTRICT), which would have blocked
// the delete; blocking is not reproducible against an append-only event log, so
// we cascade-delete orphan attributes too. The person's own life events go with it
// as well (#757), and so does its media (#759), under the blob rule (see
// cascadeMedia), and every GPS artifact about the person (#760).
func (s *ReadModelStore) deletePersonMain(ctx context.Context, id uuid.UUID) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	idStr := id.String()
	stmts := []struct {
		sql  string
		args []any
	}{
		{"DELETE FROM person_names WHERE person_id = ? AND branch_id = ?", []any{idStr, mainBranchID}},
		{"DELETE FROM person_external_ids WHERE person_id = ? AND branch_id = ?", []any{idStr, mainBranchID}},
		{"DELETE FROM pedigree_edges WHERE person_id = ? AND branch_id = ?", []any{idStr, mainBranchID}},
		// family_children referenced persons(id) ON DELETE CASCADE on the child side,
		// so drop the deleted person from every mainline family it was a child of.
		{"DELETE FROM family_children WHERE person_id = ? AND branch_id = ?", []any{idStr, mainBranchID}},
		{"DELETE FROM persons WHERE id = ? AND branch_id = ?", []any{idStr, mainBranchID}},
	}
	for _, st := range stmts {
		if _, err := tx.ExecContext(ctx, st.sql, st.args...); err != nil {
			return fmt.Errorf("delete person (main): %w", err)
		}
	}
	if err := cascadePersonFacts(ctx, tx, domain.MainBranchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, personMediaFilter, domain.MainBranchID, id); err != nil {
		return err
	}
	if err := cascadeGPS(ctx, tx, domain.MainBranchID, id); err != nil {
		return err
	}
	return tx.Commit()
}

// tombstonePersonBranch writes branch tombstones for a person and its branch-scoped
// dependents (names, external IDs, pedigree edge, the life events, attributes
// and associations it owns or appears in, its media and the GPS artifacts about
// it) so the mainline fallback does not resurrect the entity.
func (s *ReadModelStore) tombstonePersonBranch(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO persons (id, given_name, surname, branch_id, deleted)
		VALUES (?, '', '', ?, 1)
		ON CONFLICT(id, branch_id) DO UPDATE SET deleted = 1
	`, id.String(), branchID.String()); err != nil {
		return fmt.Errorf("tombstone person: %w", err)
	}
	if err := tombstoneNamesBranch(ctx, tx, id, branchID); err != nil {
		return err
	}
	if err := tombstoneExternalIDsBranch(ctx, tx, "person_external_ids", "person_id", id, branchID); err != nil {
		return err
	}
	// Cascade tombstone the person's pedigree edge (mirrors DeletePedigreeEdge).
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pedigree_edges (person_id, branch_id, deleted)
		VALUES (?, ?, 1)
		ON CONFLICT(person_id, branch_id) DO UPDATE SET deleted = 1
	`, id.String(), branchID.String()); err != nil {
		return fmt.Errorf("tombstone pedigree edge: %w", err)
	}
	if err := cascadePersonFacts(ctx, tx, branchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, personMediaFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeGPS(ctx, tx, branchID, id); err != nil {
		return err
	}
	return tx.Commit()
}

// tombstoneNamesBranch hides every name of a person on a non-main branch: it
// drops the branch's own shadow names for the person and writes a deleted=1
// tombstone for each mainline name id, so the per-row name overlay resolves the
// person's names as absent on the branch.
func tombstoneNamesBranch(ctx context.Context, tx repository.DBTX, personID uuid.UUID, branchID domain.BranchID) error {
	// The branch's own rows for the person become tombstones in place, which
	// also hides a mainline name the branch had re-owned TO this person.
	if _, err := tx.ExecContext(ctx,
		"UPDATE person_names SET deleted = 1 WHERE person_id = ? AND branch_id = ?",
		personID.String(), branchID.String()); err != nil {
		return fmt.Errorf("tombstone branch names: %w", err)
	}
	// Then the mainline names the branch has not shadowed. A name the branch
	// re-owned AWAY from this person (PersonMerged moves the merged person's
	// names to the survivor, #834) has a branch row under its new owner and
	// must keep it, so it is skipped rather than tombstoned over.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO person_names (id, person_id, given_name, surname, branch_id, deleted)
		SELECT id, person_id, '', '', ?, 1 FROM person_names
		WHERE person_id = ? AND branch_id = ?
		  AND id NOT IN (SELECT id FROM person_names WHERE branch_id = ?)
		ON CONFLICT(id, branch_id) DO UPDATE SET deleted = 1
	`, branchID.String(), personID.String(), mainBranchID, branchID.String()); err != nil {
		return fmt.Errorf("tombstone names: %w", err)
	}
	return nil
}

// tombstoneChildrenBranch hides every child of a family on a non-main branch,
// analogously to tombstoneNamesBranch, keyed by (family_id, person_id).
func tombstoneChildrenBranch(ctx context.Context, tx repository.DBTX, familyID uuid.UUID, branchID domain.BranchID) error {
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM family_children WHERE family_id = ? AND branch_id = ?",
		familyID.String(), branchID.String()); err != nil {
		return fmt.Errorf("clear branch children: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO family_children (family_id, person_id, branch_id, deleted)
		SELECT family_id, person_id, ?, 1 FROM family_children WHERE family_id = ? AND branch_id = ?
		ON CONFLICT(family_id, person_id, branch_id) DO UPDATE SET deleted = 1
	`, branchID.String(), familyID.String(), mainBranchID); err != nil {
		return fmt.Errorf("tombstone children: %w", err)
	}
	return nil
}

// tombstoneExternalIDsBranch writes an empty-bucket tombstone for an external-id
// collection on a non-main branch: it removes the branch's own rows for the
// parent and inserts a single deleted=1 marker row. Bucket presence (the marker)
// makes GetXExternalIDs resolve the branch's empty bucket instead of falling back
// to the mainline identifiers.
func tombstoneExternalIDsBranch(ctx context.Context, tx repository.DBTX, table, parentCol string, parentID uuid.UUID, branchID domain.BranchID) error {
	// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM "+table+" WHERE "+parentCol+" = ? AND branch_id = ?",
		parentID.String(), branchID.String()); err != nil {
		return fmt.Errorf("clear branch external ids: %w", err)
	}
	// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO "+table+" ("+parentCol+", sequence, value, type, branch_id, deleted) VALUES (?, 0, '', '', ?, 1)",
		parentID.String(), branchID.String()); err != nil {
		return fmt.Errorf("tombstone external ids: %w", err)
	}
	return nil
}

// SavePersonName saves or updates a person name variant on the given branch. A
// non-main branch writes its own (id, branch_id) shadow row; the per-name overlay
// layers it over the mainline name of the same id.
func (s *ReadModelStore) SavePersonName(ctx context.Context, branchID domain.BranchID, name *repository.PersonNameReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	isPrimary := 0
	if name.IsPrimary {
		isPrimary = 1
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO person_names (id, person_id, given_name, surname, full_name, name_prefix, name_suffix,
								  surname_prefix, nickname, name_type, name_type_phrase, is_primary, notes, gedcom_value, updated_at, branch_id, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			person_id = excluded.person_id,
			given_name = excluded.given_name,
			surname = excluded.surname,
			full_name = excluded.full_name,
			name_prefix = excluded.name_prefix,
			name_suffix = excluded.name_suffix,
			surname_prefix = excluded.surname_prefix,
			nickname = excluded.nickname,
			name_type = excluded.name_type,
			name_type_phrase = excluded.name_type_phrase,
			is_primary = excluded.is_primary,
			notes = excluded.notes,
			gedcom_value = excluded.gedcom_value,
			updated_at = excluded.updated_at,
			deleted = 0
	`, name.ID.String(), name.PersonID.String(), name.GivenName, name.Surname, name.JoinFullName(),
		nullableString(name.NamePrefix), nullableString(name.NameSuffix),
		nullableString(name.SurnamePrefix), nullableString(name.Nickname),
		string(name.NameType), nullableString(name.NameTypePhrase), isPrimary, nullableString(name.Notes), nullableString(name.GedcomValue),
		formatTimestamp(name.UpdatedAt), branchID.String())

	return err
}

// GetPersonName retrieves a person name by ID within the branch overlay.
func (s *ReadModelStore) GetPersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) (*repository.PersonNameReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, person_id, given_name, surname, full_name, name_prefix, name_suffix,
			   surname_prefix, nickname, name_type, name_type_phrase, is_primary, notes, gedcom_value, updated_at
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
			FROM person_names WHERE id = ? AND branch_id IN (?, ?)
		) WHERE rn = 1 AND deleted = 0
	`, branchID.String(), nameID.String(), branchID.String(), mainBranchID)

	return scanPersonName(row)
}

// GetPersonNames retrieves all name variants for a person within the branch
// overlay (each name id resolves to the branch's row if present, else mainline;
// tombstones are excluded).
func (s *ReadModelStore) GetPersonNames(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.PersonNameReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, person_id, given_name, surname, full_name, name_prefix, name_suffix,
			   surname_prefix, nickname, name_type, name_type_phrase, is_primary, notes, gedcom_value, updated_at
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
			FROM person_names
			WHERE id IN (SELECT id FROM person_names WHERE person_id = ? AND branch_id IN (?, ?))
			  AND branch_id IN (?, ?)
		)
		WHERE rn = 1 AND deleted = 0 AND person_id = ?
		ORDER BY is_primary DESC, name_type
	`, branchID.String(), personID.String(), branchID.String(), mainBranchID,
		branchID.String(), mainBranchID, personID.String())
	if err != nil {
		return nil, fmt.Errorf("query person names: %w", err)
	}
	defer rows.Close()

	var names []repository.PersonNameReadModel
	for rows.Next() {
		n, err := scanPersonNameRow(rows)
		if err != nil {
			return nil, err
		}
		names = append(names, *n)
	}

	return names, rows.Err()
}

// ListPersonNames returns every person's names visible on the branch overlay,
// keyed by person ID, in one query; each person's names are ordered as
// GetPersonNames orders them.
func (s *ReadModelStore) ListPersonNames(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.PersonNameReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, person_id, given_name, surname, full_name, name_prefix, name_suffix,
			   surname_prefix, nickname, name_type, name_type_phrase, is_primary, notes, gedcom_value, updated_at
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
			FROM person_names WHERE branch_id IN (?, ?)
		)
		WHERE rn = 1 AND deleted = 0
		ORDER BY person_id, is_primary DESC, name_type
	`, branchID.String(), branchID.String(), mainBranchID)
	if err != nil {
		return nil, fmt.Errorf("query person names: %w", err)
	}
	defer rows.Close()

	byPerson := make(map[uuid.UUID][]repository.PersonNameReadModel)
	for rows.Next() {
		n, err := scanPersonNameRow(rows)
		if err != nil {
			return nil, err
		}
		byPerson[n.PersonID] = append(byPerson[n.PersonID], *n)
	}
	return byPerson, rows.Err()
}

// DeletePersonName removes a person name. On the mainline this is a real DELETE;
// on a non-main branch it writes a deleted=1 tombstone for the name id (seeded
// from the resolved row so the required person_id is populated) so the overlay
// hides the mainline name.
func (s *ReadModelStore) DeletePersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	if branchID.IsMain() {
		_, err := s.db.ExecContext(ctx,
			"DELETE FROM person_names WHERE id = ? AND branch_id = ?", nameID.String(), mainBranchID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO person_names (id, person_id, given_name, surname, branch_id, deleted)
		SELECT id, person_id, '', '', ?, 1 FROM person_names
		WHERE id = ? AND branch_id IN (?, ?)
		ORDER BY (branch_id = ?) DESC LIMIT 1
		ON CONFLICT(id, branch_id) DO UPDATE SET deleted = 1
	`, branchID.String(), nameID.String(), branchID.String(), mainBranchID, branchID.String())
	return err
}

// extIDValue is the branch-agnostic payload of an external identifier, shared by
// the person and family external-id replace helpers.
type extIDValue struct {
	Value string
	Type  string
}

func externalIDValues(ids []repository.PersonExternalIDReadModel) []extIDValue {
	out := make([]extIDValue, len(ids))
	for i, id := range ids {
		out[i] = extIDValue{Value: id.Value, Type: id.Type}
	}
	return out
}

func familyExternalIDValues(ids []repository.FamilyExternalIDReadModel) []extIDValue {
	out := make([]extIDValue, len(ids))
	for i, id := range ids {
		out[i] = extIDValue{Value: id.Value, Type: id.Type}
	}
	return out
}

// externalIDsOverlayQuery returns the single-statement per-parent bucket overlay
// for an external-id table. It resolves the branch's bucket when the branch has
// any row for the parent (including a deleted=1 empty-bucket marker), else the
// mainline bucket. Bind args: parentID, parentID, branch, branch, main.
func externalIDsOverlayQuery(table, parentCol string) string {
	// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
	return "SELECT " + parentCol + ", sequence, value, type FROM " + table + `
		WHERE ` + parentCol + ` = ? AND deleted = 0
		  AND branch_id = (
			CASE WHEN EXISTS(SELECT 1 FROM ` + table + " WHERE " + parentCol + ` = ? AND branch_id = ?)
				 THEN ? ELSE ? END)
		ORDER BY sequence`
}

// allExternalIDsOverlayQuery is externalIDsOverlayQuery for every parent at
// once (#617): each parent's branch bucket when the branch has one, else its
// mainline bucket. Bind args: branch, main, branch.
func allExternalIDsOverlayQuery(table, parentCol string) string {
	// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
	return "SELECT " + parentCol + ", sequence, value, type FROM " + table + ` t
		WHERE deleted = 0
		  AND (branch_id = ? OR (branch_id = ? AND NOT EXISTS(
			SELECT 1 FROM ` + table + " b WHERE b." + parentCol + " = t." + parentCol + ` AND b.branch_id = ?)))
		ORDER BY ` + parentCol + ", sequence"
}

// queryExternalIDs runs an external-id query selecting (parent, sequence,
// value, type) and groups the rows by parent, keeping their order. build turns
// a row into the caller's typed read model; label names the table in errors.
func queryExternalIDs[T any](ctx context.Context, db repository.DBTX, label, query string, args []any, build func(parentID uuid.UUID, seq int, value, typ string) T) (map[uuid.UUID][]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", label, err)
	}
	defer func() { _ = rows.Close() }()

	result := make(map[uuid.UUID][]T)
	for rows.Next() {
		var (
			parent     string
			seq        int
			value, typ string
		)
		if err := rows.Scan(&parent, &seq, &value, &typ); err != nil {
			return nil, fmt.Errorf("scan %s: %w", label, err)
		}
		parentID, err := uuid.Parse(parent)
		if err != nil {
			return nil, fmt.Errorf("parse %s parent id: %w", label, err)
		}
		result[parentID] = append(result[parentID], build(parentID, seq, value, typ))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s: %w", label, err)
	}
	return result, nil
}

// getExternalIDs reads one parent's external-id bucket within the branch overlay.
func getExternalIDs[T any](ctx context.Context, db repository.DBTX, table, parentCol string, branchID domain.BranchID, parentID uuid.UUID, build func(uuid.UUID, int, string, string) T) ([]T, error) {
	byParent, err := queryExternalIDs(ctx, db, table, externalIDsOverlayQuery(table, parentCol),
		[]any{parentID.String(), parentID.String(), branchID.String(), branchID.String(), mainBranchID}, build)
	if err != nil {
		return nil, err
	}
	return byParent[parentID], nil
}

// listExternalIDs reads every parent's external-id bucket within the branch overlay.
func listExternalIDs[T any](ctx context.Context, db repository.DBTX, table, parentCol string, branchID domain.BranchID, build func(uuid.UUID, int, string, string) T) (map[uuid.UUID][]T, error) {
	return queryExternalIDs(ctx, db, table, allExternalIDsOverlayQuery(table, parentCol),
		[]any{branchID.String(), mainBranchID, branchID.String()}, build)
}

// replaceExternalIDs replaces a parent's external-id bucket on the given branch
// within one transaction. On the mainline an empty set removes the bucket (real
// delete). On a non-main branch an empty set writes a single deleted=1 marker row
// (a present-but-empty tombstone that hides the mainline identifiers).
func replaceExternalIDs(ctx context.Context, db repository.DBTX, table, parentCol string, branchID domain.BranchID, parentID uuid.UUID, ids []extIDValue) error {
	tx, err := repository.BeginStoreTx(ctx, db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM "+table+" WHERE "+parentCol+" = ? AND branch_id = ?",
		parentID.String(), branchID.String()); err != nil {
		return fmt.Errorf("delete external ids: %w", err)
	}

	if len(ids) == 0 {
		if !branchID.IsMain() {
			// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO "+table+" ("+parentCol+", sequence, value, type, branch_id, deleted) VALUES (?, 0, '', '', ?, 1)",
				parentID.String(), branchID.String()); err != nil {
				return fmt.Errorf("tombstone external ids: %w", err)
			}
		}
		return tx.Commit()
	}

	for i, id := range ids {
		// #nosec G201 G202 -- table and parentCol are internal constants, never user input.
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO "+table+" ("+parentCol+", sequence, value, type, branch_id, deleted) VALUES (?, ?, ?, ?, ?, 0)",
			parentID.String(), i, id.Value, id.Type, branchID.String()); err != nil {
			return fmt.Errorf("insert external id: %w", err)
		}
	}
	return tx.Commit()
}

func personExternalID(parentID uuid.UUID, seq int, value, typ string) repository.PersonExternalIDReadModel {
	return repository.PersonExternalIDReadModel{PersonID: parentID, Sequence: seq, Value: value, Type: typ}
}

func familyExternalID(parentID uuid.UUID, seq int, value, typ string) repository.FamilyExternalIDReadModel {
	return repository.FamilyExternalIDReadModel{FamilyID: parentID, Sequence: seq, Value: value, Type: typ}
}

func sourceExternalID(parentID uuid.UUID, seq int, value, typ string) repository.SourceExternalIDReadModel {
	return repository.SourceExternalIDReadModel{SourceID: parentID, Sequence: seq, Value: value, Type: typ}
}

func citationExternalID(parentID uuid.UUID, seq int, value, typ string) repository.CitationExternalIDReadModel {
	return repository.CitationExternalIDReadModel{CitationID: parentID, Sequence: seq, Value: value, Type: typ}
}

func repositoryExternalID(parentID uuid.UUID, seq int, value, typ string) repository.RepositoryExternalIDReadModel {
	return repository.RepositoryExternalIDReadModel{RepositoryID: parentID, Sequence: seq, Value: value, Type: typ}
}

// ReplacePersonExternalIDs replaces all external identifiers (GEDCOM 7.0 EXID)
// for a person within a single transaction, scoped to the branch.
func (s *ReadModelStore) ReplacePersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, ids []repository.PersonExternalIDReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	return replaceExternalIDs(ctx, s.db, "person_external_ids", "person_id", branchID, personID, externalIDValues(ids))
}

// GetPersonExternalIDs retrieves all external identifiers for a person within the
// branch overlay, ordered by their original sequence. External IDs resolve as a
// per-parent bucket (a present branch bucket wins wholesale over the mainline; an
// empty branch bucket — a single deleted=1 marker row — is a tombstone).
func (s *ReadModelStore) GetPersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.PersonExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "person_external_ids", "person_id", branchID, personID, personExternalID)
}

// ListPersonExternalIDs returns every person's external identifiers visible on
// the branch, keyed by person ID, in one query.
func (s *ReadModelStore) ListPersonExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.PersonExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "person_external_ids", "person_id", branchID, personExternalID)
}

// ReplaceFamilyExternalIDs replaces all external identifiers (GEDCOM 7.0 EXID)
// for a family within a single transaction.
func (s *ReadModelStore) ReplaceFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID, ids []repository.FamilyExternalIDReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	return replaceExternalIDs(ctx, s.db, "family_external_ids", "family_id", branchID, familyID, familyExternalIDValues(ids))
}

// GetFamilyExternalIDs retrieves all external identifiers for a family within the
// branch overlay, ordered by their original sequence (per-parent bucket overlay,
// same model as GetPersonExternalIDs).
func (s *ReadModelStore) GetFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.FamilyExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "family_external_ids", "family_id", branchID, familyID, familyExternalID)
}

// ListFamilyExternalIDs returns every family's external identifiers visible on
// the branch, keyed by family ID, in one query.
func (s *ReadModelStore) ListFamilyExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.FamilyExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "family_external_ids", "family_id", branchID, familyExternalID)
}

// ReplaceSourceExternalIDs replaces all external identifiers (GEDCOM 7.0 EXID)
// for a source within a single transaction, scoped to the branch (#758): the
// same per-parent bucket model as ReplacePersonExternalIDs.
func (s *ReadModelStore) ReplaceSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID, ids []repository.SourceExternalIDReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	values := make([]extIDValue, len(ids))
	for i, id := range ids {
		values[i] = extIDValue{Value: id.Value, Type: id.Type}
	}
	return replaceExternalIDs(ctx, s.db, "source_external_ids", "source_id", branchID, sourceID, values)
}

// GetSourceExternalIDs retrieves all external identifiers for a source within the
// branch overlay, ordered by their original sequence (per-parent bucket overlay,
// same model as GetPersonExternalIDs).
func (s *ReadModelStore) GetSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.SourceExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "source_external_ids", "source_id", branchID, sourceID, sourceExternalID)
}

// ListSourceExternalIDs returns every source's external identifiers visible on
// the branch, keyed by source ID, in one query.
func (s *ReadModelStore) ListSourceExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.SourceExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "source_external_ids", "source_id", branchID, sourceExternalID)
}

// ReplaceCitationExternalIDs replaces all external identifiers for a citation
// within a single transaction, scoped to the branch (#1175): the same
// per-parent bucket model as ReplaceSourceExternalIDs.
func (s *ReadModelStore) ReplaceCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID, ids []repository.CitationExternalIDReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	values := make([]extIDValue, len(ids))
	for i, id := range ids {
		values[i] = extIDValue{Value: id.Value, Type: id.Type}
	}
	return replaceExternalIDs(ctx, s.db, "citation_external_ids", "citation_id", branchID, citationID, values)
}

// GetCitationExternalIDs retrieves all external identifiers for a citation
// within the branch overlay, ordered by their original sequence (per-parent
// bucket overlay, same model as GetSourceExternalIDs).
func (s *ReadModelStore) GetCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID) ([]repository.CitationExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "citation_external_ids", "citation_id", branchID, citationID, citationExternalID)
}

// ListCitationExternalIDs returns every citation's external identifiers
// visible on the branch, keyed by citation ID, in one query.
func (s *ReadModelStore) ListCitationExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.CitationExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "citation_external_ids", "citation_id", branchID, citationExternalID)
}

// ReplaceRepositoryExternalIDs replaces all external identifiers (GEDCOM 7.0
// EXID) for a repository within a single transaction.
func (s *ReadModelStore) ReplaceRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID, ids []repository.RepositoryExternalIDReadModel) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, "DELETE FROM repository_external_ids WHERE repository_id = ?", repositoryID.String()); err != nil {
		return fmt.Errorf("delete repository external ids: %w", err)
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO repository_external_ids (repository_id, sequence, value, type)
			VALUES (?, ?, ?, ?)
		`, repositoryID.String(), i, id.Value, id.Type); err != nil {
			return fmt.Errorf("insert repository external id: %w", err)
		}
	}
	return tx.Commit()
}

// GetRepositoryExternalIDs retrieves all external identifiers for a repository,
// ordered by their original sequence.
func (s *ReadModelStore) GetRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID) ([]repository.RepositoryExternalIDReadModel, error) {
	byParent, err := queryExternalIDs(ctx, s.db, "repository_external_ids", `
		SELECT repository_id, sequence, value, type FROM repository_external_ids
		WHERE repository_id = ? ORDER BY sequence
	`, []any{repositoryID.String()}, repositoryExternalID)
	if err != nil {
		return nil, err
	}
	return byParent[repositoryID], nil
}

// ListRepositoryExternalIDs returns every repository's external identifiers,
// keyed by repository ID, in one query.
func (s *ReadModelStore) ListRepositoryExternalIDs(ctx context.Context) (map[uuid.UUID][]repository.RepositoryExternalIDReadModel, error) {
	return queryExternalIDs(ctx, s.db, "repository_external_ids", `
		SELECT repository_id, sequence, value, type FROM repository_external_ids
		ORDER BY repository_id, sequence
	`, nil, repositoryExternalID)
}

// scanPersonName scans a single person name row.
func scanPersonName(row rowScanner) (*repository.PersonNameReadModel, error) {
	var (
		idStr, personIDStr, givenName, surname, fullName string
		namePrefix, nameSuffix, surnamePrefix, nickname  sql.NullString
		nameType, nameTypePhrase, notes, gedcomValue     sql.NullString
		isPrimary                                        int
		updatedAt                                        string
	)

	err := row.Scan(&idStr, &personIDStr, &givenName, &surname, &fullName,
		&namePrefix, &nameSuffix, &surnamePrefix, &nickname,
		&nameType, &nameTypePhrase, &isPrimary, &notes, &gedcomValue, &updatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan person name: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	personID, _ := uuid.Parse(personIDStr)

	n := &repository.PersonNameReadModel{
		ID:             id,
		PersonID:       personID,
		GivenName:      givenName,
		Surname:        surname,
		FullName:       fullName,
		NamePrefix:     namePrefix.String,
		NameSuffix:     nameSuffix.String,
		SurnamePrefix:  surnamePrefix.String,
		Nickname:       nickname.String,
		NameType:       domain.NameType(nameType.String),
		NameTypePhrase: nameTypePhrase.String,
		IsPrimary:      isPrimary == 1,
		Notes:          notes.String,
		GedcomValue:    gedcomValue.String,
	}

	if t, err := parseTimestamp(updatedAt); err == nil {
		n.UpdatedAt = t
	}

	return n, nil
}

// scanPersonNameRow scans a person name from rows.
func scanPersonNameRow(rows *sql.Rows) (*repository.PersonNameReadModel, error) {
	return scanPersonName(rows)
}

// familyOverlaySubquery returns a parenthesized subquery that resolves the branch
// overlay for families, mirroring personOverlaySubquery. Bind order: (branch,
// branch, main).
func familyOverlaySubquery(branchID domain.BranchID) (string, []any) {
	if branchID.IsMain() {
		// Main fast path (issue #669): see personOverlaySubquery. Skip the window and
		// filter families directly so the caller's ORDER BY/LIMIT stays index-driven.
		return `(SELECT * FROM families WHERE branch_id = ? AND deleted = 0)`, []any{mainBranchID}
	}
	sub := `(
			SELECT * FROM (
				SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
				FROM families
				WHERE branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		)`
	return sub, []any{branchID.String(), branchID.String(), mainBranchID}
}

// GetFamily retrieves a family by ID within the branch overlay.
func (s *ReadModelStore) GetFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.FamilyReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("families", familySelectCols), factGetArgs(branchID, id)...)

	return s.familyWithNames(ctx, branchID, row)
}

// ListFamilies returns a paginated list of families within the branch overlay.
func (s *ReadModelStore) ListFamilies(ctx context.Context, opts repository.ListOptions) ([]repository.FamilyReadModel, int, error) {
	overlay, overlayArgs := familyOverlaySubquery(opts.BranchID)
	// Private families are excluded in the query, so the total counts only
	// the families listed (ADR-008 §5).
	where := "WHERE 1 = 1" + privacySQL.Record(opts.Privacy)

	var total int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+overlay+" "+where, overlayArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count families: %w", err)
	}

	queryArgs := append(append([]any{}, overlayArgs...), opts.Limit, opts.Offset)
	// #nosec G202 -- overlay is a hardcoded SQL fragment from familyOverlaySubquery; branch/entity values are bound parameters, not user input
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+familySelectCols+`
		FROM `+overlay+`
		`+where+`
		ORDER BY updated_at DESC, id DESC
		LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query families: %w", err)
	}
	defer rows.Close()

	var families []repository.FamilyReadModel
	for rows.Next() {
		f, err := scanFamilyRow(rows)
		if err != nil {
			return nil, 0, err
		}
		families = append(families, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	families, err = s.withFamilyNames(ctx, opts.BranchID, families)
	return families, total, err
}

// GetFamiliesForPerson returns all families where the person is a partner, within
// the branch overlay.
func (s *ReadModelStore) GetFamiliesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	overlay, overlayArgs := familyOverlaySubquery(branchID)
	args := append(append([]any{}, overlayArgs...), personID.String(), personID.String())
	// #nosec G202 -- overlay is a hardcoded SQL fragment from familyOverlaySubquery; branch/entity values are bound parameters, not user input
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+familySelectCols+`
		FROM `+overlay+`
		WHERE partner1_id = ? OR partner2_id = ?
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query families for person: %w", err)
	}
	defer rows.Close()

	var families []repository.FamilyReadModel
	for rows.Next() {
		f, err := scanFamilyRow(rows)
		if err != nil {
			return nil, err
		}
		families = append(families, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withFamilyNames(ctx, branchID, families)
}

// SaveFamily saves or updates a family on the given branch.
func (s *ReadModelStore) SaveFamily(ctx context.Context, branchID domain.BranchID, family *repository.FamilyReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	var partner1ID, partner2ID sql.NullString
	if family.Partner1ID != nil {
		partner1ID = sql.NullString{String: family.Partner1ID.String(), Valid: true}
	}
	if family.Partner2ID != nil {
		partner2ID = sql.NullString{String: family.Partner2ID.String(), Valid: true}
	}

	var marriageDateSort sql.NullString
	if family.MarriageDateSort != nil {
		marriageDateSort = sql.NullString{String: formatSortDate(*family.MarriageDateSort, sortDateLayout), Valid: true}
	}

	// Convert coordinate pointers to nullable strings
	var marriagePlaceLat, marriagePlaceLong sql.NullString
	if family.MarriagePlaceLat != nil {
		marriagePlaceLat = sql.NullString{String: *family.MarriagePlaceLat, Valid: true}
	}
	if family.MarriagePlaceLong != nil {
		marriagePlaceLong = sql.NullString{String: *family.MarriagePlaceLong, Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO families (id, partner1_id, partner2_id,
							  relationship_type, marriage_date_raw, marriage_date_sort, marriage_place,
							  marriage_place_lat, marriage_place_long, marriage_place_origin, marriage_notes, marriage_type_detail, notes, restriction, gedcom_xref, reference_numbers, uids, gedcom_extensions,
							  marriage_place_key, child_count, version, updated_at, branch_id, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			partner1_id = excluded.partner1_id,
			partner2_id = excluded.partner2_id,
			relationship_type = excluded.relationship_type,
			marriage_date_raw = excluded.marriage_date_raw,
			marriage_date_sort = excluded.marriage_date_sort,
			marriage_place = excluded.marriage_place,
			marriage_place_lat = excluded.marriage_place_lat,
			marriage_place_long = excluded.marriage_place_long,
			marriage_place_origin = excluded.marriage_place_origin,
			marriage_notes = excluded.marriage_notes,
			marriage_type_detail = excluded.marriage_type_detail,
			notes = excluded.notes,
			restriction = excluded.restriction,
			gedcom_xref = excluded.gedcom_xref,
			reference_numbers = excluded.reference_numbers,
			uids = excluded.uids,
			gedcom_extensions = excluded.gedcom_extensions,
			marriage_place_key = excluded.marriage_place_key,
			child_count = excluded.child_count,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, family.ID.String(),
		partner1ID, partner2ID,
		string(family.RelationshipType), family.MarriageDateRaw, marriageDateSort, family.MarriagePlace,
		marriagePlaceLat, marriagePlaceLong, nullableString(repository.MarshalCoordinateOrigin(family.MarriagePlaceOrigin)), family.MarriageNotes, family.MarriageTypeDetail, family.Notes, string(family.Restriction), nullableString(family.GedcomXref),
		nullableString(repository.MarshalJSONList(family.ReferenceNumbers)), nullableString(repository.MarshalJSONList(family.UIDs)), nullableString(repository.MarshalJSONList(family.GedcomExtensions)),
		placeKey(family.MarriagePlace), family.ChildCount, family.Version, formatTimestamp(family.UpdatedAt), branchID.String())

	return err
}

// DeleteFamily removes a family. On the mainline this is a real DELETE that
// cascades (in code) to the family's children, external IDs, life events and
// media. On a non-main
// branch it writes a deleted=1 tombstone for the family plus cascade tombstones
// for its children and external IDs (mirrors the memory backend).
func (s *ReadModelStore) DeleteFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The family's own life events cascade with it on either scope (#757), and
	// so do its associations (#1981), its media (#759) and the GPS artifacts
	// about it (#760).
	if err := cascadeFactRows(ctx, tx, "life_events", eventSelectCols, familyEventsFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeFactRows(ctx, tx, "associations", associationSelectCols, familyAssociationFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, familyMediaFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeGPS(ctx, tx, branchID, id); err != nil {
		return err
	}

	if branchID.IsMain() {
		stmts := []struct {
			sql  string
			args []any
		}{
			{"DELETE FROM family_children WHERE family_id = ? AND branch_id = ?", []any{id.String(), mainBranchID}},
			{"DELETE FROM family_external_ids WHERE family_id = ? AND branch_id = ?", []any{id.String(), mainBranchID}},
			{"DELETE FROM families WHERE id = ? AND branch_id = ?", []any{id.String(), mainBranchID}},
		}
		for _, st := range stmts {
			if _, err := tx.ExecContext(ctx, st.sql, st.args...); err != nil {
				return fmt.Errorf("delete family (main): %w", err)
			}
		}
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO families (id, branch_id, deleted)
		VALUES (?, ?, 1)
		ON CONFLICT(id, branch_id) DO UPDATE SET deleted = 1
	`, id.String(), branchID.String()); err != nil {
		return fmt.Errorf("tombstone family: %w", err)
	}
	if err := tombstoneChildrenBranch(ctx, tx, id, branchID); err != nil {
		return err
	}
	if err := tombstoneExternalIDsBranch(ctx, tx, "family_external_ids", "family_id", id, branchID); err != nil {
		return err
	}
	return tx.Commit()
}

// GetFamilyChildren returns all children for a family within the branch overlay
// (ADR-005). It is GetFamilyChildrenByFamilyIDs for one family, so the family
// group sheet and the descendancy walk always list siblings in the same order
// (sequence with unsequenced children last, then bytewise surname, given name
// and person id) on every backend.
func (s *ReadModelStore) GetFamilyChildren(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	return s.GetFamilyChildrenByFamilyIDs(ctx, branchID, []uuid.UUID{familyID})
}

// ListAllFamilyChildren returns every child link branchID sees, in one query:
// the same per-(family, person) overlay as GetFamilyChildren, over every family.
func (s *ReadModelStore) ListAllFamilyChildren(ctx context.Context, branchID domain.BranchID) ([]repository.FamilyChildReadModel, error) {
	// #nosec G202 -- familyChildSelectCols is a package constant; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+familyChildSelectCols+`
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY family_id, person_id ORDER BY (branch_id = ?) DESC) AS rn
			FROM family_children WHERE branch_id IN (?, ?)
		)
		WHERE rn = 1 AND deleted = 0
		ORDER BY family_id, person_id
	`, branchID.String(), branchID.String(), mainBranchID)
	if err != nil {
		return nil, fmt.Errorf("query all family children: %w", err)
	}
	defer rows.Close()
	children, err := scanFamilyChildRows(rows)
	if err != nil {
		return nil, err
	}
	return s.withFamilyChildNames(ctx, branchID, children)
}

// familyChildSelectCols is scanFamilyChildRows' column order (unaliased). The
// person name columns are legacy and no longer read or written (#1207).
const familyChildSelectCols = `family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, gedcom_extensions`

// scanFamilyChildRows scans familyChildSelectCols rows.
func scanFamilyChildRows(rows *sql.Rows) ([]repository.FamilyChildReadModel, error) {
	var children []repository.FamilyChildReadModel
	for rows.Next() {
		var (
			familyIDStr, personIDStr, relType string
			sequence                          sql.NullInt64
			phrase, notes                     sql.NullString
			gedcomExtensions                  []byte
		)
		err := rows.Scan(&familyIDStr, &personIDStr, &relType, &sequence, &phrase, &notes, &gedcomExtensions)
		if err != nil {
			return nil, fmt.Errorf("scan family child: %w", err)
		}

		fID, _ := uuid.Parse(familyIDStr)
		pID, _ := uuid.Parse(personIDStr)

		child := repository.FamilyChildReadModel{
			FamilyID:         fID,
			PersonID:         pID,
			RelationshipType: domain.ChildRelationType(relType),
			PedigreePhrase:   phrase.String,
			Notes:            notes.String,
			GedcomExtensions: repository.UnmarshalGedcomExtensions(gedcomExtensions, "family_children", fID),
		}
		if sequence.Valid {
			seq := int(sequence.Int64)
			child.Sequence = &seq
		}
		children = append(children, child)
	}

	return children, rows.Err()
}

// GetChildrenOfFamily returns person read models for all children in a family,
// resolving both the children set and each person through the branch overlay.
func (s *ReadModelStore) GetChildrenOfFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.PersonReadModel, error) {
	personOverlay, personArgs := personOverlaySubquery(branchID, repository.Privacy{})
	// #nosec G201 G202 -- personOverlay is a fixed internal subquery, not user input.
	query := `
		SELECT p.id, p.given_name, p.surname, p.full_name, p.gender,
			   p.birth_date_raw, p.birth_date_sort, p.birth_place, p.birth_place_lat, p.birth_place_long, p.birth_place_origin,
			   p.death_date_raw, p.death_date_sort, p.death_place, p.death_place_lat, p.death_place_long, p.death_place_origin,
			   p.notes, p.birth_notes, p.death_notes, p.birth_type_detail, p.death_type_detail, p.research_status, p.brick_wall_note, p.brick_wall_since, p.brick_wall_resolved_at,
			   p.restriction, p.living_override, p.death_evidence, p.living_ref_date, p.gedcom_xref, p.reference_numbers, p.uids, p.gedcom_extensions,
			   p.version, p.updated_at
		FROM ` + personOverlay + ` p
		JOIN (
			SELECT person_id, sequence FROM (
				SELECT person_id, sequence, deleted,
					   ROW_NUMBER() OVER (PARTITION BY family_id, person_id ORDER BY (branch_id = ?) DESC) AS rn
				FROM family_children WHERE family_id = ? AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		) fc ON p.id = fc.person_id
		ORDER BY fc.sequence, p.given_name`
	args := append(append([]any{}, personArgs...), branchID.String(), familyID.String(), branchID.String(), mainBranchID)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query children of family: %w", err)
	}
	defer rows.Close()

	var persons []repository.PersonReadModel
	for rows.Next() {
		p, err := scanPersonRow(rows)
		if err != nil {
			return nil, err
		}
		persons = append(persons, *p)
	}

	return persons, rows.Err()
}

// GetChildFamilies returns every family the person is a child of, ordered by
// family id, resolving both the child link and the family through the branch
// overlay.
func (s *ReadModelStore) GetChildFamilies(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	familyOverlay, familyArgs := familyOverlaySubquery(branchID)
	// #nosec G201 G202 -- familyOverlay is a fixed internal subquery, not user input.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := `
		SELECT f.id, f.partner1_id, f.partner2_id,
			   f.relationship_type, f.marriage_date_raw, f.marriage_date_sort, f.marriage_place,
			   f.marriage_place_lat, f.marriage_place_long, f.marriage_place_origin, f.marriage_notes, f.marriage_type_detail, f.notes, f.restriction, f.gedcom_xref, f.reference_numbers, f.uids, f.gedcom_extensions,
			   f.child_count, f.version, f.updated_at
		FROM ` + familyOverlay + ` f
		JOIN (
			SELECT family_id, relationship_type FROM (
				SELECT family_id, relationship_type, deleted,
					   ROW_NUMBER() OVER (PARTITION BY family_id, person_id ORDER BY (branch_id = ?) DESC) AS rn
				FROM family_children WHERE person_id = ? AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		) fc ON f.id = fc.family_id
		ORDER BY f.id`
	args := append(append([]any{}, familyArgs...), branchID.String(), personID.String(), branchID.String(), mainBranchID)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query child families: %w", err)
	}
	defer rows.Close()

	var families []repository.FamilyReadModel
	for rows.Next() {
		f, err := scanFamilyRow(rows)
		if err != nil {
			return nil, err
		}
		families = append(families, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withFamilyNames(ctx, branchID, families)
}

// GetChildFamily returns the primary family where the person is a child,
// resolving the child link, family, and pedigree edge through the branch
// overlay (CompareChildFamilies).
func (s *ReadModelStore) GetChildFamily(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*repository.FamilyReadModel, error) {
	familyOverlay, familyArgs := familyOverlaySubquery(branchID)
	// #nosec G201 G202 -- familyOverlay is a fixed internal subquery, not user input.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := `
		SELECT f.id, f.partner1_id, f.partner2_id,
			   f.relationship_type, f.marriage_date_raw, f.marriage_date_sort, f.marriage_place,
			   f.marriage_place_lat, f.marriage_place_long, f.marriage_place_origin, f.marriage_notes, f.marriage_type_detail, f.notes, f.restriction, f.gedcom_xref, f.reference_numbers, f.uids, f.gedcom_extensions,
			   f.child_count, f.version, f.updated_at
		FROM ` + familyOverlay + ` f
		JOIN (
			SELECT family_id, relationship_type FROM (
				SELECT family_id, relationship_type, deleted,
					   ROW_NUMBER() OVER (PARTITION BY family_id, person_id ORDER BY (branch_id = ?) DESC) AS rn
				FROM family_children WHERE person_id = ? AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		) fc ON f.id = fc.family_id
		LEFT JOIN (
			SELECT person_id, father_id, mother_id FROM (
				SELECT person_id, father_id, mother_id, deleted,
					   ROW_NUMBER() OVER (PARTITION BY person_id ORDER BY (branch_id = ?) DESC) AS rn
				FROM pedigree_edges WHERE person_id = ? AND branch_id IN (?, ?)
			) WHERE rn = 1 AND deleted = 0
		) pe ON 1 = 1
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
		LIMIT 1`
	args := append(
		append([]any{}, familyArgs...),
		branchID.String(), personID.String(), branchID.String(), mainBranchID,
		branchID.String(), personID.String(), branchID.String(), mainBranchID,
	)
	row := s.db.QueryRowContext(ctx, query, args...)

	return s.familyWithNames(ctx, branchID, row)
}

// SaveFamilyChild saves a family child relationship on the given branch.
func (s *ReadModelStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, child *repository.FamilyChildReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	var sequence sql.NullInt64
	if child.Sequence != nil {
		sequence = sql.NullInt64{Int64: int64(*child.Sequence), Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO family_children (family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, gedcom_extensions, branch_id, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(family_id, person_id, branch_id) DO UPDATE SET
			relationship_type = excluded.relationship_type,
			sequence = excluded.sequence,
			pedigree_phrase = excluded.pedigree_phrase,
			notes = excluded.notes,
			gedcom_extensions = excluded.gedcom_extensions,
			deleted = 0
	`, child.FamilyID.String(), child.PersonID.String(),
		string(child.RelationshipType), sequence, nullableString(child.PedigreePhrase), nullableString(child.Notes),
		nullableString(repository.MarshalJSONList(child.GedcomExtensions)), branchID.String())

	return err
}

// DeleteFamilyChild removes a family child relationship. On the mainline this is a
// real DELETE; on a non-main branch it writes a deleted=1 tombstone for the
// (family_id, person_id) so the overlay hides the mainline child.
func (s *ReadModelStore) DeleteFamilyChild(ctx context.Context, branchID domain.BranchID, familyID, personID uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	if branchID.IsMain() {
		_, err := s.db.ExecContext(ctx,
			"DELETE FROM family_children WHERE family_id = ? AND person_id = ? AND branch_id = ?",
			familyID.String(), personID.String(), mainBranchID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO family_children (family_id, person_id, branch_id, deleted)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(family_id, person_id, branch_id) DO UPDATE SET deleted = 1
	`, familyID.String(), personID.String(), branchID.String())
	return err
}

// GetPedigreeEdge returns the pedigree edge for a person within the branch overlay.
func (s *ReadModelStore) GetPedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*repository.PedigreeEdge, error) {
	var (
		personIDStr, fatherIDStr, motherIDStr sql.NullString
	)

	err := s.db.QueryRowContext(ctx, `
		SELECT person_id, father_id, mother_id
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY person_id ORDER BY (branch_id = ?) DESC) AS rn
			FROM pedigree_edges WHERE person_id = ? AND branch_id IN (?, ?)
		)
		WHERE rn = 1 AND deleted = 0
	`, branchID.String(), personID.String(), branchID.String(), mainBranchID).Scan(&personIDStr, &fatherIDStr, &motherIDStr)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query pedigree edge: %w", err)
	}

	pID, _ := uuid.Parse(personIDStr.String)
	edge := repository.PedigreeEdge{PersonID: pID}

	if fatherIDStr.Valid {
		fID, _ := uuid.Parse(fatherIDStr.String)
		edge.FatherID = &fID
	}
	if motherIDStr.Valid {
		mID, _ := uuid.Parse(motherIDStr.String)
		edge.MotherID = &mID
	}

	edges := []repository.PedigreeEdge{edge}
	if err := repository.ResolvePedigreeEdgeNames(ctx, s.GetPersonsByIDs, branchID, edges); err != nil {
		return nil, err
	}
	return &edges[0], nil
}

// SavePedigreeEdge saves a pedigree edge on the given branch.
func (s *ReadModelStore) SavePedigreeEdge(ctx context.Context, branchID domain.BranchID, edge *repository.PedigreeEdge) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	var fatherID, motherID sql.NullString
	if edge.FatherID != nil {
		fatherID = sql.NullString{String: edge.FatherID.String(), Valid: true}
	}
	if edge.MotherID != nil {
		motherID = sql.NullString{String: edge.MotherID.String(), Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pedigree_edges (person_id, father_id, mother_id, branch_id, deleted)
		VALUES (?, ?, ?, ?, 0)
		ON CONFLICT(person_id, branch_id) DO UPDATE SET
			father_id = excluded.father_id,
			mother_id = excluded.mother_id,
			deleted = 0
	`, edge.PersonID.String(), fatherID, motherID, branchID.String())

	return err
}

// DeletePedigreeEdge removes a pedigree edge. On the mainline this is a real
// DELETE; on a non-main branch it writes a deleted=1 tombstone for the person.
func (s *ReadModelStore) DeletePedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	if branchID.IsMain() {
		_, err := s.db.ExecContext(ctx,
			"DELETE FROM pedigree_edges WHERE person_id = ? AND branch_id = ?", personID.String(), mainBranchID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pedigree_edges (person_id, branch_id, deleted)
		VALUES (?, ?, 1)
		ON CONFLICT(person_id, branch_id) DO UPDATE SET deleted = 1
	`, personID.String(), branchID.String())
	return err
}

// PurgeBranch hard-deletes every row for branchID across the branch-scoped
// tables (branchScopedTables). It is a no-op for the mainline (domain.MainBranchID), which is
// never purged. See ADR-005 and the branch-delete projection handler.
//
// Unlike every other branch-scoped write it is NOT guarded by guardBranchWrite:
// a database built between #669 and #757 is no longer branch-capable yet may
// already hold live branch rows in its slice tables, and those branches must
// stay deletable and mergeable. The DELETE is safe on any schema, because
// migrateBranchColumns gives every branchScopedTables table a branch_id column
// and a lone-id table simply holds no rows for the branch.
func (s *ReadModelStore) PurgeBranch(ctx context.Context, branchID domain.BranchID) error {
	if branchID.IsMain() {
		return nil
	}

	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	branchStr := branchID.String()
	// Main media tombstones kept alive only for this branch's shadows go first,
	// while the branch rows that name them still exist (#759).
	if err := gcMainMedia(ctx, tx, gcMainMediaBeforePurge, mainBranchID, branchStr, branchStr, mainBranchID); err != nil {
		return err
	}
	for _, table := range branchScopedTables {
		// #nosec G202 -- table is from the fixed branchScopedTables list, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE branch_id = ?", branchStr); err != nil {
			return fmt.Errorf("purge branch %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// Helper functions for scanning rows

type rowScanner interface {
	Scan(dest ...any) error
}

// scanPerson scans the person columns (personSelectCols order) and then, into
// extra, any columns the query selects after them.
func scanPerson(row rowScanner, extra ...any) (*repository.PersonReadModel, error) {
	var (
		idStr, givenName, surname, fullName             string
		gender, birthDateRaw, birthDateSort, birthPlace sql.NullString
		birthPlaceLat, birthPlaceLong                   sql.NullString
		deathDateRaw, deathDateSort, deathPlace, notes  sql.NullString
		deathPlaceLat, deathPlaceLong                   sql.NullString
		birthPlaceOrigin, deathPlaceOrigin              []byte
		birthNotes, deathNotes                          sql.NullString
		birthTypeDetail, deathTypeDetail                sql.NullString
		researchStatus                                  sql.NullString
		brickWallNote                                   sql.NullString
		brickWallSince, brickWallResolvedAt             sql.NullString
		restriction, livingOverride, livingRefDate      sql.NullString
		gedcomXref                                      sql.NullString
		referenceNumbers, uids, gedcomExtensions        []byte
		deathEvidence                                   bool
		version                                         int64
		updatedAt                                       string
	)

	dest := []any{&idStr, &givenName, &surname, &fullName, &gender,
		&birthDateRaw, &birthDateSort, &birthPlace, &birthPlaceLat, &birthPlaceLong, &birthPlaceOrigin,
		&deathDateRaw, &deathDateSort, &deathPlace, &deathPlaceLat, &deathPlaceLong, &deathPlaceOrigin,
		&notes, &birthNotes, &deathNotes, &birthTypeDetail, &deathTypeDetail, &researchStatus, &brickWallNote, &brickWallSince, &brickWallResolvedAt,
		&restriction, &livingOverride, &deathEvidence, &livingRefDate, &gedcomXref, &referenceNumbers, &uids, &gedcomExtensions,
		&version, &updatedAt}
	err := row.Scan(append(dest, extra...)...)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan person: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	p := &repository.PersonReadModel{
		ID:              id,
		GivenName:       givenName,
		Surname:         surname,
		FullName:        fullName,
		Gender:          domain.Gender(gender.String),
		BirthDateRaw:    birthDateRaw.String,
		BirthPlace:      birthPlace.String,
		DeathDateRaw:    deathDateRaw.String,
		DeathPlace:      deathPlace.String,
		Notes:           notes.String,
		BirthNotes:      birthNotes.String,
		DeathNotes:      deathNotes.String,
		BirthTypeDetail: birthTypeDetail.String,
		DeathTypeDetail: deathTypeDetail.String,
		ResearchStatus:  domain.ResearchStatus(researchStatus.String),
		BrickWallNote:   brickWallNote.String,
		Restriction:     domain.Restriction(restriction.String),
		LivingOverride:  domain.LivingOverride(livingOverride.String),
		DeathEvidence:   deathEvidence,
		GedcomXref:      gedcomXref.String,
		Version:         version,
	}
	p.ReferenceNumbers = repository.UnmarshalReferenceNumbers(referenceNumbers, "persons", id)
	p.UIDs = repository.UnmarshalStrings(uids, "persons", "uids", id)
	p.GedcomExtensions = repository.UnmarshalGedcomExtensions(gedcomExtensions, "persons", id)

	// Set coordinate pointers if values are present
	p.BirthPlaceLat = nonEmptyStringPtr(birthPlaceLat)
	p.BirthPlaceLong = nonEmptyStringPtr(birthPlaceLong)
	p.DeathPlaceLat = nonEmptyStringPtr(deathPlaceLat)
	p.DeathPlaceLong = nonEmptyStringPtr(deathPlaceLong)
	p.BirthPlaceOrigin = repository.UnmarshalCoordinateOrigin(birthPlaceOrigin, "persons", "birth_place_origin", id)
	p.DeathPlaceOrigin = repository.UnmarshalCoordinateOrigin(deathPlaceOrigin, "persons", "death_place_origin", id)

	// An unparseable date column leaves its field unset, as for NULL.
	p.BirthDateSort, _ = parseNullableSortDate(birthDateSort)
	p.DeathDateSort, _ = parseNullableSortDate(deathDateSort)
	p.BrickWallSince, _ = parseNullableTimestamp(brickWallSince)
	p.BrickWallResolvedAt, _ = parseNullableTimestamp(brickWallResolvedAt)
	p.LivingRefDate, _ = parseNullableSortDate(livingRefDate)
	if t, err := parseTimestamp(updatedAt); err == nil {
		p.UpdatedAt = t
	}

	return p, nil
}

func scanPersonRow(rows *sql.Rows) (*repository.PersonReadModel, error) {
	return scanPerson(rows)
}

func scanFamily(row rowScanner) (*repository.FamilyReadModel, error) {
	var (
		idStr                                                     string
		partner1ID, partner2ID                                    sql.NullString
		relType, marriageDateRaw, marriageDateSort, marriagePlace sql.NullString
		marriagePlaceLat, marriagePlaceLong, marriageNotes        sql.NullString
		marriageTypeDetail, notes, restriction, gedcomXref        sql.NullString
		marriagePlaceOrigin, referenceNumbers, uids               []byte
		gedcomExtensions                                          []byte
		childCount                                                int
		version                                                   int64
		updatedAt                                                 string
	)

	err := row.Scan(&idStr, &partner1ID, &partner2ID,
		&relType, &marriageDateRaw, &marriageDateSort, &marriagePlace,
		&marriagePlaceLat, &marriagePlaceLong, &marriagePlaceOrigin, &marriageNotes, &marriageTypeDetail, &notes, &restriction, &gedcomXref, &referenceNumbers, &uids, &gedcomExtensions,
		&childCount, &version, &updatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan family: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	f := &repository.FamilyReadModel{
		ID:                 id,
		RelationshipType:   domain.RelationType(relType.String),
		MarriageDateRaw:    marriageDateRaw.String,
		MarriagePlace:      marriagePlace.String,
		MarriageNotes:      marriageNotes.String,
		MarriageTypeDetail: marriageTypeDetail.String,
		Notes:              notes.String,
		Restriction:        domain.Restriction(restriction.String),
		GedcomXref:         gedcomXref.String,
		ChildCount:         childCount,
		Version:            version,
	}
	f.ReferenceNumbers = repository.UnmarshalReferenceNumbers(referenceNumbers, "families", id)
	f.UIDs = repository.UnmarshalStrings(uids, "families", "uids", id)
	f.GedcomExtensions = repository.UnmarshalGedcomExtensions(gedcomExtensions, "families", id)

	if partner1ID.Valid {
		p1ID, _ := uuid.Parse(partner1ID.String)
		f.Partner1ID = &p1ID
	}
	if partner2ID.Valid {
		p2ID, _ := uuid.Parse(partner2ID.String)
		f.Partner2ID = &p2ID
	}
	if marriageDateSort.Valid {
		if t, err := parseSortDate(marriageDateSort.String, sortDateLayout); err == nil {
			f.MarriageDateSort = &t
		}
	}
	// Set coordinate pointers if values are present
	if marriagePlaceLat.Valid && marriagePlaceLat.String != "" {
		f.MarriagePlaceLat = &marriagePlaceLat.String
	}
	if marriagePlaceLong.Valid && marriagePlaceLong.String != "" {
		f.MarriagePlaceLong = &marriagePlaceLong.String
	}
	f.MarriagePlaceOrigin = repository.UnmarshalCoordinateOrigin(marriagePlaceOrigin, "families", "marriage_place_origin", id)
	if t, err := parseTimestamp(updatedAt); err == nil {
		f.UpdatedAt = t
	}

	return f, nil
}

func scanFamilyRow(rows *sql.Rows) (*repository.FamilyReadModel, error) {
	return scanFamily(rows)
}

// familyWithNames scans one family row (nil when there is none) and resolves
// its partner names on branchID (#1207).
func (s *ReadModelStore) familyWithNames(ctx context.Context, branchID domain.BranchID, row rowScanner) (*repository.FamilyReadModel, error) {
	f, err := scanFamily(row)
	if err != nil || f == nil {
		return f, err
	}
	families, err := s.withFamilyNames(ctx, branchID, []repository.FamilyReadModel{*f})
	if err != nil {
		return nil, err
	}
	return &families[0], nil
}

// withFamilyNames resolves the partner names of families on branchID (#1207).
func (s *ReadModelStore) withFamilyNames(ctx context.Context, branchID domain.BranchID, families []repository.FamilyReadModel) ([]repository.FamilyReadModel, error) {
	if err := repository.ResolveFamilyNames(ctx, s.GetPersonsByIDs, branchID, families); err != nil {
		return nil, err
	}
	return families, nil
}

// withFamilyChildNames resolves the names of child links on branchID (#1207).
func (s *ReadModelStore) withFamilyChildNames(ctx context.Context, branchID domain.BranchID, children []repository.FamilyChildReadModel) ([]repository.FamilyChildReadModel, error) {
	if err := repository.ResolveFamilyChildNames(ctx, s.GetPersonsByIDs, branchID, children); err != nil {
		return nil, err
	}
	return children, nil
}

// soundex computes the American Soundex code for a string.
// Returns a 4-character code (letter + 3 digits), or "" for empty input.
// Soundex and SoundexMatch are in the shared repository package.

// Evidence tables (#758): sources, citations and notes are branch-scoped the
// same way as the person/family facts (ADR-005) and reuse their overlay helpers
// (factOverlaySubquery, factGetQuery, tombstoneFactRows, cascadeFactRows).

const (
	// sourceSelectCols is scanSource's column order (unaliased).
	sourceSelectCols = `id, source_type, title, author, publisher, publish_date_raw, publish_date_sort,
		url, repository_id, repository_name, collection_name, call_number, notes, gedcom_xref,
		citation_count, version, updated_at, restriction`

	// citationSelectCols is scanCitation's column order (unaliased).
	citationSelectCols = `id, source_id, source_title, fact_type, fact_owner_id, fact_id, page, volume,
		source_quality, informant_type, evidence_type, quoted_text, analysis,
		template_id, fields_data, gedcom_xref, version, created_at, restriction, entry_date, gedcom_extensions`

	// noteSelectCols is scanNote's column order (unaliased).
	noteSelectCols = `id, text, mime, language, translations, gedcom_xref, version, updated_at, restriction`

	// citationOrder is the deterministic citation order every backend returns.
	citationOrder = `source_title ASC, fact_type ASC, id ASC`

	// Per-parent filters for citations; each binds its values once per ?.
	sourceCitationsFilter = `source_id = ?`
	personCitationsFilter = `fact_owner_id = ? AND fact_type LIKE 'person_%'`
	factCitationsFilter   = `fact_type = ? AND fact_owner_id = ?`
	// factInstanceCitationsFilter keeps a fact's citations linked to the
	// instance bound last or to no instance (#1294).
	factInstanceCitationsFilter = `fact_type = ? AND fact_owner_id = ? AND (fact_id IS NULL OR fact_id = ?)`
)

// scanSources drains rows of sourceSelectCols.
func scanSources(rows *sql.Rows) ([]repository.SourceReadModel, error) {
	defer rows.Close()
	var sources []repository.SourceReadModel
	for rows.Next() {
		src, err := scanSourceRow(rows)
		if err != nil {
			return nil, err
		}
		sources = append(sources, *src)
	}
	return sources, rows.Err()
}

// scanCitations drains rows of citationSelectCols.
func scanCitations(rows *sql.Rows) ([]repository.CitationReadModel, error) {
	defer rows.Close()
	var citations []repository.CitationReadModel
	for rows.Next() {
		cit, err := scanCitationRow(rows)
		if err != nil {
			return nil, err
		}
		citations = append(citations, *cit)
	}
	return citations, rows.Err()
}

// GetSource retrieves a source by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.SourceReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("sources", sourceSelectCols), factGetArgs(branchID, id)...)
	return scanSource(row)
}

// ListSources returns a paginated list of the sources visible on opts.BranchID
// (ADR-005, #758).
func (s *ReadModelStore) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	sub, args := factOverlaySubquery("sources", "", nil, opts.BranchID)

	// The title filter matches the resolved overlay rows, as SearchSources does,
	// with PostgreSQL's ILIKE rules (see containsFoldFunc).
	where := ""
	if opts.Query != "" {
		where = " WHERE " + containsFoldFunc + "(title, ?)"
		args = append(args, opts.Query)
	}

	var total int
	// #nosec G202 -- sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" src"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count sources: %w", err)
	}

	// #nosec G202 -- sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+sourceSelectCols+` FROM `+sub+` src`+where+`
		ORDER BY title ASC, id ASC
		LIMIT ? OFFSET ?
	`, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query sources: %w", err)
	}
	sources, err := scanSources(rows)
	if err != nil {
		return nil, 0, err
	}
	return sources, total, nil
}

// SearchSources searches the sources visible on branchID by title or author. The
// overlay is resolved FIRST (the subquery) and the query is matched against the
// winning rows only, so a branch retitle is found under its new title alone and
// a branch-deleted source never matches (#758).
func (s *ReadModelStore) SearchSources(ctx context.Context, branchID domain.BranchID, query string, limit int) ([]repository.SourceReadModel, error) {
	likeQuery := "%" + strings.ToLower(query) + "%"
	sub, args := factOverlaySubquery("sources", "", nil, branchID)

	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+sourceSelectCols+` FROM `+sub+` src
		WHERE LOWER(title) LIKE ? OR LOWER(author) LIKE ?
		ORDER BY title ASC, id ASC
		LIMIT ?
	`, append(args, likeQuery, likeQuery, limit)...)
	if err != nil {
		return nil, fmt.Errorf("search sources: %w", err)
	}
	return scanSources(rows)
}

// SaveSource saves or updates a source on the given branch (ADR-005, #758). The
// row is keyed by (id, branch_id); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveSource(ctx context.Context, branchID domain.BranchID, source *repository.SourceReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}

	var publishDateSort sql.NullString
	if source.PublishDateSort != nil {
		publishDateSort = sql.NullString{String: formatSortDate(*source.PublishDateSort, sortDateLayout), Valid: true}
	}

	var repositoryID sql.NullString
	if source.RepositoryID != nil {
		repositoryID = sql.NullString{String: source.RepositoryID.String(), Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sources (id, branch_id, source_type, title, author, publisher, publish_date_raw, publish_date_sort,
							 url, repository_id, repository_name, collection_name, call_number, notes, gedcom_xref,
							 citation_count, version, updated_at, restriction, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			source_type = excluded.source_type,
			title = excluded.title,
			author = excluded.author,
			publisher = excluded.publisher,
			publish_date_raw = excluded.publish_date_raw,
			publish_date_sort = excluded.publish_date_sort,
			url = excluded.url,
			repository_id = excluded.repository_id,
			repository_name = excluded.repository_name,
			collection_name = excluded.collection_name,
			call_number = excluded.call_number,
			notes = excluded.notes,
			gedcom_xref = excluded.gedcom_xref,
			citation_count = excluded.citation_count,
			version = excluded.version,
			updated_at = excluded.updated_at,
			restriction = excluded.restriction,
			deleted = 0
	`, source.ID.String(), branchID.String(), string(source.SourceType), source.Title, source.Author, source.Publisher,
		source.PublishDateRaw, publishDateSort, source.URL, repositoryID, source.RepositoryName, source.CollectionName,
		source.CallNumber, source.Notes, source.GedcomXref, source.CitationCount, source.Version,
		formatTimestamp(source.UpdatedAt), string(source.Restriction))
	if err != nil {
		return fmt.Errorf("save source: %w", err)
	}
	return nil
}

// DeleteSource removes a source on the given branch (ADR-005, #758) together
// with its external identifiers, its citations and its media (#759) — the manual cascade that
// replaces the dropped foreign keys. On main the rows are deleted; off main the
// source and every citation of it the branch sees are tombstoned, and its
// external-id bucket is replaced by an empty tombstone bucket. Only branchID's
// rows are written; other branches are untouched.
func (s *ReadModelStore) DeleteSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if branchID.IsMain() {
		// The citations' external-id buckets go with them on main; off main a
		// tombstoned citation is never read, so its bucket needs no marker.
		if _, err := tx.ExecContext(ctx, `DELETE FROM citation_external_ids WHERE branch_id = ? AND citation_id IN
			(SELECT id FROM citations WHERE branch_id = ? AND `+sourceCitationsFilter+`)`,
			mainBranchID, mainBranchID, id.String()); err != nil {
			return fmt.Errorf("delete citation external ids: %w", err)
		}
	}
	if err := cascadeFactRows(ctx, tx, "citations", citationSelectCols, sourceCitationsFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, sourceMediaFilter, branchID, id); err != nil {
		return err
	}
	if branchID.IsMain() {
		if _, err := tx.ExecContext(ctx, "DELETE FROM source_external_ids WHERE source_id = ? AND branch_id = ?", id.String(), mainBranchID); err != nil {
			return fmt.Errorf("delete source external ids: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sources WHERE id = ? AND branch_id = ?", id.String(), mainBranchID); err != nil {
			return fmt.Errorf("delete source: %w", err)
		}
		return tx.Commit()
	}
	if err := tombstoneExternalIDsBranch(ctx, tx, "source_external_ids", "source_id", id, branchID); err != nil {
		return err
	}
	sub, args := factOverlaySubquery("sources", "id = ?", []any{id.String()}, branchID)
	if err := tombstoneFactRows(ctx, tx, "sources", sourceSelectCols, branchID, sub, args); err != nil {
		return fmt.Errorf("tombstone source: %w", err)
	}
	return tx.Commit()
}

// GetCitation retrieves a citation by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.CitationReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("citations", citationSelectCols), factGetArgs(branchID, id)...)
	return scanCitation(row)
}

// listFilteredCitations returns the citations visible on branchID that filter
// (a package constant, binding filterArgs) selects, decided on the winning row.
func (s *ReadModelStore) listFilteredCitations(ctx context.Context, branchID domain.BranchID, filter string, filterArgs []any) ([]repository.CitationReadModel, error) {
	sub, args := factOverlaySubquery("citations", filter, filterArgs, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `SELECT `+citationSelectCols+` FROM `+sub+` c ORDER BY `+citationOrder, args...)
	if err != nil {
		return nil, err
	}
	return scanCitations(rows)
}

// GetCitationsForSource returns all citations of a source within the branch overlay.
func (s *ReadModelStore) GetCitationsForSource(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, sourceCitationsFilter, []any{sourceID.String()})
	if err != nil {
		return nil, fmt.Errorf("query citations for source: %w", err)
	}
	return citations, nil
}

// GetCitationsForPerson returns all citations of a person's facts within the
// branch overlay.
func (s *ReadModelStore) GetCitationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, personCitationsFilter, []any{personID.String()})
	if err != nil {
		return nil, fmt.Errorf("query citations for person: %w", err)
	}
	return citations, nil
}

// GetCitationsForFact returns all citations of a specific fact within the branch
// overlay.
func (s *ReadModelStore) GetCitationsForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, factCitationsFilter, []any{string(factType), factOwnerID.String()})
	if err != nil {
		return nil, fmt.Errorf("query citations for fact: %w", err)
	}
	return citations, nil
}

// GetCitationsForFactInstance returns the citations of one life event or
// attribute within the branch overlay (see the interface).
func (s *ReadModelStore) GetCitationsForFactInstance(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID, factID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, factInstanceCitationsFilter,
		[]any{string(factType), factOwnerID.String(), factID.String()})
	if err != nil {
		return nil, fmt.Errorf("query citations for fact instance: %w", err)
	}
	return citations, nil
}

// ListCitations returns a paginated list of the citations visible on
// opts.BranchID (ADR-005, #758).
func (s *ReadModelStore) ListCitations(ctx context.Context, opts repository.ListOptions) ([]repository.CitationReadModel, int, error) {
	sub, args := factOverlaySubquery("citations", "", nil, opts.BranchID)

	var total int
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" c", args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count citations: %w", err)
	}

	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+citationSelectCols+` FROM `+sub+` c
		ORDER BY `+citationOrder+`
		LIMIT ? OFFSET ?
	`, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query citations: %w", err)
	}
	citations, err := scanCitations(rows)
	if err != nil {
		return nil, 0, err
	}
	return citations, total, nil
}

// SaveCitation saves or updates a citation on the given branch (ADR-005, #758).
// A save always clears any prior tombstone.
func (s *ReadModelStore) SaveCitation(ctx context.Context, branchID domain.BranchID, citation *repository.CitationReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO citations (id, branch_id, source_id, source_title, fact_type, fact_owner_id, fact_id, page, volume,
							   source_quality, informant_type, evidence_type, quoted_text, analysis,
							   template_id, fields_data, gedcom_xref, version, created_at, restriction, entry_date, gedcom_extensions, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			source_id = excluded.source_id,
			source_title = excluded.source_title,
			fact_type = excluded.fact_type,
			fact_owner_id = excluded.fact_owner_id,
			fact_id = excluded.fact_id,
			page = excluded.page,
			volume = excluded.volume,
			source_quality = excluded.source_quality,
			informant_type = excluded.informant_type,
			evidence_type = excluded.evidence_type,
			quoted_text = excluded.quoted_text,
			analysis = excluded.analysis,
			template_id = excluded.template_id,
			fields_data = excluded.fields_data,
			gedcom_xref = excluded.gedcom_xref,
			version = excluded.version,
			restriction = excluded.restriction,
			entry_date = excluded.entry_date,
			gedcom_extensions = excluded.gedcom_extensions,
			deleted = 0
	`, citation.ID.String(), branchID.String(), citation.SourceID.String(), citation.SourceTitle,
		string(citation.FactType), citation.FactOwnerID.String(), nullableUUID(citation.FactID), citation.Page, citation.Volume,
		string(citation.SourceQuality), string(citation.InformantType), string(citation.EvidenceType),
		citation.QuotedText, citation.Analysis, citation.TemplateID, citation.FieldsJSON,
		citation.GedcomXref, citation.Version, formatTimestamp(citation.CreatedAt), string(citation.Restriction), citation.EntryDate,
		nullableString(repository.MarshalJSONList(citation.GedcomExtensions)))
	if err != nil {
		return fmt.Errorf("save citation: %w", err)
	}
	return nil
}

// DeleteCitation removes a citation (ADR-005, #758) and its external-id
// bucket (#1175): a real removal on main, a tombstone on a non-main branch.
// Other branches' rows are untouched.
func (s *ReadModelStore) DeleteCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if branchID.IsMain() {
		if _, err := tx.ExecContext(ctx, "DELETE FROM citation_external_ids WHERE citation_id = ? AND branch_id = ?", id.String(), mainBranchID); err != nil {
			return fmt.Errorf("delete citation external ids: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM citations WHERE id = ? AND branch_id = ?", id.String(), mainBranchID); err != nil {
			return fmt.Errorf("delete citation: %w", err)
		}
		return tx.Commit()
	}
	if err := tombstoneExternalIDsBranch(ctx, tx, "citation_external_ids", "citation_id", id, branchID); err != nil {
		return err
	}
	sub, args := factOverlaySubquery("citations", "id = ?", []any{id.String()}, branchID)
	if err := tombstoneFactRows(ctx, tx, "citations", citationSelectCols, branchID, sub, args); err != nil {
		return fmt.Errorf("delete citation: %w", err)
	}
	return tx.Commit()
}

// Person/family fact tables (#757): life_events, attributes and associations are
// branch-scoped the same way as the #669 slice (ADR-005). Each is keyed by
// (id, branch_id) and resolves per id: the branch's row wins, else main's, and a
// winning tombstone hides the id. The per-owner lists are resolved over every id
// the owner has on either side, then re-filtered on the WINNING row, so a branch
// row that re-owned an id (PersonMerged moves life events and attributes) is
// listed under its new owner only.

const (
	// eventSelectCols is scanEvent's column order (unaliased).
	eventSelectCols = `id, owner_type, owner_id, fact_type, date_raw, date_sort,
		place, place_lat, place_long, address, description, cause,
		age, research_status, is_negated, notes, type_detail, holds_record_detail, gedcom_extensions, version, created_at`

	// attributeSelectCols is scanAttribute's column order (unaliased).
	attributeSelectCols = `id, person_id, fact_type, value, date_raw, date_sort, place,
		place_lat, place_long, notes, type_detail, gedcom_extensions, version, created_at`

	// associationSelectCols is scanAssociation's column order (unaliased).
	associationSelectCols = `id, person_id, person_name, family_id, fact_type, fact_id, associate_id, associate_name,
		role, phrase, notes, note_ids, gedcom_xref, version, updated_at`

	// eventOrder is the deterministic life-event order every backend returns.
	eventOrder = `fact_type ASC, CASE WHEN date_sort IS NULL THEN 1 ELSE 0 END, date_sort ASC, id ASC`

	// Per-owner filters for the fact tables; each binds the owner id once per ?.
	personEventsFilter      = `owner_type = 'person' AND owner_id = ?`
	familyEventsFilter      = `owner_type = 'family' AND owner_id = ?`
	personAttributesFilter  = `person_id = ?`
	personAssociationFilter = `(person_id = ? OR associate_id = ?)`
	familyAssociationFilter = `family_id = ?`
)

// factOverlaySubquery returns a parenthesized subquery holding branchID's
// resolved view of an id-keyed branch-scoped table, and the args it binds in
// order. table and filter must be package constants: nothing here is user input.
//
// filter optionally narrows the rows (e.g. to one owner) and binds filterArgs.
// Off main it is applied twice: once to choose the candidate ids (any row of the
// id on either side matches), so the ROW_NUMBER window sorts only those ids
// rather than the whole table, and once to the winning row, so the answer is
// decided by the row the branch actually sees. The deleted filter stays outside
// the window so a branch tombstone suppresses the main fallback.
//
// Main takes the fast path (issue #669): main never shadows itself, so the plain
// branch-filtered subquery flattens into the caller and keeps its indexes.
func factOverlaySubquery(table, filter string, filterArgs []any, branchID domain.BranchID) (string, []any) {
	return overlayColsSubquery(table, "*", filter, filterArgs, branchID)
}

// overlayColsSubquery is factOverlaySubquery projected to cols ("*" for every
// column). An explicit column list keeps the columns it omits out of the
// ROW_NUMBER window entirely, which is how the media reads avoid ever touching
// the byte columns (#759). cols must be a package constant.
func overlayColsSubquery(table, cols, filter string, filterArgs []any, branchID domain.BranchID) (string, []any) {
	if branchID.IsMain() {
		// #nosec G202 -- table, cols and filter are package constants, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		sub := "(SELECT " + cols + " FROM " + table + " WHERE branch_id = ? AND deleted = 0"
		args := []any{mainBranchID}
		if filter != "" {
			sub += " AND " + filter
			args = append(args, filterArgs...)
		}
		return sub + ")", args
	}
	branch := branchID.String()
	args := []any{branch, branch, mainBranchID}
	candidates, outer := "", ""
	if filter != "" {
		// #nosec G202 -- table, cols and filter are package constants, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		candidates = " AND id IN (SELECT id FROM " + table + " WHERE branch_id IN (?, ?) AND " + filter + ")"
		outer = " AND " + filter
		args = append(args, branch, mainBranchID)
		args = append(args, filterArgs...)
		args = append(args, filterArgs...)
	}
	// The window needs deleted beside cols; "*" already carries it.
	inner := cols
	if cols != "*" {
		inner = cols + ", deleted"
	}
	// #nosec G202 -- table, cols and filter are package constants, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	return "(SELECT " + cols + " FROM (SELECT " + inner + ", ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn FROM " +
		table + " WHERE branch_id IN (?, ?)" + candidates + ") WHERE rn = 1 AND deleted = 0" + outer + ")", args
}

// factGetQuery returns the single-row overlay lookup for an id-keyed
// branch-scoped table; bind factGetArgs. table and cols must be package constants.
func factGetQuery(table, cols string) string {
	// #nosec G202 -- table, cols and filter are package constants, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	return "SELECT " + cols + " FROM (SELECT *, ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn FROM " +
		table + " WHERE id = ? AND branch_id IN (?, ?)) WHERE rn = 1 AND deleted = 0"
}

// factGetArgs are the args factGetQuery binds.
func factGetArgs(branchID domain.BranchID, id uuid.UUID) []any {
	return []any{branchID.String(), id.String(), branchID.String(), mainBranchID}
}

// sqlExecer is the ExecContext subset shared by *sql.DB and *sql.Tx.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// tombstoneFactRows writes a deleted=1 shadow row on branchID for every row of
// an id-keyed fact table that the overlay subquery sub (with its args) resolves,
// copying the resolved row so the table's NOT NULL columns hold values. One
// set-based statement; the WHERE true disambiguates SQLite's INSERT ... SELECT
// ... ON CONFLICT parse. table and cols must be package constants.
func tombstoneFactRows(ctx context.Context, db sqlExecer, table, cols string, branchID domain.BranchID, sub string, subArgs []any) error {
	// #nosec G202 -- table, cols and sub are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	_, err := db.ExecContext(ctx, `
		INSERT INTO `+table+` (`+cols+`, branch_id, deleted)
		SELECT `+cols+`, ?, 1 FROM `+sub+` r WHERE true
		ON CONFLICT(id, branch_id) DO UPDATE SET deleted = 1
	`, append([]any{branchID.String()}, subArgs...)...)
	return err
}

// deleteFactRow removes one row of an id-keyed branch-scoped fact table
// (ADR-005): a real removal on main; on a non-main branch a tombstone copying the
// row the branch currently resolves (with no visible row there is nothing to hide
// and nothing is written). table and cols must be package constants.
func (s *ReadModelStore) deleteFactRow(ctx context.Context, table, cols string, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	if branchID.IsMain() {
		// #nosec G202 -- table is a package constant, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, err := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE id = ? AND branch_id = ?", id.String(), mainBranchID)
		return err
	}
	sub, args := factOverlaySubquery(table, "id = ?", []any{id.String()}, branchID)
	return tombstoneFactRows(ctx, s.db, table, cols, branchID, sub, args)
}

// cascadeFactRows removes, on branchID, every row of an id-keyed fact table that
// ownerFilter selects for ownerID — the manual cascade DeletePerson/DeleteFamily
// run now that the read-model foreign keys are gone (#669, #757). On main the rows
// are deleted; off main each row visible on the branch is tombstoned in one
// set-based statement. table, cols and ownerFilter must be package constants.
func cascadeFactRows(ctx context.Context, tx repository.DBTX, table, cols, ownerFilter string, branchID domain.BranchID, ownerID uuid.UUID) error {
	ownerArgs := make([]any, strings.Count(ownerFilter, "?"))
	for i := range ownerArgs {
		ownerArgs[i] = ownerID.String()
	}
	if branchID.IsMain() {
		// #nosec G202 -- table and ownerFilter are package constants; values are bound ? placeholders
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE branch_id = ? AND "+ownerFilter,
			append([]any{mainBranchID}, ownerArgs...)...); err != nil {
			return fmt.Errorf("cascade delete %s: %w", table, err)
		}
		return nil
	}
	sub, args := factOverlaySubquery(table, ownerFilter, ownerArgs, branchID)
	if err := tombstoneFactRows(ctx, tx, table, cols, branchID, sub, args); err != nil {
		return fmt.Errorf("cascade tombstone %s: %w", table, err)
	}
	return nil
}

// cascadePersonFacts removes, on branchID, the person's life events and
// attributes and every association naming the person on either side (#757).
func cascadePersonFacts(ctx context.Context, tx repository.DBTX, branchID domain.BranchID, personID uuid.UUID) error {
	if err := cascadeFactRows(ctx, tx, "life_events", eventSelectCols, personEventsFilter, branchID, personID); err != nil {
		return err
	}
	if err := cascadeFactRows(ctx, tx, "attributes", attributeSelectCols, personAttributesFilter, branchID, personID); err != nil {
		return err
	}
	return cascadeFactRows(ctx, tx, "associations", associationSelectCols, personAssociationFilter, branchID, personID)
}

// GetEvent retrieves a life event by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EventReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("life_events", eventSelectCols), factGetArgs(branchID, id)...)
	return scanEvent(row)
}

// ListEvents returns a paginated list of the life events visible on
// opts.BranchID (ADR-005) whose owner opts.Privacy shows (ADR-008 §3).
func (s *ReadModelStore) ListEvents(ctx context.Context, opts repository.ListOptions) ([]repository.EventReadModel, int, error) {
	with, where, args := shownFactsScope(opts.Privacy, opts.BranchID, repository.ShownEventOwnerSQL)
	sub, subArgs := factOverlaySubquery("life_events", "", nil, opts.BranchID)
	args = append(args, subArgs...)

	var total int
	// #nosec G202 -- with, sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, with+"SELECT COUNT(*) FROM "+sub+" e"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count events: %w", err)
	}

	// #nosec G202 -- with, sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, with+`
		SELECT `+eventSelectCols+` FROM `+sub+` e`+where+`
		ORDER BY `+eventOrder+`
		LIMIT ? OFFSET ?
	`, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query events: %w", err)
	}
	events, err := scanLifeEvents(rows)
	if err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

// scanLifeEvents drains rows of eventSelectCols.
func scanLifeEvents(rows *sql.Rows) ([]repository.EventReadModel, error) {
	defer rows.Close()
	var events []repository.EventReadModel
	for rows.Next() {
		event, err := scanEventRow(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, *event)
	}
	return events, rows.Err()
}

// listOwnerEvents returns one owner's life events visible on branchID.
func (s *ReadModelStore) listOwnerEvents(ctx context.Context, branchID domain.BranchID, ownerFilter string, ownerID uuid.UUID) ([]repository.EventReadModel, error) {
	sub, args := factOverlaySubquery("life_events", ownerFilter, []any{ownerID.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventSelectCols+` FROM `+sub+` e ORDER BY `+eventOrder, args...)
	if err != nil {
		return nil, err
	}
	return scanLifeEvents(rows)
}

// ListEventsForPerson returns all life events of a person within the branch overlay.
func (s *ReadModelStore) ListEventsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.EventReadModel, error) {
	events, err := s.listOwnerEvents(ctx, branchID, personEventsFilter, personID)
	if err != nil {
		return nil, fmt.Errorf("query events for person: %w", err)
	}
	return events, nil
}

// ListEventsForFamily returns all life events of a family within the branch overlay.
func (s *ReadModelStore) ListEventsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.EventReadModel, error) {
	events, err := s.listOwnerEvents(ctx, branchID, familyEventsFilter, familyID)
	if err != nil {
		return nil, fmt.Errorf("query events for family: %w", err)
	}
	return events, nil
}

// SaveEvent saves or updates a life event on the given branch (ADR-005). The row
// is keyed by (id, branch_id); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveEvent(ctx context.Context, branchID domain.BranchID, event *repository.EventReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}

	var dateSort, placeLat, placeLong, addressJSON interface{}
	var description, cause, age, researchStatus interface{}

	if event.DateSort != nil {
		dateSort = formatSortDate(*event.DateSort, time.RFC3339)
	}
	if event.PlaceLat != nil {
		placeLat = *event.PlaceLat
	}
	if event.PlaceLong != nil {
		placeLong = *event.PlaceLong
	}
	if event.Address != nil {
		data, err := json.Marshal(event.Address)
		if err != nil {
			return fmt.Errorf("marshal event address: %w", err)
		}
		addressJSON = string(data)
	}
	if event.Description != "" {
		description = event.Description
	}
	if event.Cause != "" {
		cause = event.Cause
	}
	if event.Age != "" {
		age = event.Age
	}
	if event.ResearchStatus != "" {
		researchStatus = string(event.ResearchStatus)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO life_events (id, branch_id, owner_type, owner_id, fact_type, date_raw, date_sort,
		                    place, place_lat, place_long, address, description, cause,
		                    age, research_status, is_negated, notes, type_detail, holds_record_detail, gedcom_extensions, place_key, version, created_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			owner_type = excluded.owner_type,
			owner_id = excluded.owner_id,
			fact_type = excluded.fact_type,
			date_raw = excluded.date_raw,
			date_sort = excluded.date_sort,
			place = excluded.place,
			place_lat = excluded.place_lat,
			place_long = excluded.place_long,
			address = excluded.address,
			description = excluded.description,
			cause = excluded.cause,
			age = excluded.age,
			research_status = excluded.research_status,
			is_negated = excluded.is_negated,
			notes = excluded.notes,
			type_detail = excluded.type_detail,
			holds_record_detail = excluded.holds_record_detail,
			gedcom_extensions = excluded.gedcom_extensions,
			place_key = excluded.place_key,
			version = excluded.version,
			deleted = 0
	`, event.ID.String(), branchID.String(), event.OwnerType, event.OwnerID.String(), string(event.FactType),
		event.DateRaw, dateSort, event.Place, placeLat, placeLong, addressJSON,
		description, cause, age, researchStatus, event.IsNegated, event.Notes, event.TypeDetail, event.HoldsRecordDetail,
		nullableString(repository.MarshalJSONList(event.GedcomExtensions)), placeKey(event.Place), event.Version,
		formatTimestamp(event.CreatedAt))
	if err != nil {
		return fmt.Errorf("save event: %w", err)
	}
	return nil
}

// DeleteEvent removes a life event (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "life_events", eventSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete event: %w", err)
	}
	return nil
}

// GetAttribute retrieves an attribute by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.AttributeReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("attributes", attributeSelectCols), factGetArgs(branchID, id)...)
	return scanAttribute(row)
}

// scanAttributes drains rows of attributeSelectCols.
func scanAttributes(rows *sql.Rows) ([]repository.AttributeReadModel, error) {
	defer rows.Close()
	var attributes []repository.AttributeReadModel
	for rows.Next() {
		attr, err := scanAttributeRow(rows)
		if err != nil {
			return nil, err
		}
		attributes = append(attributes, *attr)
	}
	return attributes, rows.Err()
}

// ListAttributes returns a paginated list of the attributes visible on
// opts.BranchID (ADR-005) whose person opts.Privacy shows (ADR-008 §3).
func (s *ReadModelStore) ListAttributes(ctx context.Context, opts repository.ListOptions) ([]repository.AttributeReadModel, int, error) {
	with, where, args := shownFactsScope(opts.Privacy, opts.BranchID, repository.ShownAttributeOwnerSQL)
	sub, subArgs := factOverlaySubquery("attributes", "", nil, opts.BranchID)
	args = append(args, subArgs...)

	var total int
	// #nosec G202 -- with, sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, with+"SELECT COUNT(*) FROM "+sub+" a"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count attributes: %w", err)
	}

	// Sort by fact_type ASC, value ASC, id ASC for deterministic ordering
	// #nosec G202 -- with, sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, with+`
		SELECT `+attributeSelectCols+` FROM `+sub+` a`+where+`
		ORDER BY fact_type ASC, value ASC, id ASC
		LIMIT ? OFFSET ?
	`, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query attributes: %w", err)
	}
	attributes, err := scanAttributes(rows)
	if err != nil {
		return nil, 0, err
	}
	return attributes, total, nil
}

// ListAttributesForPerson returns all attributes of a person within the branch overlay.
func (s *ReadModelStore) ListAttributesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.AttributeReadModel, error) {
	sub, args := factOverlaySubquery("attributes", personAttributesFilter, []any{personID.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+attributeSelectCols+` FROM `+sub+` a
		ORDER BY fact_type ASC, value ASC, id ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query attributes for person: %w", err)
	}
	return scanAttributes(rows)
}

// SaveAttribute saves or updates an attribute on the given branch (ADR-005). A
// save always clears any prior tombstone.
func (s *ReadModelStore) SaveAttribute(ctx context.Context, branchID domain.BranchID, attribute *repository.AttributeReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}

	var dateSort, placeLat, placeLong interface{}
	if attribute.DateSort != nil {
		dateSort = formatSortDate(*attribute.DateSort, time.RFC3339)
	}
	if attribute.PlaceLat != nil {
		placeLat = *attribute.PlaceLat
	}
	if attribute.PlaceLong != nil {
		placeLong = *attribute.PlaceLong
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO attributes (id, branch_id, person_id, fact_type, value, date_raw, date_sort, place,
		                        place_lat, place_long, notes, type_detail, gedcom_extensions, place_key, version, created_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			person_id = excluded.person_id,
			fact_type = excluded.fact_type,
			value = excluded.value,
			date_raw = excluded.date_raw,
			date_sort = excluded.date_sort,
			place = excluded.place,
			place_lat = excluded.place_lat,
			place_long = excluded.place_long,
			notes = excluded.notes,
			type_detail = excluded.type_detail,
			gedcom_extensions = excluded.gedcom_extensions,
			place_key = excluded.place_key,
			version = excluded.version,
			deleted = 0
	`, attribute.ID.String(), branchID.String(), attribute.PersonID.String(), string(attribute.FactType),
		attribute.Value, attribute.DateRaw, dateSort, attribute.Place,
		placeLat, placeLong, attribute.Notes, attribute.TypeDetail,
		nullableString(repository.MarshalJSONList(attribute.GedcomExtensions)), placeKey(attribute.Place),
		attribute.Version, formatTimestamp(attribute.CreatedAt))
	if err != nil {
		return fmt.Errorf("save attribute: %w", err)
	}
	return nil
}

// DeleteAttribute removes an attribute (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "attributes", attributeSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete attribute: %w", err)
	}
	return nil
}

// Scanning functions for sources and citations

func scanSource(row rowScanner) (*repository.SourceReadModel, error) {
	var (
		idStr, sourceType, title                                    string
		author, publisher, publishDateRaw, publishDateSort          sql.NullString
		url, repoID, repoName, collName, callNum, notes, gedcomXref sql.NullString
		citationCount                                               int
		version                                                     int64
		updatedAt                                                   string
		restriction                                                 sql.NullString
	)

	err := row.Scan(&idStr, &sourceType, &title, &author, &publisher, &publishDateRaw, &publishDateSort,
		&url, &repoID, &repoName, &collName, &callNum, &notes, &gedcomXref,
		&citationCount, &version, &updatedAt, &restriction)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan source: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	src := &repository.SourceReadModel{
		ID:             id,
		SourceType:     domain.SourceType(sourceType),
		Title:          title,
		Author:         author.String,
		Publisher:      publisher.String,
		PublishDateRaw: publishDateRaw.String,
		URL:            url.String,
		RepositoryName: repoName.String,
		CollectionName: collName.String,
		CallNumber:     callNum.String,
		Notes:          notes.String,
		GedcomXref:     gedcomXref.String,
		Restriction:    domain.Restriction(restriction.String),
		CitationCount:  citationCount,
		Version:        version,
	}

	if repoID.Valid {
		if rid, err := uuid.Parse(repoID.String); err == nil {
			src.RepositoryID = &rid
		}
	}
	if publishDateSort.Valid {
		if t, err := parseSortDate(publishDateSort.String, sortDateLayout); err == nil {
			src.PublishDateSort = &t
		}
	}
	if t, err := parseTimestamp(updatedAt); err == nil {
		src.UpdatedAt = t
	}

	return src, nil
}

func scanSourceRow(rows *sql.Rows) (*repository.SourceReadModel, error) {
	return scanSource(rows)
}

func scanCitation(row rowScanner) (*repository.CitationReadModel, error) {
	var (
		idStr, sourceIDStr, sourceTitle, factType, factOwnerIDStr string
		factIDStr                                                 sql.NullString
		page, volume, sourceQuality, informantType, evidenceType  sql.NullString
		quotedText, analysis, templateID, fieldsData, gedcomXref  sql.NullString
		version                                                   int64
		createdAt                                                 string
		restriction, entryDate                                    sql.NullString
		gedcomExtensions                                          []byte
	)

	err := row.Scan(&idStr, &sourceIDStr, &sourceTitle, &factType, &factOwnerIDStr, &factIDStr,
		&page, &volume, &sourceQuality, &informantType, &evidenceType,
		&quotedText, &analysis, &templateID, &fieldsData, &gedcomXref, &version, &createdAt, &restriction, &entryDate, &gedcomExtensions)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan citation: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	sourceID, _ := uuid.Parse(sourceIDStr)
	factOwnerID, _ := uuid.Parse(factOwnerIDStr)
	factID, err := parseNullUUID(factIDStr)
	if err != nil {
		return nil, fmt.Errorf("scan citation fact_id: %w", err)
	}

	cit := &repository.CitationReadModel{
		ID:            id,
		SourceID:      sourceID,
		SourceTitle:   sourceTitle,
		FactType:      domain.FactType(factType),
		FactOwnerID:   factOwnerID,
		FactID:        factID,
		Page:          page.String,
		Volume:        volume.String,
		SourceQuality: domain.SourceQuality(sourceQuality.String),
		InformantType: domain.InformantType(informantType.String),
		EvidenceType:  domain.EvidenceType(evidenceType.String),
		QuotedText:    quotedText.String,
		EntryDate:     entryDate.String,
		Analysis:      analysis.String,
		TemplateID:    templateID.String,
		FieldsJSON:    fieldsData.String,
		GedcomXref:    gedcomXref.String,
		Restriction:   domain.Restriction(restriction.String),
		Version:       version,
	}
	cit.GedcomExtensions = repository.UnmarshalGedcomExtensions(gedcomExtensions, "citations", id)

	if t, err := parseTimestamp(createdAt); err == nil {
		cit.CreatedAt = t
	}

	return cit, nil
}

func scanCitationRow(rows *sql.Rows) (*repository.CitationReadModel, error) {
	return scanCitation(rows)
}

func scanEvent(row rowScanner) (*repository.EventReadModel, error) {
	var (
		idStr, ownerType, ownerIDStr, factType string
		dateRaw, place                         sql.NullString
		dateSort                               sql.NullString
		placeLat, placeLong                    sql.NullString
		addressJSON, gedcomExtensions          []byte
		description, cause, age                sql.NullString
		researchStatus, notes, typeDetail      sql.NullString
		isNegated, holdsRecordDetail           bool
		version                                int64
		createdAt                              string
	)

	err := row.Scan(&idStr, &ownerType, &ownerIDStr, &factType, &dateRaw, &dateSort,
		&place, &placeLat, &placeLong, &addressJSON, &description, &cause,
		&age, &researchStatus, &isNegated, &notes, &typeDetail, &holdsRecordDetail, &gedcomExtensions, &version, &createdAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan event: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	ownerID, _ := uuid.Parse(ownerIDStr)

	event := &repository.EventReadModel{
		ID:                id,
		OwnerType:         ownerType,
		OwnerID:           ownerID,
		FactType:          domain.FactType(factType),
		DateRaw:           dateRaw.String,
		Place:             place.String,
		Description:       description.String,
		Cause:             cause.String,
		Age:               age.String,
		IsNegated:         isNegated,
		Notes:             notes.String,
		TypeDetail:        typeDetail.String,
		HoldsRecordDetail: holdsRecordDetail,
		GedcomExtensions:  repository.UnmarshalGedcomExtensions(gedcomExtensions, "life_events", id),
		Version:           version,
	}

	if dateSort.Valid {
		if t, err := parseSortDate(dateSort.String, time.RFC3339); err == nil {
			event.DateSort = &t
		}
	}
	if placeLat.Valid {
		s := placeLat.String
		event.PlaceLat = &s
	}
	if placeLong.Valid {
		s := placeLong.String
		event.PlaceLong = &s
	}
	event.Address = repository.UnmarshalAddress(addressJSON, "events", event.ID)
	if researchStatus.Valid {
		event.ResearchStatus = domain.ResearchStatus(researchStatus.String)
	}
	if t, err := parseTimestamp(createdAt); err == nil {
		event.CreatedAt = t
	}

	return event, nil
}

func scanEventRow(rows *sql.Rows) (*repository.EventReadModel, error) {
	return scanEvent(rows)
}

func scanAttribute(row rowScanner) (*repository.AttributeReadModel, error) {
	var (
		idStr, personIDStr, factType string
		value                        string
		dateRaw, place               sql.NullString
		dateSort                     sql.NullString
		placeLat, placeLong          sql.NullString
		notes, typeDetail            sql.NullString
		gedcomExtensions             []byte
		version                      int64
		createdAt                    string
	)

	err := row.Scan(&idStr, &personIDStr, &factType, &value, &dateRaw, &dateSort,
		&place, &placeLat, &placeLong, &notes, &typeDetail, &gedcomExtensions, &version, &createdAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan attribute: %w", err)
	}

	id, _ := uuid.Parse(idStr)
	personID, _ := uuid.Parse(personIDStr)

	attr := &repository.AttributeReadModel{
		ID:         id,
		PersonID:   personID,
		FactType:   domain.FactType(factType),
		Value:      value,
		DateRaw:    dateRaw.String,
		Place:      place.String,
		Notes:      notes.String,
		TypeDetail: typeDetail.String,
		Version:    version,
		// Kept from an import (#1858).
		GedcomExtensions: repository.UnmarshalGedcomExtensions(gedcomExtensions, "attributes", id),
	}

	if dateSort.Valid {
		if t, err := parseSortDate(dateSort.String, time.RFC3339); err == nil {
			attr.DateSort = &t
		}
	}
	if placeLat.Valid {
		s := placeLat.String
		attr.PlaceLat = &s
	}
	if placeLong.Valid {
		s := placeLong.String
		attr.PlaceLong = &s
	}
	if t, err := parseTimestamp(createdAt); err == nil {
		attr.CreatedAt = t
	}

	return attr, nil
}

func scanAttributeRow(rows *sql.Rows) (*repository.AttributeReadModel, error) {
	return scanAttribute(rows)
}

// Media (#759) is branch-scoped for its METADATA only; the file bytes are
// shared. See the blob rule on repository.ReadModelStore: the bytes live on the
// item's origin row (the row MediaCreated wrote), a branch shadow row of a
// mainline item holds NULL bytes, and the byte reads fall back from the winning
// row to the main row. Every media read resolves the overlay over
// mediaSelectCols, which names no byte column, so the ROW_NUMBER window never
// carries a blob and GetMedia and ListMediaForEntity never read one.

const (
	// mediaSelectCols is scanMediaRow's column order (unaliased). It deliberately
	// omits file_data, thumbnail_data and their hashes.
	mediaSelectCols = `id, entity_type, entity_id, title, description, mime_type, media_type,
		filename, file_size, crop_left, crop_top, crop_width, crop_height,
		gedcom_xref, version, created_at, updated_at, files, format, translations, restriction, group_id,
		fact_type, fact_id, citation_id, more_places, profile_photo, external_ids, date_raw`

	// mediaFileFromMain holds when mediaWinnerJoin's winner w stores no file and
	// main's row m does.
	mediaFileFromMain = `(w.file_data IS NULL AND w.content_hash IS NULL
		AND (m.file_data IS NOT NULL OR m.content_hash IS NOT NULL))`

	// mediaWinnerCols is mediaSelectCols qualified by the w alias the byte reads
	// join the winning row under. The content facts come from the row that holds
	// the file, as a branch save racing a file attached on main can leave its
	// shadow with older ones, and a size that is not the file's reads as a
	// missing file (ADR-020 §5).
	mediaWinnerCols = `w.id, w.entity_type, w.entity_id, w.title, w.description,
		CASE WHEN ` + mediaFileFromMain + ` THEN m.mime_type ELSE w.mime_type END, w.media_type,
		CASE WHEN ` + mediaFileFromMain + ` THEN m.filename ELSE w.filename END,
		CASE WHEN ` + mediaFileFromMain + ` THEN m.file_size ELSE w.file_size END, w.crop_left, w.crop_top, w.crop_width, w.crop_height,
		w.gedcom_xref, w.version, w.created_at, w.updated_at, w.files, w.format, w.translations, w.restriction, w.group_id,
		w.fact_type, w.fact_id, w.citation_id, w.more_places, w.profile_photo, w.external_ids, w.date_raw`

	// mediaWinnerJoin resolves the winning row of one media id WITHOUT reading
	// its bytes (o ranks the rows by (id, branch_id) alone), joins it back as w,
	// and joins main's row as m only when the winner is not main's own row, so
	// the byte columns can COALESCE from the winner to main. Bind
	// mediaWinnerArgs.
	mediaWinnerJoin = `FROM (
			SELECT id, branch_id, deleted,
				ROW_NUMBER() OVER (PARTITION BY id ORDER BY (branch_id = ?) DESC) AS rn
			FROM media WHERE id = ? AND branch_id IN (?, ?)
		) o
		JOIN media w ON w.id = o.id AND w.branch_id = o.branch_id
		LEFT JOIN media m ON m.id = o.id AND m.branch_id = ? AND o.branch_id <> ?
		WHERE o.rn = 1 AND o.deleted = 0`

	// mediaHasBytes is the HasContent and HasThumbnail columns of the metadata
	// reads: whether the winning row or main's row (where the shared bytes
	// live) holds file bytes (#1732) and a thumbnail (#903), tested rather than
	// selected. File bytes count only when non-empty, as GET /media/{id}/content
	// decides. A hash counts as the bytes it stands for (ADR-020 §2). It correlates on the overlay alias md and binds
	// mediaHasBytesArgs.
	mediaHasBytes = mediaHasFile + `,
		EXISTS (SELECT 1 FROM media t
		WHERE t.id = md.id AND t.branch_id IN (?, ?) AND (t.thumbnail_data IS NOT NULL OR t.thumbnail_hash IS NOT NULL))`

	// mediaHasFile is mediaHasBytes' HasContent column; it binds (branch, main).
	mediaHasFile = `EXISTS (SELECT 1 FROM media c
		WHERE c.id = md.id AND c.branch_id IN (?, ?) AND (length(c.file_data) > 0 OR c.content_hash IS NOT NULL))`

	// mainGroupsWithFile selects the media groups of which main shows an item
	// that stores a file; it binds main.
	mainGroupsWithFile = `SELECT group_id FROM media
		WHERE branch_id = ? AND deleted = 0 AND group_id IS NOT NULL AND (length(file_data) > 0 OR content_hash IS NOT NULL)`

	// Per-owner media filters; each binds the owner id once.
	personMediaFilter = `entity_type = 'person' AND entity_id = ?`
	familyMediaFilter = `entity_type = 'family' AND entity_id = ?`
	sourceMediaFilter = `entity_type = 'source' AND entity_id = ?`
	// entityMediaFilter backs ListMediaForEntity; it binds (entity type, entity id).
	entityMediaFilter = `entity_type = ? AND entity_id = ?`
	// mediaIDFilter selects one media id; it binds the id.
	mediaIDFilter = `id = ?`
	// mediaGroupFilter backs ListMediaInGroup; it binds the group id.
	mediaGroupFilter = `group_id = ?`
	// groupedMediaFilter selects the items that are in a media group.
	groupedMediaFilter = `group_id IS NOT NULL`
	// profilePhotoFilter backs ListProfilePhotos; it binds the owners' ids as
	// one JSON array (see idSetFilter).
	profilePhotoFilter = `entity_type = 'person' AND profile_photo = 1 AND entity_id IN (SELECT value FROM json_each(?))`

	// mediaLiveShadow holds when a non-main branch still shows the main row m
	// through a live shadow row; it binds main.
	mediaLiveShadow = `EXISTS (SELECT 1 FROM media b WHERE b.id = m.id AND b.branch_id <> ? AND b.deleted = 0)`

	// Main-tombstone collection after a branch-side delete: main rows kept alive
	// only for a shadow the branch has now tombstoned. Binds (main, branch, main).
	gcMainMediaAfterDelete = `
		DELETE FROM media AS m
		WHERE m.branch_id = ? AND m.deleted = 1
		  AND m.id IN (SELECT id FROM media WHERE branch_id = ? AND deleted = 1)
		  AND NOT EXISTS (SELECT 1 FROM media b WHERE b.id = m.id AND b.branch_id <> ? AND b.deleted = 0)`

	// Main-tombstone collection before PurgeBranch drops the branch's rows: main
	// rows kept alive only for this branch's shadows. Binds (main, branch,
	// branch, main).
	gcMainMediaBeforePurge = `
		DELETE FROM media AS m
		WHERE m.branch_id = ? AND m.deleted = 1
		  AND m.id IN (SELECT id FROM media WHERE branch_id = ?)
		  AND NOT EXISTS (SELECT 1 FROM media b WHERE b.id = m.id AND b.branch_id NOT IN (?, ?) AND b.deleted = 0)`
)

// mediaWinnerArgs are the args mediaWinnerJoin binds.
func mediaWinnerArgs(branchID domain.BranchID, id uuid.UUID) []any {
	branch := branchID.String()
	return []any{branch, id.String(), branch, mainBranchID, mainBranchID, mainBranchID}
}

// mediaHasBytesArgs are the args mediaHasBytes binds.
func mediaHasBytesArgs(branchID domain.BranchID) []any {
	branch := branchID.String()
	return []any{branch, mainBranchID, branch, mainBranchID}
}

// GetMedia retrieves media metadata by ID within the branch overlay (ADR-005,
// #759). It never reads the file bytes.
func (s *ReadModelStore) GetMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	sub, args := overlayColsSubquery("media", mediaSelectCols, mediaIDFilter, []any{id.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, "SELECT "+mediaSelectCols+", "+mediaHasBytes+" FROM "+sub+" md",
		append(mediaHasBytesArgs(branchID), args...)...)
	return scanMediaRow(row, false)
}

// GetMediaWithData retrieves the full media record within the branch overlay:
// the winning row's metadata, and the shared bytes, with the content facts that
// describe them, from the winning row else the main row (#759).
func (s *ReadModelStore) GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	// #nosec G202 -- the query is assembled from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, `SELECT `+mediaWinnerCols+`,
			COALESCE(w.file_data, m.file_data), COALESCE(w.thumbnail_data, m.thumbnail_data),
			COALESCE(w.content_hash, m.content_hash), COALESCE(w.thumbnail_hash, m.thumbnail_hash)
		`+mediaWinnerJoin, mediaWinnerArgs(branchID, id)...)
	return scanMediaRow(row, true)
}

// GetMediaThumbnail retrieves just the thumbnail of a media item visible on
// branchID, its bytes or its hash, read from the winning row else the main row
// (#759). It is empty when the item is absent or tombstoned on the branch.
func (s *ReadModelStore) GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (repository.MediaContent, error) {
	var thumbnail repository.MediaContent
	var hash sql.NullString
	// #nosec G202 -- the query is assembled from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(w.thumbnail_data, m.thumbnail_data),
			COALESCE(w.thumbnail_hash, m.thumbnail_hash) `+mediaWinnerJoin,
		mediaWinnerArgs(branchID, id)...).Scan(&thumbnail.Data, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return repository.MediaContent{}, nil
	}
	if err != nil {
		return repository.MediaContent{}, fmt.Errorf("get media thumbnail: %w", err)
	}
	thumbnail.Hash = hash.String
	return thumbnail, nil
}

// ListMediaForEntity returns a paginated list of the media attached to an
// entity as opts.BranchID sees it (ADR-005, #759), newest first. The entity
// filter is decided on each item's winning row, and no byte column is read.
func (s *ReadModelStore) ListMediaForEntity(ctx context.Context, entityType string, entityID uuid.UUID, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	sub, args := overlayColsSubquery("media", mediaSelectCols, entityMediaFilter,
		[]any{entityType, entityID.String()}, opts.BranchID)
	// Private media are excluded in the query (ADR-008 §5).
	where := "WHERE 1 = 1" + privacySQL.Record(opts.Privacy)

	var total int
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" md "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count media: %w", err)
	}

	queryArgs := append(mediaHasBytesArgs(opts.BranchID), args...)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+mediaSelectCols+`, `+mediaHasBytes+`
		FROM `+sub+` md
		`+where+`
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?
	`, append(queryArgs, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query media: %w", err)
	}
	defer rows.Close()

	var items []repository.MediaReadModel
	for rows.Next() {
		m, err := scanMediaRow(rows, false)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, *m)
	}

	return items, total, rows.Err()
}

// ListMediaInGroup returns the media items branchID sees in group groupID
// (#1478). No byte column is read.
func (s *ReadModelStore) ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]repository.MediaReadModel, error) {
	sub, args := overlayColsSubquery("media", mediaSelectCols, mediaGroupFilter, []any{groupID.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+mediaHasBytes+" FROM "+sub+" md",
		append(mediaHasBytesArgs(branchID), args...)...)
	if err != nil {
		return nil, fmt.Errorf("query media group: %w", err)
	}
	defer rows.Close()

	var items []repository.MediaReadModel
	for rows.Next() {
		m, err := scanMediaRow(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, *m)
	}
	return items, rows.Err()
}

// ListProfilePhotos returns the profile photo branchID sees of each of
// personIDs (#1871). No byte column is read.
func (s *ReadModelStore) ListProfilePhotos(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.MediaReadModel, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	strs := make([]string, len(personIDs))
	for i, id := range personIDs {
		strs[i] = id.String()
	}
	idsJSON, err := json.Marshal(strs)
	if err != nil {
		return nil, fmt.Errorf("encode person ids: %w", err)
	}
	sub, args := overlayColsSubquery("media", mediaSelectCols, profilePhotoFilter, []any{string(idsJSON)}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+mediaHasBytes+" FROM "+sub+" md",
		append(mediaHasBytesArgs(branchID), args...)...)
	if err != nil {
		return nil, fmt.Errorf("query profile photos: %w", err)
	}
	defer rows.Close()

	var items []repository.MediaReadModel
	for rows.Next() {
		m, err := scanMediaRow(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return repository.OneProfilePhotoEach(items), nil
}

// ListAllMedia returns every media item branchID sees, newest first, in one
// query (#1480). No byte column is read.
func (s *ReadModelStore) ListAllMedia(ctx context.Context, branchID domain.BranchID) ([]repository.MediaReadModel, error) {
	sub, args := overlayColsSubquery("media", mediaSelectCols, "", nil, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+mediaHasBytes+" FROM "+sub+
		" md ORDER BY created_at DESC, id DESC", append(mediaHasBytesArgs(branchID), args...)...)
	if err != nil {
		return nil, fmt.Errorf("query all media: %w", err)
	}
	defer rows.Close()

	var items []repository.MediaReadModel
	for rows.Next() {
		m, err := scanMediaRow(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, *m)
	}
	return items, rows.Err()
}

// awaitingFileSQL returns the condition, over the overlay alias md, that keeps
// the media items branchID sees that show no stored file, their own or their
// group's in branchID's view or main's (repository.MediaContentHolder), and the
// args it binds.
func awaitingFileSQL(branchID domain.BranchID) (string, []any) {
	groups := "md.group_id NOT IN (" + mainGroupsWithFile + ")"
	args := []any{branchID.String(), mainBranchID, mainBranchID}
	if !branchID.IsMain() {
		sub, subArgs := overlayColsSubquery("media", "id, group_id", groupedMediaFilter, nil, branchID)
		// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		groups += " AND md.group_id NOT IN (SELECT md.group_id FROM " + sub + " md WHERE " + mediaHasFile + ")"
		args = append(append(args, subArgs...), branchID.String(), mainBranchID)
	}
	return "NOT " + mediaHasFile + " AND (md.group_id IS NULL OR (" + groups + "))", args
}

// ListMediaAwaitingFile returns a page of the media items opts.BranchID sees
// that show no stored file, newest first (#1579). No byte column is read.
func (s *ReadModelStore) ListMediaAwaitingFile(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	sub, args := overlayColsSubquery("media", mediaSelectCols, "", nil, opts.BranchID)
	where, whereArgs := awaitingFileSQL(opts.BranchID)
	args = append(args, whereArgs...)

	var total int
	// #nosec G202 -- sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" md WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count media awaiting a file: %w", err)
	}

	queryArgs := append(mediaHasBytesArgs(opts.BranchID), args...)
	// #nosec G202 -- sub and where are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+mediaHasBytes+" FROM "+sub+" md WHERE "+where+
		" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?", append(queryArgs, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query media awaiting a file: %w", err)
	}
	defer rows.Close()

	var items []repository.MediaReadModel
	for rows.Next() {
		m, err := scanMediaRow(rows, false)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, *m)
	}
	return items, total, rows.Err()
}

// SaveMedia saves or updates a media record on the given branch (ADR-005, #759).
// A save always clears any prior tombstone. It enforces the blob rule in the
// statement itself: on a non-main branch, an id that has a main row gets NULL
// bytes whatever the caller passes (the shadow borrows main's), and nil bytes
// never overwrite stored ones; a file saved as a hash replaces the bytes, and
// the reverse, so a row never holds both. A byte-less save on a non-main branch of an id
// that has no row there and none on main (a metadata edit of an item main
// deleted meanwhile) inserts nothing, so it can never leave a shadow with no
// bytes; being one statement, and SQLite serializing writers, that check cannot
// interleave with a concurrent delete. (The COALESCE with the row's own stored
// bytes keeps a pre-#759 database, whose file_data is still NOT NULL, writable
// for a mainline metadata edit.)
func (s *ReadModelStore) SaveMedia(ctx context.Context, branchID domain.BranchID, media *repository.MediaReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	// Serialize JSON fields
	filesJSON, err := domain.MarshalFilesToJSON(media.Files)
	if err != nil {
		return fmt.Errorf("marshal files: %w", err)
	}
	translationsJSON, err := domain.MarshalTranslationsToJSON(media.Translations)
	if err != nil {
		return fmt.Errorf("marshal translations: %w", err)
	}
	placesJSON, err := domain.MarshalPlacesToJSON(media.MorePlaces)
	if err != nil {
		return fmt.Errorf("marshal more places: %w", err)
	}
	externalIDsJSON, err := domain.MarshalExternalIDsToJSON(media.ExternalIDs)
	if err != nil {
		return fmt.Errorf("marshal external ids: %w", err)
	}

	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Numbered parameters: ?1 id, ?2 branch, ?3 main, ?4 file bytes, ?5 thumbnail
	// bytes, then the metadata columns in order, ?32 file hash, ?33 thumbnail
	// hash, ?34 external IDs, ?35 date.
	_, err = tx.ExecContext(ctx, `
		INSERT INTO media (id, branch_id, file_data, thumbnail_data,
						  entity_type, entity_id, title, description, mime_type, media_type,
						  filename, file_size,
						  crop_left, crop_top, crop_width, crop_height,
						  gedcom_xref, version, created_at, updated_at,
						  files, format, translations, restriction, group_id,
						  fact_type, fact_id, citation_id, more_places, profile_photo, deleted,
						  content_hash, thumbnail_hash, external_ids, date_raw)
		SELECT ?1, ?2,
			CASE WHEN ?2 <> ?3 AND EXISTS (SELECT 1 FROM media WHERE id = ?1 AND branch_id = ?3) THEN NULL
				ELSE COALESCE(?4, (SELECT file_data FROM media WHERE id = ?1 AND branch_id = ?2)) END,
			CASE WHEN ?2 <> ?3 AND EXISTS (SELECT 1 FROM media WHERE id = ?1 AND branch_id = ?3) THEN NULL
				ELSE ?5 END,
			?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20, ?21, ?22, ?23, ?24, ?25, ?26, ?27, ?28, ?29, ?30, ?31, 0,
			CASE WHEN ?2 <> ?3 AND EXISTS (SELECT 1 FROM media WHERE id = ?1 AND branch_id = ?3) THEN NULL
				ELSE ?32 END,
			CASE WHEN ?2 <> ?3 AND EXISTS (SELECT 1 FROM media WHERE id = ?1 AND branch_id = ?3) THEN NULL
				ELSE ?33 END,
			?34, ?35
		WHERE NOT (?2 <> ?3 AND ?4 IS NULL AND ?32 IS NULL
			AND NOT EXISTS (SELECT 1 FROM media WHERE id = ?1 AND branch_id IN (?2, ?3)))
		ON CONFLICT(id, branch_id) DO UPDATE SET
			entity_type = excluded.entity_type,
			entity_id = excluded.entity_id,
			title = excluded.title,
			description = excluded.description,
			mime_type = excluded.mime_type,
			media_type = excluded.media_type,
			filename = excluded.filename,
			file_size = excluded.file_size,
			file_data = CASE WHEN excluded.content_hash IS NOT NULL THEN NULL
				ELSE COALESCE(excluded.file_data, media.file_data) END,
			thumbnail_data = CASE WHEN excluded.thumbnail_hash IS NOT NULL THEN NULL
				ELSE COALESCE(excluded.thumbnail_data, media.thumbnail_data) END,
			content_hash = CASE WHEN excluded.file_data IS NOT NULL THEN excluded.content_hash
				ELSE COALESCE(excluded.content_hash, media.content_hash) END,
			thumbnail_hash = CASE WHEN excluded.thumbnail_data IS NOT NULL THEN excluded.thumbnail_hash
				ELSE COALESCE(excluded.thumbnail_hash, media.thumbnail_hash) END,
			crop_left = excluded.crop_left,
			crop_top = excluded.crop_top,
			crop_width = excluded.crop_width,
			crop_height = excluded.crop_height,
			gedcom_xref = excluded.gedcom_xref,
			version = excluded.version,
			updated_at = excluded.updated_at,
			files = excluded.files,
			format = excluded.format,
			translations = excluded.translations,
			restriction = excluded.restriction,
			group_id = excluded.group_id,
			fact_type = excluded.fact_type,
			fact_id = excluded.fact_id,
			citation_id = excluded.citation_id,
			more_places = excluded.more_places,
			profile_photo = excluded.profile_photo,
			external_ids = excluded.external_ids,
			date_raw = excluded.date_raw,
			deleted = 0
	`, media.ID.String(), branchID.String(), mainBranchID,
		nullableBlob(media.FileData), nullableBlob(media.ThumbnailData),
		media.EntityType, media.EntityID.String(), media.Title,
		nullableString(media.Description), media.MimeType, string(media.MediaType),
		media.Filename, media.FileSize,
		nullableInt(media.CropLeft), nullableInt(media.CropTop),
		nullableInt(media.CropWidth), nullableInt(media.CropHeight),
		nullableString(media.GedcomXref), media.Version,
		formatTimestamp(media.CreatedAt), formatTimestamp(media.UpdatedAt),
		nullableBytes(filesJSON), nullableString(media.Format), nullableBytes(translationsJSON),
		string(media.Restriction), nullableUUID(media.GroupID),
		nullableString(string(media.FactType)), nullableUUID(media.FactID), nullableUUID(media.CitationID),
		nullableBytes(placesJSON), media.ProfilePhoto,
		nullableString(media.ContentHash), nullableString(media.ThumbnailHash),
		nullableBytes(externalIDsJSON), nullableString(media.DateRaw))
	if err != nil {
		return fmt.Errorf("save media: %w", err)
	}
	if branchID.IsMain() {
		// A branch upload merged into main: main's row now holds the bytes, so
		// the branch's origin row becomes a shadow and drops its copy (#759).
		if _, err := tx.ExecContext(ctx, releaseBranchMediaBytes, media.ID.String(), mainBranchID); err != nil {
			return fmt.Errorf("release branch media bytes: %w", err)
		}
		if _, err := tx.ExecContext(ctx, syncBranchMediaContent, media.ID.String(), mainBranchID); err != nil {
			return fmt.Errorf("sync branch media content: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit save media: %w", err)
	}
	return nil
}

// mainHoldsFile and mainHoldsThumbnail hold when main's row (?2) of media ?1
// stores the file, or the thumbnail, as bytes or as a hash.
const (
	mainHoldsFile = `EXISTS (SELECT 1 FROM media m WHERE m.id = ?1 AND m.branch_id = ?2
		AND (m.file_data IS NOT NULL OR m.content_hash IS NOT NULL))`
	mainHoldsThumbnail = `EXISTS (SELECT 1 FROM media m WHERE m.id = ?1 AND m.branch_id = ?2
		AND (m.thumbnail_data IS NOT NULL OR m.thumbnail_hash IS NOT NULL))`
)

// releaseBranchMediaBytes clears, on every non-main row of media ?1, the file
// and the thumbnail main's row (?2) now also holds, so an item's bytes are
// stored exactly once (ADR-005, #759).
const releaseBranchMediaBytes = `UPDATE media SET
		file_data = CASE WHEN ` + mainHoldsFile + ` THEN NULL ELSE file_data END,
		content_hash = CASE WHEN ` + mainHoldsFile + ` THEN NULL ELSE content_hash END,
		thumbnail_data = CASE WHEN ` + mainHoldsThumbnail + ` THEN NULL ELSE thumbnail_data END,
		thumbnail_hash = CASE WHEN ` + mainHoldsThumbnail + ` THEN NULL ELSE thumbnail_hash END
	WHERE id = ?1 AND branch_id <> ?2 AND (file_data IS NOT NULL OR thumbnail_data IS NOT NULL
		OR content_hash IS NOT NULL OR thumbnail_hash IS NOT NULL)`

// syncBranchMediaContent copies the content facts (mime type, filename, size)
// of main's row (?2) onto every non-main row of media ?1 while main holds the
// bytes, so a shadow describes the bytes it reads through the main fallback
// even when a file was attached after the shadow was taken (ADR-005, #1504).
const syncBranchMediaContent = `UPDATE media SET
		mime_type = (SELECT m.mime_type FROM media m WHERE m.id = ?1 AND m.branch_id = ?2),
		filename = (SELECT m.filename FROM media m WHERE m.id = ?1 AND m.branch_id = ?2),
		file_size = (SELECT m.file_size FROM media m WHERE m.id = ?1 AND m.branch_id = ?2)
	WHERE id = ?1 AND branch_id <> ?2 AND ` + mainHoldsFile

// DeleteMedia removes a media item on the given branch (ADR-005, #759). On a
// non-main branch it writes a metadata-only tombstone and never touches main's
// row or bytes. On main it is a real removal — unless a branch still shows the
// item through a live shadow row, in which case main's row is kept as a
// tombstone so that shadow keeps its bytes.
func (s *ReadModelStore) DeleteMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := cascadeMedia(ctx, tx, mediaIDFilter, branchID, id); err != nil {
		return fmt.Errorf("delete media: %w", err)
	}
	return tx.Commit()
}

// cascadeMedia removes, on branchID, every media row filter selects for value —
// one id for DeleteMedia, or every item attached to an owner for the manual
// cascade DeletePerson/DeleteFamily/DeleteSource run (media never had a foreign
// key to its owner; #759). Off main each item the branch sees is tombstoned
// (metadata only), then any main tombstone no live shadow needs any more is
// dropped; on main the rows go through deleteMainMedia so a live branch shadow
// keeps its bytes. filter must be a package constant binding value once.
func cascadeMedia(ctx context.Context, tx repository.DBTX, filter string, branchID domain.BranchID, value uuid.UUID) error {
	if branchID.IsMain() {
		return deleteMainMedia(ctx, tx, filter, value)
	}
	sub, args := overlayColsSubquery("media", mediaSelectCols, filter, []any{value.String()}, branchID)
	if err := tombstoneFactRows(ctx, tx, "media", mediaSelectCols, branchID, sub, args); err != nil {
		return fmt.Errorf("tombstone media: %w", err)
	}
	return gcMainMedia(ctx, tx, gcMainMediaAfterDelete, mainBranchID, branchID.String(), mainBranchID)
}

// deleteMainMedia removes the main rows filter selects for value: each is
// hard-deleted, except that one a non-main branch still shows through a live
// shadow row becomes a main tombstone instead, keeping the bytes that shadow
// borrows (#759). filter must be a package constant binding value once.
func deleteMainMedia(ctx context.Context, tx repository.DBTX, filter string, value uuid.UUID) error {
	// #nosec G202 -- filter and mediaLiveShadow are package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := tx.ExecContext(ctx, `UPDATE media AS m SET deleted = 1
		WHERE m.branch_id = ? AND m.deleted = 0 AND `+filter+` AND `+mediaLiveShadow,
		mainBranchID, value.String(), mainBranchID); err != nil {
		return fmt.Errorf("tombstone shared media on main: %w", err)
	}
	// #nosec G202 -- filter and mediaLiveShadow are package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := tx.ExecContext(ctx, `DELETE FROM media AS m
		WHERE m.branch_id = ? AND `+filter+` AND NOT `+mediaLiveShadow,
		mainBranchID, value.String(), mainBranchID); err != nil {
		return fmt.Errorf("delete media on main: %w", err)
	}
	return nil
}

// gcMainMedia drops the main media tombstones that no live branch shadow needs
// any more; stmt is gcMainMediaAfterDelete or gcMainMediaBeforePurge.
func gcMainMedia(ctx context.Context, db sqlExecer, stmt string, args ...any) error {
	if _, err := db.ExecContext(ctx, stmt, args...); err != nil {
		return fmt.Errorf("collect main media tombstones: %w", err)
	}
	return nil
}

// scanMediaRow scans one mediaSelectCols row, followed by the file and
// thumbnail bytes and their hashes when withData is set, else by the mediaHasBytes flags. It
// returns (nil, nil) for sql.ErrNoRows so single-row lookups report absence as
// nil.
func scanMediaRow(row rowScanner, withData bool) (*repository.MediaReadModel, error) {
	var (
		m                             repository.MediaReadModel
		idStr, entityIDStr, mediaType string
		description, gedcomXref       sql.NullString
		cropLeft, cropTop             sql.NullInt64
		cropWidth, cropHeight         sql.NullInt64
		createdAt, updatedAt          string
		filesJSON, translationsJSON   sql.NullString
		format, restriction, groupID  sql.NullString
		factType, factID, citationID  sql.NullString
		placesJSON                    sql.NullString
		externalIDsJSON, dateRaw      sql.NullString
		contentHash, thumbnailHash    sql.NullString
	)

	dest := []any{&idStr, &m.EntityType, &entityIDStr, &m.Title, &description,
		&m.MimeType, &mediaType, &m.Filename, &m.FileSize,
		&cropLeft, &cropTop, &cropWidth, &cropHeight,
		&gedcomXref, &m.Version, &createdAt, &updatedAt,
		&filesJSON, &format, &translationsJSON, &restriction, &groupID,
		&factType, &factID, &citationID, &placesJSON, &m.ProfilePhoto, &externalIDsJSON, &dateRaw}
	if withData {
		dest = append(dest, &m.FileData, &m.ThumbnailData, &contentHash, &thumbnailHash)
	} else {
		dest = append(dest, &m.HasContent, &m.HasThumbnail)
	}

	err := row.Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan media: %w", err)
	}
	if withData {
		m.ContentHash, m.ThumbnailHash = contentHash.String, thumbnailHash.String
		m.HasContent = len(m.FileData) > 0 || m.ContentHash != ""
		m.HasThumbnail = len(m.ThumbnailData) > 0 || m.ThumbnailHash != ""
	}

	if m.ID, err = uuid.Parse(idStr); err != nil {
		return nil, fmt.Errorf("parse media id %q: %w", idStr, err)
	}
	if m.EntityID, err = uuid.Parse(entityIDStr); err != nil {
		return nil, fmt.Errorf("parse media entity id %q: %w", entityIDStr, err)
	}
	if m.GroupID, err = parseNullUUID(groupID); err != nil {
		return nil, fmt.Errorf("parse media group id: %w", err)
	}
	m.FactType = domain.FactType(factType.String)
	if m.FactID, err = parseNullUUID(factID); err != nil {
		return nil, fmt.Errorf("parse media fact id: %w", err)
	}
	if m.CitationID, err = parseNullUUID(citationID); err != nil {
		return nil, fmt.Errorf("parse media citation id: %w", err)
	}

	// Deserialize JSON fields
	if m.Files, err = domain.UnmarshalFilesFromJSON([]byte(filesJSON.String)); err != nil {
		return nil, fmt.Errorf("unmarshal files: %w", err)
	}
	if m.Translations, err = domain.UnmarshalTranslationsFromJSON([]byte(translationsJSON.String)); err != nil {
		return nil, fmt.Errorf("unmarshal translations: %w", err)
	}
	if m.MorePlaces, err = domain.UnmarshalPlacesFromJSON([]byte(placesJSON.String)); err != nil {
		return nil, err
	}

	if m.ExternalIDs, err = domain.UnmarshalExternalIDsFromJSON([]byte(externalIDsJSON.String)); err != nil {
		return nil, err
	}

	m.DateRaw = dateRaw.String
	m.MediaType = domain.MediaType(mediaType)
	m.Description = description.String
	m.GedcomXref = gedcomXref.String
	m.Format = format.String
	m.Restriction = domain.Restriction(restriction.String)
	m.CropLeft = nullIntPtr(cropLeft)
	m.CropTop = nullIntPtr(cropTop)
	m.CropWidth = nullIntPtr(cropWidth)
	m.CropHeight = nullIntPtr(cropHeight)
	if t, err := parseTimestamp(createdAt); err == nil {
		m.CreatedAt = t
	}
	if t, err := parseTimestamp(updatedAt); err == nil {
		m.UpdatedAt = t
	}
	return &m, nil
}

// nullIntPtr converts a nullable integer column to an *int.
func nullIntPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

// GetSurnameIndex returns unique surnames with counts and letter counts within
// the branch overlay (ADR-005 / #756): a branch sees its own shadow rows in place
// of main's and never counts a tombstoned person.
func (s *ReadModelStore) GetSurnameIndex(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.SurnameEntry, []repository.LetterCount, error) {
	overlay, overlayArgs := personOverlaySubquery(branchID, privacy)

	// Get surname counts
	// #nosec G202 -- overlay is one of two constant subquery literals returned by personOverlaySubquery; every value is a bound ? placeholder
	rows, err := s.db.QueryContext(ctx, `
		SELECT surname, COUNT(*) as count
		FROM `+overlay+`
		GROUP BY surname
		ORDER BY surname ASC
	`, overlayArgs...)
	if err != nil {
		return nil, nil, fmt.Errorf("query surname index: %w", err)
	}
	defer rows.Close()

	var surnames []repository.SurnameEntry
	for rows.Next() {
		var entry repository.SurnameEntry
		if err := rows.Scan(&entry.Surname, &entry.Count); err != nil {
			return nil, nil, fmt.Errorf("scan surname entry: %w", err)
		}
		surnames = append(surnames, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	// Get letter counts
	// #nosec G202 -- overlay is one of two constant subquery literals returned by personOverlaySubquery; every value is a bound ? placeholder
	letterRows, err := s.db.QueryContext(ctx, `
		SELECT UPPER(SUBSTR(surname, 1, 1)) as letter, COUNT(DISTINCT surname) as count
		FROM `+overlay+`
		WHERE surname != ''
		GROUP BY UPPER(SUBSTR(surname, 1, 1))
		ORDER BY letter ASC
	`, overlayArgs...)
	if err != nil {
		return nil, nil, fmt.Errorf("query letter counts: %w", err)
	}
	defer letterRows.Close()

	var letterCounts []repository.LetterCount
	for letterRows.Next() {
		var entry repository.LetterCount
		if err := letterRows.Scan(&entry.Letter, &entry.Count); err != nil {
			return nil, nil, fmt.Errorf("scan letter count: %w", err)
		}
		letterCounts = append(letterCounts, entry)
	}

	return surnames, letterCounts, letterRows.Err()
}

// GetSurnamesByLetter returns surnames starting with a specific letter within the
// branch overlay (ADR-005 / #756).
func (s *ReadModelStore) GetSurnamesByLetter(ctx context.Context, branchID domain.BranchID, letter string, privacy repository.Privacy) ([]repository.SurnameEntry, error) {
	overlay, overlayArgs := personOverlaySubquery(branchID, privacy)

	args := append(append([]any{}, overlayArgs...), letter)
	// #nosec G202 -- overlay is one of two constant subquery literals returned by personOverlaySubquery; every value is a bound ? placeholder
	rows, err := s.db.QueryContext(ctx, `
		SELECT surname, COUNT(*) as count
		FROM `+overlay+`
		WHERE UPPER(SUBSTR(surname, 1, 1)) = UPPER(?)
		GROUP BY surname
		ORDER BY surname ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query surnames by letter: %w", err)
	}
	defer rows.Close()

	var surnames []repository.SurnameEntry
	for rows.Next() {
		var entry repository.SurnameEntry
		if err := rows.Scan(&entry.Surname, &entry.Count); err != nil {
			return nil, fmt.Errorf("scan surname entry: %w", err)
		}
		surnames = append(surnames, entry)
	}

	return surnames, rows.Err()
}

// GetPersonsBySurname returns persons with a specific surname within the branch
// overlay carried on opts.BranchID (ADR-005 / #756). Count and page resolve the
// same overlay so they always agree on scope.
func (s *ReadModelStore) GetPersonsBySurname(ctx context.Context, surname string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)

	// Count total
	var total int
	countArgs := append(append([]any{}, overlayArgs...), surname)
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+overlay+" WHERE LOWER(surname) = LOWER(?)", countArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count persons by surname: %w", err)
	}

	queryArgs := append(append([]any{}, overlayArgs...), surname, opts.Limit, opts.Offset)
	// #nosec G202 -- overlay is one of two constant subquery literals returned by personOverlaySubquery; every value is a bound ? placeholder
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, given_name, surname, full_name, gender,
			   birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
			   death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
			   notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
			   restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
			   version, updated_at
		FROM `+overlay+`
		WHERE LOWER(surname) = LOWER(?)
		ORDER BY given_name ASC, id ASC
		LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query persons by surname: %w", err)
	}
	defer rows.Close()

	var persons []repository.PersonReadModel
	for rows.Next() {
		p, err := scanPersonRow(rows)
		if err != nil {
			return nil, 0, err
		}
		persons = append(persons, *p)
	}

	return persons, total, rows.Err()
}

// GetPlaceHierarchy returns the places directly under parent in the
// repository.PlaceTree of the birth and death places within the branch
// overlay (ADR-005, ADR-009 §4), as on every store.
func (s *ReadModelStore) GetPlaceHierarchy(ctx context.Context, branchID domain.BranchID, parent uuid.UUID, privacy repository.Privacy) (*repository.PlaceLevel, error) {
	tree, err := s.placeTree(ctx, branchID, privacy)
	if err != nil {
		return nil, err
	}
	level, _ := tree.Level(parent)
	return &level, nil
}

// placeTree builds the repository.PlaceTree of the birth and death places
// within the branch overlay that privacy shows, in four queries: people are
// counted per distinct pair of birth and death key and spelling, and explicit
// parents, aliases and forms are each loaded whole. The people read the overlay
// (ADR-005 / #756), so a branch sees its own places and tombstoned persons
// contribute none.
func (s *ReadModelStore) placeTree(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) (*repository.PlaceTree, error) {
	overlay, args := personOverlaySubquery(branchID, privacy)
	// #nosec G202 -- overlay is built from package constants; every value is a bound ? placeholder
	rows, err := s.db.QueryContext(ctx, `
		SELECT COALESCE(birth_place_key, ''), COALESCE(birth_place, ''),
			   COALESCE(death_place_key, ''), COALESCE(death_place, ''), COUNT(*)
		FROM `+overlay+`
		WHERE birth_place_key IS NOT NULL OR death_place_key IS NOT NULL
		GROUP BY 1, 2, 3, 4
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query place hierarchy: %w", err)
	}
	defer rows.Close()

	var people []repository.PersonPlaces
	for rows.Next() {
		var p repository.PersonPlaces
		if err := rows.Scan(&p.BirthKey, &p.BirthText, &p.DeathKey, &p.DeathText, &p.Count); err != nil {
			return nil, fmt.Errorf("scan person places: %w", err)
		}
		people = append(people, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	facts, err := s.ListPlaceFacts(ctx, branchID)
	if err != nil {
		return nil, err
	}
	aliases, err := s.ListPlaceAliases(ctx)
	if err != nil {
		return nil, err
	}
	forms, err := s.ListPlaceForms(ctx)
	if err != nil {
		return nil, err
	}
	return repository.BuildPlaceTree(people, facts, repository.PlaceAliasesByKey(aliases), forms), nil
}

// ListPlaces returns the places in use within the branch overlay, built by
// repository.Places from placeUses, as on every store.
func (s *ReadModelStore) ListPlaces(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.PlaceReadModel, error) {
	uses, facts, aliases, err := s.placeUsesAndFacts(ctx, branchID, privacy)
	if err != nil {
		return nil, err
	}
	return repository.Places(uses, facts, aliases, privacy), nil
}

// ListUnmappedPlaces returns the no-coordinates worklist, built by
// repository.UnmappedPlaces from placeUses, as on every store.
func (s *ReadModelStore) ListUnmappedPlaces(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.UnmappedPlace, error) {
	uses, facts, aliases, err := s.placeUsesAndFacts(ctx, branchID, privacy)
	if err != nil {
		return nil, err
	}
	return repository.UnmappedPlaces(uses, facts, aliases), nil
}

// placeUsesAndFacts reads placeUses with the place facts and aliases.
func (s *ReadModelStore) placeUsesAndFacts(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.PlaceUse, []repository.PlaceFactsReadModel, repository.PlaceAliases, error) {
	uses, err := s.placeUses(ctx, branchID, privacy)
	if err != nil {
		return nil, nil, nil, err
	}
	facts, err := s.ListPlaceFacts(ctx, branchID)
	if err != nil {
		return nil, nil, nil, err
	}
	aliases, err := s.ListPlaceAliases(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	return uses, facts, repository.PlaceAliasesByKey(aliases), nil
}

// placeUses counts each place text of the five place-bearing rows the overlay
// and privacy show, per distinct key, spelling and own pair. When privacy
// hides anything, a family's marriage place counts only when the family is
// not private and each partner is a shown person, and a life event or
// attribute only when its owner is shown (ADR-008 §3); otherwise every row
// counts, as the decorator passes everything through.
func (s *ReadModelStore) placeUses(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.PlaceUse, error) {
	persons, args := personOverlaySubquery(branchID, privacy)
	families, familyArgs := familyOverlaySubquery(branchID)
	events, eventArgs := factOverlaySubquery("life_events", "", nil, branchID)
	attributes, attributeArgs := factOverlaySubquery("attributes", "", nil, branchID)
	args = append(append(append(args, familyArgs...), eventArgs...), attributeArgs...)

	shownFamily, shownEventOwner, shownAttributeOwner := "", "", ""
	if !privacy.SeesAll() {
		shownFamily, shownEventOwner, shownAttributeOwner = privacySQL.ShownFamily(privacy), repository.ShownEventOwnerSQL, repository.ShownAttributeOwnerSQL
	}

	// #nosec G202 -- the overlays and conditions are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		WITH shown_persons AS (
			SELECT id, birth_place_key, birth_place, birth_place_lat, birth_place_long,
				death_place_key, death_place, death_place_lat, death_place_long FROM `+persons+`),
		shown_families AS (
			SELECT id, marriage_place_key, marriage_place, marriage_place_lat, marriage_place_long
			FROM `+families+` WHERE 1 = 1`+shownFamily+`),
		uses AS (
			SELECT birth_place_key AS place_key, birth_place AS place, birth_place_lat AS lat, birth_place_long AS long
			FROM shown_persons WHERE birth_place_key IS NOT NULL
			UNION ALL
			SELECT death_place_key, death_place, death_place_lat, death_place_long FROM shown_persons WHERE death_place_key IS NOT NULL
			UNION ALL
			SELECT marriage_place_key, marriage_place, marriage_place_lat, marriage_place_long FROM shown_families WHERE marriage_place_key IS NOT NULL
			UNION ALL
			SELECT place_key, place, place_lat, place_long FROM `+events+` WHERE place_key IS NOT NULL`+shownEventOwner+`
			UNION ALL
			SELECT place_key, place, place_lat, place_long FROM `+attributes+` WHERE place_key IS NOT NULL`+shownAttributeOwner+`
		)
		SELECT place_key, place, lat, long, COUNT(*) FROM uses GROUP BY place_key, place, lat, long
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query places: %w", err)
	}
	defer rows.Close()

	var uses []repository.PlaceUse
	for rows.Next() {
		var u repository.PlaceUse
		var lat, long sql.NullString
		if err := rows.Scan(&u.Key, &u.Text, &lat, &long, &u.Count); err != nil {
			return nil, fmt.Errorf("scan place use: %w", err)
		}
		u.Latitude, u.Longitude = nonEmptyStringPtr(lat), nonEmptyStringPtr(long)
		uses = append(uses, u)
	}
	return uses, rows.Err()
}

// SavePlaceFacts inserts or replaces a place's facts (main-only, PL-005).
func (s *ReadModelStore) SavePlaceFacts(ctx context.Context, facts *repository.PlaceFactsReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO places (id, key, name, parent_key, latitude, longitude, coordinates_origin, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			key = excluded.key,
			name = excluded.name,
			parent_key = excluded.parent_key,
			latitude = excluded.latitude,
			longitude = excluded.longitude,
			coordinates_origin = excluded.coordinates_origin,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, facts.ID.String(), facts.Key, nullableString(facts.Name), nullableString(facts.ParentKey),
		nullableStringPtr(facts.Latitude), nullableStringPtr(facts.Longitude),
		nullableString(repository.MarshalCoordinateOrigin(facts.Origin)),
		facts.Version, formatTimestamp(facts.UpdatedAt))
	if err != nil {
		return fmt.Errorf("save place facts: %w", err)
	}
	return nil
}

// placeFactsColumns are the columns scanPlaceFacts reads, in order.
const placeFactsColumns = `id, key, name, parent_key, latitude, longitude, coordinates_origin, version, updated_at`

// scanPlaceFacts scans one places row.
func scanPlaceFacts(row interface{ Scan(...any) error }) (*repository.PlaceFactsReadModel, error) {
	var id, updatedAt string
	var name, parentKey, lat, long sql.NullString
	var originJSON []byte
	f := &repository.PlaceFactsReadModel{}
	if err := row.Scan(&id, &f.Key, &name, &parentKey, &lat, &long, &originJSON, &f.Version, &updatedAt); err != nil {
		return nil, err
	}
	var err error
	if f.ID, err = uuid.Parse(id); err != nil {
		return nil, fmt.Errorf("parse place id: %w", err)
	}
	f.Name, f.ParentKey = name.String, parentKey.String
	f.Latitude, f.Longitude = nonEmptyStringPtr(lat), nonEmptyStringPtr(long)
	f.Origin = repository.UnmarshalCoordinateOrigin(originJSON, "places", "coordinates_origin", f.ID)
	f.UpdatedAt, _ = parseTimestamp(updatedAt)
	return f, nil
}

// GetPlaceFacts returns the facts of the place with id, or nil.
func (s *ReadModelStore) GetPlaceFacts(ctx context.Context, id uuid.UUID) (*repository.PlaceFactsReadModel, error) {
	f, err := scanPlaceFacts(s.db.QueryRowContext(ctx, `SELECT `+placeFactsColumns+` FROM places WHERE id = ?`, id.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get place facts: %w", err)
	}
	return f, nil
}

// ListPlaceFacts returns the facts of every place that has any, by key; they
// are main's on every branch (PL-005).
func (s *ReadModelStore) ListPlaceFacts(ctx context.Context, _ domain.BranchID) ([]repository.PlaceFactsReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+placeFactsColumns+` FROM places ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("list place facts: %w", err)
	}
	defer rows.Close()
	var facts []repository.PlaceFactsReadModel
	for rows.Next() {
		f, err := scanPlaceFacts(rows)
		if err != nil {
			return nil, fmt.Errorf("scan place facts: %w", err)
		}
		facts = append(facts, *f)
	}
	return facts, rows.Err()
}

// ListPlaceAliases returns every row of place_aliases, by key.
func (s *ReadModelStore) ListPlaceAliases(ctx context.Context) ([]repository.PlaceAliasReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, target_key, resolved_key FROM place_aliases ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("list place aliases: %w", err)
	}
	defer rows.Close()
	var aliases []repository.PlaceAliasReadModel
	for rows.Next() {
		var a repository.PlaceAliasReadModel
		if err := rows.Scan(&a.Key, &a.TargetKey, &a.ResolvedKey); err != nil {
			return nil, fmt.Errorf("scan place alias: %w", err)
		}
		aliases = append(aliases, a)
	}
	return aliases, rows.Err()
}

// ReplacePlaceAliases replaces every row of place_aliases in one transaction
// (main-only, PL-005).
func (s *ReadModelStore) ReplacePlaceAliases(ctx context.Context, aliases []repository.PlaceAliasReadModel) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin replace place aliases: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM place_aliases`); err != nil {
		return fmt.Errorf("clear place aliases: %w", err)
	}
	for _, a := range aliases {
		if _, err := tx.ExecContext(ctx, `INSERT INTO place_aliases (key, target_key, resolved_key) VALUES (?, ?, ?)`,
			a.Key, a.TargetKey, a.ResolvedKey); err != nil {
			return fmt.Errorf("save place alias: %w", err)
		}
	}
	return tx.Commit()
}

// ListPlaceDismissals returns every row of place_dismissals, by key and other
// key.
func (s *ReadModelStore) ListPlaceDismissals(ctx context.Context) ([]repository.PlaceDismissalReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, other_key FROM place_dismissals ORDER BY key, other_key`)
	if err != nil {
		return nil, fmt.Errorf("list place dismissals: %w", err)
	}
	defer rows.Close()
	var dismissals []repository.PlaceDismissalReadModel
	for rows.Next() {
		var d repository.PlaceDismissalReadModel
		if err := rows.Scan(&d.Key, &d.OtherKey); err != nil {
			return nil, fmt.Errorf("scan place dismissal: %w", err)
		}
		dismissals = append(dismissals, d)
	}
	return dismissals, rows.Err()
}

// SavePlaceDismissal adds a row to place_dismissals, leaving one already there
// (main-only, PL-005).
func (s *ReadModelStore) SavePlaceDismissal(ctx context.Context, d repository.PlaceDismissalReadModel) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO place_dismissals (key, other_key) VALUES (?, ?)
		ON CONFLICT (key, other_key) DO NOTHING`, d.Key, d.OtherKey); err != nil {
		return fmt.Errorf("save place dismissal: %w", err)
	}
	return nil
}

// ListGedcomSchemaTags returns every row of gedcom_schema_tags, as a URI by
// tag (main-only, #1852).
func (s *ReadModelStore) ListGedcomSchemaTags(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tag, uri FROM gedcom_schema_tags`)
	if err != nil {
		return nil, fmt.Errorf("list gedcom schema tags: %w", err)
	}
	defer rows.Close()
	tags := make(map[string]string)
	for rows.Next() {
		var tag, uri string
		if err := rows.Scan(&tag, &uri); err != nil {
			return nil, fmt.Errorf("scan gedcom schema tag: %w", err)
		}
		tags[tag] = uri
	}
	return tags, rows.Err()
}

// SaveGedcomSchemaTags upserts each tag's URI in one transaction (main-only,
// #1852).
func (s *ReadModelStore) SaveGedcomSchemaTags(ctx context.Context, tags map[string]string) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin save gedcom schema tags: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for tag, uri := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT INTO gedcom_schema_tags (tag, uri) VALUES (?, ?)
			ON CONFLICT (tag) DO UPDATE SET uri = excluded.uri`, tag, uri); err != nil {
			return fmt.Errorf("save gedcom schema tag %q: %w", tag, err)
		}
	}
	return tx.Commit()
}

// ReplacePlaceForms replaces a place's forms in one transaction (main-only,
// PL-005).
func (s *ReadModelStore) ReplacePlaceForms(ctx context.Context, placeID uuid.UUID, forms []repository.PlaceFormReadModel) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin replace place forms: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM place_forms WHERE place_id = ?`, placeID.String()); err != nil {
		return fmt.Errorf("clear place forms: %w", err)
	}
	for _, f := range forms {
		if _, err := tx.ExecContext(ctx, `INSERT INTO place_forms (place_id, positional_key, form) VALUES (?, ?, ?)`,
			placeID.String(), f.PositionalKey, f.Form); err != nil {
			return fmt.Errorf("save place form: %w", err)
		}
	}
	return tx.Commit()
}

// ListPlaceForms returns every place's forms, keyed by place ID, each place's
// by positional key.
func (s *ReadModelStore) ListPlaceForms(ctx context.Context) (map[uuid.UUID][]repository.PlaceFormReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT place_id, positional_key, form FROM place_forms ORDER BY place_id, positional_key`)
	if err != nil {
		return nil, fmt.Errorf("list place forms: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[uuid.UUID][]repository.PlaceFormReadModel)
	for rows.Next() {
		var (
			idStr string
			f     repository.PlaceFormReadModel
		)
		if err := rows.Scan(&idStr, &f.PositionalKey, &f.Form); err != nil {
			return nil, fmt.Errorf("scan place form: %w", err)
		}
		id, err := uuid.Parse(idStr)
		if err != nil {
			return nil, fmt.Errorf("parse place form place id: %w", err)
		}
		f.PlaceID = id
		out[id] = append(out[id], f)
	}
	return out, rows.Err()
}

// ReplacePlaceExternalIDs replaces a place's external IDs (GEDCOM 7.0 EXID)
// in one transaction (main-only, PL-005).
func (s *ReadModelStore) ReplacePlaceExternalIDs(ctx context.Context, placeID uuid.UUID, ids []repository.PlaceExternalIDReadModel) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin replace place external ids: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM place_external_ids WHERE place_id = ?`, placeID.String()); err != nil {
		return fmt.Errorf("clear place external ids: %w", err)
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO place_external_ids (place_id, sequence, value, type) VALUES (?, ?, ?, ?)`,
			placeID.String(), i, id.Value, id.Type); err != nil {
			return fmt.Errorf("save place external id: %w", err)
		}
	}
	return tx.Commit()
}

// ListPlaceExternalIDs returns every place's external IDs, keyed by place
// ID, in one query.
func (s *ReadModelStore) ListPlaceExternalIDs(ctx context.Context) (map[uuid.UUID][]repository.PlaceExternalIDReadModel, error) {
	return queryExternalIDs(ctx, s.db, "place_external_ids", `
		SELECT place_id, sequence, value, type FROM place_external_ids
		ORDER BY place_id, sequence
	`, nil, func(placeID uuid.UUID, seq int, value, typ string) repository.PlaceExternalIDReadModel {
		return repository.PlaceExternalIDReadModel{PlaceID: placeID, Sequence: seq, Value: value, Type: typ}
	})
}

// placeKeysJSON is a set of place keys as the one JSON-array parameter that
// placeKeyIn unpacks.
func placeKeysJSON(keys []string) (string, error) {
	b, err := json.Marshal(keys)
	return string(b), err
}

// placeKeyIn is the condition that a key column holds one of the keys bound
// as placeKeysJSON. It compares stored keys and computes none (PL-002).
func placeKeyIn(column string) string {
	return column + " IN (SELECT value FROM json_each(?))"
}

// GetPersonsByPlace returns the persons within the branch overlay carried on
// opts.BranchID (ADR-005 / #756) whose birth or death place has one of the
// keys at or beneath the place in the same repository.PlaceTree
// GetPlaceHierarchy reads.
func (s *ReadModelStore) GetPersonsByPlace(ctx context.Context, place uuid.UUID, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	tree, err := s.placeTree(ctx, opts.BranchID, opts.Privacy)
	if err != nil {
		return nil, 0, err
	}
	keys := tree.KeysUnder(place)
	if len(keys) == 0 {
		return nil, 0, nil
	}
	keysJSON, err := placeKeysJSON(keys)
	if err != nil {
		return nil, 0, fmt.Errorf("encode place keys: %w", err)
	}
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)
	where := placeKeyIn("birth_place_key") + " OR " + placeKeyIn("death_place_key")
	whereArgs := []any{keysJSON, keysJSON}

	var total int
	countArgs := append(append([]any{}, overlayArgs...), whereArgs...)
	// #nosec G202 -- overlay and where are built from package constants; every value is a bound ? placeholder
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+overlay+` WHERE `+where, countArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count persons by place: %w", err)
	}

	queryArgs := append(countArgs, opts.Limit, opts.Offset)
	// #nosec G202 -- overlay and where are built from package constants; every value is a bound ? placeholder
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, given_name, surname, full_name, gender,
			   birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
			   death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
			   notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
			   restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
			   version, updated_at
		FROM `+overlay+`
		WHERE `+where+`
		ORDER BY surname ASC, given_name ASC, id ASC
		LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query persons by place: %w", err)
	}
	defer rows.Close()

	var persons []repository.PersonReadModel
	for rows.Next() {
		p, err := scanPersonRow(rows)
		if err != nil {
			return nil, 0, err
		}
		persons = append(persons, *p)
	}

	return persons, total, rows.Err()
}

// GetCemeteryIndex returns burial/cremation places, one per resolved place
// key (repository.CemeteryIndex), with person counts, counted over branchID's overlay of life events (ADR-005, #757). A branch that
// tombstoned a person also tombstoned that person's life events (DeletePerson's
// cascade), so the counts agree with GetPersonsByCemetery on the same scope.
// When privacy protects anyone, the events join the people it shows, so a
// protected owner is not counted (ADR-008).
func (s *ReadModelStore) GetCemeteryIndex(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.CemeteryEntry, error) {
	sub, args := factOverlaySubquery("life_events", "fact_type IN (?, ?)",
		[]any{string(domain.FactPersonBurial), string(domain.FactPersonCremation)}, branchID)
	shownOwners := ""
	if !privacy.SeesAll() {
		overlay, overlayArgs := personOverlaySubquery(branchID, privacy)
		shownOwners = " INNER JOIN " + overlay + " p ON p.id = e.owner_id"
		args = append(args, overlayArgs...)
	}
	// #nosec G202 -- sub and shownOwners are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT e.place_key, e.place, e.owner_id
		FROM `+sub+` e`+shownOwners+`
		WHERE e.place_key IS NOT NULL
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query cemetery index: %w", err)
	}
	defer rows.Close()

	var uses []repository.CemeteryUse
	for rows.Next() {
		var u repository.CemeteryUse
		var owner string
		if err := rows.Scan(&u.Key, &u.Text, &owner); err != nil {
			return nil, fmt.Errorf("scan cemetery use: %w", err)
		}
		if u.OwnerID, err = uuid.Parse(owner); err != nil {
			return nil, fmt.Errorf("parse cemetery owner id: %w", err)
		}
		uses = append(uses, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	aliases, err := s.ListPlaceAliases(ctx)
	if err != nil {
		return nil, err
	}
	return repository.CemeteryIndex(uses, repository.PlaceAliasesByKey(aliases)), nil
}

// GetPersonsByCemetery returns persons with burial/cremation events whose place
// resolves, through place aliases, to the place the given place's key does
// (ADR-009 §3). Both sides of the join resolve through opts.BranchID's overlay
// (ADR-005): the branch-visible life events select the owners, and the persons
// returned are the branch's view of them.
func (s *ReadModelStore) GetPersonsByCemetery(ctx context.Context, place string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	overlay, overlayArgs := personOverlaySubquery(opts.BranchID, opts.Privacy)
	key := repository.PlaceKey(place)
	if key == "" {
		return nil, 0, nil
	}
	aliases, err := s.ListPlaceAliases(ctx)
	if err != nil {
		return nil, 0, err
	}
	keysJSON, err := placeKeysJSON(repository.PlaceAliasesByKey(aliases).KeysOf(key))
	if err != nil {
		return nil, 0, fmt.Errorf("encode place keys: %w", err)
	}
	events, eventArgs := factOverlaySubquery("life_events", "fact_type IN (?, ?) AND "+placeKeyIn("place_key"),
		[]any{string(domain.FactPersonBurial), string(domain.FactPersonCremation), keysJSON}, opts.BranchID)
	joinArgs := append(append([]any{}, overlayArgs...), eventArgs...)

	// Count total distinct persons
	var total int
	// #nosec G202 -- overlay/events are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT p.id)
		FROM `+overlay+` p
		INNER JOIN `+events+` e ON e.owner_id = p.id
	`, joinArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count persons by cemetery: %w", err)
	}

	// #nosec G202 -- overlay/events are built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT p.id, p.given_name, p.surname, p.full_name, p.gender,
			   p.birth_date_raw, p.birth_date_sort, p.birth_place, p.birth_place_lat, p.birth_place_long, p.birth_place_origin,
			   p.death_date_raw, p.death_date_sort, p.death_place, p.death_place_lat, p.death_place_long, p.death_place_origin,
			   p.notes, p.birth_notes, p.death_notes, p.birth_type_detail, p.death_type_detail, p.research_status, p.brick_wall_note, p.brick_wall_since, p.brick_wall_resolved_at,
			   p.restriction, p.living_override, p.death_evidence, p.living_ref_date, p.gedcom_xref, p.reference_numbers, p.uids, p.gedcom_extensions,
			   p.version, p.updated_at
		FROM `+overlay+` p
		INNER JOIN `+events+` e ON e.owner_id = p.id
		ORDER BY p.surname ASC, p.given_name ASC, p.id ASC
		LIMIT ? OFFSET ?
	`, append(joinArgs, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query persons by cemetery: %w", err)
	}
	defer rows.Close()

	var persons []repository.PersonReadModel
	for rows.Next() {
		p, err := scanPersonRow(rows)
		if err != nil {
			return nil, 0, err
		}
		persons = append(persons, *p)
	}

	return persons, total, rows.Err()
}

// GetMapLocations returns aggregated geographic locations from the effective
// birth/death coordinates of persons within the branch overlay (ADR-005,
// ADR-009 §9): each place-bearing leg resolves its stored key through
// place_aliases (ADR-009 §3), joins the places row of the key it resolves to,
// keeps the rows with an own pair or a place pair, and
// repository.MapLocations groups them as on every store.
func (s *ReadModelStore) GetMapLocations(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.MapLocation, error) {
	overlay, overlayArgs := personOverlaySubquery(branchID, privacy)
	var uses []repository.MapUse
	for _, eventType := range []string{"birth", "death"} {
		col := eventType + "_place"
		// #nosec G202 -- overlay is one of two constant subquery literals returned by personOverlaySubquery and col is one of two constants; every value is a bound ? placeholder
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		rows, err := s.db.QueryContext(ctx, `
			SELECT p.id, p.given_name, p.surname, p.`+col+`, COALESCE(pa.resolved_key, p.`+col+`_key, ''),
			       p.`+col+`_lat, p.`+col+`_long, p.`+col+`_origin,
			       p.restriction, p.living_override, p.death_evidence, p.living_ref_date,
			       pl.`+strings.ReplaceAll(placeFactsColumns, ", ", ", pl.")+`
			FROM `+overlay+` p
			LEFT JOIN place_aliases pa ON pa.key = p.`+col+`_key
			LEFT JOIN places pl ON pl.key = COALESCE(pa.resolved_key, p.`+col+`_key)
			WHERE (p.`+col+`_lat IS NOT NULL AND p.`+col+`_long IS NOT NULL AND p.`+col+`_lat != '' AND p.`+col+`_long != '')
			   OR (pl.latitude IS NOT NULL AND pl.longitude IS NOT NULL)
			ORDER BY p.`+col+` ASC, p.id ASC
		`, overlayArgs...)
		if err != nil {
			return nil, fmt.Errorf("query %s map locations: %w", eventType, err)
		}
		for rows.Next() {
			use, ok, err := scanMapUse(rows)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan %s map location: %w", eventType, err)
			}
			if ok {
				use.EventType = eventType
				uses = append(uses, use)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return repository.MapLocations(uses), nil
}

// scanMapUse scans one GetMapLocations row: the person, the place text and
// key, the record's own pair and origin, then the joined places row (all NULL
// when the place has no facts). ok is false, with a nil error, when the row's
// id is not a UUID and the row should be skipped.
func scanMapUse(rows *sql.Rows) (use repository.MapUse, ok bool, err error) {
	var idStr, givenName, surname string
	var lat, long sql.NullString
	var originJSON []byte
	var restriction, livingOverride, livingRefDate sql.NullString
	var deathEvidence bool
	var placeID, placeKey, placeName, placeParent, placeLat, placeLong, placeUpdated sql.NullString
	var placeOrigin []byte
	var placeVersion sql.NullInt64
	if err := rows.Scan(&idStr, &givenName, &surname, &use.Text, &use.Key, &lat, &long, &originJSON,
		&restriction, &livingOverride, &deathEvidence, &livingRefDate,
		&placeID, &placeKey, &placeName, &placeParent, &placeLat, &placeLong, &placeOrigin, &placeVersion, &placeUpdated); err != nil {
		return repository.MapUse{}, false, err
	}
	personID, err := uuid.Parse(idStr)
	if err != nil {
		return repository.MapUse{}, false, nil
	}
	use.Latitude, use.Longitude = nonEmptyStringPtr(lat), nonEmptyStringPtr(long)
	use.Origin = repository.UnmarshalCoordinateOrigin(originJSON, "persons", "place_origin", personID)
	if placeID.Valid {
		id, _ := uuid.Parse(placeID.String)
		use.Place = &repository.PlaceFactsReadModel{
			ID: id, Key: placeKey.String, Name: placeName.String, ParentKey: placeParent.String,
			Latitude: nonEmptyStringPtr(placeLat), Longitude: nonEmptyStringPtr(placeLong),
			Origin:  repository.UnmarshalCoordinateOrigin(placeOrigin, "places", "coordinates_origin", id),
			Version: placeVersion.Int64,
		}
	}
	// A malformed date reads as none, as in scanPerson; the writer always
	// stores formatSortDate's form.
	refDate, _ := parseNullableSortDate(livingRefDate)
	use.Person = repository.MapPerson{
		ID: personID, GivenName: givenName, Surname: surname,
		Restriction: domain.Restriction(restriction.String),
		LivingFacts: domain.LivingFacts{
			Override:      domain.LivingOverride(livingOverride.String),
			DeathEvidence: deathEvidence,
			ReferenceDate: refDate,
		},
	}
	return use, true, nil
}

// Brick walls are event-sourced (#802): BrickWallSet and BrickWallResolved are
// projected onto the person's row through SavePerson, so the only brick-wall method
// here is the read. Only main writes them so far (branch-scoping them is follow-up
// under #676), so GetBrickWalls is MAIN-ONLY and says so with an explicit branch_id
// predicate: without it, it would list shadows and tombstones as extra people (BR-003).

// GetBrickWalls returns persons with brick wall status (main only).
func (s *ReadModelStore) GetBrickWalls(ctx context.Context, includeResolved bool, privacy repository.Privacy) ([]repository.BrickWallEntry, error) {
	// Protected people are excluded in the query (ADR-008 §5).
	// #nosec G202 -- the privacy condition is built from package constants and a server-computed date, not user input
	query := `
		SELECT id, full_name, brick_wall_note, brick_wall_since, brick_wall_resolved_at
		FROM persons
		WHERE branch_id = ? AND deleted = 0
		  AND brick_wall_since IS NOT NULL AND brick_wall_since != ''` + privacySQL.Person(privacy)
	if !includeResolved {
		query += ` AND (brick_wall_resolved_at IS NULL OR brick_wall_resolved_at = '')`
	}
	query += ` ORDER BY brick_wall_since DESC`

	rows, err := s.db.QueryContext(ctx, query, mainBranchID)
	if err != nil {
		return nil, fmt.Errorf("query brick walls: %w", err)
	}
	defer rows.Close()

	var entries []repository.BrickWallEntry
	for rows.Next() {
		var (
			idStr, fullName string
			note            sql.NullString
			sinceStr        string
			resolvedAtStr   sql.NullString
		)
		if err := rows.Scan(&idStr, &fullName, &note, &sinceStr, &resolvedAtStr); err != nil {
			return nil, fmt.Errorf("scan brick wall: %w", err)
		}
		id, _ := uuid.Parse(idStr)
		since, _ := parseTimestamp(sinceStr)
		entry := repository.BrickWallEntry{
			PersonID:   id,
			PersonName: fullName,
			Note:       note.String,
			Since:      since,
		}
		if resolvedAtStr.Valid && resolvedAtStr.String != "" {
			if t, err := parseTimestamp(resolvedAtStr.String); err == nil {
				entry.ResolvedAt = &t
			}
		}
		entries = append(entries, entry)
	}

	return entries, rows.Err()
}

// scanNote scans one noteSelectCols row. It returns (nil, nil) for
// sql.ErrNoRows so single-row lookups report absence as nil.
func scanNote(row rowScanner) (*repository.NoteReadModel, error) {
	var note repository.NoteReadModel
	var idStr string
	var mime, language, translations, gedcomXref, restriction sql.NullString
	var updatedAtStr string

	err := row.Scan(
		&idStr,
		&note.Text,
		&mime,
		&language,
		&translations,
		&gedcomXref,
		&note.Version,
		&updatedAtStr,
		&restriction,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan note: %w", err)
	}

	if note.ID, err = uuid.Parse(idStr); err != nil {
		return nil, fmt.Errorf("parse note id: %w", err)
	}
	note.MIME = mime.String
	note.Language = language.String
	note.Translations = repository.UnmarshalNoteTranslations(translations.String)
	note.GedcomXref = gedcomXref.String
	note.Restriction = domain.Restriction(restriction.String)
	if t, err := parseTimestamp(updatedAtStr); err == nil {
		note.UpdatedAt = t
	}
	return &note, nil
}

// GetNote retrieves a note by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.NoteReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("notes", noteSelectCols), factGetArgs(branchID, id)...)
	return scanNote(row)
}

// ListNotes returns a paginated list of the notes visible on opts.BranchID
// (ADR-005, #758).
func (s *ReadModelStore) ListNotes(ctx context.Context, opts repository.ListOptions) ([]repository.NoteReadModel, int, error) {
	sub, args := factOverlaySubquery("notes", "", nil, opts.BranchID)

	var total int
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" n", args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count notes: %w", err)
	}

	// Build order clause
	orderDir := "DESC"
	if opts.Order == "asc" {
		orderDir = "ASC"
	}

	// #nosec G201 G202 -- orderDir is one of two literals chosen above; sub is built from package constants
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+noteSelectCols+`
		FROM %s n
		ORDER BY updated_at %s, id %s
		LIMIT ? OFFSET ?
	`, sub, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query notes: %w", err)
	}
	defer rows.Close()

	var notes []repository.NoteReadModel
	for rows.Next() {
		note, err := scanNote(rows)
		if err != nil {
			return nil, 0, err
		}
		notes = append(notes, *note)
	}

	return notes, total, rows.Err()
}

// SaveNote saves or updates a note on the given branch (ADR-005, #758). A save
// always clears any prior tombstone.
func (s *ReadModelStore) SaveNote(ctx context.Context, branchID domain.BranchID, note *repository.NoteReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	var gedcomXref any
	if note.GedcomXref != "" {
		gedcomXref = note.GedcomXref
	}
	var mime any
	if note.MIME != "" {
		mime = note.MIME
	}
	var language any
	if note.Language != "" {
		language = note.Language
	}
	var translations any
	if len(note.Translations) > 0 {
		translations = repository.MarshalNoteTranslations(note.Translations)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notes (id, branch_id, text, mime, language, translations, gedcom_xref, version, updated_at, restriction, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			text = excluded.text,
			mime = excluded.mime,
			language = excluded.language,
			translations = excluded.translations,
			gedcom_xref = excluded.gedcom_xref,
			version = excluded.version,
			updated_at = excluded.updated_at,
			restriction = excluded.restriction,
			deleted = 0
	`, note.ID.String(), branchID.String(), note.Text, mime, language, translations, gedcomXref, note.Version, note.UpdatedAt.Format(time.RFC3339),
		string(note.Restriction))
	if err != nil {
		return fmt.Errorf("save note: %w", err)
	}
	return nil
}

// DeleteNote removes a note (ADR-005, #758): a real removal on main, a tombstone
// on a non-main branch.
func (s *ReadModelStore) DeleteNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "notes", noteSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete note: %w", err)
	}
	return nil
}

// GetSubmitter retrieves a submitter by ID.
func (s *ReadModelStore) GetSubmitter(ctx context.Context, id uuid.UUID) (*repository.SubmitterReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, address, phone, email, language, media_id, gedcom_xref, version, updated_at
		FROM submitters WHERE id = ?
	`, id.String())

	var submitter repository.SubmitterReadModel
	var idStr string
	var addressJSON, phoneJSON, emailJSON []byte
	var gedcomXref sql.NullString
	var mediaID sql.NullString
	var language sql.NullString
	var updatedAtStr string

	err := row.Scan(
		&idStr,
		&submitter.Name,
		&addressJSON,
		&phoneJSON,
		&emailJSON,
		&language,
		&mediaID,
		&gedcomXref,
		&submitter.Version,
		&updatedAtStr,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan submitter: %w", err)
	}

	submitter.ID, _ = uuid.Parse(idStr)
	if gedcomXref.Valid {
		submitter.GedcomXref = gedcomXref.String
	}
	if language.Valid {
		submitter.Language = language.String
	}
	if mediaID.Valid {
		if id, err := uuid.Parse(mediaID.String); err == nil {
			submitter.MediaID = &id
		}
	}
	submitter.Address = repository.UnmarshalAddress(addressJSON, "submitters", submitter.ID)
	submitter.Phone = repository.UnmarshalStrings(phoneJSON, "submitters", "phone", submitter.ID)
	submitter.Email = repository.UnmarshalStrings(emailJSON, "submitters", "email", submitter.ID)
	if t, err := parseTimestamp(updatedAtStr); err == nil {
		submitter.UpdatedAt = t
	}

	return &submitter, nil
}

// ListSubmitters returns a paginated list of submitters.
func (s *ReadModelStore) ListSubmitters(ctx context.Context, opts repository.ListOptions) ([]repository.SubmitterReadModel, int, error) {
	// Count total
	var total int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM submitters").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count submitters: %w", err)
	}

	// Build order clause
	orderColumn := "updated_at"
	if opts.Sort == "name" {
		orderColumn = "name"
	}
	orderDir := "DESC"
	if opts.Order == "asc" {
		orderDir = "ASC"
	}

	// #nosec G201 -- orderColumn and orderDir are validated via switch/if above, not user input
	query := fmt.Sprintf(`
		SELECT id, name, address, phone, email, language, media_id, gedcom_xref, version, updated_at
		FROM submitters
		ORDER BY %s %s, id %s
		LIMIT ? OFFSET ?
	`, orderColumn, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, opts.Limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query submitters: %w", err)
	}
	defer rows.Close()

	var submitters []repository.SubmitterReadModel
	for rows.Next() {
		var submitter repository.SubmitterReadModel
		var idStr string
		var addressJSON, phoneJSON, emailJSON []byte
		var gedcomXref sql.NullString
		var mediaID sql.NullString
		var language sql.NullString
		var updatedAtStr string

		if err := rows.Scan(
			&idStr,
			&submitter.Name,
			&addressJSON,
			&phoneJSON,
			&emailJSON,
			&language,
			&mediaID,
			&gedcomXref,
			&submitter.Version,
			&updatedAtStr,
		); err != nil {
			return nil, 0, fmt.Errorf("scan submitter: %w", err)
		}

		submitter.ID, _ = uuid.Parse(idStr)
		if gedcomXref.Valid {
			submitter.GedcomXref = gedcomXref.String
		}
		if language.Valid {
			submitter.Language = language.String
		}
		if mediaID.Valid {
			if id, err := uuid.Parse(mediaID.String); err == nil {
				submitter.MediaID = &id
			}
		}
		submitter.Address = repository.UnmarshalAddress(addressJSON, "submitters", submitter.ID)
		submitter.Phone = repository.UnmarshalStrings(phoneJSON, "submitters", "phone", submitter.ID)
		submitter.Email = repository.UnmarshalStrings(emailJSON, "submitters", "email", submitter.ID)
		if t, err := parseTimestamp(updatedAtStr); err == nil {
			submitter.UpdatedAt = t
		}
		submitters = append(submitters, submitter)
	}

	return submitters, total, rows.Err()
}

// SaveSubmitter saves or updates a submitter.
func (s *ReadModelStore) SaveSubmitter(ctx context.Context, submitter *repository.SubmitterReadModel) error {
	var addressJSON, phoneJSON, emailJSON []byte
	var err error

	if submitter.Address != nil {
		addressJSON, err = json.Marshal(submitter.Address)
		if err != nil {
			return fmt.Errorf("marshal address: %w", err)
		}
	}
	if len(submitter.Phone) > 0 {
		phoneJSON, err = json.Marshal(submitter.Phone)
		if err != nil {
			return fmt.Errorf("marshal phone: %w", err)
		}
	}
	if len(submitter.Email) > 0 {
		emailJSON, err = json.Marshal(submitter.Email)
		if err != nil {
			return fmt.Errorf("marshal email: %w", err)
		}
	}

	var mediaID any
	if submitter.MediaID != nil {
		mediaID = submitter.MediaID.String()
	}
	var language any
	if submitter.Language != "" {
		language = submitter.Language
	}
	var gedcomXref any
	if submitter.GedcomXref != "" {
		gedcomXref = submitter.GedcomXref
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO submitters (id, name, address, phone, email, language, media_id, gedcom_xref, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			address = excluded.address,
			phone = excluded.phone,
			email = excluded.email,
			language = excluded.language,
			media_id = excluded.media_id,
			gedcom_xref = excluded.gedcom_xref,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, submitter.ID.String(), submitter.Name, addressJSON, phoneJSON, emailJSON,
		language, mediaID, gedcomXref, submitter.Version, submitter.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save submitter: %w", err)
	}
	return nil
}

// DeleteSubmitter deletes a submitter by ID.
func (s *ReadModelStore) DeleteSubmitter(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM submitters WHERE id = ?", id.String())
	if err != nil {
		return fmt.Errorf("delete submitter: %w", err)
	}
	return nil
}

// GetRepository retrieves a repository by ID.
func (s *ReadModelStore) GetRepository(ctx context.Context, id uuid.UUID) (*repository.RepositoryReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, address, notes, gedcom_xref, version, updated_at
		FROM repositories WHERE id = ?
	`, id.String())

	var repo repository.RepositoryReadModel
	var idStr string
	var addressJSON []byte
	var notes, gedcomXref sql.NullString
	var updatedAtStr string

	err := row.Scan(
		&idStr,
		&repo.Name,
		&addressJSON,
		&notes,
		&gedcomXref,
		&repo.Version,
		&updatedAtStr,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan repository: %w", err)
	}

	repo.ID, _ = uuid.Parse(idStr)
	if notes.Valid {
		repo.Notes = notes.String
	}
	if gedcomXref.Valid {
		repo.GedcomXref = gedcomXref.String
	}
	repo.Address = repository.UnmarshalAddress(addressJSON, "repositories", repo.ID)
	if t, err := parseTimestamp(updatedAtStr); err == nil {
		repo.UpdatedAt = t
	}

	return &repo, nil
}

// ListRepositories returns a paginated list of repositories.
func (s *ReadModelStore) ListRepositories(ctx context.Context, opts repository.ListOptions) ([]repository.RepositoryReadModel, int, error) {
	// Count total
	var total int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM repositories").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count repositories: %w", err)
	}

	// Build order clause
	orderColumn := "updated_at"
	if opts.Sort == "name" {
		orderColumn = "name"
	}
	orderDir := "DESC"
	if opts.Order == "asc" {
		orderDir = "ASC"
	}

	// #nosec G201 -- orderColumn and orderDir are validated via switch/if above, not user input
	// id is a stable tie-breaker so LIMIT/OFFSET pagination is deterministic when sort keys collide.
	query := fmt.Sprintf(`
		SELECT id, name, address, notes, gedcom_xref, version, updated_at
		FROM repositories
		ORDER BY %s %s, id %s
		LIMIT ? OFFSET ?
	`, orderColumn, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, opts.Limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query repositories: %w", err)
	}
	defer rows.Close()

	var repositories []repository.RepositoryReadModel
	for rows.Next() {
		var repo repository.RepositoryReadModel
		var idStr string
		var addressJSON []byte
		var notes, gedcomXref sql.NullString
		var updatedAtStr string

		if err := rows.Scan(
			&idStr,
			&repo.Name,
			&addressJSON,
			&notes,
			&gedcomXref,
			&repo.Version,
			&updatedAtStr,
		); err != nil {
			return nil, 0, fmt.Errorf("scan repository: %w", err)
		}

		repo.ID, _ = uuid.Parse(idStr)
		if notes.Valid {
			repo.Notes = notes.String
		}
		if gedcomXref.Valid {
			repo.GedcomXref = gedcomXref.String
		}
		repo.Address = repository.UnmarshalAddress(addressJSON, "repositories", repo.ID)
		if t, err := parseTimestamp(updatedAtStr); err == nil {
			repo.UpdatedAt = t
		}
		repositories = append(repositories, repo)
	}

	return repositories, total, rows.Err()
}

// SaveRepository saves or updates a repository.
func (s *ReadModelStore) SaveRepository(ctx context.Context, repo *repository.RepositoryReadModel) error {
	var addressJSON []byte
	var err error

	if repo.Address != nil {
		addressJSON, err = json.Marshal(repo.Address)
		if err != nil {
			return fmt.Errorf("marshal address: %w", err)
		}
	}

	var notes any
	if repo.Notes != "" {
		notes = repo.Notes
	}
	var gedcomXref any
	if repo.GedcomXref != "" {
		gedcomXref = repo.GedcomXref
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO repositories (id, name, address, notes, gedcom_xref, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			address = excluded.address,
			notes = excluded.notes,
			gedcom_xref = excluded.gedcom_xref,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, repo.ID.String(), repo.Name, addressJSON, notes, gedcomXref,
		repo.Version, repo.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save repository: %w", err)
	}
	return nil
}

// DeleteRepository deletes a repository by ID.
func (s *ReadModelStore) DeleteRepository(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM repositories WHERE id = ?", id.String())
	if err != nil {
		return fmt.Errorf("delete repository: %w", err)
	}
	return nil
}

// scanAssociation scans one associationSelectCols row. It returns (nil, nil) for
// sql.ErrNoRows so single-row lookups report absence as nil.
func scanAssociation(row rowScanner) (*repository.AssociationReadModel, error) {
	var assoc repository.AssociationReadModel
	var idStr, associateIDStr string
	var personIDStr, personName, familyID, factType, factID, associateName, phrase, notes sql.NullString
	var noteIDsJSON sql.NullString
	var gedcomXref sql.NullString
	var updatedAtStr string
	err := row.Scan(
		&idStr,
		&personIDStr,
		&personName,
		&familyID,
		&factType,
		&factID,
		&associateIDStr,
		&associateName,
		&assoc.Role,
		&phrase,
		&notes,
		&noteIDsJSON,
		&gedcomXref,
		&assoc.Version,
		&updatedAtStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan association: %w", err)
	}
	if assoc.ID, err = uuid.Parse(idStr); err != nil {
		return nil, fmt.Errorf("parse association id: %w", err)
	}
	if personIDStr.Valid {
		if assoc.PersonID, err = uuid.Parse(personIDStr.String); err != nil {
			return nil, fmt.Errorf("parse association person_id: %w", err)
		}
	}
	if assoc.FamilyID, err = parseNullUUID(familyID); err != nil {
		return nil, fmt.Errorf("parse association family_id: %w", err)
	}
	if assoc.FactID, err = parseNullUUID(factID); err != nil {
		return nil, fmt.Errorf("parse association fact_id: %w", err)
	}
	assoc.FactType = domain.FactType(factType.String)
	if assoc.AssociateID, err = uuid.Parse(associateIDStr); err != nil {
		return nil, fmt.Errorf("parse association associate_id: %w", err)
	}
	assoc.PersonName = personName.String
	assoc.AssociateName = associateName.String
	assoc.Phrase = phrase.String
	assoc.Notes = notes.String
	assoc.GedcomXref = gedcomXref.String
	if noteIDsJSON.Valid && noteIDsJSON.String != "" {
		if err := json.Unmarshal([]byte(noteIDsJSON.String), &assoc.NoteIDs); err != nil {
			return nil, fmt.Errorf("decode association note_ids: %w", err)
		}
	}
	if t, err := parseTimestamp(updatedAtStr); err == nil {
		assoc.UpdatedAt = t
	}
	return &assoc, nil
}

// scanAssociations drains rows of associationSelectCols.
func scanAssociations(rows *sql.Rows) ([]repository.AssociationReadModel, error) {
	defer rows.Close()
	var associations []repository.AssociationReadModel
	for rows.Next() {
		assoc, err := scanAssociation(rows)
		if err != nil {
			return nil, err
		}
		associations = append(associations, *assoc)
	}
	return associations, rows.Err()
}

// GetAssociation retrieves an association by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.AssociationReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("associations", associationSelectCols), factGetArgs(branchID, id)...)
	return scanAssociation(row)
}

// ListAssociations returns a paginated list of the associations visible on
// opts.BranchID (ADR-005).
func (s *ReadModelStore) ListAssociations(ctx context.Context, opts repository.ListOptions) ([]repository.AssociationReadModel, int, error) {
	sub, args := factOverlaySubquery("associations", "", nil, opts.BranchID)

	var total int
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" a", args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count associations: %w", err)
	}

	// Build order clause
	orderColumn := "updated_at"
	if opts.Sort == "role" {
		orderColumn = "role"
	}
	orderDir := "DESC"
	if opts.Order == "asc" {
		orderDir = "ASC"
	}

	// #nosec G201 G202 -- orderColumn and orderDir are validated via switch/if above; sub is internal
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+associationSelectCols+`
		FROM %s a
		ORDER BY %s %s, id ASC
		LIMIT ? OFFSET ?
	`, sub, orderColumn, orderDir)

	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query associations: %w", err)
	}
	associations, err := scanAssociations(rows)
	if err != nil {
		return nil, 0, err
	}
	return associations, total, nil
}

// ListAssociationsForPerson returns all associations visible on branchID in
// which the person is either the subject or the associate.
func (s *ReadModelStore) ListAssociationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.AssociationReadModel, error) {
	sub, args := factOverlaySubquery("associations", personAssociationFilter,
		[]any{personID.String(), personID.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+associationSelectCols+` FROM `+sub+` a
		ORDER BY role, updated_at DESC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query associations for person: %w", err)
	}
	return scanAssociations(rows)
}

// ListAssociationsForFamily returns the associations visible on branchID that
// the family owns (#1981).
func (s *ReadModelStore) ListAssociationsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.AssociationReadModel, error) {
	sub, args := factOverlaySubquery("associations", familyAssociationFilter, []any{familyID.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+associationSelectCols+` FROM `+sub+` a
		ORDER BY role, updated_at DESC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query associations for family: %w", err)
	}
	return scanAssociations(rows)
}

// SaveAssociation saves or updates an association on the given branch
// (ADR-005). A save always clears any prior tombstone.
func (s *ReadModelStore) SaveAssociation(ctx context.Context, branchID domain.BranchID, assoc *repository.AssociationReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}

	var noteIDsJSON any
	if len(assoc.NoteIDs) > 0 {
		jsonBytes, err := json.Marshal(assoc.NoteIDs)
		if err != nil {
			return fmt.Errorf("marshal note_ids: %w", err)
		}
		noteIDsJSON = string(jsonBytes)
	}

	var personName, associateName, phrase, notes, gedcomXref any
	if assoc.PersonName != "" {
		personName = assoc.PersonName
	}
	if assoc.AssociateName != "" {
		associateName = assoc.AssociateName
	}
	if assoc.Phrase != "" {
		phrase = assoc.Phrase
	}
	if assoc.Notes != "" {
		notes = assoc.Notes
	}
	if assoc.GedcomXref != "" {
		gedcomXref = assoc.GedcomXref
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO associations (id, branch_id, person_id, person_name, associate_id, associate_name,
		                         role, phrase, notes, note_ids, gedcom_xref, version, updated_at,
		                         family_id, fact_type, fact_id, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			person_id = excluded.person_id,
			person_name = excluded.person_name,
			family_id = excluded.family_id,
			fact_type = excluded.fact_type,
			fact_id = excluded.fact_id,
			associate_id = excluded.associate_id,
			associate_name = excluded.associate_name,
			role = excluded.role,
			phrase = excluded.phrase,
			notes = excluded.notes,
			note_ids = excluded.note_ids,
			gedcom_xref = excluded.gedcom_xref,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, assoc.ID.String(), branchID.String(), nullableID(assoc.PersonID), personName, assoc.AssociateID.String(), associateName,
		assoc.Role, phrase, notes, noteIDsJSON, gedcomXref, assoc.Version, assoc.UpdatedAt.Format(time.RFC3339),
		nullableUUID(assoc.FamilyID), nullableString(string(assoc.FactType)), nullableUUID(assoc.FactID))
	if err != nil {
		return fmt.Errorf("save association: %w", err)
	}
	return nil
}

// DeleteAssociation removes an association (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "associations", associationSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete association: %w", err)
	}
	return nil
}

// ldsOrdinanceSelectCols is scanLDSOrdinance's column order.
const ldsOrdinanceSelectCols = `id, type, type_label, person_id, person_name, family_id, parent_family_id,
		       date_raw, date_sort, place, place_lat, place_long, temple, status, status_date, status_time, notes, version, updated_at`

// scanLDSOrdinance scans one lds_ordinances row selected as
// ldsOrdinanceSelectCols.
func scanLDSOrdinance(row rowScanner) (repository.LDSOrdinanceReadModel, error) {
	var ordinance repository.LDSOrdinanceReadModel
	var idStr string
	var personID, familyID, parentFamilyID sql.NullString
	var personName, dateRaw, place, placeLat, placeLong, temple, status, statusDate, statusTime, notes sql.NullString
	var dateSort sql.NullString
	var updatedAtStr string
	if err := row.Scan(
		&idStr,
		&ordinance.Type,
		&ordinance.TypeLabel,
		&personID,
		&personName,
		&familyID,
		&parentFamilyID,
		&dateRaw,
		&dateSort,
		&place,
		&placeLat,
		&placeLong,
		&temple,
		&status,
		&statusDate,
		&statusTime,
		&notes,
		&ordinance.Version,
		&updatedAtStr,
	); err != nil {
		return ordinance, err
	}

	ordinance.ID, _ = uuid.Parse(idStr)
	for _, ref := range []struct {
		col sql.NullString
		dst **uuid.UUID
	}{{personID, &ordinance.PersonID}, {familyID, &ordinance.FamilyID}, {parentFamilyID, &ordinance.ParentFamilyID}} {
		if ref.col.Valid {
			id, _ := uuid.Parse(ref.col.String)
			*ref.dst = &id
		}
	}
	ordinance.PersonName = personName.String
	ordinance.DateRaw = dateRaw.String
	if dateSort.Valid {
		if t, err := parseSortDate(dateSort.String, time.RFC3339); err == nil {
			ordinance.DateSort = &t
		}
	}
	ordinance.Place = place.String
	ordinance.PlaceLat = nonEmptyStringPtr(placeLat)
	ordinance.PlaceLong = nonEmptyStringPtr(placeLong)
	ordinance.Temple = temple.String
	ordinance.Status = status.String
	ordinance.StatusDate = statusDate.String
	ordinance.StatusTime = statusTime.String
	ordinance.Notes = notes.String
	if t, err := parseTimestamp(updatedAtStr); err == nil {
		ordinance.UpdatedAt = t
	}
	return ordinance, nil
}

// scanLDSOrdinances scans every row of rows with scanLDSOrdinance.
func scanLDSOrdinances(rows *sql.Rows) ([]repository.LDSOrdinanceReadModel, error) {
	var ordinances []repository.LDSOrdinanceReadModel
	for rows.Next() {
		ordinance, err := scanLDSOrdinance(rows)
		if err != nil {
			return nil, fmt.Errorf("scan lds_ordinance: %w", err)
		}
		ordinances = append(ordinances, ordinance)
	}
	return ordinances, rows.Err()
}

// GetLDSOrdinance retrieves an LDS ordinance by ID.
func (s *ReadModelStore) GetLDSOrdinance(ctx context.Context, id uuid.UUID) (*repository.LDSOrdinanceReadModel, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+ldsOrdinanceSelectCols+` FROM lds_ordinances WHERE id = ?`, id.String())
	ordinance, err := scanLDSOrdinance(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan lds_ordinance: %w", err)
	}
	return &ordinance, nil
}

// ListLDSOrdinances returns a paginated list of LDS ordinances.
func (s *ReadModelStore) ListLDSOrdinances(ctx context.Context, opts repository.ListOptions) ([]repository.LDSOrdinanceReadModel, int, error) {
	// Count total
	var total int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM lds_ordinances").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count lds_ordinances: %w", err)
	}

	// Build order clause
	orderColumn := "updated_at"
	switch opts.Sort {
	case "type":
		orderColumn = "type"
	case "date":
		orderColumn = "date_sort"
	}
	orderDir := "DESC"
	if opts.Order == "asc" {
		orderDir = "ASC"
	}

	// #nosec G201 -- orderColumn and orderDir are validated via switch/if above, not user input
	query := fmt.Sprintf(`
		SELECT %s
		FROM lds_ordinances
		ORDER BY %s %s, id %s
		LIMIT ? OFFSET ?
	`, ldsOrdinanceSelectCols, orderColumn, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, opts.Limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query lds_ordinances: %w", err)
	}
	defer rows.Close()

	ordinances, err := scanLDSOrdinances(rows)
	return ordinances, total, err
}

// ListLDSOrdinancesForPerson returns all LDS ordinances for a given person.
func (s *ReadModelStore) ListLDSOrdinancesForPerson(ctx context.Context, personID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+ldsOrdinanceSelectCols+`
		FROM lds_ordinances
		WHERE person_id = ?
		ORDER BY type, date_sort
	`, personID.String())
	if err != nil {
		return nil, fmt.Errorf("query lds_ordinances for person: %w", err)
	}
	defer rows.Close()

	return scanLDSOrdinances(rows)
}

// ListLDSOrdinancesForFamily returns all LDS ordinances for a given family.
func (s *ReadModelStore) ListLDSOrdinancesForFamily(ctx context.Context, familyID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+ldsOrdinanceSelectCols+`
		FROM lds_ordinances
		WHERE family_id = ?
		ORDER BY type, date_sort
	`, familyID.String())
	if err != nil {
		return nil, fmt.Errorf("query lds_ordinances for family: %w", err)
	}
	defer rows.Close()

	return scanLDSOrdinances(rows)
}

// SaveLDSOrdinance saves or updates an LDS ordinance.
func (s *ReadModelStore) SaveLDSOrdinance(ctx context.Context, ordinance *repository.LDSOrdinanceReadModel) error {
	var dateSort sql.NullString
	if ordinance.DateSort != nil {
		dateSort = sql.NullString{String: formatSortDate(*ordinance.DateSort, time.RFC3339), Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO lds_ordinances (id, type, type_label, person_id, person_name, family_id, parent_family_id,
		                           date_raw, date_sort, place, place_lat, place_long, temple, status, status_date, status_time, notes, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			type = excluded.type,
			type_label = excluded.type_label,
			person_id = excluded.person_id,
			person_name = excluded.person_name,
			family_id = excluded.family_id,
			parent_family_id = excluded.parent_family_id,
			date_raw = excluded.date_raw,
			date_sort = excluded.date_sort,
			place = excluded.place,
			place_lat = excluded.place_lat,
			place_long = excluded.place_long,
			temple = excluded.temple,
			status = excluded.status,
			status_date = excluded.status_date,
			status_time = excluded.status_time,
			notes = excluded.notes,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, ordinance.ID.String(), ordinance.Type, ordinance.TypeLabel,
		nullableUUID(ordinance.PersonID), nullableString(ordinance.PersonName),
		nullableUUID(ordinance.FamilyID), nullableUUID(ordinance.ParentFamilyID),
		nullableString(ordinance.DateRaw), dateSort, nullableString(ordinance.Place),
		nullableStringPtr(ordinance.PlaceLat), nullableStringPtr(ordinance.PlaceLong),
		nullableString(ordinance.Temple), nullableString(ordinance.Status), nullableString(ordinance.StatusDate),
		nullableString(ordinance.StatusTime), nullableString(ordinance.Notes),
		ordinance.Version, ordinance.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save lds_ordinance: %w", err)
	}
	return nil
}

// DeleteLDSOrdinance deletes an LDS ordinance by ID.
func (s *ReadModelStore) DeleteLDSOrdinance(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM lds_ordinances WHERE id = ?", id.String())
	if err != nil {
		return fmt.Errorf("delete lds_ordinance: %w", err)
	}
	return nil
}

// GPS artifacts (#760): evidence_analyses, evidence_conflicts, research_logs and
// proof_summaries are id-keyed branch-scoped tables with the life-event shape:
// every read goes through factOverlaySubquery / factGetQuery (one set-based
// ROW_NUMBER window with the main-scope fast path) and every filtered list
// applies its predicate to the winning row, so a branch-side resolution or
// re-pointed subject decides what the branch lists.
const (
	// analysisSelectCols is scanAnalysis's column order (unaliased).
	analysisSelectCols = `id, fact_type, subject_id, fact_id, citation_ids, conclusion, research_status, notes,
		version, created_at, updated_at`

	// conflictSelectCols is scanConflict's column order (unaliased).
	conflictSelectCols = `id, fact_type, subject_id, fact_id, analysis_ids, description, resolution, status,
		version, created_at, updated_at`

	// researchLogSelectCols is scanResearchLog's column order (unaliased).
	researchLogSelectCols = `id, subject_id, subject_type, repository, search_description, outcome, notes,
		search_date, version, created_at, updated_at`

	// proofSummarySelectCols is scanProofSummary's column order (unaliased).
	proofSummarySelectCols = `id, fact_type, subject_id, fact_id, conclusion, argument, analysis_ids, research_status,
		version, created_at, updated_at`

	// GPS artifact filters; each binds its values once per ?.
	gpsSubjectFilter        = `subject_id = ?`
	gpsFactFilter           = `fact_type = ? AND subject_id = ?`
	gpsConflictStatusFilter = `status = ?`

	// gpsSubjectOrder is the deterministic order of every per-subject and
	// per-fact GPS list, on every backend.
	gpsSubjectOrder = `created_at ASC, id ASC`
)

// gpsTable names one GPS artifact table and the column list its rows carry.
type gpsTable struct {
	name, cols string
}

// gpsTables are the four GPS artifact tables DeletePerson/DeleteFamily cascade.
var gpsTables = []gpsTable{
	{"evidence_analyses", analysisSelectCols},
	{"evidence_conflicts", conflictSelectCols},
	{"research_logs", researchLogSelectCols},
	{"proof_summaries", proofSummarySelectCols},
}

// cascadeGPS removes, on branchID, every GPS artifact whose subject is
// subjectID (#760): deleted on main, tombstoned on a branch. The tables have no
// foreign key to their subject, so DeletePerson and DeleteFamily run this.
func cascadeGPS(ctx context.Context, tx repository.DBTX, branchID domain.BranchID, subjectID uuid.UUID) error {
	for _, t := range gpsTables {
		if err := cascadeFactRows(ctx, tx, t.name, t.cols, gpsSubjectFilter, branchID, subjectID); err != nil {
			return err
		}
	}
	return nil
}

// gpsListOrder returns the ORDER BY of a paged GPS list. Both parts are chosen
// from constants here, never copied from the request.
func gpsListOrder(opts repository.ListOptions) string {
	dir := "DESC"
	if opts.Order == "asc" {
		dir = "ASC"
	}
	col := "updated_at"
	if opts.Sort == "created_at" {
		col = "created_at"
	}
	return col + " " + dir + ", id " + dir
}

// queryGPSPage runs the COUNT and the paged SELECT of a GPS list over
// opts.BranchID's resolved view of table, calling scan once per row. filter (a
// package constant, or "") is applied to each id's winning row, binding values
// in order.
func (s *ReadModelStore) queryGPSPage(ctx context.Context, table, cols, filter string, opts repository.ListOptions, scan func(*sql.Rows) error, values ...any) (int, error) {
	sub, args := factOverlaySubquery(table, filter, values, opts.BranchID)

	var total int
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+sub+" g", args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count %s: %w", table, err)
	}

	// #nosec G202 -- sub, cols and the ORDER BY are internal constants; limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+cols+" FROM "+sub+" g ORDER BY "+gpsListOrder(opts)+" LIMIT ? OFFSET ?",
		append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return 0, fmt.Errorf("query %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return 0, err
		}
	}
	return total, rows.Err()
}

// queryGPSFiltered returns branchID's resolved rows of table that filter (a
// package constant) selects, binding values in order, calling scan once per row
// in gpsSubjectOrder.
func (s *ReadModelStore) queryGPSFiltered(ctx context.Context, table, cols, filter string, branchID domain.BranchID, scan func(*sql.Rows) error, values ...any) error {
	sub, args := factOverlaySubquery(table, filter, values, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+cols+" FROM "+sub+" g ORDER BY "+gpsSubjectOrder, args...)
	if err != nil {
		return fmt.Errorf("query %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// getGPSRow runs the single-row overlay lookup of an id-keyed GPS table.
func (s *ReadModelStore) getGPSRow(ctx context.Context, table, cols string, branchID domain.BranchID, id uuid.UUID) *sql.Row {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	return s.db.QueryRowContext(ctx, factGetQuery(table, cols), factGetArgs(branchID, id)...)
}

// parseGPSIDs parses the id and subject id columns of a GPS artifact row.
func parseGPSIDs(table, idStr, subjectStr string) (id, subject uuid.UUID, err error) {
	if id, err = uuid.Parse(idStr); err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("parse %s id: %w", table, err)
	}
	if subject, err = uuid.Parse(subjectStr); err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("parse %s subject id: %w", table, err)
	}
	return id, subject, nil
}

// parseGPSTimes parses the created_at/updated_at columns of a GPS artifact row.
func parseGPSTimes(table, createdStr, updatedStr string) (created, updated time.Time, err error) {
	if created, err = parseTimestamp(createdStr); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("parse %s created_at: %w", table, err)
	}
	if updated, err = parseTimestamp(updatedStr); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("parse %s updated_at: %w", table, err)
	}
	return created, updated, nil
}

func scanAnalysis(row rowScanner) (*repository.EvidenceAnalysisReadModel, error) {
	var a repository.EvidenceAnalysisReadModel
	var idStr, subjectStr, createdStr, updatedStr string
	var factID, citationIDs, researchStatus, notes sql.NullString
	err := row.Scan(&idStr, &a.FactType, &subjectStr, &factID, &citationIDs, &a.Conclusion, &researchStatus, &notes,
		&a.Version, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan evidence_analysis: %w", err)
	}
	if a.ID, a.SubjectID, err = parseGPSIDs("evidence_analysis", idStr, subjectStr); err != nil {
		return nil, err
	}
	if a.CreatedAt, a.UpdatedAt, err = parseGPSTimes("evidence_analysis", createdStr, updatedStr); err != nil {
		return nil, err
	}
	if a.FactID, err = parseNullUUID(factID); err != nil {
		return nil, fmt.Errorf("parse evidence_analysis fact_id: %w", err)
	}
	a.CitationIDsJSON = citationIDs.String
	a.ResearchStatus = domain.ResearchStatus(researchStatus.String)
	a.Notes = notes.String
	return &a, nil
}

func scanConflict(row rowScanner) (*repository.EvidenceConflictReadModel, error) {
	var c repository.EvidenceConflictReadModel
	var idStr, subjectStr, createdStr, updatedStr string
	var factID, analysisIDs, resolution sql.NullString
	err := row.Scan(&idStr, &c.FactType, &subjectStr, &factID, &analysisIDs, &c.Description, &resolution, &c.Status,
		&c.Version, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan evidence_conflict: %w", err)
	}
	if c.ID, c.SubjectID, err = parseGPSIDs("evidence_conflict", idStr, subjectStr); err != nil {
		return nil, err
	}
	if c.CreatedAt, c.UpdatedAt, err = parseGPSTimes("evidence_conflict", createdStr, updatedStr); err != nil {
		return nil, err
	}
	if c.FactID, err = parseNullUUID(factID); err != nil {
		return nil, fmt.Errorf("parse evidence_conflict fact_id: %w", err)
	}
	c.AnalysisIDsJSON = analysisIDs.String
	c.Resolution = resolution.String
	return &c, nil
}

func scanResearchLog(row rowScanner) (*repository.ResearchLogReadModel, error) {
	var l repository.ResearchLogReadModel
	var idStr, subjectStr, searchDateStr, createdStr, updatedStr string
	var notes sql.NullString
	err := row.Scan(&idStr, &subjectStr, &l.SubjectType, &l.Repository, &l.SearchDescription, &l.Outcome, &notes,
		&searchDateStr, &l.Version, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan research_log: %w", err)
	}
	if l.ID, l.SubjectID, err = parseGPSIDs("research_log", idStr, subjectStr); err != nil {
		return nil, err
	}
	if l.CreatedAt, l.UpdatedAt, err = parseGPSTimes("research_log", createdStr, updatedStr); err != nil {
		return nil, err
	}
	if l.SearchDate, err = parseTimestamp(searchDateStr); err != nil {
		return nil, fmt.Errorf("parse research_log search_date: %w", err)
	}
	l.Notes = notes.String
	return &l, nil
}

func scanProofSummary(row rowScanner) (*repository.ProofSummaryReadModel, error) {
	var ps repository.ProofSummaryReadModel
	var idStr, subjectStr, createdStr, updatedStr string
	var factID, analysisIDs, researchStatus sql.NullString
	err := row.Scan(&idStr, &ps.FactType, &subjectStr, &factID, &ps.Conclusion, &ps.Argument, &analysisIDs, &researchStatus,
		&ps.Version, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan proof_summary: %w", err)
	}
	if ps.ID, ps.SubjectID, err = parseGPSIDs("proof_summary", idStr, subjectStr); err != nil {
		return nil, err
	}
	if ps.CreatedAt, ps.UpdatedAt, err = parseGPSTimes("proof_summary", createdStr, updatedStr); err != nil {
		return nil, err
	}
	if ps.FactID, err = parseNullUUID(factID); err != nil {
		return nil, fmt.Errorf("parse proof_summary fact_id: %w", err)
	}
	ps.AnalysisIDsJSON = analysisIDs.String
	ps.ResearchStatus = domain.ResearchStatus(researchStatus.String)
	return &ps, nil
}

// collectRows adapts a row scanner into a queryGPS* callback appending to out.
func collectRows[T any](out *[]T, scan func(rowScanner) (*T, error)) func(*sql.Rows) error {
	return func(rows *sql.Rows) error {
		row, err := scan(rows)
		if err != nil {
			return err
		}
		*out = append(*out, *row)
		return nil
	}
}

// GetEvidenceAnalysis retrieves an evidence analysis by ID within the branch
// overlay (ADR-005, #760).
func (s *ReadModelStore) GetEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceAnalysisReadModel, error) {
	return scanAnalysis(s.getGPSRow(ctx, "evidence_analyses", analysisSelectCols, branchID, id))
}

// ListEvidenceAnalyses returns a paginated list of the evidence analyses visible
// on opts.BranchID.
func (s *ReadModelStore) ListEvidenceAnalyses(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceAnalysisReadModel, int, error) {
	var results []repository.EvidenceAnalysisReadModel
	total, err := s.queryGPSPage(ctx, "evidence_analyses", analysisSelectCols, "", opts, collectRows(&results, scanAnalysis))
	if err != nil {
		return nil, 0, err
	}
	return results, total, nil
}

// GetAnalysesForFact returns the evidence analyses of a fact type and subject
// visible on branchID, matched on each id's winning row.
func (s *ReadModelStore) GetAnalysesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	var results []repository.EvidenceAnalysisReadModel
	if err := s.queryGPSFiltered(ctx, "evidence_analyses", analysisSelectCols, gpsFactFilter, branchID,
		collectRows(&results, scanAnalysis), string(factType), subjectID.String()); err != nil {
		return nil, fmt.Errorf("analyses for fact: %w", err)
	}
	return results, nil
}

// GetAnalysesBySubject returns the evidence analyses of a subject visible on
// branchID, regardless of fact type.
func (s *ReadModelStore) GetAnalysesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	var results []repository.EvidenceAnalysisReadModel
	if err := s.queryGPSFiltered(ctx, "evidence_analyses", analysisSelectCols, gpsSubjectFilter, branchID,
		collectRows(&results, scanAnalysis), subjectID.String()); err != nil {
		return nil, fmt.Errorf("analyses by subject: %w", err)
	}
	return results, nil
}

// SaveEvidenceAnalysis saves or updates an evidence analysis on the given
// branch (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, analysis *repository.EvidenceAnalysisReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO evidence_analyses (id, branch_id, fact_type, subject_id, fact_id, citation_ids, conclusion,
		                               research_status, notes, version, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			fact_type = excluded.fact_type,
			subject_id = excluded.subject_id,
			fact_id = excluded.fact_id,
			citation_ids = excluded.citation_ids,
			conclusion = excluded.conclusion,
			research_status = excluded.research_status,
			notes = excluded.notes,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, analysis.ID.String(), branchID.String(), string(analysis.FactType), analysis.SubjectID.String(),
		nullableUUID(analysis.FactID), nullableString(analysis.CitationIDsJSON), analysis.Conclusion, nullableString(string(analysis.ResearchStatus)),
		nullableString(analysis.Notes), analysis.Version,
		analysis.CreatedAt.Format(time.RFC3339), analysis.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save evidence_analysis: %w", err)
	}
	return nil
}

// DeleteEvidenceAnalysis removes an evidence analysis (ADR-005): a real removal
// on main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "evidence_analyses", analysisSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete evidence_analysis: %w", err)
	}
	return nil
}

// GetEvidenceConflict retrieves an evidence conflict by ID within the branch
// overlay (ADR-005, #760).
func (s *ReadModelStore) GetEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceConflictReadModel, error) {
	return scanConflict(s.getGPSRow(ctx, "evidence_conflicts", conflictSelectCols, branchID, id))
}

// ListEvidenceConflicts returns a paginated list of the evidence conflicts
// visible on opts.BranchID.
func (s *ReadModelStore) ListEvidenceConflicts(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceConflictReadModel, int, error) {
	var results []repository.EvidenceConflictReadModel
	filter, values := "", []any(nil)
	if opts.ConflictStatus != nil {
		filter, values = gpsConflictStatusFilter, []any{string(*opts.ConflictStatus)}
	}
	total, err := s.queryGPSPage(ctx, "evidence_conflicts", conflictSelectCols, filter, opts,
		collectRows(&results, scanConflict), values...)
	if err != nil {
		return nil, 0, err
	}
	return results, total, nil
}

// GetConflictsForSubject returns the evidence conflicts of a subject visible on
// branchID.
func (s *ReadModelStore) GetConflictsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceConflictReadModel, error) {
	var results []repository.EvidenceConflictReadModel
	if err := s.queryGPSFiltered(ctx, "evidence_conflicts", conflictSelectCols, gpsSubjectFilter, branchID,
		collectRows(&results, scanConflict), subjectID.String()); err != nil {
		return nil, fmt.Errorf("conflicts for subject: %w", err)
	}
	return results, nil
}

// ListUnresolvedConflicts returns the open evidence conflicts visible on
// branchID. The overlay window resolves each conflict first and the status
// predicate is applied to the winning row, so a conflict a branch resolved is
// not listed on that branch even though main's row for it is still open.
func (s *ReadModelStore) ListUnresolvedConflicts(ctx context.Context, branchID domain.BranchID) ([]repository.EvidenceConflictReadModel, error) {
	var results []repository.EvidenceConflictReadModel
	if err := s.queryGPSFiltered(ctx, "evidence_conflicts", conflictSelectCols, gpsConflictStatusFilter, branchID,
		collectRows(&results, scanConflict), string(domain.ConflictStatusOpen)); err != nil {
		return nil, fmt.Errorf("unresolved conflicts: %w", err)
	}
	return results, nil
}

// SaveEvidenceConflict saves or updates an evidence conflict on the given branch
// (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveEvidenceConflict(ctx context.Context, branchID domain.BranchID, conflict *repository.EvidenceConflictReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO evidence_conflicts (id, branch_id, fact_type, subject_id, fact_id, analysis_ids, description,
		                                resolution, status, version, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			fact_type = excluded.fact_type,
			subject_id = excluded.subject_id,
			fact_id = excluded.fact_id,
			analysis_ids = excluded.analysis_ids,
			description = excluded.description,
			resolution = excluded.resolution,
			status = excluded.status,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, conflict.ID.String(), branchID.String(), string(conflict.FactType), conflict.SubjectID.String(),
		nullableUUID(conflict.FactID), nullableString(conflict.AnalysisIDsJSON), conflict.Description, nullableString(conflict.Resolution),
		string(conflict.Status), conflict.Version,
		conflict.CreatedAt.Format(time.RFC3339), conflict.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save evidence_conflict: %w", err)
	}
	return nil
}

// DeleteEvidenceConflict removes an evidence conflict (ADR-005): a real removal
// on main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "evidence_conflicts", conflictSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete evidence_conflict: %w", err)
	}
	return nil
}

// GetResearchLog retrieves a research log by ID within the branch overlay
// (ADR-005, #760).
func (s *ReadModelStore) GetResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ResearchLogReadModel, error) {
	return scanResearchLog(s.getGPSRow(ctx, "research_logs", researchLogSelectCols, branchID, id))
}

// ListResearchLogs returns a paginated list of the research logs visible on
// opts.BranchID.
func (s *ReadModelStore) ListResearchLogs(ctx context.Context, opts repository.ListOptions) ([]repository.ResearchLogReadModel, int, error) {
	var results []repository.ResearchLogReadModel
	total, err := s.queryGPSPage(ctx, "research_logs", researchLogSelectCols, "", opts, collectRows(&results, scanResearchLog))
	if err != nil {
		return nil, 0, err
	}
	return results, total, nil
}

// GetResearchLogsForSubject returns the research logs of a subject visible on
// branchID.
func (s *ReadModelStore) GetResearchLogsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ResearchLogReadModel, error) {
	var results []repository.ResearchLogReadModel
	if err := s.queryGPSFiltered(ctx, "research_logs", researchLogSelectCols, gpsSubjectFilter, branchID,
		collectRows(&results, scanResearchLog), subjectID.String()); err != nil {
		return nil, fmt.Errorf("research logs for subject: %w", err)
	}
	return results, nil
}

// SaveResearchLog saves or updates a research log on the given branch
// (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveResearchLog(ctx context.Context, branchID domain.BranchID, log *repository.ResearchLogReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO research_logs (id, branch_id, subject_id, subject_type, repository, search_description, outcome,
		                           notes, search_date, version, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			subject_id = excluded.subject_id,
			subject_type = excluded.subject_type,
			repository = excluded.repository,
			search_description = excluded.search_description,
			outcome = excluded.outcome,
			notes = excluded.notes,
			search_date = excluded.search_date,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, log.ID.String(), branchID.String(), log.SubjectID.String(), log.SubjectType, log.Repository,
		log.SearchDescription, string(log.Outcome), nullableString(log.Notes),
		log.SearchDate.Format(time.RFC3339), log.Version,
		log.CreatedAt.Format(time.RFC3339), log.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save research_log: %w", err)
	}
	return nil
}

// DeleteResearchLog removes a research log (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "research_logs", researchLogSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete research_log: %w", err)
	}
	return nil
}

// GetProofSummary retrieves a proof summary by ID within the branch overlay
// (ADR-005, #760).
func (s *ReadModelStore) GetProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ProofSummaryReadModel, error) {
	return scanProofSummary(s.getGPSRow(ctx, "proof_summaries", proofSummarySelectCols, branchID, id))
}

// ListProofSummaries returns a paginated list of the proof summaries visible on
// opts.BranchID.
func (s *ReadModelStore) ListProofSummaries(ctx context.Context, opts repository.ListOptions) ([]repository.ProofSummaryReadModel, int, error) {
	var results []repository.ProofSummaryReadModel
	total, err := s.queryGPSPage(ctx, "proof_summaries", proofSummarySelectCols, "", opts, collectRows(&results, scanProofSummary))
	if err != nil {
		return nil, 0, err
	}
	return results, total, nil
}

// GetProofSummariesForFact returns the proof summaries of a fact type and
// subject visible on branchID.
func (s *ReadModelStore) GetProofSummariesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	var results []repository.ProofSummaryReadModel
	if err := s.queryGPSFiltered(ctx, "proof_summaries", proofSummarySelectCols, gpsFactFilter, branchID,
		collectRows(&results, scanProofSummary), string(factType), subjectID.String()); err != nil {
		return nil, fmt.Errorf("proof summaries for fact: %w", err)
	}
	return results, nil
}

// GetProofSummariesBySubject returns the proof summaries of a subject visible on
// branchID, regardless of fact type.
func (s *ReadModelStore) GetProofSummariesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	var results []repository.ProofSummaryReadModel
	if err := s.queryGPSFiltered(ctx, "proof_summaries", proofSummarySelectCols, gpsSubjectFilter, branchID,
		collectRows(&results, scanProofSummary), subjectID.String()); err != nil {
		return nil, fmt.Errorf("proof summaries by subject: %w", err)
	}
	return results, nil
}

// SaveProofSummary saves or updates a proof summary on the given branch
// (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveProofSummary(ctx context.Context, branchID domain.BranchID, summary *repository.ProofSummaryReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO proof_summaries (id, branch_id, fact_type, subject_id, fact_id, conclusion, argument,
		                             analysis_ids, research_status, version, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			fact_type = excluded.fact_type,
			subject_id = excluded.subject_id,
			fact_id = excluded.fact_id,
			conclusion = excluded.conclusion,
			argument = excluded.argument,
			analysis_ids = excluded.analysis_ids,
			research_status = excluded.research_status,
			version = excluded.version,
			updated_at = excluded.updated_at,
			deleted = 0
	`, summary.ID.String(), branchID.String(), string(summary.FactType), summary.SubjectID.String(),
		nullableUUID(summary.FactID), summary.Conclusion, summary.Argument, nullableString(summary.AnalysisIDsJSON),
		nullableString(string(summary.ResearchStatus)), summary.Version,
		summary.CreatedAt.Format(time.RFC3339), summary.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save proof_summary: %w", err)
	}
	return nil
}

// DeleteProofSummary removes a proof summary (ADR-005): a real removal on main,
// a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "proof_summaries", proofSummarySelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete proof_summary: %w", err)
	}
	return nil
}

// dismissalSelectCols is scanDismissal's column order (unaliased). The
// duplicate_dismissals table (#1036) has the GPS artifacts' id-keyed overlay
// shape, so it reuses their list and single-row helpers.
const dismissalSelectCols = `id, person1_id, person2_id, reason, version, created_at, updated_at`

func scanDismissal(row rowScanner) (*repository.DuplicateDismissalReadModel, error) {
	var d repository.DuplicateDismissalReadModel
	var idStr, p1Str, p2Str, createdStr, updatedStr string
	var reason sql.NullString
	err := row.Scan(&idStr, &p1Str, &p2Str, &reason, &d.Version, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan duplicate_dismissal: %w", err)
	}
	if d.ID, d.Person1ID, err = parseGPSIDs("duplicate_dismissal", idStr, p1Str); err != nil {
		return nil, err
	}
	if d.Person2ID, err = uuid.Parse(p2Str); err != nil {
		return nil, fmt.Errorf("parse duplicate_dismissal person2_id: %w", err)
	}
	if d.CreatedAt, d.UpdatedAt, err = parseGPSTimes("duplicate_dismissal", createdStr, updatedStr); err != nil {
		return nil, err
	}
	d.Reason = reason.String
	return &d, nil
}

// GetDuplicateDismissal retrieves a duplicate dismissal by pair id within the
// branch overlay (ADR-005, #1036).
func (s *ReadModelStore) GetDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.DuplicateDismissalReadModel, error) {
	return scanDismissal(s.getGPSRow(ctx, "duplicate_dismissals", dismissalSelectCols, branchID, id))
}

// ListDuplicateDismissals returns a paginated list of the duplicate dismissals
// visible on opts.BranchID.
func (s *ReadModelStore) ListDuplicateDismissals(ctx context.Context, opts repository.ListOptions) ([]repository.DuplicateDismissalReadModel, int, error) {
	var results []repository.DuplicateDismissalReadModel
	total, err := s.queryGPSPage(ctx, "duplicate_dismissals", dismissalSelectCols, "", opts, collectRows(&results, scanDismissal))
	if err != nil {
		return nil, 0, err
	}
	return results, total, nil
}

// SaveDuplicateDismissal saves a duplicate dismissal on the given branch
// (ADR-005); a save always clears any prior tombstone and restamps the
// dismissal time.
func (s *ReadModelStore) SaveDuplicateDismissal(ctx context.Context, branchID domain.BranchID, d *repository.DuplicateDismissalReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO duplicate_dismissals (id, branch_id, person1_id, person2_id, reason, version, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			person1_id = excluded.person1_id,
			person2_id = excluded.person2_id,
			reason = excluded.reason,
			version = excluded.version,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at,
			deleted = 0
	`, d.ID.String(), branchID.String(), d.Person1ID.String(), d.Person2ID.String(), nullableString(d.Reason),
		d.Version, d.CreatedAt.Format(time.RFC3339), d.UpdatedAt.Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save duplicate_dismissal: %w", err)
	}
	return nil
}

// DeleteDuplicateDismissal removes a duplicate dismissal (ADR-005): a real
// removal on main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "duplicate_dismissals", dismissalSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete duplicate_dismissal: %w", err)
	}
	return nil
}
