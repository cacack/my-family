package gedcom_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// nameValueCases are names by their parts, with the NAME value the exporter
// builds for each (#1821).
var nameValueCases = []struct {
	name  string
	parts repository.PersonNameReadModel
	want  string
}{
	{"given and surname", repository.PersonNameReadModel{GivenName: "Joseph", Surname: "Allen"}, "Joseph /Allen/"},
	{"suffix", repository.PersonNameReadModel{GivenName: "Joseph", Surname: "Allen", NameSuffix: "Jr."}, "Joseph /Allen/ Jr."},
	{"prefix", repository.PersonNameReadModel{NamePrefix: "Lt. Cmndr.", GivenName: "Joseph", Surname: "Allen"}, "Lt. Cmndr. Joseph /Allen/"},
	{"every part", repository.PersonNameReadModel{NamePrefix: "Dr.", GivenName: "Hans", SurnamePrefix: "von", Surname: "Example", NameSuffix: "Jr."}, "Dr. Hans /von Example/ Jr."},
	{"nickname left out", repository.PersonNameReadModel{GivenName: "Joseph", Surname: "Allen", Nickname: "Joe"}, "Joseph /Allen/"},
	{"given only", repository.PersonNameReadModel{GivenName: "Barbara"}, "Barbara"},
	{"given, prefix and suffix", repository.PersonNameReadModel{NamePrefix: "Rev.", GivenName: "Paul", NameSuffix: "Sr."}, "Rev. Paul Sr."},
	{"surname prefix without surname", repository.PersonNameReadModel{GivenName: "Paul", SurnamePrefix: "van"}, "Paul van"},
	{"surname only", repository.PersonNameReadModel{Surname: "Allen"}, "/Allen/"},
	{"prefix and surname", repository.PersonNameReadModel{NamePrefix: "Mrs.", Surname: "Allen"}, "Mrs. /Allen/"},
	{"suffix and surname", repository.PersonNameReadModel{Surname: "Allen", NameSuffix: "Jr."}, "/Allen/ Jr."},
	{"prefix only", repository.PersonNameReadModel{NamePrefix: "Mrs."}, "Mrs."},
	{"nickname only", repository.PersonNameReadModel{Nickname: "Joe"}, "//"},
	{"slash in given name", repository.PersonNameReadModel{GivenName: "Ann a/k/a Nan"}, "Ann a/k/a Nan //"},
	{"slash in suffix", repository.PersonNameReadModel{GivenName: "Ann", NameSuffix: "a/k/a Nan"}, "Ann a/k/a Nan //"},
	{"prefix already in given name", repository.PersonNameReadModel{NamePrefix: "Dr.", GivenName: "Dr. Hans", Surname: "Example"}, "Dr. Hans /Example/"},
	{"surname prefix already in surname", repository.PersonNameReadModel{GivenName: "Hans", SurnamePrefix: "von", Surname: "von Example"}, "Hans /von Example/"},
	{"surname prefix is the surname", repository.PersonNameReadModel{GivenName: "Hans", SurnamePrefix: "von", Surname: "von"}, "Hans /von/"},
	{"surname prefix already in given name", repository.PersonNameReadModel{GivenName: "Hans von", SurnamePrefix: "von", Surname: "Example"}, "Hans von /Example/"},
	{"surname prefix inside given name is another word", repository.PersonNameReadModel{GivenName: "Juan de Dios", SurnamePrefix: "de", Surname: "Leon"}, "Juan de Dios /de Leon/"},
	{"suffix already in given name", repository.PersonNameReadModel{GivenName: "Joseph Jr.", Surname: "Allen", NameSuffix: "Jr."}, "Joseph Jr. /Allen/"},
	{"suffix already in surname", repository.PersonNameReadModel{GivenName: "Joseph", Surname: "Allen Jr.", NameSuffix: "Jr."}, "Joseph /Allen Jr./"},
	{"whole name with suffix in given name", repository.PersonNameReadModel{GivenName: "Joseph Allen Jr.", NameSuffix: "Jr."}, "Joseph Allen Jr."},
	{"whole name with surname prefix in given name", repository.PersonNameReadModel{GivenName: "Paul van Dyke", SurnamePrefix: "van"}, "Paul van Dyke"},
	{"part of a word is not the part", repository.PersonNameReadModel{NamePrefix: "Jo", GivenName: "Joseph", Surname: "Allen", NameSuffix: "en"}, "Jo Joseph /Allen/ en"},
}

// TestExport_NameValueFromParts exports a name with no imported value as 5.5.1
// and 7.0: the NAME value is built from its parts, each part is on its own
// line, and an import of the output stores every part once.
func TestExport_NameValueFromParts(t *testing.T) {
	for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
		for _, tt := range nameValueCases {
			t.Run(string(version)+"/"+tt.name, func(t *testing.T) {
				name := tt.parts
				buf := exportName(t, name, version)
				lines := strings.Split(buf.String(), "\n")
				want := []string{"1 NAME " + tt.want}
				for tag, part := range map[string]string{
					"NPFX": name.NamePrefix, "GIVN": name.GivenName, "SPFX": name.SurnamePrefix,
					"SURN": name.Surname, "NSFX": name.NameSuffix, "NICK": name.Nickname,
				} {
					if part != "" {
						want = append(want, "2 "+tag+" "+part)
					}
				}
				for _, line := range want {
					if !slices.Contains(lines, line) {
						t.Errorf("export lacks %q:\n%s", line, buf.String())
					}
				}

				_, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), buf)
				if err != nil {
					t.Fatal(err)
				}
				if len(persons) != 1 || len(persons[0].Names) != 1 {
					t.Fatalf("import gives %+v, want one person with one name", persons)
				}
				n := persons[0].Names[0]
				got := repository.PersonNameReadModel{
					NamePrefix: n.NamePrefix, GivenName: n.GivenName, SurnamePrefix: n.SurnamePrefix,
					Surname: n.Surname, NameSuffix: n.NameSuffix, Nickname: n.Nickname,
				}
				if got != tt.parts {
					t.Errorf("parts read back = %+v, want %+v", got, tt.parts)
				}
			})
		}
	}
}

// TestExport_NameValueOfPrefixStoredAsGivenName exports names as "Mrs. /Allen/"
// was imported before #1821, with the prefix as the given name too: the value
// says it once.
func TestExport_NameValueOfPrefixStoredAsGivenName(t *testing.T) {
	for surname, want := range map[string]string{"Allen": "1 NAME Mrs. /Allen/", "": "1 NAME Mrs."} {
		out := exportName(t, repository.PersonNameReadModel{NamePrefix: "Mrs.", GivenName: "Mrs.", Surname: surname}, gedcomgo.Version551).String()
		if !slices.Contains(strings.Split(out, "\n"), want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
}

// exportName exports one person whose only name is name.
func exportName(t *testing.T, name repository.PersonNameReadModel, version gedcomgo.Version) *bytes.Buffer {
	t.Helper()
	ctx := context.Background()
	store := memory.NewReadModelStore()
	personID := uuid.New()
	if err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: personID, GivenName: name.GivenName, Surname: name.Surname}); err != nil {
		t.Fatal(err)
	}
	name.ID, name.PersonID, name.IsPrimary = uuid.New(), personID, true
	if err := store.SavePersonName(ctx, domain.MainBranchID, &name); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(store).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
		t.Fatal(err)
	}
	return &buf
}
