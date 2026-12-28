package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/mediafiles"
)

var (
	// ErrMoveMediaMemory is returned by MoveMedia on the in-memory backend,
	// which ignores MEDIA_DIR and whose data does not outlive the process.
	ErrMoveMediaMemory = errors.New("the in-memory backend has no stored media to move; unset DEMO_MODE")
	// ErrMoveMediaNoDir is returned by MoveMedia without a media directory.
	ErrMoveMediaNoDir = errors.New("MEDIA_DIR is not set; set it to the directory to move the media files to")
	// errUnmovable marks an event whose own data does not agree with its bytes.
	// No release writes one, and no rerun gets past it.
	errUnmovable = errors.New("this event cannot be moved, and running it again stops here too; please report it. " +
		"Its file stays in the database and is served as before")
)

// MoveMediaResult is what MoveMedia did.
type MoveMediaResult struct {
	Backend Backend
	// Target describes the database, as Stores.Describe does.
	Target string
	// Events is how many events' files were moved.
	Events int
	// Rebuilt reports whether the read model was rebuilt. It is false only
	// when an earlier run left nothing to do.
	Rebuilt bool
	// VacuumErr is why a SQLite database could not be compacted. The move
	// itself is done.
	VacuumErr error
}

// MoveMedia moves the files that media events hold to the media directory cfg
// names, replacing the bytes in each event with their hash, then rebuilds the
// read model, whose media rows then hold hashes too (ADR-020 §4). It is the one
// step that changes logged events (ES-002), and cannot be undone without a
// backup. progress, if not nil, is called after each event moved.
//
// It holds the lock a rebuild does, so it refuses while a server or a rebuild
// holds the database. An event changes only once its files are flushed to disk
// and read back whole, and events that hold bytes are served beside those that
// hold a hash, so stopping at any point loses nothing: running it again
// finishes the job.
//
// Unlike a server it does not create files/, and refuses a directory without
// it: a container run without the media volume would otherwise move the only
// copy of every file into itself, and lose them when it is removed.
func MoveMedia(ctx context.Context, cfg *config.Config, progress func(done, total int)) (MoveMediaResult, error) {
	result := MoveMediaResult{Backend: Select(cfg)}
	if result.Backend == BackendMemory {
		return result, ErrMoveMediaMemory
	}
	if cfg.MediaDir == "" {
		return result, ErrMoveMediaNoDir
	}
	if err := CheckMediaDirUsed(cfg.MediaDir); err != nil {
		return result, err
	}
	stores, err := Open(cfg, AccessRebuild)
	if err != nil {
		return result, err
	}
	defer func() { _ = stores.Close() }()
	result.Target = stores.Describe()
	if err := stores.OpenMediaDir(ctx, cfg); err != nil {
		return result, err
	}
	err = stores.moveMedia(ctx, stores.media, progress, &result)
	return result, err
}

// CheckMediaDirUsed refuses a media directory without files/, which a server
// creates the first time it uses one, for a command that stores files offline.
func CheckMediaDirUsed(path string) error {
	dir, err := mediafiles.Open(path)
	if err != nil {
		return fmt.Errorf("MEDIA_DIR: %w", err)
	}
	if err := dir.CheckInitialized(); err != nil {
		return fmt.Errorf("MEDIA_DIR: %w; mount it, or, if no server has used this directory yet, "+
			"start one with it once and stop it again", err)
	}
	return nil
}

func (s *Stores) moveMedia(ctx context.Context, files mediaFileStore, progress func(done, total int), result *MoveMediaResult) error {
	if err := s.moveEventFiles(ctx, files, progress, &result.Events); err != nil {
		if errors.Is(err, errUnmovable) {
			return fmt.Errorf("moving the media files stopped, with no file lost: %w", err)
		}
		return fmt.Errorf("moving the media files stopped, with no file lost; fix the cause and run it again to finish: %w", err)
	}
	stale, err := s.readModelAwaitsMove(ctx)
	if err != nil {
		return err
	}
	if stale || result.Events > 0 {
		if _, err := s.RebuildReadModel(ctx); err != nil {
			err = fmt.Errorf("every media file is moved, but rebuilding the read model failed; fix the cause and run it again to finish: %w", err)
			// An event that never replays fails every rerun too, which must not
			// keep the space the files took.
			if s.Backend == BackendSQLite && ctx.Err() == nil {
				err = errors.Join(err, s.vacuumSQLite(ctx))
			}
			return err
		}
		result.Rebuilt = true
	}
	if s.Backend == BackendSQLite {
		result.VacuumErr = s.vacuumSQLite(ctx)
	}
	return nil
}

