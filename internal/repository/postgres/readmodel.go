package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ReadModelStore is a PostgreSQL implementation of repository.ReadModelStore.
type ReadModelStore struct {
	db repository.DBTX
}

// ErrConflictingEventsTables is returned by NewReadModelStore when the current
// schema holds BOTH a pre-#733 read-model `events` table (one carrying owner_type)
// and a `life_events` table. Which of the two holds the live life facts cannot be
// decided from the schema, so the store refuses to open rather than guess: renaming
// would fail, and silently preferring either one risks serving an empty or stale
// table while the real rows sit orphaned.
var ErrConflictingEventsTables = errors.New(
	`this database holds both a pre-#733 read-model "events" table and a "life_events" table: ` +
		`the migration state is ambiguous — either could hold the live life facts, so the read model ` +
		`refuses to open. Inspect both tables manually, keep the one with the current rows as ` +
		`"life_events", and drop or archive the other (see issue #733)`)

// NewReadModelStore creates a new PostgreSQL read model store.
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
	return store, nil
}

// createTables creates the read model schema if it doesn't exist.
func (s *ReadModelStore) createTables() error {
	// Must run before the DDL batch below: once CREATE TABLE IF NOT EXISTS
	// life_events has made an empty table, the rename can no longer happen and the
	// legacy rows are stranded (issue #733).
	//
	// Its error is FATAL and returned immediately: unlike the ADD COLUMN migrations
	// in this file, this is a DESTRUCTIVE rename, so it must not follow
	// runMigrations' best-effort swallow idiom. See renameLegacyEventsTable.
	if err := s.renameLegacyEventsTable(); err != nil {
		return err
	}

	// personFullNameExpr is a package constant; this DDL takes no external input.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	_, err := s.db.Exec(`
		-- Enable pg_trgm extension for fuzzy search
		CREATE EXTENSION IF NOT EXISTS pg_trgm;

		-- Enable fuzzystrmatch extension for Soundex/metaphone search
		CREATE EXTENSION IF NOT EXISTS fuzzystrmatch;

		-- Persons table
		-- Branch-aware (ADR-005): (id, branch_id) is the row identity so main and
		-- a branch can each hold a shadow row for the same entity id; deleted marks
		-- a branch tombstone. branch_id defaults to the reserved main id (uuid.Nil).
		CREATE TABLE IF NOT EXISTS persons (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			given_name VARCHAR(100) NOT NULL,
			surname VARCHAR(100) NOT NULL,
			full_name VARCHAR(200) GENERATED ALWAYS AS ` + personFullNameExpr + ` STORED,
			gender VARCHAR(10),
			birth_date_raw VARCHAR(100),
			birth_date_sort DATE,
			birth_place VARCHAR(255),
			death_date_raw VARCHAR(100),
			death_date_sort DATE,
			death_place VARCHAR(255),
			notes TEXT,
			research_status VARCHAR(20),
			search_vector TSVECTOR,
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_persons_surname ON persons(surname, given_name);
		CREATE INDEX IF NOT EXISTS idx_persons_birth_date ON persons(birth_date_sort);
		CREATE INDEX IF NOT EXISTS idx_persons_search ON persons USING GIN(search_vector);
		CREATE INDEX IF NOT EXISTS idx_persons_surname_trgm ON persons USING GIN(surname gin_trgm_ops);
		CREATE INDEX IF NOT EXISTS idx_persons_given_name_trgm ON persons USING GIN(given_name gin_trgm_ops);
		CREATE INDEX IF NOT EXISTS idx_persons_research_status ON persons(research_status);
		-- Secondary index leading with branch_id so PurgeBranch's DELETE ... WHERE
		-- branch_id = ? (and the overlay's branch_id IN filter) is index-driven; the
		-- composite PK leads with id, leaving branch_id otherwise unindexed (#669).
		CREATE INDEX IF NOT EXISTS idx_persons_branch ON persons(branch_id);

		-- Trigger to update search_vector
		CREATE OR REPLACE FUNCTION persons_search_trigger() RETURNS trigger AS $$
		BEGIN
			NEW.search_vector := to_tsvector('english', coalesce(NEW.given_name,'') || ' ' || coalesce(NEW.surname,''));
			RETURN NEW;
		END
		$$ LANGUAGE plpgsql;

		DROP TRIGGER IF EXISTS persons_search_update ON persons;
		CREATE TRIGGER persons_search_update BEFORE INSERT OR UPDATE ON persons
			FOR EACH ROW EXECUTE FUNCTION persons_search_trigger();

		-- Families table
		-- Branch-aware (ADR-005): (id, branch_id) row identity + deleted tombstone.
		-- Cross-table foreign keys to persons(id) are intentionally dropped because
		-- persons(id) is no longer unique under the branch overlay; cascade behavior
		-- is replicated in the Delete* methods to mirror the memory reference.
		CREATE TABLE IF NOT EXISTS families (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			partner1_id UUID,
			-- The partner, child and parent name columns here and in family_children
			-- and pedigree_edges are legacy: unused since #1207 resolved them at read time.
			partner1_given_name VARCHAR(200),
			partner1_surname VARCHAR(200),
			partner2_id UUID,
			partner2_given_name VARCHAR(200),
			partner2_surname VARCHAR(200),
			relationship_type VARCHAR(20),
			marriage_date_raw VARCHAR(100),
			marriage_date_sort DATE,
			marriage_place VARCHAR(255),
			child_count INTEGER NOT NULL DEFAULT 0,
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_families_partner1 ON families(partner1_id);
		CREATE INDEX IF NOT EXISTS idx_families_partner2 ON families(partner2_id);
		CREATE INDEX IF NOT EXISTS idx_families_branch ON families(branch_id);

		-- Family children table
		-- Branch-aware (ADR-005): (family_id, person_id, branch_id) row identity +
		-- deleted tombstone. FKs to families/persons dropped (see families note).
		CREATE TABLE IF NOT EXISTS family_children (
			family_id UUID NOT NULL,
			person_id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person_given_name VARCHAR(200),
			person_surname VARCHAR(200),
			relationship_type VARCHAR(20) NOT NULL DEFAULT 'biological',
			sequence INTEGER,
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (family_id, person_id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_family_children_person ON family_children(person_id);
		CREATE INDEX IF NOT EXISTS idx_family_children_branch ON family_children(branch_id);

		-- Pedigree edges table
		-- Branch-aware (ADR-005): (person_id, branch_id) row identity + deleted
		-- tombstone. FKs to persons dropped (see families note).
		CREATE TABLE IF NOT EXISTS pedigree_edges (
			person_id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			father_id UUID,
			mother_id UUID,
			father_name VARCHAR(200),
			mother_name VARCHAR(200),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (person_id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_pedigree_father ON pedigree_edges(father_id);
		CREATE INDEX IF NOT EXISTS idx_pedigree_mother ON pedigree_edges(mother_id);
		CREATE INDEX IF NOT EXISTS idx_pedigree_edges_branch ON pedigree_edges(branch_id);

		-- Sources table. Branch-aware (#758): (id, branch_id) row identity + deleted
		-- tombstone; the branch_id index is created by runBranchMigration.
		CREATE TABLE IF NOT EXISTS sources (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			source_type VARCHAR(50) NOT NULL,
			title TEXT NOT NULL,
			author TEXT,
			publisher TEXT,
			publish_date_raw VARCHAR(100),
			publish_date_sort DATE,
			url VARCHAR(500),
			repository_id UUID,
			repository_name VARCHAR(200),
			collection_name VARCHAR(200),
			call_number VARCHAR(100),
			notes TEXT,
			gedcom_xref VARCHAR(50),
			citation_count INTEGER NOT NULL DEFAULT 0,
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_sources_title ON sources(title);
		CREATE INDEX IF NOT EXISTS idx_sources_type ON sources(source_type);

		-- Citations table
		-- Branch-aware (#758): (id, branch_id) row identity + deleted tombstone. The FK
		-- to sources(id) is dropped (sources(id) is not unique under the overlay);
		-- DeleteSource cascades citations in code.
		CREATE TABLE IF NOT EXISTS citations (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			source_id UUID NOT NULL,
			source_title TEXT,
			fact_type VARCHAR(100) NOT NULL,
			fact_owner_id UUID NOT NULL,
			page TEXT,
			volume VARCHAR(50),
			source_quality VARCHAR(20),
			informant_type VARCHAR(20),
			evidence_type VARCHAR(20),
			quoted_text TEXT,
			analysis TEXT,
			template_id VARCHAR(100),
			fields_data JSONB,
			gedcom_xref VARCHAR(50),
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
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
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			entity_type VARCHAR(20) NOT NULL,
			entity_id UUID NOT NULL,
			title VARCHAR(500) NOT NULL,
			description TEXT,
			mime_type VARCHAR(100) NOT NULL,
			media_type VARCHAR(20) NOT NULL,
			filename VARCHAR(255) NOT NULL,
			file_size BIGINT NOT NULL,
			file_data BYTEA,
			thumbnail_data BYTEA,
			crop_left INTEGER,
			crop_top INTEGER,
			crop_width INTEGER,
			crop_height INTEGER,
			gedcom_xref VARCHAR(50),
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			-- GEDCOM 7.0 enhanced fields
			files JSONB,          -- Multiple file references (GEDCOM 7.0)
			format VARCHAR(100),  -- Primary format/MIME type (FORM)
			translations JSONB,   -- Translated titles (GEDCOM 7.0)
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_media_entity ON media(entity_type, entity_id);
		CREATE INDEX IF NOT EXISTS idx_media_type ON media(media_type);

		-- Person names table (for multiple name variants)
		-- Branch-aware (ADR-005): (id, branch_id) row identity + deleted tombstone.
		-- FK to persons dropped (see families note).
		CREATE TABLE IF NOT EXISTS person_names (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person_id UUID NOT NULL,
			given_name VARCHAR(100) NOT NULL,
			surname VARCHAR(100) NOT NULL,
			-- Written by SavePersonName (PersonNameReadModel.JoinFullName, #1130).
			full_name TEXT NOT NULL DEFAULT '',
			name_prefix VARCHAR(50),
			name_suffix VARCHAR(50),
			surname_prefix VARCHAR(50),
			nickname VARCHAR(100),
			name_type VARCHAR(20) NOT NULL DEFAULT '',
			is_primary BOOLEAN NOT NULL DEFAULT FALSE,
			search_vector TSVECTOR,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_person_names_person ON person_names(person_id, branch_id);
		CREATE INDEX IF NOT EXISTS idx_person_names_primary ON person_names(person_id, is_primary);
		CREATE INDEX IF NOT EXISTS idx_person_names_search ON person_names USING GIN(search_vector);
		CREATE INDEX IF NOT EXISTS idx_person_names_given_trgm ON person_names USING GIN(given_name gin_trgm_ops);
		CREATE INDEX IF NOT EXISTS idx_person_names_surname_trgm ON person_names USING GIN(surname gin_trgm_ops);
		CREATE INDEX IF NOT EXISTS idx_person_names_branch ON person_names(branch_id);

		-- Trigger to update search_vector for person_names
		CREATE OR REPLACE FUNCTION person_names_search_trigger() RETURNS trigger AS $$
		BEGIN
			NEW.search_vector := to_tsvector('english',
				coalesce(NEW.given_name,'') || ' ' ||
				coalesce(NEW.surname,'') || ' ' ||
				coalesce(NEW.nickname,''));
			RETURN NEW;
		END
		$$ LANGUAGE plpgsql;

		DROP TRIGGER IF EXISTS person_names_search_update ON person_names;
		CREATE TRIGGER person_names_search_update BEFORE INSERT OR UPDATE ON person_names
			FOR EACH ROW EXECUTE FUNCTION person_names_search_trigger();

		-- Person external identifiers (GEDCOM 7.0 EXID)
		-- Branch-aware (ADR-005): bucket-scoped by (person_id, branch_id); an empty
		-- branch bucket is represented by a single deleted marker row (tombstone).
		-- FK to persons dropped (see families note).
		CREATE TABLE IF NOT EXISTS person_external_ids (
			person_id UUID NOT NULL,
			sequence INTEGER NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (person_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_person_external_ids_person ON person_external_ids(person_id, branch_id);
		CREATE INDEX IF NOT EXISTS idx_person_external_ids_branch ON person_external_ids(branch_id);

		-- Notes table (shared GEDCOM NOTE records)
		-- Branch-aware (#758): (id, branch_id) row identity + deleted tombstone.
		CREATE TABLE IF NOT EXISTS notes (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			text TEXT NOT NULL,
			mime VARCHAR(100),
			language VARCHAR(35),
			translations JSONB,
			gedcom_xref VARCHAR(50),
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_notes_gedcom_xref ON notes(gedcom_xref);

		-- Submitters table (GEDCOM SUBM records for file provenance)
		CREATE TABLE IF NOT EXISTS submitters (
			id UUID PRIMARY KEY,
			name VARCHAR(200) NOT NULL,
			address JSONB,
			phone JSONB,
			email JSONB,
			language VARCHAR(50),
			media_id UUID,
			gedcom_xref VARCHAR(50),
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE INDEX IF NOT EXISTS idx_submitters_gedcom_xref ON submitters(gedcom_xref);

		-- Repositories table (GEDCOM REPO records for source document locations)
		CREATE TABLE IF NOT EXISTS repositories (
			id UUID PRIMARY KEY,
			name VARCHAR(200) NOT NULL,
			address JSONB,
			notes TEXT,
			gedcom_xref VARCHAR(50),
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE INDEX IF NOT EXISTS idx_repositories_gedcom_xref ON repositories(gedcom_xref);

		-- Place facts (ADR-009 §2), projected from PlaceUpdated. Main-only
		-- (PL-005): no branch_id, every branch reads main's facts.
		CREATE TABLE IF NOT EXISTS places (
			id UUID PRIMARY KEY,
			key TEXT NOT NULL UNIQUE,
			name TEXT,
			parent_key TEXT,
			latitude TEXT,
			longitude TEXT,
			coordinates_origin JSONB,
			version BIGINT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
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
			id UUID PRIMARY KEY,
			name VARCHAR(200) NOT NULL,
			start_year INTEGER NOT NULL,
			end_year INTEGER,
			category TEXT NOT NULL,
			countries JSONB,
			citations JSONB,
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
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
			place_id UUID NOT NULL,
			positional_key TEXT NOT NULL,
			form TEXT NOT NULL,
			PRIMARY KEY (place_id, positional_key)
		);

		CREATE TABLE IF NOT EXISTS place_external_ids (
			place_id UUID NOT NULL,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (place_id, sequence)
		);

		-- Family external identifiers (GEDCOM 7.0 EXID)
		-- Branch-aware (ADR-005): bucket-scoped by (family_id, branch_id); an empty
		-- branch bucket is a single deleted marker row. FK to families dropped.
		CREATE TABLE IF NOT EXISTS family_external_ids (
			family_id UUID NOT NULL,
			sequence INTEGER NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (family_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_family_external_ids_family ON family_external_ids(family_id, branch_id);
		CREATE INDEX IF NOT EXISTS idx_family_external_ids_branch ON family_external_ids(branch_id);

		-- Source external identifiers (GEDCOM 7.0 EXID)
		-- Branch-aware (#758): identity is (source_id, sequence, branch_id), the same
		-- per-parent bucket + empty-marker tombstone model as person_external_ids.
		-- The FK to sources(id) is dropped; DeleteSource cascades the bucket in code.
		CREATE TABLE IF NOT EXISTS source_external_ids (
			source_id UUID NOT NULL,
			sequence INTEGER NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (source_id, sequence, branch_id)
		);

		-- Citation external identifiers (#1175), e.g. an Ancestry _APID. Created
		-- branch-aware: the same per-parent bucket + empty-marker tombstone model
		-- as source_external_ids, with no FK; DeleteCitation and DeleteSource
		-- cascade the bucket in code.
		CREATE TABLE IF NOT EXISTS citation_external_ids (
			citation_id UUID NOT NULL,
			sequence INTEGER NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (citation_id, sequence, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_citation_external_ids_citation ON citation_external_ids(citation_id, branch_id);

		-- Repository external identifiers (GEDCOM 7.0 EXID)
		CREATE TABLE IF NOT EXISTS repository_external_ids (
			repository_id UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
			sequence INTEGER NOT NULL,
			value TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (repository_id, sequence)
		);

		CREATE INDEX IF NOT EXISTS idx_repository_external_ids_repository ON repository_external_ids(repository_id);

		-- Associations table (GEDCOM ASSO records for non-family relationships)
		-- FK references to persons(id) dropped: persons(id) is not unique under the
		-- branch overlay (ADR-005). Branch-aware (#757): (id, branch_id) row identity
		-- + deleted tombstone. The branch_id index is created by runBranchMigration,
		-- after the column is guaranteed to exist on an upgraded database.
		CREATE TABLE IF NOT EXISTS associations (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person_id UUID,
			person_name VARCHAR(200),
			family_id UUID,
			fact_type VARCHAR(100),
			fact_id UUID,
			associate_id UUID NOT NULL,
			associate_name VARCHAR(200),
			role VARCHAR(100) NOT NULL,
			phrase VARCHAR(500),
			notes TEXT,
			note_ids JSONB,
			gedcom_xref VARCHAR(50),
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_associations_person ON associations(person_id);
		CREATE INDEX IF NOT EXISTS idx_associations_associate ON associations(associate_id);
		CREATE INDEX IF NOT EXISTS idx_associations_role ON associations(role);

		-- Life events table (life events for persons and families).
		-- Named life_events, not events: the event log owns the events table and both
		-- stores can share one database (issue #733). Branch-aware (#757): (id,
		-- branch_id) row identity + deleted tombstone; see the associations note.
		CREATE TABLE IF NOT EXISTS life_events (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			owner_type VARCHAR(10) NOT NULL,
			owner_id UUID NOT NULL,
			fact_type VARCHAR(100) NOT NULL,
			date_raw VARCHAR(100),
			date_sort DATE,
			place VARCHAR(255),
			place_lat VARCHAR(20),
			place_long VARCHAR(20),
			address JSONB,
			description TEXT,
			cause TEXT,
			age VARCHAR(50),
			research_status VARCHAR(20),
			is_negated BOOLEAN NOT NULL DEFAULT FALSE,
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_life_events_owner ON life_events(owner_type, owner_id);
		CREATE INDEX IF NOT EXISTS idx_life_events_fact_type ON life_events(fact_type);

		-- Attributes table (person attributes)
		-- FK reference to persons(id) dropped (see associations note). Branch-aware
		-- (#757): (id, branch_id) row identity + deleted tombstone.
		CREATE TABLE IF NOT EXISTS attributes (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person_id UUID NOT NULL,
			fact_type VARCHAR(100) NOT NULL,
			value TEXT NOT NULL DEFAULT '',
			date_raw VARCHAR(100),
			date_sort DATE,
			place VARCHAR(255),
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_attributes_person ON attributes(person_id);
		CREATE INDEX IF NOT EXISTS idx_attributes_fact_type ON attributes(fact_type);

		-- LDS Ordinances table
		CREATE TABLE IF NOT EXISTS lds_ordinances (
			id UUID PRIMARY KEY,
			type VARCHAR(10) NOT NULL,
			type_label VARCHAR(50) NOT NULL,
			person_id UUID,
			person_name VARCHAR(200),
			family_id UUID,
			parent_family_id UUID,
			date_raw VARCHAR(100),
			date_sort DATE,
			place VARCHAR(255),
			place_lat TEXT,
			place_long TEXT,
			temple VARCHAR(10),
			status VARCHAR(20),
			status_date TEXT,
			status_time TEXT,
			notes TEXT,
			version BIGINT NOT NULL DEFAULT 1,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE INDEX IF NOT EXISTS idx_lds_ordinances_person ON lds_ordinances(person_id);
		CREATE INDEX IF NOT EXISTS idx_lds_ordinances_family ON lds_ordinances(family_id);
		CREATE INDEX IF NOT EXISTS idx_lds_ordinances_type ON lds_ordinances(type);

		-- Evidence analyses table
		-- Branch-aware (#760): (id, branch_id) row identity + deleted tombstone, like
		-- every GPS artifact table below. subject_id has no foreign key; DeletePerson
		-- and DeleteFamily cascade in code.
		CREATE TABLE IF NOT EXISTS evidence_analyses (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			fact_type VARCHAR(50) NOT NULL,
			subject_id UUID NOT NULL,
			citation_ids JSONB,
			conclusion TEXT NOT NULL,
			research_status VARCHAR(20),
			notes TEXT,
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_evidence_analyses_subject ON evidence_analyses(subject_id);
		CREATE INDEX IF NOT EXISTS idx_evidence_analyses_fact_type ON evidence_analyses(fact_type);

		-- Evidence conflicts table (branch-aware, #760)
		CREATE TABLE IF NOT EXISTS evidence_conflicts (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			fact_type VARCHAR(50) NOT NULL,
			subject_id UUID NOT NULL,
			analysis_ids JSONB,
			description TEXT NOT NULL,
			resolution TEXT,
			status VARCHAR(20) NOT NULL,
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_evidence_conflicts_subject ON evidence_conflicts(subject_id);
		CREATE INDEX IF NOT EXISTS idx_evidence_conflicts_status ON evidence_conflicts(status);

		-- Research logs table (branch-aware, #760)
		CREATE TABLE IF NOT EXISTS research_logs (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			subject_id UUID NOT NULL,
			subject_type VARCHAR(20) NOT NULL,
			repository VARCHAR(255) NOT NULL,
			search_description TEXT NOT NULL,
			outcome VARCHAR(20) NOT NULL,
			notes TEXT,
			search_date TIMESTAMPTZ NOT NULL,
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_research_logs_subject ON research_logs(subject_id);
		CREATE INDEX IF NOT EXISTS idx_research_logs_outcome ON research_logs(outcome);

		-- Proof summaries table (branch-aware, #760)
		CREATE TABLE IF NOT EXISTS proof_summaries (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			fact_type VARCHAR(50) NOT NULL,
			subject_id UUID NOT NULL,
			conclusion TEXT NOT NULL,
			argument TEXT NOT NULL,
			analysis_ids JSONB,
			research_status VARCHAR(20),
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_proof_summaries_subject ON proof_summaries(subject_id);
		CREATE INDEX IF NOT EXISTS idx_proof_summaries_fact_type ON proof_summaries(fact_type);

		-- Duplicate pairs marked "not a duplicate" (branch-aware, #1036); id is
		-- the pair id (domain.DuplicatePair.ID).
		CREATE TABLE IF NOT EXISTS duplicate_dismissals (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			person1_id UUID NOT NULL,
			person2_id UUID NOT NULL,
			reason TEXT,
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		-- Photo tags (ADR-015): a box on a photo in pixels of the original
		-- image, optionally naming the person in it. Branch-aware, created with
		-- its composite key. The box columns are box_* since left is a keyword.
		CREATE TABLE IF NOT EXISTS media_tags (
			id UUID NOT NULL,
			branch_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
			media_id UUID NOT NULL,
			person_id UUID,
			box_left INTEGER NOT NULL,
			box_top INTEGER NOT NULL,
			box_width INTEGER,
			box_height INTEGER,
			version BIGINT NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			deleted BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (id, branch_id)
		);

		CREATE INDEX IF NOT EXISTS idx_media_tags_media ON media_tags(media_id);
		CREATE INDEX IF NOT EXISTS idx_media_tags_person ON media_tags(person_id);

		-- Events whose projection failed after they were appended (#845).
		CREATE TABLE IF NOT EXISTS projection_failures (
			seq BIGSERIAL PRIMARY KEY,
			stream_id UUID NOT NULL,
			branch_id UUID NOT NULL,
			version BIGINT NOT NULL,
			event_type VARCHAR(100) NOT NULL,
			error TEXT NOT NULL,
			failed_at TIMESTAMPTZ NOT NULL
		);

		-- The state of a rebuild in progress (#845): the values no event
		-- carries, saved before the reset. ResetReadModel keeps it; a row means
		-- a rebuild has not finished.
		CREATE TABLE IF NOT EXISTS rebuild_state (
			id SMALLINT PRIMARY KEY CHECK (id = 1),
			state TEXT NOT NULL
		);

		-- The read-model schema version the tables were created at (#680,
		-- repository.ReadModelSchemaVersion). ResetReadModel keeps it.
		CREATE TABLE IF NOT EXISTS read_model_schema (
			id SMALLINT PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		);
	`)
	if err != nil {
		return err
	}

	// Run schema migrations for existing databases
	s.runMigrations()

	// Must run after runMigrations, whose branch migration gives a pre-#669
	// person_names its branch_id. Its error is FATAL: SavePersonName always
	// writes full_name, so a column left GENERATED would make every name
	// projection fail. See migratePersonNameFullName.
	return s.migratePersonNameFullName()
}

// renameLegacyEventsTable renames a pre-#733 read model events table to
// life_events, preserving its rows. It is idempotent and MUST run before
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
// Three details are load-bearing and must not be simplified away:
//
//   - The owner_type guard (eventsTableBelongsToReadModel). The event log
//     (eventstore.go) also owns a table named events, and ADR-002 puts both stores in
//     one database. Only the read model's table has an owner_type column, so probing
//     for it is what keeps this migration from renaming the event log's source of
//     truth out from under it. Do not treat a failed probe as "not legacy".
//   - The primary-key constraint rename. Constraint names are schema-global, so the
//     read model's id UUID PRIMARY KEY left behind an events_pkey that a table rename
//     does not touch. Without renaming it, the event log's own CREATE TABLE IF NOT
//     EXISTS events (id UUID PRIMARY KEY ...) in the same database fails with
//     "relation events_pkey already exists". The name is resolved from pg_constraint
//     rather than assumed to be events_pkey: a restored or renamed schema can differ.
//   - The single schema of reference. Every step here — the probe, the life_events
//     existence check, and the DDL — resolves against CURRENT_SCHEMA(), the schema
//     this store's own unqualified CREATE TABLE statements land in. An earlier form
//     mixed resolutions: it probed information_schema scoped to CURRENT_SCHEMA() but
//     tested life_events with to_regclass, which searches the WHOLE search_path. With
//     a DSN carrying search_path=app,public (lib/pq forwards it, so DATABASE_URL can
//     express it) a life_events in public suppressed the rename of app.events and
//     stranded its rows. The ALTER statements are schema-qualified for the same
//     reason: unqualified, they could resolve to another schema's events.
func (s *ReadModelStore) renameLegacyEventsTable() error {
	legacy, err := eventsTableBelongsToReadModel(context.Background(), s.db)
	if err != nil {
		return fmt.Errorf("check whether the events table belongs to the read model: %w", err)
	}
	if !legacy {
		// Fresh database, already migrated, or the table is the event log's: nothing to do.
		return nil
	}

	// CURRENT_SCHEMA() is NULL when the search_path names no existing schema. The
	// probe above could not have matched in that case, so reaching here with a NULL
	// means the schema vanished mid-migration; refuse rather than emit bare DDL.
	var schema sql.NullString
	if err := s.db.QueryRow(`SELECT CURRENT_SCHEMA()`).Scan(&schema); err != nil {
		return fmt.Errorf("resolve the current schema: %w", err)
	}
	if !schema.Valid {
		return fmt.Errorf("resolve the current schema: search_path names no existing schema")
	}
	qualifiedSchema := pq.QuoteIdentifier(schema.String)

	var lifeEventsExists bool
	if err := s.db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = $1 AND table_name = 'life_events'
		)`, schema.String).Scan(&lifeEventsExists); err != nil {
		return fmt.Errorf("check for an existing life_events table: %w", err)
	}
	if lifeEventsExists {
		return ErrConflictingEventsTables
	}

	// Postgres carries indexes across a table rename, so the old idx_events_* names
	// would end up attached to life_events beside the new idx_life_events_* ones.
	// An identifier cannot be a bind parameter, so schema-qualifying this DDL requires
	// building the statement as a string. Every interpolated part is either a literal
	// from the list below or an identifier passed through pq.QuoteIdentifier, which is
	// the correct defense for identifiers; no external value reaches these statements.
	for _, idx := range []string{"idx_events_owner", "idx_events_fact_type"} {
		// #nosec G201 -- idx comes from this fixed literal list and the schema from
		// pq.QuoteIdentifier over CURRENT_SCHEMA(); neither is user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if _, err := s.db.Exec(`DROP INDEX IF EXISTS ` + qualifiedSchema + `.` + pq.QuoteIdentifier(idx)); err != nil {
			return fmt.Errorf("drop stale read-model index %s: %w", idx, err)
		}
	}

	// #nosec G201 -- qualifiedSchema comes from pq.QuoteIdentifier over CURRENT_SCHEMA(), not user input.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := s.db.Exec(`ALTER TABLE ` + qualifiedSchema + `.events RENAME TO life_events`); err != nil {
		return fmt.Errorf("rename the read model's legacy events table to life_events: %w", err)
	}

	// Bound as $1, not interpolated: to_regclass takes the qualified name as a value.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	qualifiedTable := qualifiedSchema + `.life_events`
	var pkName string
	err = s.db.QueryRow(`
		SELECT conname FROM pg_constraint
		WHERE conrelid = to_regclass($1) AND contype = 'p'
	`, qualifiedTable).Scan(&pkName)
	if errors.Is(err, sql.ErrNoRows) {
		// No primary key to rename, so no events_pkey is occupying the name the event
		// log needs. Nothing failed; the rename is complete.
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolve the life_events primary key name: %w", err)
	}
	if pkName == "life_events_pkey" {
		return nil
	}
	// #nosec G201 -- pkName comes from pg_constraint for a fixed internal table, not user input.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := s.db.Exec(`ALTER TABLE ` + qualifiedTable + ` RENAME CONSTRAINT ` + pq.QuoteIdentifier(pkName) + ` TO life_events_pkey`); err != nil {
		return fmt.Errorf("rename the life_events primary key %s to life_events_pkey: %w", pkName, err)
	}
	return nil
}

// personFullNameExpr is the generated persons.full_name expression. It matches
// domain.JoinFullName: the given name and surname joined by one space, with no
// stray space when either is empty (#977).
const personFullNameExpr = `(CASE WHEN surname = '' THEN given_name WHEN given_name = '' THEN surname ELSE given_name || ' ' || surname END)`

// migratePersonFullName swaps an older persons.full_name expression (which always
// joined with a space, leaving "Given " for a person with no surname) for
// personFullNameExpr. Re-adding the generated column recomputes every existing
// row, so no replay is needed. Postgres stores the expression in its own
// normalized form, so the probe looks for the CASE rather than the exact text.
// The probe must change if personFullNameExpr ever drops its CASE.
// Logged, not swallowed: until it succeeds, full_name keeps the stray space.
// Unlike SQLite's transactional migration, which fails the open, this follows
// runMigrations' degrade-and-warn policy: the ALTER rewrites the table under an
// exclusive lock that can be blocked, and the old column is still readable.
func (s *ReadModelStore) migratePersonFullName() {
	var outdated bool
	if err := s.db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = CURRENT_SCHEMA() AND table_name = 'persons'
			  AND column_name = 'full_name' AND generation_expression NOT LIKE '%CASE%'
		)`).Scan(&outdated); err != nil {
		slog.Warn("read model migration: cannot inspect persons.full_name (#977)", "error", err)
		return
	}
	if !outdated {
		return
	}
	if _, err := s.db.Exec(`ALTER TABLE persons DROP COLUMN full_name,
		ADD COLUMN full_name VARCHAR(200) GENERATED ALWAYS AS ` + personFullNameExpr + ` STORED`); err != nil {
		slog.Warn("read model migration: cannot update persons.full_name; names without a surname or given name keep a stray space (#977)",
			"error", err)
	}
}

// migratePersonNameFullName turns an older generated person_names.full_name
// (given_name || ' ' || surname, which dropped the prefixes and suffix and left
// a stray space when a part was empty) into the plain column SavePersonName
// writes, and recomputes every existing row by the same rule (#1130, #985), so
// no replay is needed. It runs in one transaction and is a no-op once the
// column is no longer generated.
//
// Unlike runMigrations' degrade-and-warn migrations, every failure is returned
// and refuses the store, as SQLite's counterpart does: SavePersonName always
// binds full_name, which a still-generated column rejects, so a swallowed
// failure would make every name projection fail after its events were appended.
func (s *ReadModelStore) migratePersonNameFullName() error {
	var outdated bool
	if err := s.db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = CURRENT_SCHEMA() AND table_name = 'person_names'
			  AND column_name = 'full_name' AND is_generated = 'ALWAYS'
		)`).Scan(&outdated); err != nil {
		return fmt.Errorf("inspect person_names.full_name (#1130): %w", err)
	}
	if !outdated {
		return nil
	}
	if err := s.recomputePersonNameFullName(); err != nil {
		return fmt.Errorf("migrate person_names.full_name (#1130): %w", err)
	}
	return nil
}

// recomputePersonNameFullName is migratePersonNameFullName's transaction.
func (s *ReadModelStore) recomputePersonNameFullName() error {
	tx, err := repository.BeginStoreTx(context.Background(), s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`ALTER TABLE person_names DROP COLUMN full_name,
		ADD COLUMN full_name TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}

	rows, err := tx.Query(`SELECT id, branch_id, given_name, surname, COALESCE(name_prefix, ''),
		COALESCE(name_suffix, ''), COALESCE(surname_prefix, '') FROM person_names`)
	if err != nil {
		return err
	}
	type fullNameRow struct {
		id, branchID uuid.UUID
		fullName     string
	}
	var updates []fullNameRow
	for rows.Next() {
		var (
			u    fullNameRow
			name repository.PersonNameReadModel
		)
		if err := rows.Scan(&u.id, &u.branchID, &name.GivenName, &name.Surname,
			&name.NamePrefix, &name.NameSuffix, &name.SurnamePrefix); err != nil {
			rows.Close()
			return err
		}
		u.fullName = name.JoinFullName()
		updates = append(updates, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE person_names SET full_name = $1 WHERE id = $2 AND branch_id = $3`,
			u.fullName, u.id, u.branchID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// multilineTextColumns hold values gedcom-go v3.3.0 folds from CONT/CONC
// lines (#875), so they carry no length cap, matching SQLite's TEXT. Databases
// created before that have them as length-capped VARCHARs.
var multilineTextColumns = []struct{ table, column, widen string }{
	{"sources", "title", `ALTER TABLE sources ALTER COLUMN title TYPE TEXT`},
	{"sources", "author", `ALTER TABLE sources ALTER COLUMN author TYPE TEXT`},
	{"sources", "publisher", `ALTER TABLE sources ALTER COLUMN publisher TYPE TEXT`},
	{"citations", "source_title", `ALTER TABLE citations ALTER COLUMN source_title TYPE TEXT`},
	{"citations", "page", `ALTER TABLE citations ALTER COLUMN page TYPE TEXT`},
}

// migrateMultilineTextColumns widens each multilineTextColumns VARCHAR to TEXT.
// VARCHAR to TEXT is binary-coercible, so PostgreSQL rewrites neither the table
// nor its indexes. A column already TEXT is skipped, so reopening takes no lock.
// Failures follow runMigrations' degrade-and-warn policy and keep the cap.
func (s *ReadModelStore) migrateMultilineTextColumns() {
	for _, c := range multilineTextColumns {
		var dataType string
		if err := s.db.QueryRow(`
			SELECT data_type FROM information_schema.columns
			WHERE table_schema = CURRENT_SCHEMA() AND table_name = $1 AND column_name = $2`,
			c.table, c.column).Scan(&dataType); err != nil {
			slog.Warn("read model migration: cannot inspect column (#875)",
				"table", c.table, "column", c.column, "error", err)
			continue
		}
		if dataType != "character varying" {
			continue
		}
		if _, err := s.db.Exec(c.widen); err != nil {
			slog.Warn("read model migration: cannot widen column to TEXT; long multi-line values fail to project (#875)",
				"table", c.table, "column", c.column, "error", err)
		}
	}
}

// runMigrations applies schema changes for existing databases.
func (s *ReadModelStore) runMigrations() {
	s.migratePersonFullName()
	s.migrateMultilineTextColumns()

	// Add research_status column if it doesn't exist (for databases created before this column was added)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS research_status VARCHAR(20)`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_persons_research_status ON persons(research_status)`)

	// Add place coordinate columns for geographic features (issue #105)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS birth_place_lat VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS birth_place_long VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS death_place_lat VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS death_place_long VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS marriage_place_lat VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS marriage_place_long VARCHAR(20)`)

	// Add the origin of each coordinate pair (issue #1563); NULL reads as imported
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS birth_place_origin JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS death_place_origin JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS marriage_place_origin JSONB`)

	// Add brick wall columns for research tracking (issue #61)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS brick_wall_note TEXT DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS brick_wall_since TIMESTAMPTZ`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS brick_wall_resolved_at TIMESTAMPTZ`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_persons_brick_wall ON persons(brick_wall_since) WHERE brick_wall_since IS NOT NULL`)

	// Add is_negated column for negative assertions / NO tags (issue #222)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN IF NOT EXISTS is_negated BOOLEAN NOT NULL DEFAULT FALSE`)

	// Add the NOTEs nested under birth, death, marriage and life events (issue #1250)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS birth_notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS death_notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS marriage_notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN IF NOT EXISTS notes TEXT`)

	// Add the TYPE of an imported life event (issue #1276)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN IF NOT EXISTS type_detail TEXT`)

	// Mark the death life event holding the record DEAT's own detail (issue #1721)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN IF NOT EXISTS holds_record_detail BOOLEAN NOT NULL DEFAULT FALSE`)

	// Add the GEDCOM RESN of each record that has one, and the living rule's
	// projected inputs (ADR-008, issue #1412).
	for _, tbl := range []string{"persons", "families", "sources", "citations", "notes", "media"} {
		// #nosec G202 -- tbl comes from the fixed list above, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + tbl + ` ADD COLUMN IF NOT EXISTS restriction TEXT`)
	}
	// Link the copies of one imported OBJE record (issue #1478)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS group_id UUID`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_media_group ON media(group_id)`)
	// Where on its owner a GEDCOM media link sat (issue #1753)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS fact_type TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS fact_id UUID`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS citation_id UUID`)
	// An item's other places (issue #1973)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS more_places JSONB`)
	// The owner's profile photo (issue #1871)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS profile_photo BOOLEAN NOT NULL DEFAULT FALSE`)
	// The files' names in the media directory, in place of their bytes (ADR-020, issue #100)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS content_hash TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS thumbnail_hash TEXT`)
	// The record's identifiers in other systems and its DATE (issue #1569)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS external_ids JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE media ADD COLUMN IF NOT EXISTS date_raw TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS living_override TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS death_evidence BOOLEAN NOT NULL DEFAULT FALSE`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS living_ref_date DATE`)

	// Keep the xref a person or family was imported under (issue #1849)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS gedcom_xref TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS gedcom_xref TEXT`)

	// Keep an SLGC's family and an ordinance's status date (issue #1857).
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN IF NOT EXISTS parent_family_id UUID`)
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN IF NOT EXISTS status_date TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN IF NOT EXISTS place_lat TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN IF NOT EXISTS place_long TEXT`)

	// Keep the TIME beneath an ordinance's status date (issue #1938).
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN IF NOT EXISTS status_time TEXT`)

	// Keep an ordinance's NOTEs (issue #1982).
	_, _ = s.db.Exec(`ALTER TABLE lds_ordinances ADD COLUMN IF NOT EXISTS notes TEXT`)

	// Keep a citation's entry date, its GEDCOM DATA.DATE (issue #1853).
	_, _ = s.db.Exec(`ALTER TABLE citations ADD COLUMN IF NOT EXISTS entry_date TEXT`)

	// Keep a person's or family's REFNs and UIDs, as JSON lists (issue #1856).
	// No schema bump: no event logged before #1856 carries them, so a rebuild
	// would leave existing rows empty too; only a re-import fills them.
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS reference_numbers JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS uids JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS reference_numbers JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS uids JSONB`)

	// Keep the extension structures an import does not model, as JSON lists
	// (issue #1858). No schema bump, for the same reason as #1856's.
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS gedcom_extensions JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS gedcom_extensions JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN IF NOT EXISTS gedcom_extensions JSONB`)
	// A child link's PEDI PHRASE and NOTEs (issue #1977). No schema bump, for
	// the same reason as #1856's.
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN IF NOT EXISTS pedigree_phrase TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE family_children ADD COLUMN IF NOT EXISTS notes TEXT`)
	// An association under a person's or a family's event (issue #1981): its
	// owner is a person or a family, so person_id may be NULL. A database
	// before it is rebuilt (ReadModelSchemaVersion 6) and altered here.
	_, _ = s.db.Exec(`ALTER TABLE associations ALTER COLUMN person_id DROP NOT NULL`)
	_, _ = s.db.Exec(`ALTER TABLE associations ADD COLUMN IF NOT EXISTS family_id UUID`)
	_, _ = s.db.Exec(`ALTER TABLE associations ADD COLUMN IF NOT EXISTS fact_type VARCHAR(100)`)
	_, _ = s.db.Exec(`ALTER TABLE associations ADD COLUMN IF NOT EXISTS fact_id UUID`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_associations_family ON associations(family_id)`)
	_, _ = s.db.Exec(`ALTER TABLE citations ADD COLUMN IF NOT EXISTS gedcom_extensions JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE life_events ADD COLUMN IF NOT EXISTS gedcom_extensions JSONB`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN IF NOT EXISTS gedcom_extensions JSONB`)

	// Add the TYPE under birth, death and marriage (issue #1284)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS birth_type_detail TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE persons ADD COLUMN IF NOT EXISTS death_type_detail TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS marriage_type_detail TEXT`)

	// Add a family record's own NOTEs (issue #1267)
	_, _ = s.db.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS notes TEXT`)

	// Link a citation to the life event or attribute it cites (issue #1294)
	_, _ = s.db.Exec(`ALTER TABLE citations ADD COLUMN IF NOT EXISTS fact_id UUID`)

	// Link an evidence analysis, conflict or proof summary to the life event or
	// attribute it is about (issue #1304)
	_, _ = s.db.Exec(`ALTER TABLE evidence_analyses ADD COLUMN IF NOT EXISTS fact_id UUID`)
	_, _ = s.db.Exec(`ALTER TABLE evidence_conflicts ADD COLUMN IF NOT EXISTS fact_id UUID`)
	_, _ = s.db.Exec(`ALTER TABLE proof_summaries ADD COLUMN IF NOT EXISTS fact_id UUID`)

	// Add an imported attribute's place coordinates, NOTEs and TYPE (issue #1286)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN IF NOT EXISTS place_lat VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN IF NOT EXISTS place_long VARCHAR(20)`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN IF NOT EXISTS notes TEXT`)
	_, _ = s.db.Exec(`ALTER TABLE attributes ADD COLUMN IF NOT EXISTS type_detail TEXT`)

	// Add the place matching key beside each place text, filled from the text
	// by repository.PlaceKey on every save (ADR-009 §1, #1733).
	for _, col := range placeKeyColumns {
		// #nosec G202 -- table and column come from the fixed placeKeyColumns list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + col.table + ` ADD COLUMN IF NOT EXISTS ` + col.column + ` TEXT`)
		// #nosec G202 -- table and column come from the fixed placeKeyColumns list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_` + col.table + `_` + col.column + ` ON ` + col.table + `(` + col.column + `)`)
	}

	// Add the NOTEs under a person's GEDCOM NAME (issue #1165)
	_, _ = s.db.Exec(`ALTER TABLE person_names ADD COLUMN IF NOT EXISTS notes TEXT`)

	// Keep the GEDCOM NAME value a name was imported with (issue #1850)
	_, _ = s.db.Exec(`ALTER TABLE person_names ADD COLUMN IF NOT EXISTS gedcom_value TEXT`)

	// Keep a name's type phrase, the GEDCOM 7.0 TYPE PHRASE (issue #1983)
	_, _ = s.db.Exec(`ALTER TABLE person_names ADD COLUMN IF NOT EXISTS name_type_phrase TEXT`)

	// Add GEDCOM 7.0 shared-note (SNOTE) metadata columns (issue #225)
	_, _ = s.db.Exec(`ALTER TABLE notes ADD COLUMN IF NOT EXISTS mime VARCHAR(100)`)
	_, _ = s.db.Exec(`ALTER TABLE notes ADD COLUMN IF NOT EXISTS language VARCHAR(35)`)
	_, _ = s.db.Exec(`ALTER TABLE notes ADD COLUMN IF NOT EXISTS translations JSONB`)

	// Split family partner names and family-child names into given_name / surname (issue #483).
	// Wrapped in a single transaction so a mid-migration crash leaves either the pre-migration
	// or post-migration state, never a half-state where legacy columns are dropped before the
	// new ones are populated. SQLite-side does NOT drop the legacy columns (project convention
	// never drops columns on SQLite), so the two backends diverge intentionally here.
	if tx, err := repository.BeginStoreTx(context.Background(), s.db); err == nil {
		_, _ = tx.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS partner1_given_name VARCHAR(200)`)
		_, _ = tx.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS partner1_surname VARCHAR(200)`)
		_, _ = tx.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS partner2_given_name VARCHAR(200)`)
		_, _ = tx.Exec(`ALTER TABLE families ADD COLUMN IF NOT EXISTS partner2_surname VARCHAR(200)`)
		_, _ = tx.Exec(`ALTER TABLE family_children ADD COLUMN IF NOT EXISTS person_given_name VARCHAR(200)`)
		_, _ = tx.Exec(`ALTER TABLE family_children ADD COLUMN IF NOT EXISTS person_surname VARCHAR(200)`)

		// The backfill joins persons, which is branch-overlaid (ADR-005): with no branch
		// predicate the join is ambiguous once shadow rows exist and can copy a branch
		// row's name onto the main family (issue #756). Pin both sides to main. The
		// column adds repeat runBranchMigration's idempotent statements because this
		// transaction runs before it, so a pre-#669 database has no branch_id column yet
		// and the predicate below would abort the whole migration.
		//
		// The pin only prevents new bad copies; it cannot repair old ones. The IS NULL
		// guard that makes the backfill idempotent also makes it skip every row the
		// unpinned version already wrote, which is exactly the set that could be wrong.
		// The window is narrow: a family whose denormalized partner name was still NULL
		// at the moment shadow rows existed for that partner -- i.e. a database that ran
		// the #669 branch migration, then created a branch that edited the partner, and
		// only then ran this backfill for the first time. A repair migration is a larger
		// decision and is deliberately not attempted here.
		for _, t := range []string{"persons", "families", "family_children"} {
			_, _ = tx.Exec(`ALTER TABLE ` + t + ` ADD COLUMN IF NOT EXISTS branch_id UUID NOT NULL ` + mainBranchDefault)
		}

		// The split columns are no longer written or read: family reads resolve
		// member names from the person overlay (#1207), so they are not backfilled.

		// Drop legacy denormalized columns once the split is populated.
		_, _ = tx.Exec(`ALTER TABLE families DROP COLUMN IF EXISTS partner1_name, DROP COLUMN IF EXISTS partner2_name`)
		_, _ = tx.Exec(`ALTER TABLE family_children DROP COLUMN IF EXISTS person_name`)
		_ = tx.Commit()
	}

	// Add repository_id to sources for ID-based source→repository linkage (issue #525).
	_, _ = s.db.Exec(`ALTER TABLE sources ADD COLUMN IF NOT EXISTS repository_id UUID`)

	// A place's explicit parent (ADR-009 §4, #1737).
	_, _ = s.db.Exec(`ALTER TABLE places ADD COLUMN IF NOT EXISTS parent_key TEXT`)

	// Branch-aware read model (ADR-005 / issue #669). Add branch_id + deleted to
	// each slice table, drop cross-table FKs to persons(id)/families(id) (no longer
	// unique under the overlay), and re-key each table on a (…, branch_id) composite
	// PK. Existing rows backfill to the reserved main branch id (uuid.Nil) via the
	// column default. Best-effort like the migrations above: errors are ignored so a
	// DB already at the target shape is left untouched.
	s.runBranchMigration()
}

// runBranchMigration migrates an existing database to the branch-aware slice
// schema (ADR-005). Each table is migrated in its own transaction so a crash
// leaves the table either wholly pre- or post-migration. FK drops must precede
// the persons/families PK swap because a PK cannot be dropped while referenced.
func (s *ReadModelStore) runBranchMigration() {
	// Drop every foreign key that references persons(id) or families(id); these
	// span slice and non-slice tables. Done first (outside the per-table PK swaps)
	// so the referenced PKs are free to change.
	dropFKs := []string{
		`ALTER TABLE families DROP CONSTRAINT IF EXISTS families_partner1_id_fkey`,
		`ALTER TABLE families DROP CONSTRAINT IF EXISTS families_partner2_id_fkey`,
		`ALTER TABLE family_children DROP CONSTRAINT IF EXISTS family_children_family_id_fkey`,
		`ALTER TABLE family_children DROP CONSTRAINT IF EXISTS family_children_person_id_fkey`,
		`ALTER TABLE pedigree_edges DROP CONSTRAINT IF EXISTS pedigree_edges_person_id_fkey`,
		`ALTER TABLE pedigree_edges DROP CONSTRAINT IF EXISTS pedigree_edges_father_id_fkey`,
		`ALTER TABLE pedigree_edges DROP CONSTRAINT IF EXISTS pedigree_edges_mother_id_fkey`,
		`ALTER TABLE person_names DROP CONSTRAINT IF EXISTS person_names_person_id_fkey`,
		`ALTER TABLE person_external_ids DROP CONSTRAINT IF EXISTS person_external_ids_person_id_fkey`,
		`ALTER TABLE family_external_ids DROP CONSTRAINT IF EXISTS family_external_ids_family_id_fkey`,
		`ALTER TABLE associations DROP CONSTRAINT IF EXISTS associations_person_id_fkey`,
		`ALTER TABLE associations DROP CONSTRAINT IF EXISTS associations_associate_id_fkey`,
		`ALTER TABLE attributes DROP CONSTRAINT IF EXISTS attributes_person_id_fkey`,
		// Evidence (#758): sources(id) stops being unique once it joins the overlay,
		// so the FKs referencing it go before its primary key is swapped.
		`ALTER TABLE citations DROP CONSTRAINT IF EXISTS citations_source_id_fkey`,
		`ALTER TABLE source_external_ids DROP CONSTRAINT IF EXISTS source_external_ids_source_id_fkey`,
	}
	for _, stmt := range dropFKs {
		_, _ = s.db.Exec(stmt)
	}

	// Per-table: add branch_id + deleted, then swap the primary key to include
	// branch_id. slicePK lists the non-branch key columns of each table's new PK.
	type sliceTable struct {
		name string
		pk   string // comma-separated key columns excluding branch_id
	}
	tables := []sliceTable{
		{"persons", "id"},
		{"families", "id"},
		{"family_children", "family_id, person_id"},
		{"pedigree_edges", "person_id"},
		{"person_names", "id"},
		{"person_external_ids", "person_id, sequence"},
		{"family_external_ids", "family_id, sequence"},
		// Person/family facts (#757).
		{"life_events", "id"},
		{"attributes", "id"},
		{"associations", "id"},
		// Evidence (#758).
		{"sources", "id"},
		{"source_external_ids", "source_id, sequence"},
		{"citations", "id"},
		{"notes", "id"},
		// Media metadata (#759).
		{"media", "id"},
		// GPS artifacts (#760).
		{"evidence_analyses", "id"},
		{"evidence_conflicts", "id"},
		{"research_logs", "id"},
		{"proof_summaries", "id"},
	}
	for _, t := range tables {
		// Column adds are idempotent and safe outside a transaction.
		// #nosec G202 -- t.name comes from the fixed `tables` literal above and
		// mainBranchDefault is a package constant; no external input reaches this DDL.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + t.name + ` ADD COLUMN IF NOT EXISTS branch_id UUID NOT NULL ` + mainBranchDefault)
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`ALTER TABLE ` + t.name + ` ADD COLUMN IF NOT EXISTS deleted BOOLEAN NOT NULL DEFAULT FALSE`)

		// Already the target shape? Nothing to do. Checked explicitly so the swap
		// below is only attempted when it is actually needed, and so "already
		// migrated" is not indistinguishable from "swap failed".
		var branchInPK bool
		if err := s.db.QueryRow(`
			SELECT EXISTS (
				SELECT 1 FROM pg_index i
				JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
				WHERE i.indrelid = $1::regclass AND i.indisprimary AND a.attname = 'branch_id'
			)`, t.name).Scan(&branchInPK); err != nil {
			slog.Warn("read model migration: cannot inspect primary key; branch writes may fail until the read model is rebuilt (see issue #680)",
				"table", t.name, "error", err)
			continue
		}
		if branchInPK {
			continue
		}

		// Swap the PK atomically. Resolve the constraint name from the catalog
		// rather than assuming the default <table>_pkey: a restored or renamed
		// schema can carry a different name, in which case a DROP CONSTRAINT IF
		// EXISTS <table>_pkey is a silent no-op and the following ADD PRIMARY KEY
		// fails with "multiple primary keys are not allowed" — leaving the table on
		// its single-column key while every writer uses ON CONFLICT (…, branch_id).
		// Failures are logged, never swallowed, so a half-migrated database is
		// visible at startup instead of surfacing later as opaque projection errors.
		var pkName string
		if err := s.db.QueryRow(`
			SELECT conname FROM pg_constraint
			WHERE conrelid = $1::regclass AND contype = 'p'
		`, t.name).Scan(&pkName); err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("read model migration: cannot resolve primary key name; branch writes may fail until the read model is rebuilt (see issue #680)",
				"table", t.name, "error", err)
			continue
		}

		tx, err := repository.BeginStoreTx(context.Background(), s.db)
		if err != nil {
			slog.Warn("read model migration: cannot begin primary key swap", "table", t.name, "error", err)
			continue
		}
		if pkName != "" {
			// #nosec G201 -- pkName comes from pg_constraint for a fixed internal table, not user input.
			if _, err := tx.Exec(`ALTER TABLE ` + t.name + ` DROP CONSTRAINT ` + pq.QuoteIdentifier(pkName)); err != nil {
				_ = tx.Rollback()
				slog.Warn("read model migration: dropping old primary key failed; branch writes may fail until the read model is rebuilt (see issue #680)",
					"table", t.name, "constraint", pkName, "error", err)
				continue
			}
		}
		if _, err := tx.Exec(`ALTER TABLE ` + t.name + ` ADD PRIMARY KEY (` + t.pk + `, branch_id)`); err != nil {
			_ = tx.Rollback()
			slog.Warn("read model migration: adding composite primary key failed; branch writes may fail until the read model is rebuilt (see issue #680)",
				"table", t.name, "error", err)
			continue
		}
		if err := tx.Commit(); err != nil {
			slog.Warn("read model migration: committing primary key swap failed", "table", t.name, "error", err)
		}
	}

	// Refresh the collection-table indexes to include branch_id (the overlay filters
	// on parent + branch). Old single-column variants are replaced.
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_person_names_person`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_person_names_person ON person_names(person_id, branch_id)`)
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_person_external_ids_person`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_person_external_ids_person ON person_external_ids(person_id, branch_id)`)
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_family_external_ids_family`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_family_external_ids_family ON family_external_ids(family_id, branch_id)`)
	_, _ = s.db.Exec(`DROP INDEX IF EXISTS idx_source_external_ids_source`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_source_external_ids_source ON source_external_ids(source_id, branch_id)`)

	// Media (#759): a branch shadow row of a mainline item stores no bytes, so
	// file_data can no longer be NOT NULL. Logged, not swallowed: until it
	// succeeds every branch edit of mainline media fails its insert.
	if _, err := s.db.Exec(`ALTER TABLE media ALTER COLUMN file_data DROP NOT NULL`); err != nil {
		slog.Warn("read model migration: cannot make media.file_data nullable; branch media edits will fail until the read model is rebuilt (see issue #680)",
			"error", err)
	}

	// Secondary indexes leading with branch_id so PurgeBranch's DELETE ... WHERE
	// branch_id = ? (and the overlay's branch_id IN filter) is index-driven rather
	// than a full-table scan; the composite PK leads with id, so branch_id alone is
	// otherwise unindexed (issue #669).
	for _, tbl := range branchScopedTables {
		// #nosec G202 -- tbl comes from the fixed branchScopedTables list, not user input.
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_` + tbl + `_branch ON ` + tbl + `(branch_id)`)
	}
}

// branchScopedTables are every read-model table carrying branch_id/deleted: the
// seven #669 slice tables, the three person/family fact tables (#757), the
// four evidence tables (#758), media (#759) and the four GPS artifact tables
// (#760). PurgeBranch drops a branch's rows from each, and runBranchMigration
// gives each its branch_id-leading index.
var branchScopedTables = []string{
	"persons", "person_names", "person_external_ids",
	"families", "family_external_ids", "family_children", "pedigree_edges",
	"life_events", "attributes", "associations",
	"sources", "source_external_ids", "citations", "notes",
	"media",
	"evidence_analyses", "evidence_conflicts", "research_logs", "proof_summaries",
	"duplicate_dismissals",  // #1036; created with its composite key
	"citation_external_ids", // #1175; created with its composite key
	"media_tags",            // ADR-015; created with its composite key
}

// mainBranchDefault is the column default that backfills existing rows to the
// reserved main branch id (domain.MainBranchID / uuid.Nil) when branch_id is added
// to a slice table. A DDL default cannot be parameterized, so the literal is kept
// here rather than repeated at each ALTER TABLE.
const mainBranchDefault = `DEFAULT '00000000-0000-0000-0000-000000000000'`

// Column lists for the branch overlay queries (ADR-005). The overlay resolves a
// branch's view of a slice table in a single set-based query: an inner
// SELECT DISTINCT ON (<identity>) picks the branch's row over main's for each
// identity, and an OUTER "WHERE NOT deleted" drops identities whose winning row
// is a tombstone (so a branch tombstone suppresses the main fallback). The NOT
// deleted filter must be applied AFTER the DISTINCT ON, not inside it.
const (
	// personSelectCols is scanPerson's column order (unaliased).
	personSelectCols = `id, given_name, surname, full_name, gender,
		birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
		death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
		notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
		restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
		version, updated_at`

	// personInsertCols is personSelectCols without the generated full_name column,
	// for INSERT ... SELECT (a generated column cannot be written).
	personInsertCols = `id, given_name, surname, gender,
		birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
		death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
		notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
		restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
		version, updated_at`

	// personNameSelectCols is scanPersonName's column order (unaliased).
	personNameSelectCols = `id, person_id, given_name, surname, full_name, name_prefix, name_suffix,
		surname_prefix, nickname, name_type, name_type_phrase, is_primary, notes, gedcom_value, updated_at`

	// personNameOverlayCols are the person_names columns SearchPersons needs from
	// the resolved rpn CTE (matching against alternate names). Search matches an
	// alternate name's given name and surname joined as persons.full_name is
	// (search_name), not its displayed full_name with prefixes and suffix.
	personNameOverlayCols = `id, person_id, given_name, surname, ` + personFullNameExpr + ` AS search_name, nickname, is_primary, search_vector`

	// familySelectCols is scanFamily's column order (unaliased). The partner
	// name columns are legacy and no longer read or written: reads resolve the
	// names from the persons (#1207).
	familySelectCols = `id, partner1_id, partner2_id,
		relationship_type, marriage_date_raw, marriage_date_sort, marriage_place,
		marriage_place_lat, marriage_place_long, marriage_place_origin, marriage_notes, marriage_type_detail, notes, restriction, gedcom_xref, reference_numbers, uids, gedcom_extensions,
		child_count, version, updated_at`

	// familyChildSelectCols matches GetFamilyChildren's scan order (unaliased);
	// the person names are resolved, not read (#1207).
	familyChildSelectCols = `family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, gedcom_extensions`

	// pedigreeSelectCols matches GetPedigreeEdge's scan order (unaliased); the
	// parent names are resolved, not read (#1207).
	pedigreeSelectCols = `person_id, father_id, mother_id`
)

// GetPerson retrieves a person by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetPerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.PersonReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+personSelectCols+` FROM (
			SELECT DISTINCT ON (id) `+personSelectCols+`, deleted
			FROM persons WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o WHERE NOT deleted
	`, id, branchID.UUID(), domain.MainBranchID.UUID())

	return scanPerson(row)
}

// ListPersons returns a paginated list of persons within the branch overlay (ADR-005).
func (s *ReadModelStore) ListPersons(ctx context.Context, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	// Main-scope fast path (issue #669): main never shadows itself, so persons holds
	// exactly one row per id. The DISTINCT ON overlay is then pure overhead that also
	// materializes+sorts the whole table before ORDER BY/LIMIT can apply, defeating
	// index-driven pagination. Query persons directly so the planner can use the
	// sort/filter indexes and short-circuit at LIMIT. Non-main keeps the overlay.
	var cte, fromSrc string
	var conds []string
	var args []any
	var paramNum int
	if opts.BranchID.IsMain() {
		fromSrc = "persons"
		conds = append(conds, "branch_id = $1 AND NOT deleted")
		args = []any{domain.MainBranchID.UUID()}
		paramNum = 2
	} else {
		fromSrc = "resolved"
		cte = `WITH resolved AS (
			SELECT ` + personSelectCols + ` FROM (
				SELECT DISTINCT ON (id) ` + personSelectCols + `, deleted
				FROM persons WHERE branch_id IN ($1, $2)
				ORDER BY id, (branch_id = $1) DESC
			) o WHERE NOT deleted
		)`
		args = []any{opts.BranchID.UUID(), domain.MainBranchID.UUID()}
		paramNum = 3
	}

	// Protected people are excluded in the query, so the total counts only
	// the people listed (ADR-008 §5).
	conds = append(conds, privacySQL.PersonConds(opts.Privacy)...)

	// research_status filter (params continue after branch/main).
	if opts.ResearchStatus != nil {
		switch *opts.ResearchStatus {
		case "unset":
			conds = append(conds, "(research_status IS NULL OR research_status = '')")
		case "unassessed":
			conds = append(conds, "(research_status IS NULL OR research_status IN ('', 'unknown'))")
		default:
			conds = append(conds, fmt.Sprintf("research_status = $%d", paramNum))
			args = append(args, *opts.ResearchStatus)
			paramNum++
		}
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	// Count total (with filter if present)
	var total int
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query -- whereClause uses parameterized placeholders, not user input
	countQuery := cte + " SELECT COUNT(*) FROM " + fromSrc + " " + whereClause
	err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&total)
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
	// #nosec G201 G202 -- orderColumn/orderDir are validated via switch/if above; cte/personSelectCols/fromSrc are internal SQL fragments, not user input
	query := cte + fmt.Sprintf(`
		SELECT `+personSelectCols+`
		FROM `+fromSrc+`
		%s
		ORDER BY %s %s NULLS LAST, given_name %s, id %s
		LIMIT $%d OFFSET $%d
	`, whereClause, orderColumn, orderDir, orderDir, orderDir, paramNum, paramNum+1)

	// Build args: branch/main + where args + limit + offset
	queryArgs := append(args, opts.Limit, opts.Offset)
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

// searchQueryParams tracks parameterized query building state.
type searchQueryParams struct {
	args   []any
	paramN int
}

func (p *searchQueryParams) add(val any) int {
	n := p.paramN
	p.args = append(p.args, val)
	p.paramN++
	return n
}

const personCols = `p.id, p.given_name, p.surname, p.full_name, p.gender,
	p.birth_date_raw, p.birth_date_sort, p.birth_place, p.birth_place_lat, p.birth_place_long, p.birth_place_origin,
	p.death_date_raw, p.death_date_sort, p.death_place, p.death_place_lat, p.death_place_long, p.death_place_origin,
	p.notes, p.birth_notes, p.death_notes, p.birth_type_detail, p.death_type_detail, p.research_status, p.brick_wall_note, p.brick_wall_since, p.brick_wall_resolved_at,
	p.restriction, p.living_override, p.death_evidence, p.living_ref_date, p.gedcom_xref, p.reference_numbers, p.uids, p.gedcom_extensions,
	p.version, p.updated_at`

// SearchPersons searches for persons by name, date, and place using tsvector,
// trigram similarity, and Soundex matching. Also searches person_names for alternate names.
// All provided filters are ANDed together.
func (s *ReadModelStore) SearchPersons(ctx context.Context, opts repository.SearchOptions) ([]repository.PersonReadModel, int, error) {
	if opts.Limit <= 0 {
		opts.Limit = 20
	}
	if opts.Limit > 100 {
		opts.Limit = 100
	}
	opts.Offset = max(opts.Offset, 0)

	hasQuery := strings.TrimSpace(opts.Query) != ""
	hasDateFilter := opts.BirthDateFrom != nil || opts.BirthDateTo != nil ||
		opts.DeathDateFrom != nil || opts.DeathDateTo != nil
	hasPlaceFilter := strings.TrimSpace(opts.BirthPlace) != "" || strings.TrimSpace(opts.DeathPlace) != ""

	if !hasQuery && !hasDateFilter && !hasPlaceFilter {
		return nil, 0, nil
	}

	var qb strings.Builder
	params := &searchQueryParams{paramN: 1}

	// Resolve the branch overlay of persons (rp) and person_names (rpn) up front so
	// all matching runs against the branch's view, never the raw tables (ADR-005).
	// $branch/$main are the first two params; the name-match CTE and filters below
	// read from rp/rpn. This keeps the whole search a single set-based statement.
	branchN := params.add(opts.BranchID.UUID())
	if opts.BranchID.IsMain() {
		// Main fast path (issue #669): main never shadows itself, so rp/rpn are the
		// raw main-scoped rows and matching can use the GIN/trigram indexes directly
		// instead of paying the DISTINCT ON overlay's materialize+sort.
		writeResolvedPersonCTEsMain(&qb, branchN, opts.Privacy)
	} else {
		mainN := params.add(domain.MainBranchID.UUID())
		writeResolvedPersonCTEs(&qb, branchN, mainN, opts.Privacy)
	}

	if hasQuery {
		writeNameMatchCTE(&qb, opts, params)
		writeDedupSelect(&qb)
	} else {
		fmt.Fprintf(&qb, ` SELECT %s FROM rp p`, personCols)
	}

	writeDatePlaceFilters(&qb, opts, params)

	// The total counts every match, whatever the page (#902).
	var total int
	// #nosec G202 -- qb holds internal SQL fragments with $n placeholders, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	countQuery := "SELECT COUNT(*) FROM (" + qb.String() + ") matches"
	if err := s.db.QueryRowContext(ctx, countQuery, params.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count search persons: %w", err)
	}

	writeOrderBy(&qb, opts, hasQuery)
	limitN := params.add(opts.Limit)
	fmt.Fprintf(&qb, " LIMIT $%d OFFSET $%d", limitN, params.add(opts.Offset))

	rows, err := s.db.QueryContext(ctx, qb.String(), params.args...)
	if err != nil {
		return nil, 0, fmt.Errorf("search persons: %w", err)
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

// writeResolvedPersonCTEs writes the leading "WITH rp AS (...), rpn AS (...)"
// clause that resolves the branch overlay of persons and person_names for
// SearchPersons. branchN/mainN are the $-placeholder numbers for the branch and
// main ids. Downstream clauses read from rp/rpn instead of the raw tables so the
// entire search resolves the overlay in one set-based statement (no per-row
// branch lookups). When branch == main this collapses to the main rows.
func writeResolvedPersonCTEs(qb *strings.Builder, branchN, mainN int, privacy repository.Privacy) {
	// rp also carries search_vector (needed by the full-text match), which
	// personSelectCols omits; the final SELECT only reads personCols so the extra
	// column is harmless.
	fmt.Fprintf(qb, `WITH rp AS (
		SELECT %s, search_vector FROM (
			SELECT DISTINCT ON (id) %s, search_vector, deleted
			FROM persons WHERE branch_id IN ($%d, $%d)
			ORDER BY id, (branch_id = $%d) DESC
		) o WHERE NOT deleted%s
	), rpn AS (
		SELECT %s FROM (
			SELECT DISTINCT ON (id) %s, deleted
			FROM person_names WHERE branch_id IN ($%d, $%d)
			ORDER BY id, (branch_id = $%d) DESC
		) o WHERE NOT deleted
	)`, personSelectCols, personSelectCols, branchN, mainN, branchN, privacySQL.Person(privacy),
		personNameOverlayCols, personNameOverlayCols, branchN, mainN, branchN)
}

// writeResolvedPersonCTEsMain is the main-scope fast path for
// writeResolvedPersonCTEs (issue #669). For MainBranchID there is exactly one row
// per id, so the DISTINCT ON overlay is skipped: rp/rpn are the raw rows filtered
// to the main branch (tombstones excluded), letting the full-text/trigram indexes
// drive matching. branchN is the $-placeholder for the main branch id.
func writeResolvedPersonCTEsMain(qb *strings.Builder, branchN int, privacy repository.Privacy) {
	// NOT MATERIALIZED: matched_persons references rp twice (direct match + the
	// rp JOIN rpn alt-name branch), which would otherwise trigger Postgres 12+'s
	// default to materialize a CTE used 2+ times. Materializing rp forces a full
	// branch-filtered scan of persons before the text predicates run, defeating the
	// GIN/trigram/tsvector indexes. Inlining pushes those predicates down to the base
	// tables so the indexes drive matching. Safe here because these are plain
	// branch-filtered selects; the non-main overlay's DISTINCT ON is left to
	// materialize (see writeResolvedPersonCTEs).
	fmt.Fprintf(qb, `WITH rp AS NOT MATERIALIZED (
		SELECT %s, search_vector FROM persons WHERE branch_id = $%d AND NOT deleted%s
	), rpn AS NOT MATERIALIZED (
		SELECT %s FROM person_names WHERE branch_id = $%d AND NOT deleted
	)`, personSelectCols, branchN, privacySQL.Person(privacy), personNameOverlayCols, branchN)
}

// writeNameMatchCTE appends the matched_persons CTE for name matching (fuzzy,
// soundex, or full-text). It runs against the resolved rp/rpn CTEs written by
// writeResolvedPersonCTEs, so it opens with ", matched_persons AS (".
func writeNameMatchCTE(qb *strings.Builder, opts repository.SearchOptions, params *searchQueryParams) {
	query := strings.TrimSpace(opts.Query)
	n := params.add(query)

	switch {
	case opts.Fuzzy:
		fmt.Fprintf(qb, `, matched_persons AS (
			SELECT %s, TRUE as is_primary,
				GREATEST(similarity(p.given_name, $%d), similarity(p.surname, $%d), similarity(p.full_name, $%d)) as rank_score
			FROM rp p
			WHERE p.given_name %% $%d OR p.surname %% $%d OR p.full_name %% $%d
			UNION
			SELECT %s, pn.is_primary,
				GREATEST(similarity(pn.given_name, $%d), similarity(pn.surname, $%d), similarity(pn.search_name, $%d), similarity(COALESCE(pn.nickname, ''), $%d)) as rank_score
			FROM rp p JOIN rpn pn ON p.id = pn.person_id
			WHERE pn.given_name %% $%d OR pn.surname %% $%d OR pn.search_name %% $%d OR pn.nickname %% $%d
		)`, personCols, n, n, n, n, n, n,
			personCols, n, n, n, n, n, n, n, n)

	case opts.Soundex:
		fmt.Fprintf(qb, `, matched_persons AS (
			SELECT %s, TRUE as is_primary,
				GREATEST(difference(p.given_name, $%d), difference(p.surname, $%d))::float as rank_score
			FROM rp p
			WHERE difference(p.given_name, $%d) >= 3 OR difference(p.surname, $%d) >= 3
			UNION
			SELECT %s, pn.is_primary,
				GREATEST(difference(pn.given_name, $%d), difference(pn.surname, $%d))::float as rank_score
			FROM rp p JOIN rpn pn ON p.id = pn.person_id
			WHERE difference(pn.given_name, $%d) >= 3 OR difference(pn.surname, $%d) >= 3
		)`, personCols, n, n, n, n,
			personCols, n, n, n, n)

	default:
		fmt.Fprintf(qb, `, matched_persons AS (
			SELECT %s, TRUE as is_primary,
				ts_rank(p.search_vector, plainto_tsquery('english', $%d)) as rank_score
			FROM rp p
			WHERE p.search_vector @@ plainto_tsquery('english', $%d) OR p.full_name ILIKE '%%' || $%d || '%%'
			UNION
			SELECT %s, pn.is_primary,
				ts_rank(pn.search_vector, plainto_tsquery('english', $%d)) as rank_score
			FROM rp p JOIN rpn pn ON p.id = pn.person_id
			WHERE pn.search_vector @@ plainto_tsquery('english', $%d) OR pn.search_name ILIKE '%%' || $%d || '%%' OR pn.nickname ILIKE '%%' || $%d || '%%'
		)`, personCols, n, n, n,
			personCols, n, n, n, n)
	}
}

// writeDedupSelect writes the deduplication CTE and final SELECT.
func writeDedupSelect(qb *strings.Builder) {
	qb.WriteString(`, deduped AS (
		SELECT DISTINCT ON (id) id, given_name, surname, full_name, gender,
			birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
			death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
			notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
		restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
			version, updated_at, rank_score
		FROM matched_persons
		ORDER BY id, is_primary DESC, rank_score DESC
	)
	SELECT id, given_name, surname, full_name, gender,
		birth_date_raw, birth_date_sort, birth_place, birth_place_lat, birth_place_long, birth_place_origin,
		death_date_raw, death_date_sort, death_place, death_place_lat, death_place_long, death_place_origin,
		notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status, brick_wall_note, brick_wall_since, brick_wall_resolved_at,
		restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
		version, updated_at
	FROM deduped p`)
}

// writeDatePlaceFilters appends WHERE clauses for date and place filters.
func writeDatePlaceFilters(qb *strings.Builder, opts repository.SearchOptions, params *searchQueryParams) {
	var filters []string

	if opts.BirthDateFrom != nil {
		filters = append(filters, fmt.Sprintf("p.birth_date_sort >= $%d", params.add(*opts.BirthDateFrom)))
	}
	if opts.BirthDateTo != nil {
		filters = append(filters, fmt.Sprintf("p.birth_date_sort <= $%d", params.add(*opts.BirthDateTo)))
	}
	if opts.DeathDateFrom != nil {
		filters = append(filters, fmt.Sprintf("p.death_date_sort >= $%d", params.add(*opts.DeathDateFrom)))
	}
	if opts.DeathDateTo != nil {
		filters = append(filters, fmt.Sprintf("p.death_date_sort <= $%d", params.add(*opts.DeathDateTo)))
	}
	if bp := strings.TrimSpace(opts.BirthPlace); bp != "" {
		filters = append(filters, fmt.Sprintf("p.birth_place ILIKE '%%' || $%d || '%%'", params.add(bp)))
	}
	if dp := strings.TrimSpace(opts.DeathPlace); dp != "" {
		filters = append(filters, fmt.Sprintf("p.death_place ILIKE '%%' || $%d || '%%'", params.add(dp)))
	}

	if len(filters) > 0 {
		qb.WriteString(" WHERE " + strings.Join(filters, " AND "))
	}
}

// writeOrderBy appends the ORDER BY clause based on sort options. Every order
// ends on id so offset pages never overlap or skip a match (#902).
func writeOrderBy(qb *strings.Builder, opts repository.SearchOptions, hasQuery bool) {
	orderDir := strings.ToUpper(opts.Order)
	if orderDir != "ASC" && orderDir != "DESC" {
		orderDir = ""
	}

	switch opts.Sort {
	case "name":
		if orderDir == "" {
			orderDir = "ASC"
		}
		fmt.Fprintf(qb, " ORDER BY p.surname %s, p.given_name %s, p.id %s", orderDir, orderDir, orderDir)
	case "birth_date":
		if orderDir == "" {
			orderDir = "ASC"
		}
		fmt.Fprintf(qb, " ORDER BY p.birth_date_sort %s NULLS LAST, p.id %s", orderDir, orderDir)
	case "death_date":
		if orderDir == "" {
			orderDir = "ASC"
		}
		fmt.Fprintf(qb, " ORDER BY p.death_date_sort %s NULLS LAST, p.id %s", orderDir, orderDir)
	default:
		if hasQuery {
			if orderDir == "" {
				orderDir = "DESC"
			}
			// Ties break on name then id, always ascending, so the people that
			// make the limit are deterministic; the SQLite store breaks fuzzy
			// score ties the same way (DB-005).
			fmt.Fprintf(qb, " ORDER BY rank_score %s, p.surname ASC, p.given_name ASC, p.id ASC", orderDir)
		} else {
			if orderDir == "" {
				orderDir = "ASC"
			}
			fmt.Fprintf(qb, " ORDER BY p.surname %s, p.given_name %s, p.id %s", orderDir, orderDir, orderDir)
		}
	}
}

// SavePerson saves or updates a person on the given branch (ADR-005). The row is
// keyed by (id, branch_id); a save always clears any prior tombstone (deleted).
func (s *ReadModelStore) SavePerson(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO persons (id, branch_id, given_name, surname, gender, birth_date_raw, birth_date_sort, birth_place,
							 birth_place_lat, birth_place_long, birth_place_origin, death_date_raw, death_date_sort, death_place,
							 death_place_lat, death_place_long, death_place_origin, notes, birth_notes, death_notes, birth_type_detail, death_type_detail, research_status,
							 brick_wall_note, brick_wall_since, brick_wall_resolved_at,
							 restriction, living_override, death_evidence, living_ref_date, gedcom_xref, reference_numbers, uids, gedcom_extensions,
							 version, updated_at, birth_place_key, death_place_key, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, FALSE)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			given_name = EXCLUDED.given_name,
			surname = EXCLUDED.surname,
			gender = EXCLUDED.gender,
			birth_date_raw = EXCLUDED.birth_date_raw,
			birth_date_sort = EXCLUDED.birth_date_sort,
			birth_place = EXCLUDED.birth_place,
			birth_place_lat = EXCLUDED.birth_place_lat,
			birth_place_long = EXCLUDED.birth_place_long,
			birth_place_origin = EXCLUDED.birth_place_origin,
			death_date_raw = EXCLUDED.death_date_raw,
			death_date_sort = EXCLUDED.death_date_sort,
			death_place = EXCLUDED.death_place,
			death_place_lat = EXCLUDED.death_place_lat,
			death_place_long = EXCLUDED.death_place_long,
			death_place_origin = EXCLUDED.death_place_origin,
			notes = EXCLUDED.notes,
			birth_notes = EXCLUDED.birth_notes,
			death_notes = EXCLUDED.death_notes,
			birth_type_detail = EXCLUDED.birth_type_detail,
			death_type_detail = EXCLUDED.death_type_detail,
			research_status = EXCLUDED.research_status,
			brick_wall_note = EXCLUDED.brick_wall_note,
			brick_wall_since = EXCLUDED.brick_wall_since,
			brick_wall_resolved_at = EXCLUDED.brick_wall_resolved_at,
			restriction = EXCLUDED.restriction,
			living_override = EXCLUDED.living_override,
			death_evidence = EXCLUDED.death_evidence,
			living_ref_date = EXCLUDED.living_ref_date,
			gedcom_xref = EXCLUDED.gedcom_xref,
			reference_numbers = EXCLUDED.reference_numbers,
			uids = EXCLUDED.uids,
			gedcom_extensions = EXCLUDED.gedcom_extensions,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			birth_place_key = EXCLUDED.birth_place_key,
			death_place_key = EXCLUDED.death_place_key,
			deleted = FALSE
	`, person.ID, branchID.UUID(), person.GivenName, person.Surname, nullableGender(person.Gender),
		nullableString(person.BirthDateRaw), nullableTime(person.BirthDateSort), nullableString(person.BirthPlace),
		nullableStringPtr(person.BirthPlaceLat), nullableStringPtr(person.BirthPlaceLong),
		nullableString(repository.MarshalCoordinateOrigin(person.BirthPlaceOrigin)),
		nullableString(person.DeathDateRaw), nullableTime(person.DeathDateSort), nullableString(person.DeathPlace),
		nullableStringPtr(person.DeathPlaceLat), nullableStringPtr(person.DeathPlaceLong),
		nullableString(repository.MarshalCoordinateOrigin(person.DeathPlaceOrigin)),
		nullableString(person.Notes), nullableString(person.BirthNotes), nullableString(person.DeathNotes),
		nullableString(person.BirthTypeDetail), nullableString(person.DeathTypeDetail),
		nullableString(string(person.ResearchStatus)),
		nullableString(person.BrickWallNote), nullableTime(person.BrickWallSince), nullableTime(person.BrickWallResolvedAt),
		nullableString(string(person.Restriction)), nullableString(string(person.LivingOverride)),
		person.DeathEvidence, nullableTime(person.LivingRefDate), nullableString(person.GedcomXref),
		nullableString(repository.MarshalJSONList(person.ReferenceNumbers)), nullableString(repository.MarshalJSONList(person.UIDs)), nullableString(repository.MarshalJSONList(person.GedcomExtensions)),
		person.Version, person.UpdatedAt, placeKey(person.BirthPlace), placeKey(person.DeathPlace))

	return err
}

// DeletePerson removes a person (ADR-005). On main it is a real removal and
// cascades to the person's names and external IDs (matching the FK cascade that
// existed before the overlay), its facts (#757) and its media (#759, under the
// blob rule: see cascadeMedia). On a non-main branch it writes a tombstone for the
// person plus cascade tombstones for the person's names and external IDs, so the
// main fallback cannot resurrect them.
func (s *ReadModelStore) DeletePerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	main := domain.MainBranchID.UUID()
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Take the media lock before any row lock (see lockMediaBlobs).
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}

	if branchID.IsMain() {
		// Reproduce the pre-#669 ON DELETE CASCADE explicitly: the read-model FKs
		// were dropped so persons could be keyed by (id, branch_id), so every
		// dependent the FKs used to cascade must be cleaned up by hand here.
		// person_names, person_external_ids, pedigree_edges and associations (both
		// person_id and associate_id) were ON DELETE CASCADE pre-#669. attributes
		// referenced persons(id) with NO ON DELETE (RESTRICT), which would have
		// blocked the delete; blocking is not reproducible against an append-only
		// event log (the event store is the source of truth), so we cascade-delete
		// orphan attributes too rather than leave dangling read-model rows. The
		// person's own life events go with it as well (#757).
		for _, stmt := range []struct {
			sql  string
			args []any
		}{
			{"DELETE FROM persons WHERE id = $1 AND branch_id = $2", []any{id, main}},
			{"DELETE FROM person_names WHERE person_id = $1 AND branch_id = $2", []any{id, main}},
			{"DELETE FROM person_external_ids WHERE person_id = $1 AND branch_id = $2", []any{id, main}},
			{"DELETE FROM pedigree_edges WHERE person_id = $1 AND branch_id = $2", []any{id, main}},
			// family_children referenced persons(id) ON DELETE CASCADE on the child side,
			// so drop the deleted person from every mainline family it was a child of.
			{"DELETE FROM family_children WHERE person_id = $1 AND branch_id = $2", []any{id, main}},
		} {
			if _, err := tx.ExecContext(ctx, stmt.sql, stmt.args...); err != nil {
				return fmt.Errorf("delete person: %w", err)
			}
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

	// Branch (non-main) delete: tombstone the person and its branch-scoped
	// dependents (names, external IDs, pedigree edge, and the life events,
	// attributes and associations it owns or appears in), its media (#759) and
	// the GPS artifacts about it (#760).
	if err := cascadePersonFacts(ctx, tx, branchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, personMediaFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeGPS(ctx, tx, branchID, id); err != nil {
		return err
	}

	// Tombstone the person on the branch (copy the resolved row, mark deleted).
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO persons (`+personInsertCols+`, branch_id, deleted)
		SELECT `+personInsertCols+`, $2, TRUE FROM (
			SELECT DISTINCT ON (id) `+personInsertCols+`
			FROM persons WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o
		ON CONFLICT (id, branch_id) DO UPDATE SET deleted = TRUE
	`, id, branchID.UUID(), main); err != nil {
		return fmt.Errorf("tombstone person: %w", err)
	}

	// Cascade tombstone the person's names: every name the branch resolves to
	// this person. The overlay is resolved per name id BEFORE the owner filter,
	// so a name the branch re-owned away (PersonMerged moves the merged
	// person's names to the survivor, #834) keeps its branch row.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO person_names (id, person_id, given_name, surname, name_prefix, name_suffix,
								  surname_prefix, nickname, name_type, is_primary, updated_at, branch_id, deleted)
		SELECT id, person_id, given_name, surname, name_prefix, name_suffix,
			   surname_prefix, nickname, name_type, is_primary, updated_at, $2, TRUE
		FROM (
			SELECT DISTINCT ON (id) id, person_id, given_name, surname, name_prefix, name_suffix,
				   surname_prefix, nickname, name_type, is_primary, updated_at, deleted
			FROM person_names
			WHERE id IN (SELECT id FROM person_names WHERE person_id = $1 AND branch_id IN ($2, $3))
			  AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o WHERE NOT o.deleted AND o.person_id = $1
		ON CONFLICT (id, branch_id) DO UPDATE SET deleted = TRUE
	`, id, branchID.UUID(), main); err != nil {
		return fmt.Errorf("cascade tombstone person names: %w", err)
	}

	// Cascade tombstone the person's external IDs as an empty branch bucket marker.
	if err := tombstoneExternalIDBucket(ctx, tx, "person_external_ids", "person_id", id, branchID.UUID()); err != nil {
		return err
	}

	// Cascade tombstone the person's pedigree edge so the mainline edge does not
	// resurrect through the overlay (mirrors DeletePedigreeEdge).
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pedigree_edges (person_id, branch_id, deleted)
		VALUES ($1, $2, TRUE)
		ON CONFLICT(person_id, branch_id) DO UPDATE SET deleted = TRUE
	`, id, branchID.UUID()); err != nil {
		return fmt.Errorf("cascade tombstone pedigree edge: %w", err)
	}

	return tx.Commit()
}

// cascadePersonFacts removes, on branchID, the person's life events and
// attributes and every association naming the person on either side (#757).
func cascadePersonFacts(ctx context.Context, tx repository.DBTX, branchID domain.BranchID, personID uuid.UUID) error {
	if err := cascadeOverlayRows(ctx, tx, "life_events", eventSelectCols, personEventsFilter, branchID, personID); err != nil {
		return err
	}
	if err := cascadeOverlayRows(ctx, tx, "attributes", attributeSelectCols, personAttributesFilter, branchID, personID); err != nil {
		return err
	}
	return cascadeOverlayRows(ctx, tx, "associations", associationSelectCols, personAssociationFilter, branchID, personID)
}

// SavePersonName saves or updates a person name variant on the given branch
// (ADR-005). Keyed by (id, branch_id); untouched names fall back to main via the
// overlay, so no copy-on-write of the whole bucket is needed here.
func (s *ReadModelStore) SavePersonName(ctx context.Context, branchID domain.BranchID, name *repository.PersonNameReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO person_names (id, branch_id, person_id, given_name, surname, full_name, name_prefix, name_suffix,
								  surname_prefix, nickname, name_type, name_type_phrase, is_primary, notes, gedcom_value, updated_at, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, FALSE)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			person_id = EXCLUDED.person_id,
			given_name = EXCLUDED.given_name,
			surname = EXCLUDED.surname,
			full_name = EXCLUDED.full_name,
			name_prefix = EXCLUDED.name_prefix,
			name_suffix = EXCLUDED.name_suffix,
			surname_prefix = EXCLUDED.surname_prefix,
			nickname = EXCLUDED.nickname,
			name_type = EXCLUDED.name_type,
			name_type_phrase = EXCLUDED.name_type_phrase,
			is_primary = EXCLUDED.is_primary,
			notes = EXCLUDED.notes,
			gedcom_value = EXCLUDED.gedcom_value,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, name.ID, branchID.UUID(), name.PersonID, name.GivenName, name.Surname, name.JoinFullName(),
		nullableString(name.NamePrefix), nullableString(name.NameSuffix),
		nullableString(name.SurnamePrefix), nullableString(name.Nickname),
		// name_type is NOT NULL DEFAULT '' — bind the empty string, not NULL
		// (matches the SQLite backend; a nil here violates the constraint).
		string(name.NameType), nullableString(name.NameTypePhrase), name.IsPrimary, nullableString(name.Notes), nullableString(name.GedcomValue), name.UpdatedAt)

	return err
}

// GetPersonName retrieves a person name by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetPersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) (*repository.PersonNameReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+personNameSelectCols+` FROM (
			SELECT DISTINCT ON (id) `+personNameSelectCols+`, deleted
			FROM person_names WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o WHERE NOT deleted
	`, nameID, branchID.UUID(), domain.MainBranchID.UUID())

	return scanPersonName(row)
}

// GetPersonNames retrieves all name variants for a person within the branch overlay.
func (s *ReadModelStore) GetPersonNames(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.PersonNameReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+personNameSelectCols+` FROM (
			SELECT DISTINCT ON (id) `+personNameSelectCols+`, deleted
			FROM person_names
			WHERE id IN (SELECT id FROM person_names WHERE person_id = $1 AND branch_id IN ($2, $3))
			  AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o WHERE NOT deleted AND person_id = $1
		ORDER BY is_primary DESC, name_type
	`, personID, branchID.UUID(), domain.MainBranchID.UUID())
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
		SELECT `+personNameSelectCols+` FROM (
			SELECT DISTINCT ON (id) `+personNameSelectCols+`, deleted
			FROM person_names WHERE branch_id IN ($1, $2)
			ORDER BY id, (branch_id = $1) DESC
		) o WHERE NOT deleted
		ORDER BY person_id, is_primary DESC, name_type
	`, branchID.UUID(), domain.MainBranchID.UUID())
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

// DeletePersonName removes a person name (ADR-005). On main it is a real removal;
// on a non-main branch it writes a tombstone (copying the resolved name row) so
// the main fallback does not resurrect it.
func (s *ReadModelStore) DeletePersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) error {
	if branchID.IsMain() {
		_, err := s.db.ExecContext(ctx, "DELETE FROM person_names WHERE id = $1 AND branch_id = $2", nameID, domain.MainBranchID.UUID())
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO person_names (id, person_id, given_name, surname, name_prefix, name_suffix,
								  surname_prefix, nickname, name_type, is_primary, updated_at, branch_id, deleted)
		SELECT id, person_id, given_name, surname, name_prefix, name_suffix,
			   surname_prefix, nickname, name_type, is_primary, updated_at, $2, TRUE
		FROM (
			SELECT DISTINCT ON (id) id, person_id, given_name, surname, name_prefix, name_suffix,
				   surname_prefix, nickname, name_type, is_primary, updated_at
			FROM person_names WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o
		ON CONFLICT (id, branch_id) DO UPDATE SET deleted = TRUE
	`, nameID, branchID.UUID(), domain.MainBranchID.UUID())
	return err
}

// tombstoneExternalIDBucket writes an empty branch bucket marker for an external
// ID table: it clears the branch's rows for the parent and inserts a single
// deleted marker row so the branch bucket is present-but-empty (hiding main),
// mirroring the memory backend's empty-bucket tombstone. Used by branch deletes.
func tombstoneExternalIDBucket(ctx context.Context, tx repository.DBTX, table, parentCol string, parentID, branchID uuid.UUID) error {
	// #nosec G201 G202 -- table and parentCol are package-internal literals, not user input
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+parentCol+" = $1 AND branch_id = $2", parentID, branchID); err != nil {
		return fmt.Errorf("clear %s branch bucket: %w", table, err)
	}
	// #nosec G201 G202 -- table and parentCol are package-internal literals, not user input
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" ("+parentCol+", sequence, branch_id, value, type, deleted) VALUES ($1, 0, $2, '', '', TRUE)", parentID, branchID); err != nil {
		return fmt.Errorf("mark %s empty branch bucket: %w", table, err)
	}
	return nil
}

// External identifiers (#617). The person, family, source and citation buckets
// share one bucket-scoped replace and one overlay read, parameterized on table
// and parent column; the typed methods only name them.

// replaceExternalIDs replaces a parent's external-id bucket on the given branch
// within a single transaction (ADR-005). This is a bucket-scoped replace: it
// clears only the branch's rows and writes the new set as branch rows. On a
// non-main branch an empty set writes a present-but-empty tombstone bucket so
// main's identifiers are hidden; on main an empty set is a plain removal.
func replaceExternalIDs(ctx context.Context, db repository.DBTX, table, parentCol string, branchID domain.BranchID, parentID uuid.UUID, ids []extIDValue) error {
	tx, err := repository.BeginStoreTx(ctx, db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(ids) == 0 && !branchID.IsMain() {
		if err := tombstoneExternalIDBucket(ctx, tx, table, parentCol, parentID, branchID.UUID()); err != nil {
			return err
		}
		return tx.Commit()
	}
	// #nosec G201 G202 -- table and parentCol are package-internal literals, not user input
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+parentCol+" = $1 AND branch_id = $2", parentID, branchID.UUID()); err != nil {
		return fmt.Errorf("delete %s: %w", table, err)
	}
	for i, id := range ids {
		// #nosec G201 G202 -- table and parentCol are package-internal literals, not user input
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" ("+parentCol+", sequence, branch_id, value, type, deleted) VALUES ($1, $2, $3, $4, $5, FALSE)",
			parentID, i, branchID.UUID(), id.Value, id.Type); err != nil {
			return fmt.Errorf("insert %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// extIDValue is the branch-agnostic payload of an external identifier.
type extIDValue struct {
	Value string
	Type  string
}

// extIDValues extracts the payloads of typed external ids.
func extIDValues[T any](ids []T, payload func(T) extIDValue) []extIDValue {
	out := make([]extIDValue, len(ids))
	for i, id := range ids {
		out[i] = payload(id)
	}
	return out
}

// queryExternalIDs runs an external-id query selecting (parent, sequence,
// value, type) and groups the rows by parent, keeping their order. build turns
// a row into the caller's typed read model; table names the table in errors.
func queryExternalIDs[T any](ctx context.Context, db repository.DBTX, table, query string, args []any, build func(parentID uuid.UUID, seq int, value, typ string) T) (map[uuid.UUID][]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	result := make(map[uuid.UUID][]T)
	for rows.Next() {
		var (
			parentID   uuid.UUID
			seq        int
			value, typ string
		)
		if err := rows.Scan(&parentID, &seq, &value, &typ); err != nil {
			return nil, fmt.Errorf("scan %s: %w", table, err)
		}
		result[parentID] = append(result[parentID], build(parentID, seq, value, typ))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s: %w", table, err)
	}
	return result, nil
}

// getExternalIDs reads one parent's external-id bucket within the branch
// overlay, ordered by sequence (ADR-005). Bucket-scoped: if the branch has any
// rows for the parent (including an empty-bucket tombstone marker) the branch
// bucket wins wholesale; otherwise it falls back to main.
func getExternalIDs[T any](ctx context.Context, db repository.DBTX, table, parentCol string, branchID domain.BranchID, parentID uuid.UUID, build func(uuid.UUID, int, string, string) T) ([]T, error) {
	// #nosec G201 G202 -- table and parentCol are package-internal literals, not user input
	query := "SELECT " + parentCol + ", sequence, value, type FROM " + table + `
		WHERE ` + parentCol + ` = $1 AND NOT deleted AND branch_id = (
			CASE WHEN EXISTS (SELECT 1 FROM ` + table + " WHERE " + parentCol + ` = $1 AND branch_id = $2)
			     THEN $2 ELSE $3 END)
		ORDER BY sequence`
	byParent, err := queryExternalIDs(ctx, db, table, query, []any{parentID, branchID.UUID(), domain.MainBranchID.UUID()}, build)
	if err != nil {
		return nil, err
	}
	return byParent[parentID], nil
}

// listExternalIDs is getExternalIDs for every parent at once, in one query:
// each parent's branch bucket when the branch has one, else its main bucket.
func listExternalIDs[T any](ctx context.Context, db repository.DBTX, table, parentCol string, branchID domain.BranchID, build func(uuid.UUID, int, string, string) T) (map[uuid.UUID][]T, error) {
	// #nosec G201 G202 -- table and parentCol are package-internal literals, not user input
	query := "SELECT " + parentCol + ", sequence, value, type FROM " + table + ` t
		WHERE NOT deleted
		  AND (branch_id = $1 OR (branch_id = $2 AND NOT EXISTS (
			SELECT 1 FROM ` + table + " b WHERE b." + parentCol + " = t." + parentCol + ` AND b.branch_id = $1)))
		ORDER BY ` + parentCol + ", sequence"
	return queryExternalIDs(ctx, db, table, query, []any{branchID.UUID(), domain.MainBranchID.UUID()}, build)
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
// for a person on the given branch; see replaceExternalIDs.
func (s *ReadModelStore) ReplacePersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, ids []repository.PersonExternalIDReadModel) error {
	return replaceExternalIDs(ctx, s.db, "person_external_ids", "person_id", branchID, personID, extIDValues(ids, func(id repository.PersonExternalIDReadModel) extIDValue {
		return extIDValue{Value: id.Value, Type: id.Type}
	}))
}

// GetPersonExternalIDs retrieves all external identifiers for a person within the
// branch overlay, ordered by their original sequence; see getExternalIDs.
func (s *ReadModelStore) GetPersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.PersonExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "person_external_ids", "person_id", branchID, personID, personExternalID)
}

// ListPersonExternalIDs returns every person's external identifiers visible on
// the branch, keyed by person ID, in one query.
func (s *ReadModelStore) ListPersonExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.PersonExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "person_external_ids", "person_id", branchID, personExternalID)
}

// ReplaceFamilyExternalIDs replaces all external identifiers (GEDCOM 7.0 EXID)
// for a family on the given branch; see replaceExternalIDs.
func (s *ReadModelStore) ReplaceFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID, ids []repository.FamilyExternalIDReadModel) error {
	return replaceExternalIDs(ctx, s.db, "family_external_ids", "family_id", branchID, familyID, extIDValues(ids, func(id repository.FamilyExternalIDReadModel) extIDValue {
		return extIDValue{Value: id.Value, Type: id.Type}
	}))
}

// GetFamilyExternalIDs retrieves all external identifiers for a family within the
// branch overlay, ordered by their original sequence; see getExternalIDs.
func (s *ReadModelStore) GetFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.FamilyExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "family_external_ids", "family_id", branchID, familyID, familyExternalID)
}

// ListFamilyExternalIDs returns every family's external identifiers visible on
// the branch, keyed by family ID, in one query.
func (s *ReadModelStore) ListFamilyExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.FamilyExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "family_external_ids", "family_id", branchID, familyExternalID)
}

// ReplaceSourceExternalIDs replaces all external identifiers (GEDCOM 7.0 EXID)
// for a source on the given branch (#758); see replaceExternalIDs.
func (s *ReadModelStore) ReplaceSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID, ids []repository.SourceExternalIDReadModel) error {
	return replaceExternalIDs(ctx, s.db, "source_external_ids", "source_id", branchID, sourceID, extIDValues(ids, func(id repository.SourceExternalIDReadModel) extIDValue {
		return extIDValue{Value: id.Value, Type: id.Type}
	}))
}

// GetSourceExternalIDs retrieves all external identifiers for a source within the
// branch overlay, ordered by their original sequence (#758); see getExternalIDs.
func (s *ReadModelStore) GetSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.SourceExternalIDReadModel, error) {
	return getExternalIDs(ctx, s.db, "source_external_ids", "source_id", branchID, sourceID, sourceExternalID)
}

// ListSourceExternalIDs returns every source's external identifiers visible on
// the branch, keyed by source ID, in one query.
func (s *ReadModelStore) ListSourceExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.SourceExternalIDReadModel, error) {
	return listExternalIDs(ctx, s.db, "source_external_ids", "source_id", branchID, sourceExternalID)
}

// ReplaceCitationExternalIDs replaces all external identifiers for a citation
// on the given branch (#1175); see replaceExternalIDs.
func (s *ReadModelStore) ReplaceCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID, ids []repository.CitationExternalIDReadModel) error {
	return replaceExternalIDs(ctx, s.db, "citation_external_ids", "citation_id", branchID, citationID, extIDValues(ids, func(id repository.CitationExternalIDReadModel) extIDValue {
		return extIDValue{Value: id.Value, Type: id.Type}
	}))
}

// GetCitationExternalIDs retrieves all external identifiers for a citation
// within the branch overlay, ordered by their original sequence (#1175); see
// getExternalIDs.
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

	if _, err := tx.ExecContext(ctx, "DELETE FROM repository_external_ids WHERE repository_id = $1", repositoryID); err != nil {
		return fmt.Errorf("delete repository external ids: %w", err)
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO repository_external_ids (repository_id, sequence, value, type)
			VALUES ($1, $2, $3, $4)
		`, repositoryID, i, id.Value, id.Type); err != nil {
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
		WHERE repository_id = $1 ORDER BY sequence
	`, []any{repositoryID}, repositoryExternalID)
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
		id, personID                                    uuid.UUID
		givenName, surname, fullName                    string
		namePrefix, nameSuffix, surnamePrefix, nickname sql.NullString
		nameType, nameTypePhrase, notes, gedcomValue    sql.NullString
		isPrimary                                       bool
		updatedAt                                       time.Time
	)

	err := row.Scan(&id, &personID, &givenName, &surname, &fullName,
		&namePrefix, &nameSuffix, &surnamePrefix, &nickname,
		&nameType, &nameTypePhrase, &isPrimary, &notes, &gedcomValue, &updatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan person name: %w", err)
	}

	return &repository.PersonNameReadModel{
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
		IsPrimary:      isPrimary,
		Notes:          notes.String,
		GedcomValue:    gedcomValue.String,
		UpdatedAt:      updatedAt,
	}, nil
}

// scanPersonNameRow scans a person name from rows.
func scanPersonNameRow(rows *sql.Rows) (*repository.PersonNameReadModel, error) {
	return scanPersonName(rows)
}

// GetFamily retrieves a family by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.FamilyReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+familySelectCols+` FROM (
			SELECT DISTINCT ON (id) `+familySelectCols+`, deleted
			FROM families WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o WHERE NOT deleted
	`, id, branchID.UUID(), domain.MainBranchID.UUID())

	return s.familyWithNames(ctx, branchID, row)
}

// ListFamilies returns a paginated list of families within the branch overlay (ADR-005).
func (s *ReadModelStore) ListFamilies(ctx context.Context, opts repository.ListOptions) ([]repository.FamilyReadModel, int, error) {
	// Main-scope fast path (issue #669): main never shadows itself, so query families
	// directly and let the planner short-circuit at LIMIT instead of materializing+
	// sorting the whole table through the DISTINCT ON overlay. Non-main keeps the overlay.
	var cte, fromSrc, whereClause string
	var args []any
	var limitParam int
	if opts.BranchID.IsMain() {
		fromSrc = "families"
		whereClause = "WHERE branch_id = $1 AND NOT deleted" + privacySQL.Record(opts.Privacy)
		args = []any{domain.MainBranchID.UUID()}
		limitParam = 2
	} else {
		fromSrc = "resolved"
		cte = `WITH resolved AS (
			SELECT ` + familySelectCols + ` FROM (
				SELECT DISTINCT ON (id) ` + familySelectCols + `, deleted
				FROM families WHERE branch_id IN ($1, $2)
				ORDER BY id, (branch_id = $1) DESC
			) o WHERE NOT deleted
		)`
		// Private families are excluded in the query (ADR-008 §5).
		whereClause = "WHERE TRUE" + privacySQL.Record(opts.Privacy)
		args = []any{opts.BranchID.UUID(), domain.MainBranchID.UUID()}
		limitParam = 3
	}

	var total int
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query -- whereClause uses parameterized placeholders, not user input
	err := s.db.QueryRowContext(ctx, cte+" SELECT COUNT(*) FROM "+fromSrc+" "+whereClause, args...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count families: %w", err)
	}

	// #nosec G201 G202 -- fromSrc/whereClause/limitParam/cte/familySelectCols are internal SQL fragments, not user input
	query := cte + fmt.Sprintf(`
		SELECT `+familySelectCols+`
		FROM `+fromSrc+`
		%s
		ORDER BY updated_at DESC, id DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, limitParam, limitParam+1)
	queryArgs := append(args, opts.Limit, opts.Offset)
	rows, err := s.db.QueryContext(ctx, query, queryArgs...)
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
// the branch overlay (ADR-005).
func (s *ReadModelStore) GetFamiliesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+familySelectCols+` FROM (
			SELECT DISTINCT ON (id) `+familySelectCols+`, deleted
			FROM families WHERE branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o WHERE NOT deleted AND (partner1_id = $1 OR partner2_id = $1)
	`, personID, branchID.UUID(), domain.MainBranchID.UUID())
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

// SaveFamily saves or updates a family on the given branch (ADR-005). Keyed by
// (id, branch_id); a save clears any prior tombstone.
func (s *ReadModelStore) SaveFamily(ctx context.Context, branchID domain.BranchID, family *repository.FamilyReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO families (id, branch_id, partner1_id, partner2_id,
							  relationship_type, marriage_date_raw, marriage_date_sort, marriage_place,
							  marriage_place_lat, marriage_place_long, marriage_place_origin, marriage_notes, marriage_type_detail, notes, restriction, gedcom_xref, reference_numbers, uids, gedcom_extensions,
							  child_count, version, updated_at, marriage_place_key, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, FALSE)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			partner1_id = EXCLUDED.partner1_id,
			partner2_id = EXCLUDED.partner2_id,
			relationship_type = EXCLUDED.relationship_type,
			marriage_date_raw = EXCLUDED.marriage_date_raw,
			marriage_date_sort = EXCLUDED.marriage_date_sort,
			marriage_place = EXCLUDED.marriage_place,
			marriage_place_lat = EXCLUDED.marriage_place_lat,
			marriage_place_long = EXCLUDED.marriage_place_long,
			marriage_place_origin = EXCLUDED.marriage_place_origin,
			marriage_notes = EXCLUDED.marriage_notes,
			marriage_type_detail = EXCLUDED.marriage_type_detail,
			notes = EXCLUDED.notes,
			restriction = EXCLUDED.restriction,
			gedcom_xref = EXCLUDED.gedcom_xref,
			reference_numbers = EXCLUDED.reference_numbers,
			uids = EXCLUDED.uids,
			gedcom_extensions = EXCLUDED.gedcom_extensions,
			child_count = EXCLUDED.child_count,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			marriage_place_key = EXCLUDED.marriage_place_key,
			deleted = FALSE
	`, family.ID, branchID.UUID(),
		nullableUUID(family.Partner1ID), nullableUUID(family.Partner2ID),
		// relationship_type is NOT NULL DEFAULT 'biological' — bind the string value,
		// not NULL (matches the SQLite backend; a nil here violates the constraint).
		string(family.RelationshipType), nullableString(family.MarriageDateRaw),
		nullableTime(family.MarriageDateSort), nullableString(family.MarriagePlace),
		nullableStringPtr(family.MarriagePlaceLat), nullableStringPtr(family.MarriagePlaceLong),
		nullableString(repository.MarshalCoordinateOrigin(family.MarriagePlaceOrigin)),
		nullableString(family.MarriageNotes), nullableString(family.MarriageTypeDetail), nullableString(family.Notes),
		nullableString(string(family.Restriction)), nullableString(family.GedcomXref),
		nullableString(repository.MarshalJSONList(family.ReferenceNumbers)), nullableString(repository.MarshalJSONList(family.UIDs)), nullableString(repository.MarshalJSONList(family.GedcomExtensions)),
		family.ChildCount, family.Version, family.UpdatedAt, placeKey(family.MarriagePlace))

	return err
}

// DeleteFamily removes a family (ADR-005). On main it is a real removal and
// cascades to the family's children, external IDs, life events and media. On a non-main branch it
// writes a tombstone for the family plus cascade tombstones for its children and
// external IDs, so the main fallback cannot resurrect them.
func (s *ReadModelStore) DeleteFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	main := domain.MainBranchID.UUID()
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Take the media lock before any row lock (see lockMediaBlobs).
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}

	// The family's own life events cascade with it on either scope (#757), and
	// so do its associations (#1981), its media (#759) and the GPS artifacts
	// about it (#760).
	if err := cascadeOverlayRows(ctx, tx, "life_events", eventSelectCols, familyEventsFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeOverlayRows(ctx, tx, "associations", associationSelectCols, familyAssociationFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, familyMediaFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeGPS(ctx, tx, branchID, id); err != nil {
		return err
	}

	if branchID.IsMain() {
		for _, stmt := range []string{
			"DELETE FROM families WHERE id = $1 AND branch_id = $2",
			"DELETE FROM family_children WHERE family_id = $1 AND branch_id = $2",
			"DELETE FROM family_external_ids WHERE family_id = $1 AND branch_id = $2",
		} {
			if _, err := tx.ExecContext(ctx, stmt, id, main); err != nil {
				return fmt.Errorf("delete family: %w", err)
			}
		}
		return tx.Commit()
	}

	// Tombstone the family on the branch (copy the resolved row, mark deleted).
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO families (`+familySelectCols+`, branch_id, deleted)
		SELECT `+familySelectCols+`, $2, TRUE FROM (
			SELECT DISTINCT ON (id) `+familySelectCols+`
			FROM families WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o
		ON CONFLICT (id, branch_id) DO UPDATE SET deleted = TRUE
	`, id, branchID.UUID(), main); err != nil {
		return fmt.Errorf("tombstone family: %w", err)
	}

	// Cascade tombstone the family's children (every child visible on the branch).
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO family_children (family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, branch_id, deleted)
		SELECT family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, $2, TRUE
		FROM (
			SELECT DISTINCT ON (family_id, person_id) family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, deleted
			FROM family_children WHERE family_id = $1 AND branch_id IN ($2, $3)
			ORDER BY family_id, person_id, (branch_id = $2) DESC
		) o WHERE NOT o.deleted
		ON CONFLICT (family_id, person_id, branch_id) DO UPDATE SET deleted = TRUE
	`, id, branchID.UUID(), main); err != nil {
		return fmt.Errorf("cascade tombstone family children: %w", err)
	}

	// Cascade tombstone the family's external IDs as an empty branch bucket marker.
	if err := tombstoneExternalIDBucket(ctx, tx, "family_external_ids", "family_id", id, branchID.UUID()); err != nil {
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
	// #nosec G202 -- familyChildSelectCols is a package constant; every value is a $-placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+familyChildSelectCols+` FROM (
			SELECT DISTINCT ON (family_id, person_id) `+familyChildSelectCols+`, deleted
			FROM family_children WHERE branch_id IN ($1, $2)
			ORDER BY family_id, person_id, (branch_id = $1) DESC
		) o WHERE NOT deleted
		ORDER BY family_id, person_id
	`, branchID.UUID(), domain.MainBranchID.UUID())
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

// scanFamilyChildRows scans familyChildSelectCols rows.
func scanFamilyChildRows(rows *sql.Rows) ([]repository.FamilyChildReadModel, error) {
	var children []repository.FamilyChildReadModel
	for rows.Next() {
		var (
			familyID, personID uuid.UUID
			relType            string
			sequence           sql.NullInt64
			phrase, notes      sql.NullString
			gedcomExtensions   []byte
		)
		err := rows.Scan(&familyID, &personID, &relType, &sequence, &phrase, &notes, &gedcomExtensions)
		if err != nil {
			return nil, fmt.Errorf("scan family child: %w", err)
		}

		child := repository.FamilyChildReadModel{
			FamilyID:         familyID,
			PersonID:         personID,
			RelationshipType: domain.ChildRelationType(relType),
			PedigreePhrase:   phrase.String,
			Notes:            notes.String,
			GedcomExtensions: repository.UnmarshalGedcomExtensions(gedcomExtensions, "family_children", familyID),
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
// resolving both the children and each person through the branch overlay (ADR-005).
func (s *ReadModelStore) GetChildrenOfFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.PersonReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH rc AS (
			SELECT `+familyChildSelectCols+` FROM (
				SELECT DISTINCT ON (family_id, person_id) `+familyChildSelectCols+`, deleted
				FROM family_children WHERE family_id = $1 AND branch_id IN ($2, $3)
				ORDER BY family_id, person_id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		), rp AS (
			SELECT `+personSelectCols+` FROM (
				SELECT DISTINCT ON (id) `+personSelectCols+`, deleted
				FROM persons WHERE branch_id IN ($2, $3)
				ORDER BY id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		)
		SELECT `+personCols+`
		FROM rp p
		JOIN rc ON p.id = rc.person_id
		ORDER BY rc.sequence NULLS LAST, p.given_name
	`, familyID, branchID.UUID(), domain.MainBranchID.UUID())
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
// overlay (ADR-005).
func (s *ReadModelStore) GetChildFamilies(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH rc AS (
			SELECT family_id, person_id, relationship_type FROM (
				SELECT DISTINCT ON (family_id, person_id) family_id, person_id, relationship_type, deleted
				FROM family_children WHERE person_id = $1 AND branch_id IN ($2, $3)
				ORDER BY family_id, person_id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		), rf AS (
			SELECT `+familySelectCols+` FROM (
				SELECT DISTINCT ON (id) `+familySelectCols+`, deleted
				FROM families WHERE branch_id IN ($2, $3)
				ORDER BY id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		), pe AS (
			SELECT person_id, father_id, mother_id FROM (
				SELECT DISTINCT ON (person_id) person_id, father_id, mother_id, deleted
				FROM pedigree_edges WHERE person_id = $1 AND branch_id IN ($2, $3)
				ORDER BY person_id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		)
		SELECT f.id, f.partner1_id, f.partner2_id,
			   f.relationship_type, f.marriage_date_raw, f.marriage_date_sort, f.marriage_place,
			   f.marriage_place_lat, f.marriage_place_long, f.marriage_place_origin, f.marriage_notes, f.marriage_type_detail, f.notes, f.restriction, f.gedcom_xref, f.reference_numbers, f.uids, f.gedcom_extensions,
			   f.child_count, f.version, f.updated_at
		FROM rf f
		JOIN rc ON f.id = rc.family_id
		ORDER BY f.id
	`, personID, branchID.UUID(), domain.MainBranchID.UUID())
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
// overlay (ADR-005, CompareChildFamilies).
func (s *ReadModelStore) GetChildFamily(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*repository.FamilyReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		WITH rc AS (
			SELECT family_id, person_id, relationship_type FROM (
				SELECT DISTINCT ON (family_id, person_id) family_id, person_id, relationship_type, deleted
				FROM family_children WHERE person_id = $1 AND branch_id IN ($2, $3)
				ORDER BY family_id, person_id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		), rf AS (
			SELECT `+familySelectCols+` FROM (
				SELECT DISTINCT ON (id) `+familySelectCols+`, deleted
				FROM families WHERE branch_id IN ($2, $3)
				ORDER BY id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		), pe AS (
			SELECT person_id, father_id, mother_id FROM (
				SELECT DISTINCT ON (person_id) person_id, father_id, mother_id, deleted
				FROM pedigree_edges WHERE person_id = $1 AND branch_id IN ($2, $3)
				ORDER BY person_id, (branch_id = $2) DESC
			) o WHERE NOT deleted
		)
		SELECT f.id, f.partner1_id, f.partner2_id,
			   f.relationship_type, f.marriage_date_raw, f.marriage_date_sort, f.marriage_place,
			   f.marriage_place_lat, f.marriage_place_long, f.marriage_place_origin, f.marriage_notes, f.marriage_type_detail, f.notes, f.restriction, f.gedcom_xref, f.reference_numbers, f.uids, f.gedcom_extensions,
			   f.child_count, f.version, f.updated_at
		FROM rf f
		JOIN rc ON f.id = rc.family_id
		LEFT JOIN pe ON TRUE
		ORDER BY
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
			f.id ASC
		LIMIT 1
	`, personID, branchID.UUID(), domain.MainBranchID.UUID())

	return s.familyWithNames(ctx, branchID, row)
}

// SaveFamilyChild saves a family child relationship on the given branch (ADR-005).
// Keyed by (family_id, person_id, branch_id); untouched children fall back to main.
func (s *ReadModelStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, child *repository.FamilyChildReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO family_children (family_id, person_id, branch_id, relationship_type, sequence, pedigree_phrase, notes, gedcom_extensions, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, FALSE)
		ON CONFLICT(family_id, person_id, branch_id) DO UPDATE SET
			relationship_type = EXCLUDED.relationship_type,
			sequence = EXCLUDED.sequence,
			pedigree_phrase = EXCLUDED.pedigree_phrase,
			notes = EXCLUDED.notes,
			gedcom_extensions = EXCLUDED.gedcom_extensions,
			deleted = FALSE
	`, child.FamilyID, child.PersonID, branchID.UUID(),
		string(child.RelationshipType), nullableInt(child.Sequence), nullableString(child.PedigreePhrase), nullableString(child.Notes),
		nullableString(repository.MarshalJSONList(child.GedcomExtensions)))

	return err
}

// DeleteFamilyChild removes a family child relationship (ADR-005). On main it is a
// real removal; on a non-main branch it writes a tombstone (copying the resolved
// child row) so the main fallback does not resurrect it.
func (s *ReadModelStore) DeleteFamilyChild(ctx context.Context, branchID domain.BranchID, familyID, personID uuid.UUID) error {
	if branchID.IsMain() {
		_, err := s.db.ExecContext(ctx, "DELETE FROM family_children WHERE family_id = $1 AND person_id = $2 AND branch_id = $3",
			familyID, personID, domain.MainBranchID.UUID())
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO family_children (family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, branch_id, deleted)
		SELECT family_id, person_id, relationship_type, sequence, pedigree_phrase, notes, $3, TRUE
		FROM (
			SELECT DISTINCT ON (family_id, person_id) family_id, person_id, relationship_type, sequence, pedigree_phrase, notes
			FROM family_children WHERE family_id = $1 AND person_id = $2 AND branch_id IN ($3, $4)
			ORDER BY family_id, person_id, (branch_id = $3) DESC
		) o
		ON CONFLICT (family_id, person_id, branch_id) DO UPDATE SET deleted = TRUE
	`, familyID, personID, branchID.UUID(), domain.MainBranchID.UUID())
	return err
}

// GetPedigreeEdge returns the pedigree edge for a person within the branch overlay (ADR-005).
func (s *ReadModelStore) GetPedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*repository.PedigreeEdge, error) {
	var (
		pID                uuid.UUID
		fatherID, motherID sql.NullString
	)

	err := s.db.QueryRowContext(ctx, `
		SELECT `+pedigreeSelectCols+` FROM (
			SELECT DISTINCT ON (person_id) `+pedigreeSelectCols+`, deleted
			FROM pedigree_edges WHERE person_id = $1 AND branch_id IN ($2, $3)
			ORDER BY person_id, (branch_id = $2) DESC
		) o WHERE NOT deleted
	`, personID, branchID.UUID(), domain.MainBranchID.UUID()).Scan(&pID, &fatherID, &motherID)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query pedigree edge: %w", err)
	}

	edge := repository.PedigreeEdge{PersonID: pID}

	if fatherID.Valid {
		fID, _ := uuid.Parse(fatherID.String)
		edge.FatherID = &fID
	}
	if motherID.Valid {
		mID, _ := uuid.Parse(motherID.String)
		edge.MotherID = &mID
	}

	edges := []repository.PedigreeEdge{edge}
	if err := repository.ResolvePedigreeEdgeNames(ctx, s.GetPersonsByIDs, branchID, edges); err != nil {
		return nil, err
	}
	return &edges[0], nil
}

// SavePedigreeEdge saves a pedigree edge on the given branch (ADR-005). Keyed by
// (person_id, branch_id); a save clears any prior tombstone.
func (s *ReadModelStore) SavePedigreeEdge(ctx context.Context, branchID domain.BranchID, edge *repository.PedigreeEdge) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pedigree_edges (person_id, branch_id, father_id, mother_id, deleted)
		VALUES ($1, $2, $3, $4, FALSE)
		ON CONFLICT(person_id, branch_id) DO UPDATE SET
			father_id = EXCLUDED.father_id,
			mother_id = EXCLUDED.mother_id,
			deleted = FALSE
	`, edge.PersonID, branchID.UUID(), nullableUUID(edge.FatherID), nullableUUID(edge.MotherID))

	return err
}

// DeletePedigreeEdge removes a pedigree edge (ADR-005). On main it is a real
// removal; on a non-main branch it writes a tombstone so the main fallback does
// not resurrect the edge.
func (s *ReadModelStore) DeletePedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error {
	if branchID.IsMain() {
		_, err := s.db.ExecContext(ctx, "DELETE FROM pedigree_edges WHERE person_id = $1 AND branch_id = $2", personID, domain.MainBranchID.UUID())
		return err
	}
	// Always record a tombstone for the branch (person_id is the only NOT NULL
	// column besides branch_id), mirroring the memory backend which tombstones
	// regardless of whether a resolved edge currently exists.
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pedigree_edges (person_id, branch_id, deleted)
		VALUES ($1, $2, TRUE)
		ON CONFLICT(person_id, branch_id) DO UPDATE SET deleted = TRUE
	`, personID, branchID.UUID())
	return err
}

// PurgeBranch hard-deletes every row for branchID across the branch-scoped
// tables (branchScopedTables). It is a no-op for the mainline (domain.MainBranchID), which is
// never purged. See ADR-005 and the branch-delete projection handler.
func (s *ReadModelStore) PurgeBranch(ctx context.Context, branchID domain.BranchID) error {
	if branchID.IsMain() {
		return nil
	}

	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Take the media lock before any row lock (see lockMediaBlobs).
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}

	// Main media tombstones kept alive only for this branch's shadows go first,
	// while the branch rows that name them still exist (#759).
	if err := gcMainMedia(ctx, tx, gcMainMediaBeforePurge, branchID); err != nil {
		return err
	}
	for _, table := range branchScopedTables {
		// #nosec G202 -- table is from the fixed branchScopedTables list, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE branch_id = $1", branchID.UUID()); err != nil {
			return fmt.Errorf("purge branch %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// Helper functions

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPerson(row rowScanner) (*repository.PersonReadModel, error) {
	var (
		id                               uuid.UUID
		givenName, surname, fullName     string
		gender, birthDateRaw, birthPlace sql.NullString
		birthPlaceLat, birthPlaceLong    sql.NullString
		deathDateRaw, deathPlace, notes  sql.NullString
		deathPlaceLat, deathPlaceLong    sql.NullString
		birthPlaceOrigin                 []byte
		deathPlaceOrigin                 []byte
		birthNotes, deathNotes           sql.NullString
		birthTypeDetail, deathTypeDetail sql.NullString
		researchStatus                   sql.NullString
		brickWallNote                    sql.NullString
		brickWallSince                   sql.NullTime
		brickWallResolvedAt              sql.NullTime
		birthDateSort, deathDateSort     sql.NullTime
		restriction, livingOverride      sql.NullString
		gedcomXref                       sql.NullString
		referenceNumbers, uids           []byte
		gedcomExtensions                 []byte
		deathEvidence                    bool
		livingRefDate                    sql.NullTime
		version                          int64
		updatedAt                        time.Time
	)

	err := row.Scan(&id, &givenName, &surname, &fullName, &gender,
		&birthDateRaw, &birthDateSort, &birthPlace, &birthPlaceLat, &birthPlaceLong, &birthPlaceOrigin,
		&deathDateRaw, &deathDateSort, &deathPlace, &deathPlaceLat, &deathPlaceLong, &deathPlaceOrigin,
		&notes, &birthNotes, &deathNotes, &birthTypeDetail, &deathTypeDetail, &researchStatus, &brickWallNote, &brickWallSince, &brickWallResolvedAt,
		&restriction, &livingOverride, &deathEvidence, &livingRefDate, &gedcomXref, &referenceNumbers, &uids, &gedcomExtensions,
		&version, &updatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan person: %w", err)
	}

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
		UpdatedAt:       updatedAt,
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

	p.BirthDateSort = nullTimePtr(birthDateSort)
	p.DeathDateSort = nullTimePtr(deathDateSort)
	p.BrickWallSince = nullTimePtr(brickWallSince)
	p.BrickWallResolvedAt = nullTimePtr(brickWallResolvedAt)
	p.LivingRefDate = nullTimePtr(livingRefDate)

	return p, nil
}

func scanPersonRow(rows *sql.Rows) (*repository.PersonReadModel, error) {
	return scanPerson(rows)
}

func scanFamily(row rowScanner) (*repository.FamilyReadModel, error) {
	var (
		id                                       uuid.UUID
		partner1ID, partner2ID                   sql.NullString
		relType, marriageDateRaw, marriagePlace  sql.NullString
		marriagePlaceLat, marriagePlaceLong      sql.NullString
		marriagePlaceOrigin, referenceNumbers    []byte
		uids, gedcomExtensions                   []byte
		marriageNotes, marriageTypeDetail, notes sql.NullString
		restriction, gedcomXref                  sql.NullString
		marriageDateSort                         sql.NullTime
		childCount                               int
		version                                  int64
		updatedAt                                time.Time
	)

	err := row.Scan(&id, &partner1ID, &partner2ID,
		&relType, &marriageDateRaw, &marriageDateSort, &marriagePlace,
		&marriagePlaceLat, &marriagePlaceLong, &marriagePlaceOrigin, &marriageNotes, &marriageTypeDetail, &notes, &restriction, &gedcomXref, &referenceNumbers, &uids, &gedcomExtensions,
		&childCount, &version, &updatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan family: %w", err)
	}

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
		UpdatedAt:          updatedAt,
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
		f.MarriageDateSort = &marriageDateSort.Time
	}
	// Set coordinate pointers if values are present
	if marriagePlaceLat.Valid && marriagePlaceLat.String != "" {
		f.MarriagePlaceLat = &marriagePlaceLat.String
	}
	if marriagePlaceLong.Valid && marriagePlaceLong.String != "" {
		f.MarriagePlaceLong = &marriagePlaceLong.String
	}
	f.MarriagePlaceOrigin = repository.UnmarshalCoordinateOrigin(marriagePlaceOrigin, "families", "marriage_place_origin", id)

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

func nullableString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nullableStringPtr(s *string) sql.NullString {
	if s == nil || *s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

func nullableGender(g domain.Gender) sql.NullString {
	if g == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: string(g), Valid: true}
}

func nullableTime(t *time.Time) sql.NullTime {
	if t == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *t, Valid: true}
}

func nullableUUID(id *uuid.UUID) sql.NullString {
	if id == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: id.String(), Valid: true}
}

// nullUUIDPtr converts a scanned nullable UUID column to nil or its value.
func nullUUIDPtr(id uuid.NullUUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	return &id.UUID
}

func nullableInt(i *int) sql.NullInt64 {
	if i == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*i), Valid: true}
}

func nullableBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// Evidence tables (#758): sources, citations and notes are branch-scoped the
// same way as the person/family facts (ADR-005) and reuse their overlay helpers
// (overlayArgs, overlaySrc, overlayGetQuery, deleteOverlayRow,
// cascadeOverlayRows).

const (
	// sourceSelectCols is scanSourceRow's column order (unaliased).
	sourceSelectCols = `id, source_type, title, author, publisher, publish_date_raw, publish_date_sort,
		url, repository_id, repository_name, collection_name, call_number, notes, gedcom_xref,
		citation_count, version, updated_at, restriction`

	// citationSelectCols is scanCitationRow's column order (unaliased).
	citationSelectCols = `id, source_id, source_title, fact_type, fact_owner_id, fact_id, page, volume,
		source_quality, informant_type, evidence_type, quoted_text, analysis,
		template_id, fields_data, gedcom_xref, version, created_at, restriction, entry_date, gedcom_extensions`

	// noteSelectCols is scanNoteRow's column order (unaliased).
	noteSelectCols = `id, text, mime, language, translations, gedcom_xref, version, updated_at, restriction`

	// citationOrder is the deterministic citation order every backend returns.
	citationOrder = `source_title ASC, fact_type ASC, id ASC`

	// Per-parent citation filters. %[1]d (and %[2]d, %[3]d) are the placeholder
	// numbers of the values, which the caller binds after overlayArgs.
	sourceCitationsFilter = `source_id = $%[1]d`
	personCitationsFilter = `fact_owner_id = $%[1]d AND fact_type LIKE 'person_%%'`
	factCitationsFilter   = `fact_type = $%[1]d AND fact_owner_id = $%[2]d`
	// factInstanceCitationsFilter keeps a fact's citations linked to the
	// instance $%[3]d or to no instance (#1294).
	factInstanceCitationsFilter = `fact_type = $%[1]d AND fact_owner_id = $%[2]d AND (fact_id IS NULL OR fact_id = $%[3]d)`
)

// scanSources drains rows of sourceSelectCols.
func scanSources(rows *sql.Rows) ([]repository.SourceReadModel, error) {
	defer rows.Close()
	var sources []repository.SourceReadModel
	for rows.Next() {
		src, err := scanSourceRows(rows)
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
		cit, err := scanCitationRows(rows)
		if err != nil {
			return nil, err
		}
		citations = append(citations, *cit)
	}
	return citations, rows.Err()
}

// GetSource retrieves a source by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.SourceReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("sources", sourceSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanSourceRow(row)
}

// ListSources returns a paginated list of the sources visible on opts.BranchID
// (ADR-005, #758).
func (s *ReadModelStore) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("sources", sourceSelectCols, "", opts.BranchID)

	// The title filter matches the resolved overlay rows, as SearchSources does.
	where := ""
	if opts.Query != "" {
		where = fmt.Sprintf(" WHERE title ILIKE '%%' || $%d || '%%'", n)
		args = append(args, opts.Query)
		n++
	}

	var total int
	// #nosec G202 -- src and where are built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+src+" s"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count sources: %w", err)
	}

	// #nosec G201 G202 -- src, where and n are internal; the query text and limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+sourceSelectCols+`
		FROM %s s%s
		ORDER BY title ASC, id ASC
		LIMIT $%d OFFSET $%d
	`, src, where, n, n+1)
	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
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
// overlay is resolved FIRST (the DISTINCT ON source) and the query is matched
// against the winning rows only, so a branch retitle is found under its new
// title alone and a branch-deleted source never matches (#758).
func (s *ReadModelStore) SearchSources(ctx context.Context, branchID domain.BranchID, query string, limit int) ([]repository.SourceReadModel, error) {
	args, n := overlayArgs(branchID)
	src := overlaySrc("sources", sourceSelectCols, "", branchID)

	// #nosec G201 G202 -- src and n are internal; the query text and limit stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	q := fmt.Sprintf(`
		SELECT `+sourceSelectCols+`
		FROM %[1]s s
		WHERE title ILIKE '%%' || $%[2]d || '%%' OR author ILIKE '%%' || $%[2]d || '%%'
		ORDER BY title ASC, id ASC
		LIMIT $%[3]d
	`, src, n, n+1)
	rows, err := s.db.QueryContext(ctx, q, append(args, query, limit)...)
	if err != nil {
		return nil, fmt.Errorf("search sources: %w", err)
	}
	return scanSources(rows)
}

// SaveSource saves or updates a source on the given branch (ADR-005, #758). The
// row is keyed by (id, branch_id); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveSource(ctx context.Context, branchID domain.BranchID, source *repository.SourceReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sources (id, branch_id, source_type, title, author, publisher, publish_date_raw, publish_date_sort,
							 url, repository_id, repository_name, collection_name, call_number, notes, gedcom_xref,
							 citation_count, version, updated_at, restriction, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, FALSE)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			source_type = EXCLUDED.source_type,
			title = EXCLUDED.title,
			author = EXCLUDED.author,
			publisher = EXCLUDED.publisher,
			publish_date_raw = EXCLUDED.publish_date_raw,
			publish_date_sort = EXCLUDED.publish_date_sort,
			url = EXCLUDED.url,
			repository_id = EXCLUDED.repository_id,
			repository_name = EXCLUDED.repository_name,
			collection_name = EXCLUDED.collection_name,
			call_number = EXCLUDED.call_number,
			notes = EXCLUDED.notes,
			gedcom_xref = EXCLUDED.gedcom_xref,
			citation_count = EXCLUDED.citation_count,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			restriction = EXCLUDED.restriction,
			deleted = FALSE
	`, source.ID, branchID.UUID(), nullableString(string(source.SourceType)), source.Title,
		nullableString(source.Author), nullableString(source.Publisher),
		nullableString(source.PublishDateRaw), nullableTime(source.PublishDateSort),
		nullableString(source.URL), nullableUUID(source.RepositoryID), nullableString(source.RepositoryName),
		nullableString(source.CollectionName), nullableString(source.CallNumber),
		nullableString(source.Notes), nullableString(source.GedcomXref),
		source.CitationCount, source.Version, source.UpdatedAt, nullableString(string(source.Restriction)))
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
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Take the media lock before any row lock (see lockMediaBlobs).
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}

	if branchID.IsMain() {
		// The citations' external-id buckets go with them on main; off main a
		// tombstoned citation is never read, so its bucket needs no marker.
		if _, err := tx.ExecContext(ctx, `DELETE FROM citation_external_ids WHERE branch_id = $1 AND citation_id IN
			(SELECT id FROM citations WHERE branch_id = $1 AND source_id = $2)`,
			domain.MainBranchID.UUID(), id); err != nil {
			return fmt.Errorf("delete citation external ids: %w", err)
		}
	}
	if err := cascadeOverlayRows(ctx, tx, "citations", citationSelectCols, sourceCitationsFilter, branchID, id); err != nil {
		return err
	}
	if err := cascadeMedia(ctx, tx, sourceMediaFilter, branchID, id); err != nil {
		return err
	}
	if branchID.IsMain() {
		if _, err := tx.ExecContext(ctx, "DELETE FROM source_external_ids WHERE source_id = $1 AND branch_id = $2", id, domain.MainBranchID.UUID()); err != nil {
			return fmt.Errorf("delete source external ids: %w", err)
		}
	} else if err := tombstoneExternalIDBucket(ctx, tx, "source_external_ids", "source_id", id, branchID.UUID()); err != nil {
		return err
	}
	if err := deleteOverlayRow(ctx, tx, "sources", sourceSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete source: %w", err)
	}
	return tx.Commit()
}

// GetCitation retrieves a citation by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.CitationReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("citations", citationSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanCitationRow(row)
}

// listFilteredCitations returns the citations visible on branchID that filter
// selects, decided on the winning row. filter is a package constant whose %[1]d
// (and %[2]d) placeholders number the values, bound in order after overlayArgs.
func (s *ReadModelStore) listFilteredCitations(ctx context.Context, branchID domain.BranchID, filter string, values ...any) ([]repository.CitationReadModel, error) {
	args, n := overlayArgs(branchID)
	src := overlaySrc("citations", citationSelectCols, fmt.Sprintf(filter, n, n+1, n+2), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `SELECT `+citationSelectCols+` FROM `+src+` c ORDER BY `+citationOrder,
		append(args, values...)...)
	if err != nil {
		return nil, err
	}
	return scanCitations(rows)
}

// GetCitationsForSource returns all citations of a source within the branch overlay.
func (s *ReadModelStore) GetCitationsForSource(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, sourceCitationsFilter, sourceID)
	if err != nil {
		return nil, fmt.Errorf("query citations for source: %w", err)
	}
	return citations, nil
}

// GetCitationsForPerson returns all citations of a person's facts within the
// branch overlay.
func (s *ReadModelStore) GetCitationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, personCitationsFilter, personID)
	if err != nil {
		return nil, fmt.Errorf("query citations for person: %w", err)
	}
	return citations, nil
}

// GetCitationsForFact returns all citations of a specific fact within the branch
// overlay.
func (s *ReadModelStore) GetCitationsForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, factCitationsFilter, string(factType), factOwnerID)
	if err != nil {
		return nil, fmt.Errorf("query citations for fact: %w", err)
	}
	return citations, nil
}

// GetCitationsForFactInstance returns the citations of one life event or
// attribute within the branch overlay (see the interface).
func (s *ReadModelStore) GetCitationsForFactInstance(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID, factID uuid.UUID) ([]repository.CitationReadModel, error) {
	citations, err := s.listFilteredCitations(ctx, branchID, factInstanceCitationsFilter, string(factType), factOwnerID, factID)
	if err != nil {
		return nil, fmt.Errorf("query citations for fact instance: %w", err)
	}
	return citations, nil
}

// ListCitations returns a paginated list of the citations visible on
// opts.BranchID (ADR-005, #758).
func (s *ReadModelStore) ListCitations(ctx context.Context, opts repository.ListOptions) ([]repository.CitationReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("citations", citationSelectCols, "", opts.BranchID)

	var total int
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+src+" c", args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count citations: %w", err)
	}

	// #nosec G201 G202 -- src and n are internal; limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+citationSelectCols+`
		FROM %s c
		ORDER BY `+citationOrder+`
		LIMIT $%d OFFSET $%d
	`, src, n, n+1)
	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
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
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO citations (id, branch_id, source_id, source_title, fact_type, fact_owner_id, fact_id, page, volume,
							   source_quality, informant_type, evidence_type, quoted_text, analysis,
							   template_id, fields_data, gedcom_xref, version, created_at, restriction, entry_date, gedcom_extensions, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, FALSE)
		ON CONFLICT(id, branch_id) DO UPDATE SET
			source_id = EXCLUDED.source_id,
			source_title = EXCLUDED.source_title,
			fact_type = EXCLUDED.fact_type,
			fact_owner_id = EXCLUDED.fact_owner_id,
			fact_id = EXCLUDED.fact_id,
			page = EXCLUDED.page,
			volume = EXCLUDED.volume,
			source_quality = EXCLUDED.source_quality,
			informant_type = EXCLUDED.informant_type,
			evidence_type = EXCLUDED.evidence_type,
			quoted_text = EXCLUDED.quoted_text,
			analysis = EXCLUDED.analysis,
			template_id = EXCLUDED.template_id,
			fields_data = EXCLUDED.fields_data,
			gedcom_xref = EXCLUDED.gedcom_xref,
			version = EXCLUDED.version,
			restriction = EXCLUDED.restriction,
			entry_date = EXCLUDED.entry_date,
			gedcom_extensions = EXCLUDED.gedcom_extensions,
			deleted = FALSE
	`, citation.ID, branchID.UUID(), citation.SourceID, nullableString(citation.SourceTitle),
		nullableString(string(citation.FactType)), citation.FactOwnerID, nullableUUID(citation.FactID),
		nullableString(citation.Page), nullableString(citation.Volume),
		nullableString(string(citation.SourceQuality)), nullableString(string(citation.InformantType)),
		nullableString(string(citation.EvidenceType)), nullableString(citation.QuotedText),
		nullableString(citation.Analysis), nullableString(citation.TemplateID),
		nullableString(citation.FieldsJSON), nullableString(citation.GedcomXref),
		citation.Version, citation.CreatedAt, nullableString(string(citation.Restriction)),
		nullableString(citation.EntryDate), nullableString(repository.MarshalJSONList(citation.GedcomExtensions)))
	if err != nil {
		return fmt.Errorf("save citation: %w", err)
	}
	return nil
}

// DeleteCitation removes a citation (ADR-005, #758) and its external-id
// bucket (#1175): a real removal on main, a tombstone on a non-main branch.
// Other branches' rows are untouched.
func (s *ReadModelStore) DeleteCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if branchID.IsMain() {
		if _, err := tx.ExecContext(ctx, "DELETE FROM citation_external_ids WHERE citation_id = $1 AND branch_id = $2", id, domain.MainBranchID.UUID()); err != nil {
			return fmt.Errorf("delete citation external ids: %w", err)
		}
	} else if err := tombstoneExternalIDBucket(ctx, tx, "citation_external_ids", "citation_id", id, branchID.UUID()); err != nil {
		return err
	}
	if err := deleteOverlayRow(ctx, tx, "citations", citationSelectCols, branchID, id); err != nil {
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
	// eventSelectCols is scanEventRow's column order (unaliased).
	eventSelectCols = `id, owner_type, owner_id, fact_type, date_raw, date_sort,
		place, place_lat, place_long, address, description, cause,
		age, research_status, is_negated, notes, type_detail, holds_record_detail, gedcom_extensions, version, created_at`

	// attributeSelectCols is scanAttributeRow's column order (unaliased).
	attributeSelectCols = `id, person_id, fact_type, value, date_raw, date_sort, place,
		place_lat, place_long, notes, type_detail, gedcom_extensions, version, created_at`

	// associationSelectCols is scanAssociationRow's column order (unaliased).
	associationSelectCols = `id, person_id, person_name, family_id, fact_type, fact_id, associate_id, associate_name,
		role, phrase, notes, note_ids, gedcom_xref, version, updated_at`

	// Per-owner filters for the fact tables. %[1]d is the placeholder number of
	// the owner id, which the caller binds after overlayArgs.
	personEventsFilter      = `owner_type = 'person' AND owner_id = $%[1]d`
	familyEventsFilter      = `owner_type = 'family' AND owner_id = $%[1]d`
	personAttributesFilter  = `person_id = $%[1]d`
	personAssociationFilter = `(person_id = $%[1]d OR associate_id = $%[1]d)`
	familyAssociationFilter = `family_id = $%[1]d`
)

// overlayArgs returns the leading query args bound by an overlaySrc source and
// the first free $-placeholder after them. $1 is the requested scope; off main,
// $2 is main. resolvedPersonsSrc binds the same leading args, so a statement can
// join a persons source and a fact-table source on one set of placeholders.
func overlayArgs(branchID domain.BranchID) ([]any, int) {
	if branchID.IsMain() {
		return []any{domain.MainBranchID.UUID()}, 2
	}
	return []any{branchID.UUID(), domain.MainBranchID.UUID()}, 3
}

// overlaySrc returns a parenthesized FROM source holding branchID's resolved view
// of an id-keyed branch-scoped table, projected to cols. table, cols and filter
// must be package constants (filter already formatted with the caller's
// placeholder numbers): nothing here is user input.
//
// filter optionally narrows the rows, e.g. to one owner. Off main it is applied
// twice: once to choose the candidate ids (any row of the id on either side
// matches), so the DISTINCT ON sorts only those ids rather than the whole
// table, and once to the winning row, so the answer is decided by the row the
// branch actually sees. The NOT deleted filter stays outside the DISTINCT ON so
// a branch tombstone suppresses the main fallback.
//
// Main takes the fast path (issue #669): main never shadows itself, so the plain
// branch-filtered subquery is flattened by the planner and keeps the plan it had
// before branches existed.
func overlaySrc(table, cols, filter string, branchID domain.BranchID) string {
	if branchID.IsMain() {
		// #nosec G202 -- table, cols and filter are package constants, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		src := "(SELECT " + cols + " FROM " + table + " WHERE branch_id = $1 AND NOT deleted"
		if filter != "" {
			src += " AND " + filter
		}
		return src + ")"
	}
	candidates, outer := "", ""
	if filter != "" {
		// #nosec G202 -- table, cols and filter are package constants, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		candidates = " AND id IN (SELECT id FROM " + table + " WHERE branch_id IN ($1, $2) AND " + filter + ")"
		outer = " AND " + filter
	}
	// #nosec G202 -- table, cols and filter are package constants, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	return "(SELECT " + cols + " FROM (SELECT DISTINCT ON (id) " + cols + ", deleted FROM " + table +
		" WHERE branch_id IN ($1, $2)" + candidates +
		" ORDER BY id, (branch_id = $1) DESC) o WHERE NOT deleted" + outer + ")"
}

// overlayGetQuery returns the single-row overlay lookup for an id-keyed
// branch-scoped table: bind (id, branch, main). On main $2 = $3 and the query
// degenerates to the main row. table and cols must be package constants.
func overlayGetQuery(table, cols string) string {
	// #nosec G202 -- table, cols and filter are package constants, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	return "SELECT " + cols + " FROM (SELECT DISTINCT ON (id) " + cols + ", deleted FROM " + table +
		" WHERE id = $1 AND branch_id IN ($2, $3) ORDER BY id, (branch_id = $2) DESC) o WHERE NOT deleted"
}

// sqlExecer is the ExecContext subset shared by *sql.DB and *sql.Tx.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// deleteOverlayRow removes one row of an id-keyed branch-scoped table (ADR-005).
// On main it is a real removal. On a non-main branch it writes a tombstone that
// copies the row the branch currently resolves (its NOT NULL columns need
// values), so the main fallback cannot resurrect it; with no visible row there is
// nothing to hide and nothing is written. table and cols must be package
// constants; cols must name every column of the row except branch_id/deleted.
func deleteOverlayRow(ctx context.Context, db sqlExecer, table, cols string, branchID domain.BranchID, id uuid.UUID) error {
	if branchID.IsMain() {
		// #nosec G202 -- table is a package constant, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		_, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE id = $1 AND branch_id = $2", id, domain.MainBranchID.UUID())
		return err
	}
	// #nosec G202 -- table and cols are package constants, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	_, err := db.ExecContext(ctx, `
		INSERT INTO `+table+` (`+cols+`, branch_id, deleted)
		SELECT `+cols+`, $2, TRUE FROM (
			SELECT DISTINCT ON (id) `+cols+`
			FROM `+table+` WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o
		ON CONFLICT (id, branch_id) DO UPDATE SET deleted = TRUE
	`, id, branchID.UUID(), domain.MainBranchID.UUID())
	return err
}

// cascadeOverlayRows removes, on branchID, every row of an id-keyed
// branch-scoped fact table that ownerFilter selects for ownerID — the manual
// cascade DeletePerson/DeleteFamily run now that the read-model foreign keys are
// gone (#669, #757). On main the rows are deleted; off main each row visible on
// the branch is tombstoned in one set-based statement. table, cols and
// ownerFilter must be package constants.
func cascadeOverlayRows(ctx context.Context, tx repository.DBTX, table, cols, ownerFilter string, branchID domain.BranchID, ownerID uuid.UUID) error {
	args, n := overlayArgs(branchID)
	filter := fmt.Sprintf(ownerFilter, n)
	args = append(args, ownerID)
	if branchID.IsMain() {
		// #nosec G201 G202 -- table and filter are package constants carrying only $-placeholders
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE branch_id = $1 AND "+filter, args...); err != nil {
			return fmt.Errorf("cascade delete %s: %w", table, err)
		}
		return nil
	}
	// #nosec G201 G202 -- table, cols and filter are package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO `+table+` (`+cols+`, branch_id, deleted)
		SELECT `+cols+`, $1, TRUE FROM `+overlaySrc(table, cols, filter, branchID)+` r
		ON CONFLICT (id, branch_id) DO UPDATE SET deleted = TRUE
	`, args...); err != nil {
		return fmt.Errorf("cascade tombstone %s: %w", table, err)
	}
	return nil
}

// GetEvent retrieves a life event by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EventReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("life_events", eventSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanEventRow(row)
}

// ListEvents returns a paginated list of the life events visible on
// opts.BranchID (ADR-005) whose owner opts.Privacy shows (ADR-008 §3).
func (s *ReadModelStore) ListEvents(ctx context.Context, opts repository.ListOptions) ([]repository.EventReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("life_events", eventSelectCols, "", opts.BranchID)
	with, where := shownFactsScope(opts.Privacy, opts.BranchID, repository.ShownEventOwnerSQL)

	var total int
	// #nosec G202 -- with, src and where are built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, with+"SELECT COUNT(*) FROM "+src+" e"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count events: %w", err)
	}

	// Sort by fact_type ASC, date_sort ASC NULLS LAST, id ASC for deterministic ordering
	// with carries LIKE patterns' %, so it stays out of the format string.
	// #nosec G201 G202 -- with, src, where and n are internal; limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := with + fmt.Sprintf(`
		SELECT `+eventSelectCols+`
		FROM %s e%s
		ORDER BY fact_type ASC, date_sort ASC NULLS LAST, id ASC
		LIMIT $%d OFFSET $%d
	`, src, where, n, n+1)

	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()

	var events []repository.EventReadModel
	for rows.Next() {
		event, err := scanEventRows(rows)
		if err != nil {
			return nil, 0, err
		}
		events = append(events, *event)
	}

	return events, total, rows.Err()
}

// listOwnerEvents returns one owner's life events visible on branchID.
func (s *ReadModelStore) listOwnerEvents(ctx context.Context, branchID domain.BranchID, ownerFilter string, ownerID uuid.UUID) ([]repository.EventReadModel, error) {
	args, n := overlayArgs(branchID)
	src := overlaySrc("life_events", eventSelectCols, fmt.Sprintf(ownerFilter, n), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+eventSelectCols+` FROM `+src+` e
		ORDER BY fact_type ASC, date_sort ASC NULLS LAST, id ASC
	`, append(args, ownerID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []repository.EventReadModel
	for rows.Next() {
		event, err := scanEventRows(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, *event)
	}

	return events, rows.Err()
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
	var addressJSON interface{}
	if event.Address != nil {
		data, err := json.Marshal(event.Address)
		if err != nil {
			return fmt.Errorf("marshal event address: %w", err)
		}
		addressJSON = string(data)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO life_events (id, branch_id, owner_type, owner_id, fact_type, date_raw, date_sort,
		                    place, place_lat, place_long, address, description, cause,
		                    age, research_status, is_negated, notes, type_detail, holds_record_detail, version, created_at, place_key, gedcom_extensions, deleted)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, NULLIF($8, ''), NULLIF($9, ''), NULLIF($10, ''),
		        $11, NULLIF($12, ''), NULLIF($13, ''), NULLIF($14, ''), NULLIF($15, ''), $16, NULLIF($17, ''), NULLIF($18, ''), $19, $20, $21, $22, $23, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			owner_type = EXCLUDED.owner_type,
			owner_id = EXCLUDED.owner_id,
			fact_type = EXCLUDED.fact_type,
			date_raw = EXCLUDED.date_raw,
			date_sort = EXCLUDED.date_sort,
			place = EXCLUDED.place,
			place_lat = EXCLUDED.place_lat,
			place_long = EXCLUDED.place_long,
			address = EXCLUDED.address,
			description = EXCLUDED.description,
			cause = EXCLUDED.cause,
			age = EXCLUDED.age,
			research_status = EXCLUDED.research_status,
			is_negated = EXCLUDED.is_negated,
			notes = EXCLUDED.notes,
			type_detail = EXCLUDED.type_detail,
			holds_record_detail = EXCLUDED.holds_record_detail,
			gedcom_extensions = EXCLUDED.gedcom_extensions,
			version = EXCLUDED.version,
			place_key = EXCLUDED.place_key,
			deleted = FALSE
	`, event.ID, branchID.UUID(), event.OwnerType, event.OwnerID, string(event.FactType),
		event.DateRaw, nullableTime(event.DateSort), event.Place,
		nullableStringPtr(event.PlaceLat), nullableStringPtr(event.PlaceLong),
		addressJSON, event.Description, event.Cause, event.Age,
		nullableString(string(event.ResearchStatus)), event.IsNegated, event.Notes, event.TypeDetail, event.HoldsRecordDetail, event.Version, event.CreatedAt,
		placeKey(event.Place), nullableString(repository.MarshalJSONList(event.GedcomExtensions)))
	if err != nil {
		return fmt.Errorf("save event: %w", err)
	}
	return nil
}

// DeleteEvent removes a life event (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "life_events", eventSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete event: %w", err)
	}
	return nil
}

// GetAttribute retrieves an attribute by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.AttributeReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("attributes", attributeSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanAttributeRow(row)
}

// ListAttributes returns a paginated list of the attributes visible on
// opts.BranchID (ADR-005) whose person opts.Privacy shows (ADR-008 §3).
func (s *ReadModelStore) ListAttributes(ctx context.Context, opts repository.ListOptions) ([]repository.AttributeReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("attributes", attributeSelectCols, "", opts.BranchID)
	with, where := shownFactsScope(opts.Privacy, opts.BranchID, repository.ShownAttributeOwnerSQL)

	var total int
	// #nosec G202 -- with, src and where are built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, with+"SELECT COUNT(*) FROM "+src+" a"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count attributes: %w", err)
	}

	// Sort by fact_type ASC, value ASC, id ASC for deterministic ordering
	// with carries LIKE patterns' %, so it stays out of the format string.
	// #nosec G201 G202 -- with, src, where and n are internal; limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := with + fmt.Sprintf(`
		SELECT `+attributeSelectCols+`
		FROM %s a%s
		ORDER BY fact_type ASC, value ASC, id ASC
		LIMIT $%d OFFSET $%d
	`, src, where, n, n+1)

	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query attributes: %w", err)
	}
	defer rows.Close()

	var attributes []repository.AttributeReadModel
	for rows.Next() {
		attr, err := scanAttributeRows(rows)
		if err != nil {
			return nil, 0, err
		}
		attributes = append(attributes, *attr)
	}

	return attributes, total, rows.Err()
}

// ListAttributesForPerson returns all attributes of a person within the branch overlay.
func (s *ReadModelStore) ListAttributesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.AttributeReadModel, error) {
	args, n := overlayArgs(branchID)
	src := overlaySrc("attributes", attributeSelectCols, fmt.Sprintf(personAttributesFilter, n), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+attributeSelectCols+` FROM `+src+` a
		ORDER BY fact_type ASC, value ASC, id ASC
	`, append(args, personID)...)
	if err != nil {
		return nil, fmt.Errorf("query attributes for person: %w", err)
	}
	defer rows.Close()

	var attributes []repository.AttributeReadModel
	for rows.Next() {
		attr, err := scanAttributeRows(rows)
		if err != nil {
			return nil, err
		}
		attributes = append(attributes, *attr)
	}

	return attributes, rows.Err()
}

// SaveAttribute saves or updates an attribute on the given branch (ADR-005). A
// save always clears any prior tombstone.
func (s *ReadModelStore) SaveAttribute(ctx context.Context, branchID domain.BranchID, attribute *repository.AttributeReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO attributes (id, branch_id, person_id, fact_type, value, date_raw, date_sort, place,
		                        place_lat, place_long, notes, type_detail, version, created_at, place_key, gedcom_extensions, deleted)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, NULLIF($8, ''),
		        $9, $10, NULLIF($11, ''), NULLIF($12, ''), $13, $14, $15, $16, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			person_id = EXCLUDED.person_id,
			fact_type = EXCLUDED.fact_type,
			value = EXCLUDED.value,
			date_raw = EXCLUDED.date_raw,
			date_sort = EXCLUDED.date_sort,
			place = EXCLUDED.place,
			place_lat = EXCLUDED.place_lat,
			place_long = EXCLUDED.place_long,
			notes = EXCLUDED.notes,
			type_detail = EXCLUDED.type_detail,
			gedcom_extensions = EXCLUDED.gedcom_extensions,
			version = EXCLUDED.version,
			place_key = EXCLUDED.place_key,
			deleted = FALSE
	`, attribute.ID, branchID.UUID(), attribute.PersonID, string(attribute.FactType),
		attribute.Value, attribute.DateRaw, nullableTime(attribute.DateSort),
		attribute.Place, nullableStringPtr(attribute.PlaceLat), nullableStringPtr(attribute.PlaceLong),
		attribute.Notes, attribute.TypeDetail, attribute.Version, attribute.CreatedAt, placeKey(attribute.Place),
		nullableString(repository.MarshalJSONList(attribute.GedcomExtensions)))
	if err != nil {
		return fmt.Errorf("save attribute: %w", err)
	}
	return nil
}

// DeleteAttribute removes an attribute (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "attributes", attributeSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete attribute: %w", err)
	}
	return nil
}

// Scanning functions for sources and citations

func scanSourceRow(row rowScanner) (*repository.SourceReadModel, error) {
	var (
		id                                uuid.UUID
		sourceType, title                 string
		author, publisher, publishDateRaw sql.NullString
		url, repoID, repoName, collName   sql.NullString
		callNum, notes, gedcomXref        sql.NullString
		restriction                       sql.NullString
		publishDateSort                   sql.NullTime
		citationCount                     int
		version                           int64
		updatedAt                         time.Time
	)

	err := row.Scan(&id, &sourceType, &title, &author, &publisher, &publishDateRaw, &publishDateSort,
		&url, &repoID, &repoName, &collName, &callNum, &notes, &gedcomXref,
		&citationCount, &version, &updatedAt, &restriction)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan source: %w", err)
	}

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
		UpdatedAt:      updatedAt,
	}

	if repoID.Valid {
		if rid, err := uuid.Parse(repoID.String); err == nil {
			src.RepositoryID = &rid
		}
	}
	if publishDateSort.Valid {
		src.PublishDateSort = &publishDateSort.Time
	}

	return src, nil
}

func scanSourceRows(rows *sql.Rows) (*repository.SourceReadModel, error) {
	return scanSourceRow(rows)
}

func scanCitationRow(row rowScanner) (*repository.CitationReadModel, error) {
	var (
		id, sourceID, factOwnerID        uuid.UUID
		factID                           uuid.NullUUID
		factType                         string
		sourceTitle                      sql.NullString // SaveCitation stores an empty title as NULL
		page, volume, sourceQuality      sql.NullString
		informantType, evidenceType      sql.NullString
		quotedText, analysis, templateID sql.NullString
		fieldsData, gedcomXref           sql.NullString
		restriction, entryDate           sql.NullString
		gedcomExtensions                 []byte
		version                          int64
		createdAt                        time.Time
	)

	err := row.Scan(&id, &sourceID, &sourceTitle, &factType, &factOwnerID, &factID,
		&page, &volume, &sourceQuality, &informantType, &evidenceType,
		&quotedText, &analysis, &templateID, &fieldsData, &gedcomXref, &version, &createdAt, &restriction, &entryDate, &gedcomExtensions)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan citation: %w", err)
	}

	cit := &repository.CitationReadModel{
		ID:            id,
		SourceID:      sourceID,
		SourceTitle:   sourceTitle.String,
		FactType:      domain.FactType(factType),
		FactOwnerID:   factOwnerID,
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
		CreatedAt:     createdAt,
		// Kept from an import (#1858).
		GedcomExtensions: repository.UnmarshalGedcomExtensions(gedcomExtensions, "citations", id),
	}
	if factID.Valid {
		cit.FactID = &factID.UUID
	}

	return cit, nil
}

func scanCitationRows(rows *sql.Rows) (*repository.CitationReadModel, error) {
	return scanCitationRow(rows)
}

func scanEventRow(row rowScanner) (*repository.EventReadModel, error) {
	var (
		id, ownerID             uuid.UUID
		ownerType, factType     string
		dateRaw, place          sql.NullString
		dateSort                sql.NullTime
		placeLat, placeLong     sql.NullString
		addressJSON             []byte
		gedcomExtensions        []byte
		description, cause, age sql.NullString
		researchStatus, notes   sql.NullString
		typeDetail              sql.NullString
		isNegated               bool
		holdsRecordDetail       bool
		version                 int64
		createdAt               time.Time
	)

	err := row.Scan(&id, &ownerType, &ownerID, &factType, &dateRaw, &dateSort,
		&place, &placeLat, &placeLong, &addressJSON, &description, &cause,
		&age, &researchStatus, &isNegated, &notes, &typeDetail, &holdsRecordDetail, &gedcomExtensions, &version, &createdAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan event: %w", err)
	}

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
		CreatedAt:         createdAt,
	}

	if dateSort.Valid {
		event.DateSort = &dateSort.Time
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

	return event, nil
}

func scanEventRows(rows *sql.Rows) (*repository.EventReadModel, error) {
	return scanEventRow(rows)
}

func scanAttributeRow(row rowScanner) (*repository.AttributeReadModel, error) {
	var (
		id, personID        uuid.UUID
		factType, value     string
		dateRaw, place      sql.NullString
		dateSort            sql.NullTime
		placeLat, placeLong sql.NullString
		notes, typeDetail   sql.NullString
		gedcomExtensions    []byte
		version             int64
		createdAt           time.Time
	)

	err := row.Scan(&id, &personID, &factType, &value, &dateRaw, &dateSort,
		&place, &placeLat, &placeLong, &notes, &typeDetail, &gedcomExtensions, &version, &createdAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan attribute: %w", err)
	}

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
		CreatedAt:  createdAt,
		// Kept from an import (#1858).
		GedcomExtensions: repository.UnmarshalGedcomExtensions(gedcomExtensions, "attributes", id),
	}

	if dateSort.Valid {
		attr.DateSort = &dateSort.Time
	}
	if placeLat.Valid {
		s := placeLat.String
		attr.PlaceLat = &s
	}
	if placeLong.Valid {
		s := placeLong.String
		attr.PlaceLong = &s
	}

	return attr, nil
}

func scanAttributeRows(rows *sql.Rows) (*repository.AttributeReadModel, error) {
	return scanAttributeRow(rows)
}

// Media (#759) is branch-scoped for its METADATA only; the file bytes are
// shared. See the blob rule on repository.ReadModelStore: the bytes live on the
// item's origin row (the row MediaCreated wrote), a branch shadow row of a
// mainline item holds NULL bytes, and the byte reads fall back from the winning
// row to the main row. GetMedia and ListMediaForEntity project mediaSelectCols,
// which names no byte column, so neither ever reads file_data or
// thumbnail_data.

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
	// its bytes (o picks the row by (id, branch_id) alone), joins it back as w,
	// and joins main's row as m only when the winner is not main's own row, so
	// the byte columns can COALESCE from the winner to main. Bind (id, branch,
	// main); on main $2 = $3 and m never joins.
	mediaWinnerJoin = `FROM (
			SELECT DISTINCT ON (id) id, branch_id, deleted FROM media
			WHERE id = $1 AND branch_id IN ($2, $3)
			ORDER BY id, (branch_id = $2) DESC
		) o
		JOIN media w ON w.id = o.id AND w.branch_id = o.branch_id
		LEFT JOIN media m ON m.id = o.id AND m.branch_id = $3 AND o.branch_id <> $3
		WHERE NOT o.deleted`

	// mediaHasBytes is the HasContent and HasThumbnail columns of the metadata
	// reads: whether the winning row or main's row (where the shared bytes
	// live) holds file bytes (#1732) and a thumbnail (#903), tested rather than
	// selected. File bytes count only when non-empty, as GET /media/{id}/content
	// decides. A hash counts as the bytes it stands for (ADR-020 §2). It correlates on the overlay alias md; %[1]d numbers the branch
	// placeholder, %[2]d main's.
	mediaHasBytes = mediaHasFile + `,
		EXISTS (SELECT 1 FROM media t
		WHERE t.id = md.id AND t.branch_id IN ($%[1]d, $%[2]d) AND (t.thumbnail_data IS NOT NULL OR t.thumbnail_hash IS NOT NULL))`

	// mediaHasFile is mediaHasBytes' HasContent column, numbered alike.
	mediaHasFile = `EXISTS (SELECT 1 FROM media c
		WHERE c.id = md.id AND c.branch_id IN ($%[1]d, $%[2]d) AND (octet_length(c.file_data) > 0 OR c.content_hash IS NOT NULL))`

	// mainGroupsWithFile selects the media groups of which main shows an item
	// that stores a file; %[1]d numbers main's placeholder.
	mainGroupsWithFile = `SELECT group_id FROM media
		WHERE branch_id = $%[1]d AND NOT deleted AND group_id IS NOT NULL AND (octet_length(file_data) > 0 OR content_hash IS NOT NULL)`

	// Per-owner media filters. %[1]d is the placeholder number of the owner id,
	// which the caller binds after overlayArgs.
	personMediaFilter = `entity_type = 'person' AND entity_id = $%[1]d`
	familyMediaFilter = `entity_type = 'family' AND entity_id = $%[1]d`
	sourceMediaFilter = `entity_type = 'source' AND entity_id = $%[1]d`
	// entityMediaFilter backs ListMediaForEntity: %[1]d numbers the entity type,
	// %[2]d the entity id.
	entityMediaFilter = `entity_type = $%[1]d AND entity_id = $%[2]d`
	// mediaIDFilter selects one media id for deleteMainMedia.
	mediaIDFilter = `id = $%[1]d`
	// mediaGroupFilter backs ListMediaInGroup: %[1]d numbers the group id.
	mediaGroupFilter = `group_id = $%[1]d`
	// groupedMediaFilter selects the items that are in a media group.
	groupedMediaFilter = `group_id IS NOT NULL`
	// profilePhotoFilter backs ListProfilePhotos: %[1]d numbers the owners'
	// ids, bound as one uuid[] (see idSetFilter).
	profilePhotoFilter = `entity_type = 'person' AND profile_photo AND entity_id = ANY($%[1]d::uuid[])`

	// Main-tombstone collection after a branch-side delete: main rows kept alive
	// only for a shadow the branch has now tombstoned. Bind (branch, main).
	gcMainMediaAfterDelete = `
		DELETE FROM media m
		WHERE m.branch_id = $2 AND m.deleted
		  AND m.id IN (SELECT id FROM media WHERE branch_id = $1 AND deleted)
		  AND NOT EXISTS (SELECT 1 FROM media b WHERE b.id = m.id AND b.branch_id <> $2 AND NOT b.deleted)`

	// Main-tombstone collection before PurgeBranch drops the branch's rows: main
	// rows kept alive only for this branch's shadows. Bind (branch, main).
	gcMainMediaBeforePurge = `
		DELETE FROM media m
		WHERE m.branch_id = $2 AND m.deleted
		  AND m.id IN (SELECT id FROM media WHERE branch_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM media b WHERE b.id = m.id AND b.branch_id NOT IN ($1, $2) AND NOT b.deleted)`
)

// GetMedia retrieves media metadata by ID within the branch overlay (ADR-005,
// #759). It never reads the file bytes.
func (s *ReadModelStore) GetMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, "SELECT "+mediaSelectCols+", "+fmt.Sprintf(mediaHasBytes, 2, 3)+
		" FROM ("+overlayGetQuery("media", mediaSelectCols)+") md",
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanMediaRow(row, false)
}

// GetMediaWithData retrieves the full media record within the branch overlay:
// the winning row's metadata, and the shared bytes, with the content facts that
// describe them, from the winning row else the main row (#759).
func (s *ReadModelStore) GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	// #nosec G202 -- the query is assembled from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, `SELECT `+mediaWinnerCols+`,
			COALESCE(w.file_data, m.file_data), COALESCE(w.thumbnail_data, m.thumbnail_data),
			COALESCE(w.content_hash, m.content_hash), COALESCE(w.thumbnail_hash, m.thumbnail_hash)
		`+mediaWinnerJoin,
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanMediaRow(row, true)
}

// GetMediaThumbnail retrieves just the thumbnail of a media item visible on
// branchID, its bytes or its hash, read from the winning row else the main row
// (#759). It is empty when the item is absent or tombstoned on the branch.
func (s *ReadModelStore) GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (repository.MediaContent, error) {
	var thumbnail repository.MediaContent
	var hash sql.NullString
	// #nosec G202 -- the query is assembled from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(w.thumbnail_data, m.thumbnail_data),
			COALESCE(w.thumbnail_hash, m.thumbnail_hash) `+mediaWinnerJoin,
		id, branchID.UUID(), domain.MainBranchID.UUID()).Scan(&thumbnail.Data, &hash)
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
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("media", mediaSelectCols, fmt.Sprintf(entityMediaFilter, n, n+1), opts.BranchID)
	args = append(args, entityType, entityID)
	// Private media are excluded in the query (ADR-008 §5).
	where := "WHERE TRUE" + privacySQL.Record(opts.Privacy)

	var total int
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+src+" md "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count media: %w", err)
	}

	// mediaHasBytes binds its own (branch, main) pair after limit/offset, so
	// it doesn't depend on where overlayArgs puts the scope and main ids.
	// #nosec G201 G202 -- src and n are internal; limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+mediaSelectCols+`, %s
		FROM %s md
		%s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d
	`, fmt.Sprintf(mediaHasBytes, n+4, n+5), src, where, n+2, n+3)

	rows, err := s.db.QueryContext(ctx, query,
		append(args, opts.Limit, opts.Offset, opts.BranchID.UUID(), domain.MainBranchID.UUID())...)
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
	args, n := overlayArgs(branchID)
	src := overlaySrc("media", mediaSelectCols, fmt.Sprintf(mediaGroupFilter, n), branchID)
	args = append(args, groupID, branchID.UUID(), domain.MainBranchID.UUID())
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+fmt.Sprintf(mediaHasBytes, n+1, n+2)+
		" FROM "+src+" md", args...)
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
	args, n := overlayArgs(branchID)
	src := overlaySrc("media", mediaSelectCols, fmt.Sprintf(profilePhotoFilter, n), branchID)
	args = append(args, pq.Array(strs), branchID.UUID(), domain.MainBranchID.UUID())
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+fmt.Sprintf(mediaHasBytes, n+1, n+2)+
		" FROM "+src+" md", args...)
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
	args, n := overlayArgs(branchID)
	src := overlaySrc("media", mediaSelectCols, "", branchID)
	args = append(args, branchID.UUID(), domain.MainBranchID.UUID())
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+fmt.Sprintf(mediaHasBytes, n, n+1)+
		" FROM "+src+" md ORDER BY created_at DESC, id DESC", args...)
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
// group's in branchID's view or main's (repository.MediaContentHolder). It
// reads the scope and main from the args overlayArgs binds.
func awaitingFileSQL(branchID domain.BranchID) string {
	_, next := overlayArgs(branchID)
	hasFile := fmt.Sprintf(mediaHasFile, 1, next-1) // main is the last of them
	groups := "md.group_id NOT IN (" + fmt.Sprintf(mainGroupsWithFile, next-1) + ")"
	if !branchID.IsMain() {
		// #nosec G202 -- built from package constants carrying only $-placeholders
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		groups += " AND md.group_id NOT IN (SELECT md.group_id FROM " +
			overlaySrc("media", "id, group_id", groupedMediaFilter, branchID) + " md WHERE " + hasFile + ")"
	}
	return "NOT " + hasFile + " AND (md.group_id IS NULL OR (" + groups + "))"
}

// ListMediaAwaitingFile returns a page of the media items opts.BranchID sees
// that show no stored file, newest first (#1579). No byte column is read.
func (s *ReadModelStore) ListMediaAwaitingFile(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	// #nosec G202 -- built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	from := " FROM " + overlaySrc("media", mediaSelectCols, "", opts.BranchID) + " md WHERE " + awaitingFileSQL(opts.BranchID)

	var total int
	// #nosec G202 -- from is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*)"+from, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count media awaiting a file: %w", err)
	}

	// #nosec G202 -- from is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaSelectCols+", "+fmt.Sprintf(mediaHasBytes, 1, n-1)+from+
		fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d", n, n+1), append(args, opts.Limit, opts.Offset)...)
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
// deleted meanwhile) is a no-op, so it can never leave a shadow with no bytes.
// It runs under lockMediaBlobs, so those checks cannot interleave with a
// concurrent mainline delete.
func (s *ReadModelStore) SaveMedia(ctx context.Context, branchID domain.BranchID, media *repository.MediaReadModel) error {
	// Serialize JSONB fields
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
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}
	if !branchID.IsMain() && len(media.FileData) == 0 && media.ContentHash == "" {
		var known bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM media WHERE id = $1 AND branch_id IN ($2, $3))`,
			media.ID, branchID.UUID(), domain.MainBranchID.UUID()).Scan(&known); err != nil {
			return fmt.Errorf("check media rows: %w", err)
		}
		if !known {
			return nil
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO media (id, branch_id, entity_type, entity_id, title, description, mime_type, media_type,
						  filename, file_size, file_data, thumbnail_data,
						  crop_left, crop_top, crop_width, crop_height,
						  gedcom_xref, version, created_at, updated_at,
						  files, format, translations, restriction, group_id,
						  fact_type, fact_id, citation_id, more_places, profile_photo, deleted,
						  content_hash, thumbnail_hash, external_ids, date_raw)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
			CASE WHEN $2::uuid <> $23::uuid AND EXISTS (SELECT 1 FROM media WHERE id = $1 AND branch_id = $23::uuid)
				THEN NULL ELSE $11::bytea END,
			CASE WHEN $2::uuid <> $23::uuid AND EXISTS (SELECT 1 FROM media WHERE id = $1 AND branch_id = $23::uuid)
				THEN NULL ELSE $12::bytea END,
			$13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $24, $25, $26, $27, $28, $29, $30, $31, FALSE,
			CASE WHEN $2::uuid <> $23::uuid AND EXISTS (SELECT 1 FROM media WHERE id = $1 AND branch_id = $23::uuid)
				THEN NULL ELSE $32::text END,
			CASE WHEN $2::uuid <> $23::uuid AND EXISTS (SELECT 1 FROM media WHERE id = $1 AND branch_id = $23::uuid)
				THEN NULL ELSE $33::text END,
			$34, $35)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			entity_type = EXCLUDED.entity_type,
			entity_id = EXCLUDED.entity_id,
			title = EXCLUDED.title,
			description = EXCLUDED.description,
			mime_type = EXCLUDED.mime_type,
			media_type = EXCLUDED.media_type,
			filename = EXCLUDED.filename,
			file_size = EXCLUDED.file_size,
			file_data = CASE WHEN EXCLUDED.content_hash IS NOT NULL THEN NULL
				ELSE COALESCE(EXCLUDED.file_data, media.file_data) END,
			thumbnail_data = CASE WHEN EXCLUDED.thumbnail_hash IS NOT NULL THEN NULL
				ELSE COALESCE(EXCLUDED.thumbnail_data, media.thumbnail_data) END,
			content_hash = CASE WHEN EXCLUDED.file_data IS NOT NULL THEN EXCLUDED.content_hash
				ELSE COALESCE(EXCLUDED.content_hash, media.content_hash) END,
			thumbnail_hash = CASE WHEN EXCLUDED.thumbnail_data IS NOT NULL THEN EXCLUDED.thumbnail_hash
				ELSE COALESCE(EXCLUDED.thumbnail_hash, media.thumbnail_hash) END,
			crop_left = EXCLUDED.crop_left,
			crop_top = EXCLUDED.crop_top,
			crop_width = EXCLUDED.crop_width,
			crop_height = EXCLUDED.crop_height,
			gedcom_xref = EXCLUDED.gedcom_xref,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			files = EXCLUDED.files,
			format = EXCLUDED.format,
			translations = EXCLUDED.translations,
			restriction = EXCLUDED.restriction,
			group_id = EXCLUDED.group_id,
			fact_type = EXCLUDED.fact_type,
			fact_id = EXCLUDED.fact_id,
			citation_id = EXCLUDED.citation_id,
			more_places = EXCLUDED.more_places,
			profile_photo = EXCLUDED.profile_photo,
			external_ids = EXCLUDED.external_ids,
			date_raw = EXCLUDED.date_raw,
			deleted = FALSE
	`, media.ID, branchID.UUID(), media.EntityType, media.EntityID, media.Title,
		nullableString(media.Description), media.MimeType, string(media.MediaType),
		media.Filename, media.FileSize, nullableBytes(media.FileData), nullableBytes(media.ThumbnailData),
		nullableInt(media.CropLeft), nullableInt(media.CropTop),
		nullableInt(media.CropWidth), nullableInt(media.CropHeight),
		nullableString(media.GedcomXref), media.Version, media.CreatedAt, media.UpdatedAt,
		nullableBytes(filesJSON), nullableString(media.Format), domain.MainBranchID.UUID(), nullableBytes(translationsJSON),
		nullableString(string(media.Restriction)), nullableUUID(media.GroupID),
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
		if _, err := tx.ExecContext(ctx, releaseBranchMediaBytes, media.ID, domain.MainBranchID.UUID()); err != nil {
			return fmt.Errorf("release branch media bytes: %w", err)
		}
		if _, err := tx.ExecContext(ctx, syncBranchMediaContent, media.ID, domain.MainBranchID.UUID()); err != nil {
			return fmt.Errorf("sync branch media content: %w", err)
		}
	}
	return tx.Commit()
}

// mainHoldsFile and mainHoldsThumbnail hold when main's row m stores the file,
// or the thumbnail, as bytes or as a hash.
const (
	mainHoldsFile      = `(m.file_data IS NOT NULL OR m.content_hash IS NOT NULL)`
	mainHoldsThumbnail = `(m.thumbnail_data IS NOT NULL OR m.thumbnail_hash IS NOT NULL)`
)

// releaseBranchMediaBytes clears, on every non-main row of media $1, the file
// and the thumbnail main's row ($2) now also holds, so an item's bytes are
// stored exactly once (ADR-005, #759).
const releaseBranchMediaBytes = `UPDATE media b SET
		file_data = CASE WHEN ` + mainHoldsFile + ` THEN NULL ELSE b.file_data END,
		content_hash = CASE WHEN ` + mainHoldsFile + ` THEN NULL ELSE b.content_hash END,
		thumbnail_data = CASE WHEN ` + mainHoldsThumbnail + ` THEN NULL ELSE b.thumbnail_data END,
		thumbnail_hash = CASE WHEN ` + mainHoldsThumbnail + ` THEN NULL ELSE b.thumbnail_hash END
	FROM media m
	WHERE b.id = $1 AND b.branch_id <> $2 AND m.id = $1 AND m.branch_id = $2
		AND (((b.file_data IS NOT NULL OR b.content_hash IS NOT NULL) AND ` + mainHoldsFile + `)
			OR ((b.thumbnail_data IS NOT NULL OR b.thumbnail_hash IS NOT NULL) AND ` + mainHoldsThumbnail + `))`

// syncBranchMediaContent copies the content facts (mime type, filename, size)
// of main's row ($2) onto every non-main row of media $1 while main holds the
// bytes, so a shadow describes the bytes it reads through the main fallback
// even when a file was attached after the shadow was taken (ADR-005, #1504).
const syncBranchMediaContent = `UPDATE media b SET
		mime_type = m.mime_type, filename = m.filename, file_size = m.file_size
	FROM media m
	WHERE b.id = $1 AND b.branch_id <> $2 AND m.id = $1 AND m.branch_id = $2
		AND ` + mainHoldsFile + `
		AND (b.mime_type IS DISTINCT FROM m.mime_type OR b.filename IS DISTINCT FROM m.filename
			OR b.file_size IS DISTINCT FROM m.file_size)`

// DeleteMedia removes a media item on the given branch (ADR-005, #759). On a
// non-main branch it writes a metadata-only tombstone and never touches main's
// row or bytes. On main it is a real removal — unless a branch still shows the
// item through a live shadow row, in which case main's row is kept as a
// tombstone so that shadow keeps its bytes.
func (s *ReadModelStore) DeleteMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}

	if branchID.IsMain() {
		if err := deleteMainMedia(ctx, tx, mediaIDFilter, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := deleteOverlayRow(ctx, tx, "media", mediaSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete media: %w", err)
	}
	if err := gcMainMedia(ctx, tx, gcMainMediaAfterDelete, branchID); err != nil {
		return err
	}
	return tx.Commit()
}

// cascadeMedia removes, on branchID, every media item ownerFilter attaches to
// ownerID — the manual cascade DeletePerson/DeleteFamily/DeleteSource run for
// media (#759), which never had a foreign key to its owner. Off main each item
// the branch sees is tombstoned (metadata only); on main the rows go through
// deleteMainMedia so a live branch shadow keeps its bytes.
func cascadeMedia(ctx context.Context, tx repository.DBTX, ownerFilter string, branchID domain.BranchID, ownerID uuid.UUID) error {
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}
	if branchID.IsMain() {
		return deleteMainMedia(ctx, tx, ownerFilter, ownerID)
	}
	if err := cascadeOverlayRows(ctx, tx, "media", mediaSelectCols, ownerFilter, branchID, ownerID); err != nil {
		return err
	}
	return gcMainMedia(ctx, tx, gcMainMediaAfterDelete, branchID)
}

// deleteMainMedia removes the main rows filter selects for value ($2): each is
// hard-deleted, except that one a non-main branch still shows through a live
// shadow row becomes a main tombstone instead, keeping the bytes that shadow
// borrows (#759). filter must be a package constant whose %[1]d is the value's
// placeholder.
func deleteMainMedia(ctx context.Context, tx repository.DBTX, filter string, value any) error {
	if err := lockMediaBlobs(ctx, tx); err != nil {
		return err
	}
	f := fmt.Sprintf(filter, 2)
	const liveShadow = `EXISTS (SELECT 1 FROM media b WHERE b.id = m.id AND b.branch_id <> $1 AND NOT b.deleted)`
	main := domain.MainBranchID.UUID()
	// #nosec G202 -- filter and liveShadow are package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := tx.ExecContext(ctx, `UPDATE media m SET deleted = TRUE
		WHERE m.branch_id = $1 AND NOT m.deleted AND `+f+` AND `+liveShadow, main, value); err != nil {
		return fmt.Errorf("tombstone shared media on main: %w", err)
	}
	// #nosec G202 -- filter and liveShadow are package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if _, err := tx.ExecContext(ctx, `DELETE FROM media m
		WHERE m.branch_id = $1 AND `+f+` AND NOT `+liveShadow, main, value); err != nil {
		return fmt.Errorf("delete media on main: %w", err)
	}
	return nil
}

// gcMainMedia drops the main media tombstones that no live branch shadow needs
// any more; stmt is gcMainMediaAfterDelete or gcMainMediaBeforePurge.
func gcMainMedia(ctx context.Context, db sqlExecer, stmt string, branchID domain.BranchID) error {
	if err := lockMediaBlobs(ctx, db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, stmt, branchID.UUID(), domain.MainBranchID.UUID()); err != nil {
		return fmt.Errorf("collect main media tombstones: %w", err)
	}
	return nil
}

// mediaBlobLockKey is the transaction-scoped advisory lock (pg_advisory_xact_lock)
// every media write that reads OTHER branches' rows takes first: SaveMedia's
// "does main have this id" and "is this id known at all" checks, and the
// mainline delete and tombstone collection's "does a live branch shadow exist"
// checks. Under READ COMMITTED those checks and the writes that depend on them
// would otherwise interleave across concurrent requests on different branches —
// a branch shadow committing between a main delete's check and its commit would
// be left with no bytes, or the delete would be skipped. One key for all ids
// keeps it simple and deadlock-free; media writes are infrequent, and SQLite
// already serializes every writer. The value is arbitrary ("media" in ASCII).
const mediaBlobLockKey int64 = 0x6d65646961

// lockMediaBlobs takes mediaBlobLockKey for the rest of db's transaction. It
// is re-entrant within a transaction, so nested callers may each take it.
// Every transaction that takes it must do so before its first row write, so
// the advisory lock is always ordered before row locks: a DeletePerson that
// locked a family_children row and then waited here, while a DeleteFamily
// holding the lock waited for that row, would otherwise deadlock.
func lockMediaBlobs(ctx context.Context, db sqlExecer) error {
	if _, err := db.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, mediaBlobLockKey); err != nil {
		return fmt.Errorf("lock media blobs: %w", err)
	}
	return nil
}

// scanMediaRow scans one mediaSelectCols row, followed by the file and
// thumbnail bytes and their hashes when withData is set, else by the mediaHasBytes flags. It
// returns (nil, nil) for sql.ErrNoRows so single-row lookups report absence as
// nil.
func scanMediaRow(row rowScanner, withData bool) (*repository.MediaReadModel, error) {
	var (
		m                           repository.MediaReadModel
		mediaType                   string
		description, gedcomXref     sql.NullString
		cropLeft, cropTop           sql.NullInt64
		cropWidth, cropHeight       sql.NullInt64
		filesJSON, translationsJSON []byte
		placesJSON, externalIDsJSON []byte
		dateRaw                     sql.NullString
		format, restriction         sql.NullString
		groupID, factID, citationID uuid.NullUUID
		factType                    sql.NullString
		contentHash, thumbnailHash  sql.NullString
	)

	dest := []any{&m.ID, &m.EntityType, &m.EntityID, &m.Title, &description,
		&m.MimeType, &mediaType, &m.Filename, &m.FileSize,
		&cropLeft, &cropTop, &cropWidth, &cropHeight,
		&gedcomXref, &m.Version, &m.CreatedAt, &m.UpdatedAt,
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

	// Deserialize JSONB fields
	if m.Files, err = domain.UnmarshalFilesFromJSON(filesJSON); err != nil {
		return nil, fmt.Errorf("unmarshal files: %w", err)
	}
	if m.Translations, err = domain.UnmarshalTranslationsFromJSON(translationsJSON); err != nil {
		return nil, fmt.Errorf("unmarshal translations: %w", err)
	}
	if m.MorePlaces, err = domain.UnmarshalPlacesFromJSON(placesJSON); err != nil {
		return nil, err
	}

	if m.ExternalIDs, err = domain.UnmarshalExternalIDsFromJSON(externalIDsJSON); err != nil {
		return nil, err
	}

	m.DateRaw = dateRaw.String
	m.MediaType = domain.MediaType(mediaType)
	m.Description = description.String
	m.GedcomXref = gedcomXref.String
	m.Format = format.String
	m.Restriction = domain.Restriction(restriction.String)
	m.GroupID = nullUUIDPtr(groupID)
	m.FactType = domain.FactType(factType.String)
	m.FactID = nullUUIDPtr(factID)
	m.CitationID = nullUUIDPtr(citationID)
	m.CropLeft = nullIntPtr(cropLeft)
	m.CropTop = nullIntPtr(cropTop)
	m.CropWidth = nullIntPtr(cropWidth)
	m.CropHeight = nullIntPtr(cropHeight)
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

// resolvedPersonsSrc builds the persons source for a branch-scoped browse/map
// aggregate (ADR-005). It returns a parenthesized subquery yielding cols from the
// branch's resolved view of persons, the leading query args, and the next free
// $-placeholder number for the caller's own parameters. Callers alias it
// (FROM <src> p) and read unqualified column names out of it, so cols must be
// unqualified (personSelectCols, not personCols).
//
// Off main the whole overlay resolves in ONE set-based pass: the inner
// SELECT DISTINCT ON (id) prefers the branch's row over main's for each identity,
// and the OUTER "WHERE NOT deleted" drops identities whose winning row is a
// tombstone. The NOT deleted filter must stay outside the DISTINCT ON, or a branch
// tombstone would fail to suppress the main fallback.
//
// Main takes the fast path (issue #669): main never shadows itself, so persons holds
// exactly one row per id and the overlay is pure overhead that would materialize and
// sort the table before the aggregate runs. The plain branch-filtered subquery is
// inlined by the planner, so a mainline aggregate keeps the plan it had before
// branches existed. Main rows are hard-deleted (see DeletePerson), so NOT deleted is
// a no-op there and only guards a rebuilt-from-branch row.
func resolvedPersonsSrc(cols string, branchID domain.BranchID, privacy repository.Privacy) (string, []any, int) {
	visible := privacySQL.Person(privacy)
	if branchID.IsMain() {
		return "(SELECT " + cols + " FROM persons WHERE branch_id = $1 AND NOT deleted" + visible + ")",
			[]any{domain.MainBranchID.UUID()}, 2
	}
	// The privacy conditions test the resolved row, after the branch row has
	// won, and read columns cols may lack.
	inner := cols + ", deleted"
	if visible != "" {
		inner = "*"
	}
	return `(
			SELECT ` + cols + ` FROM (
				SELECT DISTINCT ON (id) ` + inner + `
				FROM persons WHERE branch_id IN ($1, $2)
				ORDER BY id, (branch_id = $1) DESC
			) o WHERE NOT deleted` + visible + `
		)`, []any{branchID.UUID(), domain.MainBranchID.UUID()}, 3
}

// GetSurnameIndex returns all unique surnames with counts and letter counts,
// resolved through the branch overlay (ADR-005).
func (s *ReadModelStore) GetSurnameIndex(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.SurnameEntry, []repository.LetterCount, error) {
	// Both queries read the same resolved source so the counts agree on scope.
	src, args, _ := resolvedPersonsSrc("surname", branchID, privacy)

	// Get surname counts
	// #nosec G201 G202 -- src is an internal SQL fragment carrying only $-placeholders, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT surname, COUNT(*) as count
		FROM `+src+` p
		GROUP BY surname
		ORDER BY surname ASC
	`, args...)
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
	// #nosec G201 G202 -- src is an internal SQL fragment carrying only $-placeholders, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	letterRows, err := s.db.QueryContext(ctx, `
		SELECT UPPER(SUBSTRING(surname, 1, 1)) as letter, COUNT(DISTINCT surname) as count
		FROM `+src+` p
		WHERE surname != ''
		GROUP BY UPPER(SUBSTRING(surname, 1, 1))
		ORDER BY letter ASC
	`, args...)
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

// GetSurnamesByLetter returns surnames starting with a specific letter, resolved
// through the branch overlay (ADR-005).
func (s *ReadModelStore) GetSurnamesByLetter(ctx context.Context, branchID domain.BranchID, letter string, privacy repository.Privacy) ([]repository.SurnameEntry, error) {
	src, args, n := resolvedPersonsSrc("surname", branchID, privacy)

	// #nosec G201 -- src/n are internal SQL fragments; letter stays a bound parameter
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT surname, COUNT(*) as count
		FROM %s p
		WHERE UPPER(SUBSTRING(surname, 1, 1)) = UPPER($%d)
		GROUP BY surname
		ORDER BY surname ASC
	`, src, n)
	rows, err := s.db.QueryContext(ctx, query, append(args, letter)...)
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

