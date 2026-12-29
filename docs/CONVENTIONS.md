# Conventions

Code patterns, standards, and practices for my-family development.

This file is the **canonical source** for conventions. AGENTS.md and CONTRIBUTING.md reference this file rather than duplicating details.

## Branch Naming

```
feat/NNN-feature-name    # Feature branches (NNN = GitHub issue number)
fix/NNN-bug-description  # Bug fix branches
```

- `NNN` = GitHub issue number
- Use kebab-case short description
- Examples: `feat/91-name-variants-ui`, `fix/142-date-parsing`

## Commit Messages

Follow [Conventional Commits](https://www.conventionalcommits.org/):

```
type(scope): description

[optional body]

[optional footer]
```

**Types** (only these 7 are used):

| Type | Use for | In Changelog? |
|------|---------|---------------|
| `feat` | New user-facing features | Yes |
| `fix` | User-facing bug fixes (not build/tooling) | Yes |
| `perf` | Performance improvements | Yes |
| `docs` | Documentation only | No |
| `refactor` | Code restructuring (no behavior change) | No |
| `ci` | CI/CD, dev infrastructure, tooling | No |
| `chore` | Maintenance, formatting, deps, build fixes | No |

**Note**: `feat` and `fix` are reserved for user-facing changes.

**PR titles** use descriptive format (NOT conventional commits) to avoid duplicate changelog entries with release-please.

**Examples:**
```
feat(gedcom): add support for GEDCOM 7.0 media cropping
fix(api): handle empty surname in person creation
refactor(query): extract date parsing to shared utility
chore(deps): bump svelte from 5.48.3 to 5.49.1
```

## Go Code Style

### Beyond `go fmt`

- Use meaningful variable names (not single letters except in tight loops)
- Prefer early returns over deep nesting
- Group related declarations
- Order: constants, types, variables, functions

### Error Handling

```go
// DO: Wrap errors with context
if err != nil {
    return fmt.Errorf("importing person %s: %w", name, err)
}

// DON'T: Lose context
if err != nil {
    return err
}
```

### Naming

```go
// Exported types: PascalCase
type PersonService struct {}

// Unexported: camelCase
type personRepository struct {}

// Interfaces: describe behavior, often -er suffix
type PersonReader interface {}

// Constructors: NewXxx
func NewPersonService() *PersonService {}
```

### Package Organization

```
internal/
├── api/            # HTTP handlers, OpenAPI spec, generated server code
├── command/        # Command handlers (CQRS write side)
├── config/         # Configuration
├── domain/         # Pure domain types (Person, Family, events, enums)
├── exporter/       # JSON/CSV export
├── gedcom/         # GEDCOM import/export (uses gedcom-go library)
├── media/          # Thumbnail generation
├── mediafiles/     # Uploads stored as files (MEDIA_DIR)
├── medialibrary/   # The user's own media folder, only read (MEDIA_LIBRARY_DIR)
├── query/          # Query services (CQRS read side)
├── repository/     # Interfaces (EventStore, ReadModelStore) + shared code
│   ├── memory/     # In-memory implementation (tests, demo mode)
│   ├── postgres/   # PostgreSQL implementation
│   └── sqlite/     # SQLite implementation
├── storage/        # Backend selection: config -> memory/SQLite/PostgreSQL stores (ADR-002)
└── web/            # Embedded frontend assets
```

## API Design

### REST Conventions

- Use plural nouns for collections: `/api/v1/persons`, `/api/v1/families`
- Use kebab-case for multi-word paths: `/api/v1/family-trees`
- Standard HTTP methods: GET (read), POST (create), PUT (replace), PATCH (update), DELETE
- Return appropriate status codes: 200, 201, 204, 400, 404, 500

### Update Requests: Omit, Set, Clear

Update endpoints (the `*Update` schemas) follow PATCH semantics (#1359):

- A field left out of the body stays unchanged.
- A value sets the field.
- An explicit JSON `null` clears an optional field. Text fields read back empty; other fields (address, ids, crop, lists) read back absent.
- A required field (one the create schema requires, or the `version`) refuses `null` with 400. `refuseNullOnRequiredFields` in `internal/api/null_fields.go` enforces this from the spec, so the rule lives in one place.

How to add an optional update field:

- **Spec:** mark it `nullable: true`. Wrap a `$ref` as `allOf: [{$ref: ...}]` with `nullable: true`, since OpenAPI 3.0 ignores a sibling of a plain `$ref`. With `nullable-type` on, oapi-codegen makes it a `nullable.Nullable[T]`, which tells absent, null and a value apart.
- **API:** map it with `patchOf`, `patchString` or `patchMap` (`internal/api/patch.go`).
- **API, notes fields:** map a `notes` or `analysis` field with `notesInput` (create) and `notesPatch` (update) in `internal/api/notes.go`, which keep the internal note separator out (#1940), and pass the update through `keepSeparateNotes` in the command when a GEDCOM import can store several notes there. Show a recorded change's values with `changedValue` (#1941).
- **Command:** the `Update*Input` field is a `command.Patch[T]`, built with `Set(v)` or `Clear[T]()`; the zero value means omitted. A required field stays a `*T`. Don't add `**T` or clear flags.
- **Event:** the clear goes into the `*Updated` changes map, so it survives `myfamily rebuild`. Text, enums and lists record their zero value (`""`, `[]`); a field the read model stores as optional records `nil`. The projection applies the clear on every backend (`TestUpdateClears_SurviveRebuild`).
- **Frontend:** an edit form that empties an optional non-text field sends `null`.

### Response Format

```json
{
  "data": { ... },
  "meta": {
    "total": 100,
    "page": 1,
    "per_page": 20
  }
}
```

### Error Response

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "Human readable message",
    "details": [
      { "field": "birthDate", "message": "Invalid date format" }
    ]
  }
}
```

### OpenAPI Spec

- `internal/api/openapi.yaml` is the source of truth for the API contract
- Go server code generated via `make generate-api` (oapi-codegen)
- TypeScript types generated via `make generate-types`
- Never hand-edit `internal/api/generated.go` or `web/src/lib/api/types.generated.ts`
- Every operation declares `x-min-role` (`public`, `viewer`, `editor` or `owner`): a GET that reads the tree is `viewer`, a change is `editor`, and import, rollback, user management and settings are `owner`. An operation without one is refused for everyone (AC-004); a route registered by hand is described in `openapi.yaml` too, its `operationId` listed under `exclude-operation-ids` in `internal/api/oapi-codegen.yaml` so no strict handler is generated for it. A `public` operation also declares `security: []` to opt out of the spec's `session` scheme, a `viewer` operation a visitor may call (not in `signedInRoutes`) declares `security: [{session: []}, {}]` to make it optional, and every non-public one lists the `Unauthenticated` (401) and `SetupRequired` (503) responses, or a 503 response whose description names `SETUP_REQUIRED` (`TestOpenAPI_DescribesSignIn`). In the web UI, hide a control the role cannot use with `can(...)` from `#lib/stores/access.svelte.js`; a form page the role can still reach by URL shows a `RoleNotice` instead of the form, and choices it may read but not change render disabled
- A viewer route a visitor (anonymous principal) must not call goes in `signedInRoutes` (`internal/api/roles.go`); every other viewer route a visitor can call is classed as costly (`anonymousCostlyRoutes`, rate-limited) or cheap (`anonymousCheapRoutes` in `roles_internal_test.go`). In the web UI, hide a signed-in-only surface from a visitor with `isVisitor()` from `#lib/stores/access.svelte.js`, or `signedIn: true` on a `NavLink`; link to a research branch's page only through `branchPageHref` (`#lib/utils/branchPages.ts`), which gives a visitor no link. A signed-in-only page a visitor reaches by URL skips its fetch and renders `SignInRequired` (`#lib/components/auth/`) instead of an error state. Test for open mode (sign-in switched off) with `isOpenMode()`, not `auth.phase === 'open'`
- Each validated domain value set (an `All*()` list that `IsValid` checks, in `internal/domain/enums.go` or beside its type) has a named schema that properties `$ref`; `internal/api/enums_contract_test.go` fails when the two value sets diverge, or when an inline `enum` copies a named one
- `web/src/lib/api/client.ts` exports aliases of the generated types, never hand-written request/response shapes
- Option lists for enum-valued form controls are typed against the generated unions (`web/src/lib/utils/enumOptions.ts`), so an invalid option fails `svelte-check`

## Frontend (Svelte)

### Component Organization

```
web/src/
├── lib/
│   ├── components/    # Reusable UI components
│   │   ├── export/    # Export-related components
│   │   └── ...        # Domain components (PersonCard, FamilyCard, etc.)
│   ├── api/           # API client + generated types
│   └── utils/         # Helper functions
├── routes/            # SvelteKit routes (pages)
└── app.css            # Global styles (Tailwind)
```

### Naming

- Components: PascalCase (`PersonCard.svelte`)
- Utilities: camelCase (`formatDate.ts`)

### State Management

- Use Svelte stores for shared state
- Keep component state local when possible
- View state a user would expect Back, reload or a shared link to keep (search, list sort/filter/page, tabs, chart options) lives in URL search params: read it from `$page.url` with the `readEnum`/`readPositiveInt`/`readFlag` helpers in `web/src/lib/utils/urlState.ts` and change it only through `setQuery`. Pass `push: true` for navigation-level changes (page, tab, submitted search); the default replace is for refinements (sort, filters, options). Leave defaults out of the URL. When a form is a draft until submitted (search), a refinement changes only its own param and keeps the submitted criteria from the URL; it never reads the unsubmitted form fields. On a tabbed page, `page` and the tab's filter belong to the active tab, so a tab switch drops them. A paged list clamps a `page` past the end with `clampPageToTotal` once the total is known (a history replace to the last page) and drops the stale result. A typed filter keeps its text in the input and writes the URL with a replace (after the debounce, if any); refill the input only when the URL changes from elsewhere (Back, a link), never from the value the page itself just wrote.

### Main Navigation

What each group is for, and which one a new page belongs in, is in the [design guide](./DESIGN.md#navigation-groups).

- `web/src/lib/navigation.ts` is the single source for header destinations; `MainNav.svelte` renders it inline at ≥1024px and as one sectioned Menu below.
- Add a new page to the group that matches its user intent (Browse, Research, History, Admin) rather than as a new top-level link; the header must stay one row at 1024px at the default font size, including with a long research branch name active. At larger font sizes the header controls wrap to a second row rather than cover the nav (`web/e2e/layout.spec.ts`).
- Site-administration pages (settings, users, import) go in the Admin group, which has `minRole: 'owner'`, as does each of its links. An owner sees it with or without accounts.
- The header's account slot (`AccountMenu.svelte`) holds personal items and About, not the nav: a signed-in user's menu lists Account, About and Sign out; a visitor gets an About link and Sign in; open mode, which has no account, gets the About link alone, as an icon.
- Use `match` for nested routes that live outside a link's own path; highlighting follows the group, not the URL prefix.

### UI Building Blocks

These are the rules for each block. Which page archetype, interaction pattern and component a feature should use, and the checklist a UX review applies, are in the [design guide](./DESIGN.md), which refers to these rules by their bold titles: when you rename one, update it there.

- **Page header**: a page with its own heading uses `PageHeader` (`title`, optional `description`, `parents` for its breadcrumb, a `badges` snippet for status badges beside the title, an `actions` snippet, and `children` for rich notes); chart pages (pedigree, descendancy) put their controls in `actions`. `PageHeader` prints, back link and actions included, but not its breadcrumb. A page whose heading lives in its body (entity detail pages, the Ahnentafel report, the family group sheet) uses `ActionBar` (`title`, the h1 its body shows; `parents`; and an `actions` snippet, such as Edit/Delete), which never prints. A `PageHeader` below an `ActionBar` (the evidence records) passes `breadcrumb={false}`, so the page has one trail and one back link. Don't hand-build an h1 + actions row or a back link + actions bar.
- **Page container**: a page's outer container is `max-width: var(--page-width-list)` (1200px) for pages over many records (lists, browse, search, reports, comparisons and the dashboard) or `var(--page-width-detail)` (800px) for one record or a form, with `margin: 0 auto` and `padding: 1.5rem`; Tailwind pages use `max-w-page-list`/`max-w-page-detail` with `mx-auto p-6`. Don't pick another width. Charts that fill the viewport (`FULL_HEIGHT_ROUTES`) are the only full-width pages.
- **Page heading**: every page has one h1, 1.5rem (24px) at normal weight, as `PageHeader` renders it; a heading in a page body (`ActionBar` pages) matches it. Don't make an h1 bigger or bold.
- **Breadcrumbs**: `PageHeader` and `ActionBar` show the page's trail; don't render `Breadcrumb` yourself. `trailFor` in `web/src/lib/navigation.ts` derives it from the main nav: the nav menu (plain text), the nav destination, any `parents` the page passes (the records in between, once loaded), then the page's own h1. Each crumb reads its destination's h1, so a page's h1 never repeats that of a level above it ("Person Birth Analysis" under "Evidence Analysis"), and a nav link whose label differs from its page's h1 sets `title`, and a page outside its parent's path is added to the parent's `match`. A destination the user can't open is plain text. `web/src/lib/breadcrumbRoutes.test.ts` fails a route without a shared header or a nav `title` that is not its page's; `web/e2e/page-conventions.spec.ts` checks the trails as rendered on the routes it visits, and `web/e2e/breadcrumb.spec.ts` the phone and print behavior. Where a trail leads is in the [design guide](./DESIGN.md#wayfinding).
- **Back links**: `PageHeader` and `ActionBar` show a `Back` link on every page below the main nav; pages pass nothing and don't render `BackLink` themselves. It returns to the in-app page the user came from, at its full URL, so a list keeps its filter and page. A page opened directly or reloaded has none, since its breadcrumb leads up; neither do the home page and the pages in the main nav. Moving within a page (a tab, another chart root) keeps the origin, and going back, by the link or the browser, returns to that page's own origin, so two pages never send the user to and fro; past a reload that origin is unknown, and there is no link. A page whose task is over (a form saved or cancelled, a merge) calls `finishPage()` before it navigates away, so Back never returns to it; after a request, it passes the `currentVisit()` read before the request, since the user may have moved on. The root layout tracks all this through `web/src/lib/utils/backLink.svelte.ts`. `web/src/routes/back-link.test.ts` checks every route, and `web/e2e/page-conventions.spec.ts` checks it in the browser at 1280px, with the headings: every list page's h1 starts at one x, every detail page's heading block (its breadcrumb) starts at one x (a record page's h1 sits inside its card), and every h1 has one size and weight.
- **Form row**: fields that sit side by side go in `FormRow`; pass `minColumnWidth` (default `14rem`) for rows of short fields. It spaces itself `1rem` below, so don't also put it in a flex/grid `gap` container. Don't redefine `.form-row` in a component.
- **Required marker**: in a column-layout `<label>` (text above input), wrap the label text and its marker in one `<span>` (`<span>Title <span class="required">*</span></span>`) so the `*` stays on the text's line instead of becoming its own flex item.
- **Detail section**: a read-only block on a detail page is an `InfoSection`: an `h2` label (small, uppercase, muted) over a `dl` built from its `fields`, where an empty value shows `—` (`hideEmpty` leaves those fields out instead) and a field with an `href` links its value; other content (notes, lists, links) goes in its children. Don't redefine `.info-section` in a page.
- **Person names**: show a person's name with `formatPersonName`: a missing given name or surname is left out, never shown as `?`, and a person with neither reads `Unknown`. Chart cards split it with `nameLines` (`web/src/lib/utils/chart.ts`), which leaves the missing line blank. The pedigree and descendancy charts and the Ahnentafel report follow it. A missing name part is stored empty: the GEDCOM importer never substitutes a placeholder such as `Unknown` (`1 NAME /Tudor/` stores given name `""`, and an individual with no `NAME` has no name), and the export writes it back the same way. A GEDCOM export, 5.5.1 or 7.0 alike, writes the `NAME` value a name was imported with until one of its parts is edited; otherwise `formatGedcomName` (`internal/gedcom/exporter.go`) builds the value from the parts in the order name prefix, given name, surname prefix and surname between slashes, name suffix (`Dr. Hans /von Example/ Jr.`), and each part is also written on its own line (`NPFX`, `GIVN`, `SPFX`, `SURN`, `NSFX`). A prefix or suffix that the given name or surname beside it already holds is not repeated in the value. With no surname the value has no slashes (`Barbara`); with no given name it is `/Surname/`; a name with none of these parts is `//`, since the value may not be empty. A nickname goes only in `NICK`, never in the value, which holds the name as formally written (GEDCOM 7.0 §2.8). Creating a person or adding a name needs a given name or a surname; the forms leave the given name optional. An update may leave both parts empty only when the person or name was already nameless, so an imported person with no name stays editable; an update that would make a named person or name nameless, including making a nameless name primary, is a validation error (`checkNameKept` in `internal/command`, `clearedNameError` in the person and name edit forms). A rollback is exempt from that rule: it restores the given name and surname the person had at that version, so rolling a person back to a version from before they were named leaves both empty. Name rows added since are kept; the primary one loses its given name and surname, to agree with the person. Quick Capture takes a surname written between slashes, GEDCOM style (`/Tudor/`, `Mary /van Buren/`), so it accepts a surname-only entry too.
- **Placeholder people**: a person the API marks `redacted` (ADR-008 §3) is a placeholder. Key off that flag, never off the name "Living". Show its name and only the "Details hidden" mark (`PrivacyBadges` given the person as `marks`, the eye-off chart marker), not its living or private marks, dates, places, research status or quality, and no edit, merge or research controls, nor "This is me" (`setHomePerson` refuses a placeholder with a 409, per ADR-008, and the UI does not offer one; a home person who has since become a placeholder can still be cleared with "Not me"); keep its links (person, family, charts), since ADR-008 keeps IDs and links.
- **Buttons**: use shadcn `Button` for every control that looks like a button. `default` is the page's main action (Add Person, New snapshot, Save), `outline` a secondary action and every Cancel, `destructive` deletes, `warning` brick-wall changes. Don't use `secondary`; `web/src/lib/buttonVariants.test.ts` fails it, and a Cancel that isn't `outline`. Use `ghost` only where its surroundings mark it as a control (a toolbar or menu), never on its own between sections.
- **Toggle groups**: buttons that pick one option (the chart layout toggles) mark the selected one with `aria-pressed` and style it from `[aria-pressed='true']`, never from a class alone, so the visible and accessible state can't drift apart.
- **Loading and empty states**: a page (or a page's tab) that is loading shows `LoadingState` (optional `label`, such as "Loading people..."), which is centred, has fixed spacing and type, and is announced via `aria-live`; a busy button keeps its own label instead. A list or view with nothing to show uses `EmptyState` (`message`, optional `description`, and an `actions` snippet for the Add/Import buttons that get the user started), never a hand-built message or card. A page whose figures mean nothing without data shows `EmptyState` instead of zeroed charts (`/analytics`). `web/src/lib/loadingMarkup.test.ts` fails hand-built loading markup (a `Loading...` div or a `loading` class) outside the few components that load one section of a page, and `web/e2e/empty-states.spec.ts` checks every list page's empty state on an emptied database.
- **Load states**: a failed load uses `ErrorState`, which replaces the content, in one of two states. The page keeps its h1 in both: a page whose heading lives in its loaded body passes `title`; one with a `PageHeader` or a fixed h1 above the content (charts, merge, snapshot compare) passes none.
  - *Not found* (404, malformed id, or a link no retry can fix): h1 "<Noun> not found", the sentence "This <noun> could not be found. It may have been deleted, or the link may be wrong." (or a page-specific one via `notFoundFailure`), and **no Retry**.
  - *Load error* (5xx, network failure): h1 "<Noun> could not be loaded", a friendly sentence ("Failed to load the <noun>. Please try again."), never the server's or browser's raw text ("boom", "Failed to fetch"), and a **Retry**. A 4xx refusal's own message passes through. Lists use the same sentence form ("Failed to load people. Please try again.").
  - A fetch by id maps its error with `recordLoadError`, which returns that `LoadFailure` (`title`, `message`, `notFound`) ready to spread into `ErrorState`. While nothing is loaded, controls that act on the content (chart generations/layout/zoom, Print, Export) are disabled, and a list shows no result count, since a 0 would read like real data. `web/src/routes/load-states.test.ts` and `web/e2e/error-states.spec.ts` check every detail page.
- **Errors**: a failed save or other action uses `ActionError` inline and never replaces the page or the user's input; a save refused for a date field shows its `ActionError` beside that input instead, tied to it with `dateFieldError`/`dateErrorAttrs` and focused with `focusFirstInvalid` (`#lib/utils/dateInput.js`); a failed delete shows in its `ConfirmDialog` (below). A whole-record save (person, family, source, repository and the evidence detail pages) refused with a 409 whose code is `VERSION_CONFLICT` (check with `isVersionConflict`) uses `SaveConflict`, which compares the user's edits with the latest version, driven by the shared `SaveConflictFlow` (`#lib/utils/saveConflict.svelte.js`) rather than per-page keep/discard logic; any other 409 is a refusal and shows its message in `ActionError`; `ConflictError` is only for sub-resource writes the client already retries. Fields that form one value (a coordinate pair) are listed in the flow's `together` groups, so Keep mine keeps or replaces them as a unit.
- **Place coordinates**: a form takes a place's latitude and longitude with `CoordinateFields` (`web/src/lib/components/CoordinateFields.svelte`), never its own inputs, and converts between signed decimal degrees and GEDCOM form with `#lib/utils/coordinates.js`. An edit form sends a pair only when it changed, so the stored pair keeps its origin.
- **Confirmation and feedback** (#1113): every delete, and any other step that loses data, asks in `ConfirmDialog` (`web/src/lib/components/ConfirmDialog.svelte`); never the native `confirm()` (`ConfirmDialog.test.ts` fails a component that calls it) and never an inline "Yes, Delete". Its `onconfirm` runs with the dialog open: resolving closes it, throwing keeps it open with the error's message (a sub-resource delete whose stale version offers Try Again closes it and shows `ConflictError` instead). A refusal the loaded record already shows (a person in a family, a family with children, a cited source) goes in `refusal`, which replaces the question so the refusal never follows "This cannot be undone". After a record is saved, `LiveRegion` announces "<Type> saved". A delete from a detail page returns to its list with `goto(list, { state: { notice: '<name> was deleted.' } })`, which the list shows with `NavigationNotice`. A create opens the new record's page.
- **Responsive**: toolbars and action rows `flex-wrap: wrap`; grids use `repeat(auto-fit, minmax(min(<width>, 100%), 1fr))`, not fixed `repeat(N, 1fr)` or `repeat(N, minmax(0, 1fr))` (`web/src/lib/responsiveGrid.test.ts` fails one unless a `fixed columns:` comment on it or the line above says why); long user text (names, titles, notes) gets `overflow-wrap: anywhere`, never `nowrap` + `text-overflow: ellipsis`; in label/value rows the label gets `flex-shrink: 0; white-space: nowrap` and the value (`min-width: 0`) does the wrapping. `web/e2e/layout.spec.ts` fails any page that scrolls sideways at 375–1440px, and again at 375px with the Larger (150%) font setting.
- **Tree charts** (D3 pan/zoom, `web/src/lib/utils/chart.ts`): open with `fitTransform` clamped to `FIT_SCALE_RANGE`, so a big tree scrolls at a readable size instead of shrinking; chart text is at least `MIN_CARD_FONT_PX`. Call `touchScrollsPage(svg)` after `svg.call(zoom)` so one finger scrolls the page and two fingers pan the chart. Tap targets on chart nodes get an invisible hit circle (radius 14+) rather than a bigger drawn control. A page whose chart fills the viewport adds its route ID to `FULL_HEIGHT_ROUTES` in `web/src/routes/+layout.svelte`.
- **Scrolling dialog content**: every part of a dialog must be reachable by Tab. A scroll area with no focusable content of its own gets `role="region"`, an `aria-label` and `tabindex="0"`, with an inset focus ring so the dialog's `overflow-hidden` doesn't clip it (`KeyboardHelp.svelte`). A visually hidden input needs a positioned ancestor inside the scroll area and a real size laid over its visible control, or focusing it won't scroll it into view (`.toggle-input` in `AccessibilityPanel.svelte`). `web/e2e/dialog-keyboard.spec.ts` checks both.
- **Keyboard shortcuts**: register every shortcut in `DEFAULT_SHORTCUTS` (`web/src/lib/keyboard/shortcuts.ts`), which the `?` dialog renders, and handle it with `useShortcuts`. Mark a shortcut whose page refuses visitors `signedIn: true`, as for a `signedIn` NavLink, and one that changes data `minRole: 'editor'`, as for a `minRole` NavLink; `useShortcuts` and the `?` dialog then hide it from those users through `availableTo()`, which any other consumer of the shortcut lists must also apply. Letters are lower-case (Shift+R still means `r`); named keys use their `KeyboardEvent.key` spelling (`ArrowUp`, `Enter`). Named keys other than Escape yield to a focused link, button, menu item or scroll region (`[role="region"][tabindex]`), so its native activation and scrolling still work. `useShortcuts.test.ts` fires every key in the chart group. An instance matches only the shortcuts it has handlers for and ignores a key another listener already consumed (`defaultPrevented`), so the layout's and a page's instances share the window; a handler that returns `false` declines the key, which falls through to the next matching action. An overlay that takes Escape calls `preventDefault()` only when it closes something, and a window-level one listens in the capture phase (`onkeydowncapture`, as `AccessibilityPanel.svelte` does) so it runs before page shortcuts. On the person and family pages (the only ones that register the `cancel` shortcut), Escape anywhere in an edit form leaves edit mode at once when nothing changed; with unsaved edits it first asks `DISCARD_EDITS_PROMPT` in a `ConfirmDialog` (`SaveConflictFlow.hasEdits()`), and Keep editing keeps the form as typed. The Cancel button discards without asking, since clicking it is deliberate. The media lightbox's edit form (`MediaLightbox.svelte`) asks the same prompt before Escape, its close button or an outside click drops typed edits, and holds the lightbox open, with Cancel disabled, while a save is in flight.
- **High contrast**: a light scheme (black on white, `#0000ee` links) defined once, in the `body.high-contrast` block of `web/src/app.css`; it must override every colour token `:root` declares, shadcn ones included. Don't set custom properties under `body.high-contrast` in a component (`web/src/lib/highContrast.test.ts` fails it); use the tokens instead of hard-coded colours. Every `<a>` there is an underlined link-blue link; a link that is a component part rather than a text link (a card, tile, nav item or button-styled link) carries `data-slot`, as `Button` and the shadcn menu items already do, and keeps its own colours. Only the attribute's presence is read; outside `ui/` use `card-link`, `action-link`, `nav-link` or `chip`, and `highContrast.test.ts` fails a card-, button-, chip- or tile-classed `<a>` without it. `web/e2e/high-contrast.spec.ts` runs axe `color-contrast` on the main pages and checks link styles.
- **Muted and accent colour**: secondary text uses `var(--color-text-muted)` (Tailwind `text-muted-foreground`), links and accent text `var(--color-link)` (`text-link`), and accent fills behind white text `var(--color-action)`. Don't hardcode slate or blue hex for text (icons follow the non-text rule below; border and chart colours are out of scope); the tokens in `web/src/app.css` are chosen to pass WCAG AA on every light surface. `web/e2e/a11y.spec.ts` fails any serious or critical axe finding on each route as loaded, at 375 and 1280px; states reached by interaction are not checked, so `web/src/lib/textContrast.test.ts` statically fails `text-slate-300/400/500`, `text-gray-400/500` and `color: #94a3b8`/`#cbd5e1` in any component (rules whose selector names an `svg` or an `icon` class, and `dark:` variants, are exempt). Every page the guards visit is listed in `web/e2e/routes.ts`.
- **Non-text colour**: an icon, chevron or focus indicator that shows state or affordance reaches 3:1 (WCAG 1.4.11) against the surface it sits on, as text reaches 4.5:1 above. Neutral icons use `var(--color-text-muted)`, focus outlines `var(--color-focus-ring)` and success icons `var(--color-success)`; the non-text tokens in `web/src/app.css` pass on every light surface. Purely decorative graphics, such as empty-state illustrations, are exempt. axe does not check non-text contrast, so `web/src/lib/nonTextContrast.test.ts` checks the tokens and statically fails an icon, svg or chevron colour, or a focus outline, below 3:1 on white in a component's `<style>` block (Tailwind classes and inline `style=` are not checked).

## Testing

### Go Tests

```go
// Table-driven tests preferred
func TestParseDate(t *testing.T) {
    tests := []struct {
        name    string
        input   string
        want    Date
        wantErr bool
    }{
        {"exact date", "15 MAR 1842", Date{Day: 15, Month: 3, Year: 1842}, false},
        {"circa date", "ABT 1850", Date{Year: 1850, Approximate: true}, false},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            // ...
        })
    }
}
```

### Test File Location

- Unit tests: Same package, `_test.go` suffix
- Integration tests: co-located in the package under test; cross-backend scenarios live in
  `internal/integration/`. No build tags — tests needing Docker skip themselves when it is absent.

### Frontend Tests

- Component tests with Testing Library (Vitest, `web/src/**/*.test.ts`)
- E2E tests with Playwright (`web/e2e/`), run via `make test-e2e` — opt-in, not part of `make test`

## Database

### Event Store + Read Model Pattern

This project does **not** use an ORM. Data access follows the event sourcing pattern:

- **EventStore** interface (`repository/eventstore.go`): Append-only event storage with optimistic concurrency
- **ReadModelStore** interface (`repository/readmodel.go`): Denormalized read models projected from events
- **Projections** (`repository/projection.go`): Synchronous handlers that update read models when events are appended

Both PostgreSQL and SQLite implement these interfaces identically. The `memory/` implementation is for tests.

### Person Name and Primary Name

A person's `given_name`/`surname` and its primary name (the `is_primary` row in Names) are one fact and always agree. Either side may be edited, and the projection copies the edit onto the other:

- `PersonUpdated` changing `given_name` or `surname`, and `PersonMerged` resolving them, set the primary name's given name and surname (prefix, suffix, nickname and type are kept).
- `NameAdded`/`NameUpdated` with `is_primary` set the person's `given_name`/`surname`, including when a name is promoted to primary. Alternate names never change the person.
- `CreatePerson` records the primary name with the person (`PersonCreated` + a primary `NameAdded`, one append). A person with no names (from logs before #1131) keeps its own fields. Its first name becomes primary; when that name is not marked primary and differs from the person, `AddName` first records the person's current name as the primary name, so the new name is added as an alternate.
- The primary name cannot be removed (`ErrCannotDeletePrimary`; the API refuses it with 409 `CONFLICT`, and the Names section offers no Delete on it), so `NameRemoved` never touches the person.

The sync lives only in `repository/projection.go`, not in commands, so a rebuild from the log reaches the same state and older logs heal on replay.

A name's `full_name` (`person_names.full_name`) is `domain.JoinPersonName`: prefix, given name, surname prefix, surname and suffix joined by single spaces, empty parts skipped. Every store's `SavePersonName` writes it from the parts. A person's `full_name` stays `domain.JoinFullName` (given name and surname), and search matches alternate names on that same given-name-and-surname join.

### Fact Instances (`fact_id`)

A citation, evidence analysis, evidence conflict or proof summary names which instance of its fact it concerns with `fact_id`:

- **A life event, attribute or name ID**: that instance, such as one of two censuses (#1294, #1304) or one name (#1165).
- **The owner's own ID** (`fact_id` = `fact_owner_id` / `subject_id`): the birth, death or marriage held on the person or family record (`FactType.IsRecordFact`). This sets it apart from a negated `NO BIRT`/`NO DEAT`/`NO MARR` life event (#1319). The importer and the person page's citation form set it; a person merge re-points it to the survivor. GEDCOM export writes such a citation under the record's event, emitting a bare `BIRT`/`DEAT`/`MARR` if the record holds nothing else of it.
- **Never**, for `person_general` and `family_general` (`FactType.IsGeneralFact`): the person or family as a whole rather than one fact, as a `SOUR` directly under a GEDCOM `INDI` or `FAM` record. Import reads those lines as such citations and export writes them back there (#1581).
- **None**, for any other fact type: the fact as a whole, or a citation recorded before #1319, whose instance is unknown. Most are citations of the record's own event, so GEDCOM export writes one under the record's event when it is exported, and otherwise under a negated life event of the same fact type (#1300).

`checkFactInstance` (`command/source_commands.go`) validates these for every command that takes a `fact_id`.

### Migrations

- Schema DDL is embedded in each database implementation
- Both implementations must pass the same shared test suite (invariant DB-001)
- An additive read-model column goes in each backend's `runMigrations` as `ALTER TABLE ... ADD COLUMN`; no version bump
- Any other read-model change (key, constraint, type, dropped column, or what an existing event projects) bumps `repository.ReadModelSchemaVersion`; `serve` then asks for `myfamily rebuild`, which re-creates the tables ([ADR-006](./adr/006-schema-evolution.md))
- A changed event shape keeps its type name and gets an upcaster in `eventUpcasters` (`repository/eventstore.go`), tested on the old and the new shape; the log is never rewritten
- A value that exists only in the read model must be logged by a rebuild backfill before the reset (`ImportedValuesBackfilled`, `BrickWallBackfilled`, pre-#624 snapshots)
- A change to the shape of a table the rebuild leaves alone and the log cannot rebuild (`events`, `streams`, the account and settings tables) is a new numbered migration appended to both backends' lists (`StoreMigrations` in `internal/repository/{sqlite,postgres}/store_migrations.go`), under the same name, with a test that runs it against the previous shape. Released migrations, the baseline included, are never edited, and a failed one is never ignored (DB-010, [ADR-011](./adr/011-store-schema-migrations.md))
- The branch and snapshot registries are derived: an additive column stays in the store's start-up DDL and returns its error; any other change follows the read-model rule above and adds the table to the reset ([ADR-011](./adr/011-store-schema-migrations.md) §1)

## Documentation

### Code Comments

- Document *why*, not *what*
- All exported functions need doc comments
- Use `// TODO:` for future work (with context)
- Mark a reviewed static-analysis false positive with `// #nosec <id> -- <reason>` (gosec) and `// nosemgrep: <full rule id>` (Semgrep), on the line directly above the line Semgrep reports. For a multi-line match that is the match's first line. CI drops suppressed Semgrep results before uploading them to code scanning.

## Git Workflow

### Feature Development

1. Branch from `main`: `git checkout -b feat/NNN-feature-name`
2. Develop with atomic commits
3. Ensure tests pass: `make test`
4. Create PR when ready
5. Squash merge to main

### CI Behaviour

- A new push to a PR branch cancels that PR's in-progress CI and CodeQL runs. Every other run (pushes to `main`, merge queue, schedule) has its own concurrency group, so it is never queued behind or cancelled by another run.
- The auto-rebase workflow rebases open PRs onto `main` after every merge, restarting their CI. Add the `no-auto-rebase` label to a PR to skip it (Dependabot PRs, labelled `dependencies`, and PRs from forks are skipped too).

### PR Checklist

The checklist lives in the [PR template](../.github/pull_request_template.md); the command-layer
rules it checks are in [CONTRIBUTING.md](../CONTRIBUTING.md#writing-a-command).

---

## Related

- [ETHOS.md](./ETHOS.md) - Principles guiding these conventions
- [adr/](./adr/) - Architectural decisions
- [../CONTRIBUTING.md](../CONTRIBUTING.md) - Full contributor workflow
- [../AGENTS.md](../AGENTS.md) - Guidance for AI coding agents (CLAUDE.md and GEMINI.md import it)
