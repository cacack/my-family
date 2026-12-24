package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/cacack/my-family/internal/backup"
	"github.com/cacack/my-family/internal/repository"
)

// BackupChecker runs the checks a BackupWriter runs before it writes the
// archive, and writes none (#1833), as storage.Stores.CheckBackup does. It
// returns how many media files the archive would lack because they are missing.
// A full backup carries the media files whatever the owner's setting says.
type BackupChecker func(ctx context.Context, full bool) (missingFiles int, err error)

// BackupWriter writes a backup archive of the instance to w (ADR-010), full or
// not as for BackupChecker, as storage.Stores.Backup does.
type BackupWriter func(ctx context.Context, full bool, w io.Writer) error

// WithBackup supplies what checks and writes the owner's backup download
// (#15). It is optional: without it, as in demo mode, the download and its
// check are refused.
func WithBackup(check BackupChecker, write BackupWriter) ServerOption {
	return func(s *Server) {
		s.backupCheck, s.backup = check, write
	}
}

// backupUnavailable answers a server given no WithBackup.
var backupUnavailable = BackupRefusedJSONResponse{
	Code:    "backup_unavailable",
	Message: "This server runs in memory (DEMO_MODE) and keeps nothing to back up",
}

// fullBackup reports whether a request asks for a full backup.
func fullBackup(full *FullBackup) bool { return full != nil && *full }

// CheckBackup implements StrictServerInterface: it answers whether
// DownloadBackup would refuse, with the same refusal, so the page can show the
// reason and otherwise download the archive as a plain link (#1833). The
// download has nowhere to report media files it lacks, so this does.
func (ss *StrictServer) CheckBackup(ctx context.Context, request CheckBackupRequestObject) (CheckBackupResponseObject, error) {
	if ss.server.backupCheck == nil {
		return CheckBackup409JSONResponse{backupUnavailable}, nil
	}
	missing, err := ss.server.backupCheck(ctx, fullBackup(request.Params.Full))
	if err != nil {
		if refusal, ok := backupRefusal(err); ok {
			return CheckBackup409JSONResponse{refusal}, nil
		}
		return nil, fmt.Errorf("check backup: %w", err)
	}
	return CheckBackup200JSONResponse{MissingMediaFiles: missing}, nil
}

