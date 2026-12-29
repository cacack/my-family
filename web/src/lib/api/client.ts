/**
 * My Family Genealogy API Client
 * Types are generated from OpenAPI spec - see types.generated.ts
 * Run `npm run generate:types` after OpenAPI changes
 */

import type { components, operations } from './types.generated';

// Re-export Ahnentafel types from generated file (single source of truth)
export type AhnentafelResponse = components['schemas']['AhnentafelResponse'];
export type AhnentafelEntry = components['schemas']['AhnentafelEntry'];
export type AhnentafelSubject = components['schemas']['AhnentafelSubject'];

// Re-export Citation template types from generated file
export type CitationTemplate = components['schemas']['CitationTemplate'];
export type CitationTemplateField = components['schemas']['CitationTemplateField'];
export type CitationTemplateList = components['schemas']['CitationTemplateList'];
export type FormattedCitation = components['schemas']['FormattedCitation'];
export type CitationValidationIssue = components['schemas']['CitationValidationIssue'];

// Re-export Rollback types from generated file
export type RestorePoint = components['schemas']['RestorePoint'];
export type RestorePointsResponse = components['schemas']['RestorePointsResponse'];
export type RollbackRequest = components['schemas']['RollbackRequest'];
export type RollbackResponse = components['schemas']['RollbackResponse'];

// Re-export Quality/Validation types from generated file
export type ValidationIssue = components['schemas']['ValidationIssue'];
export type ValidationIssuesResponse = components['schemas']['ValidationIssuesResponse'];
export type QualityOverview = components['schemas']['QualityOverview'];

// Re-export Duplicate detection & merge types from generated file
export type DuplicatePair = components['schemas']['DuplicatePair'];
export type DuplicatesResponse = components['schemas']['DuplicatesResponse'];
export type MergePersonsRequest = components['schemas']['MergePersonsRequest'];
export type MergePersonsResponse = components['schemas']['MergePersonsResponse'];
export type DroppedChildLinkValue = components['schemas']['DroppedChildLinkValue'];
export type MergeSummary = components['schemas']['MergeSummary'];
export type DismissDuplicateRequest = components['schemas']['DismissDuplicateRequest'];
export type DismissedDuplicate = components['schemas']['DismissedDuplicate'];
export type DismissedDuplicatesResponse = components['schemas']['DismissedDuplicatesResponse'];
export type DuplicatePairRef = components['schemas']['DuplicatePairRef'];
export type BatchMergeRequest = components['schemas']['BatchMergeRequest'];
export type BatchMergeResponse = components['schemas']['BatchMergeResponse'];
export type BatchMergeResult = components['schemas']['BatchMergeResult'];
export type BatchDismissRequest = components['schemas']['BatchDismissRequest'];
export type BatchDismissResponse = components['schemas']['BatchDismissResponse'];
export type BatchDismissResult = components['schemas']['BatchDismissResult'];

// Re-export Repository types from generated file (single source of truth)
export type Repository = components['schemas']['Repository'];
export type RepositoryDetail = components['schemas']['RepositoryDetail'];
export type RepositoryCreate = components['schemas']['RepositoryCreate'];
export type RepositoryUpdate = components['schemas']['RepositoryUpdate'];
export type RepositoryList = components['schemas']['RepositoryList'];
export type Address = components['schemas']['Address'];

// Re-export Research Branch types from generated file (single source of truth)
export type Branch = components['schemas']['Branch'];
export type BranchCreate = components['schemas']['BranchCreate'];
export type BranchUpdate = components['schemas']['BranchUpdate'];
/** The verdict a line of research reached (#835); independent of `status`. */
export type BranchOutcome = components['schemas']['BranchOutcome'];
export type BranchCloseOutcome = components['schemas']['BranchCloseOutcome'];
export type BranchCloseRequest = components['schemas']['BranchCloseRequest'];
export type BranchResearchArchive = components['schemas']['BranchResearchArchive'];
export type ArchivedResearchLog = components['schemas']['ArchivedResearchLog'];
export type ArchivedEvidenceAnalysis = components['schemas']['ArchivedEvidenceAnalysis'];
export type ArchivedProofSummary = components['schemas']['ArchivedProofSummary'];
export type PromoteResearchLogsResult = components['schemas']['PromoteResearchLogsResult'];
export type BranchSubject = components['schemas']['BranchSubject'];
export type BranchSubjectInput = components['schemas']['BranchSubjectInput'];
export type BranchProofSummaryRef = components['schemas']['BranchProofSummaryRef'];
export type BranchList = components['schemas']['BranchList'];
export type BranchDrift = components['schemas']['BranchDrift'];
export type BranchComparisonResult = components['schemas']['BranchComparisonResult'];
export type MergeConflict = components['schemas']['MergeConflict'];
/** A merged branch's record of what its merge decided (#832). */
export type MergeRecord = components['schemas']['MergeRecord'];
export type MergeRecordDecision = components['schemas']['MergeRecordDecision'];
export type MergeRecordExclusion = components['schemas']['MergeRecordExclusion'];
/** The merge a mainline change came with (#832). */
export type MergeOrigin = components['schemas']['MergeOrigin'];
/** One contested field of a conflict, valued at the fork and on each side (#828). */
export type MergeConflictField = components['schemas']['MergeConflictField'];
export type BranchMergeRequest = components['schemas']['BranchMergeRequest'];
export type BranchMergeResult = components['schemas']['BranchMergeResult'];
export type MergeResolutionEntry = components['schemas']['MergeResolutionEntry'];
export type BranchMergeConflictError = components['schemas']['BranchMergeConflictError'];
export type BranchMergeResumeRequest = components['schemas']['BranchMergeResumeRequest'];
export type BranchMergeResumeResult = components['schemas']['BranchMergeResumeResult'];
export type BranchMergeResumeError = components['schemas']['BranchMergeResumeError'];
/** One entity an interrupted merge has not replayed yet (#830). */
export type MergePendingEntity = components['schemas']['MergePendingEntity'];
export type MergeBlocker = components['schemas']['MergeBlocker'];
export type BranchMergePrecheckRequest = components['schemas']['BranchMergePrecheckRequest'];
export type BranchMergePrecheckResult = components['schemas']['BranchMergePrecheckResult'];
// Undoing a merge (#842, ADR-019)
export type BranchMergeRevertRequest = components['schemas']['BranchMergeRevertRequest'];
export type BranchMergeRevertPrecheckRequest = components['schemas']['BranchMergeRevertPrecheckRequest'];
export type BranchMergeRevertPlan = components['schemas']['BranchMergeRevertPlan'];
export type BranchMergeRevertResult = components['schemas']['BranchMergeRevertResult'];
export type BranchMergeRevertError = components['schemas']['BranchMergeRevertError'];
export type MergeRevertRecord = components['schemas']['MergeRevertRecord'];
export type MergeRevertConflict = components['schemas']['MergeRevertConflict'];
export type MergeRevertResolution = components['schemas']['MergeRevertResolution'];
export type MergeRevertResolutionEntry = components['schemas']['MergeRevertResolutionEntry'];
export type MergeRevertBlocker = components['schemas']['MergeRevertBlocker'];
export type MergeRevertUnsupportedRecord = components['schemas']['MergeRevertUnsupportedRecord'];
export type BranchEvidenceCoverage = components['schemas']['BranchEvidenceCoverage'];
export type BranchChangedFact = components['schemas']['BranchChangedFact'];
export type BranchHealth = components['schemas']['BranchHealth'];
export type BranchValidationIssue = components['schemas']['BranchValidationIssue'];
export type BranchQualityIssue = components['schemas']['BranchQualityIssue'];
export type BranchDuplicatePair = components['schemas']['BranchDuplicatePair'];
/**
 * The side that wins for one entity - `'branch' | 'main'`. Derived from the
 * generated entry rather than hand-written so it cannot drift from the spec's
 * enum, and so a review UI can type its selection state without restating it.
 */
export type MergeResolution = MergeResolutionEntry['resolution'];
/** The `ChangeEntry` carried by `BranchComparisonResult`. */
export type BranchChangeEntry = components['schemas']['ChangeEntry'];

// Re-export Research Snapshot types from generated file (single source of truth)
export type Snapshot = components['schemas']['Snapshot'];
export type SnapshotCreate = components['schemas']['SnapshotCreate'];
export type SnapshotList = components['schemas']['SnapshotList'];
export type SnapshotComparisonResult = components['schemas']['SnapshotComparisonResult'];
export type SnapshotCurrentComparisonResult =
	components['schemas']['SnapshotCurrentComparisonResult'];

const API_BASE = '/api/v1';

/**
 * Called when a request comes back 401: the session expired or was revoked.
 * The auth store registers it to show the sign-in page; it lives here, like
 * the branch scope below, so `request()` never imports the store.
 */
let onUnauthorized: (() => void) | null = null;

/** Register what to do when the server says the session is gone. */
export function setUnauthorizedHandler(handler: (() => void) | null): void {
	onUnauthorized = handler;
}

/**
 * The `ApiError` a failed response carries, read from its JSON body. Every
 * request path, the JSON helper and the raw `fetch` calls alike, builds its
 * error here, so a 401 `UNAUTHENTICATED` always reaches `onUnauthorized`.
 */
async function responseError(response: Response): Promise<ApiError> {
	const error: ApiError = await response.json().catch(() => ({
		code: 'UNKNOWN_ERROR',
		message: response.statusText
	}));
	error.status = response.status;
	if (response.status === 401 && error.code === 'UNAUTHENTICATED') {
		onUnauthorized?.();
	}
	return error;
}

// ---------------------------------------------------------------------------
// Research branch scoping
// ---------------------------------------------------------------------------

/**
 * The active research branch id, or null for the mainline.
 *
 * It lives here rather than in `activeBranch.svelte.ts` so that `request()`
 * never has to import the store: the store imports this module, and the reverse
 * edge would be a circular import.
 */
let activeBranchId: string | null = null;

/** Point every branch-scoped request at `branchId`, or at the mainline when null. */
export function setClientBranch(branchId: string | null): void {
	activeBranchId = branchId;
}

/** The branch id currently scoping requests, or null for the mainline. */
export function getClientBranch(): string | null {
	return activeBranchId;
}

const UUID_SEGMENT = '[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}';

/**
 * One non-empty path segment of free text — a surname or a place name, already
 * percent-encoded by the caller. Unlike `{id}` segments these are not UUIDs, so
 * they cannot be pinned to a shape; excluding `/` is what keeps the pattern
 * honest, since an encoded name never contains a literal slash (`encodeURIComponent`
 * emits `%2F`) and a longer path must not collapse into a one-segment match.
 */
const TEXT_SEGMENT = '[^/]+';

/**
 * The operations that declare the `?branch=` (`branchScope`) parameter in
 * `internal/api/openapi.yaml`.
 *
 * The parameter is declared **per operation, not per path**, so this table
 * matches on method as well: two methods on one path need not agree.
 *
 * `{id}` segments are matched as UUIDs rather than as `[^/]+` so that the real
 * two-segment literal routes — `GET /persons/duplicates` and
 * `POST /persons/merge` — cannot be mistaken for `/persons/{id}`.
 *
 * The table covers the #669 vertical slice (persons, person names, families,
 * family children, pedigree), the browse and map aggregates that #676
 * sub-issue A (#756) fanned out over, the person/family facts of
 * sub-issue B (#757) — the cemetery index and the association endpoints — and
 * the evidence of sub-issue C (#758): sources (including search), citations
 * and notes, and the media of sub-issue D (#759): metadata CRUD, the person's
 * media list and upload, and the content and thumbnail reads. Person and
 * family history follow the branch (#824); source history stays mainline-only.
 * Restore points and rollback carry the scope only to be refused: rollback is
 * mainline-only for every entity (ADR-005). Search, the families list, the
 * group sheet, the Ahnentafel, descendancy and the relationship calculator
 * follow the branch too (#829), and so do research snapshots (#839): a
 * snapshot marks a position in one branch's view, so the list, create,
 * delete and both comparisons carry the scope. The quality overview behind
 * `/analytics` follows the branch too (#894), and so do duplicate detection
 * and its "not a duplicate" decisions (#1036). The
 * aggregates own no `branch_id` of their own — they read the overlay — so
 * scoping them is exactly this parameter and nothing else.
 *
 * Read models and operations still answering only from the mainline, and
 * therefore absent here on purpose: brick walls (event-sourced since #802, but
 * not branch-scoped yet — follow-up under #676), the entities that stay main-only
 * by decision (submitters, repositories, LDS ordinances — ADR-005), GEDCOM
 * import and export, the JSON/CSV exports, the global and source history, and
 * the other quality, statistics and discovery checks computed over the mainline.
 * Pages showing them render `MainlineNotice.svelte` or withdraw the control. Grow this table one operation at a time as the spec
 * grows, and never by blanket-appending the parameter to every request.
 *
 * `client.test.ts` parses `openapi.yaml` and fails if the two disagree in
 * either direction, so adding `branchScope` to an operation without adding it
 * here is a red test rather than a silent mainline read.
 */
