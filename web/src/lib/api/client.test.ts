import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
// Vite inlines the spec at transform time, so the drift test needs neither
// `node:fs` (the `web` package declares no Node type definitions) nor any
// assumption about the working directory.
import openapiSpec from '../../../../internal/api/openapi.yaml?raw';
import { NOTE_MAX_LENGTH } from '#lib/components/MergeConfirmDialog.svelte';
import {
	api,
	formatGenDate,
	formatLifespan,
	formatYear,
	isBranchMergeRefusal,
	isBranchMergeRevertRefusal,
	isBranchScopedRequest,
	setClientBranch,
	setUnauthorizedHandler,
	getClientBranch,
	onBranchWrite,
	recordLoadError,
	notFoundFailure,
	isVersionConflict,
	isStaleVersion,
	isBrowserImage,
	mediaLabel,
	type BranchMergeConflictError,
	type BranchMergeResult,
	type BranchMergeResumeResult,
	type GenDate
} from './client';

describe('formatGenDate', () => {
	it('returns the raw string verbatim when present', () => {
		const date: GenDate = {
			raw: 'INT 1850 (about eighteen fifty)',
			qualifier: 'int',
			year: 1850,
			interpreted_from: 'about eighteen fifty'
		};
		expect(formatGenDate(date)).toBe('INT 1850 (about eighteen fifty)');
	});

	it('formats an interpreted date with its original phrase when raw is absent', () => {
		const date: GenDate = {
			qualifier: 'int',
			year: 1850,
			interpreted_from: 'about eighteen fifty'
		};
		expect(formatGenDate(date)).toBe('INT 1850 (about eighteen fifty)');
	});

	it('formats an interpreted date without a phrase', () => {
		const date: GenDate = { qualifier: 'int', year: 1850 };
		expect(formatGenDate(date)).toBe('INT 1850');
	});

	it('shows a BC year as "N BC" when raw is absent (#1066)', () => {
		expect(formatGenDate({ year: -44 })).toBe('44 BC');
		expect(formatGenDate({ day: 15, month: 3, year: -44 })).toBe('15 MAR 44 BC');
		expect(formatGenDate({ qualifier: 'bet', year: -50, year2: -40 })).toBe(
			'BET 50 BC AND 40 BC'
		);
	});

	it('keeps year 0 when raw is absent', () => {
		expect(formatGenDate({ year: 0 })).toBe('0');
	});
});

describe('formatYear', () => {
	it.each([
		[1850, '1850'],
		[1, '1'],
		[-1, '1 BC'],
		[-1850, '1850 BC']
	])('formats %i as %s', (year, expected) => {
		expect(formatYear(year)).toBe(expected);
	});
});

describe('formatLifespan', () => {
	it('shows BC years as "N BC", never as negative numbers (#1066)', () => {
		expect(formatLifespan({ birth_date: { year: -1850 }, death_date: { year: -1790 } })).toBe(
			'(1850 BC–1790 BC)'
		);
		expect(formatLifespan({ birth_date: { year: -10 }, death_date: { year: 10 } })).toBe(
			'(10 BC–10)'
		);
		expect(formatLifespan({ birth_date: { year: -1850 } })).toBe('(b. 1850 BC)');
		expect(formatLifespan({ death_date: { year: -1790 } })).toBe('(d. 1790 BC)');
	});

	it('formats AD lifespans unchanged', () => {
		expect(formatLifespan({ birth_date: { year: 1850 }, death_date: { year: 1920 } })).toBe(
			'(1850–1920)'
		);
		expect(formatLifespan({})).toBe('');
	});
});

const PERSON_ID = '11111111-1111-1111-1111-111111111111';
const NAME_ID = '22222222-2222-2222-2222-222222222222';
const FAMILY_ID = '33333333-3333-3333-3333-333333333333';
const BRANCH_ID = '44444444-4444-4444-4444-444444444444';

