# My Family

[![CI](https://github.com/cacack/my-family/actions/workflows/ci.yml/badge.svg)](https://github.com/cacack/my-family/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/cacack/my-family/graph/badge.svg)](https://codecov.io/gh/cacack/my-family)
[![Go Report Card](https://goreportcard.com/badge/github.com/cacack/my-family)](https://goreportcard.com/report/github.com/cacack/my-family)
[![Go Version](https://img.shields.io/github/go-mod/go-version/cacack/my-family)](https://github.com/cacack/my-family)
[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL--3.0-blue.svg)](https://opensource.org/licenses/AGPL-3.0)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/cacack/my-family/badge)](https://scorecard.dev/viewer/?uri=github.com/cacack/my-family)

Self-hosted genealogy software written in Go with an embedded Svelte frontend.

## Features

A genealogy platform designed for research rigor and data ownership.

- **GEDCOM 5.5, 5.5.1 and 7.0 import/export** - Round-trips your existing data, and the import lists anything it does not keep
- **Flexible date handling** - Supports exact, approximate, ranges, and "before/after"
- **Historical calendars** - Parses, displays, and round-trips Julian, Hebrew, and French Republican dates, with optional Gregorian conversion for comparison and a Gregorian sort value that places them on the life timeline
- **Family relationships** - Biological, adopted, step, foster and other (with its description) qualifiers
- **Research branches** - Explore an unproven hypothesis in isolation, record the question it tests and the outcome it reached, then review the diff against the mainline and merge it with a per-conflict decision. A merge can be reverted once, from the branch's page, unless it combined two people. A branch covers people, families, sources, citations, notes, media, associations, facts, evidence analyses, research logs and proof summaries, and search, browse, the map, the charts and reports all follow it
- **Snapshots, history and rollback** - Tag research milestones and compare them with each other or with the current state, browse the change history of the whole tree or of one record, and roll a person, family, source, citation or media item back to an earlier version. The API can also restore a deleted person, family, source or citation, and the change history restores a media item that merging two people removed (no other deleted media item can be restored on its own)
- **Geographic heat map** - Interactive world map showing family locations with zoom/pan. Birth and death places are placed by coordinates from a GEDCOM import or typed beside the place in the person form; the family form records marriage place coordinates, and the life event form an event's place coordinates, the same way. The map links to the places without coordinates: each place with records the map leaves out, how many, and the pairs other records at that place already carry. An editor on the mainline can map a place from there by applying one of those pairs or typing one. When the server has the geocoder enabled (`GEOCODER_ENABLED`), an editor can also look up a place name beside the person and family form inputs and on that list, see the candidate locations on a small map with the provider's attribution, and pick one: in a form a pick fills the inputs and is saved with the form; on the list it is saved on the place. "Look up all places" on that list looks up every place in turn, one request at a time, showing how many are done and stopping when cancelled or when the page is left; each place's candidates wait for review and nothing is saved until one is picked. A pick is recorded as geocoded, with the provider and whether it matched the whole place name
- **Interactive pedigree chart** - D3.js visualization with pan/zoom and keyboard navigation
- **Home person** - Mark who you are in the tree; every person page then names their relationship to you, linking to the full path, and the charts open on you by default. Each account has its own; in open mode there is one for the site, and a sole owner who has never chosen one starts with the site's
- **Full-text search** - Fast fuzzy matching with keyboard-navigable results
- **Keyboard shortcuts** - Power user navigation (press `?` for help)
- **Accessibility** - High contrast, font scaling, screen reader support
- **API-first design** - Complete REST API with OpenAPI documentation
- **Event sourcing** - Full audit trail of all changes
- **Easy deployment** - Single binary or Docker, SQLite or PostgreSQL

See [FEATURES.md](./FEATURES.md) for the complete list.

## Quick Start

### Using Docker

```bash
# Run with SQLite (default) - data persists in the myfamily_data volume
docker compose up -d

# Access the application
open http://localhost:8080
```

To use PostgreSQL instead, uncomment the `postgres` service and the
`DATABASE_URL` line in `docker-compose.yml`.

### Building from Source

Prerequisites:
- Go 1.26+
- Node.js 24 (`nvm use` reads the repo's `.nvmrc`). The app itself also runs on 22.22.2+ and 26+
  (see `web/package.json` `engines`), but the test suite is held at 24 — see below.

```bash
# Install dependencies
go mod download
npm ci --prefix web

# Build the frontend, stage it for embedding, and build the binary
make binary
./myfamily serve      # stores data in ./myfamily.db
```

The binary embeds the frontend from `internal/web/dist`, so a plain `go build` fails with
`pattern all:dist: no matching files found` until that directory is filled. Without `make`, the
equivalent steps are:

```bash
npm run build --prefix web                  # SvelteKit writes web/build
mkdir -p internal/web/dist
cp -r web/build/* internal/web/dist/        # what `make embed-assets` does
go build -o myfamily ./cmd/myfamily
```

A source build reports `my-family dev (commit: none, built: unknown)` from `./myfamily version`.
Release builds set these values with linker flags; to stamp your own build, pass them to `go build`:

```bash
go build -ldflags "-X main.version=$(git describe --tags --always) \
  -X main.commit=$(git rev-parse --short HEAD) \
  -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o myfamily ./cmd/myfamily
```

**Why Node is pinned to 24.** `.nvmrc`, CI and the Dockerfile all read the same version so they
cannot drift apart. It is held at 24 (Active LTS) rather than 26 because Node 25 enabled the Web
Storage API by default, and its `localStorage`/`sessionStorage` globals shadow the ones jsdom
installs — every storage-touching test fails. This is unresolved upstream
([vitest-dev/vitest#8757](https://github.com/vitest-dev/vitest/issues/8757)) and is not fixed by
newer vitest or jsdom. Running the suite on 25+ needs `NODE_OPTIONS=--no-webstorage`. Revisit the
pin once that lands upstream.

## Configuration

Environment variables:

| Variable | Default | Description |
|----------|---------|-------------|
| `DATABASE_URL` | (none) | PostgreSQL connection string, e.g. `postgres://user:pass@host:5432/myfamily?sslmode=disable`. When set, all data is stored in PostgreSQL |
| `SQLITE_PATH` | `./myfamily.db` | SQLite database file, used when `DATABASE_URL` is unset. Created if missing; its directory must exist |
| `MEDIA_DIR` | (none) | Directory to keep uploaded files in, instead of in the database. It must already exist and be writable: **mount its volume before setting it**. Give it a directory of its own, not your photo folder. Unset, uploads are stored in the database; demo mode ignores it. See [Media files](#media-files) |
| `MEDIA_LIBRARY_DIR` | (none) | Your own media folder, which My Family only reads. An imported media item with no stored file shows the file its GEDCOM path names in it. It may not be mounted yet, but `serve` refuses one that is, contains or is inside `MEDIA_DIR`, or that holds the SQLite database. Demo mode ignores it. See [Your own media folder](#your-own-media-folder) |
| `PORT` | `8080` | HTTP server port |
| `LOG_LEVEL` | `info` | Logging level (debug, info, warn, error) |
| `LOG_FORMAT` | `text` | Log format (text, json) |
| `DEMO_MODE` | `false` | Run in memory with a sample family tree and a reset button. Nothing is persisted; overrides `DATABASE_URL` and `SQLITE_PATH`, and implies `AUTH_MODE=open` |
| `AUTH_MODE` | `accounts` | `accounts`: everyone signs in. `open`: every request is treated as the owner, with no sign-in; only for a trusted network. See [Accounts and sign-in](#accounts-and-sign-in) |
| `TRUSTED_PROXIES` | (none) | Comma-separated addresses or CIDR ranges of your reverse proxies, e.g. `10.0.0.2,fd00::/64`. A request from one of them is attributed to the client its `X-Forwarded-For` names, for the per-client rate limits and the audit log, and its `X-Forwarded-Proto` and `X-Forwarded-Host` are believed. Unset, forwarded headers are ignored, so behind a proxy that terminates TLS or rewrites `Host` it must be set. See [Accounts and sign-in](#accounts-and-sign-in) |
| `AUTH_AUDIT_RETENTION_DAYS` | `365` | Days the account audit log (**Users > Audit log**) keeps an entry. Older entries are removed at server start and at each successful sign-in, whatever the `AUTH_MODE`. A whole number from 1 to 36500 |
| `MEDIA_MAX_FILE_SIZE_MB` | `10` | Largest file, in megabytes, a media upload accepts; a larger one is refused with 413. A whole number from 1 to 100. Raise it to keep high-resolution archival scans at full size. **A larger value costs storage**: unless `MEDIA_DIR` is set, each file is stored twice in the database, once in the event log (base64, about 4/3 its size) and once in the media table, so a file takes roughly 2.3 times its size there. A backup carries each file once, either way, unless uploads in `MEDIA_DIR` are [left out](#backups). The server also holds each upload in memory while it is read |
| `GEDCOM_MAX_IMPORT_MB` | `50` | Largest GEDCOM file, in megabytes, an import accepts; a larger one is refused with 413. The request body is bounded to this size plus the form's overhead, so a larger upload is cut off. A whole number from 1 to 2048. The uploaded file is spooled to the system's temporary directory (`TMPDIR` on Linux and macOS, `TMP` on Windows) as `myfamily-import-<key>-<n>.ged`, where `<key>` is derived from the database the server uses (in demo mode, from its `PORT`), until its import ends. One a killed or crashed server left there is removed when a server on the same database next starts; servers on other databases that share the directory leave it alone. **Size the host's memory to this value**: an import holds the whole decoded file in memory, about 18 times the file's size at its peak for a typical export (about 0.9 GB for a 50 MB file) and up to about 200 times for a file built to be expensive. The pass that reports what the import did not keep runs in the same import and roughly doubles that peak ([#1942](https://github.com/cacack/my-family/issues/1942)). The limit bounds the file's size, not that worst case. See gedcom-go's [untrusted-input guide](https://github.com/cacack/gedcom-go/blob/main/docs/guides/untrusted-input.md#sizing-iolimitreader) for the measurements |
| `GEOCODER_ENABLED` | `false` | Turn on the place-name lookup (`GET /api/v1/geocode`). **Enabling it sends the tree's place names to the provider at `GEOCODER_URL`**, one name per lookup an editor makes, and nothing else from the tree. Off, the server makes no geocoding request. Needs `GEOCODER_CONTACT` |
| `GEOCODER_URL` | `https://nominatim.openstreetmap.org` | Base URL of a Nominatim server. The public one allows one request a second and asks for results to be cached, which the server does: each answer is kept in the database for 90 days, across restarts (in memory for the run, in demo mode); run your own for heavy use ([usage policy](https://operations.osmfoundation.org/policies/nominatim/)) |
| `GEOCODER_CONTACT` | (none) | An email address or URL that identifies your install to the provider, sent in the `User-Agent` as the Nominatim usage policy requires |
| `UPDATE_CHECK_ENABLED` | `false` | Tell the owner on the About page when a newer release is out. **Enabling it makes the server ask GitHub's API for the public release list** (`api.github.com/repos/cacack/my-family/releases`), at most once a day per server process (a restart may check again) and only when the owner opens the About page. The request reveals the server's IP address and when it asked, and never the running version, an instance ID or anything from the tree; it sends no cookies or credentials. Off, the server makes no such request |

### Accounts and sign-in

Every request needs a signed-in account. The first time the server starts on a database with no
owner account, it serves only a setup page and writes a one-time setup token to its log:

```
Setup required: there is no owner account, so the server answers only its setup page. Open the web UI and enter the setup token 3f9c..., or run `myfamily user create`. ...
```

Open the web UI, enter the token, and choose the owner's username, display name and password. Or
create the owner from the command line, with the same `DATABASE_URL` / `SQLITE_PATH` as `serve`
(it works while the server runs):

```bash
myfamily user create --username ada --display-name "Ada Lovelace"   # asks for the password
echo "$PASSWORD" | myfamily user create --username ada                # or reads it from stdin
```

Sessions last 7 days without use and 30 days at most; signing out ends the session on the server.
The session cookie is `HttpOnly` and `SameSite=Lax`, and `Secure` when the request arrived over
TLS (directly, or through a proxy listed in `TRUSTED_PROXIES` that sets `X-Forwarded-Proto:
https`). Repeated failed sign-ins are refused for 15 minutes: 5 per username, from anyone, and 20
per client address. So anyone who
can reach the server can keep a known username locked out. A correct password does not get past
either limit (see [ADR-007](./docs/adr/007-access-model.md)). A locked-out owner regains access by:

- using a session already signed in: the lockout refuses only new sign-ins;
- waiting: each failure stops counting 15 minutes after it was made;
- restarting the server, which forgets every count, since they are kept in memory;
- stopping the source: **Users > Audit log** lists the failed sign-ins with their client address,
  to block at the firewall or proxy.

Without `TRUSTED_PROXIES` the client address is the connection's, so behind a reverse proxy every
client has the proxy's address and shares its per-client limits, here and for visitors' costly
reads. Set `TRUSTED_PROXIES` to the proxy's address or range: a request from it is then counted
under the client its `X-Forwarded-For` header names (the nearest entry that is not a trusted
proxy, so a client cannot pick its own by sending the header). The header is ignored from every
other address, private ones included. List only proxies, since anything in a listed range can name
any client address, and have the proxy append to `X-Forwarded-For` (nginx
`$proxy_add_x_forwarded_for`; Caddy and Traefik do by default).

The API accepts no cross-origin browser
requests: a write whose `Origin` is not the server's host is refused, so a proxy must pass the
original `Host` through, or be listed in `TRUSTED_PROXIES` and set `X-Forwarded-Host`.

`X-Forwarded-Proto` and `X-Forwarded-Host` are believed only from a peer in `TRUSTED_PROXIES`,
like `X-Forwarded-For`; from anyone else they are ignored. So with `TRUSTED_PROXIES` unset, behind
a proxy that terminates TLS the session cookie is sent without `Secure` (the server sees plain
HTTP), and writes are refused unless the proxy passes the browser's `Host` through. Deployments
behind such a proxy must set `TRUSTED_PROXIES` to it.

`AUTH_MODE=open` skips sign-in and treats every request as the owner, for a trusted home network,
demo mode and end-to-end tests. It can only be set in the environment, never from the UI, the
server logs a warning when it starts in it, and changes made in it record no user. `DEMO_MODE`
always runs open.

Accounts are kept in their own tables (`users`, `tree_memberships`, `sessions`, `api_tokens`,
`invites`, `password_resets` and `auth_audit`), not in the event log, so `myfamily rebuild` leaves them alone; back them up with the rest of the database. See
[ADR-007](./docs/adr/007-access-model.md).

#### Roles

Each account holds one role in the tree, and each role can do everything the one before it can:

| Role | Can |
|------|-----|
| Viewer | Read the tree |
| Editor | Change tree data; create, merge, revert and close research branches; export |
| Owner | Manage users; import GEDCOM; roll records back |

The server refuses anything above a user's role with `403 FORBIDDEN`, and the web UI hides what a
role cannot use. Every API operation declares the role it needs as `x-min-role` in the
[OpenAPI spec](./internal/api/openapi.yaml). Each user may start 5 GEDCOM exports or export
previews at once and one more every 10 seconds; beyond that the API answers
`429 RATE_LIMITED`. Open mode treats every request as the owner and does not limit exports.

#### Managing users

There is no self-registration: an owner adds people from **Users** in the **Admin** menu. No email
is sent, so each link below is shown once, for the owner to copy and pass on.

- **Invite**: choose a role and create an invite link (`/join#token=...`). It works once, for 7
  days, and creates an account with that role, signed in.
- **Change a role, disable, re-enable**: disabling ends the user's sessions and refuses their
  sign-in until an owner re-enables the account. Disabling or demoting an owner also cancels the
  invite and reset links they created. The tree's last active owner can be neither demoted nor
  disabled.
- **Reset a password**: create a reset link (`/reset-password#token=...`). It works once, for 24
  hours, and setting the password ends all of that user's sessions. From the command line, with
  the same storage settings as `serve`:

  ```bash
  myfamily user reset-password --username ada --url https://tree.example
  ```

- **Revoke a link**: **Users** lists the invite and reset links still pending, with who created
  each and when it expires (never the link itself). Revoking one makes it fail as an expired link
  does. Expired links are deleted from the database the next time anyone signs in.

Each user changes their own display name and password on **Account**; a new password needs the
current one and signs them out everywhere else. Sign-ins, failed sign-ins, invites, revoked
links, role changes, disables, re-enables, password resets and changes, and changes to visitor
access are written to
an audit log, which owners read under **Users > Audit log**. No entry is ever changed; entries
older than `AUTH_AUDIT_RETENTION_DAYS` are removed.

#### Living people and private records

Each person has a computed `living` flag: a recorded death (including a bare GEDCOM `DEAT Y`; like every
named event asserted with `Y`, such as `BIRT Y` or `BURI Y`, it round-trips through import and export, and
export writes `Y` on any named event with no date or place, except `EVEN`, `RESI` and negated events), burial or cremation makes them deceased; otherwise they count as living unless their birth (else christening or baptism) is more
than 110 years ago. Owners change that threshold (50 to 150 years) and whether viewers see living
people under **Settings**. Editors set `living_override` (`auto`, `living`, `deceased`) to decide
for the rule, and mark a person, family or source private, when editing it. On a person's page,
**Mark private** on a citation, or in a media item's viewer, marks that record, and a **Private**
badge shows on it; notes have no screen yet, so mark them through the API. Persons, families, sources, citations, notes and media carry a `private` mark,
which is their GEDCOM restriction notice (`RESN`); it round-trips through GEDCOM import and export
for all six. GEDCOM media records (`OBJE`) import with their
title, format, file references and restriction (a title and format under `FILE`, else the record's own,
as GEDCOM 5.5 places them), as one item per person, family or source that links to
them, whether at record level or under one of its events, attributes or citations; a media record nothing
links to is skipped with a warning, and one with no `FILE` imports as a document, with a warning; of several media records with the same xref only the first that names a file is imported (the first, when none does), with the links to all of them (and marked private if any of them is), and a warning names the xref and the files left out; an item with no `TITL` stays untitled, and the gallery shows its file name. For a record from Ancestry, whose export names each item but carries no file, the import also keeps the object ID (`_OID`), the declared size, width and height (`_SIZE`, `_WDTH`, `_HGHT`) and the record's `DATE`, readable through the API; export writes the object ID back, but not yet the others. Items imported by an earlier version do not have them, and stay documents where Ancestry says `image`, which now imports as a photo. Export names an uploaded item that has no filename by its title and writes a `FORM` under every `FILE`, taken from the file's extension (else `application/octet-stream`) when the item has none. An inline `OBJE` (one with no record) that names a file imports as one item of the record
that contains it. A link's own title (`TITL`) becomes that owner's item title, its note text joins the record's
in the item's description, and its `CROP` becomes the item's crop (except as a photo tag, below). A shared note the record or link points to
(`NOTE @N1@`, or `SNOTE @N1@` in 7.0) has its text copied into the description, ahead of the inline text (once, even when both point to it; an HTML
note's text without markup); the item
keeps no link to the note, so a later edit to the note does not change it. A private note's text is left out, and a
pointer to no note record is dropped, each with a warning; export writes the description as the
record's `NOTE`, with a pointer in place of a shared note's text, so the file holds that text once (the text is still written out for a private
note, for an HTML note in a 5.5 or 5.5.1 export, for a note edited since the import, and for a note that comes after
other text on a photo in which someone other than its owner is tagged; any other shared note that comes after other text is written on
the owner's link, with what follows it, and some programs ignore notes there), and the crop on the owner's link, as GEDCOM 7.0; where items of one record differ in title or
description, each one's own is written on its link, so a re-import keeps them one record. An item keeps where its link sat: under an event or attribute, or under a citation of one of them, of a name or of the record itself, and export writes the link there again; a link under an association, or under a citation that is not imported, sits at record level, as does one whose event or citation was since deleted, whose citation was moved to another person or family or is hidden from the user exporting (the citation or its source is private), or whose record death or marriage no longer holds anything. A birth, death or marriage event that export writes into the record's own `BIRT`, `DEAT` or `MARR` takes its links along, so a re-import places them under the record's event (or under a separate event, where the record's own has neither a date nor a place and another event of its kind has one). Where a record links one `OBJE` more than once (on the record, under an event, under each citation it supports), its one item keeps the place of every link and export writes a link at each; the first link, record-level links first, gives the item its title, notes and crop, and two links in one place are written back as one. Where the places of an item are in another order than its links would be read in, export numbers the links with `_LINK_ORDER`, and import reads numbered links first, in that order. A file's media type phrase (`PHRASE` under `MEDI`, as with `MEDI OTHER`) is kept and exported as GEDCOM 7.0. The items of one record share
their `private` mark: marking one private marks them all (items imported by an earlier version
are not grouped; if an update fails part way, sending the mark again marks the rest). Editing the title or
description of one item changes it on every item of the record too; an edit that leaves them unchanged keeps each
item's own, so items whose titles already differ keep them until one is edited, and a branch merge that takes the
edit for only some items (a "main" resolution) leaves the rest with their own. Imported
media are references only: they keep the file paths but not the files, so the gallery shows each as its title and path,
and its content and thumbnail return 404 (`no_content` for the content), unless the files are in
[your own media folder](#your-own-media-folder). An editor attaches the file to the
reference itself from its lightbox (**Attach file**, or `PUT /api/v1/media/{id}/content`, on the mainline): the
item keeps its title, owner, GEDCOM link, file paths and `private` mark, and now shows the file. Each item of a
record is attached on its own, and an item that already has a file is refused.
**Research > Media Without Files** (`GET /api/v1/media/awaiting-file`) counts and lists every item still without a
file, each linking to its owner. People, families and
sources show their media in the same gallery (`GET /api/v1/persons/{id}/media`, and the same under
`/families` and `/sources`), 20 items at a time with **Show more** for the rest, and each takes an upload: uploading a file to a person, family or source
from its gallery (`POST` to the same path) creates a new media item it owns. One file can show in several
galleries without being stored twice: an editor links an item to another person, family or source from its
lightbox (**Link to a**, which finds a family through one of its members, or `POST /api/v1/media/{id}/links`, on
the mainline), and the
lightbox lists every owner it shows in (`GET /api/v1/media/{id}/links`). The linked items share the title,
description and `private` mark, and a GEDCOM export writes them as one `OBJE` record. Deleting a linked item from
a gallery unlinks it from that owner only, and the others keep the file; **Delete everywhere**
(`DELETE /api/v1/media/{id}?everywhere=true`) removes it from all of them. A branch merge that would delete the
item storing a linked file, or its owner, while other owners keep the item on the mainline is refused with a
`delete_strands_media_file` blocker, and one whose person merge drops a copy of a photo while its places
would not reach the copy kept on the mainline is refused with a `dropped_media_loses_places` blocker. An editor changes an
item's title, description and type from its lightbox (**Edit details**, or `PUT /api/v1/media/{id}`),
including an imported reference that has no file. An editor tags the people in a photo from its lightbox
(**Tag people**): draw a box around a face, or add one and move it with the keyboard, then link it to a person or
leave it as an unknown face; boxes can be moved, resized, relinked or removed (`/api/v1/media/{id}/tags`,
[ADR-015](docs/adr/015-photo-person-tags.md)). Anyone who may see a photo sees its boxes named, each linking to
the person's page (**Hide names** turns them off), and a person's gallery also lists the photos they are tagged
in, marked **Tagged** and cropped to their face. GEDCOM export writes each tag as a link from the person to
the photo's record with the box as `CROP` (GEDCOM 7.0; a 5.5.1 export writes the link without it and reports the
boxes left out); unknown faces and tags of people not exported are left out, with a warning. On import, each
person's link with a `CROP` to a photo linked more than once becomes a tag on its item, so the people other
programs mark in a photo come in as tags; when one person is the only one linking it, their first link's `CROP`
stays the item's crop.
An editor makes one of a person's own images their profile photo from its lightbox (**Make profile photo**, or
`profile_photo` on `PUT /api/v1/media/{id}`), which replaces the one they had, and can clear it. Its thumbnail
shows beside the person in their page header, the home page, person lists, search results and pickers, a family's
partners and children, the relationship calculator, the Family Tree and the pedigree and descendancy charts, with a
silhouette for anyone who has none; a viewer who may not see the person in full, or the photo, sees the silhouette. Deleting the photo, or attaching a file that is not an image to it, leaves the
person with none. GEDCOM import takes the image a person's link marks `_PRIM Y` (as Ancestry, RootsMagic and
others write it) as their profile photo, and export writes `_PRIM Y` on that link only.
An editor can crop (free or square) and rotate a photo in quarter turns before saving it as a new photo of the
person: **Edit photo** on a newly picked image in the person's upload form, or in the lightbox of any image on
their page, where a photo they are tagged in starts cropped to their face. The edit happens in the browser and is
saved as a new image item (with `profile_photo`, as their profile photo in the same step); the original item and
its file are not changed. A copy of a photo another record owns starts private, since it no longer stays hidden
with that record. Export links a person's profile photo first among the items on their `INDI` (an edited photo is
always there), so other programs that show a person's first picture show the finished one.
Export writes an `OBJE` record per
item (one record, linked from each owner, for the items of one record that are still alike), naming
an uploaded item's file by its filename; the file content is not included.

Viewers do not see private people, families or media, and see a living person as a placeholder
named "Living" (same place in charts and families, no names, dates, places, facts, citations or
media, marked "Details hidden" in the UI) when the owner turns **Viewers see living people** off;
editors and owners see everything. A private family's parentage is hidden from charts.
A family with a protected partner keeps its shape but hides its own facts. Protected people are
left out of person lists and searches, totals included, and media of protected people and private
media return 404, file and thumbnail included, and so does the change history of a private person
or of a family with a protected partner; a living placeholder's history is empty. The surname,
place and cemetery indexes, the map, brick walls, statistics, the discovery feed and the quality
overview and report leave protected people out, counts included. Private sources, citations and
notes are hidden too, and so are the citations, associations, LDS ordinances, evidence analyses
and conflicts, research logs, proof summaries and duplicate dismissals of a protected person or
of a family with a protected partner; a source counts only the citations shown, and validation
issues and duplicate suggestions leave protected people out. A shared note is hidden when every
record that points to it is hidden. Visitors do not see submitters. Viewers and visitors see a
media item's file reference as its file name only (`reunion.jpg`), not the folders on the
importer's computer that a GEDCOM recorded; a web link is shown whole. The change log (history,
restore points, snapshot and branch comparisons, merge review, the research archive and the
evidence-coverage warning) leaves out the changes to protected and private records and names a
person who no longer exists as **Living**; visitors are refused it, and never see who made a
change. Exports leave out what the exporter may not see, and a family keeps its shape: a family
member the exporter may not see is written as a **Living** placeholder
([ADR-008](./docs/adr/008-privacy-model.md)).

Citation text can quote a Social Security number, as a Social Security Death Index entry's page
does. Viewers and visitors see each number written `NNN-NN-NNNN` masked to `***-**-NNNN` (the last
four digits kept) wherever citation text appears: citation lists, the citation and formatted
citation, the source page, the change log and any export made for them. Editors and owners see
the number in full, and the stored text, the GEDCOM export included, is unchanged. Other forms
(a phone number, a longer certificate number, a number joined by a hyphen to further digits) are
left as written; a number joined by a hyphen to a label or letter, as in `SSN-123-45-6789`, is masked.

The app marks a living or private person with a **Living** or **Private** badge on their page and
person cards, in search results and the header search's results, in the person picker's results and chosen person, on the pedigree and descendancy charts,
in the Ahnentafel report, on the relationship calculator's path, on family cards and pages, on
the family group sheet and in the map's person lists. Search results, chart nodes, Ahnentafel
entries, relationship path nodes, family partners and children, group sheet entries and map
persons carry the same `living` and `private` fields as a person (the group sheet's parents
and spouses of partners and children as `father_marks`, `mother_marks` and `spouse_marks`).

Owners check what they share with **Preview as a visitor** or **Preview as a viewer** under
**Settings**, which works before visitors are let in. The preview uses the saved settings, so
both buttons wait while the page has unsaved changes. While a banner says so, the server answers
the owner as it answers that principal (the `myfamily_preview` cookie, `viewer` or `visitor`,
which it ignores for anyone else), so every page shows exactly what the API returns to them and
the controls they may not use are hidden. What they may not call is refused with 403 rather than
401, so the owner stays signed in. **Stop preview**, or signing out, ends it, and the next
sign-in always starts as the owner, even after a session that expired mid-preview.

#### Visitors

Owners choose under **Settings** whether people who are not signed in may browse the tree:
**No** (the default) or **Yes, as viewers**. The setting links to **Preview as a visitor**, so the
owner can see what visitors will get before turning it on. With it on, a visitor can call the read operations
a viewer can, except the account ones and the change log (history, restore points, snapshots and
comparisons, which name who made each change), and only on the mainline: a research branch's
view (a `?branch=` scope, its health, evidence coverage and research archive) needs sign-in, so the branch menu
offers a visitor no branch. A visitor sees a **Sign in** link instead of the account menu, and
gets no editing controls. Reads whose cost grows with the tree (lists, search, charts,
browse indexes and their people, the map, statistics, reports and media files) are limited to 30
at once and one more per second per client address. The change applies to the next request and
is written to the audit log.

#### Upgrading from a version without accounts

An upgraded server starts in setup mode: until an owner exists, the API answers every request
with `503 SETUP_REQUIRED`. Either create the owner (setup page or `myfamily user create`), or set
`AUTH_MODE=open` to keep the old behavior on a trusted network. Scripts that call the API need an
API token (see below), or open mode. Changes made before accounts are shown in history as the
owner's.

#### Calling the API from a script

A script authenticates with a personal API token. Create one on the **Account** page (API tokens,
then *Create token*), copy it, and keep it where the script reads it, such as an environment
variable: the server stores only its hash and shows it once. Send it on each request:

```bash
export MYFAMILY_TOKEN=mf_...   # from the Account page
curl -sf -H "Authorization: Bearer $MYFAMILY_TOKEN" http://localhost:8080/api/v1/persons
curl -sf -H "Authorization: Bearer $MYFAMILY_TOKEN" -o tree.ged http://localhost:8080/api/v1/gedcom/export
```

A token acts as the user who created it, with the role they hold at each request: an editor's
token can change the tree, a viewer's gets 403 `FORBIDDEN` on a change, and changes made with it
appear in history under that user. A token does not expire. Revoke it on the Account page when
the script is retired or the token may have leaked; an owner can also revoke any user's token on
the **Users** page. A revoked token, or one whose user is disabled, gets 401 `UNAUTHENTICATED`.
Creating and revoking a token are written to the auth audit log. A user holds at most 25 tokens;
creating one gets 409 `API_TOKEN_LIMIT` unless they hold fewer than 25. Tokens created before the
limit existed keep working, so a user above it revokes down below 25 before creating another. A token cannot list, create or
revoke tokens, or issue invites or password resets (403), so
a leaked one cannot mint a credential that outlives it, and it never previews the tree as someone
else. Using a password reset link revokes the user's tokens; changing a password keeps them, so
revoke a leaked one on the Account page. A request with an `Authorization: Bearer` header is
judged by that token alone, on every route: a session cookie sent with it is ignored, and an
invalid token gets 401 even on sign-in.

A script can instead sign in like the web UI does and send the session cookie back, keeping it in
a `curl` cookie jar (`-c "$jar"` on `POST /api/v1/auth/sign-in`, then `-b "$jar"`); the session
expires like a browser's.

The [OpenAPI spec](./internal/api/openapi.yaml) declares the cookie as the `session` security
scheme and the token as the `apiToken` (HTTP bearer) scheme; every operation accepts either,
except the token operations, which say `security: [{session: []}]`. Operations marked
`security: []` (health, auth status, setup, sign-in, sign-out, invite accept and password reset)
need neither. Those marked `security: [{session: []}, {apiToken: []}, {}]` (the reads a visitor
may make) are served without one when the owner lets visitors in. Every other call without a
session or token answers 401 `UNAUTHENTICATED`, and anything but the first group answers 503
`SETUP_REQUIRED` until an owner exists. In open mode no session is needed, and the account
operations (`/auth/sign-in`, `/auth/setup`, `/auth/me` and the rest, but not sign-out or auth
status) answer 409 `CONFLICT`.

### Storage

`serve` picks one storage backend at startup and logs it (`Database: ...`):

1. `DEMO_MODE=true` → in memory (sample data, lost on restart)
2. `DATABASE_URL` set → PostgreSQL
3. otherwise → SQLite at `SQLITE_PATH`

Everything — the event log, the read model, snapshots and research branches — lives in that one
database, except uploads when `MEDIA_DIR` is set (see [Media files](#media-files)), and the schema is created or migrated automatically at startup. If the chosen database
cannot be opened, the server exits with an error instead of falling back to memory. See
[ADR-002](./docs/adr/002-dual-database-strategy.md) for the design. The SQLite driver is pure Go,
so the Docker image, the prebuilt release archives and a plain `go build` all run on SQLite with
no C toolchain.

#### Media files

Uploaded files and their thumbnails are stored in the database unless `MEDIA_DIR` names a
directory. With it set, each upload is a file there, and the database holds only the file's SHA-256:

```
MEDIA_DIR/
  files/ab/ab34...ef    every stored file and thumbnail, named by its SHA-256
  tmp/                  files being written
```

- **A copy of the database alone lacks these files.** `MEDIA_DIR` is data, as the database is.
  `myfamily backup` copies both, unless the owner has
  [left uploads out of backups](#backups); a backup you make another way must cover both.
- Setting `MEDIA_DIR` moves nothing: files already in the database stay there and are served as
  before, beside the new ones. To move them too, see
  [Moving uploads out of the database](#moving-uploads-out-of-the-database).
- Mount the directory's volume before you set `MEDIA_DIR`; in Docker, for example,
  `-v myfamily_media:/media -e MEDIA_DIR=/media`. The server creates `files/` the first
  time it starts with it. Once the tree's history refers to a file, `serve` refuses to start while
  `MEDIA_DIR` is unset or has no `files/`, as when the volume is not mounted. If the files are lost
  for good, create an empty `files/` there to start without them.
- Deleting an item, or closing the research branch it was uploaded on, leaves its file, since the
  tree's history still refers to it. Only [Empty tree](#emptying-the-tree) deletes files.
- When a file is missing, its item stays in the tree, the viewer says that the file is missing, and
  the server logs the item's ID. Put the file back under `files/`, or upload the same file again
  to any record.
- The directory is the app's own and belongs to one database: do not point it at a folder you keep
  photos in, or share it between instances. My Family manages `files/` and `tmp/` in it. Two servers on one database both need it mounted.
- Once this release has opened a database, an older one refuses it, whether or not `MEDIA_DIR` is
  set (see [ADR-020](./docs/adr/020-media-files-on-disk.md)).

#### Your own media folder

A GEDCOM names photos and documents by path but does not contain them. If you keep those files in one
folder, laid out as the GEDCOM's paths say, set `MEDIA_LIBRARY_DIR` to it, and the imported items show
their files: nothing is uploaded, no re-import is needed, and My Family never writes there. With
Docker Compose, mount it read-only:

```yaml
services:
  myfamily:
    environment:
      - MEDIA_LIBRARY_DIR=/library
    volumes:
      - myfamily_data:/data
      - /path/to/your/media:/library:ro
```

- **Mount only a folder that may be shown.** Every file an imported GEDCOM names is shown to everyone
  who may see that item, visitors included when anonymous viewing is on. Files that no item names are never listed or served.
- **The folder needs its own backup.** It is never in a My Family backup, nor in an export.
- An item shows the file that its first `FILE` names, relative to the folder: for
  `FILE photos/1900/wedding.jpg`, the file `photos/1900/wedding.jpg` in it. `\` works as `/`, and a
  percent-encoded path is found too. Absolute paths, web links, paths or symlinks that lead out of
  the folder, and symlinks to an absolute path are not followed. If the GEDCOM's paths start with a folder name, mount that folder's parent.
- An item that names several files, such as the pages of a letter, is one item in the gallery, marked
  with their number. Its lightbox pages through them in the GEDCOM's order, with **Previous file** and
  **Next file** or the Page Up and Page Down keys. A file that is not in the folder reads "File not
  stored" in its place. Tagging, editing the photo and attaching a file are for the first file only.
- An item whose file is a photo can be tagged and made a profile photo whatever format the GEDCOM gives
  it, and one whose file is something else cannot. When the file's content is of no type My Family
  knows (HEIC, for one), the GEDCOM's format decides, or without one the path's extension. A GEDCOM
  import does not look in the folder: it keeps tags and profile photo marks unless the format or the
  extension is a known one of something other than a photo, such as `pdf`.
- A file you attach to an item (**Attach file** in its lightbox, on the mainline) shows instead of the
  folder's.
- `MEDIA_MAX_FILE_SIZE_MB` does not apply. A file over 100 MB, except an RGB or grayscale TIFF
  of the kinds [listed below](#thumbnails-of-large-images), is shown without a thumbnail, and so is an
  image over the limits there. A file of a type an upload does not accept is offered as a download.
- The folder may be a network share. While it is not mounted, does not answer within a few seconds, or
  lacks a file, the item reads "File not stored"; it shows the file again as soon as it is there,
  without a restart. The server logs when a file is there but cannot be read, such as for its permissions.
- In Docker on Linux, mount the share on the host before the container starts. With `:ro`, a container
  started first never sees the share: restart it once the share is mounted. To have a later mount show
  without a restart, use `:ro,rslave`, and mount the share read-only on the host too, since `:ro` does not
  cover a share mounted later. Docker Desktop on a Mac refuses `rslave` for a folder of the Mac.
  - `rslave` shows only a share mounted at the folder you give Docker, or inside it. If your media is in a
    subfolder of the share, give Docker the folder where the share is mounted (`/mnt/nas:/library:ro,rslave`)
    and set `MEDIA_LIBRARY_DIR` to the subfolder (`/library/photos`).
  - With either option, a share mounted before the container started stays visible in it after you unmount
    it on the host. Restart the container to drop it, or to show a different share mounted there.

#### Thumbnails of large images

An uploaded image, or one in the media folder, gets a thumbnail up to these sizes. A larger one is
stored or served without a thumbnail; for a TIFF, which most browsers cannot show, that means no picture.

| Image | Largest that gets a thumbnail |
|-------|-------------------------------|
| JPEG | 250 megapixels |
| TIFF, RGB or grayscale, of 8 or 16 bits a color, uncompressed or with LZW, Deflate or PackBits compression | 250 megapixels |
| PNG, GIF, and TIFF with a palette or of 1 bit a pixel | 50 megapixels (25 for an interlaced PNG of 16 bits a color) |

A TIFF in another form, such as CMYK or JPEG-compressed, gets none. Making one thumbnail takes less
than 600 MB of memory, whatever the image, and 30 MB or so beside the file for a JPEG or TIFF of 150
megapixels. At most two are made at once for uploads and two for the media folder; others wait. An
item uploaded without a thumbnail does not get one by an upgrade: upload the file again, or, for a
photo stored sideways, run `myfamily regenerate-thumbnails`.

#### Moving uploads out of the database

Uploads made before `MEDIA_DIR` was set are in the database twice, once in the event log. One
command moves them to `MEDIA_DIR` and removes them from the database. Nothing else does: not an
upgrade, a server start or setting `MEDIA_DIR`. **It cannot be undone without a backup.**

1. Set `MEDIA_DIR` (see [Media files](#media-files)), start the server with it once, which creates
   `files/` in it, then stop every server on the database.
2. Make a backup, `myfamily backup before-move.zip`, and check it with
   `myfamily verify-backup before-move.zip`.
3. Run `myfamily move-media --confirm`, with the same `DATABASE_URL` / `SQLITE_PATH` and
   `MEDIA_DIR` as the server. `MEDIA_DIR` needs room for every upload and thumbnail.
4. Start the server with that `MEDIA_DIR`. Every item shows the same file as before.

In Docker, run each command in a one-off container **with the same volumes and environment as the
server**, and write the backup to a mounted directory: whatever a container writes elsewhere is
deleted with it. With Docker Compose, add the media volume and `MEDIA_DIR` to the `myfamily` service
in `docker-compose.yml`, which `docker compose run` then uses too:

```bash
docker compose up -d --wait && docker compose stop myfamily
docker compose run --rm -v "$PWD:/backup" myfamily ./myfamily backup /backup/before-move.zip
docker compose run --rm -v "$PWD:/backup" myfamily ./myfamily verify-backup /backup/before-move.zip
docker compose run --rm myfamily ./myfamily move-media --confirm
docker compose up -d
```

The command writes each file, flushes it and reads it back before it takes the bytes out of the
change that recorded them, and puts the file's SHA-256 in their place; no other recorded change is
touched. It then rebuilds the read model, as `myfamily rebuild` does. If it stops part way, no file
is lost: fix the cause and run it again to finish. It refuses without `--confirm` or `MEDIA_DIR`,
when `MEDIA_DIR` has no `files/`, as when its volume is not mounted, and while a server or a rebuild
holds the database.

**The freed space.** On SQLite the command compacts the database file (`VACUUM`) as its last step. That
needs free disk space of about the size the database has once the files are out of it, in two places at
once: beside the database, and in the temporary directory (`SQLITE_TMPDIR` if set, else `TMPDIR`, else
`/var/tmp`; `TMP` on Windows). In a container that directory is the container's own unless you mount one, so it
takes space on Docker's disk and not on the data volume. If compacting fails, the command warns, and
the move is still done; run it again to retry. On PostgreSQL, run `VACUUM FULL events` in the database
yourself. It locks the table while it runs, so do it while the server is stopped.

#### Turning sideways thumbnails upright

A phone often stores a portrait photo sideways, with a note in the file that turns it. Versions
before this was handled made such a photo's thumbnail sideways, and it stays so after an upgrade. To
fix them, stop every server on the database and run `myfamily regenerate-thumbnails`, with the same
`DATABASE_URL` / `SQLITE_PATH` and `MEDIA_DIR` as the server. It makes the thumbnail of every JPEG,
PNG and TIFF stored sideways again and records each one that changed as a new event; the photos themselves
are not touched. Running it again with the same version changes nothing. It lists the photos it could not
check, because their file is missing from `MEDIA_DIR` or damaged there, and refuses while the read
model needs a `myfamily rebuild`.

Two kinds of photo keep a sideways thumbnail until you run the command again. One is a photo uploaded
on an open research branch: run it again once the branch is merged. The other is a photo that was
deleted when you ran it: run it again after restoring the photo.

#### Backups

`myfamily backup PATH` writes the whole instance to one zip file at `PATH`, with the same
`DATABASE_URL` / `SQLITE_PATH` / `MEDIA_DIR` as the server, on SQLite or PostgreSQL. The server keeps running
while it is written: the backup reads one consistent snapshot of the database and changes
nothing. It never overwrites an existing file. It refuses while `myfamily rebuild` runs, and
refuses a database it could not copy whole, naming the fix: one whose read model holds values
the event log lacks (coordinates, EXIDs, brick walls or snapshots an older release kept only
there) or predates the read model's version stamp, which needs `myfamily rebuild` first; one whose
tables an older release last shaped, which needs this release's `myfamily serve` started once; or
one a newer release migrated, which needs that release. Unless uploads are left out (below), it also
refuses when they are stored as files and `MEDIA_DIR` is unset or has no `files/`. A single file missing from `MEDIA_DIR` does not
stop it: the backup is made without that file, and says how many are missing. The owner can download the same
file from the Settings page (`GET /api/v1/backup`), which first asks the server whether it can
(`GET /api/v1/backup/check`), shows each of these refusals with its fix (a 409 response; the
codes are in the API spec) or how many media files are not there, and otherwise streams the archive straight to disk. A failure
while the archive is written, such as a full temp disk, comes after that check, so it shows as a
failed download in the browser rather than on the page.

**Leaving uploads out.** To take small, quick backups, the owner can turn off "Include uploaded files
in backups" on the Settings page (`PUT /api/v1/settings/backup`, `{"include_media": false}`). It is on
by default, and `myfamily backup` and the Settings download both follow it. When it is off, a backup
lacks every upload stored in `MEDIA_DIR`, so **that directory needs a backup of its own**: copy it
after making the backup, so that the copy holds every file the backup refers to. Uploads stored in
the database are in every backup. `backup`, `verify-backup` and `restore` each say when an archive was
made without uploads. The "Download a backup first" button beside Empty tree always includes them
(`GET /api/v1/backup?full=true`), since emptying the tree deletes the files.

The archive holds the event log, the media files (in the log, or beside it when they are stored in
`MEDIA_DIR` and not left out as above), and the accounts and settings
that live outside it: users with their password hashes, tree memberships, site, tree and account
settings, the auth audit log and the API tokens' hashes. It leaves out the read model, which is
rebuilt from the log, and sessions, pending invites and password-reset links. A `manifest.json`
records the event count, the last log position and a SHA-256 for every other entry; the layout
is in [ADR-010](./docs/adr/010-backup-archive-format.md). An archive with media files beside the log
is format 2, which releases before `MEDIA_DIR` refuse; any other is format 1.

`myfamily verify-backup PATH` checks a backup without a database: it exits 0 if the archive is
complete and intact, and otherwise non-zero with a message naming the damaged entry. It checks each
media file against its SHA-256, and reports how many the archive lacks.

The archive is not encrypted. It holds the whole tree, living people and private records
included, and every account's password hash, so store it as carefully as the database itself.

#### Restoring

`myfamily restore PATH` turns a backup archive back into a working instance:

1. Stop every server on the target database. Restore refuses while one runs, as `rebuild` does.
2. Point `DATABASE_URL` or `SQLITE_PATH` at an empty database: a new SQLite path (the file is
   created) or a new PostgreSQL database (`CREATE DATABASE myfamily_restored`). If the backup's
   uploads were stored in a `MEDIA_DIR`, also point `MEDIA_DIR` at an empty directory for them. If the
   backup was made without uploads, point it at a copy of the media directory instead.
3. Run `myfamily restore backup.zip`. It verifies the archive first, as `verify-backup` does,
   loads the event log (every position kept) and the accounts and settings in one transaction,
   then replays the log into the read model, as `myfamily rebuild` does, and reports the
   database it restored into and the event count and last log position, which match the
   archive's. It also says how many media files the tree refers to that `MEDIA_DIR` lacks; their items
   are still listed, and show again once the files are back under `files/`. Check the database is the one you meant: with neither variable set, restore uses
   `./myfamily.db`.
4. Start `myfamily serve` on the same database, with the same `MEDIA_DIR`.

Restore refuses, and leaves the database as it was, when the archive is damaged or from a newer
release, when its log refers to files and `MEDIA_DIR` is not set, when a server holds the database, and when the database already holds events,
accounts or settings: it never merges a backup into an instance that has data. So a database
that has completed setup (it holds the owner's account) or holds any tree data is refused, but one
a server has only started on, with nothing set up or entered, is still empty. An archive from an
older release restores into a newer one. If the replay in step 3 fails, the log is already
restored, so a second `restore` refuses; fix the cause and run `myfamily rebuild`, which finishes
it.

After a restore every account keeps its password and API tokens keep working, but nobody is signed
in, and pending invites and password-reset links are gone and must be issued again.

**Moving between SQLite and PostgreSQL.** The archive is the same on both, so a backup taken from
one restores into the other. To move a SQLite instance to PostgreSQL, run
`SQLITE_PATH=myfamily.db myfamily backup move.zip`, then
`DATABASE_URL=postgres://... myfamily restore move.zip` against an empty PostgreSQL database, and
start the server with that `DATABASE_URL`. The reverse works the same way. Times keep
microseconds on PostgreSQL, so a time SQLite stored to the nanosecond is rounded on the way.

#### Emptying the tree

To start over from a fresh GEDCOM import, the owner can empty the tree from the Settings page
(`POST /api/v1/tree/empty`, with `{"confirm": "empty tree"}`). It removes every person, family,
source, citation, note, media file, place, research branch and snapshot, the history of every
change and the GEDCOM import reports, and keeps the accounts, sessions, API tokens and settings. The auth audit log records who
emptied it and how much the tree held. It cannot be undone, so download a backup first, with the
button beside it or `GET /api/v1/backup?full=true`: while uploads are [left out of backups](#backups),
`myfamily backup` and the other download lack the files this deletes. If a change
such as an import, or a backup of a tree with files in `MEDIA_DIR`, is still running, it waits for
it briefly, then refuses with `tree_busy`. It also deletes every file My Family stored under `files/`
and `tmp/` in `MEDIA_DIR`, and says how many it could not delete.

#### Import log

Each GEDCOM import writes these lines to the server log, all with `import`, the ID that
`GET /api/v1/gedcom/imports/{id}` reports it by:

| Message | Level | Fields |
|---------|-------|--------|
| `GEDCOM import storing` | INFO | `by` (user ID; all zeros in open mode), `client_ip`, `file`, `size` (bytes), `gedcom_version`, `records` (to store) |
| `GEDCOM import error` | WARN | `n` (its place in the result's `errors`), `xrefs` |
| `GEDCOM import warning` | INFO | `n` (its place in the result's `warnings`), `xrefs` |
| `GEDCOM import ended` | INFO when completed, else WARN | `by`, `client_ip`, `duration`, `outcome`, then by outcome: `completed` adds the count of each record type stored (`persons`, `families`, `sources`, `citations`, `repositories`, `events`, `attributes`, `notes`, `submitters`, `associations`, `lds_ordinances`, `media`) and the number of `warnings` and `errors`; `incomplete` (stopped by a shutdown, or by a panic partway) and `failed` (any other error, such as a refused file) add how far it got (`phase`, and `done` of `total` as its progress last reported them); an import stopped by a shutdown also adds its `error`, which counts the records it had stored, none of which is kept |

A file refused before it is stored logs no `storing` line; its `ended` line still says who sent it. Every warning and error of a completed
import is logged, by default: none is left behind an "…and N more". The lines carry no name, date
or note text from the tree: a warning or error is logged by the record xrefs it names (`xrefs`,
leaving out any it quotes), and the reason a `failed` or panicked import ended is left out. Their
text is in the import's report, which `GET /api/v1/gedcom/imports/{id}` returns after the import,
a restart included.

#### Repairing the read model

The read model is derived from the event log. If projecting an event fails after it was saved,
the request still succeeds, the failure is logged, and every later `serve` start warns that the
read model is out of sync. To repair it, stop the server, back up the database, and run
`myfamily rebuild` with the same `DATABASE_URL` / `SQLITE_PATH`. It drops and re-creates the
read-model tables and replays the whole event log into them.
The rebuild refuses to start while a server is running against the same database, and the
server refuses to start while a rebuild is running; on SQLite the lock is a `.lock` file next to
the database file, and on PostgreSQL a session advisory lock, so `DATABASE_URL` must not go
through PgBouncer in transaction or statement pooling mode. If the rebuild is interrupted, `serve` keeps warning; run `myfamily rebuild`
again. Brick walls set by a version from before they were kept in the event log are logged by
the first rebuild before its reset, so it keeps them. GEDCOM place
coordinates and external IDs are in the log only for files imported by a version that has
`myfamily rebuild`. For entities imported by an earlier version, the first rebuild logs them
before its reset, so it keeps them, and later rebuilds replay them from the log. Snapshots created by a version
from before they were kept in the event log are logged by the first rebuild too.

The rebuild is also how a new version changes the read model's schema. The database records the
read-model schema version, and when it does not match the version the binary needs, `serve`
refuses to start and asks for `myfamily rebuild`; it never rebuilds on its own. A database
created by a version from before this check has no recorded version, so the first `serve` of a
newer version asks for one rebuild.

#### Upgrading

The tables a rebuild does not re-create (the event log, accounts and settings) change shape
through numbered migrations. The database records the last one applied, and `serve`, `rebuild`,
`move-media`, `regenerate-thumbnails` and `user` apply any newer ones at startup, logging each by name. A migration that fails changes
nothing and stops startup with an error naming it. A database written by a newer release is
refused with a message naming both versions; there is no downgrade, so restore the backup taken
before the upgrade or run the newer release.

To upgrade: stop every server using the database, back it up with the old release still
installed, then start the new one.

## API Endpoints

- `GET /api/v1/persons` - List persons
- `POST /api/v1/persons` - Create person
- `GET /api/v1/persons/{id}` - Get person
- `PUT /api/v1/persons/{id}` - Update person
- `DELETE /api/v1/persons/{id}` - Delete person
- `GET /api/v1/families` - List families
- `POST /api/v1/families` - Create family
- `GET /api/v1/families/{id}` - Get family
- `PUT /api/v1/families/{id}` - Update family
- `DELETE /api/v1/families/{id}` - Delete family
- `POST /api/v1/families/{id}/children` - Add child to family
- `DELETE /api/v1/families/{id}/children/{personId}` - Remove child
- `GET /api/v1/pedigree/{id}` - Get pedigree chart data
- `GET /api/v1/settings/home-person` / `PUT` / `DELETE` - Get, set or clear the signed-in account's home person, or the site's in open mode (always the mainline)
- `GET /api/v1/history` - Global change history of the mainline
- `GET /api/v1/{persons,families,sources}/{id}/history` - Change history of one record
- `GET /api/v1/{persons,families,sources,citations,media}/{id}/restore-points` - List the versions a record can be rolled back to
- `POST /api/v1/{persons,families,sources,citations,media}/{id}/rollback` - Roll a record back to an earlier version (mainline only)
- `GET /api/v1/snapshots` / `POST /api/v1/snapshots` - List or create research snapshots (tags)
- `GET /api/v1/snapshots/{id}` / `DELETE /api/v1/snapshots/{id}` - Get or delete a snapshot
- `GET /api/v1/snapshots/{id1}/compare/{id2}` - Changes between two snapshots
- `GET /api/v1/snapshots/{id}/compare-current` - Changes since a snapshot
- `GET /api/v1/branches` - List research branches
- `POST /api/v1/branches` - Create a research branch, optionally with its research question, subjects and outcome
- `GET /api/v1/branches/{id}` - Get a branch with its research record
- `PATCH /api/v1/branches/{id}` - Edit a branch's description and research record
- `POST /api/v1/branches/{id}/close` - Close a branch without merging, recording its outcome and why; its events are retained
- `DELETE /api/v1/branches/{id}` - Close (archive) a branch without recording why; its events are retained
- `GET /api/v1/branches/{id}/research` - A branch's research logs, evidence analyses and proof summaries, rebuilt from its events (works on a closed branch)
- `POST /api/v1/branches/{id}/research-logs/promote` - Copy a closed branch's research logs to the mainline
- `GET /api/v1/branches/{id}/drift` - How far the mainline has moved under a branch
- `GET /api/v1/branches/{id}/compare` - Compare a branch against the mainline, with the conflict verdict
- `GET /api/v1/branches/{id}/evidence-coverage` - Facts a branch changed without documenting them
- `GET /api/v1/branches/{id}/health` - Validation issues, quality issues and duplicates a branch introduces
- `POST /api/v1/branches/{id}/merge/precheck` - List what would block a merge, writing nothing
- `POST /api/v1/branches/{id}/merge` - Merge a branch into the mainline
- `POST /api/v1/branches/{id}/merge/resume` - Finish a merge whose replay onto the mainline was interrupted
- `POST /api/v1/branches/{id}/merge/revert/precheck` - List what undoing a merge would do to each record, the later edits that need a decision and what would block it, writing nothing
- `POST /api/v1/branches/{id}/merge/revert` - Undo a merge: records it created are deleted, those it deleted come back, and edited ones get their earlier values. All of it or none is written, the history is kept, and a merge that combined two people is refused
- Most genealogy reads and writes (people, families, sources, citations, notes, media, associations, evidence, search, browse, map, charts, reports, snapshots and person merges) accept an optional `?branch={id}` scope; omit it for the mainline. `openapi.yaml` marks exactly which operations take it
- `GET /api/v1/map/locations` - Get geographic locations for map. A place's coordinates come from a GEDCOM import (`MAP`/`LATI`/`LONG`) or from the `birth_place_`, `death_place_` and `marriage_place_latitude`/`_longitude` fields of a person or family create or update, in GEDCOM form (`N42.3601`, `W71.0589`): a pair is given together and needs a place name; on update, left out keeps it and `null` clears it, and an update that clears the place name (`null` or `""`) clears its pair too. A person merge that takes a birth or death place from the merged person takes that person's pair with it, even an empty one. Each pair has an origin, returned as `birth_place_coordinates_origin` and the like: `imported`, `manual`, `copied` or `geocoded` (with a `provider` and a `precision` of `full` or `partial`). A write may state it beside a pair; a pair written without one is `manual`, and every pair stored before origins were recorded reads as `imported`. Each map location lists the distinct `origins` of the pairs it groups
- `PUT /api/v1/places/{id}` - Set or clear a place's display name and coordinate pair (with its origin), once for every record there (`version` from `GET /api/v1/places/{id}`, 0 before any fact is set). A record is mapped at its own pair when both halves are set, otherwise at its place's pair; person, family, life event and attribute reads keep their own pair and add the resolved place (`birth_place_resolved`, `place_resolved` and the like) beside it. Map locations group by place, event type and pair and carry the `place_id`. Place facts are mainline-only and every branch reads them
- `GET /api/v1/places/unmapped` - The places with records (births, deaths, marriages, life events, attributes) that have no coordinates of their own or on their place, most such records first, each with the distinct pairs other records at the same place carry as `suggestions`, and the place's `version` for setting its pair with `PUT /places/{id}`. Records are at one place when their texts share a place matching key or an alias joins them. Branch-scoped; it writes nothing
- `PUT /api/v1/places/{id}/alias` - Join a place to another as its alias (`{"target_id": ..., "version": ...}`), so every record under either spelling belongs to the target; `DELETE /api/v1/places/{id}/alias?version=N` separates them. No record's text changes. The place list shows the target with the absorbed places under `aliases`; a `GET` of an absorbed place returns its own facts and `resolves_to`. The Join places screen (`/places/join`) does this for editors
- `GET /api/v1/places/suggestions` - Pairs of places that may be one place: keys equal once accents are removed, compatibility characters normalized and inner spaces collapsed, with the reasons and the records the two count together, most first. Editor only; nothing is joined. Accept one with `PUT /places/{id}/alias`, or dismiss it for good with `POST /api/v1/places/{id}/dismissals` (`{"other_id": ...}`). The Join places screen lists them
- `GET /api/v1/geocode?q=...` - Look up candidate coordinates for a place name at the geocoder, when `GEOCODER_ENABLED` is set (editor role): at most 5, each with a `display_name`, decimal-degree `latitude` and `longitude`, the `query` that matched, and the `provider` and the `attribution` its data license requires. No match is 200 with no `items`; 409 `geocoder_disabled` when it is off, 502 `geocoder_error` when the provider fails and 504 `geocoder_timeout` when the lookup queue is busy or the provider does not answer in time. A name is not sent again while its answer is kept (90 days, in the database) and requests are spaced a second apart; nothing in the tree is written. `GET /api/v1/config` reports `geocoder_enabled`
- `GET /api/v1/search?q=...` - Search persons
- `POST /api/v1/gedcom/imports` - Start a GEDCOM import: the upload is read in full, and the answer (202) is the running import, with its `id`. The import runs on the server, not on the request, so the client may disconnect and come back ([#2120](https://github.com/cacack/my-family/issues/2120)). One import runs at a time; another is refused with 409 `import_running`, naming the running import's file. A server shutdown stops a running import, which is then reported `failed` with `import_incomplete`, as is one a server that stopped unexpectedly left running, or one the database could not store. An import stores its records in one transaction ([ADR-018](./docs/adr/018-gedcom-import-write-batching.md)), so an import that is stopped or fails leaves the tree as it was: there is nothing to clean up before importing again. A record that fails on its own is left out and listed in the result's `errors`, and the others are stored. While an import stores its records, the tree can be read as it was before the import, and a change to the tree is refused with 409 `import_running`; on PostgreSQL, signing in and account changes are not refused. On SQLite, which has one write lock, signing out and the auth audit log are written once the import ends, and signing in and other account changes are refused with 409 `import_running` ([#2196](https://github.com/cacack/my-family/issues/2196)).
- `GET /api/v1/gedcom/imports/{id}`, `GET /api/v1/gedcom/imports/latest` - An import, or the one started last (404 when none has run): its `state` (`running`, `completed` or `failed`), and while it runs its `progress`: the `phase` (`reading` the file, `storing` its records, `checking` what it kept) with `done` of `total` bytes or records, the `steps` (reading, each record type the file holds, the check) with their state and counts, a `percent` of records stored that stays under 100 until the import ends and is absent during the check, the `failures` so far with the `last_failure`, and `storing_seconds_remaining`, an estimate of the time left to store the records, weighted by how long each record type takes to store, once a tenth of that work is done over at least ten seconds. A completed import carries the `result` `POST /gedcom/import` answers with, a failed one its `error`. The import page shows the import started last, so it reports one that is running or that ended while the page was closed. The reports of the last 10 imports are kept, as their warnings can quote the file; Empty tree removes them all
- `POST /api/v1/gedcom/import` - Import a GEDCOM file and wait for the result. It starts the import as `POST /gedcom/imports` does, so a client that disconnects does not stop it, and refuses with 409 `import_running` while another runs. Of several `BIRT`, `DEAT` or `MARR` blocks, the person or family record takes the first one with a date or a place (a name or coordinates) that is not negated or bare, so an undated one with a place comes before a later dated one (with none of those, the first that is not bare); every other one that is not bare is kept as a life event with its date, place, notes and citations. A family with only bare `MARR` blocks (`1 MARR Y`) is still recorded as a marriage. A family event (`MARR`, `DIV`, `ENGA` and the like) that a program such as Ancestry writes on a person is moved to the person's family: into the family's event when both describe the same one, adding what it lacked, or else as an event of its own. With several families it goes to the only one that already has that event with its date or place or, when none has, the only one whose other spouse's record has it; when no single family can be told, it is left out and a warning gives its date and place. An `AGE` under it is also named in a warning, since the family's event has no age for one spouse. Files imported by an earlier version keep such events as generic events on the person until imported again into an empty tree. A `SOUR` directly under a person or family record is kept as a citation of the person or family as a whole (`fact_type` `person_general` or `family_general`) and written back there; one the import makes no citation of, such as one under `SEX` or a custom event tag, one that names no source in the file, or one that describes its source instead of pointing to a record, is named in a warning with its record and tag. Files imported by an earlier version need importing again into an empty tree to gain the citations it left out. A person's or family's `REFN`s (with their `TYPE`) and `UID`s are kept, returned as `reference_numbers` and `uids` on the person and family, and written back on export. Their `CHAN` change date is not kept: the app's own change history replaces it, starting at the import, and the import warns with a count of the records that had one. Several `NOTE`s on a person, name, event, family or source stay separate notes, in file order: the API returns them as `note_items` (and a marriage's as `marriage_note_items`) beside `notes`, which joins them with a blank line, and export writes each back as a `NOTE` of its own. Saving `notes` unchanged keeps them apart; editing it makes it one note. A pointer to a shared note is kept as its xref (`@N1@`), and import puts another `@` in front of a line of note text that looks like one (`@@N1@`), which GEDCOM export takes off again and CSV and JSON export keep; a file imported by an earlier version needs importing again into an empty tree to gain it. Two people in the file who may be the same person are named in a `POTENTIAL_DUPLICATE` warning, and both are imported. At most the 50 likeliest pairs are named, and one more warning counts the rest. The check uses the quality page's settings, shared spouses and children included, but reads the file as written, so the two can differ: for example, spouses and children count here only when the person's own record links the family (`FAMS`). The result's `not_kept` lists, by tag path, the lines an export of what was stored does not write back; for a file of more than 10,000 records, or when counting fails, it is left out, and the first warning says the lines were not counted. When the result has `errors`, an empty `not_kept` does not mean every line was kept, and the import page does not say so.
- `GET /api/v1/gedcom/export` - Export as GEDCOM (optional `?version=5.5|5.5.1|7.0`; defaults to 5.5, auto-upgraded to 7.0 when the data uses 7.0-only features). When exporting 7.0 external identifiers (EXID) down to 5.5/5.5.1, a FamilySearch ARK identifier on a person is preserved as the `_FSFTID` vendor tag; other external IDs have no 5.5.x equivalent and are reported as data loss. A person with more than one FamilySearch identifier, as after a merge, makes the default export 7.0, because a re-import of 5.5.x keeps only one. Place coordinates are written as standard `MAP`/`LATI`/`LONG`; their origin is left out (no extension tag), so a re-imported pair reads as `imported`. The JSON export keeps it. A record with no pair of its own is exported with its place's pair, and each `PLAC` carries the `FORM` and EXIDs its place took from an import; place EXIDs make the default export 7.0, and a 5.5 export leaves them out. Extension structures the app has no field for (such as Ancestry's `_WLNK`, `_WWW` and `_FREL`) on a person or family record, an event or attribute, a source citation and its `DATA`, and a `CHIL` are kept on import and written back in place ([ADR-013](docs/adr/013-gedcom-extension-structures.md)). A 7.0 export declares each extension tag it writes in `HEAD.SCHMA`, with the URI the imported file's `SCHMA` gave it or a documented default; 5.5 and 5.5.1 exports have no `SCHMA`. A 7.0 export writes a date held in a form only GEDCOM 5.5 has in its 7.0 form: `44 BC` as `44 BCE`, `@#DJULIAN@ 1700` as `JULIAN 1700`, and the text of an interpreted date or date phrase as a `PHRASE`. A dual year such as `11 FEB 1731/32` becomes `11 FEB 1732` with the original text as its `PHRASE`, so a re-import reads it as an interpreted date; 5.5 and 5.5.1 exports keep the date as written. Historical events (user-entered ones and hidden marks on bundled ones) have no place in GEDCOM and are never exported ([ADR-012](docs/adr/012-historical-events.md)); a native backup or `GET /api/v1/export/tree` keeps them.
- `GET /api/v1/gedcom/export/preview` - Preview an export conversion (optional `?version=`); reports data loss, and the historical events left out as `historicalEventsNotExported`, without producing a file
- `GET /api/v1/export/tree` - Export complete tree as JSON, with each coordinate pair's origin (`birth_place_origin`, `marriage_place_origin`, and `place_origin` on life events and attributes)
- `GET /api/v1/export/{persons,families,sources,citations,events,attributes}` - Export one entity type as JSON (default) or CSV (`?format=csv`); for CSV, `?fields=id,given_name,...` picks the columns. Unknown formats or fields return 400. CSV cells beginning with `=`, `+`, `-`, `@`, tab or carriage return are prefixed with `'` so spreadsheets show them as text rather than evaluating a formula
- `GET /api/v1/about` - The running release, shaped by who asks: nothing for a visitor, the `version` for any signed-in account, and for the owner (everyone, in open mode) a `build` block with the `commit`, `build_date`, `database` (`postgresql`, `sqlite` or `memory`) and the `update` check's `state` (`off`, `up_to_date`, `available` with the `latest_version` and its `url`, or `failed`) and `checked_at`. See `UPDATE_CHECK_ENABLED`
- `GET /api/v1/backup` - Download a backup archive of the whole instance (owner only; see [Backups](#backups)). `?full=true` includes uploads whatever the backup setting
- `GET`/`PUT /api/v1/settings/backup` - Whether backups include uploads stored in `MEDIA_DIR` (`include_media`, owner only)
- `GET /api/v1/backup/check` - Check that a backup can be made, without writing one: 200 with how many media files it would lack (`missing_media_files`), or the 409 refusal the download would give (owner only). Takes `full` as the download does

API documentation: http://localhost:8080/api/v1/docs

## Development

```bash
# Run tests
go test ./...

# Run frontend tests
cd web && npm test

# Format code
go fmt ./...

# Static analysis
go vet ./...
```

## Documentation

- [ETHOS.md](./docs/ETHOS.md) - Project vision and guiding principles
- [ROADMAP.md](./docs/ROADMAP.md) - Phased feature plan and success factors
- [CONVENTIONS.md](./docs/CONVENTIONS.md) - Code patterns and standards
- [DESIGN.md](./docs/DESIGN.md) - UI design guide and UX review checklist
- [ANCESTRY-FIDELITY.md](./docs/ANCESTRY-FIDELITY.md) - What an import of an Ancestry GEDCOM file keeps and drops
- [Architecture Decisions](./docs/adr/) - Key technical decisions with rationale
- [FEATURES.md](./FEATURES.md) - Complete feature list
- [CONTRIBUTING.md](./CONTRIBUTING.md) - Development workflow and code standards

## License

AGPL-3.0