// GetPersonsBySurname returns persons with a specific surname, scoped to
// opts.BranchID through the branch overlay (ADR-005).
func (s *ReadModelStore) GetPersonsBySurname(ctx context.Context, surname string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	// One resolved source for both statements so the count and the page agree on scope.
	src, args, n := resolvedPersonsSrc(personSelectCols, opts.BranchID, opts.Privacy)
	countArgs := append(args, surname)

	// Count total
	var total int
	// #nosec G201 -- src/n are internal SQL fragments; surname stays a bound parameter
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM %s p WHERE LOWER(surname) = LOWER($%d)", src, n)
	err := s.db.QueryRowContext(ctx, countQuery, countArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count persons by surname: %w", err)
	}

	// #nosec G201 G202 -- src/n/personSelectCols are internal SQL fragments, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+personSelectCols+`
		FROM %s p
		WHERE LOWER(surname) = LOWER($%d)
		ORDER BY given_name ASC, id ASC
		LIMIT $%d OFFSET $%d
	`, src, n, n+1, n+2)
	rows, err := s.db.QueryContext(ctx, query, append(countArgs, opts.Limit, opts.Offset)...)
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
// (ADR-005), so a branch sees its own places.
func (s *ReadModelStore) placeTree(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) (*repository.PlaceTree, error) {
	src, args, _ := resolvedPersonsSrc("birth_place, birth_place_key, death_place, death_place_key", branchID, privacy)

	// #nosec G202 -- src is an internal SQL fragment carrying only $-placeholders, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT COALESCE(birth_place_key, ''), COALESCE(birth_place, ''),
			   COALESCE(death_place_key, ''), COALESCE(death_place, ''), COUNT(*)
		FROM `+src+` p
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
// counts, as the decorator passes everything through. Every source binds the
// same leading overlay args.
func (s *ReadModelStore) placeUses(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.PlaceUse, error) {
	persons, args, _ := resolvedPersonsSrc("id, birth_place_key, birth_place, birth_place_lat, birth_place_long, "+
		"death_place_key, death_place, death_place_lat, death_place_long", branchID, privacy)
	families := overlaySrc("families", "id, partner1_id, partner2_id, restriction, marriage_place_key, marriage_place, "+
		"marriage_place_lat, marriage_place_long", "", branchID)
	events := overlaySrc("life_events", "owner_type, owner_id, place_key, place, place_lat, place_long", "", branchID)
	attributes := overlaySrc("attributes", "person_id, place_key, place, place_lat, place_long", "", branchID)

	shownFamily, shownEventOwner, shownAttributeOwner := "", "", ""
	if !privacy.SeesAll() {
		shownFamily, shownEventOwner, shownAttributeOwner = privacySQL.ShownFamily(privacy), repository.ShownEventOwnerSQL, repository.ShownAttributeOwnerSQL
	}

	// #nosec G202 -- the sources and conditions are built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		WITH shown_persons AS (SELECT * FROM `+persons+` p),
		shown_families AS (
			SELECT id, marriage_place_key, marriage_place, marriage_place_lat, marriage_place_long
			FROM `+families+` f WHERE TRUE`+shownFamily+`),
		uses AS (
			SELECT birth_place_key AS place_key, birth_place AS place, birth_place_lat AS lat, birth_place_long AS long
			FROM shown_persons WHERE birth_place_key IS NOT NULL
			UNION ALL
			SELECT death_place_key, death_place, death_place_lat, death_place_long FROM shown_persons WHERE death_place_key IS NOT NULL
			UNION ALL
			SELECT marriage_place_key, marriage_place, marriage_place_lat, marriage_place_long FROM shown_families WHERE marriage_place_key IS NOT NULL
			UNION ALL
			SELECT place_key, place, place_lat, place_long FROM `+events+` e WHERE place_key IS NOT NULL`+shownEventOwner+`
			UNION ALL
			SELECT place_key, place, place_lat, place_long FROM `+attributes+` a WHERE place_key IS NOT NULL`+shownAttributeOwner+`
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
	var origin any
	if o := repository.MarshalCoordinateOrigin(facts.Origin); o != "" {
		origin = o
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO places (id, key, name, parent_key, latitude, longitude, coordinates_origin, version, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO UPDATE SET
			key = EXCLUDED.key,
			name = EXCLUDED.name,
			parent_key = EXCLUDED.parent_key,
			latitude = EXCLUDED.latitude,
			longitude = EXCLUDED.longitude,
			coordinates_origin = EXCLUDED.coordinates_origin,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at
	`, facts.ID, facts.Key, nullableString(facts.Name), nullableString(facts.ParentKey),
		nullableStringPtr(facts.Latitude), nullableStringPtr(facts.Longitude), origin,
		facts.Version, facts.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save place facts: %w", err)
	}
	return nil
}

