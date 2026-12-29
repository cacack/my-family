# ADR-015: People in Photos — a Tag Record per Box, in Pixels, Written as GEDCOM `CROP` Links

**Status:** Accepted
**Date:** 2026-12-12
**Decision Makers:** Project maintainer
**Related Features:** [#1843](https://github.com/cacack/my-family/issues/1843) (this decision),
[#1844](https://github.com/cacack/my-family/issues/1844) (storage and API),
[#1845](https://github.com/cacack/my-family/issues/1845) (drawing boxes),
[#1846](https://github.com/cacack/my-family/issues/1846) (showing tags),
[#1847](https://github.com/cacack/my-family/issues/1847) (GEDCOM round trip),
[#2025](https://github.com/cacack/my-family/issues/2025) (one linking record keeps its crop),
milestone People in Photos

## Context

The owner wants to mark the people in a group photo: draw a box on each face and link it to a
person. Nothing in the app records that today.

- **A media item has one owner and one crop.** `domain.Media` names one `EntityType` and
  `EntityID` (a person, family or source) and one optional crop (`CropLeft`, `CropTop`,
  `CropWidth`, `CropHeight`, integers), set by a GEDCOM import from the owner's link (#1584) or
  by a media update. Nothing links several people to regions of one photo.
- **Shared GEDCOM records become grouped copies.** An import makes one media item per owner of an
  `OBJE` record linked from several records, each with its own link's crop, and ties the copies
  together with `MediaCreated.GroupID` (#1435). Export writes a group back as one `OBJE` record
  linked from each owner, each owner's crop on its link (`matchingGroupRecord`, `mediaCrop` in
  `internal/gedcom/exporter.go`, #1478). Marking one copy private marks them all, which needed
  the multi-stream append of [ADR-014](./014-multi-stream-append.md).
- **GEDCOM 7 already says "this person is in this part of this photo"**: an `OBJE` link from the
  person to the photo's record, with a `CROP` (`TOP`, `LEFT`, `HEIGHT`, `WIDTH`, in pixels of the
  image; `TOP` and `LEFT` default to 0, `HEIGHT` and `WIDTH` to the rest of the image). GEDCOM
  5.5.1 has no `CROP`. Other programs' exports use this shape.
- **The app often does not know an image's pixel size.** An imported item usually names a file
  path with no bytes, and no media row stores a width or height.
- **Visibility.** A media item is shown or hidden by its own restriction and its owner
  ([ADR-008](./008-privacy-model.md) §3). Branches overlay rows by `branch_id`
  ([ADR-005](./005-research-branch-data-model.md)). Deleting an owner removes its media in the
  projection without writing to the media stream; merging people moves the merged person's media
  to the survivor (`PersonMerged.TransferredMediaIDs`), except an item of a media group the
  survivor already has an item of, which is deleted instead unless it has a crop or media type of
  its own (#2044). The kept item takes the deleted one's places and its tags, one per person
  (#2048).

The mock for the milestone (`docs/mocks/people-in-photos.html`, #1930) shows boxes in fractions of
the image, a dashed box with no person, a living person's box with no name, and a GEDCOM export
of one `OBJE` record linked from each tagged person with that person's `CROP`.

## Decision Drivers

- **One photo is one record.** Its title, description, file and private mark are edited once.
- **"Photos of this person" and "people in this photo" are plain queries.**
- **GEDCOM fidelity.** Tags survive a 7.0 export and re-import, and tags from other programs come
  in as tags.
- **Unknown faces.** "Someone is here" is worth recording before anyone knows who.
- **Reuse the rules that exist** for branches, privacy, deletes and merges; no second way.

## Considered Options

### Sub-decision 1 — How a tag is stored

#### Option 1A: A tag record on one media item (chosen)

**Description:** A new entity, the tag: its own ID, the media item, an optional person, and a box.
Its own event stream (`MediaTagCreated`, `MediaTagUpdated`, `MediaTagDeleted`) and a `media_tags`
read-model table in both stores.

**Pros:**
- One copy of the photo and its bytes; editing the photo never fans out.
- A box with no person is just a tag with no person.
- Indexed by media and by person, both lists are one query.
- Its own stream: two branches tagging different faces in one photo do not conflict, and a tag
  edit does not bump the photo's version under someone editing its title.

**Cons:**
- A new entity across the seven layers (domain, events, commands, projection, read model, API,
  GEDCOM).
- GEDCOM import and export need a mapping between tags and `CROP` links (Decision §3).

#### Option 1B: One grouped media item per tagged person, reusing `GroupID` and the crop

**Description:** Tagging a person adds a copy of the photo owned by that person, in the photo's
group, with the box as the copy's crop.

**Pros:**
- No new entity. The GEDCOM round trip already works, and the photo shows on each person's page
  through the existing per-owner list.

**Cons:**
- Copies a media row per face, file bytes included (up to 10 MB each for an upload).
- Every photo edit (title, description, file, private mark) must fan out to every copy, as only
  the private mark does today, and each fan-out is a multi-stream command (ADR-014).
- No unknown faces: a copy needs an owner.
- Removing a tag deletes a media item and its history; the photo appears once per face in any
  list of all media.

#### Option 1C: Tag events on the photo's own stream

**Description:** As 1A, but `MediaTagAdded` and friends are events of the media stream.

**Cons:**
- Every tag edit bumps the photo's version, and two branches tagging different faces conflict on
  the photo's stream. Rejected in favor of 1A's own stream.

### Sub-decision 2 — The box's units

#### Option 2A: Pixels of the original image as displayed, integers (chosen)

**Pros:**
- The same units as GEDCOM `CROP` and as the existing media crop: import and export copy numbers.
- Needs no image size, which an imported item usually lacks.

**Cons:**
- Replacing the file with a different-sized image leaves boxes in the old image's pixels.

**The frame (#2024):** displayed pixels, after EXIF Orientation, rather than stored pixels. The
browser measures and draws only displayed pixels, GEDCOM 7 says only "pixels of the image" while
people see and tag the photo upright, and the server agrees by reading one header tag. Stored
pixels would need every browser view to undo the turn it applies.

#### Option 2B: Fractions of width and height

**Pros:**
- Survives a resized or replaced file; the screen math is one multiplication.

**Cons:**
- Converting to or from `CROP` needs the image's pixel size, which the app has only for items
  whose bytes it holds; an imported `CROP` on a path-only item could not be stored at all.

## Decision

We chose **Option 1A** (a tag record with its own stream) with **Option 2A** (pixels).

### 1. The tag

| Field | Meaning |
| --- | --- |
| `id` | The tag's ID and stream |
| `media_id` | The photo. Required; the item must be an image (below) |
| `person_id` | The person in the box. Optional: none is an unknown face |
| `left`, `top` | Top-left corner of the box, pixels of the original image as displayed (below), at least 0 |
| `width`, `height` | Size of the box in pixels, greater than 0; none means to the image's right or bottom edge, as GEDCOM `CROP` and the media crop already allow |
| `version` | Optimistic concurrency, per tag |

**An item is an image** when its MIME type is `image/*`, or its type is a bare image format as a
GEDCOM import stores `FORM` verbatim (`jpg`, `jpeg`, `png`, `gif`, `bmp`, `tif`, `tiff`, `webp`,
any case), or, with no type, its file path ends in one of those extensions. An item that shows a file of the media library
([ADR-020](./020-media-files-on-disk.md) §7) is judged by the type found from that file's content
instead (#2261), since a `FORM` may be anything (`photo`) and a path may end in `.jfif`. When the
library has no such file, or cannot tell its type, the item's own type decides. When it does not
answer in time, an item that is an image by its own type is taken for one, and the command refuses
any other with 503 `MEDIA_LIBRARY_TIMEOUT`, to be tried again. A copy whose media group stores the
file (#1868) is judged by that file. The command makes this check when it tags or marks the item.
Reads and the GEDCOM export do not look in the library again: an item that stores no file keeps its
mark and tags. Attaching a file that is not an image clears the mark on every item of the group, and
the export leaves out the group's tags.

The import does not look in the library either, as the files may not be there. It takes a record for
an image when it is one by the test above, or **may be one** (#2300): it names a file, and neither
its `FORM` nor its path's extension is a known format of something else (`pdf`, `mp3`, any MIME type
but `image/*`). `application/octet-stream` counts as no `FORM`. The export writes it for an item with
no `FORM` whose format is unknown, also when the host's MIME table maps the path's extension to a
type that is not an image's (#2317). So tags and the mark given to a photo for its library file survive a round trip. Tags
imported onto an item that only may be an image can be edited while the library shows it is one, and
without that a mark cleared there cannot be set again, by an edit or a rollback.

**The pixel frame** (#2024) is the image as displayed: its stored pixels turned and mirrored by the
EXIF Orientation of a JPEG or PNG, the frame a browser draws and reports in `naturalWidth` and
`naturalHeight`. For a phone portrait stored as a landscape JPEG with Orientation 6, the width is
the stored height. Tag boxes and media crops are in this frame everywhere: the browser's boxes,
face crops and crop editor, `media.ImageSize` and `MediaTag.FitsImage`, and GEDCOM `CROP`, whose
numbers are copied as they are. Stored originals are never rewritten. A TIFF, which
most browsers do not draw, is turned by its own Orientation tag, in `media.ImageSize` as in its
thumbnail (#2251). An image with no Orientation, or in another format, is measured as stored.

A PNG's Orientation is in its `eXIf` chunk (#2036). Chromium 160, Firefox 162 and WebKit 27.2 all
apply the first one before the image data and ignore one after it or one with a wrong checksum, and
so does the server. WebKit alone also applies an orientation found only in a PNG's text chunks (XMP,
or a "Raw profile type exif"). The server follows the other two, so a box drawn in WebKit on such a
PNG is in a turned frame, and the server may refuse it.

Boxes and crops made in the browser need no migration: the browser always drew and saved them in
displayed pixels, so they are already in this frame. A box sent straight to the API before #2024
was checked against stored pixels instead, so on a rotated JPEG it may not fit the displayed frame,
and the next update of that tag is refused until the box is corrected. The same goes for a box on a
TIFF with Orientation 5 to 8 saved before #2251, which was checked against its stored pixels. Thumbnails are made once,
at upload or attach, and kept in the event, so only thumbnails made from #2024 on are turned
upright by themselves. `myfamily regenerate-thumbnails` (#2029) does it for the photos uploaded
earlier: for each JPEG, PNG and TIFF on main with Orientation 5 to 8 it makes the thumbnail again from the
stored file and, when the one shown has its sides swapped, appends a `MediaThumbnailRegenerated` with the
new one. A square thumbnail's sides say nothing, so there the bytes are compared. The upload's event
and the stored file are not touched, a rebuild replays to the same thumbnail, and running it again
appends nothing, except that a release whose image code encodes a picture differently makes square
thumbnails again once. It is run by hand with the server stopped; no upgrade runs it. The event is
mainline-only, so a photo uploaded on a research branch that is still open is counted and left until
the branch is merged and the command runs again. A photo deleted before the run and restored after it
comes back with its old thumbnail, until the command runs again.

The command checks that the photo and the person exist (a 4xx otherwise) and, when the app holds
the file's bytes, that the box lies inside the image (`media.ImageSize`, in the frame above, a 4xx
otherwise): `left` and `top` are less than the image's width and height, and `left + width` and
`top + height` are at most those sizes when `width` or `height` is set. Either of `width` and
`height` may be set without the other. For a path-only item it checks only the rules in the
table. One person may have more than one tag in a
photo; nothing merges them. The browser converts to screen coordinates with the image's natural
size, so the window size and zoom never change a stored box (#1845).

### 2. Deletes, merges, branches and privacy

- **Photo deleted** (or removed with its owner): its tags are deleted in the projection, writing
  nothing to the tags' streams, as an owner delete removes its media.
- **Person deleted:** their tags are kept as unknown faces: the projection clears `person_id`.
  The box still marks a face that is in the photo. The exception is a photo the person owns: it
  is deleted with them, with every tag on it, as in the bullet above.
- **Replay:** a rebuild reads events in the store's global order, so it meets the deletes in the
  same order as the first run. A `MediaTagUpdated` or `MediaTagDeleted` whose tag row is gone (its
  photo was deleted) changes nothing, and clearing `person_id` for a deleted person is
  idempotent. On `main` the command refuses a tag event naming a missing photo or person, so such
  events arrive only through a branch merge, below.
- **People merged:** the merged person's tags move to the survivor, before the merged person is
  deleted. The projection moves the tags the read model has, as it moves the merged person's
  media; a replay rebuilds that read model in the same order, and a branch merge replay also
  moves a tag `main` added after the fork. `PersonMerged` does not list the tags: an earlier
  `TransferredTagIDs` field was written but never read, and moving only listed tags would leave
  such a `main` tag naming a deleted person (#2028). A survivor tagged twice in one photo keeps
  both boxes.
- **A merge's dropped item restored** (#2077): a rollback of the item a person merge dropped
  (`MediaDeleted` with reason `person merge`) to a version before the drop restores it, on `main`
  only. The item comes back as it stood before the drop (`MediaRestored`, no bytes: its group's
  item storing the file shows it), owned by the person the merge left (followed through later
  merges; refused with `ErrRestoreOwnerMissing` when that person is gone), with a place on the
  merged person's record moved to the survivor's, and with its group's current title, description
  and private mark (edits since the drop reached only the items left), then takes the target
  version's fields as any rollback does. It is refused with `ErrRestoreGroupGone` when no item of
  its group is left to hold the file. The owner and group are read from a replay of `main`'s log, and
  the append is refused when `main` has moved since (`ErrMainMoved`, ADR-019 §5); it also records the
  group again on the item storing the file, so a change to the group planned before the restore
  conflicts (#2081); the delete of that item's owner checks the item's version, as its cascade
  writes nothing to the item (ADR-014, #2047). The tags the drop removed come back as new tags on
  it, each person merged away named by their survivor and each person deleted since an unknown face; only tags made since the
  item's previous drop, so a second restore does not bring back those the first already did. The item the merge kept
  **keeps** the places and tags it took: the restore does not take them back, so a box can then
  show on both items. Taking them back was rejected: the kept item may have been edited since,
  and nothing records which of its places or tags came from the drop. Nor does the restored item
  take back its owner's profile photo mark, which the kept item may have taken. Any other deleted
  item is still refused (`ErrRollbackDeletedEntity`); one that went with its person, family or
  source comes back with it, its tags under their own ids (#1613, ADR-019 §2).
- **A branch merge that would lose a dropped item's places** (#2079): a person merge on a branch
  writes the drop (`MediaDeleted`, reason `person merge`) on the dropped item's stream and the
  carried places (`add_places`) on the kept item's, so a branch merge can split them. When the
  kept item's carry will not land on `main` (main deleted or edited that item since the fork and
  the conflict is resolved to `main`), the merge is refused with
  `BlockerDroppedMediaLosesPlaces` against the drop of each item of that group, naming the kept
  item. Its fix leaves the drop out, so the dropped item stays on `main` with its places, moved
  to the survivor with the merged person's other media. A resume whose drop an interrupted merge
  already put on `main` cannot leave it out, so there the blocker asks to resolve the kept item to
  the branch instead (`include_referenced`); a kept item `main` no longer has raises nothing, and
  the drop can then be restored (#2077). Keeping the dropped item without asking
  was rejected: it silently changes what the branch did. Carried tags need no rule of their own:
  a tag created on an item `main` will not have is already `BlockerMissingTagPhoto`. Every item
  a branch's person merge drops is one `main` made (#2080): a merge drops only an item
  of a media group, and only `main` puts an item in one (`LinkMedia` is main-only, an import
  writes `main`), so an item the branch uploads has no group and the merge moves it to the
  survivor instead. Outside a resume, a dropped item `main` no longer has is one `main` deleted
  itself, and raises nothing; on a resume the interrupted merge deleted it, and the landed-drop
  blocker above applies.
- **Research branches** (ADR-005): tags are ordinary branch-overlaid rows. A tag made, moved or
  removed on a branch is seen on that branch only until the merge. A replayed tag naming a photo
  or person `main` no longer has is a merge blocker, like a media upload whose owner is gone
  (`BlockerMissingMediaOwner`), so the branch's work is never dropped silently. This differs on
  purpose from a delete on `main`, which keeps the tag as an unknown face: there the person who
  deletes sees what goes, while a branch author named that person without knowing `main` dropped
  them. The blocker is resolved by re-pointing the tag on the branch, leaving it unknown, or
  deleting it.
- **Privacy** (ADR-008): a tag is shown exactly when its photo is shown (the photo's restriction
  and owner). A tag whose person is protected is shown as the placeholder: the box, the person's
  ID and `redacted`, with no name, as ADR-008 §3 shows a protected person (same ID) in a chart. A
  tag whose person is private is shown as an unknown face (the box, no `person_id`), since
  ADR-008 omits a private person everywhere but a chart or family slot. A tag adds no restriction
  of its own. A person's list of
  tagged photos follows `listPersonMedia`: empty for a protected person, private photos dropped.

### 3. GEDCOM

**Export, 7.0.** The photo's `OBJE` record and its owner's link are written as today. Each tag
with a person adds a link from that person's record to the photo's record carrying the tag's box
as `CROP` (`LEFT`, `TOP`, and `WIDTH` and `HEIGHT` when set), after any link that person already
has to it, so a photo's owner can also be tagged in it. A tag link is written only when both the
person's record and the photo's `OBJE` record are written under the export's privacy rules; a tag
left out for that reason is omitted, not placeholdered, and counted in the export report. A tag
adds a `CROP`, so an export with tags defaults to 7.0, as an export with a media crop does.

**Export, 5.5.1** (an explicit choice): the tag links are written without `CROP`, so the photo
still appears on each tagged person, and the export report says how many boxes were left out.

**Unknown faces** have no GEDCOM form and are left out of every export, counted in the report.

**Import, 7.0.** For each `OBJE` record:

1. When the record is linked more than once in the file (counting every link), each link from a
   person record that carries a `CROP` becomes a tag: that person, the `CROP` as the box. When
   every link comes from one record, its first link is never a tag: it makes the item with its
   `CROP` as the item's crop, as before tags (#1584, #1973), and only its later links with `CROP`
   become tags (#2025).
2. The other links make items as today: one per owner, grouped when several (#1435), with their
   places (#1973).
3. When every link became a tag in step 1, the first of them in file order also makes the item,
   owned by that person, with no crop.
4. The tags attach to the first item the record made, in file order.

"File order" is the order the links appear in the file. It decides the owner in step 3, and the
owner decides visibility and the delete cascade; this is accepted, since GEDCOM does not mark
which link owns a photo. A record that is not and may not be an image (§1) makes items as today and no
tags. A person's `_PRIM Y` marks are kept on one record: the first image, or with none the first that may be one.

| Links to one `OBJE` record | Result |
| --- | --- |
| One link, with or without `CROP` | One item, the `CROP` as its crop (#1584) |
| Several, none with `CROP` | Grouped items as today (#1435) |
| Several, some person links with `CROP` | Those links become tags; the rest make the items (step 2) |
| Several, every link a person link with `CROP` | All become tags; the first also makes the item, no crop (step 3) |
| A family or source link with `CROP` | Not a tag: it makes an item with that crop, as today |
| One person, several links with `CROP`, other records linking too | One tag per link |
| One person record only, the first link with or without `CROP` | One item from the first link, its `CROP` as the item's crop, every non-tag link a place; each later link with `CROP` a tag (#2025) |

A 5.5.1 file has no `CROP`, so it imports as today.

A link with `CROP` from a photo's only linking record is either the item's crop or a tag of its
owner, and GEDCOM does not say which. An export writes the item's crop on its first place's link
and tag links after the person's record-level links, and an import reads record-level links before
those under events and citations, so the first link read decides it. An owner's tag on
their own item whose first place is under an event or citation is therefore linked there, after
that place's link, so the first link carries no tag box; when that event or citation is not
written, both links go to the record, the place's first, and the tag is kept (#2030). The same holds
for each owner of a photo several records link: their tag goes after their own link, whichever item
of the group holds it, as step 4 gives every tag to the first item (#2034). So an owner tagged in their own uncropped photo
first placed under an event or citation round-trips, as do a cropped photo
first placed at record level and also under an event (#2025) and a photo with a record-level place
whose owner is tagged in it.

Where an item's places are in another order than an import would read its links in, as when its
first place is under an event or citation and its record also links it at record level, or under a
citation of the name or of the record itself (#2035), the export
numbers the item's links with an extension tag, `_LINK_ORDER 1` on the first place's link and so
on. An import reads a record's numbered links first, in that order, then the others in file order,
so the item keeps its first place, its crop and the order of its places (#2032). Tag links get no
number, and an item whose links are read in the order of its places gets none, so most files carry
no such tag. A program that drops extension tags loses the order: the file then imports as an
unnumbered one. A first place whose event or citation is not written gives its link, crop and all,
to the record in place of the record-level link the item already has there.

**Round trip.** For a 7.0 export, export, re-import and export again give the same records, links
and crops for any photo whose tags all name an exported person and that either has no crop of its
own or is linked by no record but its owner's (#2025). Unknown faces, tags
whose person is not exported (or was deleted, which makes the tag an unknown face), and boxes in a
5.5.1 export do not survive, and the export report counts them. A photo whose `FORM` or extension
wrongly names another format (`pdf`) is taken at its word by the import (§1), so
its tags and mark do not survive either, which the report does not count. An item that has both its own crop
and tags of other people (a cropped portrait tagged later) comes back with that crop as a tag on
its owner, and the item is owned by whichever tagged person comes first in the file, which may not
be the original owner; the second round trip is then stable. Groups
imported before this change are exported as before and come back as one item with tags, which is
how existing trees convert.

## What this means for the milestone's cards

- **#1844 (storage and API):** follows §1 and §2. One shared "is an image" test; a protected person's tag is the placeholder, a private person's an
  unknown face; tag events for a deleted photo are no-ops in the projection; a branch replay
  naming a missing photo or person is a blocker.
- **#1845 (drawing):** boxes are saved in the original image's pixels, converted with the natural
  size; a box may be saved with no person ("Leave unknown").
- **#1846 (showing):** a protected person's box shows the placeholder with no name, a private
  person's box shows as unknown; the face crop on the person page uses the box with the image's
  natural size.
- **#1847 (GEDCOM):** follows §3, including the 5.5.1 links without `CROP` and the report counts
  for left-out boxes, unknown faces and tags whose person or photo is not exported; each row of
  the import table is a test case, imported 5.5.1 photos (`FORM` `jpg`) take tags; the round-trip
  test uses photos with no item crop, and a separate test pins the crop-plus-tags case without
  asserting the owner.
- **#1871 (profile photo), #1924 (crop and rotate):** unchanged. A tag's box is a natural starting
  crop for #1924.

## Consequences

### Positive

- One photo, one record; tagging never copies bytes or fans out edits.
- Unknown faces, a person's tagged photos and a photo's people are simple rows and queries.
- Tags from other programs' 7.0 exports arrive as tags, and existing grouped copies convert on a
  re-import.

### Negative

- A new entity across seven layers and both stores.
- A photo depends on one owner: deleting that person deletes the photo and every tag on it.
  - Mitigation: the delete confirmation should name the tags it removes; changing a photo's owner
    is a follow-up.
- Boxes do not follow a file replaced by a different-sized image.
  - Mitigation: a follow-up can store the image's size when bytes are attached and rescale tags.
- Unknown faces and 5.5.1 boxes do not survive export; the export report says so.

### Neutral

- No rebuild: no event before this change carries tags.
- Automatic face detection stays out of scope.

## References

- [ADR-005](./005-research-branch-data-model.md) — branches, merge blockers
- [ADR-008](./008-privacy-model.md) — visibility, the placeholder
- [ADR-014](./014-multi-stream-append.md) — why fanning out edits across copies is costly
- #1435, #1478, #1584, #1973 — shared `OBJE` records, groups, link crops and places today
- #50 — the parked media ideas this was split from
- `docs/mocks/people-in-photos.html` — the milestone's mock