describe('isBranchScopedRequest', () => {
	it.each([
		['GET', '/persons'],
		['POST', '/persons'],
		['GET', `/persons/${PERSON_ID}`],
		['PUT', `/persons/${PERSON_ID}`],
		['DELETE', `/persons/${PERSON_ID}`],
		['GET', `/persons/${PERSON_ID}/names`],
		['POST', `/persons/${PERSON_ID}/names`],
		['PUT', `/persons/${PERSON_ID}/names/${NAME_ID}`],
		['DELETE', `/persons/${PERSON_ID}/names/${NAME_ID}`],
		['GET', `/persons/${PERSON_ID}/life-events`],
		['GET', `/persons/${PERSON_ID}/historical-events`],
		['GET', `/families/${FAMILY_ID}/life-events`],
		['POST', `/persons/${PERSON_ID}/life-events`],
		['POST', `/families/${FAMILY_ID}/life-events`],
		['PUT', `/life-events/${NAME_ID}`],
		['DELETE', `/life-events/${NAME_ID}`],
		['POST', '/families'],
		['GET', `/families/${FAMILY_ID}`],
		['PUT', `/families/${FAMILY_ID}`],
		['DELETE', `/families/${FAMILY_ID}`],
		['POST', `/families/${FAMILY_ID}/children`],
		['DELETE', `/families/${FAMILY_ID}/children/${PERSON_ID}`],
		['GET', `/pedigree/${PERSON_ID}`],
		['GET', '/browse/surnames'],
		['GET', '/browse/surnames/Smith/persons'],
		['GET', '/browse/places'],
		['GET', `/browse/places/${PERSON_ID}/persons`],
		['GET', '/browse/cemeteries'],
		['GET', '/browse/cemeteries/Oak%20Hill%20Cemetery/persons'],
		['GET', '/map/locations'],
		['GET', '/associations'],
		['POST', '/associations'],
		['GET', `/associations/${PERSON_ID}`],
		['PUT', `/associations/${PERSON_ID}`],
		['DELETE', `/associations/${PERSON_ID}`],
		['GET', `/persons/${PERSON_ID}/associations`],
		['GET', '/sources'],
		['POST', '/sources'],
		['GET', '/sources/search'],
		['GET', `/sources/${PERSON_ID}`],
		['PUT', `/sources/${PERSON_ID}`],
		['DELETE', `/sources/${PERSON_ID}`],
		['GET', `/sources/${PERSON_ID}/citations`],
		['POST', '/citations'],
		['GET', `/citations/${PERSON_ID}`],
		['PUT', `/citations/${PERSON_ID}`],
		['DELETE', `/citations/${PERSON_ID}`],
		['GET', `/citations/${PERSON_ID}/format`],
		['GET', `/persons/${PERSON_ID}/citations`],
		['GET', '/notes'],
		['POST', '/notes'],
		['GET', `/notes/${PERSON_ID}`],
		['PUT', `/notes/${PERSON_ID}`],
		['DELETE', `/notes/${PERSON_ID}`],
		['GET', `/persons/${PERSON_ID}/media`],
		['POST', `/persons/${PERSON_ID}/media`],
		['GET', `/media/${NAME_ID}`],
		['PUT', `/media/${NAME_ID}`],
		['DELETE', `/media/${NAME_ID}`],
		['GET', `/media/${NAME_ID}/content`],
		['GET', `/media/${NAME_ID}/thumbnail`],
		['GET', '/evidence-analyses'],
		['POST', '/evidence-analyses'],
		['GET', '/evidence-analyses/by-fact?factType=person_birth&subjectId=' + PERSON_ID],
		['GET', `/evidence-analyses/${NAME_ID}`],
		['PUT', `/evidence-analyses/${NAME_ID}`],
		['DELETE', `/evidence-analyses/${NAME_ID}?version=1`],
		['GET', '/evidence-conflicts?status=open'],
		['GET', `/evidence-conflicts/${NAME_ID}`],
		['POST', `/evidence-conflicts/${NAME_ID}/resolve`],
		['GET', `/evidence-conflicts/by-subject/${PERSON_ID}`],
		['GET', '/research-logs'],
		['POST', '/research-logs'],
		['GET', `/research-logs/${NAME_ID}`],
		['PUT', `/research-logs/${NAME_ID}`],
		['DELETE', `/research-logs/${NAME_ID}`],
		['GET', `/research-logs/by-subject/${PERSON_ID}`],
		['GET', '/proof-summaries'],
		['POST', '/proof-summaries'],
		['GET', '/proof-summaries/by-fact?factType=person_birth&subjectId=' + PERSON_ID],
		['GET', `/proof-summaries/${NAME_ID}`],
		['PUT', `/proof-summaries/${NAME_ID}`],
		['DELETE', `/proof-summaries/${NAME_ID}`]
	])('allows %s %s', (method, path) => {
		expect(isBranchScopedRequest(method, path)).toBe(true);
	});

	it('matches free-text segments the way the client actually encodes them', () => {
		// The browse client percent-encodes the surname/cemetery segment, so the
		// pattern has to survive `%20`, `%2C`, non-ASCII and an encoded slash
		// without either rejecting the path or spilling across a `/`.
		const place = 'Saint-Étienne, Loire, France / Cimetière';
		expect(encodeURIComponent(place)).not.toContain('/');
		expect(
			isBranchScopedRequest('GET', `/browse/cemeteries/${encodeURIComponent(place)}/persons`)
		).toBe(true);
		expect(
			isBranchScopedRequest('GET', `/browse/surnames/${encodeURIComponent("O'Brien")}/persons`)
		).toBe(true);
	});

	it('addresses a place by its ID, not its text (#1737)', () => {
		expect(isBranchScopedRequest('GET', '/browse/places/Ohio/persons')).toBe(false);
	});

	it('does not let a free-text segment swallow a slash', () => {
		expect(isBranchScopedRequest('GET', '/browse/cemeteries/Ohio/Franklin/persons')).toBe(false);
		expect(isBranchScopedRequest('GET', '/browse/surnames//persons')).toBe(false);
	});

	it('leaves the main-only browse operations unscoped', () => {
		// Brick walls are not branch-scoped yet (#802). Sending `?branch=` on these
		// would imply a scoping the server does not apply.
		expect(isBranchScopedRequest('GET', '/browse/brick-walls')).toBe(false);
		expect(isBranchScopedRequest('PUT', `/persons/${PERSON_ID}/brick-wall`)).toBe(false);
		expect(isBranchScopedRequest('DELETE', `/persons/${PERSON_ID}/brick-wall`)).toBe(false);
	});

	it('scopes search, the families list and the kinship reads (#829)', () => {
		expect(isBranchScopedRequest('GET', '/search?q=Ada&limit=10')).toBe(true);
		expect(isBranchScopedRequest('GET', '/families')).toBe(true);
		expect(isBranchScopedRequest('GET', '/families?limit=20&offset=40')).toBe(true);
		expect(isBranchScopedRequest('GET', `/families/${FAMILY_ID}/group-sheet`)).toBe(true);
		expect(isBranchScopedRequest('GET', `/ahnentafel/${PERSON_ID}?generations=5`)).toBe(true);
		expect(isBranchScopedRequest('GET', `/descendancy/${PERSON_ID}`)).toBe(true);
		expect(isBranchScopedRequest('GET', `/relationship/${PERSON_ID}/${NAME_ID}`)).toBe(true);
		// Only the two-person form exists.
		expect(isBranchScopedRequest('GET', `/relationship/${PERSON_ID}`)).toBe(false);
	});

	it('matches on method, not just path', () => {
		expect(isBranchScopedRequest('DELETE', '/persons')).toBe(false);
		expect(isBranchScopedRequest('GET', `/families/${FAMILY_ID}/children`)).toBe(false);
	});

	it('does not mistake literal person routes for /persons/{id}', () => {
		expect(isBranchScopedRequest('GET', '/persons/merge')).toBe(false);
		expect(isBranchScopedRequest('PUT', '/persons/duplicates')).toBe(false);
	});

	it('scopes duplicate detection and its dismissals (#1036)', () => {
		expect(isBranchScopedRequest('GET', '/persons/duplicates?limit=20')).toBe(true);
		expect(isBranchScopedRequest('GET', '/persons/duplicates/dismissed')).toBe(true);
		expect(isBranchScopedRequest('POST', `/persons/duplicates/${PERSON_ID}/${NAME_ID}/dismiss`)).toBe(true);
		expect(isBranchScopedRequest('DELETE', `/persons/duplicates/${PERSON_ID}/${NAME_ID}/dismiss`)).toBe(true);
		expect(isBranchScopedRequest('POST', '/persons/duplicates/dismiss/batch')).toBe(true);
		expect(isBranchScopedRequest('GET', `/persons/duplicates/${PERSON_ID}/${NAME_ID}/dismiss`)).toBe(false);
	});

	it('scopes person merge, single and batch (#834)', () => {
		expect(isBranchScopedRequest('POST', '/persons/merge')).toBe(true);
		expect(isBranchScopedRequest('POST', '/persons/merge/batch')).toBe(true);
	});

	it('leaves branch lifecycle and other mainline-only endpoints alone', () => {
		expect(isBranchScopedRequest('GET', '/branches')).toBe(false);
		expect(isBranchScopedRequest('GET', `/branches/${BRANCH_ID}/compare`)).toBe(false);
		expect(isBranchScopedRequest('GET', '/repositories')).toBe(false);
		// Historical events are main-only by decision (#1893).
		expect(isBranchScopedRequest('GET', '/historical-events')).toBe(false);
		expect(isBranchScopedRequest('PUT', '/historical-events/bundled/wikidata%3AQ8676/hidden')).toBe(false);
		// Source history stays mainline (#758 scopes the entity, not its audit trail).
		expect(isBranchScopedRequest('GET', `/sources/${PERSON_ID}/history`)).toBe(false);
		// GET /citations has no list operation, and /sources/search takes no writes.
		expect(isBranchScopedRequest('GET', '/citations')).toBe(false);
		expect(isBranchScopedRequest('POST', '/sources/search')).toBe(false);
		// Media history and rollback stay mainline (#759 scopes the metadata, not
		// its audit trail), and the thumbnail read takes no writes.
		expect(isBranchScopedRequest('GET', `/media/${NAME_ID}/history`)).toBe(false);
		expect(isBranchScopedRequest('POST', `/media/${NAME_ID}/rollback`)).toBe(false);
		expect(isBranchScopedRequest('PUT', `/media/${NAME_ID}/thumbnail`)).toBe(false);
	});

	it('forwards the scope on a media attach so the server can refuse it', () => {
		expect(isBranchScopedRequest('PUT', `/media/${NAME_ID}/content`)).toBe(true);
	});

	it('scopes person and family history to the branch (#824)', () => {
		expect(isBranchScopedRequest('GET', `/persons/${PERSON_ID}/history`)).toBe(true);
		expect(isBranchScopedRequest('GET', `/families/${FAMILY_ID}/history?limit=1&offset=0`)).toBe(
			true
		);
	});

	it('forwards the scope to restore points and rollback so the server refuses them (#824)', () => {
		for (const kind of ['persons', 'families', 'sources', 'citations']) {
			expect(isBranchScopedRequest('GET', `/${kind}/${PERSON_ID}/restore-points`)).toBe(true);
			expect(isBranchScopedRequest('POST', `/${kind}/${PERSON_ID}/rollback`)).toBe(true);
			expect(isBranchScopedRequest('GET', `/${kind}/${PERSON_ID}/rollback`)).toBe(false);
		}
		expect(isBranchScopedRequest('POST', `/notes/${PERSON_ID}/rollback`)).toBe(false);
	});

	it('ignores an existing query string when matching', () => {
		expect(isBranchScopedRequest('GET', '/persons?limit=20&offset=0')).toBe(true);
		expect(isBranchScopedRequest('GET', `/pedigree/${PERSON_ID}?generations=4`)).toBe(true);
	});
});