const BRANCH_SCOPED_OPERATIONS: ReadonlyArray<{
	readonly methods: readonly string[];
	readonly pattern: RegExp;
}> = [
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/persons$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}$`) },
	{ methods: ['POST'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/relatives$`) },
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/names$`) },
	{
		methods: ['PUT', 'DELETE'],
		pattern: new RegExp(`^/persons/${UUID_SEGMENT}/names/${UUID_SEGMENT}$`)
	},
	// GET /families (the list) follows the branch since #829.
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/families$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/families/${UUID_SEGMENT}$`) },
	{ methods: ['POST'], pattern: new RegExp(`^/families/${UUID_SEGMENT}/children$`) },
	{
		methods: ['DELETE'],
		pattern: new RegExp(`^/families/${UUID_SEGMENT}/children/${UUID_SEGMENT}$`)
	},
	{ methods: ['GET'], pattern: new RegExp(`^/pedigree/${UUID_SEGMENT}$`) },
	// Search and the kinship reads (#829): the header SearchBox, PersonSelector
	// and /search, the group sheet, the Ahnentafel (JSON and text), descendancy
	// and the relationship calculator.
	{ methods: ['GET'], pattern: new RegExp('^/search$') },
	{ methods: ['GET'], pattern: new RegExp(`^/families/${UUID_SEGMENT}/group-sheet$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/ahnentafel/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/descendancy/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/tree/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/relationship/${UUID_SEGMENT}/${UUID_SEGMENT}$`) },
	// The quality overview (#894): the analytics page's totals follow the branch.
	{ methods: ['GET'], pattern: new RegExp('^/quality/overview$') },
	// Person merge (#834): a merge made on a branch lands there only.
	{ methods: ['POST'], pattern: new RegExp('^/persons/merge$') },
	{ methods: ['POST'], pattern: new RegExp('^/persons/merge/batch$') },
	// Duplicate detection and "not a duplicate" decisions (#1036): the pairs
	// are found in the branch's view, and a dismissal or restore made on a
	// branch lands there only.
	{ methods: ['GET'], pattern: new RegExp('^/persons/duplicates$') },
	{ methods: ['GET'], pattern: new RegExp('^/persons/duplicates/dismissed$') },
	{
		methods: ['POST', 'DELETE'],
		pattern: new RegExp(`^/persons/duplicates/${UUID_SEGMENT}/${UUID_SEGMENT}/dismiss$`)
	},
	{ methods: ['POST'], pattern: new RegExp('^/persons/duplicates/dismiss/batch$') },
	// Browse and map aggregates (#756), plus the cemetery index (#757).
	{ methods: ['GET'], pattern: new RegExp('^/browse/surnames$') },
	{ methods: ['GET'], pattern: new RegExp(`^/browse/surnames/${TEXT_SEGMENT}/persons$`) },
	{ methods: ['GET'], pattern: new RegExp('^/browse/places$') },
	{ methods: ['GET'], pattern: new RegExp(`^/browse/places/${UUID_SEGMENT}/persons$`) },
	{ methods: ['GET'], pattern: new RegExp('^/browse/cemeteries$') },
	{ methods: ['GET'], pattern: new RegExp(`^/browse/cemeteries/${TEXT_SEGMENT}/persons$`) },
	{ methods: ['GET'], pattern: new RegExp('^/map/locations$') },
	// The places in use (#1734): a place named only on a branch is in use there.
	{ methods: ['GET'], pattern: new RegExp('^/places$') },
	{ methods: ['GET'], pattern: new RegExp(`^/places/${UUID_SEGMENT}$`) },
	// The no-coordinates worklist (#1561) reads the same records.
	{ methods: ['GET'], pattern: new RegExp('^/places/unmapped$') },
	// Person/family facts (#757).
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/associations$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/associations/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/associations$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/families/${UUID_SEGMENT}/associations$`) },
	// Life event lists (#1620) and writes (#1360).
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/life-events$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/historical-events$`) },
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/families/${UUID_SEGMENT}/life-events$`) },
	{ methods: ['PUT', 'DELETE'], pattern: new RegExp(`^/life-events/${UUID_SEGMENT}$`) },
	// Evidence (#758): sources, citations and notes.
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/sources$') },
	{ methods: ['GET'], pattern: new RegExp('^/sources/search$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/sources/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/sources/${UUID_SEGMENT}/citations$`) },
	{ methods: ['POST'], pattern: new RegExp('^/citations$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/citations/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/citations/${UUID_SEGMENT}/format$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/citations$`) },
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/notes$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/notes/${UUID_SEGMENT}$`) },
	// Media metadata (#759). The file bytes are shared with the mainline, but the
	// content and thumbnail reads still take the scope: a branch-deleted item
	// must 404 there too.
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/media$`) },
	// The family and source media lists (#1505) and uploads (#1538) follow the
	// branch as the person's do.
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/families/${UUID_SEGMENT}/media$`) },
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/sources/${UUID_SEGMENT}/media$`) },
	// The media items that show no file, of every owner (#1579).
	{ methods: ['GET'], pattern: new RegExp('^/media/awaiting-file$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/media/${UUID_SEGMENT}$`) },
	// PUT declares the scope only so the server can REFUSE it (409
	// `attach_mainline_only`): an attach stays mainline-only.
	{ methods: ['GET', 'PUT'], pattern: new RegExp(`^/media/${UUID_SEGMENT}/content$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/media/${UUID_SEGMENT}/thumbnail$`) },
	// The owners a linked item shows in (#1868). POST declares the scope only so
	// the server can REFUSE it (409 `link_mainline_only`): linking is mainline-only.
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/media/${UUID_SEGMENT}/links$`) },
	// Photo tags (ADR-015).
	{ methods: ['GET', 'POST'], pattern: new RegExp(`^/media/${UUID_SEGMENT}/tags$`) },
	{ methods: ['PUT', 'DELETE'], pattern: new RegExp(`^/media/${UUID_SEGMENT}/tags/${UUID_SEGMENT}$`) },
	// GPS artifacts (#760): evidence analyses, evidence conflicts, research logs
	// and proof summaries.
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/evidence-analyses$') },
	{ methods: ['GET'], pattern: new RegExp('^/evidence-analyses/by-fact$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/evidence-analyses/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp('^/evidence-conflicts$') },
	{ methods: ['GET'], pattern: new RegExp(`^/evidence-conflicts/${UUID_SEGMENT}$`) },
	{ methods: ['POST'], pattern: new RegExp(`^/evidence-conflicts/${UUID_SEGMENT}/resolve$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/evidence-conflicts/by-subject/${UUID_SEGMENT}$`) },
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/research-logs$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/research-logs/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/research-logs/by-subject/${UUID_SEGMENT}$`) },
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/proof-summaries$') },
	{ methods: ['GET'], pattern: new RegExp('^/proof-summaries/by-fact$') },
	{ methods: ['GET', 'PUT', 'DELETE'], pattern: new RegExp(`^/proof-summaries/${UUID_SEGMENT}$`) },
	// Person and family history (#823, #824): the branch's view of the stream,
	// each entry labelled with its `origin` (the branch's own, or inherited from
	// the mainline).
	{ methods: ['GET'], pattern: new RegExp(`^/persons/${UUID_SEGMENT}/history$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/families/${UUID_SEGMENT}/history$`) },
	// Restore points and rollback declare the scope only so the server can
	// REFUSE it (409 `rollback_mainline_only`, #824): rollback stays mainline-only
	// (ADR-005). The pages hide these controls on a branch; forwarding the scope
	// makes any call that slips through fail instead of rewriting the mainline.
	{
		methods: ['GET'],
		pattern: new RegExp(
			`^/(persons|families|sources|citations|media)/${UUID_SEGMENT}/restore-points$`
		)
	},
	{
		methods: ['POST'],
		pattern: new RegExp(`^/(persons|families|sources|citations|media)/${UUID_SEGMENT}/rollback$`)
	},
	// Research snapshots (#839): a snapshot marks (branch, position), so every
	// snapshot operation answers for the active branch's snapshots only, and a
	// comparison reads the branch's view of the log.
	{ methods: ['GET', 'POST'], pattern: new RegExp('^/snapshots$') },
	{ methods: ['GET', 'DELETE'], pattern: new RegExp(`^/snapshots/${UUID_SEGMENT}$`) },
	{ methods: ['GET'], pattern: new RegExp(`^/snapshots/${UUID_SEGMENT}/compare-current$`) },
	{
		methods: ['GET'],
		pattern: new RegExp(`^/snapshots/${UUID_SEGMENT}/compare/${UUID_SEGMENT}$`)
	}
];

/**
 * True when `method path` is one of the operations that accepts `?branch=`.
 * Exported for unit testing — the allowlist is the safety property that keeps
 * the client from sending a scope parameter an endpoint would reject or ignore.
 */
export function isBranchScopedRequest(method: string, path: string): boolean {
	const pathname = path.split('?')[0];
	const verb = method.toUpperCase();
	return BRANCH_SCOPED_OPERATIONS.some(
		(op) => op.methods.includes(verb) && op.pattern.test(pathname)
	);
}

/**
 * Append `?branch=<id>` when a branch is active and the operation accepts it.
 * With no active branch the path is returned untouched — not one byte of a
 * mainline request changes.
 */
function withBranchScope(method: string, path: string): string {
	if (activeBranchId === null || !isBranchScopedRequest(method, path)) {
		return path;
	}
	// A caller that names a branch explicitly (e.g. the branch page reading the
	// branch it shows, whichever one is active) keeps its own scope.
	if (/[?&]branch=/.test(path)) {
		return path;
	}
	const separator = path.includes('?') ? '&' : '?';
	return `${path}${separator}branch=${encodeURIComponent(activeBranchId)}`;
}

type BranchWriteListener = (branchId: string) => void;
const branchWriteListeners = new Set<BranchWriteListener>();

/**
 * Subscribe to successful writes that landed on the active branch. The branch
 * banner uses it to re-read its "main moved" counts (#837): a write to a new
 * entity on the branch changes which of main's changes Compare will list.
 * Returns the unsubscribe function.
 */
export function onBranchWrite(listener: BranchWriteListener): () => void {
	branchWriteListeners.add(listener);
	return () => {
		branchWriteListeners.delete(listener);
	};
}

/**
 * Tell subscribers a write succeeded on `branchId`, if `method path` was a
 * branch-scoped write. Reads and mainline requests notify nobody. The id is the
 * scope the request was sent with, captured before it went out, so a scope
 * switch mid-flight cannot mislabel it.
 */
function notifyBranchWrite(branchId: string | null, method: string, path: string): void {
	if (branchId === null || method.toUpperCase() === 'GET' || !isBranchScopedRequest(method, path)) {
		return;
	}
	for (const listener of branchWriteListeners) {
		listener(branchId);
	}
}

// Types generated from the OpenAPI schemas (single source of truth). Several
// keep the names the client used before it adopted the generated types.
type Schemas = components['schemas'];

// Enumerations, mirrored from internal/domain/enums.go by the spec.
export type Gender = Schemas['Gender'];
export type RelationType = Schemas['RelationType'];
export type ChildRelationType = Schemas['ChildRelationType'];
export type SourceType = Schemas['SourceType'];
export type SourceQuality = Schemas['SourceQuality'];
export type InformantType = Schemas['InformantType'];
export type EvidenceType = Schemas['EvidenceType'];
export type MediaType = Schemas['MediaType'];
export type NameType = Schemas['NameType'];
export type ResearchStatus = Schemas['ResearchStatus'];
export type ConflictStatus = Schemas['ConflictStatus'];
export type ResearchOutcome = Schemas['ResearchOutcome'];
export type ResearchLogSubjectType = Schemas['ResearchLogSubjectType'];
export type FactType = Schemas['FactType'];

export type GenDate = Schemas['GenDate'];

// Persons and families
export type Person = Schemas['Person'];
export type PersonCreate = Schemas['PersonCreate'];
export type PersonUpdate = Schemas['PersonUpdate'];
export type PersonSummary = Schemas['PersonSummary'];
export type PersonDetail = Schemas['PersonDetail'];
export type PersonList = Schemas['PersonList'];
export type FamilySummary = Schemas['FamilySummary'];
/** A GEDCOM 7.0 external identifier (EXID) with a server-resolved label and, for recognized systems, a URL. */
export type ExternalLink = Schemas['ExternalLink'];
export type Family = Schemas['Family'];
export type FamilyCreate = Schemas['FamilyCreate'];
export type FamilyUpdate = Schemas['FamilyUpdate'];
export type FamilyChild = Schemas['FamilyChild'];
export type FamilyDetail = Schemas['FamilyDetail'];
export type FamilyList = Schemas['FamilyList'];
export type AddChild = Schemas['AddChild'];
export type RelativeRelation = Schemas['RelativeRelation'];
export type AddRelativeRequest = Schemas['AddRelativeRequest'];
export type AddRelativeResponse = Schemas['AddRelativeResponse'];

// Family group sheet
export type GroupSheetCitation = Schemas['GroupSheetCitation'];
export type GroupSheetEvent = Schemas['GroupSheetEvent'];
export type GroupSheetPerson = Schemas['GroupSheetPerson'];
export type GroupSheetChild = Schemas['GroupSheetChild'];
export type FamilyGroupSheet = Schemas['FamilyGroupSheet'];

// Charts
export type PedigreeNode = Schemas['PedigreeNode'];
export type Pedigree = Schemas['Pedigree'];
export type SpouseInfo = Schemas['SpouseInfo'];
export type DescendancyNode = Schemas['DescendancyNode'];
export type Descendancy = Schemas['Descendancy'];
export type TreeNode = Schemas['TreeNode'];
export type FamilyTree = Schemas['FamilyTree'];

// Search
export type SearchResult = Schemas['SearchResult'];
export type SearchResults = Schemas['SearchResults'];

// GEDCOM import and export
export type ImportWarning = Schemas['ImportWarning'];
export type ImportError = Schemas['ImportError'];
export type ImportResult = Schemas['ImportResult'];
export type ImportNotKept = Schemas['ImportNotKept'];
/** A GEDCOM import the server runs apart from the request that started it (#2120). */
export type GedcomImport = Schemas['GedcomImport'];
export type GedcomImportProgress = Schemas['GedcomImportProgress'];
export type ExportEstimate = Schemas['ExportEstimate'];
export type ExportPreview = Schemas['ExportPreview'];
export type DataLossItem = Schemas['DataLossItem'];
/** GEDCOM versions the export/preview endpoints accept. */
export type GedcomVersion = NonNullable<
	NonNullable<operations['exportGedcom']['parameters']['query']>['version']
>;

// Client-side progress reports for streamed exports (not an API schema).
export interface ExportProgress {
	phase: string;
	current: number;
	total: number;
	percentage: number;
}

/** The API's error body, plus the HTTP status the client saw it with. */
export type ApiError = Schemas['Error'] & { status?: number };

// Accounts and sign-in (ADR-007)
export type Account = Schemas['Account'];
export type AuthStatus = Schemas['AuthStatus'];
export type SetupRequest = Schemas['SetupRequest'];
export type SignInRequest = Schemas['SignInRequest'];
export type AccountUpdate = Schemas['AccountUpdate'];
export type AcceptInviteRequest = Schemas['AcceptInviteRequest'];
export type PasswordResetRequest = Schemas['PasswordResetRequest'];
export type User = Schemas['User'];
export type UserUpdate = Schemas['UserUpdate'];
export type PrivacySettings = Schemas['PrivacySettings'];
export type About = Schemas['About'];
export type UpdateStatus = Schemas['UpdateStatus'];
export type BackupCheck = Schemas['BackupCheck'];
export type BackupSettings = Schemas['BackupSettings'];
export type EmptyTreeResult = Schemas['EmptyTreeResult'];
export type LivingOverride = Schemas['LivingOverride'];
export type AccountLink = Schemas['AccountLink'];
export type APIToken = Schemas['APIToken'];
export type CreatedAPIToken = Schemas['CreatedAPIToken'];
export type PendingInvite = Schemas['PendingInvite'];
export type PendingPasswordReset = Schemas['PendingPasswordReset'];
export type AuthAuditEntry = Schemas['AuthAuditEntry'];
export type AuthAuditList = Schemas['AuthAuditList'];

