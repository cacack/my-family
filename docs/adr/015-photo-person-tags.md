# ADR-015: People in Photos — a Tag Record per Box, in Pixels, Written as GEDCOM `CROP` Links

**Status:** Accepted
**Date:** 2026-12-12
**Decision Makers:** Project maintainer
**Related Features:** [#1843](https://github.com/cacack/my-family/issues/1843) (this decision),
[#1844](https://github.com/cacack/my-family/issues/1844) (storage and API),
[#1845](https://github.com/cacack/my-family/issues/1845) (drawing boxes),
[#1846](https://github.com/cacack/my-family/issues/1846) (showing tags),
[#1847](https://github.com/cacack/my-family/issues/1847) (GEDCOM round trip),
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
  to the survivor (`PersonMerged.TransferredMediaIDs`).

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

#### Option 2A: Pixels of the original image, integers (chosen)

**Pros:**
- The same units as GEDCOM `CROP` and as the existing media crop: import and export copy numbers.
- Needs no image size, which an imported item usually lacks.

**Cons:**
- Replacing the file with a different-sized image leaves boxes in the old image's pixels.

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
| `media_id` | The photo. Required; the item's MIME type must be `image/*` |
| `person_id` | The person in the box. Optional: none is an unknown face |
| `left`, `top` | Top-left corner of the box, pixels of the original image, at least 0 |
| `width`, `height` | Size of the box in pixels, greater than 0; none means to the image's right or bottom edge, as GEDCOM `CROP` and the media crop already allow |
| `version` | Optimistic concurrency, per tag |

The command checks that the person exists (a 4xx otherwise) and, when the app holds the file's
bytes, that the box lies inside the image (read with `image.DecodeConfig`, a 4xx otherwise). For a
path-only item it checks only the rules in the table. One person may have more than one tag in a
photo; nothing merges them. The browser converts to screen coordinates with the image's natural
size, so the window size and zoom never change a stored box (#1845).

### 2. Deletes, merges, branches and privacy

- **Photo deleted** (or removed with its owner): its tags are deleted in the projection, writing
  nothing to the tags' streams, as an owner delete removes its media.
- **Person deleted:** their tags are kept as unknown faces: the projection clears `person_id`.
  The box still marks a face that is in the photo.
- **People merged:** the merged person's tags move to the survivor. `PersonMerged` lists them
  (`TransferredTagIDs`, beside `TransferredMediaIDs`), so replay does not depend on the read
  model. A survivor tagged twice in one photo keeps both boxes.
- **Research branches** (ADR-005): tags are ordinary branch-overlaid rows. A tag made, moved or
  removed on a branch is seen on that branch only until the merge. A replayed tag naming a photo
  or person `main` no longer has is a merge blocker, like a media upload whose owner is gone
  (`BlockerMissingMediaOwner`), so the branch's work is never dropped silently.
- **Privacy** (ADR-008): a tag is shown exactly when its photo is shown (the photo's restriction
  and owner). A tag whose person the principal may not see (protected, or private) is shown as
  the placeholder: the box, the person's ID and `redacted`, with no name, as a chart shows a
  protected person in the slot it needs. A tag adds no restriction of its own. A person's list of
  tagged photos follows `listPersonMedia`: empty for a protected person, private photos dropped.

### 3. GEDCOM

**Export, 7.0.** The photo's `OBJE` record and its owner's link are written as today. Each tag
with a person adds a link from that person's record to the photo's record carrying the tag's box
as `CROP` (`LEFT`, `TOP`, and `WIDTH` and `HEIGHT` when set), after any link that person already
has to it, so a photo's owner can also be tagged in it. The link sits on the person's record, so
it is written only when that record is. A tag adds a `CROP`, so an export with tags defaults to
7.0, as an export with a media crop does.

**Export, 5.5.1** (an explicit choice): the tag links are written without `CROP`, so the photo
still appears on each tagged person, and the export report says how many boxes were left out.

**Unknown faces** have no GEDCOM form and are left out of every export, counted in the report.

**Import, 7.0.** For each `OBJE` record:

1. When the record is linked more than once in the file (counting every link), each link from a
   person record that carries a `CROP` becomes a tag: that person, the `CROP` as the box.
2. The other links make items as today: one per owner, grouped when several (#1435), with their
   places (#1973).
3. When every link became a tag in step 1, the first of them in file order also makes the item,
   owned by that person, with no crop.
4. The tags attach to the first item the record made, in file order.

A record linked once keeps its `CROP` as the item's crop (#1584). A 5.5.1 file has no `CROP`, so
it imports as today.

**Round trip.** Export, re-import and export again give the same records, links and crops for any
photo whose item has no crop of its own. An item that has both its own crop and tags (a cropped
portrait tagged later) comes back with that crop as its owner's tag; the second round
trip is then stable. Groups imported before this change are exported as before and come back as
one item with tags, which is how existing trees convert.

## What this means for the milestone's cards

- **#1844 (storage and API):** follows §1 and §2. Add `TransferredTagIDs` to `PersonMerged`; the
  tag-name privacy check uses the placeholder, not omission; a branch replay naming a missing
  photo or person is a blocker.
- **#1845 (drawing):** boxes are saved in the original image's pixels, converted with the natural
  size; a box may be saved with no person ("Leave unknown").
- **#1846 (showing):** a hidden person's box shows the placeholder with no name; the face crop on
  the person page uses the box with the image's natural size.
- **#1847 (GEDCOM):** follows §3, including the 5.5.1 links without `CROP` and the report counts
  for left-out boxes and unknown faces; the round-trip test uses photos with no item crop, and a
  separate test pins the crop-plus-tags case.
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
- Mitigation: the delete confirmation should name the tags it removes; changing a photo's owner is
  a follow-up.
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