describe('branch scope threading', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue({
			ok: true,
			status: 200,
			json: async () => ({})
		});
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		setClientBranch(null);
		vi.unstubAllGlobals();
	});

	function requestedUrl(): string {
		return fetchMock.mock.calls[0][0] as string;
	}

	it('sends nothing extra when no branch is active', async () => {
		expect(getClientBranch()).toBeNull();
		await api.listPersons({ limit: 20 });
		expect(requestedUrl()).toBe('/api/v1/persons?limit=20');
	});

	it('appends ?branch= to an allowlisted path with no existing query', async () => {
		setClientBranch(BRANCH_ID);
		await api.getPerson(PERSON_ID);
		expect(requestedUrl()).toBe(`/api/v1/persons/${PERSON_ID}?branch=${BRANCH_ID}`);
	});

	it('keeps an explicit branch on getPerson instead of the active one', async () => {
		setClientBranch(BRANCH_ID);
		const OTHER = '22222222-2222-2222-2222-222222222222';
		await api.getPerson(PERSON_ID, { branch: OTHER });
		expect(requestedUrl()).toBe(`/api/v1/persons/${PERSON_ID}?branch=${OTHER}`);
	});

	it('joins with & when the path already carries a query string', async () => {
		setClientBranch(BRANCH_ID);
		await api.listPersons({ limit: 20, offset: 40 });
		expect(requestedUrl()).toBe(`/api/v1/persons?limit=20&offset=40&branch=${BRANCH_ID}`);
	});

	it('leaves non-allowlisted requests untouched while a branch is active', async () => {
		setClientBranch(BRANCH_ID);
		await api.listRepositories();
		expect(requestedUrl()).toBe('/api/v1/repositories');
	});

	it('sends a search offset only past the first page (#902)', async () => {
		await api.searchPersons({ q: 'Ada', limit: 20, offset: 0 });
		await api.searchPersons({ q: 'Ada', limit: 20, offset: 100 });
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			'/api/v1/search?q=Ada&limit=20',
			'/api/v1/search?q=Ada&limit=20&offset=100'
		]);
	});

	it('scopes search and the families list, which every search surface and list page share (#829)', async () => {
		setClientBranch(BRANCH_ID);
		await api.searchPersons({ q: 'Ada', limit: 10 });
		await api.listFamilies({ limit: 20 });
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			`/api/v1/search?q=Ada&limit=10&branch=${BRANCH_ID}`,
			`/api/v1/families?limit=20&branch=${BRANCH_ID}`
		]);
	});

	it('scopes the person and family life event lists (#1620)', async () => {
		setClientBranch(BRANCH_ID);
		await api.getPersonLifeEvents(PERSON_ID);
		await api.getFamilyLifeEvents(FAMILY_ID);
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			`/api/v1/persons/${PERSON_ID}/life-events?branch=${BRANCH_ID}`,
			`/api/v1/families/${FAMILY_ID}/life-events?branch=${BRANCH_ID}`
		]);
	});

	it('scopes the life event writes (#1360)', async () => {
		setClientBranch(BRANCH_ID);
		await api.createPersonLifeEvent(PERSON_ID, { fact_type: 'person_burial' });
		await api.createFamilyLifeEvent(FAMILY_ID, { fact_type: 'family_engagement' });
		await api.updateLifeEvent(NAME_ID, { version: 1, place: null });
		await api.deleteLifeEvent(NAME_ID, 2);
		expect(fetchMock.mock.calls.map((call) => [call[1]?.method, call[0]])).toEqual([
			['POST', `/api/v1/persons/${PERSON_ID}/life-events?branch=${BRANCH_ID}`],
			['POST', `/api/v1/families/${FAMILY_ID}/life-events?branch=${BRANCH_ID}`],
			['PUT', `/api/v1/life-events/${NAME_ID}?branch=${BRANCH_ID}`],
			['DELETE', `/api/v1/life-events/${NAME_ID}?version=2&branch=${BRANCH_ID}`]
		]);
	});

	it('scopes the text Ahnentafel, which bypasses request() (#829)', async () => {
		fetchMock.mockResolvedValueOnce(new Response('AHNENTAFEL REPORT', { status: 200 }));
		setClientBranch(BRANCH_ID);
		await expect(api.getAhnentafelText(PERSON_ID, 3)).resolves.toBe('AHNENTAFEL REPORT');
		expect(requestedUrl()).toBe(
			`/api/v1/ahnentafel/${PERSON_ID}?format=text&generations=3&branch=${BRANCH_ID}`
		);
	});

	it('scopes the media URL builders and the multipart upload, which bypass request()', async () => {
		expect(api.getMediaThumbnailUrl(NAME_ID)).toBe(`/api/v1/media/${NAME_ID}/thumbnail`);
		setClientBranch(BRANCH_ID);
		expect(api.getMediaContentUrl(NAME_ID)).toBe(`/api/v1/media/${NAME_ID}/content?branch=${BRANCH_ID}`);
		expect(api.getMediaContentUrl(NAME_ID, true)).toBe(`/api/v1/media/${NAME_ID}/content?library=1&branch=${BRANCH_ID}`);
		expect(api.getMediaThumbnailUrl(NAME_ID)).toBe(
			`/api/v1/media/${NAME_ID}/thumbnail?branch=${BRANCH_ID}`
		);
		await api.uploadPersonMedia(PERSON_ID, new File(['x'], 'x.jpg'), 'x');
		expect(requestedUrl()).toBe(`/api/v1/persons/${PERSON_ID}/media?branch=${BRANCH_ID}`);
	});

	it('sends the private and profile photo marks only when set (#1924)', async () => {
		await api.uploadPersonMedia(PERSON_ID, new File(['x'], 'x.jpg'), 'x', undefined, 'photo', {
			private: true,
			profilePhoto: true
		});
		const marked = fetchMock.mock.calls[0][1].body as FormData;
		expect(marked.get('private')).toBe('true');
		expect(marked.get('profile_photo')).toBe('true');
		await api.uploadPersonMedia(PERSON_ID, new File(['x'], 'x.jpg'), 'x');
		const plain = fetchMock.mock.calls[1][1].body as FormData;
		expect(plain.has('private')).toBe(false);
		expect(plain.has('profile_photo')).toBe(false);
	});

	it('uploads to a family and a source at their own media path, scoped to the branch (#1538)', async () => {
		setClientBranch(BRANCH_ID);
		await api.uploadFamilyMedia(NAME_ID, new File(['x'], 'x.jpg'), 'x');
		expect(requestedUrl()).toBe(`/api/v1/families/${NAME_ID}/media?branch=${BRANCH_ID}`);
		await api.uploadSourceMedia(NAME_ID, new File(['x'], 'x.jpg'), 'x');
		expect(fetchMock.mock.calls[1][0]).toBe(`/api/v1/sources/${NAME_ID}/media?branch=${BRANCH_ID}`);
	});

	it('never scopes the branch lifecycle endpoints themselves', async () => {
		setClientBranch(BRANCH_ID);
		await api.listBranches();
		expect(requestedUrl()).toBe('/api/v1/branches');
	});

	it('keeps an explicit branch parameter instead of adding the active one', async () => {
		setClientBranch(BRANCH_ID);
		await api.listProofSummaries({ branch: 'other-branch', limit: 100 });
		expect(requestedUrl()).toBe('/api/v1/proof-summaries?branch=other-branch&limit=100');
	});

	it('PATCHes a branch unscoped, with the id encoded', async () => {
		setClientBranch(BRANCH_ID);
		await api.updateBranch('a/b', { outcome: 'proved' });
		const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
		expect(url).toBe('/api/v1/branches/a%2Fb');
		expect(init.method).toBe('PATCH');
		expect(JSON.parse(init.body as string)).toEqual({ outcome: 'proved' });
	});

	it('closes a branch, reads its research and promotes its logs, all unscoped', async () => {
		setClientBranch(BRANCH_ID);
		await api.closeBranch('a/b', { outcome: 'disproved', reason: 'why' });
		await api.getBranchResearch('a/b');
		await api.promoteBranchResearchLogs('a/b');
		await api.promoteBranchResearchLogs('a/b', ['log-1']);
		const calls = fetchMock.mock.calls as [string, RequestInit][];
		expect(calls.map(([url, init]) => `${init.method} ${url}`)).toEqual([
			'POST /api/v1/branches/a%2Fb/close',
			'GET /api/v1/branches/a%2Fb/research',
			'POST /api/v1/branches/a%2Fb/research-logs/promote',
			'POST /api/v1/branches/a%2Fb/research-logs/promote'
		]);
		expect(JSON.parse(calls[0][1].body as string)).toEqual({ outcome: 'disproved', reason: 'why' });
		expect(JSON.parse(calls[2][1].body as string)).toEqual({});
		expect(JSON.parse(calls[3][1].body as string)).toEqual({ log_ids: ['log-1'] });
	});

	it('asks for drift on the list only when told to, and never scopes the drift read', async () => {
		setClientBranch(BRANCH_ID);
		await api.listBranches({ includeDrift: true });
		await api.getBranchDrift('a/b');
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			'/api/v1/branches?include_drift=true',
			'/api/v1/branches/a%2Fb/drift'
		]);
	});

	it('scopes the snapshot endpoints - a snapshot marks a position in the branch view', async () => {
		setClientBranch(BRANCH_ID);
		await api.listSnapshots();
		await api.createSnapshot({ name: 'On the branch' });
		await api.deleteSnapshot(NAME_ID);
		await api.compareSnapshots(NAME_ID, PERSON_ID);
		await api.compareSnapshotToCurrent(NAME_ID);
		await api.compareSnapshotToCurrent(NAME_ID, 7);
		// Ids are path-encoded, so a malformed one cannot reshape the route; it is
		// not a snapshot id either, so it is not scoped.
		await api.compareSnapshots('a/b', 'c d');
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			`/api/v1/snapshots?branch=${BRANCH_ID}`,
			`/api/v1/snapshots?branch=${BRANCH_ID}`,
			`/api/v1/snapshots/${NAME_ID}?branch=${BRANCH_ID}`,
			`/api/v1/snapshots/${NAME_ID}/compare/${PERSON_ID}?branch=${BRANCH_ID}`,
			`/api/v1/snapshots/${NAME_ID}/compare-current?branch=${BRANCH_ID}`,
			`/api/v1/snapshots/${NAME_ID}/compare-current?until=7&branch=${BRANCH_ID}`,
			'/api/v1/snapshots/a%2Fb/compare/c%20d'
		]);
	});

	it('leaves the snapshot endpoints unscoped on the mainline', async () => {
		await api.listSnapshots();
		await api.compareSnapshotToCurrent(NAME_ID);
		await api.compareSnapshotToCurrent(NAME_ID, 42);
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			'/api/v1/snapshots',
			`/api/v1/snapshots/${NAME_ID}/compare-current`,
			`/api/v1/snapshots/${NAME_ID}/compare-current?until=42`
		]);
	});
});

