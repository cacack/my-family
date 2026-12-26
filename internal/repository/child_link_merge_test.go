package repository_test

import (
	"reflect"
	"testing"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TestMergeChildLinks covers which value of each detail is kept and which
// values are reported as dropped (#2283), and that merging the
// same link in again changes nothing.
func TestMergeChildLinks(t *testing.T) {
	type link = repository.FamilyChildReadModel
	type dropped = repository.DroppedChildLinkValue
	exts := func(blocks ...[]domain.GedcomLine) []domain.GedcomExtension {
		var out []domain.GedcomExtension
		for _, lines := range blocks {
			out = append(out, domain.GedcomExtension{Lines: lines})
		}
		return out
	}
	frel := func(v string) []domain.GedcomLine { return []domain.GedcomLine{{Level: 1, Tag: "_FREL", Value: v}} }
	mrel := func(v string) []domain.GedcomLine { return []domain.GedcomLine{{Level: 1, Tag: "_MREL", Value: v}} }
	nested := []domain.GedcomLine{{Level: 1, Tag: "_LINK"}, {Level: 2, Tag: "TITL", Value: "A page"}}
	one, two := 1, 2

	for _, tc := range []struct {
		name                   string
		survivor, merged, want link
		dropped                []dropped
	}{
		{
			name:     "biological without a phrase gives way",
			survivor: link{RelationshipType: domain.ChildBiological},
			merged:   link{RelationshipType: domain.ChildOther, PedigreePhrase: "Stepchild"},
			want:     link{RelationshipType: domain.ChildOther, PedigreePhrase: "Stepchild"},
			dropped:  []dropped{{Field: repository.ChildLinkRelationshipType, Value: "biological", Kept: "other", FromSurvivor: true}},
		},
		{
			name:     "the merged person's biological without a phrase is reported",
			survivor: link{RelationshipType: domain.ChildAdopted},
			merged:   link{RelationshipType: domain.ChildBiological},
			want:     link{RelationshipType: domain.ChildAdopted},
			dropped:  []dropped{{Field: repository.ChildLinkRelationshipType, Value: "biological", Kept: "adopted"}},
		},
		{
			name:     "a link that holds no type is biological",
			survivor: link{},
			merged:   link{RelationshipType: domain.ChildBiological},
			want:     link{},
		},
		{
			name:     "extensions do not follow the type",
			survivor: link{RelationshipType: domain.ChildAdopted, GedcomExtensions: exts(mrel("Adopted"))},
			merged:   link{RelationshipType: domain.ChildFoster, GedcomExtensions: exts(frel("Foster"), mrel("Foster"))},
			want:     link{RelationshipType: domain.ChildAdopted, GedcomExtensions: exts(mrel("Adopted"), frel("Foster"))},
			dropped: []dropped{
				{Field: repository.ChildLinkRelationshipType, Value: "foster", Kept: "adopted"},
				{Field: repository.ChildLinkGedcomExtension, Value: "_MREL Foster", Kept: "_MREL Adopted"},
			},
		},
		{
			name:     "biological with a phrase is kept",
			survivor: link{RelationshipType: domain.ChildBiological, PedigreePhrase: "By DNA"},
			merged:   link{RelationshipType: domain.ChildAdopted},
			want:     link{RelationshipType: domain.ChildBiological, PedigreePhrase: "By DNA"},
			dropped:  []dropped{{Field: repository.ChildLinkRelationshipType, Value: "adopted", Kept: "biological"}},
		},
		{
			name:     "a phrase for the same type is taken",
			survivor: link{RelationshipType: domain.ChildAdopted},
			merged:   link{RelationshipType: domain.ChildAdopted, PedigreePhrase: "By the husband"},
			want:     link{RelationshipType: domain.ChildAdopted, PedigreePhrase: "By the husband"},
		},
		{
			name:     "a phrase for another type goes with it",
			survivor: link{RelationshipType: domain.ChildFoster},
			merged:   link{RelationshipType: domain.ChildAdopted, PedigreePhrase: "By the husband"},
			want:     link{RelationshipType: domain.ChildFoster},
			dropped: []dropped{
				{Field: repository.ChildLinkRelationshipType, Value: "adopted", Kept: "foster"},
				{Field: repository.ChildLinkPedigreePhrase, Value: "By the husband"},
			},
		},
		{
			name:     "different phrases and notes",
			survivor: link{RelationshipType: domain.ChildOther, PedigreePhrase: "Ward", Notes: "Mine"},
			merged:   link{RelationshipType: domain.ChildOther, PedigreePhrase: "Stepchild", Notes: "Theirs"},
			want:     link{RelationshipType: domain.ChildOther, PedigreePhrase: "Ward", Notes: "Mine"},
			dropped: []dropped{
				{Field: repository.ChildLinkPedigreePhrase, Value: "Stepchild", Kept: "Ward"},
				{Field: repository.ChildLinkNotes, Value: "Theirs", Kept: "Mine"},
			},
		},
		{
			name:     "equal values are not reported",
			survivor: link{RelationshipType: domain.ChildAdopted, PedigreePhrase: "P", Notes: "N", GedcomExtensions: exts(frel("Adopted"))},
			merged:   link{RelationshipType: domain.ChildAdopted, PedigreePhrase: "P", Notes: "N", GedcomExtensions: exts(frel("Adopted"))},
			want:     link{RelationshipType: domain.ChildAdopted, PedigreePhrase: "P", Notes: "N", GedcomExtensions: exts(frel("Adopted"))},
		},
		{
			name:     "extensions by tag",
			survivor: link{GedcomExtensions: exts(frel("Natural"))},
			merged:   link{GedcomExtensions: exts(frel("Adopted"), mrel("Natural"), nested)},
			want:     link{GedcomExtensions: exts(frel("Natural"), mrel("Natural"), nested)},
			dropped:  []dropped{{Field: repository.ChildLinkGedcomExtension, Value: "_FREL Adopted", Kept: "_FREL Natural"}},
		},
		{
			name:     "an extension with subordinate lines",
			survivor: link{GedcomExtensions: exts([]domain.GedcomLine{{Level: 1, Tag: "_LINK", Value: "x"}})},
			merged:   link{GedcomExtensions: exts(nested)},
			want:     link{GedcomExtensions: exts([]domain.GedcomLine{{Level: 1, Tag: "_LINK", Value: "x"}})},
			dropped:  []dropped{{Field: repository.ChildLinkGedcomExtension, Value: "_LINK\n  TITL A page", Kept: "_LINK x"}},
		},
		{
			name:     "a missing birth order is taken",
			survivor: link{},
			merged:   link{Sequence: &two},
			want:     link{Sequence: &two},
		},
		{
			name:     "another birth order is not reported",
			survivor: link{Sequence: &one},
			merged:   link{Sequence: &two},
			want:     link{Sequence: &one},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, drops := repository.MergeChildLinks(tc.survivor, tc.merged)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("link = %+v, want %+v", got, tc.want)
			}
			if !reflect.DeepEqual(drops, tc.dropped) {
				t.Errorf("dropped = %+v, want %+v", drops, tc.dropped)
			}
			if again, _ := repository.MergeChildLinks(got, tc.merged); !reflect.DeepEqual(again, got) {
				t.Errorf("merged again = %+v, want %+v", again, got)
			}
		})
	}
}
