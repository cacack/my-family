package command_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Commands that write more than one stream append them in one transaction
// (ADR-014): a failure on any stream leaves the log and the read model as
// they were.

var errStreamTypeFailed = errors.New("injected append failure")

// failingStreamTypeStore fails any append that touches a stream of one type,
// whether through Append or AppendStreams, before anything is stored.
type failingStreamTypeStore struct {
	*memory.EventStore
	streamType string
}

func (s failingStreamTypeStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if streamType == s.streamType {
		return errStreamTypeFailed
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func (s failingStreamTypeStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	for _, a := range appends {
		if a.StreamType == s.streamType {
			return errStreamTypeFailed
		}
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

func logSize(t *testing.T, store repository.EventStore) int {
	t.Helper()
	events, err := store.ReadAll(context.Background(), 0, 100000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return len(events)
}

// A create whose new conflict fails to append stores neither the analysis
// nor the conflict.
func TestCreateEvidenceAnalysis_FailedConflictWritesNothing(t *testing.T) {
	ctx := context.Background()
	store := failingStreamTypeStore{memory.NewEventStore(), "EvidenceConflict"}
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(store, readStore)
	subjectID := uuid.New()
	if _, err := handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
		FactType: "person_birth", SubjectID: subjectID, Conclusion: "Born in 1850",
	}); err != nil {
		t.Fatalf("first CreateEvidenceAnalysis: %v", err)
	}
	before := logSize(t, store)

	_, err := handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
		FactType: "person_birth", SubjectID: subjectID, Conclusion: "Born in 1852",
	})
	if !errors.Is(err, errStreamTypeFailed) {
		t.Fatalf("CreateEvidenceAnalysis = %v, want the injected failure", err)
	}
	if got := logSize(t, store); got != before {
		t.Errorf("log grew from %d to %d events, want none from the failed create", before, got)
	}
	analyses, err := readStore.GetAnalysesForFact(ctx, domain.MainBranchID, "person_birth", subjectID)
	if err != nil {
		t.Fatalf("GetAnalysesForFact: %v", err)
	}
	if len(analyses) != 1 {
		t.Errorf("read model holds %d analyses, want only the first", len(analyses))
	}
}

// An update whose new conflict fails to append leaves the analysis as it was.
func TestUpdateEvidenceAnalysis_FailedConflictWritesNothing(t *testing.T) {
	ctx := context.Background()
	store := failingStreamTypeStore{memory.NewEventStore(), "EvidenceConflict"}
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(store, readStore)
	subjectID := uuid.New()
	var ids []uuid.UUID
	for _, conclusion := range []string{"Born in 1850", "Born in 1850"} {
		res, err := handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
			FactType: "person_birth", SubjectID: subjectID, Conclusion: conclusion,
		})
		if err != nil {
			t.Fatalf("CreateEvidenceAnalysis: %v", err)
		}
		ids = append(ids, res.ID)
	}
	before := logSize(t, store)

	conclusion := "Born in 1852"
	_, err := handler.UpdateEvidenceAnalysis(ctx, command.UpdateEvidenceAnalysisInput{ID: ids[1], Conclusion: &conclusion, Version: 1})
	if !errors.Is(err, errStreamTypeFailed) {
		t.Fatalf("UpdateEvidenceAnalysis = %v, want the injected failure", err)
	}
	if got := logSize(t, store); got != before {
		t.Errorf("log grew from %d to %d events, want none from the failed update", before, got)
	}
	got, err := readStore.GetEvidenceAnalysis(ctx, domain.MainBranchID, ids[1])
	if err != nil || got == nil {
		t.Fatalf("GetEvidenceAnalysis = %v, %v", got, err)
	}
	if got.Conclusion != "Born in 1850" || got.Version != 1 {
		t.Errorf("analysis = %q v%d, want it unchanged", got.Conclusion, got.Version)
	}
}

// analysesForFactFailingStore fails conflict detection's first read.
type analysesForFactFailingStore struct {
	*memory.ReadModelStore
}

func (s analysesForFactFailingStore) GetAnalysesForFact(context.Context, domain.BranchID, domain.FactType, uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	return nil, errStreamTypeFailed
}

// Conflict detection stays non-critical now that it runs before the write: a
// detection failure writes the analysis without a conflict.
func TestEvidenceAnalysis_DetectionFailureStillWrites(t *testing.T) {
	ctx := context.Background()
	readStore := analysesForFactFailingStore{memory.NewReadModelStore()}
	handler := command.NewHandler(memory.NewEventStore(), readStore)

	created, err := handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
		FactType: "person_birth", SubjectID: uuid.New(), Conclusion: "Born in 1850",
	})
	if err != nil {
		t.Fatalf("CreateEvidenceAnalysis: %v", err)
	}
	if created.ConflictID != nil {
		t.Errorf("ConflictID = %v, want none when detection fails", created.ConflictID)
	}
	conclusion := "Born in 1852"
	updated, err := handler.UpdateEvidenceAnalysis(ctx, command.UpdateEvidenceAnalysisInput{ID: created.ID, Conclusion: &conclusion, Version: created.Version})
	if err != nil {
		t.Fatalf("UpdateEvidenceAnalysis: %v", err)
	}
	if updated.Version != 2 || updated.ConflictID != nil {
		t.Errorf("update = v%d conflict %v, want v2 and no conflict", updated.Version, updated.ConflictID)
	}
}