describe('onBranchWrite', () => {
	let fetchMock: ReturnType<typeof vi.fn>;
	let seen: string[];
	let unsubscribe: () => void;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({}) });
		vi.stubGlobal('fetch', fetchMock);
		seen = [];
		unsubscribe = onBranchWrite((branchId) => seen.push(branchId));
	});

	afterEach(() => {
		unsubscribe();
		setClientBranch(null);
		vi.unstubAllGlobals();
	});

	it('reports a successful branch-scoped write with the branch it went to', async () => {
		setClientBranch(BRANCH_ID);
		await api.updatePerson(PERSON_ID, { version: 1 } as never);
		expect(seen).toEqual([BRANCH_ID]);
	});

	it('reports the multipart media upload, which bypasses request()', async () => {
		setClientBranch(BRANCH_ID);
		await api.uploadPersonMedia(PERSON_ID, new File(['x'], 'x.jpg'), 'x');
		expect(seen).toEqual([BRANCH_ID]);
	});

	it('stays silent for reads, mainline writes and unscoped writes', async () => {
		await api.updatePerson(PERSON_ID, { version: 1 } as never);
		setClientBranch(BRANCH_ID);
		await api.getPerson(PERSON_ID);
		await api.listBranches();
		await api.createBranch({ name: 'x' } as never);
		expect(seen).toEqual([]);
	});

	it('stays silent when the write fails', async () => {
		fetchMock.mockResolvedValue({
			ok: false,
			status: 400,
			statusText: 'Bad Request',
			json: async () => ({ code: 'BAD', message: 'bad' })
		});
		setClientBranch(BRANCH_ID);
		await expect(api.updatePerson(PERSON_ID, { version: 1 } as never)).rejects.toBeDefined();
		await expect(
			api.uploadPersonMedia(PERSON_ID, new File(['x'], 'x.jpg'), 'x')
		).rejects.toBeDefined();
		expect(seen).toEqual([]);
	});

	it('stops reporting once unsubscribed', async () => {
		unsubscribe();
		setClientBranch(BRANCH_ID);
		await api.updatePerson(PERSON_ID, { version: 1 } as never);
		expect(seen).toEqual([]);
	});
});

