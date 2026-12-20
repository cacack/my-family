package api

import (
	"context"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/updatecheck"
)

// buildInfo is what the build stamped into the binary (goreleaser's version,
// commit and date).
type buildInfo struct {
	version, commit, date string
}

// UpdateChecker reports whether a newer release is out (#2113), as
// updatecheck.Checker does.
type UpdateChecker interface {
	Status(ctx context.Context) updatecheck.Result
}

// WithBuildInfo supplies the running release that GET /about reports
// (#2112).
func WithBuildInfo(version, commit, date string) ServerOption {
	return func(s *Server) {
		s.build = buildInfo{version: version, commit: commit, date: date}
	}
}

// WithUpdateCheck supplies the update check whose result GET /about shows the
// owner. It is optional and opt-in (UPDATE_CHECK_ENABLED): without it the
// state is off and nothing is asked.
func WithUpdateCheck(c UpdateChecker) ServerOption {
	return func(s *Server) {
		s.updates = c
	}
}

// GetAbout implements StrictServerInterface. A visitor gets nothing, a
// signed-in account the version, and the owner (everyone, in open mode) the
// build details and update status too.
func (ss *StrictServer) GetAbout(ctx context.Context, _ GetAboutRequestObject) (GetAboutResponseObject, error) {
	var about About
	if isAnonymous(ctx) {
		return GetAbout200JSONResponse(about), nil
	}
	s := ss.server
	version := s.build.version
	about.Version = &version
	if roleFrom(ctx) == repository.RoleOwner {
		about.Build = &AboutBuild{
			Commit:    s.build.commit,
			BuildDate: s.build.date,
			Database:  s.database(),
			Update:    s.updateStatus(ctx),
		}
	}
	return GetAbout200JSONResponse(about), nil
}

// database names the store the server runs on, as storage.Select picks it.
func (s *Server) database() AboutBuildDatabase {
	switch {
	case s.config.DemoMode:
		return AboutBuildDatabaseMemory
	case s.config.UsePostgreSQL():
		return AboutBuildDatabasePostgresql
	default:
		return AboutBuildDatabaseSqlite
	}
}

// updateStatus asks the update check, when there is one.
func (s *Server) updateStatus(ctx context.Context) UpdateStatus {
	if s.updates == nil {
		return UpdateStatus{State: UpdateStatusStateOff}
	}
	res := s.updates.Status(ctx)
	status := UpdateStatus{State: UpdateStatusState(res.State)}
	if !res.CheckedAt.IsZero() {
		checked := res.CheckedAt
		status.CheckedAt = &checked
	}
	if res.LatestVersion != "" {
		latest := res.LatestVersion
		status.LatestVersion = &latest
	}
	if res.URL != "" {
		url := res.URL
		status.Url = &url
	}
	return status
}
