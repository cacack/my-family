/**
 * Seeds the fixture the E2E specs run against, over the real HTTP API.
 *
 * Nothing here goes through the UI: the point of this suite is that the browser
 * finds a real stack already holding real data, so the setup uses the same
 * endpoints the app does and no others.
 *
 * The Playwright config boots the binary on a SQLite file created fresh for
 * each run (`SQLITE_PATH` in `playwright.config.ts`), so every run starts from
 * an empty database. That is what makes this setup safe to write
 * unconditionally - there is nothing to clean up and nothing to collide with.
 *
 * Two ordering rules are load-bearing:
 *
 * 1. **Every mainline entity a branch edits is created before either branch is.** A branch's
 *    first write to a stream continues main's version line *as of its base
 *    position* (ADR-005; every event store backend does this). An entity
 *    created after the fork seeds at version 0, so a branch-scoped update
 *    quoting the version the create returned is refused with a version
 *    conflict.
 * 2. **The branch-side edit precedes the conflicting mainline edit.** Both quote
 *    the version the create returned; doing main first would move main's line
 *    on and leave the branch write quoting a stale version.
 *
 * Snapshots write no events, so the two that bracket everything below move no
 * position and cannot disturb either rule.
 */
import { API_BASE, writeSeed, type SeedData } from './seed';

interface CreatedPerson {
	id: string;
	given_name?: string;
	surname?: string;
	version: number;
}

interface CreatedFamily {
	id: string;
	version: number;
}

interface CreatedRecord {
	id: string;
}

interface ImportResult {
	persons_imported: number;
}

interface PersonList {
	items: { id: string }[];
	total: number;
}

interface PlaceList {
	items: { id: string; key: string }[];
}

interface CreatedBranch {
	id: string;
	name: string;
}

