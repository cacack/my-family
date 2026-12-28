/**
 * Shared wiring between the Playwright config, the global setup that seeds the
 * fixture over the real API, and the specs that read it back.
 *
 * The seeded ids travel through a JSON file rather than a module-level export:
 * global setup and every worker are separate processes, so anything assigned in
 * memory here would be `undefined` by the time a spec looked at it.
 */
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

/**
 * Deliberately not 8080: a developer's `make run` or `npm run dev` lives there,
 * and a suite that quietly attached to it would seed a real database.
 */
export const E2E_PORT = Number(process.env.E2E_PORT ?? 8181);
export const BASE_URL = `http://127.0.0.1:${E2E_PORT}`;
export const API_BASE = `${BASE_URL}/api/v1`;
/** The accounts-mode server accounts-server.ts starts beside the suite's own. */
export const E2E_ACCOUNTS_PORT = Number(process.env.E2E_ACCOUNTS_PORT ?? E2E_PORT + 1);
export const ACCOUNTS_BASE_URL = `http://127.0.0.1:${E2E_ACCOUNTS_PORT}`;

/** The single binary `make binary` builds at the repository root. */
export const BINARY = fileURLToPath(new URL('../../myfamily', import.meta.url));

/** Playwright's `outputDir`. It is wiped once *before* global setup, never after. */
export const OUTPUT_DIR = resolve(here, '..', 'test-results');
const SEED_FILE = resolve(OUTPUT_DIR, 'seed.json');

/** The environment variable that names the run's own directory, which playwright.config.ts creates. */
export const DB_DIR_ENV = 'MYFAMILY_E2E_DB_DIR';

/** The server's MEDIA_LIBRARY_DIR: an imported FILE path shows the file a spec writes there. */
export function mediaLibraryDir(): string {
	return join(process.env[DB_DIR_ENV] as string, 'library');
}

/** A person seeded on main and then edited on a branch. */
export interface SeededPerson {
	id: string;
	/** As `formatPersonName` renders it, which is what the UI shows. */
	name: string;
	/** `birth_place` as the mainline has it. */
	mainBirthPlace: string;
	/** `birth_place` as the branch has it - the branch-only value. */
	branchBirthPlace: string;
}

export interface SeedData {
	/**
	 * A branch touched by nothing else, so the switcher smoke's assertions about
	 * its person hold no matter what order the specs run in.
	 */
	switcher: {
		branchId: string;
		branchName: string;
		person: SeededPerson;
	};
	/**
	 * A second branch, with its own person, carrying a real `edit_edit` conflict
	 * for the merge review to render and resolve. Merging it is terminal, which
	 * is precisely why it shares no entity with `switcher`.
	 */
	merge: {
		branchId: string;
		branchName: string;
		/** Edited on both sides, on the same field - the conflict. */
		person: SeededPerson;
		/** The contested field, as the conflict reports it. */
		conflictField: string;
		/** The contested field's readable label, as the review renders it. */
		conflictFieldLabel: string;
		/** The merge person's birth place when the branch forked - the "base". */
		baseBirthPlace: string;
		/** Edited on the branch only, so the diff has a second entity type. */
		familyId: string;
		familyName: string;
		familyBranchMarriagePlace: string;
	};
	/**
	 * Mainline records that exist only so the whole-app guards have a detail
	 * page of every remaining kind to visit: a source, and a person imported by
	 * GEDCOM (burial places only arrive that way) whose birth place, burial
	 * place and surname address the place, cemetery and surname pages. The
	 * repository and that person's evidence records are for the headings sweep.
	 */
	detail: {
		sourceId: string;
		/** The ID of the person's birth place, which `/browse/places/{id}` shows. */
		placeId: string;
		/** A `/browse/cemeteries` key: the person's burial place. */
		cemetery: string;
		surname: string;
		repositoryId: string;
		analysisId: string;
		researchLogId: string;
		proofSummaryId: string;
	};
	/**
	 * Two snapshots bracketing the mainline seeding: `before` on the empty store,
	 * `after` once every mainline write (and every branch write) has landed. Their
	 * comparison therefore holds the merge person's mainline edit and must not
	 * hold its branch edit.
	 */
	snapshots: {
		beforeId: string;
		beforeName: string;
		afterId: string;
		afterName: string;
	};
}