// mediaFileStore is the part of *mediafiles.Dir the move uses.
type mediaFileStore interface {
	Put(data []byte) (hash string, err error)
	GetVerified(hash string) ([]byte, error)
}

// moveMediaQueries are the statements of the move on one backend.
type moveMediaQueries struct {
	// find lists the events that hold a file's bytes, by the fields and not
	// the event type.
	find string
	// load reads one event's stream, which is its media item, and data, and
	// replace writes the data.
	load, replace string
}

func (s *Stores) moveMediaQueries() moveMediaQueries {
	if s.Backend == BackendPostgres {
		return moveMediaQueries{
			find: `SELECT id FROM events
				WHERE (jsonb_typeof(data->'file_data') = 'string' AND data->>'file_data' <> '')
				   OR (jsonb_typeof(data->'thumbnail_data') = 'string' AND data->>'thumbnail_data' <> '')
				ORDER BY position`,
			load:    `SELECT stream_id, data FROM events WHERE id = $1`,
			replace: `UPDATE events SET data = $1 WHERE id = $2`,
		}
	}
	return moveMediaQueries{
		find: `SELECT id FROM events
			WHERE (json_type(data, '$.file_data') = 'text' AND json_extract(data, '$.file_data') <> '')
			   OR (json_type(data, '$.thumbnail_data') = 'text' AND json_extract(data, '$.thumbnail_data') <> '')
			ORDER BY position`,
		load:    `SELECT stream_id, data FROM events WHERE id = ?`,
		replace: `UPDATE events SET data = ? WHERE id = ?`,
	}
}

// moveEventFiles moves the files of every event that holds bytes, on every
// branch, one event at a time, as each can hold a whole upload. It counts the
// events moved in moved, also when it fails.
func (s *Stores) moveEventFiles(ctx context.Context, files mediaFileStore, progress func(done, total int), moved *int) error {
	queries := s.moveMediaQueries()
	ids, err := s.eventsHoldingBytes(ctx, queries.find)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.moveEvent(ctx, files, queries, id); err != nil {
			return fmt.Errorf("event %s (%d of %d moved): %w", id, *moved, len(ids), err)
		}
		*moved++
		if progress != nil {
			progress(*moved, len(ids))
		}
	}
	return nil
}

func (s *Stores) eventsHoldingBytes(ctx context.Context, find string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, find)
	if err != nil {
		return nil, fmt.Errorf("find events that hold files: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("find events that hold files: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find events that hold files: %w", err)
	}
	return ids, nil
}

// moveEvent stores one event's files, then replaces their bytes in the event.
// The replacement is one statement, so the event is whole before and after it.
func (s *Stores) moveEvent(ctx context.Context, files mediaFileStore, queries moveMediaQueries, id string) error {
	var item string
	var data []byte
	if err := s.db.QueryRowContext(ctx, queries.load, id).Scan(&item, &data); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	replaced, err := replaceFileBytes(data, func(content []byte) (string, error) {
		hash, err := files.Put(content)
		if err != nil {
			return "", err
		}
		if _, err := files.GetVerified(hash); err != nil {
			return "", fmt.Errorf("read back the stored file: %w", err)
		}
		return hash, nil
	})
	if err != nil {
		return fmt.Errorf("media item %s: %w", item, err)
	}
	written, err := s.db.ExecContext(ctx, queries.replace, string(replaced), id)
	if err != nil {
		return fmt.Errorf("replace the bytes with the hash: %w", err)
	}
	if n, err := written.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("replace the bytes with the hash: %d events changed, want 1: %w", n, err)
	}
	return nil
}

// hashFieldOf maps the event fields that hold a file's bytes to the ones that
// hold its hash (ADR-020 §2).
var hashFieldOf = map[string]string{
	"file_data":      "content_hash",
	"thumbnail_data": "thumbnail_hash",
}

