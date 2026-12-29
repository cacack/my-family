package repository

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/cacack/my-family/internal/domain"
)

// Principal is who reads the tree, as ADR-008 §4 tells them apart: the role
// they hold, and whether they are an anonymous visitor (who holds the viewer
// role without an account).
type Principal struct {
	Role      Role
	Anonymous bool
}

type principalKey struct{}

// ContextWithPrincipal returns ctx carrying who makes the request, so the
// read side shows them what ADR-008 §4 allows.
func ContextWithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal on ctx. A context carrying none is an
// anonymous visitor's, so a missing principal fails safe (ADR-008 §4).
func PrincipalFrom(ctx context.Context) Principal {
	if p, ok := ctx.Value(principalKey{}).(Principal); ok {
		return p
	}
	return Principal{Anonymous: true}
}

// Visibility is how a record appears to a principal (ADR-008 §5).
type Visibility int

const (
	// Visible records are shown in full.
	Visible Visibility = iota
	// Placeholder people keep their ID, family links and sex and nothing else
	// (ADR-008 §3).
	Placeholder
	// Hidden records are omitted: absent from lists, not found on fetch.
	Hidden
)

// PlaceholderGivenName is the given name a protected person is shown with.
const PlaceholderGivenName = "Living"

// Privacy is what one principal may not see at one moment: the policy of
// ADR-008 §5 that both choke points apply. Its methods are the rule's Go form;
// PrivacySQL builds the same tests from its fields, for the SQL stores to
// exclude rows in the query (the SQL form), and a shared table of cases holds
// the forms together. The zero value hides nothing.
type Privacy struct {
	// HidePrivate hides records whose restriction makes them private.
	HidePrivate bool
	// HideLiving hides people the living rule finds living at LivingCutoff.
	HideLiving   bool
	LivingCutoff time.Time
	// HideSubmitters hides submitter records, which hold living researchers'
	// names and contact details (ADR-008 §4). Only query.PrivacyStore applies
	// it; the backends' SQL list and search forms do not read it.
	HideSubmitters bool
	// HideAttribution hides who made each change (user IDs and names on
	// change entries and merge records), which is account data (ADR-008 §4).
	// Only the event-output redactor (query) applies it.
	HideAttribution bool
	// MaskSSNs masks Social Security numbers in citation text to
	// ***-**-NNNN (domain.MaskSocialSecurityNumbers, #1827). The stored text
	// is unchanged; only query.PrivacyStore and the event-output redactor
	// apply it.
	MaskSSNs bool
	// HideLocalPaths reduces each local file reference of a media item (a
	// GEDCOM FILE, often a path on the importer's own computer) to its base
	// name; a web URL stays whole (ADR-008 §4, #1678). Only query.PrivacyStore
	// and the event-output redactor apply it (MediaFiles).
	HideLocalPaths bool
}

// PrivacyFor returns what principal p may not see at now under settings
// (ADR-008 §4): editors and owners see everything; viewers see living people
// unless the owner turned that off, and no private records; anonymous
// visitors, and a principal with no role, see neither, nor submitters, nor
// who made each change. Everyone below editor sees Social Security numbers in
// citation text masked, and neither viewers nor anonymous visitors see a media
// file's local path.
func PrivacyFor(p Principal, settings TreeSettings, now time.Time) Privacy {
	role := p.Role
	if p.Anonymous || !role.Valid() {
		role = ""
	}
	// anonymous covers visitors and principals without a valid role.
	anonymous := role == ""
	switch {
	case role.Includes(RoleEditor):
		return Privacy{}
	case role == RoleViewer && settings.ViewersSeeLiving:
		return Privacy{HidePrivate: true, HideLocalPaths: true, MaskSSNs: true}
	default:
		return Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: settings.LivingCutoff(now), HideSubmitters: anonymous, HideAttribution: anonymous, HideLocalPaths: true, MaskSSNs: true}
	}
}

// PrivacyFrom returns what the principal on ctx may not see at now, under the
// tree settings on ctx.
func PrivacyFrom(ctx context.Context, now time.Time) Privacy {
	return PrivacyFor(PrincipalFrom(ctx), TreeSettingsFrom(ctx), now)
}

// SeesAll reports whether nothing is hidden.
func (v Privacy) SeesAll() bool {
	return !v.HidePrivate && !v.HideLiving && !v.HideSubmitters && !v.HideAttribution && !v.MaskSSNs && !v.HideLocalPaths
}