describe('snapshot endpoints', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 204, json: async () => ({}) });
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('creates with a JSON body', async () => {
		fetchMock.mockResolvedValue({ ok: true, status: 201, json: async () => ({ id: 'x' }) });
		await api.createSnapshot({ name: 'Pre-DNA results', description: 'Before the kit' });
		const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
		expect(url).toBe('/api/v1/snapshots');
		expect(init.method).toBe('POST');
		expect(JSON.parse(init.body as string)).toEqual({
			name: 'Pre-DNA results',
			description: 'Before the kit'
		});
	});

	it('deletes by encoded id', async () => {
		await api.deleteSnapshot('x/y');
		const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
		expect(url).toBe('/api/v1/snapshots/x%2Fy');
		expect(init.method).toBe('DELETE');
	});
});

describe('mergeBranch', () => {
	const STREAM_ID = '55555555-5555-5555-5555-555555555555';
	// The id is deliberately not URL-safe, so the encodeURIComponent test bites.
	const AWKWARD_ID = 'branch/with space';

	const mergedBranch: BranchMergeResult = {
		branch: {
			id: BRANCH_ID,
			name: 'census-1881',
			base_position: 12,
			status: 'merged',
			created_at: '2026-01-01T00:00:00Z',
			outcome: 'open',
			subjects: [],
			proof_summary_ids: []
		},
		merged_at_position: 128,
		replayed_event_count: 7,
		skipped_stream_ids: []
	};

	let fetchMock: ReturnType<typeof vi.fn>;

	function mockResponse(status: number, body: unknown) {
		fetchMock.mockResolvedValue({
			ok: status >= 200 && status < 300,
			status,
			statusText: '',
			json: async () => body
		});
	}

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('POSTs to /branches/{id}/merge with the id URL-encoded', async () => {
		mockResponse(200, mergedBranch);
		await api.mergeBranch(AWKWARD_ID);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/branches/branch%2Fwith%20space/merge');
		expect(fetchMock.mock.calls[0][1].method).toBe('POST');
	});

	it('sends an empty body when no request is given', async () => {
		mockResponse(200, mergedBranch);
		await api.mergeBranch(BRANCH_ID);
		expect(fetchMock.mock.calls[0][1].body).toBe('{}');
	});

	it('serializes the note and resolutions it is given', async () => {
		mockResponse(200, mergedBranch);
		await api.mergeBranch(BRANCH_ID, {
			note: 'Confirmed by the 1881 census',
			resolutions: [{ stream_id: STREAM_ID, resolution: 'branch' }]
		});
		expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
			note: 'Confirmed by the 1881 census',
			resolutions: [{ stream_id: STREAM_ID, resolution: 'branch' }]
		});
	});

	it('returns the merge result untouched', async () => {
		mockResponse(200, mergedBranch);
		await expect(api.mergeBranch(BRANCH_ID)).resolves.toEqual(mergedBranch);
	});

	it('throws a 409 merge_conflicts refusal with its conflicts intact', async () => {
		const refusal: BranchMergeConflictError = {
			code: 'merge_conflicts',
			message: '1 of 1 conflicts have no resolution',
			conflicts: [
				{
					stream_id: STREAM_ID,
					supported_resolutions: ['branch', 'main'],
					entity_type: 'person',
					entity_name: 'Ada Lovelace',
					kind: 'edit_edit',
					fields: ['surname'],
					detail: 'Both sides changed surname to different values'
				}
			]
		};
		mockResponse(409, refusal);

		// `request()` rethrows the parsed body as-is with `status` stamped on, so
		// the extra `conflicts` field survives with no extra plumbing.
		await expect(api.mergeBranch(BRANCH_ID)).rejects.toEqual({ ...refusal, status: 409 });
	});
});

describe('resumeBranchMerge', () => {
	const resumed: BranchMergeResumeResult = {
		branch: {
			id: BRANCH_ID,
			name: 'census-1881',
			base_position: 12,
			status: 'merged',
			created_at: '2026-01-01T00:00:00Z',
			outcome: 'open',
			subjects: [],
			proof_summary_ids: []
		},
		merged_at_position: 128,
		replayed_event_count: 1,
		already_replayed_stream_ids: [],
		skipped_stream_ids: [],
		reprojected_stream_ids: []
	};

	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue({
			ok: true,
			status: 200,
			statusText: '',
			json: async () => resumed
		});
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('POSTs to /branches/{id}/merge/resume with the id URL-encoded', async () => {
		await expect(api.resumeBranchMerge('branch/with space')).resolves.toEqual(resumed);
		expect(fetchMock.mock.calls[0][0]).toBe(
			'/api/v1/branches/branch%2Fwith%20space/merge/resume'
		);
		expect(fetchMock.mock.calls[0][1].method).toBe('POST');
		expect(fetchMock.mock.calls[0][1].body).toBe('{}');
	});

	it('serializes the resolutions it is given', async () => {
		const resolutions = [
			{ stream_id: '55555555-5555-5555-5555-555555555555', resolution: 'main' as const }
		];
		await api.resumeBranchMerge(BRANCH_ID, { resolutions });
		expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ resolutions });
	});
});

