package domain

// ReferenceNumber is a user reference number a person or family record was
// given by the program or researcher that made the file: the GEDCOM REFN
// structure, with its optional free-text TYPE (#1856).
//
//	1 REFN 12345
//	  2 TYPE Record number
type ReferenceNumber struct {
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
}
