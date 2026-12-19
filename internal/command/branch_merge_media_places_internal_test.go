package command

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

func mediaEvent(t *testing.T, id uuid.UUID, e domain.Event) repository.StoredEvent {
	t.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return repository.StoredEvent{StreamID: id, StreamType: "Media", EventType: e.EventType(), Data: data}
}

func TestCarriesPlacesAndMergeDrops(t *testing.T) {
	id := uuid.New()
	carry := mediaEvent(t, id, domain.NewMediaUpdated(id, map[string]any{domain.MediaAddPlacesChange: []domain.MediaPlace{{}}}))
	title := mediaEvent(t, id, domain.NewMediaUpdated(id, map[string]any{"title": "x"}))
	drop := mediaEvent(t, id, domain.NewMediaDeleted(id, domain.MediaMergeDeleteReason))
	userDelete := mediaEvent(t, id, domain.NewMediaDeleted(id, "user request"))
	bad := repository.StoredEvent{StreamID: id, EventType: "MediaUpdated", Data: []byte("{")}
	badDelete := repository.StoredEvent{StreamID: id, EventType: "MediaDeleted", Data: []byte("{")}

	for _, tc := range []struct {
		name          string
		events        []repository.StoredEvent
		carries, drop bool
		wantErr       bool
	}{
		{name: "empty"},
		{name: "title edit", events: []repository.StoredEvent{title}},
		{name: "carry", events: []repository.StoredEvent{title, carry}, carries: true},
		{name: "merge drop", events: []repository.StoredEvent{drop}, drop: true},
		{name: "user delete", events: []repository.StoredEvent{userDelete}},
		{name: "drop then carry", events: []repository.StoredEvent{drop, carry}, carries: true},
		{name: "undecodable update", events: []repository.StoredEvent{bad}, wantErr: true},
		{name: "undecodable delete", events: []repository.StoredEvent{badDelete}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := streamGroup{streamID: id, streamType: "Media", events: tc.events}
			carries, err1 := carriesPlaces(group)
			drops, err2 := mergeDrops(group)
			if tc.wantErr {
				if err1 == nil && err2 == nil {
					t.Fatal("want a decode error")
				}
				return
			}
			if err1 != nil || err2 != nil {
				t.Fatalf("errors = %v, %v", err1, err2)
			}
			if carries != tc.carries || drops != tc.drop {
				t.Errorf("carries, drops = %v, %v; want %v, %v", carries, drops, tc.carries, tc.drop)
			}
		})
	}
}

// TestCarryLands covers the outcomes decided without reading main.
func TestCarryLands(t *testing.T) {
	id := uuid.New()
	carry := mediaEvent(t, id, domain.NewMediaUpdated(id, map[string]any{domain.MediaAddPlacesChange: []domain.MediaPlace{{}}}))
	create := repository.StoredEvent{StreamID: id, EventType: "MediaCreated", Data: []byte("{}")}
	deleted := mediaEvent(t, id, domain.NewMediaDeleted(id, "user request"))
	group := func(events ...repository.StoredEvent) streamGroup {
		return streamGroup{streamID: id, streamType: "Media", events: events}
	}
	h := &Handler{}
	for _, tc := range []struct {
		name  string
		group streamGroup
		plan  evidencePlan
		want  bool
	}{
		{name: "left out", group: group(carry), plan: evidencePlan{}},
		{name: "removed since the claim", group: group(carry), want: false, plan: evidencePlan{
			replayed: map[uuid.UUID]streamGroup{id: group(carry)}, removed: map[uuid.UUID]bool{id: true},
		}},
		{name: "landed", group: group(carry), want: true, plan: evidencePlan{
			replayed: map[uuid.UUID]streamGroup{id: group(carry)}, landed: map[uuid.UUID]bool{id: true},
		}},
		{name: "deleted by the replay", group: group(carry, deleted), want: true, plan: evidencePlan{
			replayed: map[uuid.UUID]streamGroup{id: group(carry, deleted)},
		}},
		{name: "created by the replay", group: group(create, carry), want: true, plan: evidencePlan{
			replayed: map[uuid.UUID]streamGroup{id: group(create, carry)},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := h.carryLands(context.Background(), tc.group, tc.plan)
			if err != nil || got != tc.want {
				t.Errorf("carryLands = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