describe('reverting a merge (#842)', () => {
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('POSTs the precheck and the revert with the id URL-encoded', async () => {
		const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, statusText: '', json: async () => ({}) });
		vi.stubGlobal('fetch', fetchMock);
		await api.precheckBranchMergeRevert('branch/x');
		await api.revertBranchMerge('branch/x', { reason: 'Wrong Ada' });
		expect(fetchMock.mock.calls.map(([url, init]) => [init.method, url, init.body])).toEqual([
			['POST', '/api/v1/branches/branch%2Fx/merge/revert/precheck', '{}'],
			['POST', '/api/v1/branches/branch%2Fx/merge/revert', '{"reason":"Wrong Ada"}']
		]);
	});

	it('recognizes the refusals the revert documents and nothing else', () => {
		expect(isBranchMergeRevertRefusal({ code: 'merge_revert_conflicts', message: 'x' })).toBe(true);
		expect(isBranchMergeRevertRefusal({ code: 'import_running', message: 'x' })).toBe(false);
		expect(isBranchMergeRevertRefusal({ code: 'merge_revert_stale' })).toBe(false);
		expect(isBranchMergeRevertRefusal(undefined)).toBe(false);
	});
});

describe('precheckBranchMerge', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue({
			ok: true,
			status: 200,
			statusText: '',
			json: async () => ({ blockers: [] })
		});
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('POSTs the proposed resolutions to /branches/{id}/merge/precheck', async () => {
		const resolutions = [
			{ stream_id: '55555555-5555-5555-5555-555555555555', resolution: 'main' as const }
		];
		await expect(api.precheckBranchMerge('branch/x', { resolutions })).resolves.toEqual({
			blockers: []
		});
		expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/branches/branch%2Fx/merge/precheck');
		expect(fetchMock.mock.calls[0][1].method).toBe('POST');
		expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ resolutions });
	});

	it('sends an empty body when given nothing', async () => {
		await api.precheckBranchMerge(BRANCH_ID);
		expect(fetchMock.mock.calls[0][1].body).toBe('{}');
	});
});

describe('isBranchMergeRefusal', () => {
	it.each([
		'merge_conflicts',
		'branch_not_active',
		'merge_already_claimed',
		'branch_too_large',
		'main_too_far_ahead',
		'merge_plan_stale',
		'merge_dangling_reference',
		'merge_empty',
		'merge_partially_applied',
		// The two 400s. Reachable when the merge's own conflict re-detection no
		// longer supports a resolution compare offered, or when the request body
		// itself fails validation - both refuse before anything is written.
		'invalid_resolution',
		'validation_error'
	])('recognises %s', (code) => {
		expect(isBranchMergeRefusal({ code, message: 'refused', status: 409 })).toBe(true);
	});

	it('does not require the optional conflicts array', () => {
		expect(isBranchMergeRefusal({ code: 'merge_plan_stale', message: 'main moved' })).toBe(true);
	});

	it('rejects an unrelated 409 from another endpoint', () => {
		expect(isBranchMergeRefusal({ code: 'CONFLICT', message: 'stale version', status: 409 })).toBe(
			false
		);
		expect(isBranchMergeRefusal({ code: 'CONFLICT_RETRY_FAILED', message: 'retry failed' })).toBe(
			false
		);
	});

	it('rejects a refusal-shaped value with no message', () => {
		expect(isBranchMergeRefusal({ code: 'merge_conflicts' })).toBe(false);
	});

	it('rejects null and non-objects', () => {
		expect(isBranchMergeRefusal(null)).toBe(false);
		expect(isBranchMergeRefusal(undefined)).toBe(false);
		expect(isBranchMergeRefusal('merge_conflicts')).toBe(false);
		expect(isBranchMergeRefusal(409)).toBe(false);
	});
});

/**
 * The allowlist in client.ts is hand-maintained; `internal/api/openapi.yaml` is
 * the source of truth. When `branchScope` is added to another operation,
 * without this test that addition is invisible here — the UI would keep reading
 * the mainline for an operation its author believes is scoped.
 *
 * The spec is parsed by line rather than with a YAML library because `web`
 * declares no YAML parser among its dependencies. The parse is deliberately
 * brittle: anything it does not recognise throws instead of quietly matching
 * nothing.
 */
describe('BRANCH_SCOPED_OPERATIONS vs openapi.yaml', () => {
	const SPEC_PATH = 'internal/api/openapi.yaml';
	const BRANCH_SCOPE_REF = "- $ref: '#/components/parameters/branchScope'";
	const TEMPLATE_ID = '11111111-1111-1111-1111-111111111111';

	interface SpecOperation {
		method: string;
		/** The templated path as written in the spec, e.g. `/persons/{id}`. */
		path: string;
		/** True when the operation declares the `branchScope` parameter. */
		scoped: boolean;
	}

	function parseOperations(spec: string): SpecOperation[] {
		const lines = spec.split('\n');
		const start = lines.indexOf('paths:');
		if (start === -1) {
			throw new Error(`${SPEC_PATH} has no top-level \`paths:\` key`);
		}

		const operations: SpecOperation[] = [];
		let path: string | null = null;
		let current: SpecOperation | null = null;

		for (let i = start + 1; i < lines.length; i++) {
			const line = lines[i];
			// A non-indented, non-blank line ends the paths block.
			if (/^\S/.test(line)) break;

			const pathMatch = /^ {2}(\/\S*):\s*$/.exec(line);
			if (pathMatch) {
				path = pathMatch[1];
				current = null;
				continue;
			}

			const methodMatch = /^ {4}(get|put|post|patch|delete|head|options):\s*$/.exec(line);
			if (methodMatch) {
				if (path === null) {
					throw new Error(`openapi.yaml:${i + 1}: operation outside any path`);
				}
				current = { method: methodMatch[1].toUpperCase(), path, scoped: false };
				operations.push(current);
				continue;
			}

			if (!line.includes('branchScope')) continue;

			// Operation-level parameter: eight spaces of indent, inside an
			// operation's own `parameters:` list. Path-level (six spaces) would
			// apply to every method on the path and is not modelled here.
			if (line === `        ${BRANCH_SCOPE_REF}`) {
				if (current === null) {
					throw new Error(`openapi.yaml:${i + 1}: branchScope outside any operation`);
				}
				current.scoped = true;
				continue;
			}

			throw new Error(
				`openapi.yaml:${i + 1}: unrecognised branchScope reference "${line.trim()}". ` +
					'If it is now declared at path level, teach this test to fan it out across ' +
					"that path's operations before trusting it again."
			);
		}

		return operations;
	}

	const operations = parseOperations(openapiSpec);
	const concrete = (path: string) => path.replace(/\{[^}]+\}/g, TEMPLATE_ID);

	it('parsed a plausible spec', () => {
		// Guards against a parser that silently matches nothing and passes.
		expect(operations.length).toBeGreaterThan(50);
		expect(operations.filter((op) => op.scoped).length).toBeGreaterThan(0);
	});

	it('accepts exactly the operations that declare branchScope', () => {
		const drift = operations
			.filter((op) => isBranchScopedRequest(op.method, concrete(op.path)) !== op.scoped)
			.map((op) =>
				op.scoped
					? `  MISSING: ${op.method} ${op.path} declares branchScope but the table rejects it`
					: `  EXTRA:   ${op.method} ${op.path} has no branchScope but the table accepts it`
			);

		expect(
			drift,
			'BRANCH_SCOPED_OPERATIONS in client.ts has drifted from internal/api/openapi.yaml.\n' +
				'Update the table (and the MainlineNotice coverage that depends on it):\n' +
				drift.join('\n')
		).toEqual([]);
	});
});

