package memory

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// Compile-time assertion that ImportStore satisfies the interface.
var _ repository.ImportStore = (*ImportStore)(nil)

// ImportStore is an in-memory implementation of repository.ImportStore.
type ImportStore struct {
	mu      sync.RWMutex
	reports map[uuid.UUID]importReport
}

type importReport struct {
	startedAt time.Time
	report    []byte
}

// NewImportStore creates a new in-memory import store.
func NewImportStore() *ImportStore {
	return &ImportStore{reports: make(map[uuid.UUID]importReport)}
}

// SaveImport saves the report of the import id, replacing any earlier one.
func (s *ImportStore) SaveImport(_ context.Context, id uuid.UUID, startedAt time.Time, report []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports[id] = importReport{startedAt: startedAt, report: bytes.Clone(report)}
	return nil
}

// Import returns the report saved for the import id.
func (s *ImportStore) Import(_ context.Context, id uuid.UUID) ([]byte, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.reports[id]
	return bytes.Clone(r.report), ok, nil
}

// LatestImport returns the report of the import started last.
func (s *ImportStore) LatestImport(_ context.Context) ([]byte, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := s.newestFirst()
	if len(ids) == 0 {
		return nil, false, nil
	}
	return bytes.Clone(s.reports[ids[0]].report), true, nil
}

// PruneImports removes every report but those of the keep imports started
// last.
func (s *ImportStore) PruneImports(_ context.Context, keep int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := s.newestFirst()
	for _, id := range ids[min(keep, len(ids)):] {
		delete(s.reports, id)
	}
	return nil
}

// newestFirst returns the IDs of the reports, the one started last first, in
// the order the SQL stores use (started_at, then id, descending).
func (s *ImportStore) newestFirst() []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(s.reports))
	for id := range s.reports {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		if c := s.reports[b].startedAt.Compare(s.reports[a].startedAt); c != 0 {
			return c
		}
		return strings.Compare(b.String(), a.String())
	})
	return ids
}