/**
 * Ids and names in a seed come back from HTTP responses, and this file writes
 * them to disk. Each one is checked against the shape it is supposed to have,
 * and what gets written is the *matched* text rather than the response string.
 *
 * The point is a better failure: an API that starts returning a differently
 * shaped id fails here, naming the field, instead of surfacing three files away
 * as a locator that mysteriously matches nothing. It also keeps response text
 * from flowing directly into `writeFileSync`, which is what CodeQL's
 * `js/http-to-file-access` rule objects to.
 */
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
/** Human-readable text the UI renders: names, places, branch labels. */
const DISPLAY = /^[\p{L}\p{N} '&.,()-]{1,120}$/u;
/** A snake_case API field name, e.g. `birth_place`. */
const FIELD = /^[a-z][a-z0-9_]{0,39}$/;

function matched(pattern: RegExp, value: string, field: string): string {
	const found = pattern.exec(value);
	if (found === null) {
		throw new Error(
			`E2E seed: ${field} is not the shape this suite expects: ${JSON.stringify(value)}`
		);
	}
	return found[0];
}

const asId = (value: string, field: string) => matched(UUID, value, field);
const asText = (value: string, field: string) => matched(DISPLAY, value, field);

function checkPerson(person: SeededPerson, field: string): SeededPerson {
	return {
		id: asId(person.id, `${field}.id`),
		name: asText(person.name, `${field}.name`),
		mainBirthPlace: asText(person.mainBirthPlace, `${field}.mainBirthPlace`),
		branchBirthPlace: asText(person.branchBirthPlace, `${field}.branchBirthPlace`)
	};
}

export function writeSeed(seed: SeedData): void {
	const checked: SeedData = {
		switcher: {
			branchId: asId(seed.switcher.branchId, 'switcher.branchId'),
			branchName: asText(seed.switcher.branchName, 'switcher.branchName'),
			person: checkPerson(seed.switcher.person, 'switcher.person')
		},
		merge: {
			branchId: asId(seed.merge.branchId, 'merge.branchId'),
			branchName: asText(seed.merge.branchName, 'merge.branchName'),
			person: checkPerson(seed.merge.person, 'merge.person'),
			conflictField: matched(FIELD, seed.merge.conflictField, 'merge.conflictField'),
			conflictFieldLabel: asText(seed.merge.conflictFieldLabel, 'merge.conflictFieldLabel'),
			baseBirthPlace: asText(seed.merge.baseBirthPlace, 'merge.baseBirthPlace'),
			familyId: asId(seed.merge.familyId, 'merge.familyId'),
			familyName: asText(seed.merge.familyName, 'merge.familyName'),
			familyBranchMarriagePlace: asText(
				seed.merge.familyBranchMarriagePlace,
				'merge.familyBranchMarriagePlace'
			)
		},
		detail: {
			sourceId: asId(seed.detail.sourceId, 'detail.sourceId'),
			placeId: asId(seed.detail.placeId, 'detail.placeId'),
			cemetery: asText(seed.detail.cemetery, 'detail.cemetery'),
			surname: asText(seed.detail.surname, 'detail.surname'),
			repositoryId: asId(seed.detail.repositoryId, 'detail.repositoryId'),
			analysisId: asId(seed.detail.analysisId, 'detail.analysisId'),
			researchLogId: asId(seed.detail.researchLogId, 'detail.researchLogId'),
			proofSummaryId: asId(seed.detail.proofSummaryId, 'detail.proofSummaryId')
		},
		snapshots: {
			beforeId: asId(seed.snapshots.beforeId, 'snapshots.beforeId'),
			beforeName: asText(seed.snapshots.beforeName, 'snapshots.beforeName'),
			afterId: asId(seed.snapshots.afterId, 'snapshots.afterId'),
			afterName: asText(seed.snapshots.afterName, 'snapshots.afterName')
		}
	};

	mkdirSync(OUTPUT_DIR, { recursive: true });
	writeFileSync(SEED_FILE, JSON.stringify(checked, null, 2), 'utf-8');
}

export function readSeed(): SeedData {
	return JSON.parse(readFileSync(SEED_FILE, 'utf-8')) as SeedData;
}
