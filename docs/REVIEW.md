# Review Checklist

Bug classes that reviews of this repo keep finding. The reviewer panel in the `deliver-milestone`
workflows checks every diff against this list. CodeRabbit finds `REVIEW.md` files by default but
applies each one only to files in its own directory, so it uses this list only for changes under
`docs/`. Anyone reviewing by hand, or with another tool, should check a diff against it too.

Each check names the PRs where CodeRabbit caught a case the local review missed. When it catches
another, add the check that would have caught it, or sharpen the closest one, in the same PR.
Project rules with their own home (commands, the three stores, E2E waits) stay in
[ARCHITECTURAL-INVARIANTS.md](./ARCHITECTURAL-INVARIANTS.md) and `.coderabbit.yaml`; this list is
for the bug classes that cut across them. A feature with a user interface also gets the
[UX review checklist](./DESIGN.md#ux-review-checklist), applied in a browser.

## Failure, retry and resume paths

- **Every step of a multi-step operation can fail.** For each step after the first, ask what the
  user or caller is left with when it fails: is the earlier work kept, undone, or reused on retry?
  A retry must not create a second person or family when the first attempt already made one.
  (#1919: a created person was not reused when attaching them failed; #1970: a failed local merge
  stayed on the integration branch.)
- **Partial success is not success.** Don't report or record a step as done when only part of it
  happened. (#1919: creating a family was treated as attaching the relative to it.) The part that
  was saved still counts: its cleanup runs on that path too. (#2215: a family saved without its
  child left the finished form in the Back trail.)
- **Resume and rerun keep earlier results.** Code or instructions that can run again after an
  interruption must recognize finished work and keep what it recorded. (#1970: resuming a delivery
  forgot already-landed issues and their review notes; #1995: an incremental CLI rerun dropped
  earlier findings.) A refusal on a resume must not suggest leaving out a stream that already
  landed; ask for the other side of the pair instead. (#2082: a resume's "main" resolution of a
  kept media item lost the places that a drop already on main had carried to it.)
- **A replacement reader keeps what the library did.** When own code replaces a library's decoder
  or reader for some inputs, compare the two on files that change state midway (a table defined
  again between scans), on headers that disagree with the content, and on input that ends early.
  (#2304: a reduced JPEG used the last quantization table for every scan, a GIF was scaled by its
  screen and not its frame, and a file cut short was remembered as having no thumbnail.)
- **A raw GEDCOM line is not its decoded value.** `Tag.Value` is the first line only, while the
  decoder's text has CONT and CONC lines folded in. When code matches the two, test a value that
  continues. (#2337: a continued note swapped places with a later NOTE pointer.)
- **Every state reaches an outcome.** Walk each branch of a gate or state machine, including the
  ones the author didn't plan for (a CI fix after approval, a rebase, a rate limit), and check that
  each one can finish or stop with a stated reason. (#1972: the merge gate could never pass after a
  CI fix pushed a commit CodeRabbit hadn't reviewed.)
- **A lost response is not a refusal.** When a request can start work that outlives it, a
  transport failure or a 5xx leaves the outcome unknown: look the work up before offering the same
  request again, or a retry runs it twice. (#2120: a lost start response let the same GEDCOM file
  be imported again while the first import ran.)

- **Finished is not succeeded.** When code or instructions wait on an external tool, check its exit
  status and the outcome fields it documents, not only that it stopped. (#1995: the CodeRabbit CLI can
  emit `complete` for a review that skipped files.)

## Concurrency

- **A check and the write it guards are one step, in the store.** A count, role or state read
  before a write can be stale by the time it writes, and an in-process mutex does not reach
  another server sharing the database. Put the check in the write's statement or transaction, or
  decide from the value being written. A command that skips a write as already done decides that
  from the event stream, not the read model, which lags a failed projection. (#2074: the API token
  limit was held only by a per-process mutex; demoting a member decided link revocation from a role
  read before the write; #2100: showing a bundled historical event read a projection that missed
  its hide, so the show appended nothing and a rebuild hid it again.) A result reported to the user
  counts as a check: when it is worked out from another stream, the append checks that stream's
  version too, with an entry that has no events. (#2291: a person merge's list of dropped child
  link values missed a link changed while it ran.) Two reads of one stream in a command join into
  one check on the older version, and a record that is gone since an earlier read in the command
  is read again before it is passed over. (#2304: a merge kept the newer of two versions; a delete
  took a copy a merge had just moved for one without an owner, and lost its file.)
- **A credential is issued only while the authority behind it still holds, checked in its
  insert.** When a revocation ends a session or role, a credential minted through that authority
  concurrently must be refused by the store or removed by the revocation, never land just after
  it. Check the issuing session (or role) in the insert's statement or transaction, serialized with
  the revocation. (#2076: an API token created through a session a password reset was ending
  survived the reset.)
- **`select` picks at random among ready cases.** When one case acquires work and another is
  `ctx.Done()`, both can be ready: check the context again once the work is acquired. (#2074: a
  cancelled password check could still run argon2id when a slot was free.)
- **A background job's end is published last.** Publish a job's terminal state only once it has
  saved its report and freed what it held (the running slot, the write gate), or a client that
  sees it end races the cleanup and is refused as busy. A job that closes the door at shutdown
  refuses new starts; one added during the wait is never waited for. A detached job keeps the
  starter's actor and its stop signal, and checks that signal between every unit of its work, not
  only the main loop. (#2120)

## Upgrades and replay

- **Existing data, not just new data.** When a rule, default or derived value changes, check rows
  written before the change: does an upgrade or replay recompute them, and do the docs say what
  happens to them? (#1922: people imported earlier kept the old living reference date; #2074: the
  new token limit's docs did not say what a user already over it must do; #2078: a death row an
  old import left as a life event has a record fact type, so a check keyed on the type alone
  took it for the person's record.)
- **A projection change bumps `ReadModelSchemaVersion`, even when the last bump is unreleased.** A
  database built from `main` in between already carries that version and is not told to rebuild.
  (#2291)
- **Replaying events gives the same result as the first run.** A projection change must hold when
  events replay in order, including merges and transfers. (#1922: a replayed merge cleared a
  transferred record-detail marker.)
- **A merge check that follows a person merge follows it both ways.** A replayed `PersonMerged`
  moves the merged person's records to the survivor, so a check of what a survivor's delete removes
  must include them, as a check of the merged person's records follows them to the survivor.
  On a resume, count the merges already on main too: the read-model repair redoes a landed merge
  whose projection failed, after the checks read the model. (#2046: a branch that merged A into B
  and deleted B stranded the linked copies of A's file, first on a merge, then on a resume.)
- **A change a branch merge can replay records what changed, not a copy of the result.** A
  merge replays the branch's events onto main as main stands, so an event holding the branch's
  whole list or record restores the branch's copy over main's own changes to it. (#2067: a life
  event delete stored the item's whole place list, so a merge brought back places main had moved
  or deleted.)
- **A write to another record is that record's event.** When a change implies a change to
  another record, the command (or merge) appends it on that record's stream, versioned like any
  edit; a projection that saves the other row itself leaves history without it, can overwrite a
  concurrent edit, and is skipped by a resume that finds its own row already done. (#2067: a
  life event delete's projection moved media rows, read capped at 10,000, with no event.)
- **A rollback can remove a field, not only change it.** Rollback diffs record a field absent at
  the target as `nil`. Each projection case and each helper that reads a change must treat `nil`
  as cleared, not skip it. (#2039: rolling back to before a media item had a description left it,
  and its group's copies, unchanged.) A delete's version is never a restore point, even once the
  record is back. (#2082: after a restore, the drop's version was offered as restorable.)
- **A mainline-only read drops branch events.** `ReadStream` interleaves every branch's events for
  a stream, so state rebuilt for a mainline command (rollback, restore) filters to main first.
  (#2082: a media restore diffed against a branch's later edit and wrote it to main's group.)
- **A dedupe drops only what another record already holds.** Before deleting one of two records
  as a duplicate, compare every field kept per record, not only the ones a rule was written for.
  (#2049: a person merge dropped a linked copy with its own crop or media type.) When one
  command drops several records into one, compare each against what the earlier drops already
  gave it, and don't drop a record an earlier drop gave something to. (#2078: a person with two
  items of one group carried the same tag twice, or dropped the item that had taken the other's
  tags.) A normalization that maps several values onto one keeps it once. (#2082: two places under
  deleted life events both moved to the owner's record, which a restored item then held twice.)
- **Import and export keep every field on every path.** A field a merge or a selection path drops
  is lost on round trip. (#1897, #1922: births with coordinates or detail-only records lost data on
  export; a marriage's address and descriptor were dropped; #2287: turning a NOTE into a 7.0 SNOTE
  dropped its private mark.)

## Privacy

- **Every way to reach a record goes through the privacy check.** That includes a record used as a
  focus, root or anchor, not only listed records, and a check made earlier in the request can go
  stale before the response. An endpoint that reads by stream or record ID checks that the ID is the
  kind of record it names before applying that kind's rules. (#1919: a private person could be
  requested as the tree focus; #2100: historical-event restore points, public by rule, read any
  stream by ID, so a protected person's history came back through them.)
- **Redaction clears the whole record.** A redacted copy must not keep fields from an earlier,
  unredacted read. (#1919: a redacted spouse kept their name and marriage date.)
- **Protected data and its protection arrive together.** When a projection moves data onto another
  record, the record's private mark is saved with the data or before it, not in a later write a
  failure can skip. Read the mark from the source record as it stands, not only from the event: a
  branch merge replays the event onto a main that may have marked the record since. (#2287: a person
  merge put a private person's identifiers on a survivor not yet marked private; #2291: a replayed
  one ignored a mark main had added.)
- **The UI doesn't offer an action privacy will refuse.** (#1919: private spouse cards offered a
  re-root that returned 404.)
- **A refusal on a public route names nothing private.** The 409 an anonymous caller can trigger
  (a password reset, an invite) says what happened, not the import's filename or other
  stored text. (#2200: the account-change refusal named the running import to callers with no
  session.)
- **Stored text renders as text.** Titles, descriptions, notes and paths can carry markup from a
  GEDCOM import, HTML notes included. Show them with `{value}` interpolation, never `{@html}`,
  `innerHTML` or D3's `.html()`, and link only to URLs the app builds. (#1904: the media gallery,
  lightbox and delete prompt checked; `MediaGallery.test.ts` proves markup shows as text.)

## Graph traversal

- **A visited set must not hide reachable records.** When one person is reachable along several
  paths (ancestor and sibling, two depths), check that marking them visited on one path doesn't
  drop what another path should still show. (#1919: a shorter path couldn't expand a shared
  ancestor; sibling traversal removed descendants.)
- **Read relationships from the edge, not from slots.** Parent and pedigree flags belong to each
  person's own relationship, not to their position in a family. (#1919)
- **Propagate read errors.** A failed read inside a traversal must surface, naming what failed,
  not quietly return a smaller tree. (#1919)

## UI state and async work

- **A stale response must not overwrite newer state.** When a request, timer or transition
  outlives the view or input that started it (the user typed again, closed the dialog, the chart
  re-rendered), it must be cancelled or ignored, and so must the follow-up work its completion
  starts. A list read that began before a write it does not include must not land over that write,
  and a per-item busy state tracks each item, not only the last one pressed. (#2049: a link
  finished after the lightbox moved on loaded the old item's owners; #2304: a check by item ID
  alone let an older read of the same item land over a newer one; #1919: an old family lookup
  overwrote a later dialog session; a stale drag moved the replacement chart; #2100: a list read
  started before a hide undid it on screen, one pending ID re-enabled an earlier item's button, and
  a save that finished closed a newer form; #2215: a save that finished after the user moved on
  marked the page they had moved to as done.) What the page derives from the held response counts
  too: once the route names another record, a label or link built from the old one is stale.
  (#2215: a re-rooted chart's breadcrumb still named and linked to the previous person.) A completion
  closes only what it opened. (#2287: a finished media restore closed the restore points opened for
  another item meanwhile.) A local mask that guards against such a read (an item
  hidden from here) lasts only until a read that started after the write lands; after that the
  server decides, or a later change made elsewhere never shows. (#2109: a timeline hide masked the
  event for the component's life, so a Show from another page never reached it, and its undo
  cleared the mask without reading the event back.)
- **A notice the user must see before an action is loaded before the action is enabled.** When a
  check warns about an irreversible or lossy step (what an export leaves out), keep the step
  disabled until the check has settled, and say so when the check failed. (#2109: GEDCOM export
  could download before its historical-events notice loaded.)
- **Clean up before replacing.** Stop transitions, timers and listeners on an element before
  removing or replacing it. (#1919, #1930)
- **A capped list offers a way past the cap.** When a picker shows only the first matches and
  the search cannot narrow further (shared titles), give a way to see more; never leave a match
  unreachable. (#2049: a source picker hid every match after the eighth.)
- **Validation failure keeps the user's input.** (#1930)
- **Don't refuse input against a default while the real value loads.** A limit or setting fetched
  at startup is unknown until it arrives and stays unknown if the fetch fails. Skip the client
  check or recheck on arrival; don't reject against the fallback. (#2039: a file over the 10 MB
  default was refused before the server's larger limit loaded.)
- **A write that bumps another record's version hands the new one back.** When an action
  changes a record the view holds (linking a media item records its group on it), reload that
  record, or the next save on it conflicts every time. When the write starts in one section of a
  page and the record shows in another, the section tells the page. (#2046: Delete everywhere always
  conflicted after a link; #2067: a life event delete moved media the page's gallery still held.)
- **A successful read clears the failure it replaces.** When a second path reads the same list
  (a save conflict's fresh read), it resets the failed-load state too, or the error keeps hiding
  what the read brought. A failed read, in turn, drops results that the change it was reading for
  may have made wrong. (#2067; #2100: a failed refresh kept a person's old historical matches after
  their places changed.)
- **A failed read is not an empty one.** A loader that catches an error and returns the same value
  as "nothing set" makes the page give wrong advice and offer no Retry. Return the failure apart
  from the empty result. Before removing a repeated request as redundant, check whether it was the
  only recovery from a failed first one. (#2341: with the start-up reload gone, a failed home-person
  read left the charts asking the user to choose who they are.)
- **An error that means the client's own state went stale must not repeat forever.** When a
  request is refused because a cursor, version or ID the client holds no longer holds, retrying
  it as-is fails every time: start again or refresh instead, and for a destructive step, ask again
  after the refresh. (#2046: Delete everywhere resent a stale version; #2020: once the last change-log
  entry shown became hidden, every Load more failed with 400 until the page was reloaded; #2100:
  historical event edit and delete resent the version the list held.)

## API parameters

- **A zero value a client sends is not an omitted one.** When code uses a zero value (`uuid.Nil`,
  `0`, `""`) to mean "not given", a client that sends it explicitly must be refused or handled as
  given, not silently read as absent. (#2020: `after` set to the nil UUID returned the first page
  instead of the unknown-cursor 400.)
- **A parameter rule has one home.** When the handler and the service both check the same
  combination, they drift: enforce it in the service, where every caller meets it, and state
  the same rule in the OpenAPI text. (#2020: the handler refused `after` with `offset=0`, the
  service only a non-zero offset, and the nil-UUID cursor was refused only in the handler.)
- **A refusal the client must act on has its own error code.** A client that recovers from one
  400 by matching the status also swallows every other 400. (#2020: Load more restarted the
  change log on any 400; the refused cursor now answers `unknown_cursor`.)
- **A byte limit does not bound decoded size.** When uploaded data reaches a decoder that
  allocates from its header (images, archives), check the declared dimensions or entry sizes
  before decoding. (#2038: a sub-10 MB TIFF could declare 900 megapixels; thumbnails now refuse
  images over the limits by `media.MaxDecodePixels` after reading only the header.) A pixel count
  does not bound the steps after decoding: try the extreme shapes, one pixel wide and one high.
  (#2304: scaling a 25 KB PNG of 1 x 6,500,000 took over 600 MB.)
- **A limit counts exactly what it names, and fits what the app itself writes.** A per-row limit
  must not count read-ahead or separators, and a size cap on a reader must sit above anything the
  writer can produce. A character limit counts runes, not bytes, and truncation cuts at a rune. A
  number is bounded to what every store's column holds before the event is appended. (#2074:
  restore's row limit counted the decoder's read-ahead, refusing valid rows; the 64 GiB backup
  entry cap was below a media-heavy event log; #2100: historical event names counted bytes, and a
  start year past INTEGER was appended and then failed to project on PostgreSQL.)
- **A cap on a reader is enforced only if the consumer reads to the end.** A decoder that stops
  at a fatal error (a line over its limit) never reaches the cap, so the importer drains the
  rest before it stores a partial parse; and a handler picks an upload part by its form name, not
  by position, so the size check applies to the file the contract names. (#2116: an oversize file
  with a line over 1 MiB imported a partial tree with a 200.)
- **A peer address can carry an IPv6 zone.** `net.ParseIP` refuses `fe80::1%eth0`; parse with
  `netip.ParseAddr` and drop the zone before matching ranges. (#2074: a link-local trusted proxy
  was not trusted.)
- **A client's malformed request is a 400, wherever it fails.** The generated adapter can fail
  before the handler (a non-multipart body, a missing boundary); map those errors in the error
  handler, never as a 500. Only a failure to read the client's bytes is the client's; writing
  them to disk is the server's. (#2120)

## Keyboard and accessibility

- **Dialogs manage focus.** Use a real dialog: focus moves in on open, stays inside, and returns to
  the trigger on Cancel, Escape and successful submit. (#1919, #1930)
- **Every pointer action works from the keyboard,** and focus stays visible. Declared tabs get
  arrow-key navigation. A keyboard-selected item scrolls into view. (#1919, #1930)
- **A window-level key handler ignores keys typed into a field.** Arrow keys in an input, textarea,
  select or contenteditable move the caret; they must not also page a lightbox or move a chart,
  and nothing pages away while a confirmation about the current item is open. (#2046)
- **Replacing a view keeps focus somewhere sensible,** including when a recovery path reloads
  the view and removes the control the reader pressed, or a confirmed delete removes the row
  that held it. (#1930; #2020: Load more's automatic restart dropped focus with its button;
  #2067: a deleted life event's dialog returned focus to nothing; #2100: so did a deleted
  historical event's.)
- **Colors come from the theme tokens.** A fixed color skips dark and high-contrast mode; use the
  `--color-*` tokens in `app.css`. (#2100: the Historical events page's error text fell below 4.5:1
  in high-contrast mode.) The shadcn tokens (`--muted`, `--border`, `--foreground`) are complete
  colors: use `var(--muted)`, never `hsl(var(--muted))`, which is invalid and drops the declaration.
  (#2109: the GEDCOM notice lost its background, border and text colors.)
- **Opening a form moves focus into it,** especially when the pressed control leaves with the form
  open; a field refused on save gets `aria-invalid` and names the error with `aria-describedby`.
  (#2109: Add Event left focus on nothing, and a missing category's error was tied to no field.)
- **A focus fallback is focusable.** A heading focused as the fallback needs `tabindex="-1"`,
  or `focus()` does nothing. (#2120)

## Tests

- **Check before you dereference.** Assert a pointer, slice length or response status before
  using it, so a failure reports the cause instead of a panic. Check a read's error before
  asserting that it found nothing, or a failed read passes as absent. (#1919, #2067)
- **Assert what the test claims.** An equivalence or "leaves nothing" test compares content and every
  table the claim covers, not row counts of some of them, and a stop-after-N helper states whether
  the Nth record is stored. (#2194) A test that our reading of a value matches gedcom-go's has a
  case for every form our parser accepts, not one per qualifier. (#2253: a dual year from 25 March
  on, "1 APR 1700/01", reached the validator a year late.) A "this row is ignored" case is set up so
  that using the row would change the result. (#2268: the ignored citation's source also had a
  counted one, so the test passed either way.)
- **Absent is not nil.** To test that a JSON field is omitted, decode into `map[string]json.RawMessage`
  and check the key; a nil pointer also matches `null`, so it passes without `omitempty`. (#2157)
- **Assert all of it.** When a call returns several items, assert each one, not just the count or
  the first. (#1922)
- **A refusal test asserts its cause.** Match the error with `errors.Is` on the cause the test is
  about, not only text every failure on that path shares. (#2074: the understated-zip-size test
  passed on any read error of the entry.)
- **Compare structured output by record, not as one sorted pile of lines.** A multiset of every
  line passes when two children swap families. Group by record, then sort inside it. (#2191)
- **Each subtest sets up what it needs.** Don't rely on state left by an earlier subtest. (#1963)
- **Pin the input the test depends on,** such as the GEDCOM version. (#1965)
- **A test that relies on OS behavior skips where it does not hold.** Windows is a release target:
  renaming over, or deleting, a file held open fails there, so such a case skips on
  `runtime.GOOS == "windows"` and the cases that hold everywhere stay. (#2076)
- **A flow that crosses components gets an e2e spec.** When an action in one part of a page
  changes another part, or a write is followed by a re-read or a later edit, add or extend a spec in
  `web/e2e/`. Component tests mock the other side, so they miss how the pieces meet. (#2067: after a
  life event delete, the media gallery reload raced an upload, and an edit to a moved photo hit a
  stale version; both were caught only in review.)
- **A test does not assume the machine's time zone.** A local-time display is derived from the
  fixture with the same formatting, not written as a literal date. (#2120)

## Docs and messages

- **A doc claims only what the code guarantees.** Qualify any guarantee that has exceptions, and
  check a claim about what a tool or config does against the config itself. A fix that covers
  only data written from now on says so. (#1963, #1995; #2067: an ADR said rebuild kept
  branch-set life-event coordinates, which older backfills still undo; #2083: a comment said every
  missing dropped item raised nothing, but a resume's landed drop still raises a blocker. When a
  doc states a rule, check it against every path the code takes, resume included; #2100: an ADR
  called Wikidata's wrong-match rate the lowest when its own table gave Getty TGN a lower one;
  #2191: an ADR bounded memory by record count while the index kept inline note text, and flushed
  LDS ordinances before the families their `SLGC` names.)
- **An error message's suggested fix must work.** If it recommends a syntax or step, the code must
  accept it. (#1930)
