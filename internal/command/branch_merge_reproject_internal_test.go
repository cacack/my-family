package command

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// A landed life event whose main row is missing is gone for a logged reason
// when its owner is gone from main (the owner's delete cascade), so a resume
// does not re-create it; with the owner still there it is repaired.
func TestGoneForLoggedReason_LifeEventOwner(t *testing.T) {
	ctx := context.Background()
	reads := memory.NewReadModelStore()
	h := NewHandler(memory.NewEventStore(), reads)
	kept := &repository.PersonReadModel{ID: uuid.New(), Version: 1}
	if err := reads.SavePerson(ctx, domain.MainBranchID, kept); err != nil {
		t.Fatal(err)
	}
	keptFamily := &repository.FamilyReadModel{ID: uuid.New(), Version: 1}
	if err := reads.SaveFamily(ctx, domain.MainBranchID, keptFamily); err != nil {
		t.Fatal(err)
	}
	created := func(person, family *uuid.UUID) []repository.StoredEvent {
		data, err := json.Marshal(domain.LifeEventCreated{EventID: uuid.New(), PersonID: person, FamilyID: family})
		if err != nil {
			t.Fatal(err)
		}
		return []repository.StoredEvent{{EventType: "LifeEventCreated", Data: data}}
	}
	gone, missing := uuid.New(), uuid.New()
	for _, tc := range []struct {
		name   string
		events []repository.StoredEvent
		want   bool
	}{
		{"person kept", created(&kept.ID, nil), false},
		{"person gone", created(&gone, nil), true},
		{"family kept", created(nil, &keptFamily.ID), false},
		{"family gone", created(nil, &missing), true},
		{"no create", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := h.goneForLoggedReason(ctx, streamGroup{streamID: uuid.New(), streamType: lifeEventStreamType}, tc.events, false)
			if err != nil || got != tc.want {
				t.Errorf("goneForLoggedReason = %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}
