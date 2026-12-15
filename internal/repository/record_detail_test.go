package repository_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

func TestMarkLegacyDeathDetail(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	death := func(e repository.EventReadModel) repository.EventReadModel {
		e.ID, e.OwnerType, e.FactType = uuid.New(), "person", domain.FactPersonDeath
		if e.CreatedAt.IsZero() {
			e.CreatedAt = at
		}
		return e
	}
	recordDeath := &repository.PersonReadModel{DeathPlace: "Boston"}
	tests := []struct {
		name   string
		person *repository.PersonReadModel
		events []repository.EventReadModel
		want   []bool
	}{
		{"earliest detail row marked", recordDeath, []repository.EventReadModel{
			death(repository.EventReadModel{Age: "40", CreatedAt: at.Add(time.Second)}),
			death(repository.EventReadModel{Address: &domain.Address{City: "Boston"}}),
		}, []bool{false, true}},
		{"already marked", recordDeath, []repository.EventReadModel{
			death(repository.EventReadModel{Cause: "Fever"}),
			death(repository.EventReadModel{Cause: "Fever", HoldsRecordDetail: true, CreatedAt: at.Add(time.Second)}),
		}, []bool{false, true}},
		{"no record death", &repository.PersonReadModel{}, []repository.EventReadModel{
			death(repository.EventReadModel{Cause: "Fever"}),
		}, []bool{false}},
		{"no person", nil, []repository.EventReadModel{death(repository.EventReadModel{Cause: "Fever"})}, []bool{false}},
		{"rows the record could hold, or with nothing it cannot", recordDeath, []repository.EventReadModel{
			death(repository.EventReadModel{Cause: "Fever", DateRaw: "1890"}),
			death(repository.EventReadModel{Cause: "Fever", Place: "Boston"}),
			death(repository.EventReadModel{Cause: "Fever", Notes: "n"}),
			death(repository.EventReadModel{Cause: "Fever", TypeDetail: "t"}),
			death(repository.EventReadModel{Cause: "Fever", IsNegated: true}),
			death(repository.EventReadModel{Description: "Drowned"}),
			death(repository.EventReadModel{Description: "Drowned", Cause: "Drowning"}),
			{ID: uuid.New(), OwnerType: "person", FactType: domain.FactPersonBurial, Cause: "Fever"},
		}, []bool{false, false, false, false, false, false, false, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository.MarkLegacyDeathDetail(tt.person, tt.events)
			for i, e := range tt.events {
				if e.HoldsRecordDetail != tt.want[i] {
					t.Errorf("event %d HoldsRecordDetail = %v, want %v", i, e.HoldsRecordDetail, tt.want[i])
				}
			}
		})
	}
}
