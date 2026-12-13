package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// groupLister serves each view's items of one group, counting the calls.
type groupLister struct {
	views map[domain.BranchID][]repository.MediaReadModel
	err   error
	calls int
}

func (g *groupLister) ListMediaInGroup(_ context.Context, branchID domain.BranchID, _ uuid.UUID) ([]repository.MediaReadModel, error) {
	g.calls++
	return append([]repository.MediaReadModel(nil), g.views[branchID]...), g.err
}

// TestMediaContentHolder finds the item of a group that stores its file
// (#1868): the item itself, else the group's in the branch's view, else in
// main's, else none.
func TestMediaContentHolder(t *testing.T) {
	ctx := context.Background()
	group := uuid.New()
	branch := domain.BranchID(uuid.New())
	now := time.Now()
	holder := repository.MediaReadModel{ID: uuid.New(), GroupID: &group, HasContent: true, HasThumbnail: true, CreatedAt: now}
	copied := repository.MediaReadModel{ID: uuid.New(), GroupID: &group, CreatedAt: now.Add(time.Second)}
	solo := repository.MediaReadModel{ID: uuid.New()}

	tests := []struct {
		name   string
		views  map[domain.BranchID][]repository.MediaReadModel
		branch domain.BranchID
		item   repository.MediaReadModel
		want   *uuid.UUID
	}{
		{"own content", nil, domain.MainBranchID, holder, &holder.ID},
		{"no group", nil, domain.MainBranchID, solo, nil},
		{"group on main", map[domain.BranchID][]repository.MediaReadModel{domain.MainBranchID: {copied, holder}}, domain.MainBranchID, copied, &holder.ID},
		{"main behind a branch", map[domain.BranchID][]repository.MediaReadModel{branch: {copied}, domain.MainBranchID: {holder, copied}}, branch, copied, &holder.ID},
		{"none stores it", map[domain.BranchID][]repository.MediaReadModel{domain.MainBranchID: {copied}}, domain.MainBranchID, copied, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repository.MediaContentHolder(ctx, &groupLister{views: tt.views}, tt.branch, &tt.item)
			if err != nil {
				t.Fatalf("MediaContentHolder: %v", err)
			}
			if (got == nil) != (tt.want == nil) || (got != nil && got.ID != *tt.want) {
				t.Errorf("holder = %v, want %v", got, tt.want)
			}
		})
	}

	boom := errors.New("boom")
	if _, err := repository.MediaContentHolder(ctx, &groupLister{err: boom}, domain.MainBranchID, &copied); !errors.Is(err, boom) {
		t.Errorf("error = %v, want %v", err, boom)
	}
	if err := repository.ShowGroupContent(ctx, &groupLister{err: boom}, domain.MainBranchID, []repository.MediaReadModel{copied}); !errors.Is(err, boom) {
		t.Errorf("ShowGroupContent error = %v, want %v", err, boom)
	}
}

// TestShowGroupContent marks the copies of a group with its file's content
// and facts, looking the group up once.
func TestShowGroupContent(t *testing.T) {
	group := uuid.New()
	holder := repository.MediaReadModel{
		ID: uuid.New(), GroupID: &group, HasContent: true, HasThumbnail: true,
		MimeType: "image/jpeg", Filename: "page.jpg", FileSize: 1234,
	}
	a := repository.MediaReadModel{ID: uuid.New(), GroupID: &group}
	b := repository.MediaReadModel{ID: uuid.New(), GroupID: &group}
	solo := repository.MediaReadModel{ID: uuid.New()}
	lister := &groupLister{views: map[domain.BranchID][]repository.MediaReadModel{domain.MainBranchID: {holder, a, b}}}
	items := []repository.MediaReadModel{a, solo, b}
	if err := repository.ShowGroupContent(context.Background(), lister, domain.MainBranchID, items); err != nil {
		t.Fatalf("ShowGroupContent: %v", err)
	}
	if !items[0].HasContent || !items[0].HasThumbnail || !items[2].HasContent || items[1].HasContent {
		t.Errorf("items = %+v, want the copies showing the group's content and the solo item none", items)
	}
	// A copy linked before its group stored a file shows the file's facts.
	for _, i := range []int{0, 2} {
		if m := items[i]; m.MimeType != holder.MimeType || m.Filename != holder.Filename || m.FileSize != holder.FileSize {
			t.Errorf("copy %d facts = %q %q %d, want the holder's", i, m.MimeType, m.Filename, m.FileSize)
		}
	}
	if lister.calls != 1 {
		t.Errorf("group looked up %d times, want once", lister.calls)
	}

	// A copy whose holder is not listed (hidden from the viewer) shows no
	// file and no size it copied from that holder (#2045).
	hidden := repository.MediaReadModel{ID: uuid.New(), GroupID: &group, MimeType: "image/jpeg", Filename: "page.jpg", FileSize: 1234}
	items = []repository.MediaReadModel{hidden}
	if err := repository.ShowGroupContent(context.Background(), &groupLister{}, domain.MainBranchID, items); err != nil {
		t.Fatalf("ShowGroupContent: %v", err)
	}
	if m := items[0]; m.HasContent || m.HasThumbnail || m.FileSize != 0 {
		t.Errorf("copy with a hidden holder = %+v, want no content and FileSize 0", m)
	}
}