// GPS evidence: analyses, conflicts, research logs and proof summaries
export type EvidenceAnalysisResponse = Schemas['EvidenceAnalysis'];
export type EvidenceAnalysisCreateRequest = Schemas['EvidenceAnalysisCreate'];
export type EvidenceAnalysisUpdateRequest = Schemas['EvidenceAnalysisUpdate'];
export type EvidenceAnalysisListResponse = Schemas['EvidenceAnalysisList'];
export type EvidenceConflictResponse = Schemas['EvidenceConflict'];
export type EvidenceConflictResolveRequest = Schemas['EvidenceConflictResolve'];
export type EvidenceConflictListResponse = Schemas['EvidenceConflictList'];
export type ResearchLogResponse = Schemas['ResearchLog'];
export type ResearchLogCreateRequest = Schemas['ResearchLogCreate'];
export type ResearchLogUpdateRequest = Schemas['ResearchLogUpdate'];
export type ResearchLogListResponse = Schemas['ResearchLogList'];
export type ProofSummaryResponse = Schemas['ProofSummary'];
export type ProofSummaryCreateRequest = Schemas['ProofSummaryCreate'];
export type ProofSummaryUpdateRequest = Schemas['ProofSummaryUpdate'];
export type ProofSummaryListResponse = Schemas['ProofSummaryList'];

// Sources and citations
export type Source = Schemas['Source'];
export type SourceDetail = Schemas['SourceDetail'];
export type SourceListResponse = Schemas['SourceList'];
export type CreateSourceRequest = Schemas['SourceCreate'];
export type UpdateSourceRequest = Schemas['SourceUpdate'];
export type SourceSearchResponse = Schemas['SourceSearchResults'];
export type Citation = Schemas['Citation'];
export type CitationListResponse = Schemas['CitationList'];
export type CreateCitationRequest = Schemas['CitationCreate'];
export type UpdateCitationRequest = Schemas['CitationUpdate'];

// Person names
export type PersonName = Schemas['PersonName'];
export type PersonNameCreate = Schemas['PersonNameCreate'];
export type PersonNameUpdate = Schemas['PersonNameUpdate'];
export type PersonNameList = Schemas['PersonNameList'];
export type LifeEvent = Schemas['LifeEvent'];
export type LifeEventList = Schemas['LifeEventList'];
export type LifeEventCreate = Schemas['LifeEventCreate'];
export type LifeEventUpdate = Schemas['LifeEventUpdate'];
export type HistoricalEvent = Schemas['HistoricalEvent'];
export type HistoricalEventList = Schemas['HistoricalEventList'];
export type HistoricalEventCategory = Schemas['HistoricalEventCategory'];
export type HistoricalEventCreate = Schemas['HistoricalEventCreate'];
export type HistoricalEventUpdate = Schemas['HistoricalEventUpdate'];
export type PersonHistoricalEvents = Schemas['PersonHistoricalEvents'];
export type Association = Schemas['Association'];

// Media
export type Media = Schemas['Media'];
export type MediaFile = Schemas['MediaFile'];
export type MediaLink = Schemas['MediaLink'];
export type MediaListResponse = Schemas['MediaList'];
/** A media item that shows no file, with its owner's name (#1579). */
export type MediaAwaitingFile = Schemas['MediaAwaitingFile'];
export type MediaAwaitingFileList = Schemas['MediaAwaitingFileList'];
export type MediaUpdate = Schemas['MediaUpdate'];
/** An upload's marks (MediaUpload): create it private, or as the person's profile photo (#1924). */
export interface MediaUploadOptions {
	private?: boolean;
	profilePhoto?: boolean;
}
/** A box on a photo naming the person in it, in pixels of the original image (ADR-015). */
export type MediaTag = Schemas['MediaTag'];
export type MediaTagCreate = Schemas['MediaTagCreate'];
export type MediaTagUpdate = Schemas['MediaTagUpdate'];

/**
 * Whether a media item is a reference only: it names files (`files`) but has
 * no content, stored or in the server's media library, so its content and
 * thumbnail are not found (#1477). An upload always stores content.
 */
export function isReferenceOnly(media: Media): boolean {
	return !media.has_content;
}

/**
 * The image types a browser can draw. A TIFF is stored as an image, but Chrome
 * and Firefox cannot draw one (#2038), so it is left out: it is shown by its
 * thumbnail and offered as a download. A type not listed here is not drawn.
 */
export const BROWSER_IMAGE_TYPES: readonly string[] = ['image/jpeg', 'image/png', 'image/gif', 'image/webp'];

/** Whether a browser can show a file of this type as an image. */
export function isBrowserImage(mimeType: string): boolean {
	return BROWSER_IMAGE_TYPES.includes(mimeType);
}

/**
 * The label a media item is shown by: its title, else the base name of its
 * filename or first file path, else "Untitled". An item imported from GEDCOM
 * may have no title (#1975); the label is only shown, never saved as one.
 */
export function mediaLabel(media: Pick<Media, 'title' | 'filename' | 'files'>): string {
	if (media.title) return media.title;
	const path = media.filename || media.files?.[0]?.path || '';
	return path.split(/[\\/]/).pop() || 'Untitled';
}

/** How many files an item has: more than one only for an imported record that names several (#2250). */
export function mediaFileCount(media: Pick<Media, 'files'>): number {
	return Math.max(media.files?.length ?? 0, 1);
}

/** The query that picks a file of a media item. A file after the first is always the media library's. */
function mediaFileQuery(fromLibrary?: boolean, file = 1): string {
	if (file > 1) return `?file=${file}`;
	return fromLibrary ? '?library=1' : '';
}

/** The owners of media links named as a list, "A, B and C" (#1868). */
export function linkOwnerNames(links: readonly MediaLink[]): string {
	const names = links.map((l) => l.name || 'an unnamed record');
	return new Intl.ListFormat('en', { style: 'long', type: 'conjunction' }).format(names);
}

// Relationship calculator
export type RelationshipPathNode = Schemas['RelationshipPathNode'];
export type RelationshipPath = Schemas['RelationshipPath'];
export type RelationshipResult = Schemas['RelationshipResult'];

// Site settings
export type HomePerson = Schemas['HomePerson'];

// Browse indexes, map and brick walls
export type SurnameIndexResponse = Schemas['SurnameIndexResponse'];
export type SurnameEntry = Schemas['SurnameEntry'];
export type LetterCount = Schemas['LetterCount'];
export type PlaceIndexResponse = Schemas['PlaceIndexResponse'];
export type PlaceEntry = Schemas['PlaceEntry'];
export type Place = Schemas['Place'];
export type PlaceList = Schemas['PlaceList'];
export type PlaceAliasEntry = Schemas['PlaceAliasEntry'];
export type PlaceUpdate = Schemas['PlaceUpdate'];
export type UnmappedPlace = Schemas['UnmappedPlace'];
export type UnmappedPlaceList = Schemas['UnmappedPlaceList'];
export type PlaceSuggestion = Schemas['PlaceSuggestion'];
export type PlaceSuggestionList = Schemas['PlaceSuggestionList'];
export type CemeteryIndexResponse = Schemas['CemeteryIndexResponse'];
export type CemeteryEntry = Schemas['CemeteryEntry'];
export type MapLocationsResponse = Schemas['MapLocationsResponse'];
export type MapLocation = Schemas['MapLocation'];
export type CoordinateOrigin = Schemas['CoordinateOrigin'];
export type CoordinateSource = Schemas['CoordinateSource'];
export type MatchPrecision = Schemas['MatchPrecision'];
export type GeocodeCandidate = Schemas['GeocodeCandidate'];
export type GeocodeCandidateList = Schemas['GeocodeCandidateList'];
export type BrickWallEntry = Schemas['BrickWallEntry'];
export type BrickWallsResponse = Schemas['BrickWallsResponse'];

// Discovery feed
export type DiscoverySuggestion = Schemas['DiscoverySuggestion'];
export type DiscoveryFeedResponse = Schemas['DiscoveryFeedResponse'];

// History
export type FieldChange = Schemas['FieldChange'];
export type ChangeEntry = Schemas['ChangeEntry'];
export type ChangeHistoryResponse = Schemas['ChangeHistoryResponse'];
export type GlobalChangeHistoryResponse = Schemas['GlobalChangeHistoryResponse'];

/**
 * The genealogy API.
 *
 * ## Ambient branch scope
 *
 * Many of the methods below are **branch-scoped**: they answer from, and
 * write to, whichever research branch is currently active rather than the
 * mainline. That branch is module-level state, set by
 * `setClientBranch`/`getClientBranch` and driven in practice by `switchBranch`
 * in `#lib/stores/activeBranch.svelte.js`. Nothing about a call site shows it —
 * `api.getPerson(id)` returns branch or mainline data depending on state some
 * other file set, so a scoped method's result is only as well-defined as the
 * scope in force when it runs.
 *
 * `BRANCH_SCOPED_OPERATIONS` above is the authoritative list, mirrored from the
 * `branchScope` parameter in `internal/api/openapi.yaml` and pinned to it by a
 * test in `client.test.ts`. Every other method here is mainline-only whatever
 * branch is active — including the brick-wall setters, whose pages therefore
 * withdraw their controls while a branch is active. The
 * restore-point and rollback methods forward the scope only for the server to
 * refuse it (rollback is mainline-only, ADR-005), so their pages withdraw those
 * controls too. Individual scoped methods are marked below.
 */
class ApiClient {
	private async request<T>(
		method: string,
		path: string,
		body?: unknown,
		headers?: Record<string, string>
	): Promise<T> {
		const scope = activeBranchId;
		const url = `${API_BASE}${withBranchScope(method, path)}`;
		const options: RequestInit = {
			method,
			headers: {
				'Content-Type': 'application/json',
				...headers
			}
		};

		if (body !== undefined) {
			options.body = JSON.stringify(body);
		}

		const response = await fetch(url, options);

		if (!response.ok) {
			throw await responseError(response);
		}

		notifyBranchWrite(scope, method, path);

		if (response.status === 204) {
			return undefined as T;
		}

		return response.json();
	}

	/**
	 * Execute a request with automatic retry on a stale-version 409.
	 * Person sub-resources share the Person aggregate's version counter,
	 * so conflicts between unrelated operations are common. A simple
	 * retry usually succeeds because the backend re-reads the current version.
	 * Any other 409 is a refusal (such as deleting the primary name, #1106),
	 * which a retry cannot change, so it is thrown as it came.
	 */
	private async requestWithConflictRetry<T>(
		method: string,
		path: string,
		body?: unknown,
		headers?: Record<string, string>
	): Promise<T> {
		try {
			return await this.request<T>(method, path, body, headers);
		} catch (error) {
			if (isVersionConflict(error)) {
				await new Promise((resolve) => setTimeout(resolve, 100));
				try {
					return await this.request<T>(method, path, body, headers);
				} catch (retryError) {
					const retryApiError = retryError as ApiError;
					if (isVersionConflict(retryApiError)) {
						retryApiError.message =
							'This record was modified by another operation. Please try again.';
						retryApiError.code = 'CONFLICT_RETRY_FAILED';
					}
					throw retryApiError;
				}
			}
			throw error;
		}
	}

	// Auth endpoints (ADR-007)
	async getAuthStatus(): Promise<AuthStatus> {
		return this.request<AuthStatus>('GET', '/auth/status');
	}

	async signIn(input: SignInRequest): Promise<Account> {
		return this.request<Account>('POST', '/auth/sign-in', input);
	}

	async setupOwner(input: SetupRequest): Promise<Account> {
		return this.request<Account>('POST', '/auth/setup', input);
	}

	async signOut(): Promise<void> {
		return this.request<void>('POST', '/auth/sign-out');
	}

	async updateCurrentAccount(input: AccountUpdate): Promise<Account> {
		return this.request<Account>('PATCH', '/auth/me', input);
	}

	// The signed-in user's API tokens (#1416)
	async listAPITokens(): Promise<APIToken[]> {
		return (await this.request<Schemas['APITokenList']>('GET', '/auth/me/tokens')).items;
	}

	async createAPIToken(name: string): Promise<CreatedAPIToken> {
		return this.request<CreatedAPIToken>('POST', '/auth/me/tokens', { name });
	}

	async revokeAPIToken(id: string): Promise<void> {
		return this.request<void>('DELETE', `/auth/me/tokens/${encodeURIComponent(id)}`);
	}

	async acceptInvite(input: AcceptInviteRequest): Promise<Account> {
		return this.request<Account>('POST', '/auth/invites/accept', input);
	}

	async resetPassword(input: PasswordResetRequest): Promise<void> {
		return this.request<void>('POST', '/auth/password-reset', input);
	}

	// User management (owner only)
	async listUsers(): Promise<User[]> {
		return (await this.request<Schemas['UserList']>('GET', '/users')).items;
	}

	async updateUser(id: string, input: UserUpdate): Promise<User> {
		return this.request<User>('PATCH', `/users/${encodeURIComponent(id)}`, input);
	}

	/** This server's release, shaped by the caller's role (#2112). */
	async getAbout(): Promise<About> {
		return this.request<About>('GET', '/about');
	}

	async getPrivacySettings(): Promise<PrivacySettings> {
		return this.request<PrivacySettings>('GET', '/settings/privacy');
	}

	async updatePrivacySettings(settings: PrivacySettings): Promise<PrivacySettings> {
		return this.request<PrivacySettings>('PUT', '/settings/privacy', settings);
	}

	/** What backups hold, as the owner chose (#2249). */
	async getBackupSettings(): Promise<BackupSettings> {
		return this.request<BackupSettings>('GET', '/settings/backup');
	}

	async updateBackupSettings(settings: BackupSettings): Promise<BackupSettings> {
		return this.request<BackupSettings>('PUT', '/settings/backup', settings);
	}

	/**
	 * Whether the owner's backup archive (#15) can be made: resolves when it
	 * can, and rejects with the refusal's reason, such as a database that needs
	 * `myfamily rebuild`, when it cannot (#1833). It says how many media files
	 * the archive would lack. The archive itself is a plain link (backupUrl), so
	 * the browser streams it to disk. Mainline only: the operation takes no
	 * branch scope. A `full` backup carries the uploads whatever the backup
	 * settings say.
	 */
	async checkBackup(full = false): Promise<BackupCheck> {
		return this.request<BackupCheck>('GET', `/backup/check${full ? '?full=true' : ''}`);
	}

	/** The owner's backup archive, `full` as for checkBackup, for a download link (#1833). */
	backupUrl(full = false): string {
		return `${API_BASE}/backup${full ? '?full=true' : ''}`;
	}

