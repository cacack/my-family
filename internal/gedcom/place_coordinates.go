package gedcom

import (
	"fmt"

	"github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/repository"
)

// placeCoordinates returns the MAP coordinates of a PLAC, each half nil when
// absent. A pair under a PLAC that names no place (repository.PlaceKey is "")
// is kept as the record's own pair, so export can write it back, and reported
// as a warning naming the record and the event or attribute tag: the map
// leaves such a pair out, having no place to name it by (#1807).
func placeCoordinates(detail *gedcom.PlaceDetail, record, tag string, result *ImportResult) (lat, long *string) {
	if detail == nil || detail.Coordinates == nil {
		return nil, nil
	}
	if v := detail.Coordinates.Latitude; v != "" {
		lat = &v
	}
	if v := detail.Coordinates.Longitude; v != "" {
		long = &v
	}
	if (lat != nil || long != nil) && repository.PlaceKey(detail.Name) == "" {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("%s: %s coordinates have no place name; kept on the record", record, tag))
	}
	return lat, long
}

// ldsPlaceCoordinates returns the MAP coordinates of an ordinance's PLAC. An
// ordinance PLAC is written only from a place name (gedcom-go writes no
// valueless ordinance PLAC), so a pair under a nameless one cannot be written
// back; it is dropped and reported instead of kept as placeCoordinates does.
func ldsPlaceCoordinates(ord *gedcom.LDSOrdinance, record string, result *ImportResult) (lat, long *string) {
	if ord.Place == "" && ord.PlaceDetail != nil && ord.PlaceDetail.Coordinates != nil &&
		(ord.PlaceDetail.Coordinates.Latitude != "" || ord.PlaceDetail.Coordinates.Longitude != "") {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("%s: %s coordinates have no place name; dropped", record, ord.Type))
		return nil, nil
	}
	return placeCoordinates(ord.PlaceDetail, record, string(ord.Type), result)
}
