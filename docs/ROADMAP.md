# Roadmap

The phased feature plan for my-family. For the project vision, guiding principles, and differentiators, see [ETHOS.md](./ETHOS.md).

---

## Phase Guide

Features and capabilities are organized into phases to focus effort. **Phase 1 is the current priority** - resist the temptation to jump ahead.

| Phase | Focus | Principle |
|-------|-------|-----------|
| **Phase 1 (Now)** | Core data, import/export, basic UI, self-hosting | Nail the Basics First |
| **Phase 2 (Near-term)** | Research workflows, collaboration, richer visualizations | Dogfood Relentlessly |
| **Phase 3 (Future)** | AI features, plugins, community ecosystem | Start Small, Ship Often |

---

## Feature Catalog

### Research Rigor (GPS-Compliant)

- **Complete citations** - Every fact tied to a source, Evidence Explained style `Phase 1`
- **Uncertain data markers** - Distinguish facts from speculation `Phase 1`
- **Reasonably exhaustive search** - Track what you've searched, including negative results `Phase 2`
- **Analysis & correlation** - Separate evidence (what sources say) from conclusions (what you believe) `Phase 2`
- **Conflict resolution** - Surface contradictions, require resolution `Phase 2`
- **Written conclusions** - Proof summaries for non-obvious conclusions `Phase 3`

### Git-Inspired Workflow

- **Full audit trail** - Who changed what, when, and why `Phase 1`
- **Tags/snapshots** - Mark milestones ("Pre-DNA results", "After courthouse trip") `Phase 1`
- **Rollback capability** - Mistakes are recoverable `Phase 1`
- **Research branches** - Explore hypotheses without polluting main tree `Phase 1` (delivered in v0.12)
- **Merge with review** - Bring proven research into main tree with diff view `Phase 1` (delivered in v0.12)
- **Collaborative forks** - Others can propose changes via pull request workflow `Phase 3`

Research branches and merge with review were planned as Phase 2 and brought forward into Phase 1:
they are the flagship differentiator, and [ADR-005](./adr/005-research-branch-data-model.md) settles
their data model as Phase 1 work.

#### What v0.12 (Git Workflow, [#54](https://github.com/cacack/my-family/issues/54)) shipped

- **Research branches** as live overlays over the mainline, covering people, families, partner and
  child links, sources, citations, notes, media, associations, life events and attributes, and the
  GPS artifacts (evidence analyses, conflicts, research logs, proof summaries). Search, browse, the
  map, the charts and reports, history panels, snapshots and person merges follow the active branch;
  mainline-only surfaces are labelled, and GEDCOM import and rollback are withdrawn on a branch.
- **A research record per branch**: the question it tests, its subjects, linked proof summaries
  and an outcome; closing a branch without merging records why and keeps its negative research
  reachable, with its research logs promotable to the mainline.
- **Merge with review**: a comparison covering every record type a branch can write, conflicts
  with branch, mainline and fork-point values side by side, per-entity and bulk decisions, merge
  blockers pre-checked with a suggested fix, evidence-coverage and branch-health warnings, an
  optional pre-merge snapshot, a persisted merge record, and a resumable merge that the UI can
  finish after an interruption. A merge can be undone as a whole from the branch's page, with a
  decision for each record changed since; one that combined two people cannot
  ([ADR-019](./adr/019-merge-revert.md)).
- **Snapshots** on the mainline or a branch, compared with each other or with the current state,
  and a change history that covers every event type.
- **Persistence**: `serve` stores everything in SQLite or PostgreSQL.