// DownloadBackup implements StrictServerInterface. The archive is written to
// a temporary file first, so a backup that fails is an error response rather
// than a cut-off download, and the file is removed once it has been sent.
func (ss *StrictServer) DownloadBackup(ctx context.Context, request DownloadBackupRequestObject) (DownloadBackupResponseObject, error) {
	if ss.server.backup == nil {
		return DownloadBackup409JSONResponse{backupUnavailable}, nil
	}
	f, err := os.CreateTemp("", "myfamily-backup-*.zip")
	if err != nil {
		return nil, fmt.Errorf("create backup file: %w", err)
	}
	discard := func(err error) (DownloadBackupResponseObject, error) {
		return nil, errors.Join(err, f.Close(), os.Remove(f.Name()))
	}
	if err := ss.server.backup(ctx, fullBackup(request.Params.Full), f); err != nil {
		if refusal, ok := backupRefusal(err); ok {
			// The owner can fix it, so it is a refusal naming the fix (#1830,
			// #1834), not a failed download.
			if err := errors.Join(f.Close(), os.Remove(f.Name())); err != nil {
				return nil, err
			}
			return DownloadBackup409JSONResponse{refusal}, nil
		}
		return discard(fmt.Errorf("write backup: %w", err))
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return discard(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return discard(err)
	}
	name := "myfamily-backup-" + time.Now().UTC().Format("20060102T150405Z") + ".zip"
	return DownloadBackup200ApplicationzipResponse{
		Body:          &removeOnClose{f},
		ContentLength: size,
		// no-store: the archive holds every password hash, so no cache may keep it (#1823).
		Headers: DownloadBackup200ResponseHeaders{
			CacheControl:       "no-store",
			ContentDisposition: strPtr(`attachment; filename="` + name + `"`),
		},
	}, nil
}

// backupRefusals are the reasons storage refuses to back up a database
// (checkBackupSource), each answered with the fix. The messages name no path
// or version, which the log has.
var backupRefusals = []struct {
	err      error
	response BackupRefusedJSONResponse
}{
	{repository.ErrStoreSchemaNewer, BackupRefusedJSONResponse{
		Code: "backup_schema_newer",
		Message: "A newer release of myfamily has upgraded this database, so this server cannot back it up. " +
			"Back it up with the newer release.",
	}},
	{repository.ErrStoreSchemaOlder, backupNeedsRestart},
	{backup.ErrSourceShape, backupNeedsRestart},
	{backup.ErrReadModelUnstamped, BackupRefusedJSONResponse{
		Code: "backup_needs_rebuild",
		Message: "This database predates the read model's version stamp, so it may hold coordinates, external IDs, " +
			"brick walls or snapshots that its history does not record, which a backup would lose. Stop every " +
			"server and run \"myfamily rebuild\", which records them, then back up again.",
	}},
	{backup.ErrReadModelOnlyValues, BackupRefusedJSONResponse{
		Code: "backup_needs_rebuild",
		Message: "This database holds coordinates, external IDs, brick walls or snapshots that its history " +
			"does not record, so a backup would lose them. Stop every server and run \"myfamily rebuild\", " +
			"which records them, then back up again.",
	}},
	{backup.ErrMediaUnavailable, BackupRefusedJSONResponse{
		Code: "backup_media_unavailable",
		Message: "This tree has media files, and the server's media directory is not available, so a backup " +
			"would lack them. Check that MEDIA_DIR is set and that its volume is mounted, then back up again.",
	}},
}

// backupNeedsRestart answers a database an older release last shaped: the
// stores this server constructs at start-up bring it to this release's.
var backupNeedsRestart = BackupRefusedJSONResponse{
	Code: "backup_needs_restart",
	Message: "This database is in an older release's shape, which this server's backup cannot read. " +
		"Restart the server, which upgrades it, then back up again.",
}

// backupRefusal returns the response for a backup refused for a reason the
// owner can fix, matched by sentinel.
func backupRefusal(err error) (BackupRefusedJSONResponse, bool) {
	for _, r := range backupRefusals {
		if errors.Is(err, r.err) {
			return r.response, true
		}
	}
	return BackupRefusedJSONResponse{}, false
}

// GetBackupSettings implements StrictServerInterface.
func (ss *StrictServer) GetBackupSettings(ctx context.Context, _ GetBackupSettingsRequestObject) (GetBackupSettingsResponseObject, error) {
	store := ss.server.settingsStore
	if store == nil {
		return GetBackupSettings503JSONResponse{SettingsUnavailableJSONResponse(errSettingsUnavailable)}, nil
	}
	include, err := store.BackupIncludesMedia(ctx)
	if err != nil {
		return nil, err
	}
	return GetBackupSettings200JSONResponse{IncludeMedia: &include}, nil
}

// UpdateBackupSettings implements StrictServerInterface.
func (ss *StrictServer) UpdateBackupSettings(ctx context.Context, request UpdateBackupSettingsRequestObject) (UpdateBackupSettingsResponseObject, error) {
	store := ss.server.settingsStore
	if store == nil {
		return UpdateBackupSettings503JSONResponse{SettingsUnavailableJSONResponse(errSettingsUnavailable)}, nil
	}
	// Left out, it must not read as false: backups would lose the uploads.
	if request.Body == nil || request.Body.IncludeMedia == nil {
		return UpdateBackupSettings400JSONResponse{BadRequestJSONResponse{
			Code:    CodeValidation,
			Message: "include_media is required: true or false",
		}}, nil
	}
	if err := store.SetBackupIncludesMedia(ctx, *request.Body.IncludeMedia); err != nil {
		return nil, err
	}
	return UpdateBackupSettings200JSONResponse(*request.Body), nil
}

// removeOnClose is a temporary file that is deleted when it is closed.
type removeOnClose struct{ *os.File }

func (f *removeOnClose) Close() error {
	return errors.Join(f.File.Close(), os.Remove(f.Name()))
}