// placeFactsColumns are the columns scanPlaceFacts reads, in order.
const placeFactsColumns = `id, key, name, parent_key, latitude, longitude, coordinates_origin, version, updated_at`

// scanPlaceFacts scans one places row.
func scanPlaceFacts(row interface{ Scan(...any) error }) (*repository.PlaceFactsReadModel, error) {
	var name, parentKey, lat, long sql.NullString
	var originJSON []byte
	f := &repository.PlaceFactsReadModel{}
	if err := row.Scan(&f.ID, &f.Key, &name, &parentKey, &lat, &long, &originJSON, &f.Version, &f.UpdatedAt); err != nil {
		return nil, err
	}
	f.Name, f.ParentKey = name.String, parentKey.String
	f.Latitude, f.Longitude = nonEmptyStringPtr(lat), nonEmptyStringPtr(long)
	f.Origin = repository.UnmarshalCoordinateOrigin(originJSON, "places", "coordinates_origin", f.ID)
	return f, nil
}

// GetPlaceFacts returns the facts of the place with id, or nil.
func (s *ReadModelStore) GetPlaceFacts(ctx context.Context, id uuid.UUID) (*repository.PlaceFactsReadModel, error) {
	f, err := scanPlaceFacts(s.db.QueryRowContext(ctx, `SELECT `+placeFactsColumns+` FROM places WHERE id = $1`, id))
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
		if _, err := tx.ExecContext(ctx, `INSERT INTO place_aliases (key, target_key, resolved_key) VALUES ($1, $2, $3)`,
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
	if _, err := s.db.ExecContext(ctx, `INSERT INTO place_dismissals (key, other_key) VALUES ($1, $2)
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
		if _, err := tx.ExecContext(ctx, `INSERT INTO gedcom_schema_tags (tag, uri) VALUES ($1, $2)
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM place_forms WHERE place_id = $1`, placeID); err != nil {
		return fmt.Errorf("clear place forms: %w", err)
	}
	for _, f := range forms {
		if _, err := tx.ExecContext(ctx, `INSERT INTO place_forms (place_id, positional_key, form) VALUES ($1, $2, $3)`,
			placeID, f.PositionalKey, f.Form); err != nil {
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
		var f repository.PlaceFormReadModel
		if err := rows.Scan(&f.PlaceID, &f.PositionalKey, &f.Form); err != nil {
			return nil, fmt.Errorf("scan place form: %w", err)
		}
		id := f.PlaceID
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM place_external_ids WHERE place_id = $1`, placeID); err != nil {
		return fmt.Errorf("clear place external ids: %w", err)
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO place_external_ids (place_id, sequence, value, type) VALUES ($1, $2, $3, $4)`,
			placeID, i, id.Value, id.Type); err != nil {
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

// placeKeyIn is the condition that a key column holds one of the keys bound
// as a text array at $n. It compares stored keys and computes none (PL-002).
func placeKeyIn(column string, n int) string {
	return fmt.Sprintf("%s = ANY($%d::text[])", column, n)
}

// GetPersonsByPlace returns the persons scoped to opts.BranchID through the
// branch overlay (ADR-005) whose birth or death place has one of the keys at
// or beneath the place in the same repository.PlaceTree GetPlaceHierarchy
// reads.
func (s *ReadModelStore) GetPersonsByPlace(ctx context.Context, place uuid.UUID, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	tree, err := s.placeTree(ctx, opts.BranchID, opts.Privacy)
	if err != nil {
		return nil, 0, err
	}
	keys := tree.KeysUnder(place)
	if len(keys) == 0 {
		return nil, 0, nil
	}
	// One resolved source for both statements so the count and the page agree on scope.
	src, args, n := resolvedPersonsSrc(personSelectCols+", birth_place_key, death_place_key", opts.BranchID, opts.Privacy)
	countArgs := append(args, pq.Array(keys))
	where := placeKeyIn("birth_place_key", n) + " OR " + placeKeyIn("death_place_key", n)

	var total int
	// #nosec G202 -- src and where are internal SQL fragments; the keys stay a bound parameter
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+src+` p WHERE `+where, countArgs...).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count persons by place: %w", err)
	}

	// #nosec G201 G202 -- src/where/personSelectCols are internal SQL fragments, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+personSelectCols+`
		FROM %[1]s p
		WHERE %[2]s
		ORDER BY surname ASC, given_name ASC, id ASC
		LIMIT $%[3]d OFFSET $%[4]d
	`, src, where, n+1, n+2)
	rows, err := s.db.QueryContext(ctx, query, append(countArgs, opts.Limit, opts.Offset)...)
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

// cemeteryEventCols are the life_events columns the cemetery pair reads.
const cemeteryEventCols = `owner_id, fact_type, place, place_key`

// GetCemeteryIndex returns burial/cremation places, one per resolved place
// key (repository.CemeteryIndex), with person counts, counted over branchID's overlay of life events (ADR-005, #757). A branch that
// tombstoned a person also tombstoned that person's life events (DeletePerson's
// cascade), so the counts agree with GetPersonsByCemetery on the same scope.
// When privacy protects anyone, the events join the people it shows, so a
// protected owner is not counted (ADR-008). resolvedPersonsSrc and overlaySrc
// bind the same leading args, so both sources share $1 (and $2 off main).
func (s *ReadModelStore) GetCemeteryIndex(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.CemeteryEntry, error) {
	args, n := overlayArgs(branchID)
	src := overlaySrc("life_events", cemeteryEventCols, fmt.Sprintf("fact_type IN ($%d, $%d)", n, n+1), branchID)
	args = append(args, string(domain.FactPersonBurial), string(domain.FactPersonCremation))
	shownOwners := ""
	if !privacy.SeesAll() {
		people, _, _ := resolvedPersonsSrc("id", branchID, privacy)
		shownOwners = " INNER JOIN " + people + " p ON p.id = e.owner_id"
	}

	// #nosec G202 -- src and shownOwners are built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT e.place_key, e.place, e.owner_id
		FROM `+src+` e`+shownOwners+`
		WHERE e.place_key IS NOT NULL
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query cemetery index: %w", err)
	}
	defer rows.Close()

	var uses []repository.CemeteryUse
	for rows.Next() {
		var u repository.CemeteryUse
		if err := rows.Scan(&u.Key, &u.Text, &u.OwnerID); err != nil {
			return nil, fmt.Errorf("scan cemetery use: %w", err)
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
// returned are the branch's view of them. resolvedPersonsSrc and overlaySrc bind
// the same leading args, so both sources share $1 (and $2 off main).
func (s *ReadModelStore) GetPersonsByCemetery(ctx context.Context, place string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	key := repository.PlaceKey(place)
	if key == "" {
		return nil, 0, nil
	}
	aliases, err := s.ListPlaceAliases(ctx)
	if err != nil {
		return nil, 0, err
	}
	args, n := overlayArgs(opts.BranchID)
	eventsSrc := overlaySrc("life_events", cemeteryEventCols,
		fmt.Sprintf("fact_type IN ($%d, $%d) AND ", n, n+1)+placeKeyIn("place_key", n+2), opts.BranchID)
	args = append(args, string(domain.FactPersonBurial), string(domain.FactPersonCremation),
		pq.Array(repository.PlaceAliasesByKey(aliases).KeysOf(key)))

	// Count total distinct persons
	countSrc, _, _ := resolvedPersonsSrc("id", opts.BranchID, opts.Privacy)
	var total int
	// #nosec G202 -- countSrc/eventsSrc are internal SQL fragments; fact types and place stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	countQuery := `
		SELECT COUNT(DISTINCT p.id)
		FROM ` + countSrc + ` p
		INNER JOIN ` + eventsSrc + ` e ON e.owner_id = p.id`
	if err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count persons by cemetery: %w", err)
	}

	src, _, _ := resolvedPersonsSrc(personSelectCols, opts.BranchID, opts.Privacy)
	// #nosec G201 -- src/eventsSrc/personCols are internal SQL fragments, not user input
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT DISTINCT `+personCols+`
		FROM %s p
		INNER JOIN %s e ON e.owner_id = p.id
		ORDER BY p.surname ASC, p.given_name ASC, p.id ASC
		LIMIT $%d OFFSET $%d
	`, src, eventsSrc, n+3, n+4)
	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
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

// mapPrivacyCols are the person columns GetMapLocations reads for the living
// rule and the private mark (ADR-008), in scanMapUse's order.
const mapPrivacyCols = "restriction, living_override, death_evidence, living_ref_date"

// GetMapLocations returns aggregated geographic locations from the effective
// birth/death coordinates of persons, resolved through the branch overlay
// (ADR-005, ADR-009 §9): each place-bearing leg resolves its stored key
// through place_aliases (ADR-009 §3), joins the places row of the key it
// resolves to, keeps the rows with an own pair or a place pair, and
// repository.MapLocations groups them as on every store.
func (s *ReadModelStore) GetMapLocations(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.MapLocation, error) {
	var uses []repository.MapUse
	for _, eventType := range []string{"birth", "death"} {
		col := eventType + "_place"
		src, args, _ := resolvedPersonsSrc("id, given_name, surname, "+col+", "+col+"_key, "+col+"_lat, "+col+"_long, "+col+"_origin, "+mapPrivacyCols, branchID, privacy)
		// #nosec G201 G202 -- src is an internal SQL fragment carrying only $-placeholders and col is one of two constants, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		rows, err := s.db.QueryContext(ctx, `
			SELECT p.id, p.given_name, p.surname, p.`+col+`, COALESCE(pa.resolved_key, p.`+col+`_key, ''),
			       p.`+col+`_lat, p.`+col+`_long, p.`+col+`_origin,
			       p.restriction, p.living_override, p.death_evidence, p.living_ref_date,
			       pl.`+strings.ReplaceAll(placeFactsColumns, ", ", ", pl.")+`
			FROM `+src+` p
			LEFT JOIN place_aliases pa ON pa.key = p.`+col+`_key
			LEFT JOIN places pl ON pl.key = COALESCE(pa.resolved_key, p.`+col+`_key)
			WHERE (p.`+col+`_lat IS NOT NULL AND p.`+col+`_long IS NOT NULL AND p.`+col+`_lat != '' AND p.`+col+`_long != '')
			   OR (pl.latitude IS NOT NULL AND pl.longitude IS NOT NULL)
			ORDER BY p.`+col+` ASC, p.id ASC
		`, args...)
		if err != nil {
			return nil, fmt.Errorf("query %s map locations: %w", eventType, err)
		}
		for rows.Next() {
			use, err := scanMapUse(rows)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan %s map location: %w", eventType, err)
			}
			use.EventType = eventType
			uses = append(uses, use)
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
// when the place has no facts).
func scanMapUse(rows *sql.Rows) (use repository.MapUse, err error) {
	var p repository.MapPerson
	var lat, long sql.NullString
	var originJSON []byte
	var restriction, livingOverride sql.NullString
	var deathEvidence bool
	var livingRefDate sql.NullTime
	var placeID uuid.NullUUID
	var placeKey, placeName, placeParent, placeLat, placeLong sql.NullString
	var placeOrigin []byte
	var placeVersion sql.NullInt64
	var placeUpdated sql.NullTime
	var text sql.NullString
	if err := rows.Scan(&p.ID, &p.GivenName, &p.Surname, &text, &use.Key, &lat, &long, &originJSON,
		&restriction, &livingOverride, &deathEvidence, &livingRefDate,
		&placeID, &placeKey, &placeName, &placeParent, &placeLat, &placeLong, &placeOrigin, &placeVersion, &placeUpdated); err != nil {
		return repository.MapUse{}, err
	}
	use.Text = text.String
	use.Latitude, use.Longitude = nonEmptyStringPtr(lat), nonEmptyStringPtr(long)
	use.Origin = repository.UnmarshalCoordinateOrigin(originJSON, "persons", "place_origin", p.ID)
	if placeID.Valid {
		use.Place = &repository.PlaceFactsReadModel{
			ID: placeID.UUID, Key: placeKey.String, Name: placeName.String, ParentKey: placeParent.String,
			Latitude: nonEmptyStringPtr(placeLat), Longitude: nonEmptyStringPtr(placeLong),
			Origin:  repository.UnmarshalCoordinateOrigin(placeOrigin, "places", "coordinates_origin", placeID.UUID),
			Version: placeVersion.Int64,
		}
	}
	p.Restriction = domain.Restriction(restriction.String)
	p.LivingFacts = domain.LivingFacts{
		Override:      domain.LivingOverride(livingOverride.String),
		DeathEvidence: deathEvidence,
		ReferenceDate: nullTimePtr(livingRefDate),
	}
	use.Person = p
	return use, nil
}

// GetBrickWalls returns persons with brick wall status. Brick walls are
// event-sourced (#802) but only main writes them so far (branch-scoping them is
// follow-up under #676), so this is main-pinned: a branch shadow row must not
// surface as a second entry for the same person, and a main row is never a
// tombstone (see DeletePerson).
func (s *ReadModelStore) GetBrickWalls(ctx context.Context, includeResolved bool, privacy repository.Privacy) ([]repository.BrickWallEntry, error) {
	// Protected people are excluded in the query (ADR-008 §5).
	// #nosec G202 -- the privacy condition is built from package constants and a server-computed date, not user input
	query := `
		SELECT id, full_name, brick_wall_note, brick_wall_since, brick_wall_resolved_at
		FROM persons
		WHERE branch_id = $1 AND NOT deleted AND brick_wall_since IS NOT NULL` + privacySQL.Person(privacy)
	if !includeResolved {
		query += ` AND brick_wall_resolved_at IS NULL`
	}
	query += ` ORDER BY brick_wall_since DESC`

	rows, err := s.db.QueryContext(ctx, query, domain.MainBranchID.UUID())
	if err != nil {
		return nil, fmt.Errorf("query brick walls: %w", err)
	}
	defer rows.Close()

	var entries []repository.BrickWallEntry
	for rows.Next() {
		var (
			id         uuid.UUID
			fullName   string
			note       sql.NullString
			since      time.Time
			resolvedAt sql.NullTime
		)
		if err := rows.Scan(&id, &fullName, &note, &since, &resolvedAt); err != nil {
			return nil, fmt.Errorf("scan brick wall: %w", err)
		}
		entry := repository.BrickWallEntry{
			PersonID:   id,
			PersonName: fullName,
			Note:       note.String,
			Since:      since,
		}
		if resolvedAt.Valid {
			entry.ResolvedAt = &resolvedAt.Time
		}
		entries = append(entries, entry)
	}

	return entries, rows.Err()
}

// scanNoteRow scans one noteSelectCols row. It returns (nil, nil) for
// sql.ErrNoRows so single-row lookups report absence as nil.
func scanNoteRow(row rowScanner) (*repository.NoteReadModel, error) {
	var note repository.NoteReadModel
	var mime, language, gedcomXref, restriction sql.NullString
	var translations []byte
	err := row.Scan(
		&note.ID,
		&note.Text,
		&mime,
		&language,
		&translations,
		&gedcomXref,
		&note.Version,
		&note.UpdatedAt,
		&restriction,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan note: %w", err)
	}
	note.MIME = mime.String
	note.Language = language.String
	note.Translations = repository.UnmarshalNoteTranslations(string(translations))
	note.GedcomXref = gedcomXref.String
	note.Restriction = domain.Restriction(restriction.String)
	return &note, nil
}

// GetNote retrieves a note by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.NoteReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("notes", noteSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanNoteRow(row)
}

// ListNotes returns a paginated list of the notes visible on opts.BranchID
// (ADR-005, #758).
func (s *ReadModelStore) ListNotes(ctx context.Context, opts repository.ListOptions) ([]repository.NoteReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("notes", noteSelectCols, "", opts.BranchID)

	var total int
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+src+" n", args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count notes: %w", err)
	}

	// Build order clause
	orderDir := "DESC"
	if opts.Order == "asc" {
		orderDir = "ASC"
	}

	// #nosec G201 G202 -- orderDir is one of two literals chosen above; src and n are internal
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+noteSelectCols+`
		FROM %s n
		ORDER BY updated_at %s, id %s
		LIMIT $%d OFFSET $%d
	`, src, orderDir, orderDir, n, n+1)

	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query notes: %w", err)
	}
	defer rows.Close()

	var notes []repository.NoteReadModel
	for rows.Next() {
		note, err := scanNoteRow(rows)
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
	var translations any
	if len(note.Translations) > 0 {
		translations = repository.MarshalNoteTranslations(note.Translations)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notes (id, branch_id, text, mime, language, translations, gedcom_xref, version, updated_at, restriction, deleted)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), $6, NULLIF($7, ''), $8, $9, NULLIF($10, ''), FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			text = EXCLUDED.text,
			mime = EXCLUDED.mime,
			language = EXCLUDED.language,
			translations = EXCLUDED.translations,
			gedcom_xref = EXCLUDED.gedcom_xref,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			restriction = EXCLUDED.restriction,
			deleted = FALSE
	`, note.ID, branchID.UUID(), note.Text, note.MIME, note.Language, translations, note.GedcomXref, note.Version, note.UpdatedAt,
		string(note.Restriction))
	if err != nil {
		return fmt.Errorf("save note: %w", err)
	}
	return nil
}

// DeleteNote removes a note (ADR-005, #758): a real removal on main, a tombstone
// on a non-main branch.
func (s *ReadModelStore) DeleteNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "notes", noteSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete note: %w", err)
	}
	return nil
}

