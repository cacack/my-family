package api

import (
	"context"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Each person a response shows carries the ID of their profile photo, whose
// thumbnail the UI shows for them (#1871). The IDs are read in one batch per
// response, through the privacy store, so a photo or person the caller may
// not see in full gives none.

// profilePhotoIDs sets the profile photo ID of each person in slots, keyed
// by person ID, that has one on branchID. A placeholder's slot is left
// unset: its person is not shown in full.
func (ss *StrictServer) profilePhotoIDs(ctx context.Context, branchID domain.BranchID, slots photoSlots) error {
	if len(slots) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(slots))
	for id := range slots {
		ids = append(ids, id)
	}
	photos, err := ss.server.readStore.ListProfilePhotos(ctx, branchID, ids)
	if err != nil {
		return err
	}
	for _, m := range photos {
		for _, slot := range slots[m.EntityID] {
			*slot = &m.ID
		}
	}
	return nil
}

// photoSlots collects the profile photo slots of a response's people.
type photoSlots map[uuid.UUID][]**uuid.UUID

// add records slot as person id's, unless the person is a placeholder.
func (s photoSlots) add(id uuid.UUID, redacted *bool, slot **uuid.UUID) {
	if redacted != nil && *redacted {
		return
	}
	s[id] = append(s[id], slot)
}

// addPedigree adds node and its ancestors.
func (s photoSlots) addPedigree(node *PedigreeNode) {
	if node == nil {
		return
	}
	s.add(node.Id, node.Redacted, &node.ProfilePhotoId)
	s.addPedigree(node.Father)
	s.addPedigree(node.Mother)
}

// addDescendancy adds node and its descendants.
func (s photoSlots) addDescendancy(node *DescendancyNode) {
	s.add(node.Id, node.Redacted, &node.ProfilePhotoId)
	s.addSpouses(node.Spouses)
	if node.Children == nil {
		return
	}
	for i := range *node.Children {
		s.addDescendancy(&(*node.Children)[i])
	}
}

// addSummary adds a person summary.
func (s photoSlots) addSummary(p *PersonSummary) {
	if p != nil {
		s.add(p.Id, p.Redacted, &p.ProfilePhotoId)
	}
}

// addPeople adds each of people.
func (s photoSlots) addPeople(people []Person) {
	for i := range people {
		s.add(people[i].Id, people[i].Redacted, &people[i].ProfilePhotoId)
	}
}

// addTree adds node, its spouses, its ancestors and its descendants.
func (s photoSlots) addTree(node *TreeNode) {
	if node == nil {
		return
	}
	s.add(node.Id, node.Redacted, &node.ProfilePhotoId)
	s.addSpouses(node.Spouses)
	s.addTree(node.Father)
	s.addTree(node.Mother)
	if node.Children == nil {
		return
	}
	for i := range *node.Children {
		s.addTree(&(*node.Children)[i])
	}
}

// addSpouses adds the spouses of a tree or descendancy node.
func (s photoSlots) addSpouses(spouses *[]SpouseInfo) {
	if spouses == nil {
		return
	}
	for i := range *spouses {
		sp := &(*spouses)[i]
		s.add(sp.Id, sp.Redacted, &sp.ProfilePhotoId)
	}
}

// addFamily adds a family's partners and children.
func (s photoSlots) addFamily(f *FamilyDetail) {
	s.addSummary(f.Partner1)
	s.addSummary(f.Partner2)
	if f.Children == nil {
		return
	}
	for i := range *f.Children {
		s.addSummary((*f.Children)[i].Person)
	}
}
