package memory

import (
	"bytes"
	"context"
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
	var latest *importReport
	var latestID uuid.UUID
	for id, r := range s.reports {
		if latest == nil || r.startedAt.After(latest.startedAt) ||
			(r.startedAt.Equal(latest.startedAt) && id.String() > latestID.String()) {
			latest, latestID = &r, id
		}
	}
	if latest == nil {
		return nil, false, nil
	}
	return bytes.Clone(latest.report), true, nil
}
