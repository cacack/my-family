package repository

import (
	"cmp"
	"slices"
)

// OneProfilePhotoEach returns the profile photo of each person among items,
// the marked items a store read for ListProfilePhotos (#1871): an image
// (MediaReadModel.MayBeImage) owned by a person. A person has at most one, but
// a branch merge can leave two marked, so where there are several the most
// recently updated wins, then the greater ID. The result is ordered by owner.
func OneProfilePhotoEach(items []MediaReadModel) []MediaReadModel {
	items = slices.DeleteFunc(slices.Clone(items), func(m MediaReadModel) bool {
		return !m.ProfilePhoto || m.EntityType != "person" || !m.MayBeImage()
	})
	slices.SortFunc(items, func(a, b MediaReadModel) int {
		return cmp.Or(
			slices.Compare(a.EntityID[:], b.EntityID[:]),
			b.UpdatedAt.Compare(a.UpdatedAt),
			slices.Compare(b.ID[:], a.ID[:]),
		)
	})
	return slices.CompactFunc(items, func(a, b MediaReadModel) bool { return a.EntityID == b.EntityID })
}