interface CreatedSnapshot {
	id: string;
	name: string;
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
	const response = await fetch(`${API_BASE}${path}`, {
		method,
		headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	if (!response.ok) {
		throw new Error(
			`E2E seed: ${method} ${path} responded ${response.status}: ${await response.text()}`
		);
	}
	return (await response.json()) as T;
}

/** Imports a GEDCOM document, the only way the API takes life events such as a burial. */
async function importGedcom(lines: string[]): Promise<ImportResult> {
	const form = new FormData();
	form.append('file', new Blob([lines.join('\n')], { type: 'text/plain' }), 'seed.ged');
	const response = await fetch(`${API_BASE}/gedcom/import`, { method: 'POST', body: form });
	if (!response.ok) {
		throw new Error(
			`E2E seed: POST /gedcom/import responded ${response.status}: ${await response.text()}`
		);
	}
	return (await response.json()) as ImportResult;
}

/** The name the UI renders, mirroring `formatPersonName` in the API client. */
function displayName(person: CreatedPerson): string {
	return [person.given_name, person.surname]
		.map((part) => (part ?? '').trim())
		.filter((part) => part.length > 0)
		.join(' ');
}

export default async function globalSetup(): Promise<void> {
	// --- Opening snapshot, on the empty store -----------------------------
	const beforeSnapshot = await call<CreatedSnapshot>('POST', '/snapshots', {
		name: 'E2E Before Seeding',
		description: 'Taken on the empty store'
	});

	// --- Mainline ---------------------------------------------------------
	const switcherPerson = await call<CreatedPerson>('POST', '/persons', {
		given_name: 'Wilhelmina',
		surname: 'Hartwell',
		birth_place: 'Springfield, Illinois'
	});
	const mergeBaseBirthPlace = 'Old Harbour';
	const mergePerson = await call<CreatedPerson>('POST', '/persons', {
		given_name: 'Bartholomew',
		surname: 'Hartwell',
		birth_place: mergeBaseBirthPlace
	});
	const family = await call<CreatedFamily>('POST', '/families', {
		partner1_id: switcherPerson.id,
		partner2_id: mergePerson.id,
		relationship_type: 'marriage',
		marriage_place: 'Old Chapel'
	});

	// The source, place, cemetery and surname detail pages the whole-app
	// guards visit (`routes.ts`).
	const source = await call<CreatedRecord>('POST', '/sources', {
		source_type: 'church_record',
		title: 'Millbrook Parish Register'
	});
	const detailSurname = 'Ashgrove';
	const detailPlace = 'Millbrook, Ohio';
	const detailCemetery = 'Millbrook Cemetery';
	const imported = await importGedcom([
		'0 HEAD',
		'1 GEDC',
		'2 VERS 5.5.1',
		'1 CHAR UTF-8',
		'0 @I1@ INDI',
		`1 NAME Cornelius /${detailSurname}/`,
		'1 BIRT',
		'2 DATE 3 MAR 1841',
		`2 PLAC ${detailPlace}`,
		'1 BURI',
		'2 DATE 9 NOV 1902',
		`2 PLAC ${detailCemetery}`,
		'0 TRLR',
		''
	]);
	if (imported.persons_imported !== 1) {
		throw new Error(`E2E seed: GEDCOM import created ${imported.persons_imported} persons, not 1`);
	}
	// The place page is addressed by the place's ID.
	const places = await call<PlaceList>('GET', '/places?limit=100');
	const detailPlaceId = places.items.find((p) => p.key === 'millbrook,ohio')?.id;
	if (!detailPlaceId) {
		throw new Error(`E2E seed: /places does not list ${detailPlace}`);
	}
	// A guard visiting an empty page proves little, so check each one has the
	// imported person to show.
	for (const [kind, key] of [
		['places', detailPlaceId],
		['cemeteries', detailCemetery],
		['surnames', detailSurname]
	]) {
		const listed = await call<PersonList>(
			'GET',
			`/browse/${kind}/${encodeURIComponent(key)}/persons`
		);
		if (listed.total !== 1) {
			throw new Error(`E2E seed: /browse/${kind}/${key} lists ${listed.total} persons, not 1`);
		}
	}

	// --- Branches (after every mainline create - see rule 1 above) ---------
	const switcherBranch = await call<CreatedBranch>('POST', '/branches', {
		name: 'E2E Switcher Line',
		description: 'Branch the switcher smoke scopes to'
	});
	const mergeBranch = await call<CreatedBranch>('POST', '/branches', {
		name: 'E2E Merge Line',
		description: 'Branch the merge review smoke promotes'
	});

	// --- Branch-scoped edits ----------------------------------------------
	const switcherBranchBirthPlace = 'Branchside Cottage';
	await call('PUT', `/persons/${switcherPerson.id}?branch=${switcherBranch.id}`, {
		birth_place: switcherBranchBirthPlace,
		version: switcherPerson.version
	});

	const mergeBranchBirthPlace = 'Branch View';
	await call('PUT', `/persons/${mergePerson.id}?branch=${mergeBranch.id}`, {
		birth_place: mergeBranchBirthPlace,
		version: mergePerson.version
	});

	const familyBranchMarriagePlace = 'Branch Chapel';
	await call('PUT', `/families/${family.id}?branch=${mergeBranch.id}`, {
		marriage_place: familyBranchMarriagePlace,
		version: family.version
	});

	// --- The conflicting mainline edit (see rule 2 above) ------------------
	// Same entity, same field as the merge branch's edit, so the comparison
	// reports an `edit_edit` the review UI has to make the user decide.
	const mergeMainBirthPlace = 'Mainline Manor';
	await call('PUT', `/persons/${mergePerson.id}`, {
		birth_place: mergeMainBirthPlace,
		version: mergePerson.version
	});

	// --- Closing snapshot, after every write above ------------------------
	const afterSnapshot = await call<CreatedSnapshot>('POST', '/snapshots', {
		name: 'E2E After Seeding'
	});

	// --- Records only page-conventions.spec.ts visits ----------------------
	// Created after the closing snapshot, so its comparison doesn't list them:
	// their type filter is wider than a phone at the Larger font size, which
	// fails the layout guard. No branch edits them, so rule 1 doesn't apply. The
	// evidence is about the imported person, not one the branch specs use.
	const repository = await call<CreatedRecord>('POST', '/repositories', {
		name: 'Millbrook County Archive'
	});
	const { items: detailPersons } = await call<PersonList>(
		'GET',
		`/browse/surnames/${encodeURIComponent(detailSurname)}/persons`
	);
	const subject = detailPersons[0].id;
	const analysis = await call<CreatedRecord>('POST', '/evidence-analyses', {
		fact_type: 'person_birth',
		subject_id: subject,
		conclusion: 'Born in Millbrook'
	});
	const researchLog = await call<CreatedRecord>('POST', '/research-logs', {
		subject_id: subject,
		subject_type: 'person',
		repository: 'Millbrook County Archive',
		search_description: 'Baptism register, 1841',
		outcome: 'found',
		search_date: '2024-05-01T00:00:00Z'
	});
	const proofSummary = await call<CreatedRecord>('POST', '/proof-summaries', {
		fact_type: 'person_birth',
		subject_id: subject,
		conclusion: 'Born in Millbrook',
		argument: 'The register names the parish'
	});

	const seed: SeedData = {
		switcher: {
			branchId: switcherBranch.id,
			branchName: switcherBranch.name,
			person: {
				id: switcherPerson.id,
				name: displayName(switcherPerson),
				mainBirthPlace: 'Springfield, Illinois',
				branchBirthPlace: switcherBranchBirthPlace
			}
		},
		merge: {
			branchId: mergeBranch.id,
			branchName: mergeBranch.name,
			person: {
				id: mergePerson.id,
				name: displayName(mergePerson),
				mainBirthPlace: mergeMainBirthPlace,
				branchBirthPlace: mergeBranchBirthPlace
			},
			conflictField: 'birth_place',
			conflictFieldLabel: 'Birth place',
			baseBirthPlace: mergeBaseBirthPlace,
			familyId: family.id,
			familyName: `${displayName(switcherPerson)} & ${displayName(mergePerson)}`,
			familyBranchMarriagePlace
		},
		detail: {
			sourceId: source.id,
			placeId: detailPlaceId,
			cemetery: detailCemetery,
			surname: detailSurname,
			repositoryId: repository.id,
			analysisId: analysis.id,
			researchLogId: researchLog.id,
			proofSummaryId: proofSummary.id
		},
		snapshots: {
			beforeId: beforeSnapshot.id,
			beforeName: beforeSnapshot.name,
			afterId: afterSnapshot.id,
			afterName: afterSnapshot.name
		}
	};

	writeSeed(seed);
}
