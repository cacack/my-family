/**
 * Shared rendering of change-log entries (`ChangeEntry`) for every surface
 * that lists them: the global and entity history, branch compare / merge
 * review, and snapshot compare (#739, #827).
 *
 * The server maps every event type to one of the entity types below or leaves
 * it out (docs/HISTORY-EVENT-TYPES.md), so these tables are exhaustive: the
 * `Record` over the generated enum makes a new server-side type a type error
 * here until it has a label.
 */
import type { components } from "#lib/api/types.generated.js";
import { branchPageHref } from "#lib/utils/branchPages.js";

type Entry = components["schemas"]["ChangeEntry"];
export type ChangeEntityType = Entry["entity_type"];

/** Human-readable label per entity type, in the order filters offer them. */
export const ENTITY_TYPE_LABELS: Record<ChangeEntityType, string> = {
  person: "Person",
  family: "Family",
  source: "Source",
  citation: "Citation",
  life_event: "Life event",
  attribute: "Attribute",
  association: "Association",
  note: "Note",
  media: "Media",
  media_tag: "Photo tag",
  repository: "Repository",
  submitter: "Submitter",
  lds_ordinance: "LDS ordinance",
  evidence_analysis: "Evidence analysis",
  evidence_conflict: "Evidence conflict",
  research_log: "Research log",
  proof_summary: "Proof summary",
  branch: "Research branch",
  duplicate_pair: "Duplicate pair",
  place: "Place",
  historical_event: "Historical event",
};

/** Every entity type, in label order. */
export const CHANGE_ENTITY_TYPES = Object.keys(
  ENTITY_TYPE_LABELS,
) as ChangeEntityType[];

/**
 * The label for an entity type. Also accepts the free-form strings merge
 * conflicts carry, falling back to a readable form of the raw value.
 */
export function entityTypeLabel(entityType: string): string {
  const known = ENTITY_TYPE_LABELS[entityType as ChangeEntityType];
  if (known) return known;
  const words = entityType.replace(/_/g, " ").trim();
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : "Entity";
}

/**
 * What to show for an entity whose display name could not be resolved - its
 * type, never a bare "Unnamed entity" (#828).
 */
export function unnamedEntityLabel(entityType: string): string {
  const label = entityTypeLabel(entityType);
  // Keep an acronym ("LDS ordinance") as it is; lower-case an ordinary word.
  const acronym = /^[A-Z]{2,}\b/.test(label);
  return `Unnamed ${acronym ? label : label.charAt(0).toLowerCase() + label.slice(1)}`;
}

/** The page of an entity that has one of its own. */
function pageOf(entityType: string, id: string): string | null {
  switch (entityType) {
    case "person":
      return `/persons/${id}`;
    case "family":
      return `/families/${id}`;
    case "source":
      return `/sources/${id}`;
    case "repository":
      return `/repositories/${id}`;
    case "evidence_analysis":
      return `/evidence/analyses/${id}`;
    case "evidence_conflict":
      return `/evidence/conflicts/${id}`;
    case "research_log":
      return `/evidence/research-logs/${id}`;
    case "proof_summary":
      return `/evidence/proof-summaries/${id}`;
    case "branch":
      return branchPageHref(id);
    // A pair marked "not a duplicate" (#1036) is listed, and restored, on
    // the Quality page.
    case "duplicate_pair":
      return "/quality?tab=not-duplicates";
    // Historical events, entered or hidden (#1893), are listed together.
    case "historical_event":
      return "/historical-events";
    default:
      return null;
  }
}

type LinkableEntry = Pick<Entry, "entity_type" | "entity_id" | "action"> & {
  parent_entity_type?: string;
  parent_entity_id?: string;
};

/**
 * Where an entry links: the entity's own page, or for a record without one (a
 * life event, citation, media item, ...) the page that presents it. A deleted
 * entity has no page left, but a deleted sub-record's parent usually still
 * does. Null when there is nowhere to go (a note, a submitter).
 */
export function changeEntryLink(entry: LinkableEntry): string | null {
  // A deleted branch is archived, not gone: its page is its record.
  if (entry.action !== "deleted" || entry.entity_type === "branch") {
    const own = pageOf(entry.entity_type, entry.entity_id);
    if (own) return own;
  }
  if (entry.parent_entity_type && entry.parent_entity_id) {
    return pageOf(entry.parent_entity_type, entry.parent_entity_id);
  }
  return null;
}

/**
 * The action as the entry's reader would say it. A deleted research branch is
 * closed when the event recorded a close outcome (#836), else archived (its
 * events and record are kept). A branch is "reverted" when its merge was undone
 * (#842). Everything else reads as the server's action.
 */
export function changeActionLabel(
  entry: Pick<Entry, "entity_type" | "action"> & { changes?: Entry["changes"] },
): string {
  if (entry.entity_type === "branch" && entry.action === "deleted") {
    // A close (#836) records its outcome; a delete from before it does not.
    return entry.changes?.outcome ? "closed" : "archived";
  }
  if (entry.action === "reverted") return "merge reverted";
  // A duplicate pair is created by marking it not a duplicate and deleted by
  // restoring it (#1036).
  if (entry.entity_type === "duplicate_pair") {
    return entry.action === "deleted" ? "restored as a possible duplicate" : "marked not a duplicate";
  }
  return entry.action;
}

type MergeOrigin = components["schemas"]["MergeOrigin"];

/**
 * The provenance chip of a change a merge brought onto the mainline (#832):
 * "via merge of <branch>", then the merge note when there is one.
 */
export function mergedFromLabel(origin: MergeOrigin): string {
  const via = `via merge of ${origin.branch_name || "a research branch"}`;
  const note = origin.note?.trim();
  return note ? `${via}: ${note}` : via;
}

/** Spelled-out words for the abbreviations in change keys (#1604). */
const FIELD_WORDS: Record<string, string> = {
  lat: "Latitude",
  long: "Longitude",
};

/**
 * A change key in Title Case: "birth_place" is "Birth Place", and the place
 * coordinate keys spell their axis out ("birth_place_lat" is "Birth Place
 * Latitude").
 */
export function changeFieldLabel(field: string): string {
  return field
    .split("_")
    .map(
      (word) =>
        FIELD_WORDS[word] ?? word.charAt(0).toUpperCase() + word.slice(1),
    )
    .join(" ");
}
