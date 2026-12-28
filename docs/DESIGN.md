# UI Design Guide

How the app's interface is organized, which kind of page and interaction a feature should use, and
what a UX review checks. Read it before building a screen; apply the [review checklist](#ux-review-checklist)
to a feature in a real browser before it ships.

This guide describes the design **as it stands today**. It is not the brand: the look is still the
component library's neutral defaults, and the open brand work is tracked in
[#481](https://github.com/cacack/my-family/issues/481). Where something is undecided, the guide
names the issue that owns the decision and is updated when that issue lands.

## Where each kind of guidance lives

| Question | Home |
|----------|------|
| Which page, pattern or component fits this job? What does a reviewer look for? | This guide |
| How exactly is a building block used, and which test enforces it? | [CONVENTIONS.md § Frontend](./CONVENTIONS.md#frontend-svelte) |
| What are the brand's colors, typefaces and voice? | [BRAND.md](./BRAND.md) |
| What are the token values? | [`web/src/app.css`](../web/src/app.css) |
| Which bug classes do code reviews keep finding? | [REVIEW.md](./REVIEW.md) |
| How are errors, empty states and confirmations worded? | Not written yet ([#1637](https://github.com/cacack/my-family/issues/1637)) |

A rule has one home. This guide refers to a CONVENTIONS rule by its bold title (**Buttons**,
**Page container**) instead of restating it. Those titles are the link keys: renaming one in
CONVENTIONS means updating it here. When a pattern here becomes enforceable by a test, move the
rule to CONVENTIONS and leave a reference.

## Information architecture

### Navigation groups

The header groups destinations by what the user is trying to do. The source is
[`web/src/lib/navigation.ts`](../web/src/lib/navigation.ts), which also holds the full list of
pages and the `minRole`/`signedIn` gates on links; the layout rules (one row at 1024px, `match`,
the account slot) are in [CONVENTIONS § Main Navigation](./CONVENTIONS.md#main-navigation).

| Entry | The user wants to... | Belongs here | Links |
|-------|----------------------|--------------|-------------|
| **Family Tree** (link) | See the family as a tree | The tree chart, the page most people come for | Family Tree |
| **Browse** (menu) | Find a person or family, by name or by something they share | Person and family records, the charts and reports reached from them, read-only ways into the tree (an index, a map, a calculator), and taking a copy of it | People, Families, By Surname, By Place, By Cemetery, Map, Relationship, Export (editors) |
| **Research** (menu) | Record, weigh and improve the evidence | Sources and what supports them, research aids, reference data the tree draws on, and data-quality work | Sources, Evidence, Repositories, Citation Templates, Brick Walls, Historical Events, Join Places (editors), Media Without Files, Quality, Completeness |
| **History** (menu, signed-in users) | See what changed, try a change safely, or go back | The change log and everything built on it | Change History, Branches, Snapshots |
| **Admin** (menu, owners) | Run the site | Site administration, the same with or without accounts | Settings, Users, Import |
| *Account slot* | Manage their own account, or read about the site | Personal items, and About for everyone; never the nav | Account, About, Sign in or Sign out |

A user sees the entries and links their role can use; a menu left empty disappears. Family Tree is
a single link so the tree is one click from anywhere; the other charts are reached from a person or
from the tree. A new page goes in one of the four menus, or is reached from a record. Search is the
header's search box, not a nav entry. The dashboard (`/`) is the logo link.

Choosing a group for a new page:

- Ask what the user is doing when they want the page, not what entity it stores. Historical Events
  is reference data that explains a timeline, so it sits under Research, not Browse.
- A page that manages data shown elsewhere (events, templates, places to join) goes under
  Research. A page that only reads the tree in a new way goes under Browse.
- A page only an owner can use to run the site goes under Admin. Import is there because only an
  owner may import; Export is under Browse because an editor may export.
- A page reached only from a record (a chart, a report, a merge) gets no nav entry. It should
  highlight its parent's entry, through `match` when its path lies outside the parent's.

### Wayfinding

A breadcrumb trail above the title says where the page sits and leads up from it.

- The trail is the page's **fixed place** under the main navigation, however the user got there:
  `Browse > People > Victoria Hanover`, also when they came from a search or a chart. It is the same
  on a shared link.
- Every page has one except the home page (and the sign-in pages, which stand outside the app
  shell). A nav destination shows its own place (`Browse > People`); a page outside the nav, such as
  Advanced Search or About, shows only itself.
- A nav menu is not a page, so it is plain text. The current page comes last and is not a link.
- A page about a record sits below that record: `Browse > People > Victoria Hanover > Pedigree
  Chart`. The family tree is a nav destination, so any person's tree is just `Family Tree`.
- Below 640px a trail of three or more levels shows the first and last with a `…` button between
  them that reveals the rest.
- The trail stays on one line: a record name too long for the row is cut short with an ellipsis. Only
  a trail revealed on a phone wraps.
- The trail never prints, like the rest of the navigation.
- The trail leads up; the `Back` link under it leads **back**, to the page the user came from with
  its filters and page intact. Every page below the main navigation shows it, in every archetype,
  except when the page was opened directly. The details are the **Back links** rule.

| Archetype | Trail |
|-----------|-------|
| List, Management / settings | Menu > page, or Menu > destination > page for one below it |
| Form | Menu > destination > page |
| Record detail | Menu > destination > record |
| Chart | Menu > People > person > chart for a person's chart; the family tree is one level |
| Report | Menu > destination > record > report |

How a page supplies its trail is the **Breadcrumbs** rule.

### Reach the management page from the data

A user must be able to get from the place they meet a feature's data to the page that manages it,
and to fix a small thing without leaving.

- Where derived or reference data appears on another page (historical events on a person's
  timeline, a citation's template, a place's map pin), link to its management page from that spot.
- If the most likely correction is one action (hide this, unlink this), offer it in place and say
  where it can be undone.
- A management page that can only be found through the nav is a defect.

## Page archetypes

Every page is one of these. Pick the archetype first; it fixes the header, the width and the
states the page must handle. The "CONVENTIONS rules" column names the bold-titled rules in
[CONVENTIONS § UI Building Blocks](./CONVENTIONS.md#ui-building-blocks) that apply; **Responsive**,
**High contrast**, **Muted and accent colour**, **Non-text colour** and **Breadcrumbs** apply to all of them.

| Archetype | Use it for | Example routes | Header | Width | CONVENTIONS rules |
|-----------|------------|----------------|--------|-------|-------------------|
| **List** | Many records of one kind, or an index into them | `/persons`, `/sources`, `/browse/surnames`, `/search` | `PageHeader`; the primary Add in `actions` | list | Page header, Page container, Page heading, Loading and empty states, Load states, Person names; [URL view state](./CONVENTIONS.md#state-management) for sort, filter and page |
| **Record detail** | One record: read it, edit it, delete it, follow its links | `/persons/[id]`, `/families/[id]`, `/sources/[id]`, `/repositories/[id]` | `ActionBar` (heading in the body) | detail | Page header, Back links, Detail section, Load states, Errors, Confirmation and feedback, Placeholder people, Keyboard shortcuts |
| **Form** | Create a top-level record, or a task that is nothing but input | `/persons/add`, `/families/add`, `/persons/quick` | `PageHeader` | detail | Form row, Required marker, Errors, Place coordinates, Confirmation and feedback (a create opens the new record) |
| **Management / settings** | Curate a set of reference data, or change how the app behaves | `/historical-events`, `/browse/citation-templates`, `/settings`, `/users`, `/import`, `/export` | `PageHeader` with a `description` that says what the data does | list for a set of items; detail for a page of settings | Page header, Buttons, Loading and empty states, Errors, Confirmation and feedback |
| **Chart** | A visualization that is the page | `/tree/[id]`, `/pedigree/[id]`, `/descendancy/[id]` (full viewport); `/map`, `/analytics` (in the list container) | `PageHeader`; chart controls in `actions` | full viewport only if listed in `FULL_HEIGHT_ROUTES` | Page header, Toggle groups, Tree charts, Load states, Keyboard shortcuts |
| **Report** | A printable, read-only view of records | `/ahnentafel/[id]`, `/families/[id]/group-sheet` | `ActionBar` (the heading prints with the body) | list; detail when it is one record's sheet (the group sheet) | Page header, Page container, Back links, Person names, Load states |

Notes:

- "List" and "detail" are the two widths of **Page container**. `web/e2e/page-conventions.spec.ts`
  treats a page as list width unless its route is in `DETAIL_PATHS`, so a new detail-width page is
  added there.
- A management page says in its header `description` what the data is for and where it shows up.
  One that curates a set of items lists them and adds or edits them in place, as
  `/historical-events` does (see [Interaction patterns](#interaction-patterns)).
- A comparison or workflow page (`/snapshots/compare`, `/quality/merge/...`) is a list-width page
  with a `PageHeader`.
- Sign-in pages (`/join`, `/reset-password`) stand outside the app shell and follow none of these.
- If a feature fits none of the archetypes, say so in its issue before building; a new archetype is
  a design decision, not an implementation detail.

## Interaction patterns

### Edit: in place, in a dialog, or on its own page

| Pattern | Use when | Don't use when | Examples |
|---------|----------|----------------|----------|
| **In place** (the view turns into its form) | Editing what the user is already looking at: a record's own fields, a row in a list of sub-records, or an item on a management page | The form is long enough to push the rest of the page out of reach | Edit on `/persons/[id]`; names and life events on a person (`NameSection`, `LifeEventSection`); Add and Edit on `/historical-events`; Add on `/sources` and for a citation (`CitationSection`) |
| **Dialog** | A short, self-contained task that must keep the page behind it: create a related record from within a record, make one decision, confirm a loss | The task needs more than a handful of fields, a second step, or reference to content the dialog covers | `AddRelativeDialog`, `AddChildDialog`, `PhotoEditDialog`, New branch on `/branches`, `ConfirmDialog` |
| **Separate page** | Creating a top-level record with a full form, or a multi-step workflow whose state should survive reload and Back | The task is a small change to a record already on screen | `/persons/add`, `/families/add`, `/quality/merge/...`, `/import` |

Whichever is used: one form is open at a time, Cancel sits beside the submit button, and the
outcome follows **Errors** and **Confirmation and feedback** in CONVENTIONS. A dialog with a
scrolling body follows **Scrolling dialog content**.

### Add flows

- A view has **one primary Add**: a `default` button in the `PageHeader` `actions`, labeled with
  the noun ("Add Person", "Add Event"). An alternative way to add is `outline` (Quick Capture
  beside Add Person).
- The empty state repeats that same Add so a first-time user starts in the content area
  (**Loading and empty states**).
- Adding a related record from a detail page uses an `outline` button in the section it adds to,
  not a second primary.
- Hide the Add from roles that can't use it rather than showing it disabled.

Button variants themselves are the **Buttons** rule.

### Actions on a record

- An `ActionBar` with more than three actions groups them: views of the record in a labeled menu
  (**Charts**), **Edit** as its own button, and rarer or destructive actions in a **More actions**
  (`⋯`) menu at the end. Delete is the menu's `destructive` item and still asks first.
- With three or fewer, each action is a button.

Example: `/persons/[id]`.

### Hide/show and other reversible toggles

A reversible change (hide an event, mark a brick wall, switch a view option) needs no confirmation;
`ConfirmDialog` is for steps that lose data.

- The control is labeled with what pressing it will do ("Hide" / "Show"), and the item's current
  state is shown separately (a "Hidden" badge, muted styling), never by the button label alone.
- The item stays where it is after the change, so the user can reverse it on the spot. A toggle
  made away from the management page says where to reverse it.
- Say the scope if it is wider than it looks ("hidden from every timeline in this tree").
- Announce the result through `LiveRegion`; don't reload the list.
- A toggle that picks one of several options follows **Toggle groups**.

Example: Hide/Show on `/historical-events`.

### Select defaults

A select starts on the value most users would choose **only when one exists** (the current person,
the last-used option). When the choices are peers, it starts with nothing chosen and a prompt
("Choose a category"), and submitting without a choice is a validation error. A default the user
didn't pick is recorded as if they had.

### Say why the app shows something

When the app shows something the user didn't put there (a derived value, a match, an automatic
entry, a suggestion), the user can find out why from that spot.

- A page or section of derived content states the rule that fills it in one sentence (the
  `description` on `/historical-events`).
- An item whose presence depends on a property shows that property beside it (an event's countries
  or "Everywhere", a duplicate's matching fields, a warning's cause).
- A recorded decision shows its reason where the decision shows ("Why: ..." on merge and branch
  records).
- When expected content is absent for a reason, say the reason rather than showing nothing (the
  timeline's note when a death year is before the birth year).

### Known gaps

Places where the app does not yet follow the patterns above. Remove an entry when its issue closes.

None at the moment.

## Visual language

What the app looks like now, so new work matches its neighbors. Counts below are from the code at
the time of writing and are here to show what is typical, not to be maintained.

### Styling approach

Most components and pages style themselves in a scoped `<style>` block with `rem` values and the
`--color-*` tokens. The shadcn-svelte components in `web/src/lib/components/ui/` and a few pages
built mostly from them (`/evidence`, `/quality`) use Tailwind classes. Match the file being edited;
in a new file, follow the nearest page of the same archetype.

### Spacing

Spacing moves in steps of `0.25rem`. The common values:

| Value | Typical use |
|-------|-------------|
| `0.25rem`–`0.375rem` | Between an icon and its label, inside badges and chips |
| `0.5rem` | Between controls in a row; the most common `gap` |
| `0.75rem` | Between rows in a list or fields in a compact form; padding inside list items |
| `1rem` | Between form rows and blocks within a section; card padding |
| `1.5rem` | Between sections; padding of panels and the page container |

Corner radius is `4px` on small marks such as badges and chips, `6px` on controls and list items,
`8px` on cards and panels, `12px` on large surfaces, and fully round on pills and avatars. Page widths are the **Page container** rule.

### Type

The typeface is Inter (`--font-sans`) for everything. The brand's serif headings and a documented
type scale are not applied yet ([#1636](https://github.com/cacack/my-family/issues/1636)); until
then use the sizes already in use and don't add a new one.

| Size | Use |
|------|-----|
| `1.5rem` | The page h1 (**Page heading**) |
| `1.125rem`–`1.25rem` | Section and card headings |
| `1rem` | Body text and form inputs |
| `0.875rem` | Default UI text: lists, buttons, labels, table cells |
| `0.8125rem` | Secondary text: hints, metadata lines |
| `0.75rem` | Badges, counts, small uppercase section labels |

`0.9375rem` and `0.6875rem` also appear in existing components, as in-between and smallest sizes.
Matching one in a file that already uses it is fine; prefer the sizes in the table for new work.

Chart text has its own floor (**Tree charts**). Weights are 500 for labels and emphasis and 600 for
headings inside the page body; 700 is rare. Sizes are in `rem` so the Accessibility panel's larger-text settings, which
scale the root font size, apply; don't set text in `px`.

### Color

New work takes its colors from tokens, as **High contrast** requires. Values live in
[`web/src/app.css`](../web/src/app.css); the brand palette they will take is in
[BRAND.md § Color Palette](./BRAND.md#color-palette) and is not applied yet
([#1635](https://github.com/cacack/my-family/issues/1635)).

There are two families of token:

- **App tokens** (`--color-text`, `--color-text-muted`, `--color-bg`, `--color-bg-secondary`,
  `--color-link`, `--color-action`, `--color-success`, `--color-focus-ring`), for scoped styles.
  Which one to use for which job, and the contrast each must reach, is in **Muted and accent
  colour** and **Non-text colour**.
- **shadcn tokens** (`--background`, `--foreground`, `--card`, `--primary`, `--muted`, `--border`,
  `--destructive`, `--warning` and their `-foreground` pairs), which the `ui/` components read and
  Tailwind exposes as `bg-card`, `text-muted-foreground`, `border-border` and so on.

Many existing components and pages still hardcode slate values for borders and panel backgrounds
(components: [#1627](https://github.com/cacack/my-family/issues/1627),
[#1628](https://github.com/cacack/my-family/issues/1628); route pages:
[#1629](https://github.com/cacack/my-family/issues/1629)). Don't copy those; a color that has no
token is a reason to ask, not to add a hex.

Meaning by color, as used today: link blue for links and the selected or active state, red
(`--destructive`) for deletes and errors, amber (`--warning`) for cautions and brick walls, green
(`--color-success`) for success. Color is never the only signal: pair it with text or an icon.

### Icons

The icon set is [`@lucide/svelte`](https://lucide.dev), imported one icon at a time
(`@lucide/svelte/icons/<name>`). Today only the `ui/` components and a couple of others use it;
many components and pages still draw their own inline `<svg>`, and replacing those is
[#486](https://github.com/cacack/my-family/issues/486). For new work:

- Use a Lucide icon; don't add an inline `<svg>` for an icon. Charts, maps and the logo are
  drawings, not icons.
- An icon beside a text label is decorative (`aria-hidden="true"`). An icon-only control has an
  `aria-label` and, where its meaning isn't obvious, a tooltip.
- Prefer a text label. Use an icon-only button only for a meaning users already know (close,
  settings, zoom) or where space forces it (chart toolbars).
- Icon color follows **Non-text colour**.

### Standard components

Reach for these before building anything. The app-level blocks are documented in
[CONVENTIONS § UI Building Blocks](./CONVENTIONS.md#ui-building-blocks):

| Job | Component |
|-----|-----------|
| Page heading, breadcrumb trail and actions | `PageHeader`, `ActionBar` |
| Loading, nothing to show, failed load | `LoadingState`, `EmptyState`, `ErrorState` |
| Failed action, save conflict | `ActionError`, `SaveConflict` |
| Confirm a loss | `ConfirmDialog` |
| Read-only fields on a record | `InfoSection` |
| Side-by-side fields | `FormRow` |
| Screen-reader announcement, post-navigation notice | `LiveRegion`, `NavigationNotice` |

The shadcn-svelte components live in `web/src/lib/components/ui/` (add one with
`npx shadcn-svelte@latest add <component>`):

| Component | Standing |
|-----------|----------|
| `Button` | Standard for every button (**Buttons**) |
| `Badge` | Standard for status and count badges in new work; some older pages style their own |
| `Dialog`, `AlertDialog` | Standard for dialogs. A plain confirmation goes through `ConfirmDialog`; only a confirmation with rich content of its own (merge, revert, rollback) builds on `AlertDialog` directly |
| `DropdownMenu` | Standard for menus (nav groups, account menu, a record's [actions](#actions-on-a-record)) |
| `Tabs` | Standard for tabs within a page |
| `Tooltip` | Standard for tooltips |
| `Card`, `Label`, `Input`, `Textarea`, `Checkbox`, `RadioGroup`, `Separator` | In use, alongside native elements styled in scoped CSS. Either is accepted today; match the form being edited |
| `Select` | Used in three places (the citation-template filter and form, the export version picker); every other form uses the native `<select>`. Either is accepted today; match the form being edited, and use native in a new one unless the options need rich content |
| `Progress`, `ScrollArea` | Installed; no current users |

Add a new shadcn component only when no listed one does the job, and say so in the PR.

## UX review checklist

Apply this to a feature in a running app (see [CONTRIBUTING.md](../CONTRIBUTING.md) for running
it), signed in with the role the feature needs (an editor for most; the owner for `/settings` and
`/users`) unless an item says otherwise. Each item is pass, fail, or not applicable; a fail is a finding with the page and the step that shows it. Code-level bug classes
are in [REVIEW.md](./REVIEW.md), and most CONVENTIONS rules have tests, so this list is for what
only a person in a browser sees.

**Finding it**

- [ ] The page is in the nav group that matches what the user is doing, or is reached from the record it belongs to ([Navigation groups](#navigation-groups)).
- [ ] From every place the feature's data appears, the user can reach the page that manages it ([Reach the management page from the data](#reach-the-management-page-from-the-data)).
- [ ] The nav highlights the right group on the page, the breadcrumb trail shows its place there, and `Back` returns to the page the user came from ([Wayfinding](#wayfinding)).

**Fitting in**

- [ ] The page is recognizably one [archetype](#page-archetypes): same header, width and heading as its example routes. Open an example beside it.
- [ ] Spacing, type sizes, corner radius and colors match neighboring pages; nothing introduces a new size or a color without a token ([Visual language](#visual-language)).
- [ ] It uses the [standard components](#standard-components); no hand-built button, dialog, badge, empty state or loading message.
- [ ] Icons are from the icon set, and every icon-only control has an accessible name ([Icons](#icons)).

**Doing the job**

- [ ] There is one primary Add (or one primary action) on the view, and the empty state offers it too ([Add flows](#add-flows)).
- [ ] Editing happens in the right place: in place, dialog, or separate page as the [table](#edit-in-place-in-a-dialog-or-on-its-own-page) says.
- [ ] No select or radio group starts on a value the user might not mean ([Select defaults](#select-defaults)).
- [ ] Reversible actions don't ask for confirmation, show their state, and can be undone from where they were made; steps that lose data do ask ([Hide/show](#hideshow-and-other-reversible-toggles)).
- [ ] Anything the app shows on its own says why it is there, and the user can act on it ([Say why](#say-why-the-app-shows-something)).
- [ ] After a save, add, hide or delete, the user sees the result without reloading, and is told what happened.
- [ ] A viewer (and a visitor, in open mode) sees no control they can't use.
- [ ] A placeholder person shows nothing the feature adds about them: no dates, places or derived details, and no controls (**Placeholder people**).

**States**

- [ ] Empty: with no data, the page explains what belongs here and how to add it.
- [ ] Loading and failed load: throttle or block the request; the page shows the standard states and keeps its heading.
- [ ] Failed action: a refused save shows its message beside the form and keeps what was typed.
- [ ] Long and odd content: a very long name, a missing name, a record with hundreds of items, a placeholder (redacted) person.
- [ ] Back, reload and a copied link restore the view the user had (sort, filter, tab, page).

**Every screen, every user**

- [ ] At 390px wide: no sideways scroll, nothing cut off, every control reachable and tappable.
- [ ] At 1280px wide: the layout uses the width sensibly, with no stretched line of text or stranded control.
- [ ] Keyboard only: every control is reachable in a sensible order, focus is always visible, Escape closes what it should, and focus returns to where it was after a dialog closes.
- [ ] With the Accessibility panel set to Larger text and to High contrast: still readable, nothing overlaps.
- [ ] Wording is plain, names things as the rest of the app does, and matches the voice in [BRAND.md § Brand Voice](./BRAND.md#brand-voice).

## Related

- [CONVENTIONS.md](./CONVENTIONS.md) - Building-block rules and the tests that enforce them
- [BRAND.md](./BRAND.md) - Brand essence, palette, typography direction and voice
- [REVIEW.md](./REVIEW.md) - Bug classes to check every diff against
- [#481](https://github.com/cacack/my-family/issues/481) - Brand identity and design system epic