// replaceFileBytes returns an event's data with each field that holds a file's
// bytes replaced by the field for its hash, which store returns once it keeps
// the file. Everything else is copied as it is written, so a field this release
// does not know survives too.
//
// It refuses, before storing anything, an event that records another size for
// the file than its bytes have: with the hash in their place the file would be
// taken for a damaged one and not be served (ADR-020 §5).
func replaceFileBytes(data []byte, store func(content []byte) (hash string, err error)) ([]byte, error) {
	members, err := jsonMembers(data)
	if err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	contents := map[string][]byte{} // by hash field
	held := map[string]string{}     // hashes the event already holds
	size := int64(-1)
	for _, m := range members {
		switch m.key {
		case "file_data", "thumbnail_data":
			if m.value[0] != '"' {
				continue // null: an item with no file
			}
			var content []byte
			if err := json.Unmarshal(m.value, &content); err != nil {
				return nil, fmt.Errorf("decode %s: %w", m.key, err)
			}
			if len(content) > 0 {
				contents[hashFieldOf[m.key]] = content
			}
		case "content_hash", "thumbnail_hash":
			var hash string
			if err := json.Unmarshal(m.value, &hash); err != nil {
				return nil, fmt.Errorf("decode %s: %w", m.key, err)
			}
			held[m.key] = hash
		case "file_size":
			if err := json.Unmarshal(m.value, &size); err != nil {
				return nil, fmt.Errorf("decode %s: %w", m.key, err)
			}
		}
	}
	if content, ok := contents["content_hash"]; ok && size >= 0 && size != int64(len(content)) {
		return nil, fmt.Errorf("it holds a file of %d bytes but records a size of %d: %w", len(content), size, errUnmovable)
	}
	hashes := map[string]string{}
	for field, content := range contents {
		hash, err := store(content)
		if err != nil {
			return nil, err
		}
		if held[field] != "" && held[field] != hash {
			return nil, fmt.Errorf("it holds bytes and a %s that is not theirs: %w", field, errUnmovable)
		}
		hashes[field] = hash
	}
	return withHashes(members, hashes), nil
}

// withHashes returns the JSON object of members with the bytes that hashes, by
// hash field, stands for replaced by it, and the other members as written.
func withHashes(members []jsonMember, hashes map[string]string) []byte {
	out := []byte{'{'}
	for _, m := range members {
		text := m.text
		if hash, ok := hashes[hashFieldOf[m.key]]; ok {
			text = fmt.Appendf(nil, "%q:%q", hashFieldOf[m.key], hash)
		} else if _, ok := hashes[m.key]; ok {
			continue // written in place of the bytes
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(out, text...)
	}
	return append(out, '}')
}

// jsonMember is one member of a JSON object: its key, its value, and both as
// they are written.
type jsonMember struct {
	key   string
	value json.RawMessage
	text  []byte
}

// jsonMembers returns the members of the JSON object data, in order.
func jsonMembers(data []byte) ([]jsonMember, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil {
		return nil, err
	} else if start != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var members []jsonMember
	for dec.More() {
		start := dec.InputOffset()
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		m := jsonMember{key: fmt.Sprint(key)}
		if err := dec.Decode(&m.value); err != nil {
			return nil, err
		}
		// What precedes the key is the comma after the last member, and space.
		m.text = bytes.TrimLeft(data[start:dec.InputOffset()], ", \t\r\n")
		members = append(members, m)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return members, nil
}

// readModelAwaitsMove reports whether the rebuild that ends the move is still
// to be done: a media row holds bytes, or a rebuild did not finish.
func (s *Stores) readModelAwaitsMove(ctx context.Context) (bool, error) {
	var holdsBytes bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM media WHERE length(file_data) > 0 OR length(thumbnail_data) > 0)`).Scan(&holdsBytes); err != nil {
		return false, fmt.Errorf("check the media rows for files: %w", err)
	}
	if holdsBytes {
		return true, nil
	}
	state, err := s.ReadModel.GetRebuildState(ctx)
	if err != nil {
		return false, err
	}
	return state != nil, nil
}

// vacuumSQLite gives the space the moved files took back to the operating
// system. The checkpoint shrinks the database file itself, which VACUUM leaves
// to the write-ahead log.
func (s *Stores) vacuumSQLite(ctx context.Context) error {
	for _, statement := range []string{`VACUUM`, `PRAGMA wal_checkpoint(TRUNCATE)`} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	return nil
}
