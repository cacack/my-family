package gedcom_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/gedcom"
)

// TestImportPotentialDuplicateWarnings checks which pairs an import warns
// about: one woman recorded under her maiden and her married name is paired
// through the husband and children both records share, and only through them
// (#1884).
func TestImportPotentialDuplicateWarnings(t *testing.T) {
	const women = `0 @W1@ INDI
1 NAME Mary /Doe/
1 SEX F
1 BIRT
2 DATE 1850
%FAMS1%0 @W2@ INDI
1 NAME Mary /Brown/
1 SEX F
1 BIRT
2 DATE 1850
%FAMS2%`
	const relatives = `0 @H@ INDI
1 NAME John /Doe/
1 SEX M
1 FAMS @F1@
1 FAMS @F2@
0 @C1@ INDI
1 NAME Anna /Doe/
1 SEX F
1 FAMC @F1@
1 FAMC @F2@
0 @C2@ INDI
1 NAME Peter /Doe/
1 SEX M
1 FAMC @F1@
1 FAMC @F2@
0 @F1@ FAM
1 HUSB @H@
1 WIFE @W1@
1 CHIL @C1@
1 CHIL @C2@
0 @F2@ FAM
1 HUSB @H@
1 WIFE @W2@
1 CHIL @C1@
1 CHIL @C2@
`
	tests := []struct {
		name    string
		records string
		want    int
	}{
		{
			name:    "different surnames, shared husband and children",
			records: strings.NewReplacer("%FAMS1%", "1 FAMS @F1@\n", "%FAMS2%", "1 FAMS @F2@\n").Replace(women) + relatives,
			want:    1,
		},
		{
			name:    "different surnames, no shared relatives",
			records: strings.NewReplacer("%FAMS1%", "", "%FAMS2%", "").Replace(women),
			want:    0,
		},
		{
			name:    "same surname, no shared relatives",
			records: strings.NewReplacer("%FAMS1%", "", "%FAMS2%", "", "/Brown/", "/Doe/").Replace(women),
			want:    1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" + tt.records + "0 @S1@ SOUR\n1 TITL Parish register\n0 TRLR\n"
			result, _, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(data))
			if err != nil {
				t.Fatalf("Import failed: %v", err)
			}
			if n := countContaining(result.Warnings, "POTENTIAL_DUPLICATE"); n != tt.want {
				t.Errorf("POTENTIAL_DUPLICATE warnings = %d, want %d; warnings: %v", n, tt.want, result.Warnings)
			}
			if n := countContaining(result.Warnings, "(@W1@ -> @W2@)"); n != tt.want {
				t.Errorf("warnings naming the pair = %d, want %d; warnings: %v", n, tt.want, result.Warnings)
			}
			// The validator also rates the source no record cites as
			// information; an import still leaves that out.
			if n := countContaining(result.Warnings, "[INFO]"); n != tt.want {
				t.Errorf("information findings = %d, want only the %d duplicates; warnings: %v", n, tt.want, result.Warnings)
			}
		})
	}
}
