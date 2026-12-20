package integration_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// factListsPage is one ListEvents and ListAttributes answer: each page's
// labels in order, and each total.
type factListsPage struct {
	events, attributes         []string
	eventTotal, attributeTotal int
}

// TestPrivacy_FactListsExcludeHiddenOwners checks that ListEvents and
// ListAttributes exclude, in the query, the rows whose owner the privacy does
// not show (#1592), and that every backend answers each view with the same
// page and total, on the mainline and on a research branch that marks the
// visible person private.
func TestPrivacy_FactListsExcludeHiddenOwners(t *testing.T) {
	views := []struct {
		name string
		v    repository.Privacy
		// The events and attributes shown, in list order (marriages sort
		// before births by fact type).
		events, attributes []string
		// The same on the branch, where "visible" is private.
		branchEvents, branchAttributes []string
	}{
		{"owner", repository.Privacy{},
			[]string{"open family", "living family", "private family", "visible", "living", "private"},
			[]string{"living", "private", "visible"},
			[]string{"open family", "living family", "private family", "visible", "living", "private"},
			[]string{"living", "private", "visible"}},
		{"viewer", repository.Privacy{HidePrivate: true},
			[]string{"open family", "living family", "visible", "living"},
			[]string{"living", "visible"},
			[]string{"living"},
			[]string{"living"}},
		{"viewer without living", repository.Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: parityCutoff},
			[]string{"open family", "visible"},
			[]string{"visible"},
			nil, nil},
	}
	got := map[string]map[string]factListsPage{}
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			rs := backend.setup(t).read
			branch := saveFactListsTree(t, ctx, rs)
			for _, view := range views {
				for _, scope := range []struct {
					name                       string
					branchID                   domain.BranchID
					wantEvents, wantAttributes []string
				}{
					{"main", domain.MainBranchID, view.events, view.attributes},
					{"branch", branch, view.branchEvents, view.branchAttributes},
				} {
					key := view.name + " on " + scope.name
					all := listFactLabels(t, ctx, rs, repository.ListOptions{Limit: 100, BranchID: scope.branchID, Privacy: view.v})
					if !slices.Equal(all.events, scope.wantEvents) || all.eventTotal != len(scope.wantEvents) {
						t.Errorf("%s: ListEvents = %v (total %d), want %v", key, all.events, all.eventTotal, scope.wantEvents)
					}
					if !slices.Equal(all.attributes, scope.wantAttributes) || all.attributeTotal != len(scope.wantAttributes) {
						t.Errorf("%s: ListAttributes = %v (total %d), want %v", key, all.attributes, all.attributeTotal, scope.wantAttributes)
					}
					// A second page of one: full, and counted against the rows shown.
					page := listFactLabels(t, ctx, rs, repository.ListOptions{Limit: 1, Offset: 1, BranchID: scope.branchID, Privacy: view.v})
					if want := secondOf(scope.wantEvents); !slices.Equal(page.events, want) || page.eventTotal != len(scope.wantEvents) {
						t.Errorf("%s: ListEvents page 2 = %v (total %d), want %v (total %d)", key, page.events, page.eventTotal, want, len(scope.wantEvents))
					}
					if want := secondOf(scope.wantAttributes); !slices.Equal(page.attributes, want) || page.attributeTotal != len(scope.wantAttributes) {
						t.Errorf("%s: ListAttributes page 2 = %v (total %d), want %v (total %d)", key, page.attributes, page.attributeTotal, want, len(scope.wantAttributes))
					}
					if got[key] == nil {
						got[key] = map[string]factListsPage{}
					}
					got[key][backend.name] = page
				}
			}
		})
	}
	// Every backend that ran answers each page alike.
	for key, pages := range got {
		var first string
		for name, page := range pages {
			if first == "" {
				first = name
				continue
			}
			if fmt.Sprint(page) != fmt.Sprint(pages[first]) {
				t.Errorf("%s: %s page %+v, %s page %+v", key, name, page, first, pages[first])
			}
		}
	}
}

// saveFactListsTree saves, on the mainline, a visible (dead) person, a
// living person and a private person, each with a birth and an occupation,
// and the marriages of an open family, a family with the living partner and a
// private family. It returns a branch on which the visible person is private.
func saveFactListsTree(t *testing.T, ctx context.Context, rs repository.ReadModelStore) domain.BranchID {
	t.Helper()
	main, now := domain.MainBranchID, time.Now().UTC().Truncate(time.Second)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(given string, row repository.PersonReadModel) repository.PersonReadModel {
		row.ID, row.GivenName, row.Surname, row.Version, row.UpdatedAt = uuid.New(), given, "Facts", 1, now
		row.FullName = domain.JoinFullName(row.GivenName, row.Surname)
		must(rs.SavePerson(ctx, main, &row))
		return row
	}
	visible := person("Visible", repository.PersonReadModel{DeathEvidence: true})
	living := person("Living", repository.PersonReadModel{LivingRefDate: parityDate(1990, time.March, 3)})
	private := person("Private", repository.PersonReadModel{DeathEvidence: true, Restriction: "confidential"})
	family := func(restriction domain.Restriction, partners ...uuid.UUID) uuid.UUID {
		f := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &partners[0], RelationshipType: domain.RelationMarriage,
			Restriction: restriction, Version: 1, UpdatedAt: now}
		if len(partners) > 1 {
			f.Partner2ID = &partners[1]
		}
		must(rs.SaveFamily(ctx, main, f))
		return f.ID
	}
	// Each event's date sets its place in the list within its fact type.
	day := 0
	event := func(label, ownerType string, ownerID uuid.UUID, fact domain.FactType) {
		day++
		must(rs.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: ownerType, OwnerID: ownerID,
			FactType: fact, DateSort: parityDate(1850, time.January, day), Description: label, Version: 1, CreatedAt: now}))
	}
	for _, p := range []struct {
		label string
		id    uuid.UUID
	}{{"visible", visible.ID}, {"living", living.ID}, {"private", private.ID}} {
		event(p.label, "person", p.id, domain.FactPersonBirth)
		must(rs.SaveAttribute(ctx, main, &repository.AttributeReadModel{ID: uuid.New(), PersonID: p.id,
			FactType: domain.FactPersonOccupation, Value: p.label, Version: 1, CreatedAt: now}))
	}
	event("open family", "family", family("", visible.ID), domain.FactFamilyMarriage)
	event("living family", "family", family("", visible.ID, living.ID), domain.FactFamilyMarriage)
	event("private family", "family", family("confidential", visible.ID), domain.FactFamilyMarriage)

	branch := domain.BranchID(uuid.New())
	visible.Restriction = "confidential"
	must(rs.SavePerson(ctx, branch, &visible))
	return branch
}

// secondOf returns the page of one at offset 1 of labels: its second label,
// or none.
func secondOf(labels []string) []string {
	if len(labels) < 2 {
		return nil
	}
	return labels[1:2]
}

// listFactLabels returns ListEvents' and ListAttributes' answers for opts as
// labels.
func listFactLabels(t *testing.T, ctx context.Context, rs repository.ReadModelStore, opts repository.ListOptions) factListsPage {
	t.Helper()
	var out factListsPage
	events, total, err := rs.ListEvents(ctx, opts)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	out.eventTotal = total
	for _, e := range events {
		out.events = append(out.events, e.Description)
	}
	attributes, total, err := rs.ListAttributes(ctx, opts)
	if err != nil {
		t.Fatalf("ListAttributes: %v", err)
	}
	out.attributeTotal = total
	for _, a := range attributes {
		out.attributes = append(out.attributes, a.Value)
	}
	return out
}