// GetSubmitter retrieves a submitter by ID.
func (s *ReadModelStore) GetSubmitter(ctx context.Context, id uuid.UUID) (*repository.SubmitterReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, address, phone, email, language, media_id, gedcom_xref, version, updated_at
		FROM submitters WHERE id = $1
	`, id)

	var submitter repository.SubmitterReadModel
	var addressJSON, phoneJSON, emailJSON []byte
	var gedcomXref sql.NullString
	var mediaID sql.NullString
	var language sql.NullString
	err := row.Scan(
		&submitter.ID,
		&submitter.Name,
		&addressJSON,
		&phoneJSON,
		&emailJSON,
		&language,
		&mediaID,
		&gedcomXref,
		&submitter.Version,
		&submitter.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan submitter: %w", err)
	}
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
		LIMIT $1 OFFSET $2
	`, orderColumn, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, opts.Limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query submitters: %w", err)
	}
	defer rows.Close()

	var submitters []repository.SubmitterReadModel
	for rows.Next() {
		var submitter repository.SubmitterReadModel
		var addressJSON, phoneJSON, emailJSON []byte
		var gedcomXref sql.NullString
		var mediaID sql.NullString
		var language sql.NullString
		if err := rows.Scan(
			&submitter.ID,
			&submitter.Name,
			&addressJSON,
			&phoneJSON,
			&emailJSON,
			&language,
			&mediaID,
			&gedcomXref,
			&submitter.Version,
			&submitter.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan submitter: %w", err)
		}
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

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO submitters (id, name, address, phone, email, language, media_id, gedcom_xref, version, updated_at)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, NULLIF($8, ''), $9, $10)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			address = EXCLUDED.address,
			phone = EXCLUDED.phone,
			email = EXCLUDED.email,
			language = EXCLUDED.language,
			media_id = EXCLUDED.media_id,
			gedcom_xref = EXCLUDED.gedcom_xref,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at
	`, submitter.ID, submitter.Name, addressJSON, phoneJSON, emailJSON,
		submitter.Language, mediaID, submitter.GedcomXref, submitter.Version, submitter.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save submitter: %w", err)
	}
	return nil
}

// DeleteSubmitter deletes a submitter by ID.
func (s *ReadModelStore) DeleteSubmitter(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM submitters WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete submitter: %w", err)
	}
	return nil
}

// GetRepository retrieves a repository by ID.
func (s *ReadModelStore) GetRepository(ctx context.Context, id uuid.UUID) (*repository.RepositoryReadModel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, address, notes, gedcom_xref, version, updated_at
		FROM repositories WHERE id = $1
	`, id)

	var repo repository.RepositoryReadModel
	var addressJSON []byte
	var notes, gedcomXref sql.NullString
	err := row.Scan(
		&repo.ID,
		&repo.Name,
		&addressJSON,
		&notes,
		&gedcomXref,
		&repo.Version,
		&repo.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan repository: %w", err)
	}
	if notes.Valid {
		repo.Notes = notes.String
	}
	if gedcomXref.Valid {
		repo.GedcomXref = gedcomXref.String
	}
	repo.Address = repository.UnmarshalAddress(addressJSON, "repositories", repo.ID)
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
		LIMIT $1 OFFSET $2
	`, orderColumn, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, opts.Limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query repositories: %w", err)
	}
	defer rows.Close()

	var repositories []repository.RepositoryReadModel
	for rows.Next() {
		var repo repository.RepositoryReadModel
		var addressJSON []byte
		var notes, gedcomXref sql.NullString
		if err := rows.Scan(
			&repo.ID,
			&repo.Name,
			&addressJSON,
			&notes,
			&gedcomXref,
			&repo.Version,
			&repo.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan repository: %w", err)
		}
		if notes.Valid {
			repo.Notes = notes.String
		}
		if gedcomXref.Valid {
			repo.GedcomXref = gedcomXref.String
		}
		repo.Address = repository.UnmarshalAddress(addressJSON, "repositories", repo.ID)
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

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO repositories (id, name, address, notes, gedcom_xref, version, updated_at)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), $6, $7)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			address = EXCLUDED.address,
			notes = EXCLUDED.notes,
			gedcom_xref = EXCLUDED.gedcom_xref,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at
	`, repo.ID, repo.Name, addressJSON, repo.Notes, repo.GedcomXref, repo.Version, repo.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save repository: %w", err)
	}
	return nil
}

