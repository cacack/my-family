package repository

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

func TestPrivacyFor(t *testing.T) {
	now := time.Date(2026, time.November, 19, 15, 0, 0, 0, time.UTC)
	seeLiving := DefaultTreeSettings()
	hideLiving := DefaultTreeSettings()
	hideLiving.ViewersSeeLiving = false
	hideLiving.LivingThresholdYears = 90
	tests := []struct {
		name      string
		principal Principal
		settings  TreeSettings
		want      Privacy
	}{
		{"owner", Principal{Role: RoleOwner}, hideLiving, Privacy{}},
		{"editor", Principal{Role: RoleEditor}, hideLiving, Privacy{}},
		{"viewer who sees living", Principal{Role: RoleViewer}, seeLiving, Privacy{HidePrivate: true, HideLocalPaths: true, MaskSSNs: true}},
		{"viewer who does not", Principal{Role: RoleViewer}, hideLiving,
			Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: time.Date(1936, time.November, 19, 0, 0, 0, 0, time.UTC), HideLocalPaths: true, MaskSSNs: true}},
		{"anonymous visitor", Principal{Role: RoleViewer, Anonymous: true}, seeLiving,
			Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: time.Date(1916, time.November, 19, 0, 0, 0, 0, time.UTC), HideSubmitters: true, HideAttribution: true, HideLocalPaths: true, MaskSSNs: true}},
		{"anonymous owner role", Principal{Role: RoleOwner, Anonymous: true}, seeLiving,
			Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: time.Date(1916, time.November, 19, 0, 0, 0, 0, time.UTC), HideSubmitters: true, HideAttribution: true, HideLocalPaths: true, MaskSSNs: true}},
		{"no role", Principal{}, seeLiving,
			Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: time.Date(1916, time.November, 19, 0, 0, 0, 0, time.UTC), HideSubmitters: true, HideAttribution: true, HideLocalPaths: true, MaskSSNs: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PrivacyFor(tt.principal, tt.settings, now)
			if got != tt.want {
				t.Errorf("PrivacyFor = %+v, want %+v", got, tt.want)
			}
			if got.SeesAll() != (tt.want == Privacy{}) {
				t.Errorf("SeesAll = %v for %+v", got.SeesAll(), got)
			}
		})
	}
}