	/**
	 * Empty the tree before a fresh import (#1869): remove every genealogy
	 * record and keep the accounts, API tokens and settings. Owner only;
	 * `confirm` is the phrase the owner typed. Resolves with what the tree
	 * held. Mainline only: the operation takes no branch scope.
	 */
	async emptyTree(confirm: string): Promise<EmptyTreeResult> {
		return this.request<EmptyTreeResult>('POST', '/tree/empty', { confirm });
	}

	async createInvite(role: User['role']): Promise<AccountLink> {
		return this.request<AccountLink>('POST', '/invites', { role });
	}

	/** A user's API tokens, for an owner (#1681). */
	async listUserAPITokens(userId: string): Promise<APIToken[]> {
		return (await this.request<Schemas['APITokenList']>('GET', `/users/${encodeURIComponent(userId)}/tokens`)).items;
	}

	async revokeUserAPIToken(userId: string, tokenId: string): Promise<void> {
		return this.request<void>(
			'DELETE',
			`/users/${encodeURIComponent(userId)}/tokens/${encodeURIComponent(tokenId)}`
		);
	}

	async createPasswordReset(id: string): Promise<AccountLink> {
		return this.request<AccountLink>('POST', `/users/${encodeURIComponent(id)}/password-reset`);
	}

	async listInvites(): Promise<PendingInvite[]> {
		return (await this.request<Schemas['PendingInviteList']>('GET', '/invites')).items;
	}

	async revokeInvite(id: string): Promise<void> {
		return this.request<void>('DELETE', `/invites/${encodeURIComponent(id)}`);
	}

	async listPasswordResets(): Promise<PendingPasswordReset[]> {
		return (await this.request<Schemas['PendingPasswordResetList']>('GET', '/password-resets')).items;
	}

	async revokePasswordReset(id: string): Promise<void> {
		return this.request<void>('DELETE', `/password-resets/${encodeURIComponent(id)}`);
	}

	/** Pages by cursor: pass a page's `next_cursor` as `cursor` for the page after it. */
	async listAuthAudit(params: { limit?: number; cursor?: string } = {}): Promise<AuthAuditList> {
		const searchParams = new URLSearchParams();
		if (params.limit !== undefined) searchParams.set('limit', String(params.limit));
		if (params.cursor !== undefined) searchParams.set('cursor', params.cursor);
		const query = searchParams.toString();
		return this.request<AuthAuditList>('GET', `/auth-audit${query ? `?${query}` : ''}`);
	}

