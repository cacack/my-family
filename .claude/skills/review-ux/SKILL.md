---
name: review-ux
description: Review user-facing work in the running app — API and UI, in a real browser — against its issue's intent and docs/DESIGN.md's UX review checklist. Use for a feature branch, PR or issue before it merges, or app-wide ("all") for a cohesion sweep.
---

# UX Review

Use the feature the way a genealogist would, through the API and in a browser, and judge it with a
critical eye: does it do what the issue *meant*, does it fit the rest of the app, is it pleasant to
use? Passing tests are not the bar; they are already green when this runs.

Scope: `$ARGUMENTS` — an issue or PR number, a branch, or `all` (app-wide sweep). Default: the
current branch against `main`.

## 1. Know the intent

- Read the issue(s) (`gh api repos/cacack/my-family/issues/N`), the PR body, and any ADR they cite.
- List the **user journeys** the work promises, one line each ("an editor enters a local event and
  sees it on the right people's timelines"), and the endpoints and routes it touches
  (`git diff --stat main...` over `internal/api/openapi.yaml` and `web/src/routes`).
- Read [docs/DESIGN.md](../../../docs/DESIGN.md): the nav group, page archetype and interaction
  patterns that apply, and its **UX review checklist**, which is this review's rubric. Its Known
  gaps list says what is already tracked.

## 2. Run the app on scratch data

Never touch `./myfamily.db`. From the checkout under review (`<scratch>` = your scratchpad):

```bash
(cd web && npm run build) && go build -tags dev -o <scratch>/myfamily-dev ./cmd/myfamily
AUTH_MODE=open SQLITE_PATH=<scratch>/ux.db PORT=8282 <scratch>/myfamily-dev serve &   # run in background
curl -F file=@testdata/gedcom-5.5/royal92.ged http://127.0.0.1:8282/api/v1/gedcom/import
```

The `dev` tag serves `web/build` from disk, so a UI fix is `npm run build` and a reload.
Add **purpose-built records** for the journeys (a small GEDCOM or API calls): the typical case, an
edge (missing name, no dates, very long text, hundreds of items) and a contrast case that must
*not* match. Check at least one route on an empty database too. Open mode signs every request in as
the owner; check viewer/visitor gating in the component tests (`auth.phase`) or with an
accounts-mode server (`web/e2e/accounts-server.ts`).

## 3. Exercise the API

With `curl` + `jq`, for each endpoint the work adds or changes:

- The happy path, then **every** validation error: is each message plain and specific?
- Not found, wrong role, and idempotency (repeat a PUT/DELETE).
- Consistency with neighboring endpoints: the request set (is there a GET for what you can
  create?), field names, error shape, pagination.
- After every UI action in step 4, read the API back: did it actually save what the screen says?

## 4. Use it in a browser

**Claude-in-Chrome first** (it drives the user's Chrome, so they can watch). If it reports the
extension is not connected, run `open -a "Google Chrome"`, wait a few seconds, and retry once.
Use your own tab, only on the local server, and close it when done. Walk each journey; record the
main flows with `gif_creator` to show the user.

**Playwright for repeatable checks**: `node .claude/skills/review-ux/sweep.mjs <scratch>/shots
/route /route2 ...` screenshots each route at 390 and 1280px (full page) and prints sideways
overflow, console errors and failed requests. **Look at every screenshot.**

## 5. Judge against the checklist

Go through every item of DESIGN.md's **UX review checklist** and mark it pass, fail or n/a, with
the route and the step that shows a failure. Beyond the list, ask:

- Did the work solve the problem the issue describes, or only its literal criteria?
- Where does the user meet this data, and can they act on it there?
- What will the user wonder that the screen doesn't answer?
- Does anything feel like a different app: a new size, color, control, phrasing or flow?

Measure rather than eyeball where you can (`getBoundingClientRect` for tap targets ≥ 24px,
computed colors against `web/src/app.css` tokens).

## 6. Act on findings

| Finding | Action |
|---|---|
| Local: 1–3 files, no behavior or API change | Fix it on the branch, with a test that would have caught it, and re-check in the browser |
| Structural, a design choice, or an API change | Draft an issue with observable acceptance criteria and a screenshot; file it only with the user's go-ahead (or as the calling workflow says) |
| Already tracked | Cite the issue; add it to DESIGN.md's Known gaps if the page knowingly breaks a pattern |
| A pattern DESIGN.md lacks or gets wrong | Propose the DESIGN.md change |

When an issue this work closes is listed in DESIGN.md's Known gaps, remove the entry.

## App-wide sweep (`all`)

After a frontend milestone, or when the app feels uneven. Steps 2, 4 and 5 apply to every route in
`web/src/routes/` (real ids for detail pages, from the API), at 375 / 768 / 1280 / 1440px and with
empty, typical and extreme data. Compare pages side by side: header pattern, width, states,
buttons, list style, colors. Split into parallel tracks if large, each with its own port and
database: visualizations and the map (fit, pan/zoom, touch, resize, large trees); accessibility
modes (axe, keyboard, Larger text, High contrast, 640px as a 200% zoom proxy); states, flows and
errors (empty DB, unknown ids, `page.route` 500s, CRUD verified via the API, two-tab conflicts,
back/reload). Group findings by root cause, since many symptoms share one. For a structural card,
ask whether the structure still fits the feature set (where does the *next* feature go?) and sketch
2–3 options with a recommendation. Lock fixed layout defects in with `web/e2e/layout.spec.ts`.

## 7. Report

A table: checklist item (or question), result, route, evidence (screenshot path, request, measured
value), action taken. Then the fixes made (commits), the drafted issues, and the GIF paths. Stop
the scratch server and close your browser tab.