// DeleteRepository deletes a repository by ID.
func (s *ReadModelStore) DeleteRepository(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM repositories WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete repository: %w", err)
	}
	return nil
}

// scanAssociationRow scans one associationSelectCols row. It returns (nil, nil)
// for sql.ErrNoRows so single-row lookups report absence as nil.
func scanAssociationRow(row rowScanner) (*repository.AssociationReadModel, error) {
	var assoc repository.AssociationReadModel
	var personName, factType, associateName, phrase, notes sql.NullString
	var personID, familyID, factID uuid.NullUUID
	var noteIDsJSON []byte
	var gedcomXref sql.NullString
	err := row.Scan(
		&assoc.ID,
		&personID,
		&personName,
		&familyID,
		&factType,
		&factID,
		&assoc.AssociateID,
		&associateName,
		&assoc.Role,
		&phrase,
		&notes,
		&noteIDsJSON,
		&gedcomXref,
		&assoc.Version,
		&assoc.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan association: %w", err)
	}
	assoc.PersonID = personID.UUID
	assoc.FamilyID = nullUUIDPtr(familyID)
	assoc.FactType = domain.FactType(factType.String)
	assoc.FactID = nullUUIDPtr(factID)
	assoc.PersonName = personName.String
	assoc.AssociateName = associateName.String
	assoc.Phrase = phrase.String
	assoc.Notes = notes.String
	assoc.GedcomXref = gedcomXref.String
	if len(noteIDsJSON) > 0 {
		if err := json.Unmarshal(noteIDsJSON, &assoc.NoteIDs); err != nil {
			return nil, fmt.Errorf("decode association note_ids: %w", err)
		}
	}
	return &assoc, nil
}

