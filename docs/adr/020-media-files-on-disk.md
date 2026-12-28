# ADR-020: Media Files on Disk

**Status:** Accepted
**Date:** 2026-12-23
**Decision Makers:** Project maintainer
**Related Features:** [#1588](https://github.com/cacack/my-family/issues/1588) (this decision),
[#100](https://github.com/cacack/my-family/issues/100) (store uploads as files),
[#2248](https://github.com/cacack/my-family/issues/2248) (move media already in the database),
[#2249](https://github.com/cacack/my-family/issues/2249) (leave uploads out of backups),
[#2247](https://github.com/cacack/my-family/issues/2247) (serve a read-only folder),
milestone Media Files on Disk

## Context

Every uploaded file is stored twice in the database: in the event that brought it in and in the
`media` table. Facts the decision has to fit, checked at commit 0484f934:

- Two events carry bytes: `MediaCreated` (an upload) and `MediaContentAttached` (a file put into an
  item that had none, or handed to another item of its group when the item that stored it goes).
  Both hold the file and its thumbnail (`internal/domain/events.go`). `MediaRestored` carried none when this was decided.
- Events are append-only (ES-002), and the read model must be rebuildable from them (ES-004).
- An item's owner can change (a person merge), and an item can be linked from several owners, with
  one item of the group storing the file (#1868).
- Research branches share one copy of the bytes: the blob rule on `ReadModelStore`
  (`internal/repository/readmodel.go`, #759).
- Deleting an item removes its row, not its events, so its bytes stay in the log today.
- A backup is one file holding the log and so every photo
  ([ADR-010](./010-backup-archive-format.md)). ETHOS promises that everything a user puts in comes
  out.
- A GEDCOM import records the paths of media files and stores no bytes. Many self-hosters already
  keep those files in one folder, laid out as the GEDCOM says.

Three points were decided by the owner on 2026-12-23 and are recorded here, not weighed: the bytes
in old events are removed by **rewriting the log**; uploads go to disk **only when a media directory
is configured**; and **an owner setting** chooses whether backups include uploads.

## Decision Drivers

- No step may lose a photo: not an upgrade, a crash, a merge, a rebuild or a backup.
- An instance that configures nothing behaves as it does today.
- The same behavior on SQLite and PostgreSQL (DB-001).
- The database still says what the tree holds, without reading the disk.
- Explainable to an operator in a paragraph, and backed up with ordinary file tools.

## Considered Options

### Sub-decision 1: What names a file

#### Option 1A: The owner (`media/{owner_id}/...`)

**Pros:** a person's files sit together.
**Cons:** the owner changes on a merge and an item can have several, so files would have to move,
outside the transaction that moved the item.

#### Option 1B: The media ID

**Pros:** stable, and easy to trace to an item.
**Cons:** a file handed from one item of a group to another must be copied or renamed; the name says
nothing about the content, so damage and a wrong file go unnoticed; the same scan uploaded twice is
stored twice.

#### Option 1C: The SHA-256 of the content (chosen)

**Pros:** never goes stale; a file is never modified, so a copy of it is right or detectably wrong;
the same bytes are stored once however many items, owners or branches show them; writing is
idempotent, which is what retry, restore and the migration need.
**Cons:** names mean nothing to a person browsing the directory. The app, the API and the item's
recorded filename are the way to find a photo.

### Sub-decision 2: Where the user's own folder fits

#### Option 2A: One directory for both

**Cons:** the app would write among files the user curates, and could not be given a read-only mount.

#### Option 2B: A second, read-only setting, recorded per item as a reference with a hash

An event would link each item to a library path with its hash and size, and a rescan would find moved
files.

**Pros:** detects changed and moved files.
**Cons:** the GEDCOM import already recorded the path, so the event repeats it; an item imported
before the setting needs a new event before it shows anything; hashing and rescanning a large share
is a feature of its own, and a file the user edits in their own folder is not an error.

#### Option 2C: A second, read-only setting, resolved from the recorded path when read (chosen)

**Pros:** one mount and one setting, with no re-import and no write; the folder stays the master copy.
**Cons:** a renamed file is lost to the item until the path matches again.

## Decision

Uploads are stored as immutable files named by their SHA-256 in an app-managed directory, and media
events and rows carry that hash in place of the bytes. A user's own media folder is a separate,
read-only setting that is resolved when read and never recorded.

### 1. The media directory

`MEDIA_DIR` names the directory. It has no default, in the Docker image either: unset, uploads are
stored in the database as today. It must already exist, and `serve` refuses to start if it cannot
write there.

```
MEDIA_DIR/
  files/ab/ab34...ef    every stored file and every stored thumbnail
  tmp/                  files being written
```

- A name is the 64 lowercase hex digits of the content's SHA-256, in a directory named by the first
  two. There is no extension: the MIME type is in the event, and the path must follow from the hash
  alone.
- A thumbnail is a file like any other, with its own hash. It is stored, not derived on demand, so
  that it stays the same bytes when the thumbnail code changes.
- Directories are created `0700` and files `0600`.
- **`files/` marks an initialized directory.** `serve` creates it at start-up, only while
  the log refers to no file (§3); a restore creates it too. `move-media` refuses a directory without
  it, since a one-off container run without the media volume would otherwise move the only copy of
  every file into itself (#2248). Storing a file never creates it: if
  `files/` is gone, the upload fails. An unmounted volume usually leaves an empty, writable mount
  point, and an upload stored there would be hidden by the next mount or lost with the container.
- **Reading:** one function turns a hash into a path, and refuses anything but 64 lowercase hex
  digits. A log can come from someone else's archive, so its hashes are not trusted to be hashes.
- **Writing:** write to `tmp/`, flush, rename into place, flush the directory, and only then append
  the event. A crash or a refused append leaves at most a file nothing refers to, never an event
  whose file was not stored. Storing a hash that already exists writes and renames it again, which
  repairs a missing or damaged file.
- **The media lock** is held shared from before a file is stored until its event is appended, and by a
  backup from its snapshot until it has read the last file. Empty tree holds it exclusively (§6). It
  is built like the server lock (`internal/storage/lock.go`), so it works between servers and with the
  command, and a crash releases it.
- **Deleting:** deleting an item, or closing the branch it was uploaded on, leaves its file, exactly
  as its bytes stay in the log today: history, a restored item and a rebuild still refer to it. No
  garbage collection of unreferenced files is planned. Only Empty tree removes files (§6).
- A directory belongs to one instance. Two servers on one database share it, so both need it mounted.

`MEDIA_MAX_FILE_SIZE_MB` and its cap of 100 are unchanged.

### 2. What events and rows carry

`MediaCreated` and `MediaContentAttached` gain `content_hash` and `thumbnail_hash`. With `MEDIA_DIR`
set, a new event carries them and no `file_data` or `thumbnail_data`; without it, the reverse, as
today. An event holds bytes or a hash for a file, never both. The added fields need no upcaster
([ADR-006](./006-schema-evolution.md)). Any event that carries a file follows the same rule:
`MediaRestored` does when no item of its media group stores the file (#1613), and so do the events
that revert a merge (#842). Both take the file from the event that last carried it, bytes or hash.
`MediaThumbnailRegenerated` (#2029) carries a thumbnail alone, by `thumbnail_data` or
`thumbnail_hash`, and a restore or revert after one takes the thumbnail from it.

The `media` table gains the same two columns, by the additive pass, with no `ReadModelSchemaVersion`
bump. **The blob rule covers them:** wherever it says a byte column, read "the byte column or its
hash". So a hash is written to the item's origin row only, is NULL on a branch shadow, is read
through the fallback to main, is cleared from branch rows once main holds it, and a save without one
keeps what is stored. Three consequences are easy to miss:

- `HasContent` and `HasThumbnail` mean "bytes or a hash". They never touch the disk.
- The rule that a branch save without bytes stores nothing for an unknown id must count a hash as
  content, or an upload on a branch is lost.
- `GetMedia` and the lists return the flags, not the hash, as they do for the bytes. Only
  `GetMediaWithData` and `GetMediaThumbnail` lead to the file, both behind the privacy check.

**A rebuild reads no files.** Replay copies the hash from event to row, so the read model is still
rebuilt from the log alone (ES-004), even with the directory missing. What the log no longer holds is
the content itself: `MEDIA_DIR` is source data, as the database is, and needs the same care.

**Handing a file on** within a media group (#1868) copies the hash. If the item still holds bytes in
the database, the new event follows the setting, as an upload does.

**The hash is internal.** The API, change history and rollback diffs leave it out as they leave out
the bytes: it would let a reader test whether the tree holds a file they have.

**Older releases must not open such a database:** they would show the items as empty and write
backups without the photos. #100 adds a store migration to both backends
([ADR-011](./011-store-schema-migrations.md)) that changes no table and moves the stamp, so an older
binary refuses. (As built, it adds an index over the events that hold a hash, which answers the test
in §3 without reading stored photos.) As with every such migration, this holds for each upgraded instance, whether or not it
sets `MEDIA_DIR`: going back to an older release needs the backup made before the upgrade.

### 3. Mixed storage, and turning the setting on or off

Each event and row says for itself where its file is, so both kinds are served side by side: bytes if
the row has them, else the file. Turning `MEDIA_DIR` on moves nothing.

Turning it off, or losing it from the configuration, would hide every file on disk and quietly send
new uploads to the database. So when **the log refers to a file**, meaning that any event on any branch
holds a hash, `serve` refuses to start if `MEDIA_DIR` is unset or has no `files/`, as when a volume is
not mounted, and says which. An operator who has lost the directory for good creates an empty `files/`
to start without the photos (§5).

`serve`, `backup` and `restore` all use that one test. The rows are not enough: deleting the last item
with a file, or closing its branch, leaves the hash only in the log. The test must not read every
stored photo at each start, so #100 finds the answer without loading the events' bytes, or records it
with the first event that holds a hash.

A volume that is missing before the first file is ever stored cannot be told from a new directory. The
README says to mount it before setting `MEDIA_DIR`.

### 4. Bytes already in the log (#2248)

`myfamily move-media` moves them, and is the only thing that does. Upgrading, starting the server and
setting `MEDIA_DIR` never rewrite the log. It takes the exclusive lock `rebuild` takes, refuses
without `MEDIA_DIR`, and needs `--confirm`, having said that it cannot be undone without a backup.

1. For each event holding bytes, found by its fields and not its type, on any branch, write its
   files as in §1, read them back from disk and compare the hash.
2. Then, in a transaction, replace `file_data` with `content_hash` and `thumbnail_data` with
   `thumbnail_hash` in that event's stored JSON. The edit is made on the JSON object, not by
   decoding and re-encoding the Go struct, so fields this release does not know survive. ID, stream,
   branch, version, position, timestamp, metadata and every other field are unchanged. Events are
   selected by position and loaded one at a time, since each can hold a whole upload.
3. Once no event holds bytes, rebuild the read model, which gives every row its hash. A rerun that
   finds only this step left does it.

Every event is whole before and after its own step, and mixed storage is served (§3), so an
interruption at any point leaves a working instance, and running the command again finishes the job. A
write that fails or a hash that does not match stops it with that event untouched.

This is a new exception to ES-002, which #2248 added with the command:

> `myfamily move-media` replaces the file bytes in media events with the hash of the same bytes,
> stored in the media directory and verified first; it changes nothing else (ADR-020 §4).

The invariant's row also said that the two whole-log steps were the only exceptions, and that no step
changes some events and keeps others. #2248 reworded both statements to match.

The exception is narrow because what an event says does not change: the hash identifies the same
bytes. It does not go through `EventStore`, which still has no update method. It is not an ADR-011
migration either: those run on their own and never rewrite an event's data, and this one is the
operator's choice.

As built, an event that records another `file_size` than its bytes have stops the command too, before
it is changed: with a hash in place of the bytes, §5 would read the file as missing.

Freed space goes back to the operating system only with a vacuum. On SQLite the command runs `VACUUM`
last, and a failure there (it needs free space of about the size the database shrinks to, both beside it
and in the temporary directory) is a warning. On PostgreSQL the README gives `VACUUM FULL events`,
which locks the table, for the operator to run.

### 5. When a file is missing

A file that is not there does not hide the item; nor does one whose size is not the item's recorded
`file_size`, which is treated the same. The item is listed with `has_content: true`, since the tree
does record a file, and the server logs the media ID.

- `GET /media/{id}/content` answers **404 with code `file_missing`**. This is not `no_content`, which
  still means that no file was ever stored: one is a loss to repair, the other a reference to fill.
- `GET /media/{id}/thumbnail` answers the 404 it gives today for an item without a thumbnail.
- Any other read failure (permissions, I/O) is a 500: it is a fault of the server, and must not look
  like a lost photo.
- A command that measures the image (a face tag) goes on without the check, as it does for an item
  with no bytes.

The repair is to put the file back under `files/`, or to upload the same file anywhere in the app. The
upload brings the thumbnail back too, unless the thumbnail code has since changed what it produces.
Attaching a different file stays refused with `has_content`.

### 6. Backup, restore, export and Empty tree

This extends [ADR-010](./010-backup-archive-format.md). The archive stays one zip.

- **Entries.** Each file the log refers to, thumbnails included, is an entry `media/<hash>`, stored
  uncompressed, since photos do not compress. Files nothing refers to are left out. The files are
  the ones named by the log in the backup's read snapshot. They are written before their event and
  never changed, and the media lock (§1) keeps Empty tree from deleting them meanwhile.
- **Manifest.** When the log refers to a file, `format_version` is 2, so an older release refuses
  the archive rather than restoring it without its photos. Otherwise the archive is version 1,
  exactly as today, so an instance that never set `MEDIA_DIR` sees no change. In version 2, a
  `media` object records `included`, `files` (entries written) and `missing` (files referred to but
  not carried). The files are not in `entries`: a name that is a checksum verifies itself, and two
  entries per photo would pass the 1 MiB manifest limit at a few thousand photos. Version 1 archives
  are still read; their files are in the log.
- **Verify** checks that every `media/` entry hashes to its name and is no larger than an upload may
  be, that the log refers to it, and that the counts match the log and the manifest.
- **A missing or damaged file does not stop a backup**, or one lost photo would end all backups. It
  is counted as `missing` and reported by `backup` and `verify-backup`. A browser download has nowhere
  to report it, so the check that Settings makes first (`CheckBackup`) counts the files that are not
  there, and the page says so beside the download; the server logs the final count. A backup is refused
  when `MEDIA_DIR` is unset, or has no `files/`, while the log refers to files and uploads are
  included, since that is a configuration error.
- **Restore** needs `MEDIA_DIR` when the archive's log refers to files, carried or not (`files` or
  `missing` is above 0), and says so before it opens the database: `serve` would refuse the result.
  It writes the files first, as in §1, then loads the log; a failure leaves files that the next
  attempt reuses. A path is built from the checked hash, never from the entry's name. It then
  reports how many files the log refers to that the directory does not hold.
- **The owner setting (#2249)** is a `site_settings` key, `backup_include_media`, on by default,
  changed by an owner, and followed by the command and the Settings download alike. The one
  exception is the backup offered beside Empty tree, below. Off, the archive carries no `media/`
  entries and says `included: false`. Bytes still in the database are always in the archive, because
  they are in the log. As built, such an archive counts every file the log refers to as `missing`, and
  the backup needs no `MEDIA_DIR`. `full=true` on the download and its check asks for the Empty tree
  exception.
- **The complete export (#1573)** always carries the files, whatever the setting: without them,
  not everything comes out.
- **Empty tree** deletes the files the app wrote under `files/` and `tmp/` once its transaction has
  committed, so the discarded tree's photos do not stay on disk. Anything else there is left alone.
  - It holds the media lock exclusively from before the transaction until the files are deleted, and is
    refused with `tree_busy` if a backup or an upload keeps it waiting. So it never takes files from
    a backup being written, nor the file of an upload whose event lands in the new tree.
  - The "Download a backup first" button beside it always includes uploads, whatever the setting, and
    the page says that other backups lack them while the setting is off. The page offers that backup as
    the way back, and this is the one action that deletes the files.
  - A failure to delete does not fail the action, because the tree is already gone. The result says
    that files are left, and running Empty tree again deletes them.

### 7. The user's own folder (#2247)

`MEDIA_LIBRARY_DIR` names it. It works with or without `MEDIA_DIR`, and nothing in it is ever
written, moved or deleted. A GEDCOM path could otherwise name a managed file, or the database with its
password hashes, and show it to someone who may not see it. So `serve` refuses to start when either
directory contains the other or is the same, or when the library contains the SQLite database in use.
Both paths are compared with their symlinks resolved. As built, each lookup compares them again, so a
mount or symlink made after the start cannot open the way either. A data volume that is on the host a
subfolder of the library's folder escapes that comparison, since a container sees two separate mounts.
So a library file that is itself the database, or an upload under its stored name, is not served; the
two are compared by the identity the operating system gives a file.

The folder may be a network share, so its absence is a normal state and never stops the server: while
it is not mounted its items read as not stored, and they recover by themselves once it is. A
container does not see a share mounted on its host after it started, unless its volume has the `rslave`
option, and it keeps one mounted before it started until it restarts. The README has the limits (#2263).

- **Which file.** An item with no stored file, its own or its group's, shows the library file that
  its first `FILE` names. The path is relative to the library, with `\` read as `/`; if there is no
  such file, it is tried again percent-decoded, since GEDCOM 7.0 writes `FILE` as a URI. Absolute
  paths and URLs are not looked up. Matching is by path only.
- **The other files (#2250).** A record may name several files. The item stays one item, and
  `?file=N` on its content and thumbnail addresses asks for the file at position N, counted from 1.
  Without it they answer for the first, as before. A file after the first is only ever the library's,
  since attaching fills the first position, and it is found, checked, limited and hidden by the same
  rules. Lists give only the names of the files; `GET /media/{id}` also says which of them are there,
  because a list would have to look up dozens of files for each item in one page's time. Of a later
  file the library did not answer for in time (*Limits*) it says nothing, and the lightbox offers to
  look again.
- **An attached file wins.** Attaching a file to an item the library serves is allowed, because the
  item stores nothing, and from then on the item shows the attached file. `MediaContentHolder` and
  the stores' `HasContent` keep meaning *stored*, and the API adds the library's answer on top, marked
  `from_library`, by which the lightbox still offers **Attach file**. A linked
  copy whose group's file is stored on an item the reader may not see shows the library file its own
  path names, if any; the hidden file is still not shown or hinted at (#2045).
- **Safety.** Files are opened through `os.Root`, so neither `..` nor a symlink leaves the folder.
  The root is opened for each lookup, since one held open would miss a later mount. Only a regular
  file is served. A type an upload accepts is sent as that type, found from its content; any other is
  sent as an `application/octet-stream` download with `X-Content-Type-Options: nosniff`, so the
  browser never runs it. A file that is missing or unreadable is "no file": 404 `no_content`,
  `has_content` false, and nothing is flagged as lost, since My Family never held it.
- **Size.** `MEDIA_MAX_FILE_SIZE_MB` is a limit on uploads and does not apply: archival scans are often
  larger. A library file is streamed from disk and never read whole to serve it. A
  thumbnail is held to the limits of an upload's, by the pixels the header declares, and a file over
  them is served without one (#2251). A JPEG or TIFF may have 250 megapixels: over 16 (JPEG) or 8
  (TIFF) it is never decoded whole. A JPEG is decoded at an eighth of its size, from the average it
  stores of each 8 x 8 block, and a TIFF's strips or tiles are averaged down a row at a time, so the
  file may be of any size. Everything else is decoded whole, up to 50 megapixels and a file of 100 MiB.
  Making one thumbnail stays under 600 MB. Allocated in all, which is at least the peak, by
  `BenchmarkGenerateThumbnail`: 13 MB for an uncompressed TIFF and 30 MB for a JPEG of 150
  megapixels, and 469 MB for a 16-bit PNG of 50 megapixels, the worst case, the file not counted.
- **Privacy.** The item is checked first, as the reader sees it. Only then is the file looked up, by
  the original path, which readers below editor are still not shown
  ([ADR-008](./008-privacy-model.md), #1678). Files that no item names are never listed or served.
  Importing is for owners only, but whoever wrote the GEDCOM chose its paths, and each file it names
  is shown to everyone who may see that item. The README says to mount only a folder that may be
  shown that way.
- **Flags and thumbnails.** Lists learn the flags from the file's size and header, remembered in
  memory by path, size and modification time, so a changed file shows without a restart. "Missing" is
  never remembered, so an added file or a new mount does too. Thumbnails are made on request and kept
  in a memory cache of bounded size, not on disk: the folder is read-only, `MEDIA_DIR` may be unset,
  and a disk cache would need its own cleanup and its own answer in backup and Empty tree.
- **Limits.** A decoded image can take hundreds of megabytes, so only a few thumbnails are made at once
  and requests for the same one share the work. A stalled share must not stall the app: a lookup that
  takes longer than a few seconds reads as "no file", and only a bounded number may be outstanding,
  since a blocked file call cannot be canceled. As built: 2 thumbnails at once, each waited for up to 30
  seconds, 64 MiB of them kept; 3 seconds for a lookup, or for a page of a list as a whole, and 16
  outstanding. Reading a found file has no time limit: a read that stalls holds its download, or its
  thumbnail's turn, until the share answers.
- **Backup, restore and export** never include library files: My Family does not own them, and they
  are already open files in the user's hands. The GEDCOM export keeps the original path. The README
  says that the folder needs its own backup.

If detecting moved or changed library files is wanted later, a reference with a hash (Option 2B) is an
added event field; nothing here has to be migrated for it.

### 8. Branches and demo mode

- **Research branches** need nothing of their own. An upload on a branch stores its file at once and
  its event carries the hash; a merge replays the event, so main refers to the same file and no bytes
  move. A replay copies its event as it is, so a branch upload made before `MEDIA_DIR` was set lands
  on main with its bytes until #2248 moves both. A closed branch's files stay with its events.
- **Demo mode** ignores both settings, as it ignores `DATABASE_URL`. Uploads stay in memory, and a
  public demo never serves files from the host.

## Consequences

### Positive

- The database holds the research and not the photos, so it stays quick to copy and back up.
- Damage to a file is detectable: its name is its checksum.
- Merges, links, branches and hand-offs never copy or move a file.
- An imported tree can show its media after one mount and one setting.

### Negative

- With `MEDIA_DIR` set there are two things to keep safe, the database and a directory.
  - Mitigation: `myfamily backup` carries both in one file unless the owner turns that off; the
    README says what a copy of the database alone lacks.
- A copy of the log no longer holds the photos.
  - Mitigation: only for instances that set `MEDIA_DIR`, and the hash proves which file is meant.
- Deleted items leave their files on disk.
  - Mitigation: no worse than the log today; the README says so.
- #2248 cannot be undone.
  - Mitigation: explicit, confirmed, and verified file by file before anything is removed.
- With a library on a slow share, media lists wait for one file lookup per imported item. The list of
  media without files (#1579) looks up every such item for each page, half the lookup slots at a
  time. It stops at the first lookup that exceeds its time limit, or after 30 seconds, and then says
  that items may be listed whose file is there.
  - Mitigation: only items with no stored file are looked up, headers are read once per version, and a
    lookup has a time limit (§7).
- `files/` cannot be browsed by name.
  - Mitigation: the app and the API serve each file under its recorded filename.

### Neutral

- Managed files are read whole into memory to be served, as the bytes are today. Streaming, range requests
  and serving from a reverse proxy are possible later and change nothing stored.
- An upload that fails after its file was written leaves an unreferenced file, which no backup carries.

## References

- [ADR-005](./005-research-branch-data-model.md): the shared-bytes rule for branches (#759)
- [ADR-006](./006-schema-evolution.md): additive columns and event fields
- [ADR-008](./008-privacy-model.md): media paths and readers below editor
- [ADR-010](./010-backup-archive-format.md): the archive this extends
- [ADR-011](./011-store-schema-migrations.md): the stamp that refuses older releases
- [ES-002](../ARCHITECTURAL-INVARIANTS.md): events are append-only
