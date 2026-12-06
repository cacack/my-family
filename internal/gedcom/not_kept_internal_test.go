package gedcom

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/repository/memory"
)

func TestTagPathCounts(t *testing.T) {
	tests := []struct {
		name string
		file string
		want map[string]int
	}{
		{
			name: "record lines by path, the record's own line included",
			file: "0 @I1@ INDI\n1 NAME A /B/\n2 GIVN A\n1 BIRT\n2 DATE 1900\n1 DEAT\n2 DATE 1970\n0 @I2@ INDI\n",
			want: map[string]int{"INDI": 2, "INDI.NAME": 1, "INDI.NAME.GIVN": 1, "INDI.BIRT": 1, "INDI.BIRT.DATE": 1, "INDI.DEAT": 1, "INDI.DEAT.DATE": 1},
		},
		{
			name: "CONT and CONC continue a value and are not counted",
			file: "0 @S1@ SOUR\n1 TEXT one\n2 CONT two\n2 CONC three\n",
			want: map[string]int{"SOUR": 1, "SOUR.TEXT": 1},
		},
		{
			name: "a tag no one anticipated is counted like any other",
			file: "0 @X1@ _THING\n1 _PART x\n2 _DEEPER y\n0 @I1@ INDI\n1 _NEW z\n",
			want: map[string]int{"_THING": 1, "_THING._PART": 1, "_THING._PART._DEEPER": 1, "INDI": 1, "INDI._NEW": 1},
		},
		{
			name: "HEAD and TRLR are not counted",
			file: "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n0 TRLR\n",
			want: map[string]int{"INDI": 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := decoder.Decode(strings.NewReader(tt.file))
			if err != nil {
				t.Fatal(err)
			}
			if got := tagPathCounts(doc.Records); !maps.Equal(got, tt.want) {
				t.Errorf("tagPathCounts = %v, want %v", got, tt.want)
			}
		})
	}
}

// An empty store keeps nothing, so every counted path is not kept, whatever
// its tag: the summary comes from the counts, not from a list of known tags.
func TestNotKeptStructures_EmptyStoreKeepsNothing(t *testing.T) {
	counts := map[string]int{"INDI": 2, "INDI._NOBODY_EXPECTS": 3, "SOUR.TITL": 1}
	for _, version := range []gedcom.Version{gedcom.Version55, gedcom.Version551, gedcom.Version70, "5.5.5", ""} {
		t.Run(string(version), func(t *testing.T) {
			got, err := NotKeptStructures(context.Background(), memory.NewReadModelStore(), version, counts)
			if err != nil {
				t.Fatal(err)
			}
			want := []NotKept{{Path: "INDI", Count: 2}, {Path: "INDI._NOBODY_EXPECTS", Count: 3}, {Path: "SOUR.TITL", Count: 1}}
			if !slices.Equal(got, want) {
				t.Errorf("NotKeptStructures = %v, want %v", got, want)
			}
		})
	}
}