/**
 * `NOTE_MAX_LENGTH` is hand-copied from the spec, so it can drift silently: the
 * dialog would keep letting a note through that the server then refuses with
 * `400 validation_error`. Pinned here rather than in the component's own tests
 * because this is where the raw-spec import already lives (see above).
 *
 * Parsed by line for the same reason the branch-scope test is - `web` declares
 * no YAML parser - and just as brittle: a spec it cannot read throws rather than
 * quietly passing.
 */
describe('NOTE_MAX_LENGTH vs openapi.yaml', () => {
	function specNoteMaxLength(spec: string): number {
		const lines = spec.split('\n');
		const schema = lines.indexOf('    BranchMergeRequest:');
		if (schema === -1) {
			throw new Error('openapi.yaml has no `BranchMergeRequest` schema at the expected indent');
		}

		for (let i = schema + 1; i < lines.length; i++) {
			// A sibling schema at the same indent ends this one.
			if (/^ {4}\S/.test(lines[i])) break;
			if (lines[i] !== '        note:') continue;

			for (let j = i + 1; j < lines.length; j++) {
				// A sibling property at the same indent ends the `note` block.
				if (/^ {8}\S/.test(lines[j])) break;
				const match = /^ {10}maxLength: (\d+)$/.exec(lines[j]);
				if (match) return Number(match[1]);
			}
			throw new Error('openapi.yaml: `BranchMergeRequest.note` declares no maxLength');
		}

		throw new Error('openapi.yaml: `BranchMergeRequest` declares no `note` property');
	}

	it('matches the spec cap the server enforces', () => {
		expect(NOTE_MAX_LENGTH).toBe(specNoteMaxLength(openapiSpec));
	});
});

describe('recordLoadError (#899)', () => {
	it.each([
		['a 404', { status: 404, message: 'Resource not found' }],
		[
			'a 400 from a malformed id',
			{ status: 400, message: "Invalid format for parameter id: error unmarshaling 'xyz'" }
		]
	])('reads %s as not found, which a Retry cannot fix (#1096)', (_name, error) => {
		expect(recordLoadError(error, 'proof summary')).toEqual({
			title: 'Proof summary not found',
			message:
				'This proof summary could not be found. It may have been deleted, or the link may be wrong.',
			notFound: true
		});
	});

	it.each([
		['a 400 for another parameter (#940)', { status: 400, message: 'Invalid format for parameter branch: bad uuid' }],
		['a 400 with no binding detail (#940)', { status: 400, message: 'Version is required' }]
	])('passes %s message through', (_name, error) => {
		expect(recordLoadError(error, 'source')).toEqual({
			title: 'Source could not be loaded',
			message: error.message,
			notFound: false
		});
	});

	it.each([
		['a 500', { status: 500, message: 'boom' }],
		['a network failure', new TypeError('Failed to fetch')],
		['an error with no message', new TypeError('')],
		['nothing', undefined]
	])('reads %s as a friendly, retryable load error (#1096)', (_name, error) => {
		expect(recordLoadError(error, 'person')).toEqual({
			title: 'Person could not be loaded',
			message: 'Failed to load the person. Please try again.',
			notFound: false
		});
	});
});

describe('notFoundFailure (#1096)', () => {
	it('takes a page-specific sentence', () => {
		expect(notFoundFailure('branch', 'It may have been deleted.')).toEqual({
			title: 'Branch not found',
			message: 'It may have been deleted.',
			notFound: true
		});
	});
});

describe('isVersionConflict (#940)', () => {
	it.each([
		['a stale version', { status: 409, code: 'VERSION_CONFLICT' }, true],
		['a refusal', { status: 409, code: 'CONFLICT' }, false],
		['an operation-specific refusal', { status: 409, code: 'branch_not_active' }, false],
		['another status with the code', { status: 400, code: 'VERSION_CONFLICT' }, false],
		['no error', undefined, false]
	])('reads %s', (_name, error, want) => {
		expect(isVersionConflict(error)).toBe(want);
	});
});

describe('isStaleVersion (#988)', () => {
	it.each([
		['a stale version', { status: 409, code: 'VERSION_CONFLICT' }, true],
		['a stale version the retry hit again', { status: 409, code: 'CONFLICT_RETRY_FAILED' }, true],
		['a refusal', { status: 409, code: 'CONFLICT' }, false],
		['a lowercase refusal', { status: 409, code: 'conflict' }, false],
		['no error', undefined, false]
	])('reads %s', (_name, error, want) => {
		expect(isStaleVersion(error)).toBe(want);
	});
});

describe('mediaLabel (#1975)', () => {
	it.each([
		['its title', { title: 'Wedding', filename: 'w.jpg' }, 'Wedding'],
		['its filename', { title: '', filename: 'scan.png' }, 'scan.png'],
		['its first file path base name', { title: '', filename: '', files: [{ path: 'photos/one.jpg' }, { path: 'two.jpg' }] }, 'one.jpg'],
		['a Windows path base name', { title: '', filename: '', files: [{ path: 'C:\\photos\\one.jpg' }] }, 'one.jpg'],
		['Untitled for an empty path', { title: '', filename: '', files: [{ path: '' }] }, 'Untitled'],
		['Untitled for no file', { title: '', filename: '' }, 'Untitled']
	])('labels an item by %s', (_name, media, want) => {
		expect(mediaLabel(media)).toBe(want);
	});
});

describe('isBrowserImage (#2038)', () => {
	it.each([
		['image/jpeg', true],
		['image/webp', true],
		['image/tiff', false],
		['image/heic', false],
		['application/pdf', false]
	])('%s is %s', (mimeType, want) => {
		expect(isBrowserImage(mimeType)).toBe(want);
	});
});

