package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cacack/my-family/internal/backup"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/repository"
)

// OpenMediaDir prepares the media directory cfg names for a server
// (ADR-020 §1, §3), so that the stores keep uploads there. Without MEDIA_DIR,
// and in demo mode, uploads stay in the database.
//
// It refuses a directory that does not exist or cannot be written. When any
// event refers to a file, it also refuses an unset MEDIA_DIR and one without
// files/, which would hide every stored file, as when a volume is not mounted.
// Only while no event does, so that nothing can be hidden, it creates files/.
func (s *Stores) OpenMediaDir(ctx context.Context, cfg *config.Config) error {
	if s.Backend == BackendMemory {
		return nil
	}
	refers, err := backup.LogRefersToMedia(ctx, s.db, s.dialect())
	if err != nil {
		return err
	}
	if cfg.MediaDir == "" {
		if refers {
			return fmt.Errorf("%w; set it to the directory uploads were stored in", backup.RequireMedia(nil))
		}
		return nil
	}
	dir, err := mediafiles.Open(cfg.MediaDir)
	if err != nil {
		return fmt.Errorf("MEDIA_DIR: %w", err)
	}
	if refers {
		if err := backup.RequireMedia(dir); err != nil {
			return fmt.Errorf("%w; mount it, or, if the files are lost for good, create an empty files/ directory in it", err)
		}
	} else if err := dir.Init(); err != nil {
		return fmt.Errorf("MEDIA_DIR: %w", err)
	}
	if err := dir.CheckWritable(); err != nil {
		return fmt.Errorf("MEDIA_DIR: %w", err)
	}
	s.media = dir
	return nil
}

// OpenMediaLibrary returns the user's own media folder cfg names (ADR-020 §7),
// or nil without MEDIA_LIBRARY_DIR and in demo mode. It refuses one that
// overlaps MEDIA_DIR or holds the SQLite database Open would use. It writes
// nothing and opens no store, so call it before either is prepared.
func OpenMediaLibrary(ctx context.Context, cfg *config.Config) (*medialibrary.Library, error) {
	if cfg.MediaLibraryDir == "" || cfg.DemoMode {
		return nil, nil
	}
	database := ""
	if Select(cfg) == BackendSQLite {
		database = cfg.SQLitePath
	}
	library, err := medialibrary.New(cfg.MediaLibraryDir, cfg.MediaDir, database)
	if err != nil {
		return nil, fmt.Errorf("MEDIA_LIBRARY_DIR: %w", err)
	}
	if _, err := library.Check(ctx); err != nil {
		return nil, err
	}
	return library, nil
}

func (s *Stores) dialect() backup.Dialect {
	if s.Backend == BackendPostgres {
		return backup.Postgres
	}
	return backup.SQLite
}

// MediaFiles is the media directory of opened stores, with the lock that keeps
// Empty tree from deleting a file in use.
type MediaFiles struct {
	*mediafiles.Dir
	lock *mediaLock
}

// Hold keeps Empty tree, in this process or another, from deleting files until
// release is called. It waits for a deletion under way.
func (m *MediaFiles) Hold(ctx context.Context) (release func(), err error) {
	return m.lock.hold(ctx)
}

// MediaFiles returns the directory OpenMediaDir opened, or nil when uploads
// are stored in the database.
func (s *Stores) MediaFiles() *MediaFiles {
	if s.media == nil {
		return nil
	}
	return &MediaFiles{Dir: s.media, lock: s.mediaLock}
}

// mediaLockWait is how long Empty tree waits for uploads and backups before it
// refuses. It holds every other change back meanwhile, so it is short: an
// upload is quick, and a backup is not worth waiting for. Tests shorten it.
var mediaLockWait = 2 * time.Second

// mediaLockPoll is how often a waiter tries again.
const mediaLockPoll = 20 * time.Millisecond

// mediaLock is the media lock of ADR-020 §1. An upload holds it shared from
// before its file is stored until its event is appended, and a backup until it
// has read the last file; Empty tree holds it exclusively. It is a lock on the
// database, like the server lock, so it works between processes and a crash
// releases it.
//
// Every shared holder in this process shares one dbLock. A connection each
// would let enough uploads take PostgreSQL's whole pool and wait forever for
// one more to append on.
type mediaLock struct {
	open func(ctx context.Context) (dbLock, error)

	mu        sync.Mutex
	held      dbLock // nil while nothing in this process holds the lock
	exclusive bool
	shared    int
}

// try takes the lock without waiting, reporting whether it got it.
func (l *mediaLock) try(ctx context.Context, exclusive bool) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held != nil {
		if exclusive || l.exclusive {
			return false, nil
		}
		l.shared++
		return true, nil
	}
	lock, err := l.open(ctx)
	if err != nil {
		return false, err
	}
	ok, err := lock.tryLock(exclusive)
	if err != nil || !ok {
		return false, errors.Join(err, lock.close())
	}
	l.held, l.exclusive = lock, exclusive
	if !exclusive {
		l.shared = 1
	}
	return true, nil
}

// release gives back what one successful try took.
func (l *mediaLock) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.exclusive {
		l.shared--
		if l.shared > 0 {
			return
		}
	}
	// Closing releases the lock even when it reports an error: it closes the
	// file, or returns the connection.
	_ = l.held.close()
	l.held, l.exclusive = nil, false
}

// hold takes the lock shared, waiting until ctx ends.
func (l *mediaLock) hold(ctx context.Context) (release func(), err error) {
	return l.acquire(ctx, false)
}

func (l *mediaLock) acquire(ctx context.Context, exclusive bool) (release func(), err error) {
	for {
		ok, err := l.try(ctx, exclusive)
		if err != nil {
			return nil, fmt.Errorf("lock the media files: %w", err)
		}
		if ok {
			return sync.OnceFunc(l.release), nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("lock the media files: %w", ctx.Err())
		case <-time.After(mediaLockPoll):
		}
	}
}

// lockAll takes the lock exclusively, waiting up to mediaLockWait, or returns
// repository.ErrTreeBusy.
func (l *mediaLock) lockAll(ctx context.Context) (release func(), err error) {
	waiting, cancel := context.WithTimeout(ctx, mediaLockWait)
	defer cancel()
	release, err = l.acquire(waiting, true)
	if err != nil && waiting.Err() != nil && ctx.Err() == nil {
		return nil, repository.ErrTreeBusy
	}
	return release, err
}

// sqliteMediaLock is the media lock of the SQLite database at path: a file
// beside the server lock's.
func sqliteMediaLock(path string) *mediaLock {
	return &mediaLock{open: func(context.Context) (dbLock, error) {
		return openFileLock(mediaLockPath(path))
	}}
}

// mediaLockPath returns the media lock file for the SQLite database at path,
// resolved as lockPath does.
func mediaLockPath(path string) string {
	return lockPath(path) + "-media"
}

// postgresMediaLock is the media lock of the PostgreSQL database db.
func postgresMediaLock(db *sql.DB) *mediaLock {
	return &mediaLock{open: func(ctx context.Context) (dbLock, error) {
		conn, err := db.Conn(ctx)
		if err != nil {
			return nil, err
		}
		return &advisoryLock{conn: conn, key: mediaAdvisoryLockKey}, nil
	}}
}

// backupMediaDir returns the media directory cfg names, or nil when it names
// none or one that is not there: only a log that refers to files needs it
// (backup.RequireMedia).
func backupMediaDir(cfg *config.Config) *mediafiles.Dir {
	if cfg.MediaDir == "" {
		return nil
	}
	dir, err := mediafiles.Open(cfg.MediaDir)
	if err != nil {
		return nil
	}
	return dir
}