// MediaFiles returns a media item's file references as v may see them: files
// itself unless v hides local paths, else a copy in which every local
// reference, a file's and each of its translations', is its base name
// (PublicFileRef). files is never modified.
func (v Privacy) MediaFiles(files []domain.MediaFile) []domain.MediaFile {
	if !v.HideLocalPaths || files == nil {
		return files
	}
	out := make([]domain.MediaFile, len(files))
	for i, f := range files {
		f.Path = PublicFileRef(f.Path)
		if f.Translations != nil {
			translations := make([]domain.MediaTranslation, len(f.Translations))
			for j, t := range f.Translations {
				t.Path = PublicFileRef(t.Path)
				translations[j] = t
			}
			f.Translations = translations
		}
		out[i] = f
	}
	return out
}

// ShowMediaFiles gives m the file references v may see (MediaFiles), keeping
// each one's LibraryPath.
func (v Privacy) ShowMediaFiles(m *MediaReadModel) {
	if m.importedFiles == nil {
		m.importedFiles = m.Files
	}
	m.Files = v.MediaFiles(m.Files)
}

// PublicFileRef is a GEDCOM FILE reference as a reader below editor sees it
// (ADR-008 §4): an http or https URL whole, since it names a page already
// published, less any user name and password in it, and anything else (a
// relative or absolute path, a Windows or UNC path, a file: URI) as its last
// segment, so the directories of the computer it was imported from are not
// shown. A URL's query stays: an image link often needs it. A reference that
// does not parse as a URL still loses any user name and password before its
// last segment is taken, and a file: URI is decoded first, so an encoded
// separator still separates.
func PublicFileRef(ref string) string {
	if u, err := url.Parse(ref); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		if u.User == nil {
			return ref
		}
		u.User = nil
		return u.String()
	}
	ref = withoutUserinfo(ref)
	if len(ref) >= len("file:") && strings.EqualFold(ref[:len("file:")], "file:") {
		if decoded, err := url.PathUnescape(ref); err == nil {
			ref = decoded
		}
	}
	trimmed := strings.TrimRight(ref, `/\`)
	return trimmed[strings.LastIndexAny(trimmed, `/\`)+1:]
}

// withoutUserinfo drops the user name and password from the authority of a
// scheme://user:password@host reference, found by text alone, for a reference
// url.Parse refuses.
func withoutUserinfo(ref string) string {
	i := strings.Index(ref, "://")
	if i < 0 {
		return ref
	}
	authority := ref[i+len("://"):]
	if end := strings.IndexAny(authority, `/\?#`); end >= 0 {
		authority = authority[:end]
	}
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return ref
	}
	return ref[:i+len("://")] + ref[i+len("://")+at+1:]
}

// Hides reports whether a record with restriction r is hidden.
func (v Privacy) Hides(r domain.Restriction) bool {
	return v.HidePrivate && r.IsPrivate()
}

// Person returns how p appears: hidden when private, a placeholder when
// living, else visible. A person that cannot be resolved (nil) is hidden
// (ADR-008 §3).
func (v Privacy) Person(p *PersonReadModel) Visibility {
	switch {
	case p == nil, v.Hides(p.Restriction):
		return Hidden
	case v.HideLiving && p.LivingFacts().IsLiving(v.LivingCutoff):
		return Placeholder
	default:
		return Visible
	}
}

// Protects reports whether p may not be shown in full: it is hidden or a
// placeholder. Lists and searches exclude such people (ADR-008 §3).
func (v Privacy) Protects(p *PersonReadModel) bool {
	return v.Person(p) != Visible
}

// PlaceholderPerson returns the placeholder shown instead of p where its slot
// is needed: same ID and sex, given name "Living", and nothing else (ADR-008
// §3). It carries why (vis, Placeholder or Hidden), so the API marks it
// redacted and a person's own page is not found when it is Hidden.
func PlaceholderPerson(p *PersonReadModel, vis Visibility) *PersonReadModel {
	return &PersonReadModel{
		ID:         p.ID,
		GivenName:  PlaceholderGivenName,
		FullName:   PlaceholderGivenName,
		Gender:     p.Gender,
		Version:    p.Version,
		Visibility: vis,
	}
}