Still open after v0.12: partial merge ([#684](https://github.com/cacack/my-family/issues/684)),
comparing two branches ([#841](https://github.com/cacack/my-family/issues/841)), and
branch-scoping brick walls, which are event-sourced since
[#802](https://github.com/cacack/my-family/issues/802) (follow-up under
[#676](https://github.com/cacack/my-family/issues/676)).

### Bringing History to Life

- **Interactive timelines** - Zoomable, with historical events interwoven `Phase 2`
- **Migration maps** - Animated paths showing family movements `Phase 2`
- **Memory capture** - Oral histories, family stories attached to people `Phase 2`
- **Auto-generated narratives** - Prose stories from structured data `Phase 3`
- **Historical context** - What was happening in the world during their lives `Phase 3`
- **"A Day in Their Life"** - What was daily life like for their occupation/era? `Phase 3`

### Personalization & Extensibility

- **Report templates** - Output in your preferred format `Phase 2`
- **Custom fields** - Add your own data types `Phase 2`
- **Theming engine** - Colors, fonts, layouts `Phase 3`
- **Plugin architecture** - Community extensions `Phase 3`
- **Customizable dashboards** - See what matters to you `Phase 3`

### Fun & Engaging

- **Completeness scores** - Gamify filling in gaps `Phase 1`
- **Brick wall tracker** - Track and celebrate breakthroughs `Phase 2`
- **Discovery feed** - Suggestions to explore `Phase 3`
- **Achievements & badges** - Celebrate milestones `Phase 3`
- **Shareable spotlights** - Social media cards for sharing discoveries `Phase 3`

---

## Success Factors

### Technical Foundation

| Factor | Why It Matters | Phase |
|--------|----------------|-------|
| **Data integrity** | ACID transactions, referential integrity | 1 |
| **Easy self-hosting** | Docker one-liner, not a 20-step guide | 1 |
| **API-first architecture** | Everything accessible programmatically | 1 |
| **Performance at scale** | Trees with 50,000+ people must stay fast | 2 |
| **Mobile experience** | Quick lookups at cemeteries, courthouses, reunions | 2 |
| **Automatic backups** | Data loss is catastrophic for genealogists | 2 |
| **Offline-first / PWA** | Researchers work in archives without internet | 3 |

### User Experience & Adoption

| Factor | Why It Matters | Phase |
|--------|----------------|-------|
| **Keyboard shortcuts** | Power users need speed | 1 |
| **Accessibility (a11y)** | Older users, screen readers, motor impairments | 1 |
| **Import from everywhere** | Not just GEDCOM - Ancestry, FamilySearch, Gramps | 1-2 |
| **Exceptional onboarding** | First 5 minutes determine retention | 2 |
| **Demo/sandbox mode** | Try before committing (no install required) | 2 |
| **Guided workflows** | Wizards for common tasks, not empty forms | 2 |
| **"Quick capture" mode** | Fast entry at courthouse, enrich later | 3 |

### Data & Interoperability

| Factor | Why It Matters | Phase |
|--------|----------------|-------|
| **No vendor lock-in** | Your data is always yours | 1 |
| **Export flexibility** | JSON, CSV, GEDCOM, custom formats | 1 |
| **Data validation tools** | Find inconsistencies, duplicates, errors | 1 |
| **Lossless GEDCOM 7.0** | Modern standard with proper extensions | 2 |
| **Bulk operations** | Mass edit, find/replace across tree | 2 |
| **Import from proprietary formats** | Ancestry exports lose DNA, photo tags, hints | 3 |

### Research Integrity

| Factor | Why It Matters | Phase |
|--------|----------------|-------|
| **Flexible dates** | "about 1842", "between 1840-1845", "before 1850" | 1 |
| **Multiple name handling** | Maiden names, aliases, spelling variants | 1 |
| **Relationship qualifiers** | Biological, adopted, step, foster | 1 |
| **Inclusive relationships** | Same-sex couples, modern family structures | 1 |
| **Uncertain data markers** | Distinguish facts from speculation | 1 |
| **Historical place context** | "Prussia" maps to modern Germany | 2 |

---

## AI/LLM Integration (Modern Differentiator) `Phase 3`

| Capability | Description |
|------------|-------------|
| **Handwriting transcription** | OCR old documents, letters, records |
| **Record extraction** | Parse census images into structured data |
| **Translation assistance** | German church records, Swedish parish books |
| **Research suggestions** | "Based on this data, you might search for..." |
| **Story generation** | LLM-assisted narrative writing |
| **Conflict analysis** | Explain why sources might disagree |
| **Natural language search** | "Who lived in Ohio in 1850?" |

---

## Community & Ecosystem `Phase 2-3`

| Factor | Why It Matters | Phase |
|--------|----------------|-------|
| **Clear contribution guide** | How to help, what's needed | 1 |
| **Public roadmap** | Transparency builds trust | 1 |
| **Regular releases** | Activity signals project health | 1 |
| **Discussion forum/Discord** | Community needs a home | 2 |
| **Plugin SDK + documentation** | Enable community extensions | 3 |
| **Theme SDK + documentation** | Let designers contribute | 3 |
| **Showcase/testimonials** | Social proof matters | 3 |

---

## Adoption & Go-to-Market `Phase 2-3`

| Factor | Why It Matters | Phase |
|--------|----------------|-------|
| **Hosted demo instance** | Try without installing anything | 2 |
| **Migration guides** | Step-by-step from Ancestry, FamilySearch | 2 |
| **Comparison page** | "my-family vs Gramps vs TNG vs..." | 2 |
| **Video tutorials** | YouTube is how people learn | 2 |
| **Genealogy society outreach** | Built-in audience of serious researchers | 3 |
| **Browser extension** | Capture from Ancestry/FamilySearch | 3 |

---

## Related

- [Project Ethos](./ETHOS.md) - Vision, principles, and differentiators
- [GitHub Milestones](https://github.com/cacack/my-family/milestones) - Active milestone tracking
- [CONTRIBUTING.md](../CONTRIBUTING.md) - How to contribute