// scanAssociations drains rows of associationSelectCols.
func scanAssociations(rows *sql.Rows) ([]repository.AssociationReadModel, error) {
	defer rows.Close()
	var associations []repository.AssociationReadModel
	for rows.Next() {
		assoc, err := scanAssociationRow(rows)
		if err != nil {
			return nil, err
		}
		associations = append(associations, *assoc)
	}
	return associations, rows.Err()
}

// GetAssociation retrieves an association by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.AssociationReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("associations", associationSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
	return scanAssociationRow(row)
}

// ListAssociations returns a paginated list of the associations visible on
// opts.BranchID (ADR-005).
func (s *ReadModelStore) ListAssociations(ctx context.Context, opts repository.ListOptions) ([]repository.AssociationReadModel, int, error) {
	args, n := overlayArgs(opts.BranchID)
	src := overlaySrc("associations", associationSelectCols, "", opts.BranchID)

	var total int
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+src+" a", args...).Scan(&total); err != nil {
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

	// #nosec G201 G202 -- orderColumn and orderDir are validated via switch/if above; src is internal
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf(`
		SELECT `+associationSelectCols+`
		FROM %s a
		ORDER BY %s %s, id ASC
		LIMIT $%d OFFSET $%d
	`, src, orderColumn, orderDir, n, n+1)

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
	args, n := overlayArgs(branchID)
	src := overlaySrc("associations", associationSelectCols, fmt.Sprintf(personAssociationFilter, n), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+associationSelectCols+` FROM `+src+` a
		ORDER BY role, updated_at DESC
	`, append(args, personID)...)
	if err != nil {
		return nil, fmt.Errorf("query associations for person: %w", err)
	}
	return scanAssociations(rows)
}