// A reader below editor sees a local file reference as its base name and a
// web URL whole (ADR-008 §4, #1678).
func TestPublicFileRef(t *testing.T) {
	tests := []struct{ ref, want string }{
		{"/home/jane.doe/Genealogy/reunion.jpg", "reunion.jpg"},
		{"photos/reunion.jpg", "reunion.jpg"},
		{"reunion.jpg", "reunion.jpg"},
		{`C:\Users\Jane Doe\reunion.jpg`, "reunion.jpg"},
		{`\\server\share\reunion.jpg`, "reunion.jpg"},
		{"file:///home/jane/reunion.jpg", "reunion.jpg"},
		{"/home/jane/photos/", "photos"},
		{"https://example.com/a/reunion.jpg", "https://example.com/a/reunion.jpg"},
		{"HTTP://example.com/a/reunion.jpg", "HTTP://example.com/a/reunion.jpg"},
		{"ftp://example.com/a/reunion.jpg", "reunion.jpg"},
		{"https://jane:secret@example.com/a/reunion.jpg?id=7", "https://example.com/a/reunion.jpg?id=7"},
		{"https://jane@example.com/a/reunion.jpg", "https://example.com/a/reunion.jpg"},
		{"https://jane:pa ss@example.com", "example.com"},
		{"https://jane:pa ss@example.com/a/reunion.jpg", "reunion.jpg"},
		{"ftp://jane:secret@example.com", "example.com"},
		{"file:C:%5CUsers%5CJane%5Creunion.jpg", "reunion.jpg"},
		{"FILE:///home/jane%2Fphotos%2Freunion.jpg", "reunion.jpg"},
		{"photo@2x.png", "photo@2x.png"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := PublicFileRef(tt.ref); got != tt.want {
			t.Errorf("PublicFileRef(%q) = %q, want %q", tt.ref, got, tt.want)
		}
	}
}

// MediaFiles reduces every local reference, translations included, in a copy,
// and passes the files through for a principal who sees local paths.
func TestPrivacy_MediaFiles(t *testing.T) {
	files := []domain.MediaFile{{
		Path:         "/home/jane/reunion.jpg",
		Title:        "Reunion",
		Translations: []domain.MediaTranslation{{Path: "/home/jane/reunion.txt", Format: "text/plain"}},
	}, {Path: "https://example.com/census.jpg"}}
	if got := (Privacy{HidePrivate: true}).MediaFiles(files); !reflect.DeepEqual(got, files) {
		t.Errorf("MediaFiles without HideLocalPaths = %+v, want unchanged", got)
	}
	want := []domain.MediaFile{{
		Path:         "reunion.jpg",
		Title:        "Reunion",
		Translations: []domain.MediaTranslation{{Path: "reunion.txt", Format: "text/plain"}},
	}, {Path: "https://example.com/census.jpg"}}
	if got := (Privacy{HideLocalPaths: true}).MediaFiles(files); !reflect.DeepEqual(got, want) {
		t.Errorf("MediaFiles = %+v, want %+v", got, want)
	}
	if files[0].Path != "/home/jane/reunion.jpg" || files[0].Translations[0].Path != "/home/jane/reunion.txt" {
		t.Errorf("MediaFiles modified its argument: %+v", files)
	}
	if got := (Privacy{HideLocalPaths: true}).MediaFiles(nil); got != nil {
		t.Errorf("MediaFiles(nil) = %+v, want nil", got)
	}
}

// A context with no principal is an anonymous visitor's (ADR-008 §4).
func TestPrivacyFrom_MissingPrincipalFailsSafe(t *testing.T) {
	now := time.Now()
	if got := PrincipalFrom(context.Background()); !got.Anonymous {
		t.Errorf("PrincipalFrom(no principal) = %+v, want anonymous", got)
	}
	if got := PrivacyFrom(context.Background(), now); !got.HideLiving || !got.HidePrivate {
		t.Errorf("PrivacyFrom(no principal) = %+v, want everything protected hidden", got)
	}
	ctx := ContextWithPrincipal(context.Background(), Principal{Role: RoleEditor})
	if got := PrivacyFrom(ctx, now); !got.SeesAll() {
		t.Errorf("PrivacyFrom(editor) = %+v, want nothing hidden", got)
	}
}

func TestPrivacy_Person(t *testing.T) {
	cutoff := time.Date(1916, time.January, 1, 0, 0, 0, 0, time.UTC)
	old := time.Date(1900, time.January, 1, 0, 0, 0, 0, time.UTC)
	recent := time.Date(1990, time.January, 1, 0, 0, 0, 0, time.UTC)
	living := &PersonReadModel{LivingRefDate: &recent}
	dead := &PersonReadModel{LivingRefDate: &old}
	private := &PersonReadModel{LivingRefDate: &old, Restriction: "locked, Confidential"}
	locked := &PersonReadModel{LivingRefDate: &old, Restriction: "locked"}
	tests := []struct {
		name    string
		privacy Privacy
		person  *PersonReadModel
		want    Visibility
	}{
		{"nothing hidden", Privacy{}, private, Visible},
		{"living, living hidden", Privacy{HideLiving: true, LivingCutoff: cutoff}, living, Placeholder},
		{"living, only private hidden", Privacy{HidePrivate: true}, living, Visible},
		{"dead", Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: cutoff}, dead, Visible},
		{"private", Privacy{HidePrivate: true}, private, Hidden},
		{"private, only living hidden", Privacy{HideLiving: true, LivingCutoff: cutoff}, private, Visible},
		{"locked is not private", Privacy{HidePrivate: true}, locked, Visible},
		{"unresolved", Privacy{HidePrivate: true}, nil, Hidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.privacy.Person(tt.person); got != tt.want {
				t.Errorf("Person = %v, want %v", got, tt.want)
			}
			if got := tt.privacy.Protects(tt.person); got != (tt.want != Visible) {
				t.Errorf("Protects = %v, want %v", got, tt.want != Visible)
			}
		})
	}
}

func TestPlaceholderPerson_KeepsOnlyIDAndSex(t *testing.T) {
	ref := time.Date(1990, time.January, 1, 0, 0, 0, 0, time.UTC)
	p := &PersonReadModel{
		ID: uuid.New(), GivenName: "Ada", Surname: "Byron", FullName: "Ada Byron", Gender: domain.GenderFemale,
		BirthDateRaw: "1990", BirthPlace: "London", Notes: "n", Restriction: "confidential",
		LivingRefDate: &ref, ResearchStatus: domain.ResearchStatusCertain, Version: 3, UpdatedAt: time.Now(),
	}
	got := PlaceholderPerson(p, Placeholder)
	want := &PersonReadModel{ID: p.ID, GivenName: "Living", FullName: "Living", Gender: domain.GenderFemale, Version: 3, Visibility: Placeholder}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PlaceholderPerson = %+v, want %+v", got, want)
	}
}
