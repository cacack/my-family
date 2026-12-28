package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/storage"
)

const moveMediaUsage = "usage: myfamily move-media --confirm"

// errMoveMediaUnconfirmed is what `myfamily move-media` answers without
// --confirm.
var errMoveMediaUnconfirmed = errors.New("move-media moves every upload stored in the database to MEDIA_DIR and removes it " +
	"from the database, the history of changes included. This cannot be undone without a backup: " +
	"stop the server, run `myfamily backup PATH`, then run `myfamily move-media --confirm`")

// runMoveMedia runs `myfamily move-media --confirm` (#2248).
func runMoveMedia(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errMoveMediaUnconfirmed
	}
	if len(args) != 1 || args[0] != "--confirm" {
		return errors.New(moveMediaUsage)
	}
	// Ctrl-C stops between events, or during the rebuild that follows.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return moveMedia(ctx, config.Load(), out)
}

// moveMediaLogEvery is how many events moved are logged as one line.
const moveMediaLogEvery = 100

// moveMedia moves the uploads in cfg's database to its media directory.
func moveMedia(ctx context.Context, cfg *config.Config, out io.Writer) error {
	result, err := storage.MoveMedia(ctx, cfg, func(done, total int) {
		if done%moveMediaLogEvery == 0 || done == total {
			log.Printf("Moved the files of %d of %d uploads", done, total)
		}
	})
	if err != nil {
		return err
	}
	if !result.Rebuilt {
		fmt.Fprintf(out, "No upload is stored in %s: there is nothing to move.\n", result.Target)
	} else {
		fmt.Fprintf(out, "Moved the uploads in %s to %s: %d event(s) changed, and the read model is rebuilt.\n",
			result.Target, cfg.MediaDir, result.Events)
		fmt.Fprintln(out, "MEDIA_DIR now holds the only copy of these files: keep it as safe as the database.")
	}
	switch {
	case result.VacuumErr != nil:
		fmt.Fprintf(out, "WARNING: the database file could not be made smaller: %v. "+
			"It needs free disk space of about the size the database shrinks to, both beside it and in the temporary directory "+
			"(SQLITE_TMPDIR, else TMPDIR, else /var/tmp; TMP on Windows). The move itself is done; run this again to retry.\n", result.VacuumErr)
	case result.Backend == storage.BackendPostgres && result.Rebuilt:
		fmt.Fprintln(out, "To give the freed space back to the operating system, run `VACUUM FULL events` in the database. It locks the table while it runs.")
	}
	return nil
}