	// Person endpoints
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async listPersons(params?: {
		limit?: number;
		offset?: number;
		sort?: 'surname' | 'given_name' | 'birth_date' | 'updated_at';
		order?: 'asc' | 'desc';
		research_status?: ResearchStatus | 'unset' | 'unassessed';
	}): Promise<PersonList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.sort) searchParams.set('sort', params.sort);
		if (params?.order) searchParams.set('order', params.order);
		if (params?.research_status) searchParams.set('research_status', params.research_status);

		const query = searchParams.toString();
		return this.request<PersonList>('GET', `/persons${query ? `?${query}` : ''}`);
	}

	/**
	 * Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`),
	 * unless `options.branch` names the branch to read instead - the branch
	 * research editor reads people as the branch it edits sees them, whichever
	 * branch is active.
	 */
	async getPerson(id: string, options?: { branch?: string }): Promise<PersonDetail> {
		const query = options?.branch ? `?branch=${encodeURIComponent(options.branch)}` : '';
		return this.request<PersonDetail>('GET', `/persons/${id}${query}`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async createPerson(data: PersonCreate): Promise<Person> {
		return this.request<Person>('POST', '/persons', data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async addPersonRelative(id: string, data: AddRelativeRequest): Promise<AddRelativeResponse> {
		return this.request<AddRelativeResponse>('POST', `/persons/${id}/relatives`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async updatePerson(id: string, data: PersonUpdate): Promise<Person> {
		return this.request<Person>('PUT', `/persons/${id}`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async deletePerson(id: string): Promise<void> {
		return this.request<void>('DELETE', `/persons/${id}`);
	}

	// Family endpoints
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async listFamilies(params?: { limit?: number; offset?: number }): Promise<FamilyList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<FamilyList>('GET', `/families${query ? `?${query}` : ''}`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getFamily(id: string): Promise<FamilyDetail> {
		return this.request<FamilyDetail>('GET', `/families/${id}`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async createFamily(data: FamilyCreate): Promise<Family> {
		return this.request<Family>('POST', '/families', data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async updateFamily(id: string, data: FamilyUpdate): Promise<Family> {
		return this.request<Family>('PUT', `/families/${id}`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async deleteFamily(id: string): Promise<void> {
		return this.request<void>('DELETE', `/families/${id}`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async addChildToFamily(familyId: string, data: AddChild): Promise<FamilyChild> {
		return this.request<FamilyChild>('POST', `/families/${familyId}/children`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async removeChildFromFamily(familyId: string, personId: string): Promise<void> {
		return this.request<void>('DELETE', `/families/${familyId}/children/${personId}`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getFamilyGroupSheet(id: string): Promise<FamilyGroupSheet> {
		return this.request<FamilyGroupSheet>('GET', `/families/${id}/group-sheet`);
	}

	// Pedigree endpoint
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getPedigree(personId: string, generations?: number): Promise<Pedigree> {
		const params = generations ? `?generations=${generations}` : '';
		return this.request<Pedigree>('GET', `/pedigree/${personId}${params}`);
	}

	// Ahnentafel endpoint
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getAhnentafel(personId: string, generations?: number): Promise<AhnentafelResponse> {
		const params = generations ? `?generations=${generations}` : '';
		return this.request<AhnentafelResponse>('GET', `/ahnentafel/${personId}${params}`);
	}

	/**
	 * Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`).
	 * Fetched directly because the body is text, so the scope is added here.
	 */
	async getAhnentafelText(personId: string, generations?: number): Promise<string> {
		const params = new URLSearchParams();
		params.set('format', 'text');
		if (generations) params.set('generations', generations.toString());

		const response = await fetch(
			`${API_BASE}${withBranchScope('GET', `/ahnentafel/${personId}?${params.toString()}`)}`
		);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	// Descendancy endpoint
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getDescendancy(personId: string, generations?: number): Promise<Descendancy> {
		const params = generations ? `?generations=${generations}` : '';
		return this.request<Descendancy>('GET', `/descendancy/${personId}${params}`);
	}

	// Unified Tree endpoint
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getTree(personId: string, generations?: number): Promise<FamilyTree> {
		const params = generations ? `?generations=${generations}` : '';
		return this.request<FamilyTree>('GET', `/tree/${personId}${params}`);
	}

	// Search endpoint
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async searchPersons(params: {
		q?: string;
		fuzzy?: boolean;
		soundex?: boolean;
		birth_date_from?: string;
		birth_date_to?: string;
		death_date_from?: string;
		death_date_to?: string;
		birth_place?: string;
		death_place?: string;
		sort?: 'relevance' | 'name' | 'birth_date' | 'death_date';
		order?: 'asc' | 'desc';
		limit?: number;
		offset?: number;
	}): Promise<SearchResults> {
		const searchParams = new URLSearchParams();
		if (params.q) searchParams.set('q', params.q);
		if (params.fuzzy) searchParams.set('fuzzy', 'true');
		if (params.soundex) searchParams.set('soundex', 'true');
		if (params.birth_date_from) searchParams.set('birth_date_from', params.birth_date_from);
		if (params.birth_date_to) searchParams.set('birth_date_to', params.birth_date_to);
		if (params.death_date_from) searchParams.set('death_date_from', params.death_date_from);
		if (params.death_date_to) searchParams.set('death_date_to', params.death_date_to);
		if (params.birth_place) searchParams.set('birth_place', params.birth_place);
		if (params.death_place) searchParams.set('death_place', params.death_place);
		if (params.sort) searchParams.set('sort', params.sort);
		if (params.order) searchParams.set('order', params.order);
		if (params.limit) searchParams.set('limit', params.limit.toString());
		if (params.offset) searchParams.set('offset', params.offset.toString());

		return this.request<SearchResults>('GET', `/search?${searchParams.toString()}`);
	}

	// GEDCOM endpoints
	async importGedcom(file: File): Promise<ImportResult> {
		const formData = new FormData();
		formData.append('file', file);

		const response = await fetch(`${API_BASE}/gedcom/import`, {
			method: 'POST',
			body: formData
		});

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.json();
	}

	/**
	 * Start importing a GEDCOM file on the server and return the running
	 * import at once (#2120). The import goes on if the page is closed; read
	 * how it is getting on with `getGedcomImport` or `getLatestGedcomImport`.
	 * A 409 `import_running` means another import is running.
	 */
	async startGedcomImport(file: File): Promise<GedcomImport> {
		const formData = new FormData();
		formData.append('file', file);

		const response = await fetch(`${API_BASE}/gedcom/imports`, {
			method: 'POST',
			body: formData
		});

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.json();
	}

	/** An import: its progress while it runs, its result or error once it ended. */
	async getGedcomImport(id: string): Promise<GedcomImport> {
		return this.request<GedcomImport>('GET', `/gedcom/imports/${encodeURIComponent(id)}`);
	}

	/** The import started last, or null when the server has run none. */
	async getLatestGedcomImport(): Promise<GedcomImport | null> {
		try {
			return await this.request<GedcomImport>('GET', '/gedcom/imports/latest');
		} catch (e) {
			if ((e as ApiError).status === 404) return null;
			throw e;
		}
	}

	async exportGedcom(version?: GedcomVersion): Promise<string> {
		const query = version ? `?version=${encodeURIComponent(version)}` : '';
		const response = await fetch(`${API_BASE}/gedcom/export${query}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	/**
	 * Preview a GEDCOM export at the given version, reporting any data loss,
	 * without producing a file. Backed by a full server-side export build, so
	 * call it when the resolved version selection changes — not on every
	 * keystroke or render. Pass an AbortSignal to cancel a superseded request.
	 */
	async previewGedcomExport(version?: GedcomVersion, signal?: AbortSignal): Promise<ExportPreview> {
		const query = version ? `?version=${encodeURIComponent(version)}` : '';
		const response = await fetch(`${API_BASE}/gedcom/export/preview${query}`, { signal });

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.json();
	}

	async exportTree(): Promise<string> {
		const response = await fetch(`${API_BASE}/export/tree`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async exportPersons(format: 'json' | 'csv', fields?: string[]): Promise<string> {
		const params = new URLSearchParams({ format });
		if (fields?.length) params.set('fields', fields.join(','));

		const response = await fetch(`${API_BASE}/export/persons?${params}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async exportFamilies(format: 'json' | 'csv', fields?: string[]): Promise<string> {
		const params = new URLSearchParams({ format });
		if (fields?.length) params.set('fields', fields.join(','));

		const response = await fetch(`${API_BASE}/export/families?${params}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async exportSources(format: 'json' | 'csv', fields?: string[]): Promise<string> {
		const params = new URLSearchParams({ format });
		if (fields?.length) params.set('fields', fields.join(','));

		const response = await fetch(`${API_BASE}/export/sources?${params}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async exportCitations(format: 'json' | 'csv', fields?: string[]): Promise<string> {
		const params = new URLSearchParams({ format });
		if (fields?.length) params.set('fields', fields.join(','));

		const response = await fetch(`${API_BASE}/export/citations?${params}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async exportEvents(format: 'json' | 'csv', fields?: string[]): Promise<string> {
		const params = new URLSearchParams({ format });
		if (fields?.length) params.set('fields', fields.join(','));

		const response = await fetch(`${API_BASE}/export/events?${params}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async exportAttributes(format: 'json' | 'csv', fields?: string[]): Promise<string> {
		const params = new URLSearchParams({ format });
		if (fields?.length) params.set('fields', fields.join(','));

		const response = await fetch(`${API_BASE}/export/attributes?${params}`);

		if (!response.ok) {
			throw await responseError(response);
		}

		return response.text();
	}

	async getExportEstimate(): Promise<ExportEstimate> {
		return this.request<ExportEstimate>('GET', '/export/estimate');
	}

	// Source endpoints
	async listSources(params?: {
		limit?: number;
		offset?: number;
		sort?: string;
		order?: 'asc' | 'desc';
		q?: string;
	}): Promise<SourceListResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.sort) searchParams.set('sort', params.sort);
		if (params?.order) searchParams.set('order', params.order);
		if (params?.q) searchParams.set('q', params.q);

		const query = searchParams.toString();
		return this.request<SourceListResponse>('GET', `/sources${query ? `?${query}` : ''}`);
	}

	async getSource(id: string): Promise<SourceDetail> {
		return this.request<SourceDetail>('GET', `/sources/${id}`);
	}

	async createSource(data: CreateSourceRequest): Promise<Source> {
		return this.request<Source>('POST', '/sources', data);
	}

	async updateSource(id: string, data: UpdateSourceRequest): Promise<Source> {
		return this.request<Source>('PUT', `/sources/${id}`, data);
	}

	async deleteSource(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/sources/${id}?version=${version}`);
	}

	// Repository endpoints
	async listRepositories(params?: {
		limit?: number;
		offset?: number;
		sort?: 'name' | 'updated_at';
		order?: 'asc' | 'desc';
	}): Promise<RepositoryList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.sort) searchParams.set('sort', params.sort);
		if (params?.order) searchParams.set('order', params.order);

		const query = searchParams.toString();
		return this.request<RepositoryList>('GET', `/repositories${query ? `?${query}` : ''}`);
	}

	async getRepository(id: string): Promise<RepositoryDetail> {
		return this.request<RepositoryDetail>('GET', `/repositories/${id}`);
	}

	async createRepository(data: RepositoryCreate): Promise<Repository> {
		return this.request<Repository>('POST', '/repositories', data);
	}

	async updateRepository(id: string, data: RepositoryUpdate): Promise<Repository> {
		return this.request<Repository>('PUT', `/repositories/${id}`, data);
	}

	async deleteRepository(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/repositories/${id}?version=${version}`);
	}

	async searchSources(q: string, limit?: number): Promise<SourceSearchResponse> {
		const searchParams = new URLSearchParams();
		searchParams.set('q', q);
		if (limit) searchParams.set('limit', limit.toString());

		return this.request<SourceSearchResponse>('GET', `/sources/search?${searchParams.toString()}`);
	}

	// Citation endpoints
	async getPersonCitations(personId: string): Promise<CitationListResponse> {
		return this.request<CitationListResponse>('GET', `/persons/${personId}/citations`);
	}

	async createCitation(data: CreateCitationRequest): Promise<Citation> {
		return this.request<Citation>('POST', '/citations', data);
	}

	async updateCitation(id: string, data: UpdateCitationRequest): Promise<Citation> {
		return this.request<Citation>('PUT', `/citations/${id}`, data);
	}

	async deleteCitation(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/citations/${id}?version=${version}`);
	}

	// Citation template endpoints
	async listCitationTemplates(sourceType?: SourceType): Promise<CitationTemplateList> {
		const params = sourceType ? `?source_type=${encodeURIComponent(sourceType)}` : '';
		return this.request<CitationTemplateList>('GET', `/citation-templates${params}`);
	}

	async getCitationTemplate(id: string): Promise<CitationTemplate> {
		return this.request<CitationTemplate>('GET', `/citation-templates/${encodeURIComponent(id)}`);
	}

	async formatCitation(id: string): Promise<FormattedCitation> {
		return this.request<FormattedCitation>('GET', `/citations/${id}/format`);
	}

	async previewCitationTemplate(
		templateId: string,
		fields: Record<string, string>
	): Promise<FormattedCitation> {
		return this.request<FormattedCitation>(
			'POST',
			`/citation-templates/${encodeURIComponent(templateId)}/preview`,
			{ fields }
		);
	}

	// Life event endpoints (#1620): ordered by date, earliest first, undated last.
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getPersonLifeEvents(personId: string): Promise<LifeEventList> {
		return this.request<LifeEventList>('GET', `/persons/${personId}/life-events`);
	}

	/**
	 * The historical events of a person's lifetime and countries (#1032,
	 * ADR-012), from the set that ships with the app. Branch-scoped: honors
	 * the active branch (see `BRANCH_SCOPED_OPERATIONS`).
	 */
	async getPersonHistoricalEvents(personId: string): Promise<PersonHistoricalEvents> {
		return this.request<PersonHistoricalEvents>('GET', `/persons/${personId}/historical-events`);
	}

	/**
	 * Every historical event, bundled and entered for this tree, with the
	 * bundled ones hidden for the tree marked `hidden` (#1893). Main-only.
	 */
	async listHistoricalEvents(): Promise<HistoricalEventList> {
		return this.request<HistoricalEventList>('GET', '/historical-events');
	}

	async createHistoricalEvent(data: HistoricalEventCreate): Promise<HistoricalEvent> {
		return this.request<HistoricalEvent>('POST', '/historical-events', data);
	}

	async updateHistoricalEvent(id: string, data: HistoricalEventUpdate): Promise<HistoricalEvent> {
		return this.request<HistoricalEvent>('PUT', `/historical-events/${id}`, data);
	}

	async deleteHistoricalEvent(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/historical-events/${id}?version=${version}`);
	}

	/** Hides a bundled event for this tree, or shows it again (#1893). */
	async setBundledHistoricalEventHidden(id: string, hidden: boolean): Promise<void> {
		return this.request<void>(hidden ? 'PUT' : 'DELETE', `/historical-events/bundled/${encodeURIComponent(id)}/hidden`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getFamilyLifeEvents(familyId: string): Promise<LifeEventList> {
		return this.request<LifeEventList>('GET', `/families/${familyId}/life-events`);
	}

	// Association endpoints: a person's lists those it owns and those naming it
	// as associate, a family's its own (#2330) and those under its events (#1981).
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getPersonAssociations(personId: string): Promise<Association[]> {
		return this.request<Association[]>('GET', `/persons/${personId}/associations`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getFamilyAssociations(familyId: string): Promise<Association[]> {
		return this.request<Association[]>('GET', `/families/${familyId}/associations`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async createPersonLifeEvent(personId: string, data: LifeEventCreate): Promise<LifeEvent> {
		return this.request<LifeEvent>('POST', `/persons/${personId}/life-events`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async createFamilyLifeEvent(familyId: string, data: LifeEventCreate): Promise<LifeEvent> {
		return this.request<LifeEvent>('POST', `/families/${familyId}/life-events`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async updateLifeEvent(id: string, data: LifeEventUpdate): Promise<LifeEvent> {
		return this.request<LifeEvent>('PUT', `/life-events/${id}`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async deleteLifeEvent(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/life-events/${id}?version=${version}`);
	}

	// PersonName endpoints
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getPersonNames(personId: string): Promise<PersonNameList> {
		return this.request<PersonNameList>('GET', `/persons/${personId}/names`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async addPersonName(personId: string, data: PersonNameCreate): Promise<PersonName> {
		return this.requestWithConflictRetry<PersonName>('POST', `/persons/${personId}/names`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async updatePersonName(personId: string, nameId: string, data: PersonNameUpdate): Promise<PersonName> {
		return this.requestWithConflictRetry<PersonName>('PUT', `/persons/${personId}/names/${nameId}`, data);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async deletePersonName(personId: string, nameId: string): Promise<void> {
		return this.requestWithConflictRetry<void>('DELETE', `/persons/${personId}/names/${nameId}`);
	}

	// Media endpoints
	async listPersonMedia(
		personId: string,
		params?: { limit?: number; offset?: number }
	): Promise<MediaListResponse> {
		return this.listOwnerMedia('persons', personId, params);
	}

	async listFamilyMedia(
		familyId: string,
		params?: { limit?: number; offset?: number }
	): Promise<MediaListResponse> {
		return this.listOwnerMedia('families', familyId, params);
	}

	async listSourceMedia(
		sourceId: string,
		params?: { limit?: number; offset?: number }
	): Promise<MediaListResponse> {
		return this.listOwnerMedia('sources', sourceId, params);
	}

	private async listOwnerMedia(
		collection: 'persons' | 'families' | 'sources',
		ownerId: string,
		params?: { limit?: number; offset?: number }
	): Promise<MediaListResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<MediaListResponse>('GET', `/${collection}/${ownerId}/media${query ? `?${query}` : ''}`);
	}

	/** The media items of every owner that show no file (#1579). Branch-scoped: honors the active branch. */
	async listMediaAwaitingFile(params: { limit: number; offset: number }): Promise<MediaAwaitingFileList> {
		return this.request<MediaAwaitingFileList>('GET', `/media/awaiting-file?limit=${params.limit}&offset=${params.offset}`);
	}

	async uploadPersonMedia(
		personId: string,
		file: File,
		title: string,
		description?: string,
		mediaType?: MediaType,
		options?: MediaUploadOptions
	): Promise<Media> {
		return this.uploadOwnerMedia('persons', personId, file, title, description, mediaType, options);
	}

	async uploadFamilyMedia(
		familyId: string,
		file: File,
		title: string,
		description?: string,
		mediaType?: MediaType,
		options?: MediaUploadOptions
	): Promise<Media> {
		return this.uploadOwnerMedia('families', familyId, file, title, description, mediaType, options);
	}

	async uploadSourceMedia(
		sourceId: string,
		file: File,
		title: string,
		description?: string,
		mediaType?: MediaType,
		options?: MediaUploadOptions
	): Promise<Media> {
		return this.uploadOwnerMedia('sources', sourceId, file, title, description, mediaType, options);
	}

	private async uploadOwnerMedia(
		collection: 'persons' | 'families' | 'sources',
		ownerId: string,
		file: File,
		title: string,
		description?: string,
		mediaType?: MediaType,
		options?: MediaUploadOptions
	): Promise<Media> {
		const formData = new FormData();
		formData.append('file', file);
		formData.append('title', title);
		if (description) formData.append('description', description);
		if (mediaType) formData.append('media_type', mediaType);
		if (options?.private) formData.append('private', 'true');
		if (options?.profilePhoto) formData.append('profile_photo', 'true');

		// Raw fetch (multipart), so the branch scope is applied here rather than by
		// request().
		const scope = activeBranchId;
		const mediaPath = `/${collection}/${ownerId}/media`;
		const response = await fetch(`${API_BASE}${withBranchScope('POST', mediaPath)}`, {
			method: 'POST',
			body: formData
		});

		if (!response.ok) {
			throw await responseError(response);
		}

		notifyBranchWrite(scope, 'POST', mediaPath);
		return response.json();
	}

	/**
	 * Upload the file of a reference-only item in place (#1504). Mainline only:
	 * the operation takes no branch scope.
	 */
	async attachMediaContent(id: string, file: File): Promise<Media> {
		const formData = new FormData();
		formData.append('file', file);
		const response = await fetch(`${API_BASE}/media/${id}/content`, {
			method: 'PUT',
			body: formData
		});
		if (!response.ok) {
			throw await responseError(response);
		}
		return response.json();
	}

	async getMedia(id: string): Promise<Media> {
		return this.request<Media>('GET', `/media/${id}`);
	}

	async updateMedia(id: string, data: MediaUpdate): Promise<Media> {
		return this.request<Media>('PUT', `/media/${id}`, data);
	}

	/**
	 * Delete a media item. An item linked to other owners (#1868) is unlinked from
	 * its own owner only, unless `everywhere` deletes it from all of them.
	 */
	async deleteMedia(id: string, version: number, options: { everywhere?: boolean } = {}): Promise<void> {
		const everywhere = options.everywhere ? '&everywhere=true' : '';
		return this.request<void>('DELETE', `/media/${id}?version=${version}${everywhere}`);
	}

	/** The owners that show a media item, its own first (#1868). */
	async listMediaLinks(id: string): Promise<MediaLink[]> {
		return (await this.request<Schemas['MediaLinkList']>('GET', `/media/${id}/links`)).items;
	}

	/** Link a media item to another owner without uploading it again (#1868); returns that owner's item. */
	async linkMedia(id: string, data: Schemas['MediaLinkCreate']): Promise<Media> {
		return this.request<Media>('POST', `/media/${id}/links`, data);
	}

	// Photo tags (ADR-015)
	async listMediaTags(mediaId: string): Promise<MediaTag[]> {
		return (await this.request<Schemas['MediaTagList']>('GET', `/media/${mediaId}/tags`)).items;
	}

	async createMediaTag(mediaId: string, data: MediaTagCreate): Promise<MediaTag> {
		return this.request<MediaTag>('POST', `/media/${mediaId}/tags`, data);
	}

	async updateMediaTag(mediaId: string, tagId: string, data: MediaTagUpdate): Promise<MediaTag> {
		return this.request<MediaTag>('PUT', `/media/${mediaId}/tags/${tagId}`, data);
	}

	async deleteMediaTag(mediaId: string, tagId: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/media/${mediaId}/tags/${tagId}?version=${version}`);
	}

	// URL builders for <img src> and download links, which bypass request(): they
	// carry the active branch scope themselves (#759). fromLibrary is the item's
	// `from_library`: attaching a file to such an item changes its image, and a
	// page shows an image it has already loaded again under the same URL, even one
	// sent with no-store. The server ignores the parameter.
	/** `file` is the position, from 1, of one of an item's several files (#2250); omitted, the first. */
	getMediaContentUrl(id: string, fromLibrary?: boolean, file?: number): string {
		return `${API_BASE}${withBranchScope('GET', `/media/${id}/content${mediaFileQuery(fromLibrary, file)}`)}`;
	}

	/** `file` is as for `getMediaContentUrl`. */
	getMediaThumbnailUrl(id: string, fromLibrary?: boolean, file?: number): string {
		return `${API_BASE}${withBranchScope('GET', `/media/${id}/thumbnail${mediaFileQuery(fromLibrary, file)}`)}`;
	}

	/**
	 * Whether the server has lost the file of an item that stores one (404
	 * `file_missing`, ADR-020 §5). An `<img>` or a link cannot tell that from
	 * any other failure. The file itself is not read.
	 */
	async isMediaFileMissing(id: string): Promise<boolean> {
		const response = await fetch(this.getMediaContentUrl(id));
		if (response.ok) {
			await response.body?.cancel();
			return false;
		}
		return (await responseError(response)).code === 'file_missing';
	}

	// History endpoints
	async getGlobalHistory(params?: {
		entity_type?: string;
		from?: string;
		to?: string;
		limit?: number;
		/** The id of the last entry received; the change log pages by it for every reader (ADR-008 §5). */
		after?: string;
	}): Promise<GlobalChangeHistoryResponse> {
		const searchParams = new URLSearchParams();
		if (params?.entity_type) searchParams.set('entity_type', params.entity_type);
		if (params?.from) searchParams.set('from', params.from);
		if (params?.to) searchParams.set('to', params.to);
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.after) searchParams.set('after', params.after);

		const query = searchParams.toString();
		return this.request<GlobalChangeHistoryResponse>('GET', `/history${query ? `?${query}` : ''}`);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getPersonHistory(
		personId: string,
		params?: { limit?: number; offset?: number }
	): Promise<ChangeHistoryResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<ChangeHistoryResponse>(
			'GET',
			`/persons/${personId}/history${query ? `?${query}` : ''}`
		);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getFamilyHistory(
		familyId: string,
		params?: { limit?: number; offset?: number }
	): Promise<ChangeHistoryResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<ChangeHistoryResponse>(
			'GET',
			`/families/${familyId}/history${query ? `?${query}` : ''}`
		);
	}

	async getSourceHistory(
		sourceId: string,
		params?: { limit?: number; offset?: number }
	): Promise<ChangeHistoryResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<ChangeHistoryResponse>(
			'GET',
			`/sources/${sourceId}/history${query ? `?${query}` : ''}`
		);
	}

	// Browse endpoints
	async getSurnameIndex(letter?: string): Promise<SurnameIndexResponse> {
		const params = letter ? `?letter=${encodeURIComponent(letter)}` : '';
		return this.request<SurnameIndexResponse>('GET', `/browse/surnames${params}`);
	}

	async getPersonsBySurname(
		surname: string,
		params?: { limit?: number; offset?: number }
	): Promise<PersonList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<PersonList>(
			'GET',
			`/browse/surnames/${encodeURIComponent(surname)}/persons${query ? `?${query}` : ''}`
		);
	}

	/** The places directly under the place with ID `parentId`, or the top level. */
	async getPlaceHierarchy(parentId?: string): Promise<PlaceIndexResponse> {
		const params = parentId ? `?parent=${encodeURIComponent(parentId)}` : '';
		return this.request<PlaceIndexResponse>('GET', `/browse/places${params}`);
	}

	/** The people whose birth or death place is the place with ID `placeId` or beneath it. */
	async getPersonsByPlace(
		placeId: string,
		params?: { limit?: number; offset?: number }
	): Promise<PersonList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<PersonList>(
			'GET',
			`/browse/places/${encodeURIComponent(placeId)}/persons${query ? `?${query}` : ''}`
		);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async listPlaces(params?: { limit?: number; offset?: number }): Promise<PlaceList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		const query = searchParams.toString();
		return this.request<PlaceList>('GET', `/places${query ? `?${query}` : ''}`);
	}

	/**
	 * The places with records that have no coordinates (ADR-009 §9), with the
	 * pairs other records there carry. Branch-scoped: honors the active branch.
	 */
	async listUnmappedPlaces(): Promise<UnmappedPlaceList> {
		return this.request<UnmappedPlaceList>('GET', '/places/unmapped');
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getPlace(id: string): Promise<Place> {
		return this.request<Place>('GET', `/places/${encodeURIComponent(id)}`);
	}

	/**
	 * Candidate coordinates for a place name from the server's geocoder
	 * (#1562), best match first. Writes nothing. Off unless the server enables
	 * it (`geocoder_enabled` in `GET /config`): then it fails with
	 * `geocoder_disabled`; a provider failure is `geocoder_error` (502) and a
	 * busy or slow one `geocoder_timeout` (504).
	 */
	async geocodePlace(name: string): Promise<GeocodeCandidateList> {
		return this.request<GeocodeCandidateList>('GET', `/geocode?q=${encodeURIComponent(name)}`);
	}

	/**
	 * Set or clear a place's name, pair or parent (ADR-009 §2). Mainline only.
	 * Not retried on a stale version: the caller shows what changed (#1815).
	 */
	async updatePlace(id: string, update: PlaceUpdate): Promise<Place> {
		return this.request<Place>('PUT', `/places/${encodeURIComponent(id)}`, update);
	}

	/** Join a place to `targetId` as its alias (ADR-009 §3). Mainline only. */
	async aliasPlace(id: string, targetId: string, version: number): Promise<Place> {
		return this.request<Place>('PUT', `/places/${encodeURIComponent(id)}/alias`, {
			target_id: targetId,
			version
		});
	}

	/** Separate a place from the place it is an alias of. Mainline only. */
	async unaliasPlace(id: string, version: number): Promise<Place> {
		return this.request<Place>('DELETE', `/places/${encodeURIComponent(id)}/alias?version=${version}`);
	}

	/** Pairs of mainline places that may be one place (#1741). Editor only. */
	async listPlaceSuggestions(): Promise<PlaceSuggestionList> {
		return this.request<PlaceSuggestionList>('GET', '/places/suggestions');
	}

	/** Say that place `id` is not place `otherId`, so the pair is not suggested again. */
	async dismissPlaceSuggestion(id: string, otherId: string): Promise<void> {
		return this.request<void>('POST', `/places/${encodeURIComponent(id)}/dismissals`, {
			other_id: otherId
		});
	}

	async getCemeteryIndex(): Promise<CemeteryIndexResponse> {
		return this.request<CemeteryIndexResponse>('GET', '/browse/cemeteries');
	}

	async getPersonsByCemetery(
		place: string,
		params?: { limit?: number; offset?: number }
	): Promise<PersonList> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<PersonList>(
			'GET',
			`/browse/cemeteries/${encodeURIComponent(place)}/persons${query ? `?${query}` : ''}`
		);
	}

	// Map endpoints
	async getMapLocations(): Promise<MapLocationsResponse> {
		return this.request<MapLocationsResponse>('GET', '/map/locations');
	}

	// Brick wall endpoints
	async getBrickWalls(includeResolved?: boolean): Promise<BrickWallsResponse> {
		const params = includeResolved ? '?include_resolved=true' : '';
		return this.request<BrickWallsResponse>('GET', `/browse/brick-walls${params}`);
	}

	async setPersonBrickWall(personId: string, note: string): Promise<void> {
		return this.request<void>('PUT', `/persons/${encodeURIComponent(personId)}/brick-wall`, {
			note
		});
	}

	async resolvePersonBrickWall(personId: string): Promise<void> {
		return this.request<void>('DELETE', `/persons/${encodeURIComponent(personId)}/brick-wall`);
	}

	// Relationship endpoint
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async getRelationship(personId1: string, personId2: string): Promise<RelationshipResult> {
		return this.request<RelationshipResult>(
			'GET',
			`/relationship/${encodeURIComponent(personId1)}/${encodeURIComponent(personId2)}`
		);
	}

	// Home person ("me"): one site-wide setting, read from the mainline
	async getHomePerson(): Promise<HomePerson> {
		return this.request<HomePerson>('GET', '/settings/home-person');
	}

	async setHomePerson(personId: string): Promise<HomePerson> {
		return this.request<HomePerson>('PUT', '/settings/home-person', { person_id: personId });
	}

	async clearHomePerson(): Promise<void> {
		return this.request<void>('DELETE', '/settings/home-person');
	}

	// Rollback endpoints
	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async getPersonRestorePoints(
		personId: string,
		params?: { limit?: number; offset?: number }
	): Promise<RestorePointsResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<RestorePointsResponse>(
			'GET',
			`/persons/${personId}/restore-points${query ? `?${query}` : ''}`
		);
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async rollbackPerson(personId: string, targetVersion: number): Promise<RollbackResponse> {
		return this.request<RollbackResponse>('POST', `/persons/${personId}/rollback`, {
			target_version: targetVersion
		});
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async getFamilyRestorePoints(
		familyId: string,
		params?: { limit?: number; offset?: number }
	): Promise<RestorePointsResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<RestorePointsResponse>(
			'GET',
			`/families/${familyId}/restore-points${query ? `?${query}` : ''}`
		);
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async rollbackFamily(familyId: string, targetVersion: number): Promise<RollbackResponse> {
		return this.request<RollbackResponse>('POST', `/families/${familyId}/rollback`, {
			target_version: targetVersion
		});
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async getSourceRestorePoints(
		sourceId: string,
		params?: { limit?: number; offset?: number }
	): Promise<RestorePointsResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<RestorePointsResponse>(
			'GET',
			`/sources/${sourceId}/restore-points${query ? `?${query}` : ''}`
		);
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async rollbackSource(sourceId: string, targetVersion: number): Promise<RollbackResponse> {
		return this.request<RollbackResponse>('POST', `/sources/${sourceId}/rollback`, {
			target_version: targetVersion
		});
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async getCitationRestorePoints(
		citationId: string,
		params?: { limit?: number; offset?: number }
	): Promise<RestorePointsResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<RestorePointsResponse>(
			'GET',
			`/citations/${citationId}/restore-points${query ? `?${query}` : ''}`
		);
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async rollbackCitation(citationId: string, targetVersion: number): Promise<RollbackResponse> {
		return this.request<RollbackResponse>('POST', `/citations/${citationId}/rollback`, {
			target_version: targetVersion
		});
	}

	/** Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`). */
	async getMediaRestorePoints(
		mediaId: string,
		params?: { limit?: number; offset?: number }
	): Promise<RestorePointsResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<RestorePointsResponse>(
			'GET',
			`/media/${mediaId}/restore-points${query ? `?${query}` : ''}`
		);
	}

	/**
	 * Restores an item a person merge dropped, too (#2077).
	 * Mainline-only: on an active branch the server refuses it (409 `rollback_mainline_only`).
	 */
	async rollbackMedia(mediaId: string, targetVersion: number): Promise<RollbackResponse> {
		return this.request<RollbackResponse>('POST', `/media/${mediaId}/rollback`, {
			target_version: targetVersion
		});
	}

	// Discovery feed endpoint
	async getDiscoveryFeed(limit?: number): Promise<DiscoveryFeedResponse> {
		const params = limit != null ? `?limit=${limit}` : '';
		return this.request<DiscoveryFeedResponse>('GET', `/analytics/discovery${params}`);
	}

	// Evidence Analysis endpoints
	async listEvidenceAnalyses(params?: {
		limit?: number;
		offset?: number;
		sort?: string;
		order?: 'asc' | 'desc';
	}): Promise<EvidenceAnalysisListResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.sort) searchParams.set('sort', params.sort);
		if (params?.order) searchParams.set('order', params.order);

		const query = searchParams.toString();
		return this.request<EvidenceAnalysisListResponse>(
			'GET',
			`/evidence-analyses${query ? `?${query}` : ''}`
		);
	}

	async createEvidenceAnalysis(
		data: EvidenceAnalysisCreateRequest
	): Promise<EvidenceAnalysisResponse> {
		return this.request<EvidenceAnalysisResponse>('POST', '/evidence-analyses', data);
	}

	async getEvidenceAnalysis(id: string): Promise<EvidenceAnalysisResponse> {
		return this.request<EvidenceAnalysisResponse>('GET', `/evidence-analyses/${id}`);
	}

	async updateEvidenceAnalysis(
		id: string,
		data: EvidenceAnalysisUpdateRequest
	): Promise<EvidenceAnalysisResponse> {
		return this.request<EvidenceAnalysisResponse>('PUT', `/evidence-analyses/${id}`, data);
	}

	async deleteEvidenceAnalysis(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/evidence-analyses/${id}?version=${version}`);
	}

	async getAnalysesByFact(
		factType: FactType,
		subjectId: string
	): Promise<EvidenceAnalysisResponse[]> {
		const params = new URLSearchParams({ factType, subjectId });
		return this.request<EvidenceAnalysisResponse[]>(
			'GET',
			`/evidence-analyses/by-fact?${params.toString()}`
		);
	}

	// Evidence Conflict endpoints
	async listEvidenceConflicts(params?: {
		limit?: number;
		offset?: number;
		status?: ConflictStatus;
	}): Promise<EvidenceConflictListResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.status) searchParams.set('status', params.status);

		const query = searchParams.toString();
		return this.request<EvidenceConflictListResponse>(
			'GET',
			`/evidence-conflicts${query ? `?${query}` : ''}`
		);
	}

	async getEvidenceConflict(id: string): Promise<EvidenceConflictResponse> {
		return this.request<EvidenceConflictResponse>('GET', `/evidence-conflicts/${id}`);
	}

	async resolveEvidenceConflict(
		id: string,
		data: EvidenceConflictResolveRequest
	): Promise<EvidenceConflictResponse> {
		return this.request<EvidenceConflictResponse>(
			'POST',
			`/evidence-conflicts/${id}/resolve`,
			data
		);
	}

	async getConflictsBySubject(subjectId: string): Promise<EvidenceConflictResponse[]> {
		return this.request<EvidenceConflictResponse[]>(
			'GET',
			`/evidence-conflicts/by-subject/${subjectId}`
		);
	}

	// Research Log endpoints
	async listResearchLogs(params?: {
		limit?: number;
		offset?: number;
		sort?: string;
		order?: 'asc' | 'desc';
	}): Promise<ResearchLogListResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.sort) searchParams.set('sort', params.sort);
		if (params?.order) searchParams.set('order', params.order);

		const query = searchParams.toString();
		return this.request<ResearchLogListResponse>(
			'GET',
			`/research-logs${query ? `?${query}` : ''}`
		);
	}

	async createResearchLog(data: ResearchLogCreateRequest): Promise<ResearchLogResponse> {
		return this.request<ResearchLogResponse>('POST', '/research-logs', data);
	}

	async getResearchLog(id: string): Promise<ResearchLogResponse> {
		return this.request<ResearchLogResponse>('GET', `/research-logs/${id}`);
	}

	async updateResearchLog(
		id: string,
		data: ResearchLogUpdateRequest
	): Promise<ResearchLogResponse> {
		return this.request<ResearchLogResponse>('PUT', `/research-logs/${id}`, data);
	}

	async deleteResearchLog(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/research-logs/${id}?version=${version}`);
	}

	async getResearchLogsBySubject(subjectId: string): Promise<ResearchLogResponse[]> {
		return this.request<ResearchLogResponse[]>(
			'GET',
			`/research-logs/by-subject/${subjectId}`
		);
	}

	// Proof Summary endpoints
	async listProofSummaries(params?: {
		limit?: number;
		offset?: number;
		sort?: string;
		order?: 'asc' | 'desc';
		/**
		 * Read this branch's view instead of the active scope - the branch page
		 * lists the proof summaries of the branch it shows, which need not be
		 * the active one.
		 */
		branch?: string;
	}): Promise<ProofSummaryListResponse> {
		const searchParams = new URLSearchParams();
		if (params?.branch) searchParams.set('branch', params.branch);
		if (params?.limit) searchParams.set('limit', params.limit.toString());
		if (params?.offset) searchParams.set('offset', params.offset.toString());
		if (params?.sort) searchParams.set('sort', params.sort);
		if (params?.order) searchParams.set('order', params.order);

		const query = searchParams.toString();
		return this.request<ProofSummaryListResponse>(
			'GET',
			`/proof-summaries${query ? `?${query}` : ''}`
		);
	}

	async createProofSummary(data: ProofSummaryCreateRequest): Promise<ProofSummaryResponse> {
		return this.request<ProofSummaryResponse>('POST', '/proof-summaries', data);
	}

	async getProofSummary(id: string): Promise<ProofSummaryResponse> {
		return this.request<ProofSummaryResponse>('GET', `/proof-summaries/${id}`);
	}

	async updateProofSummary(
		id: string,
		data: ProofSummaryUpdateRequest
	): Promise<ProofSummaryResponse> {
		return this.request<ProofSummaryResponse>('PUT', `/proof-summaries/${id}`, data);
	}

	async deleteProofSummary(id: string, version: number): Promise<void> {
		return this.request<void>('DELETE', `/proof-summaries/${id}?version=${version}`);
	}

	async getProofSummaryByFact(
		factType: FactType,
		subjectId: string
	): Promise<ProofSummaryResponse[]> {
		const params = new URLSearchParams({ factType, subjectId });
		return this.request<ProofSummaryResponse[]>(
			'GET',
			`/proof-summaries/by-fact?${params.toString()}`
		);
	}

	// Quality / validation endpoints
	async getQualityOverview(): Promise<QualityOverview> {
		return this.request<QualityOverview>('GET', '/quality/overview');
	}

	async getValidationIssues(params?: {
		severity?: 'error' | 'warning' | 'info';
		limit?: number;
		offset?: number;
	}): Promise<ValidationIssuesResponse> {
		const searchParams = new URLSearchParams();
		if (params?.severity) searchParams.set('severity', params.severity);
		if (params?.limit != null) searchParams.set('limit', params.limit.toString());
		if (params?.offset != null) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<ValidationIssuesResponse>(
			'GET',
			`/quality/validation${query ? `?${query}` : ''}`
		);
	}

	// Duplicate detection endpoints. They follow the active branch (#1036):
	// pairs are found in its view, and "not a duplicate" decisions land on it.
	async getPersonsDuplicates(params?: {
		limit?: number;
		offset?: number;
	}): Promise<DuplicatesResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit != null) searchParams.set('limit', params.limit.toString());
		if (params?.offset != null) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<DuplicatesResponse>(
			'GET',
			`/persons/duplicates${query ? `?${query}` : ''}`
		);
	}

	async dismissDuplicate(
		person1Id: string,
		person2Id: string,
		req?: DismissDuplicateRequest
	): Promise<void> {
		return this.request<void>(
			'POST',
			`/persons/duplicates/${encodeURIComponent(person1Id)}/${encodeURIComponent(person2Id)}/dismiss`,
			req
		);
	}

	/** Undo a "not a duplicate" decision, so the pair may be suggested again. */
	async restoreDuplicate(person1Id: string, person2Id: string): Promise<void> {
		return this.request<void>(
			'DELETE',
			`/persons/duplicates/${encodeURIComponent(person1Id)}/${encodeURIComponent(person2Id)}/dismiss`
		);
	}

	/** The pairs marked "not a duplicate", most recently dismissed first. */
	async listDismissedDuplicates(params?: {
		limit?: number;
		offset?: number;
	}): Promise<DismissedDuplicatesResponse> {
		const searchParams = new URLSearchParams();
		if (params?.limit != null) searchParams.set('limit', params.limit.toString());
		if (params?.offset != null) searchParams.set('offset', params.offset.toString());

		const query = searchParams.toString();
		return this.request<DismissedDuplicatesResponse>(
			'GET',
			`/persons/duplicates/dismissed${query ? `?${query}` : ''}`
		);
	}

	// Merge endpoints
	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async mergePersons(req: MergePersonsRequest): Promise<MergePersonsResponse> {
		return this.requestWithConflictRetry<MergePersonsResponse>(
			'POST',
			'/persons/merge',
			req
		);
	}

	/** Branch-scoped: honors the active branch (see `BRANCH_SCOPED_OPERATIONS`). */
	async batchMergePersons(req: BatchMergeRequest): Promise<BatchMergeResponse> {
		return this.request<BatchMergeResponse>('POST', '/persons/merge/batch', req);
	}

	async batchDismissDuplicates(req: BatchDismissRequest): Promise<BatchDismissResponse> {
		return this.request<BatchDismissResponse>(
			'POST',
			'/persons/duplicates/dismiss/batch',
			req
		);
	}

	// Research snapshot endpoints. A snapshot is a named marker ("tag") of an
	// event-store position in one branch's view, so these follow the active
	// branch (#839, see the allowlist above): the list, create and delete act on
	// the active branch's snapshots, and comparisons read its view of the log.
	async listSnapshots(): Promise<SnapshotList> {
		return this.request<SnapshotList>('GET', '/snapshots');
	}

	async createSnapshot(data: SnapshotCreate): Promise<Snapshot> {
		return this.request<Snapshot>('POST', '/snapshots', data);
	}

	async deleteSnapshot(id: string): Promise<void> {
		return this.request<void>('DELETE', `/snapshots/${encodeURIComponent(id)}`);
	}

	/**
	 * The changes recorded between two snapshots in the active branch's view,
	 * oldest first, whichever order they are passed in. Snapshots from
	 * different branches are refused (409 `snapshot_branch_mismatch`).
	 */
	async compareSnapshots(id1: string, id2: string): Promise<SnapshotComparisonResult> {
		return this.request<SnapshotComparisonResult>(
			'GET',
			`/snapshots/${encodeURIComponent(id1)}/compare/${encodeURIComponent(id2)}`
		);
	}

	/**
	 * The changes recorded since a snapshot, up to the current state, in the
	 * active branch's view. `until` stops the comparison at that log position
	 * instead (#833) - a merge's pre-merge snapshot up to the last change the
	 * merge replayed is exactly what the merge changed.
	 */
	async compareSnapshotToCurrent(
		id: string,
		until?: number
	): Promise<SnapshotCurrentComparisonResult> {
		const query = until === undefined ? '' : `?until=${encodeURIComponent(String(until))}`;
		return this.request<SnapshotCurrentComparisonResult>(
			'GET',
			`/snapshots/${encodeURIComponent(id)}/compare-current${query}`
		);
	}

	// Research branch endpoints. These manage the branches themselves, so they
	// are never branch-scoped — `/branches*` is absent from the allowlist above.
	// All of them answer 503 when the branch registry is not configured.
	/**
	 * With `includeDrift`, every active branch carries `drift`: how far the
	 * mainline has moved under it since the fork, counted server-side for the
	 * whole list in one query.
	 */
	async listBranches(options: { includeDrift?: boolean } = {}): Promise<BranchList> {
		const query = options.includeDrift ? '?include_drift=true' : '';
		return this.request<BranchList>('GET', `/branches${query}`);
	}

	async createBranch(data: BranchCreate): Promise<Branch> {
		return this.request<Branch>('POST', '/branches', data);
	}

	async getBranch(id: string): Promise<Branch> {
		return this.request<Branch>('GET', `/branches/${encodeURIComponent(id)}`);
	}

	/**
	 * Delete a branch: its events are retained, its overlay rows are purged and
	 * its status becomes `archived`. Answers 409 if the branch is not active.
	 */
	/**
	 * Partial edit of a branch's description and research record (#835). An
	 * active branch takes every field; a merged one only `outcome` (409
	 * `branch_field_locked` otherwise); an archived one nothing (409
	 * `branch_not_active`). Added subjects and proof summaries must exist on
	 * the branch (400 `invalid_reference`).
	 */
	async updateBranch(id: string, data: BranchUpdate): Promise<Branch> {
		return this.request<Branch>('PATCH', `/branches/${encodeURIComponent(id)}`, data);
	}

	/**
	 * Close a branch without merging, recording its outcome and reason (#836).
	 * Prefer this over deleteBranch, which records no outcome or reason (an open branch reads as abandoned).
	 */
	async closeBranch(id: string, req: BranchCloseRequest): Promise<Branch> {
		return this.request<Branch>('POST', `/branches/${encodeURIComponent(id)}/close`, req);
	}

	/** A branch's research, rebuilt from its events; works once it is closed. */
	async getBranchResearch(id: string): Promise<BranchResearchArchive> {
		return this.request<BranchResearchArchive>(
			'GET',
			`/branches/${encodeURIComponent(id)}/research`
		);
	}

	/** Copy a closed branch's research logs to the mainline; omit ids for all. */
	async promoteBranchResearchLogs(
		id: string,
		logIds?: string[]
	): Promise<PromoteResearchLogsResult> {
		return this.request<PromoteResearchLogsResult>(
			'POST',
			`/branches/${encodeURIComponent(id)}/research-logs/promote`,
			logIds && logIds.length > 0 ? { log_ids: logIds } : {}
		);
	}

	async deleteBranch(id: string): Promise<void> {
		return this.request<void>('DELETE', `/branches/${encodeURIComponent(id)}`);
	}

	/**
	 * How far the mainline has moved under a branch since it forked - a cheap
	 * count, not a diff. `compareBranch()` is the full picture.
	 */
	async getBranchDrift(id: string): Promise<BranchDrift> {
		return this.request<BranchDrift>('GET', `/branches/${encodeURIComponent(id)}/drift`);
	}

	async compareBranch(id: string): Promise<BranchComparisonResult> {
		return this.request<BranchComparisonResult>(
			'GET',
			`/branches/${encodeURIComponent(id)}/compare`
		);
	}

	/**
	 * Merge a branch into the mainline. The body is optional per the spec, so an
	 * omitted one is sent as `{}` — a conflict-free branch, no note, no
	 * resolutions. Every conflict `compareBranch()` reported must appear in
	 * `resolutions` or the merge is refused.
	 *
	 * Deliberately plain `request()`, **never** `requestWithConflictRetry()`.
	 * That helper exists for optimistic-locking clashes on the person aggregate,
	 * where a blind retry usually succeeds. Every 409 here is a considered
	 * refusal instead: `merge_conflicts` needs a human decision;
	 * `branch_not_active` / `merge_already_claimed` mean someone else already
	 * merged and can never succeed on retry; `branch_too_large` /
	 * `main_too_far_ahead` are documented as not retryable; and
	 * `merge_plan_stale` is retryable only after re-presenting the verdict to the
	 * user — a silent retry would merge over a mainline write they never saw.
	 *
	 * Narrow what this throws with `isBranchMergeRefusal()`.
	 */
	async mergeBranch(id: string, req: BranchMergeRequest = {}): Promise<BranchMergeResult> {
		return this.request<BranchMergeResult>(
			'POST',
			`/branches/${encodeURIComponent(id)}/merge`,
			req
		);
	}

	/**
	 * The merge blockers the proposed resolutions would be refused with
	 * (`409 merge_dangling_reference`), without merging (#831). Writes nothing,
	 * so the review can re-check after every decision. Refusals share the merge's
	 * codes (`branch_not_active`, `merge_empty`, ...).
	 */
	async precheckBranchMerge(
		id: string,
		req: BranchMergePrecheckRequest = {}
	): Promise<BranchMergePrecheckResult> {
		return this.request<BranchMergePrecheckResult>(
			'POST',
			`/branches/${encodeURIComponent(id)}/merge/precheck`,
			req
		);
	}

	/**
	 * The facts and relationships the branch changed without an evidence
	 * analysis or proof summary on the branch (#838). A soft warning for the
	 * merge review, never a gate.
	 */
	async getBranchEvidenceCoverage(id: string): Promise<BranchEvidenceCoverage> {
		return this.request<BranchEvidenceCoverage>(
			'GET',
			`/branches/${encodeURIComponent(id)}/evidence-coverage`
		);
	}

	/**
	 * The validation issues, quality issues and duplicate pairs the branch
	 * introduces over the mainline (#838). Only an active branch answers; a
	 * merged or archived one is a 404.
	 */
	async getBranchHealth(id: string): Promise<BranchHealth> {
		return this.request<BranchHealth>('GET', `/branches/${encodeURIComponent(id)}/health`);
	}

	/**
	 * Finish a merge that answered `500 merge_partially_applied` (#685). Only
	 * the branch events not already on the mainline are replayed, and resuming
	 * a completed merge is a no-op (`replayed_event_count: 0`), so unlike
	 * `mergeBranch()` a retry after a 500 is safe.
	 *
	 * A `409 merge_resume_needs_resolution` carries `pending`: the entities
	 * that need a decision, named, with why and which sides each accepts.
	 * Resolve each via `req.resolutions`. Narrow what this throws with
	 * `isBranchMergeResumeRefusal()`.
	 */
	async resumeBranchMerge(
		id: string,
		req: BranchMergeResumeRequest = {}
	): Promise<BranchMergeResumeResult> {
		return this.request<BranchMergeResumeResult>(
			'POST',
			`/branches/${encodeURIComponent(id)}/merge/resume`,
			req
		);
	}

	/**
	 * What `revertBranchMerge()` would do, writing nothing (#842): how many
	 * records it changes, what happens to each, which need a decision and what
	 * blocks it. A merge that cannot be reverted answers with a `refusal`, not
	 * an error.
	 */
	async precheckBranchMergeRevert(
		id: string,
		req: BranchMergeRevertPrecheckRequest = {}
	): Promise<BranchMergeRevertPlan> {
		return this.request<BranchMergeRevertPlan>(
			'POST',
			`/branches/${encodeURIComponent(id)}/merge/revert/precheck`,
			req
		);
	}

	/**
	 * Undo a merge, all of it or nothing (#842). Records changed since the merge
	 * need a decision in `req.resolutions`, or it is refused with
	 * `409 merge_revert_conflicts`; so is one whose record has left the `state`
	 * it was sent with. A merge is reverted at most once. Narrow what this
	 * throws with `isBranchMergeRevertRefusal()`.
	 */
	async revertBranchMerge(
		id: string,
		req: BranchMergeRevertRequest = {}
	): Promise<BranchMergeRevertResult> {
		return this.request<BranchMergeRevertResult>(
			'POST',
			`/branches/${encodeURIComponent(id)}/merge/revert`,
			req
		);
	}
}

export const api = new ApiClient();

/**
 * Whether a 409 says the record changed since it was read (`VERSION_CONFLICT`),
 * as opposed to a refusal such as circular ancestry (`CONFLICT` or an
 * operation's own code), whose message should be shown as it came (#940).
 */
export function isVersionConflict(error: unknown): boolean {
	const apiError = error as ApiError;
	return apiError?.status === 409 && apiError.code === 'VERSION_CONFLICT';
}

/**
 * Whether a write failed on a stale version, so retrying against the current
 * version can succeed: a `VERSION_CONFLICT`, or one that
 * `requestWithConflictRetry` already retried (`CONFLICT_RETRY_FAILED`). Any
 * other 409 is a refusal whose message should be shown as it came (#988).
 */
export function isStaleVersion(error: unknown): boolean {
	return isVersionConflict(error) || (error as ApiError)?.code === 'CONFLICT_RETRY_FAILED';
}

/** The prefix of the server's 400 for a path `{id}` that fails to parse. */
const PATH_ID_BINDING_ERROR = 'Invalid format for parameter id:';

/**
 * Why a page's record failed to load, as `ErrorState` shows it (#1096): a
 * heading, a sentence, and whether the record is missing (`notFound`), which a
 * Retry cannot fix, so none is offered. See docs/CONVENTIONS.md.
 */
export interface LoadFailure {
	title: string;
	message: string;
	notFound: boolean;
}

function capitalize(noun: string): string {
	return noun.charAt(0).toUpperCase() + noun.slice(1);
}

/** The not-found state of a `noun` page; `message` replaces the default sentence. */
export function notFoundFailure(noun: string, message?: string): LoadFailure {
	return {
		title: `${capitalize(noun)} not found`,
		message:
			message ?? `This ${noun} could not be found. It may have been deleted, or the link may be wrong.`,
		notFound: true
	};
}

/**
 * The load-error state of a `noun` page. A 4xx's message explains a refusal and
 * passes through (#940); a 5xx or a network failure reads as one friendly
 * sentence, never the server's or the browser's own text ("Failed to fetch").
 */
export function loadErrorFailure(error: unknown, noun: string): LoadFailure {
	const status = (error as ApiError)?.status;
	const refusal = status !== undefined && status >= 400 && status < 500;
	return {
		title: `${capitalize(noun)} could not be loaded`,
		message:
			(refusal && (error as ApiError).message) || `Failed to load the ${noun}. Please try again.`,
		notFound: false
	};
}

/**
 * Why a record fetched by its id failed to load (#899). A 404, and a 400 for a
 * malformed path id (which no record can have), read as not found, never as the
 * server's parameter-binding detail ("Invalid format for parameter id: error
 * unmarshaling ..."). Anything else is a load error (`loadErrorFailure`).
 */
export function recordLoadError(error: unknown, noun: string): LoadFailure {
	const apiError = error as ApiError;
	const malformedId =
		apiError?.status === 400 && (apiError.message ?? '').startsWith(PATH_ID_BINDING_ERROR);
	if (apiError?.status === 404 || malformedId) {
		return notFoundFailure(noun);
	}
	return loadErrorFailure(error, noun);
}

/**
 * Every `code` `POST /branches/{id}/merge` refuses with. The first seven are the
 * 409 enum of the generated `BranchMergeConflictError`. The last three are not:
 * `merge_partially_applied` is the 500, and `invalid_resolution` /
 * `validation_error` are the two 400s, all of which carry the generic
 * `BadRequest`/`Error` schema. They share the refusal *shape* but live outside
 * the generated enum, so they are hand-maintained here and must be kept in step
 * with `MergeBranch400`/`500` in `internal/api/branch_handlers.go` by hand.
 *
 * The 400s are genuinely reachable, not defensive: compare can offer a
 * resolution the merge's own re-detection no longer supports (an entity
 * reclassified `edit_edit` -> `delete_edit` by a mainline delete), and
 * `invalid_resolution` is decided before the staleness check, so it is the
 * verdict the user sees. Both are recoverable by re-comparing.
 *
 * An allowlist rather than "any 4xx/5xx from this call": an optimistic-locking
 * 409 bubbling up from an unrelated endpoint must not be mistaken for a merge
 * verdict the UI claims it can explain.
 */
const BRANCH_MERGE_REFUSAL_CODES = [
	'merge_conflicts',
	'branch_not_active',
	'merge_already_claimed',
	'branch_too_large',
	'main_too_far_ahead',
	'merge_plan_stale',
	'merge_dangling_reference',
	'merge_empty',
	'merge_partially_applied',
	'invalid_resolution',
	'validation_error'
] as const satisfies readonly (
	| BranchMergeConflictError['code']
	| 'merge_partially_applied'
	| 'invalid_resolution'
	| 'validation_error'
)[];

export type BranchMergeRefusalCode = (typeof BRANCH_MERGE_REFUSAL_CODES)[number];

/**
 * Compile-time completeness. `satisfies` above only proves no *invented* code
 * crept in; this proves the other direction — if the spec grows a 409 code the
 * list is missing, `Exclude` is non-empty and this fails to type-check, instead
 * of the guard silently answering false for it. Types only, no runtime cost.
 */
type AssertNever<T extends never> = T;
type _BranchMergeRefusalCodesAreComplete = AssertNever<
	Exclude<BranchMergeConflictError['code'], BranchMergeRefusalCode>
>;

/**
 * A refusal thrown by `mergeBranch()`, plus the HTTP `status` that `request()`
 * stamps onto every error body it rethrows.
 */
export type BranchMergeRefusal = Omit<BranchMergeConflictError, 'code'> & {
	code: BranchMergeRefusalCode;
	status?: number;
};

/**
 * Narrow a thrown value to a merge refusal, so a caller can render distinct copy
 * per code. `conflicts` is deliberately not required: the schema marks it
 * optional and only `merge_conflicts` populates it.
 */
export function isBranchMergeRefusal(error: unknown): error is BranchMergeRefusal {
	if (typeof error !== 'object' || error === null) return false;
	const candidate = error as { code?: unknown; message?: unknown };
	return (
		typeof candidate.code === 'string' &&
		(BRANCH_MERGE_REFUSAL_CODES as readonly string[]).includes(candidate.code) &&
		typeof candidate.message === 'string'
	);
}

/**
 * Every `code` `POST /branches/{id}/merge/resume` refuses with: the 409 enum of
 * the generated `BranchMergeResumeError`, plus the 500 `merge_partially_applied`
 * and the two 400s, which carry the generic error shape. An allowlist for the
 * same reason as `BRANCH_MERGE_REFUSAL_CODES`.
 */
const BRANCH_MERGE_RESUME_REFUSAL_CODES = [
	'merge_not_claimed',
	'merge_resume_needs_resolution',
	'merge_dangling_reference',
	'branch_too_large',
	'merge_resume_concurrent',
	'merge_already_reverted',
	'merge_partially_applied',
	'invalid_resolution',
	'validation_error'
] as const satisfies readonly (
	| BranchMergeResumeError['code']
	| 'merge_partially_applied'
	| 'invalid_resolution'
	| 'validation_error'
)[];

export type BranchMergeResumeRefusalCode = (typeof BRANCH_MERGE_RESUME_REFUSAL_CODES)[number];

type _BranchMergeResumeRefusalCodesAreComplete = AssertNever<
	Exclude<BranchMergeResumeError['code'], BranchMergeResumeRefusalCode>
>;

/** A refusal thrown by `resumeBranchMerge()`, with the HTTP `status`. */
export type BranchMergeResumeRefusal = Omit<BranchMergeResumeError, 'code'> & {
	code: BranchMergeResumeRefusalCode;
	status?: number;
};

/** Narrow a thrown value to a resume refusal. */
export function isBranchMergeResumeRefusal(error: unknown): error is BranchMergeResumeRefusal {
	if (typeof error !== 'object' || error === null) return false;
	const candidate = error as { code?: unknown; message?: unknown };
	return (
		typeof candidate.code === 'string' &&
		(BRANCH_MERGE_RESUME_REFUSAL_CODES as readonly string[]).includes(candidate.code) &&
		typeof candidate.message === 'string'
	);
}

/**
 * Every `code` `POST /branches/{id}/merge/revert` refuses with: the 409 enum of
 * the generated `BranchMergeRevertError`, plus the two 400s, which carry the
 * generic error shape. All of them mean nothing was written.
 */
const BRANCH_MERGE_REVERT_REFUSAL_CODES = [
	'branch_not_merged',
	'merge_incomplete',
	'merge_already_reverted',
	'merge_nothing_to_revert',
	'merge_revert_unsupported',
	'merge_revert_conflicts',
	'merge_revert_blocked',
	'merge_revert_stale',
	'invalid_resolution',
	'validation_error'
] as const satisfies readonly (
	| BranchMergeRevertError['code']
	| 'invalid_resolution'
	| 'validation_error'
)[];

export type BranchMergeRevertRefusalCode = (typeof BRANCH_MERGE_REVERT_REFUSAL_CODES)[number];

type _BranchMergeRevertRefusalCodesAreComplete = AssertNever<
	Exclude<BranchMergeRevertError['code'], BranchMergeRevertRefusalCode>
>;

/** A refusal thrown by `revertBranchMerge()`, with the HTTP `status`. */
export type BranchMergeRevertRefusal = Omit<BranchMergeRevertError, 'code'> & {
	code: BranchMergeRevertRefusalCode;
	status?: number;
};

/** Narrow a thrown value to a revert refusal. */
export function isBranchMergeRevertRefusal(error: unknown): error is BranchMergeRevertRefusal {
	if (typeof error !== 'object' || error === null) return false;
	const candidate = error as { code?: unknown; message?: unknown };
	return (
		typeof candidate.code === 'string' &&
		(BRANCH_MERGE_REVERT_REFUSAL_CODES as readonly string[]).includes(candidate.code) &&
		typeof candidate.message === 'string'
	);
}

// Utility functions for formatting
/**
 * Human-readable label for a GEDCOM calendar escape token, or '' for the
 * default Gregorian calendar (or an unknown token).
 */
export function calendarLabel(calendar?: string): string {
	switch (calendar) {
		case 'DJULIAN':
			return 'Julian';
		case 'DHEBREW':
			return 'Hebrew';
		case 'DFRENCH R':
			return 'French Republican';
		default:
			return '';
	}
}

/**
 * Remove a GEDCOM calendar escape sequence (e.g. "@#DJULIAN@") from a string,
 * returning the cleaned string and the escape token that was stripped (without
 * the "@#"/"@" delimiters), if any.
 */
function stripCalendarEscape(raw: string): { text: string; token?: string } {
	const match = raw.match(/@#(D[^@]*)@/);
	return {
		text: raw.replace(/@#D[^@]*@\s*/g, '').trim(),
		token: match?.[1]
	};
}

/**
 * Display form of a raw BET/FROM range whose end carries its own calendar
 * escape naming a different calendar from the start's ("BET @#DJULIAN@ 1690
 * AND @#DGREGORIAN@ 1700"): each endpoint is labelled with its own calendar,
 * "BET 1690 (Julian) AND 1700". The start's calendar comes from its own escape
 * (Gregorian without one), since a date stored before the range end's calendar
 * was read may carry the end's calendar as the whole date's. Returns undefined
 * for any other date.
 */
function formatMixedCalendarRange(raw: string): string | undefined {
	const connector = raw.match(/\s(AND|TO)\s/i);
	if (connector?.index === undefined) return undefined;
	const head = raw.slice(0, connector.index);
	const tail = raw.slice(connector.index);
	const end = stripCalendarEscape(tail);
	if (!end.token) return undefined;
	const start = stripCalendarEscape(head);
	const startCalendar = start.token ?? 'DGREGORIAN';
	if (end.token === startCalendar) return undefined;
	const withLabel = (text: string, calendar: string) => {
		const label = calendarLabel(calendar);
		return label ? `${text} (${label})` : text;
	};
	// end.text is trimmed, so the connector's leading space is restored.
	return `${withLabel(start.text, startCalendar)} ${withLabel(end.text, end.token)}`;
}

/**
 * Display form of an API year. The API stores a BC year as a negative number
 * ("44 BC" is -44), which is never shown to people: -44 renders as "44 BC".
 */
export function formatYear(year: number): string {
	return year < 0 ? `${-year} BC` : year.toString();
}

export function formatGenDate(date?: GenDate): string {
	if (!date) return '';

	if (date.raw) {
		// Show the date as originally recorded, without the raw escape sequence,
		// annotated with the calendar system when it is not Gregorian. Derive the
		// label from date.calendar, falling back to the escape token in the raw
		// string so a stripped escape never disappears without annotation.
		const mixed = formatMixedCalendarRange(date.raw);
		if (mixed) return mixed;
		const stripped = stripCalendarEscape(date.raw);
		const rawLabel = calendarLabel(date.calendar) || calendarLabel(stripped.token);
		return stripped.text + (rawLabel ? ` (${rawLabel})` : '');
	}

	const label = calendarLabel(date.calendar);
	const suffix = label ? ` (${label})` : '';

	const parts: string[] = [];

	if (date.qualifier && date.qualifier !== 'exact') {
		parts.push(date.qualifier.toUpperCase());
	}

	if (date.day) parts.push(date.day.toString());

	if (date.month) {
		const months = [
			'JAN',
			'FEB',
			'MAR',
			'APR',
			'MAY',
			'JUN',
			'JUL',
			'AUG',
			'SEP',
			'OCT',
			'NOV',
			'DEC'
		];
		parts.push(months[date.month - 1]);
	}

	if (date.year != null) parts.push(formatYear(date.year));

	if (date.qualifier === 'bet' && date.year2 != null) {
		parts.push('AND');
		if (date.day2) parts.push(date.day2.toString());
		if (date.month2) {
			const months = [
				'JAN',
				'FEB',
				'MAR',
				'APR',
				'MAY',
				'JUN',
				'JUL',
				'AUG',
				'SEP',
				'OCT',
				'NOV',
				'DEC'
			];
			parts.push(months[date.month2 - 1]);
		}
		parts.push(formatYear(date.year2));
	}

	if (date.qualifier === 'int' && date.interpreted_from) {
		parts.push(`(${date.interpreted_from})`);
	}

	return parts.join(' ') + suffix;
}

/**
 * Format a person's display name from given_name + surname.
 *
 * Handles missing/empty fields without producing dangling spaces. Returns
 * 'Unknown' when no usable name parts are available — matches the historical
 * fallback used by FamilyCard before the surname field was populated by the
 * backend (issue #483).
 *
 * Examples:
 *   formatPersonName({ given_name: 'Jane', surname: 'Smith' }) -> 'Jane Smith'
 *   formatPersonName({ given_name: 'Jane', surname: '' })      -> 'Jane'
 *   formatPersonName({ given_name: '', surname: 'Smith' })     -> 'Smith'
 *   formatPersonName({})                                       -> 'Unknown'
 *   formatPersonName(null)                                     -> 'Unknown'
 */
export function formatPersonName(
	person: { given_name?: string; surname?: string } | null | undefined
): string {
	if (!person) return 'Unknown';
	const parts = [person.given_name, person.surname]
		.map((s) => (s ?? '').trim())
		.filter((s) => s.length > 0);
	return parts.length > 0 ? parts.join(' ') : 'Unknown';
}

/**
 * The error for a new person or name with neither a given name nor a surname,
 * or null when it has one. Either part may be left blank (#1054).
 */
export function missingNameError(name: { given_name?: string; surname?: string }): string | null {
	return (name.given_name ?? '').trim() || (name.surname ?? '').trim()
		? null
		: 'Enter a given name or a surname';
}

/**
 * The error for an update that would leave a named person or name with neither
 * a given name nor a surname, or null. One that was already nameless (an
 * imported person with no NAME) may stay so (#1709). It mirrors the server's
 * `checkNameKept` so the form can say so before saving; the server's check is
 * the authoritative one.
 */
export function clearedNameError(
	before: { given_name?: string; surname?: string },
	after: { given_name?: string; surname?: string }
): string | null {
	return missingNameError(before) ? null : missingNameError(after);
}

/**
 * Format a family's display name from its partners: `Jane Smith & John Doe`,
 * one partner's name alone, or `Unknown` with neither.
 */
export function formatFamilyName(family: {
	partner1?: { given_name?: string; surname?: string } | null;
	partner2?: { given_name?: string; surname?: string } | null;
}): string {
	const p1 = family.partner1 ? formatPersonName(family.partner1) : 'Unknown';
	const p2 = family.partner2 ? formatPersonName(family.partner2) : undefined;
	return p2 ? `${p1} & ${p2}` : p1;
}

/** The years of a life, e.g. "1840–1912" or "b. 1840"; empty when neither is known. */
export function lifespanYears(person: { birth_date?: GenDate; death_date?: GenDate }): string {
	const birth = person.birth_date?.year;
	const death = person.death_date?.year;

	if (!birth && !death) return '';
	if (birth && !death) return `b. ${formatYear(birth)}`;
	if (!birth && death) return `d. ${formatYear(death)}`;
	return `${formatYear(birth!)}–${formatYear(death!)}`;
}

export function formatLifespan(person: { birth_date?: GenDate; death_date?: GenDate }): string {
	const years = lifespanYears(person);
	return years && `(${years})`;
}