// ListAssociationsForFamily returns the associations visible on branchID that
// the family owns (#1981).
func (s *ReadModelStore) ListAssociationsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.AssociationReadModel, error) {
	args, n := overlayArgs(branchID)
	src := overlaySrc("associations", associationSelectCols, fmt.Sprintf(familyAssociationFilter, n), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+associationSelectCols+` FROM `+src+` a
		ORDER BY role, updated_at DESC
	`, append(args, familyID)...)
	if err != nil {
		return nil, fmt.Errorf("query associations for family: %w", err)
	}
	return scanAssociations(rows)
}

// SaveAssociation saves or updates an association on the given branch
// (ADR-005). A save always clears any prior tombstone.
func (s *ReadModelStore) SaveAssociation(ctx context.Context, branchID domain.BranchID, assoc *repository.AssociationReadModel) error {
	var noteIDsJSON []byte
	var err error

	if len(assoc.NoteIDs) > 0 {
		noteIDsJSON, err = json.Marshal(assoc.NoteIDs)
		if err != nil {
			return fmt.Errorf("marshal note_ids: %w", err)
		}
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO associations (id, branch_id, person_id, person_name, associate_id, associate_name,
		                         role, phrase, notes, note_ids, gedcom_xref, version, updated_at,
		                         family_id, fact_type, fact_id, deleted)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, NULLIF($6, ''), $7, NULLIF($8, ''), NULLIF($9, ''), $10, NULLIF($11, ''), $12, $13,
		        $14, $15, $16, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			person_id = EXCLUDED.person_id,
			person_name = EXCLUDED.person_name,
			family_id = EXCLUDED.family_id,
			fact_type = EXCLUDED.fact_type,
			fact_id = EXCLUDED.fact_id,
			associate_id = EXCLUDED.associate_id,
			associate_name = EXCLUDED.associate_name,
			role = EXCLUDED.role,
			phrase = EXCLUDED.phrase,
			notes = EXCLUDED.notes,
			note_ids = EXCLUDED.note_ids,
			gedcom_xref = EXCLUDED.gedcom_xref,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, assoc.ID, branchID.UUID(), nullableID(assoc.PersonID), assoc.PersonName, assoc.AssociateID, assoc.AssociateName,
		assoc.Role, assoc.Phrase, assoc.Notes, noteIDsJSON, assoc.GedcomXref, assoc.Version, assoc.UpdatedAt,
		nullableUUID(assoc.FamilyID), nullableString(string(assoc.FactType)), nullableUUID(assoc.FactID))
	if err != nil {
		return fmt.Errorf("save association: %w", err)
	}
	return nil
}

