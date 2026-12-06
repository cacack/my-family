package domain

// GedcomExtension is an extension structure a GEDCOM import keeps as written
// because the app has no field for it (ADR-013, #1858): a line whose tag
// begins with an underscore, with its subordinate lines. Export writes it
// back where it sat.
//
//	1 _WLNK
//	  2 TITL A web link
//	  2 NOTE https://example.com/page
type GedcomExtension struct {
	// Under is the standard substructure of the owner the extension sits in:
	// "DATA" for a citation's DATA, or "BIRT", "DEAT" or "MARR" for the event
	// a person or family record holds; empty when it sits directly under the
	// owner's own line (the record, the citation's SOUR, the CHIL, a life
	// event or attribute).
	Under string `json:"under,omitempty"`
	// Lines are the extension's lines in file order, the extension line
	// first. Levels are relative to the line it sits under, so the extension
	// line is level 1.
	Lines []GedcomLine `json:"lines"`
}

// GedcomLine is one line of a GedcomExtension, its value as written.
type GedcomLine struct {
	Level int    `json:"level"`
	Tag   string `json:"tag"`
	Value string `json:"value,omitempty"`
}