// A stale version is retried once; a refusal is not, and keeps its message (#1106).
describe('person sub-resource conflict retry', () => {
	const NAME_PATH = '/api/v1/persons/p1/names/n1';
	let fetchMock: ReturnType<typeof vi.fn>;

	function reply(status: number, body: unknown) {
		return { ok: status >= 200 && status < 300, status, statusText: '', json: async () => body };
	}

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('throws a refusal after one request, as it came', async () => {
		const refusal = { code: 'CONFLICT', message: 'The primary name cannot be deleted' };
		fetchMock.mockResolvedValue(reply(409, refusal));

		await expect(api.deletePersonName('p1', 'n1')).rejects.toEqual({ ...refusal, status: 409 });
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toBe(NAME_PATH);
	});

	it('retries a stale version once', async () => {
		fetchMock
			.mockResolvedValueOnce(reply(409, { code: 'VERSION_CONFLICT', message: 'stale' }))
			.mockResolvedValueOnce(reply(204, undefined));

		await api.deletePersonName('p1', 'n1');
		expect(fetchMock).toHaveBeenCalledTimes(2);
	});

	it('marks a stale version that the retry hits again', async () => {
		fetchMock.mockResolvedValue(reply(409, { code: 'VERSION_CONFLICT', message: 'stale' }));

		await expect(api.deletePersonName('p1', 'n1')).rejects.toMatchObject({
			status: 409,
			code: 'CONFLICT_RETRY_FAILED'
		});
	});
});

describe('unauthorized handler (#1408)', () => {
	afterEach(() => {
		setUnauthorizedHandler(null);
		vi.unstubAllGlobals();
	});

	function respond(status: number, body: unknown) {
		vi.stubGlobal(
			'fetch',
			vi.fn().mockResolvedValue({ ok: status < 400, status, json: async () => body })
		);
	}

	it('fires when the session is gone', async () => {
		const handler = vi.fn();
		setUnauthorizedHandler(handler);
		respond(401, { code: 'UNAUTHENTICATED', message: 'Sign in to continue' });
		await expect(api.listPersons()).rejects.toMatchObject({ status: 401 });
		expect(handler).toHaveBeenCalledOnce();
	});

	it('does not fire for a wrong password, which is the form\'s to show', async () => {
		const handler = vi.fn();
		setUnauthorizedHandler(handler);
		respond(401, { code: 'INVALID_CREDENTIALS', message: 'The username or password is wrong' });
		await expect(api.signIn({ username: 'ada', password: 'x' })).rejects.toMatchObject({
			code: 'INVALID_CREDENTIALS'
		});
		expect(handler).not.toHaveBeenCalled();
	});

	// The methods that call `fetch` directly rather than through `request()`
	// (multipart bodies, text or streamed responses) must fire it too (#1421).
	const file = new File(['0 HEAD'], 'tree.ged');
	const rawFetchCalls: Array<[string, () => Promise<unknown>]> = [
		['importGedcom', () => api.importGedcom(file)],
		['startGedcomImport', () => api.startGedcomImport(file)],
		['exportGedcom', () => api.exportGedcom()],
		['previewGedcomExport', () => api.previewGedcomExport()],
		['exportTree', () => api.exportTree()],
		['exportPersons', () => api.exportPersons('csv')],
		['exportFamilies', () => api.exportFamilies('csv')],
		['exportSources', () => api.exportSources('json')],
		['exportCitations', () => api.exportCitations('json')],
		['exportEvents', () => api.exportEvents('csv')],
		['exportAttributes', () => api.exportAttributes('csv')],
		['uploadPersonMedia', () => api.uploadPersonMedia('p1', file, 'Portrait')],
		['uploadFamilyMedia', () => api.uploadFamilyMedia('f1', file, 'Certificate')],
		['uploadSourceMedia', () => api.uploadSourceMedia('s1', file, 'Scan')],
		['getAhnentafelText', () => api.getAhnentafelText('p1')]
	];

	it.each([
		['importGedcom', () => api.importGedcom(file)],
		['startGedcomImport', () => api.startGedcomImport(file)]
	])("%s rejects an oversize file with the server's message (#2116)", async (_name, call) => {
		respond(413, { code: 'file_too_large', message: 'File too large (max 50 MB)' });
		await expect(call()).rejects.toMatchObject({
			status: 413,
			code: 'file_too_large',
			message: 'File too large (max 50 MB)'
		});
	});

	it.each(rawFetchCalls)('fires when %s finds the session gone', async (_name, call) => {
		const handler = vi.fn();
		setUnauthorizedHandler(handler);
		respond(401, { code: 'UNAUTHENTICATED', message: 'Sign in to continue' });
		await expect(call()).rejects.toMatchObject({ status: 401, code: 'UNAUTHENTICATED' });
		expect(handler).toHaveBeenCalledOnce();
	});
});

describe('isMediaFileMissing (#100)', () => {
	afterEach(() => vi.unstubAllGlobals());

	it.each([
		['a file that is there', () => new Response('bytes'), false],
		['a lost file', () => Response.json({ code: 'file_missing', message: 'gone' }, { status: 404 }), true],
		['an unknown item', () => Response.json({ code: 'not_found', message: 'none' }, { status: 404 }), false],
		['a server error', () => Response.json({ code: 'INTERNAL_ERROR', message: 'oops' }, { status: 500 }), false]
	])('tells %s', async (_, answer, missing) => {
		const fetchMock = vi.fn().mockResolvedValue(answer());
		vi.stubGlobal('fetch', fetchMock);
		await expect(api.isMediaFileMissing('m-1')).resolves.toBe(missing);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/media/m-1/content');
	});
});

describe('checkBackup (#1833)', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('resolves when a backup can be made, fetching no archive', async () => {
		const fetchMock = vi.fn().mockResolvedValue(Response.json({ missing_media_files: 2 }));
		vi.stubGlobal('fetch', fetchMock);
		await expect(api.checkBackup()).resolves.toEqual({ missing_media_files: 2 });
		expect(fetchMock).toHaveBeenCalledOnce();
		expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/backup/check');
	});

	it('rejects a refused backup with its reason', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn().mockResolvedValue({
				ok: false,
				status: 409,
				json: async () => ({ code: 'backup_needs_rebuild', message: 'Run "myfamily rebuild" first' })
			})
		);
		await expect(api.checkBackup()).rejects.toMatchObject({
			status: 409,
			code: 'backup_needs_rebuild',
			message: 'Run "myfamily rebuild" first'
		});
	});

	it('links the archive itself', () => {
		expect(api.backupUrl()).toBe('/api/v1/backup');
	});

	it('asks for a full backup, with the uploads whatever the setting (#2249)', async () => {
		const fetchMock = vi.fn().mockResolvedValue(Response.json({ missing_media_files: 0 }));
		vi.stubGlobal('fetch', fetchMock);
		await api.checkBackup(true);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/backup/check?full=true');
		expect(api.backupUrl(true)).toBe('/api/v1/backup?full=true');
	});
});