// DeleteAssociation removes an association (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "associations", associationSelectCols, branchID, id); err != nil {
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
	var personID, familyID, parentFamilyID uuid.NullUUID
	var personName, dateRaw, place, placeLat, placeLong, temple, status, statusDate, statusTime, notes sql.NullString
	var dateSort sql.NullTime
	if err := row.Scan(
		&ordinance.ID,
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
		&ordinance.UpdatedAt,
	); err != nil {
		return ordinance, err
	}
	ordinance.PersonID = nullUUIDPtr(personID)
	ordinance.FamilyID = nullUUIDPtr(familyID)
	ordinance.ParentFamilyID = nullUUIDPtr(parentFamilyID)
	ordinance.PersonName = personName.String
	ordinance.DateRaw = dateRaw.String
	if dateSort.Valid {
		ordinance.DateSort = &dateSort.Time
	}
	ordinance.Place = place.String
	ordinance.PlaceLat = nonEmptyStringPtr(placeLat)
	ordinance.PlaceLong = nonEmptyStringPtr(placeLong)
	ordinance.Temple = temple.String
	ordinance.Status = status.String
	ordinance.StatusDate = statusDate.String
	ordinance.StatusTime = statusTime.String
	ordinance.Notes = notes.String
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
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lds_ordinances: %w", err)
	}
	return ordinances, nil
}

// GetLDSOrdinance retrieves an LDS ordinance by ID.
func (s *ReadModelStore) GetLDSOrdinance(ctx context.Context, id uuid.UUID) (*repository.LDSOrdinanceReadModel, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+ldsOrdinanceSelectCols+` FROM lds_ordinances WHERE id = $1`, id)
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
		LIMIT $1 OFFSET $2
	`, ldsOrdinanceSelectCols, orderColumn, orderDir, orderDir)

	rows, err := s.db.QueryContext(ctx, query, opts.Limit, opts.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query lds_ordinances: %w", err)
	}
	defer rows.Close()

	ordinances, err := scanLDSOrdinances(rows)
	if err != nil {
		return nil, 0, err
	}
	return ordinances, total, nil
}

// ListLDSOrdinancesForPerson returns all LDS ordinances for a given person.
func (s *ReadModelStore) ListLDSOrdinancesForPerson(ctx context.Context, personID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+ldsOrdinanceSelectCols+`
		FROM lds_ordinances
		WHERE person_id = $1
		ORDER BY type, date_sort
	`, personID)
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
		WHERE family_id = $1
		ORDER BY type, date_sort
	`, familyID)
	if err != nil {
		return nil, fmt.Errorf("query lds_ordinances for family: %w", err)
	}
	defer rows.Close()

	return scanLDSOrdinances(rows)
}

// SaveLDSOrdinance saves or updates an LDS ordinance.
func (s *ReadModelStore) SaveLDSOrdinance(ctx context.Context, ordinance *repository.LDSOrdinanceReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO lds_ordinances (id, type, type_label, person_id, person_name, family_id, parent_family_id,
		                           date_raw, date_sort, place, place_lat, place_long, temple, status, status_date, status_time, notes, version, updated_at)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, NULLIF($8, ''), $9, NULLIF($10, ''), $11, $12, NULLIF($13, ''), NULLIF($14, ''), NULLIF($15, ''), NULLIF($16, ''), NULLIF($17, ''), $18, $19)
		ON CONFLICT (id) DO UPDATE SET
			type = EXCLUDED.type,
			type_label = EXCLUDED.type_label,
			person_id = EXCLUDED.person_id,
			person_name = EXCLUDED.person_name,
			family_id = EXCLUDED.family_id,
			parent_family_id = EXCLUDED.parent_family_id,
			date_raw = EXCLUDED.date_raw,
			date_sort = EXCLUDED.date_sort,
			place = EXCLUDED.place,
			place_lat = EXCLUDED.place_lat,
			place_long = EXCLUDED.place_long,
			temple = EXCLUDED.temple,
			status = EXCLUDED.status,
			status_date = EXCLUDED.status_date,
			status_time = EXCLUDED.status_time,
			notes = EXCLUDED.notes,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at
	`, ordinance.ID, ordinance.Type, ordinance.TypeLabel, nullableUUID(ordinance.PersonID), ordinance.PersonName,
		nullableUUID(ordinance.FamilyID), nullableUUID(ordinance.ParentFamilyID),
		ordinance.DateRaw, ordinance.DateSort, ordinance.Place,
		nullableStringPtr(ordinance.PlaceLat), nullableStringPtr(ordinance.PlaceLong),
		ordinance.Temple, ordinance.Status, ordinance.StatusDate, ordinance.StatusTime, ordinance.Notes,
		ordinance.Version, ordinance.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save lds_ordinance: %w", err)
	}
	return nil
}

// DeleteLDSOrdinance deletes an LDS ordinance by ID.
func (s *ReadModelStore) DeleteLDSOrdinance(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM lds_ordinances WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete lds_ordinance: %w", err)
	}
	return nil
}

// GPS artifacts (#760): evidence_analyses, evidence_conflicts, research_logs and
// proof_summaries are id-keyed branch-scoped tables with the life-event shape:
// every read goes through overlaySrc / overlayGetQuery (one set-based DISTINCT ON
// query with the main-scope fast path) and every filtered list applies its
// predicate to the winning row, so a branch-side resolution or re-pointed
// subject decides what the branch lists.
const (
	// analysisSelectCols is scanAnalysisRow's column order (unaliased).
	analysisSelectCols = `id, fact_type, subject_id, fact_id, citation_ids, conclusion, research_status, notes,
		version, created_at, updated_at`

	// conflictSelectCols is scanConflictRow's column order (unaliased).
	conflictSelectCols = `id, fact_type, subject_id, fact_id, analysis_ids, description, resolution, status,
		version, created_at, updated_at`

	// researchLogSelectCols is scanResearchLogRow's column order (unaliased).
	researchLogSelectCols = `id, subject_id, subject_type, repository, search_description, outcome, notes,
		search_date, version, created_at, updated_at`

	// proofSummarySelectCols is scanProofSummaryRow's column order (unaliased).
	proofSummarySelectCols = `id, fact_type, subject_id, fact_id, conclusion, argument, analysis_ids, research_status,
		version, created_at, updated_at`

	// GPS artifact filters. %[1]d (and %[2]d) are the placeholder numbers the
	// caller binds after overlayArgs.
	gpsSubjectFilter        = `subject_id = $%[1]d`
	gpsFactFilter           = `fact_type = $%[1]d AND subject_id = $%[2]d`
	gpsConflictStatusFilter = `status = $%[1]d`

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
		if err := cascadeOverlayRows(ctx, tx, t.name, t.cols, gpsSubjectFilter, branchID, subjectID); err != nil {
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
// package constant with %[n]d placeholders, or "") is applied to each id's
// winning row, binding values in order.
func (s *ReadModelStore) queryGPSPage(ctx context.Context, table, cols, filter string, opts repository.ListOptions, scan func(*sql.Rows) error, values ...any) (int, error) {
	args, n := overlayArgs(opts.BranchID)
	if filter != "" {
		placeholders := make([]any, len(values))
		for i := range values {
			placeholders[i] = n + i
		}
		filter = fmt.Sprintf(filter, placeholders...)
		args = append(args, values...)
		n += len(values)
	}
	src := overlaySrc(table, cols, filter, opts.BranchID)

	var total int
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+src+" g", args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count %s: %w", table, err)
	}

	// #nosec G201 G202 -- src, cols and the ORDER BY are internal constants; limit/offset stay bound parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf("SELECT %s FROM %s g ORDER BY %s LIMIT $%d OFFSET $%d", cols, src, gpsListOrder(opts), n, n+1)
	rows, err := s.db.QueryContext(ctx, query, append(args, opts.Limit, opts.Offset)...)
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
// package constant with %[n]d placeholders) selects, binding values in order,
// calling scan once per row in gpsSubjectOrder.
func (s *ReadModelStore) queryGPSFiltered(ctx context.Context, table, cols, filter string, branchID domain.BranchID, scan func(*sql.Rows) error, values ...any) error {
	args, n := overlayArgs(branchID)
	placeholders := make([]any, len(values))
	for i := range values {
		placeholders[i] = n + i
	}
	src := overlaySrc(table, cols, fmt.Sprintf(filter, placeholders...), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, "SELECT "+cols+" FROM "+src+" g ORDER BY "+gpsSubjectOrder, append(args, values...)...)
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
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	return s.db.QueryRowContext(ctx, overlayGetQuery(table, cols), id, branchID.UUID(), domain.MainBranchID.UUID())
}

func scanAnalysisRow(row rowScanner) (*repository.EvidenceAnalysisReadModel, error) {
	var a repository.EvidenceAnalysisReadModel
	var factID uuid.NullUUID
	var citationIDs, researchStatus, notes sql.NullString
	err := row.Scan(&a.ID, &a.FactType, &a.SubjectID, &factID, &citationIDs, &a.Conclusion, &researchStatus, &notes,
		&a.Version, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan evidence_analysis: %w", err)
	}
	a.FactID = nullUUIDPtr(factID)
	a.CitationIDsJSON = citationIDs.String
	a.ResearchStatus = domain.ResearchStatus(researchStatus.String)
	a.Notes = notes.String
	return &a, nil
}

func scanConflictRow(row rowScanner) (*repository.EvidenceConflictReadModel, error) {
	var c repository.EvidenceConflictReadModel
	var factID uuid.NullUUID
	var analysisIDs, resolution sql.NullString
	err := row.Scan(&c.ID, &c.FactType, &c.SubjectID, &factID, &analysisIDs, &c.Description, &resolution, &c.Status,
		&c.Version, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan evidence_conflict: %w", err)
	}
	c.FactID = nullUUIDPtr(factID)
	c.AnalysisIDsJSON = analysisIDs.String
	c.Resolution = resolution.String
	return &c, nil
}

func scanResearchLogRow(row rowScanner) (*repository.ResearchLogReadModel, error) {
	var l repository.ResearchLogReadModel
	var notes sql.NullString
	err := row.Scan(&l.ID, &l.SubjectID, &l.SubjectType, &l.Repository, &l.SearchDescription, &l.Outcome, &notes,
		&l.SearchDate, &l.Version, &l.CreatedAt, &l.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan research_log: %w", err)
	}
	l.Notes = notes.String
	return &l, nil
}

func scanProofSummaryRow(row rowScanner) (*repository.ProofSummaryReadModel, error) {
	var ps repository.ProofSummaryReadModel
	var factID uuid.NullUUID
	var analysisIDs, researchStatus sql.NullString
	err := row.Scan(&ps.ID, &ps.FactType, &ps.SubjectID, &factID, &ps.Conclusion, &ps.Argument, &analysisIDs, &researchStatus,
		&ps.Version, &ps.CreatedAt, &ps.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan proof_summary: %w", err)
	}
	ps.FactID = nullUUIDPtr(factID)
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
	return scanAnalysisRow(s.getGPSRow(ctx, "evidence_analyses", analysisSelectCols, branchID, id))
}

// ListEvidenceAnalyses returns a paginated list of the evidence analyses visible
// on opts.BranchID.
func (s *ReadModelStore) ListEvidenceAnalyses(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceAnalysisReadModel, int, error) {
	var results []repository.EvidenceAnalysisReadModel
	total, err := s.queryGPSPage(ctx, "evidence_analyses", analysisSelectCols, "", opts, collectRows(&results, scanAnalysisRow))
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
		collectRows(&results, scanAnalysisRow), string(factType), subjectID); err != nil {
		return nil, fmt.Errorf("analyses for fact: %w", err)
	}
	return results, nil
}

// GetAnalysesBySubject returns the evidence analyses of a subject visible on
// branchID, regardless of fact type.
func (s *ReadModelStore) GetAnalysesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	var results []repository.EvidenceAnalysisReadModel
	if err := s.queryGPSFiltered(ctx, "evidence_analyses", analysisSelectCols, gpsSubjectFilter, branchID,
		collectRows(&results, scanAnalysisRow), subjectID); err != nil {
		return nil, fmt.Errorf("analyses by subject: %w", err)
	}
	return results, nil
}

// SaveEvidenceAnalysis saves or updates an evidence analysis on the given
// branch (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, analysis *repository.EvidenceAnalysisReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO evidence_analyses (id, branch_id, fact_type, subject_id, citation_ids, conclusion, research_status,
		                               notes, version, created_at, updated_at, fact_id, deleted)
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::JSONB, $6, NULLIF($7, ''), NULLIF($8, ''), $9, $10, $11, $12, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			fact_type = EXCLUDED.fact_type,
			subject_id = EXCLUDED.subject_id,
			fact_id = EXCLUDED.fact_id,
			citation_ids = EXCLUDED.citation_ids,
			conclusion = EXCLUDED.conclusion,
			research_status = EXCLUDED.research_status,
			notes = EXCLUDED.notes,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, analysis.ID, branchID.UUID(), string(analysis.FactType), analysis.SubjectID, analysis.CitationIDsJSON,
		analysis.Conclusion, string(analysis.ResearchStatus), analysis.Notes,
		analysis.Version, analysis.CreatedAt, analysis.UpdatedAt, nullableUUID(analysis.FactID))
	if err != nil {
		return fmt.Errorf("save evidence_analysis: %w", err)
	}
	return nil
}

// DeleteEvidenceAnalysis removes an evidence analysis (ADR-005): a real removal
// on main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "evidence_analyses", analysisSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete evidence_analysis: %w", err)
	}
	return nil
}

// GetEvidenceConflict retrieves an evidence conflict by ID within the branch
// overlay (ADR-005, #760).
func (s *ReadModelStore) GetEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceConflictReadModel, error) {
	return scanConflictRow(s.getGPSRow(ctx, "evidence_conflicts", conflictSelectCols, branchID, id))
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
		collectRows(&results, scanConflictRow), values...)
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
		collectRows(&results, scanConflictRow), subjectID); err != nil {
		return nil, fmt.Errorf("conflicts for subject: %w", err)
	}
	return results, nil
}

// ListUnresolvedConflicts returns the open evidence conflicts visible on
// branchID. overlaySrc resolves each conflict first and applies the status
// predicate to the winning row, so a conflict a branch resolved is not listed on
// that branch even though main's row for it is still open.
func (s *ReadModelStore) ListUnresolvedConflicts(ctx context.Context, branchID domain.BranchID) ([]repository.EvidenceConflictReadModel, error) {
	var results []repository.EvidenceConflictReadModel
	if err := s.queryGPSFiltered(ctx, "evidence_conflicts", conflictSelectCols, gpsConflictStatusFilter, branchID,
		collectRows(&results, scanConflictRow), string(domain.ConflictStatusOpen)); err != nil {
		return nil, fmt.Errorf("unresolved conflicts: %w", err)
	}
	return results, nil
}

// SaveEvidenceConflict saves or updates an evidence conflict on the given branch
// (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveEvidenceConflict(ctx context.Context, branchID domain.BranchID, conflict *repository.EvidenceConflictReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO evidence_conflicts (id, branch_id, fact_type, subject_id, analysis_ids, description, resolution,
		                                status, version, created_at, updated_at, fact_id, deleted)
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::JSONB, $6, NULLIF($7, ''), $8, $9, $10, $11, $12, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			fact_type = EXCLUDED.fact_type,
			subject_id = EXCLUDED.subject_id,
			fact_id = EXCLUDED.fact_id,
			analysis_ids = EXCLUDED.analysis_ids,
			description = EXCLUDED.description,
			resolution = EXCLUDED.resolution,
			status = EXCLUDED.status,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, conflict.ID, branchID.UUID(), string(conflict.FactType), conflict.SubjectID, conflict.AnalysisIDsJSON,
		conflict.Description, conflict.Resolution, string(conflict.Status),
		conflict.Version, conflict.CreatedAt, conflict.UpdatedAt, nullableUUID(conflict.FactID))
	if err != nil {
		return fmt.Errorf("save evidence_conflict: %w", err)
	}
	return nil
}

// DeleteEvidenceConflict removes an evidence conflict (ADR-005): a real removal
// on main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "evidence_conflicts", conflictSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete evidence_conflict: %w", err)
	}
	return nil
}

// GetResearchLog retrieves a research log by ID within the branch overlay
// (ADR-005, #760).
func (s *ReadModelStore) GetResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ResearchLogReadModel, error) {
	return scanResearchLogRow(s.getGPSRow(ctx, "research_logs", researchLogSelectCols, branchID, id))
}

// ListResearchLogs returns a paginated list of the research logs visible on
// opts.BranchID.
func (s *ReadModelStore) ListResearchLogs(ctx context.Context, opts repository.ListOptions) ([]repository.ResearchLogReadModel, int, error) {
	var results []repository.ResearchLogReadModel
	total, err := s.queryGPSPage(ctx, "research_logs", researchLogSelectCols, "", opts, collectRows(&results, scanResearchLogRow))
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
		collectRows(&results, scanResearchLogRow), subjectID); err != nil {
		return nil, fmt.Errorf("research logs for subject: %w", err)
	}
	return results, nil
}

// SaveResearchLog saves or updates a research log on the given branch
// (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveResearchLog(ctx context.Context, branchID domain.BranchID, log *repository.ResearchLogReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO research_logs (id, branch_id, subject_id, subject_type, repository, search_description, outcome,
		                           notes, search_date, version, created_at, updated_at, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9, $10, $11, $12, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			subject_id = EXCLUDED.subject_id,
			subject_type = EXCLUDED.subject_type,
			repository = EXCLUDED.repository,
			search_description = EXCLUDED.search_description,
			outcome = EXCLUDED.outcome,
			notes = EXCLUDED.notes,
			search_date = EXCLUDED.search_date,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, log.ID, branchID.UUID(), log.SubjectID, log.SubjectType, log.Repository, log.SearchDescription,
		string(log.Outcome), log.Notes, log.SearchDate, log.Version, log.CreatedAt, log.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save research_log: %w", err)
	}
	return nil
}

// DeleteResearchLog removes a research log (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "research_logs", researchLogSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete research_log: %w", err)
	}
	return nil
}

// GetProofSummary retrieves a proof summary by ID within the branch overlay
// (ADR-005, #760).
func (s *ReadModelStore) GetProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ProofSummaryReadModel, error) {
	return scanProofSummaryRow(s.getGPSRow(ctx, "proof_summaries", proofSummarySelectCols, branchID, id))
}

// ListProofSummaries returns a paginated list of the proof summaries visible on
// opts.BranchID.
func (s *ReadModelStore) ListProofSummaries(ctx context.Context, opts repository.ListOptions) ([]repository.ProofSummaryReadModel, int, error) {
	var results []repository.ProofSummaryReadModel
	total, err := s.queryGPSPage(ctx, "proof_summaries", proofSummarySelectCols, "", opts, collectRows(&results, scanProofSummaryRow))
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
		collectRows(&results, scanProofSummaryRow), string(factType), subjectID); err != nil {
		return nil, fmt.Errorf("proof summaries for fact: %w", err)
	}
	return results, nil
}

// GetProofSummariesBySubject returns the proof summaries of a subject visible on
// branchID, regardless of fact type.
func (s *ReadModelStore) GetProofSummariesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	var results []repository.ProofSummaryReadModel
	if err := s.queryGPSFiltered(ctx, "proof_summaries", proofSummarySelectCols, gpsSubjectFilter, branchID,
		collectRows(&results, scanProofSummaryRow), subjectID); err != nil {
		return nil, fmt.Errorf("proof summaries by subject: %w", err)
	}
	return results, nil
}

// SaveProofSummary saves or updates a proof summary on the given branch
// (ADR-005); a save always clears any prior tombstone.
func (s *ReadModelStore) SaveProofSummary(ctx context.Context, branchID domain.BranchID, summary *repository.ProofSummaryReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO proof_summaries (id, branch_id, fact_type, subject_id, conclusion, argument, analysis_ids,
		                             research_status, version, created_at, updated_at, fact_id, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::JSONB, NULLIF($8, ''), $9, $10, $11, $12, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			fact_type = EXCLUDED.fact_type,
			subject_id = EXCLUDED.subject_id,
			fact_id = EXCLUDED.fact_id,
			conclusion = EXCLUDED.conclusion,
			argument = EXCLUDED.argument,
			analysis_ids = EXCLUDED.analysis_ids,
			research_status = EXCLUDED.research_status,
			version = EXCLUDED.version,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, summary.ID, branchID.UUID(), string(summary.FactType), summary.SubjectID, summary.Conclusion,
		summary.Argument, summary.AnalysisIDsJSON, string(summary.ResearchStatus),
		summary.Version, summary.CreatedAt, summary.UpdatedAt, nullableUUID(summary.FactID))
	if err != nil {
		return fmt.Errorf("save proof_summary: %w", err)
	}
	return nil
}

// DeleteProofSummary removes a proof summary (ADR-005): a real removal on main,
// a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "proof_summaries", proofSummarySelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete proof_summary: %w", err)
	}
	return nil
}

// dismissalSelectCols is scanDismissalRow's column order (unaliased). The
// duplicate_dismissals table (#1036) has the GPS artifacts' id-keyed overlay
// shape, so it reuses their list and single-row helpers.
const dismissalSelectCols = `id, person1_id, person2_id, reason, version, created_at, updated_at`

func scanDismissalRow(row rowScanner) (*repository.DuplicateDismissalReadModel, error) {
	var d repository.DuplicateDismissalReadModel
	var reason sql.NullString
	err := row.Scan(&d.ID, &d.Person1ID, &d.Person2ID, &reason, &d.Version, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan duplicate_dismissal: %w", err)
	}
	d.Reason = reason.String
	return &d, nil
}

// GetDuplicateDismissal retrieves a duplicate dismissal by pair id within the
// branch overlay (ADR-005, #1036).
func (s *ReadModelStore) GetDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.DuplicateDismissalReadModel, error) {
	return scanDismissalRow(s.getGPSRow(ctx, "duplicate_dismissals", dismissalSelectCols, branchID, id))
}

// ListDuplicateDismissals returns a paginated list of the duplicate dismissals
// visible on opts.BranchID.
func (s *ReadModelStore) ListDuplicateDismissals(ctx context.Context, opts repository.ListOptions) ([]repository.DuplicateDismissalReadModel, int, error) {
	var results []repository.DuplicateDismissalReadModel
	total, err := s.queryGPSPage(ctx, "duplicate_dismissals", dismissalSelectCols, "", opts, collectRows(&results, scanDismissalRow))
	if err != nil {
		return nil, 0, err
	}
	return results, total, nil
}

// SaveDuplicateDismissal saves a duplicate dismissal on the given branch
// (ADR-005); a save always clears any prior tombstone and restamps the
// dismissal time.
func (s *ReadModelStore) SaveDuplicateDismissal(ctx context.Context, branchID domain.BranchID, d *repository.DuplicateDismissalReadModel) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO duplicate_dismissals (id, branch_id, person1_id, person2_id, reason, version, created_at, updated_at, deleted)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			person1_id = EXCLUDED.person1_id,
			person2_id = EXCLUDED.person2_id,
			reason = EXCLUDED.reason,
			version = EXCLUDED.version,
			created_at = EXCLUDED.created_at,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, d.ID, branchID.UUID(), d.Person1ID, d.Person2ID, d.Reason, d.Version, d.CreatedAt, d.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save duplicate_dismissal: %w", err)
	}
	return nil
}

// DeleteDuplicateDismissal removes a duplicate dismissal (ADR-005): a real
// removal on main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "duplicate_dismissals", dismissalSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete duplicate_dismissal: %w", err)
	}
	return nil
}
