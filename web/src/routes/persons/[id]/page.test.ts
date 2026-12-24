import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import Page from './+page.svelte';
import SearchBox from '#lib/components/SearchBox.svelte';
import AccessibilityPanel from '#lib/components/AccessibilityPanel.svelte';
import { buttonVariants } from '#lib/components/ui/button/index.js';
import { cn } from '#lib/utils.js';
import type * as apiModule from '#lib/api/client.js';
import type { PersonDetail } from '#lib/api/client.js';
import { goto } from '$app/navigation';
import { signInAs } from '#lib/test/roles.js';
import { homePerson, loadHomePerson } from '#lib/stores/homePerson.svelte.js';
import { auth } from '#lib/stores/access.svelte.js';
import { bostonCandidate, pickFirstCandidate, setGeocoderEnabled } from '#lib/test/geocode.js';

const PERSON_ID = '11111111-1111-1111-1111-111111111111';
const BRANCH_ID = '44444444-4444-4444-4444-444444444444';

const {
	branchState,
	getPerson,
	setPersonBrickWall,
	resolvePersonBrickWall,
	getPersonHistory,
	listPersonMedia,
	getPersonRestorePoints,
	updatePerson,
	deletePerson,
	getPersonNames,
	updatePersonName,
	getPersonLifeEvents,
	getPersonAssociations,
	getHomePerson,
	geocodePlace,
	pageState
} = vi.hoisted(() => ({
	// The real store exposes a read-only view, so the active branch is injected.
	branchState: { id: null as string | null },
	getPerson: vi.fn(),
	setPersonBrickWall: vi.fn(),
	resolvePersonBrickWall: vi.fn(),
	getPersonHistory: vi.fn(async () => ({ items: [], total: 0 })),
	listPersonMedia: vi.fn(async () => ({ items: [], total: 0 })),
	getPersonRestorePoints: vi.fn(async () => ({ items: [], total: 0, has_more: false })),
	updatePerson: vi.fn(),
	deletePerson: vi.fn(),
	getPersonNames: vi.fn(async () => ({ items: [] as apiModule.PersonName[], total: 0 })),
	updatePersonName: vi.fn(),
	getPersonLifeEvents: vi.fn(async () => ({ items: [] as apiModule.LifeEvent[], total: 0 })),
	getPersonAssociations: vi.fn(async (): Promise<apiModule.Association[]> => []),
	getHomePerson: vi.fn(),
	geocodePlace: vi.fn(),
	// The history state a navigation left, e.g. a create's converted dates.
	pageState: {} as App.PageState
}));

/**
 * This page mounts several self-fetching panels (media, citations, evidence,
 * names, history). None of them is under test, so every method other than the
 * three that matter answers with a shape that satisfies the list-ish responses
 * they all expect.
 */
const EMPTY_RESPONSE = {
	items: [],
	total: 0,
	citations: [],
	analyses: [],
	conflicts: [],
	logs: [],
	summaries: [],
	sources: [],
	names: []
};

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	const stubs: Record<string, unknown> = {
		getPerson,
		setPersonBrickWall,
		resolvePersonBrickWall,
		getPersonHistory,
		listPersonMedia,
		getPersonRestorePoints,
		updatePerson,
		deletePerson,
		getPersonNames,
		updatePersonName,
		getPersonLifeEvents,
		getPersonAssociations,
		getHomePerson,
		geocodePlace,
		// These two answer with a bare array rather than a wrapper object.
		getConflictsBySubject: vi.fn(async () => []),
		getResearchLogsBySubject: vi.fn(async () => [])
	};
	const api = new Proxy(stubs, {
		get(target, prop: string) {
			if (!(prop in target)) {
				target[prop] = prop.endsWith('Url')
					? () => ''
					: vi.fn(async () => ({ ...EMPTY_RESPONSE }));
			}
			return target[prop];
		}
	});
	return { ...actual, api };
});

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({
	activeBranch: branchState
}));

vi.mock('$app/state', () => ({
	get page() {
		return { params: { id: PERSON_ID }, url: new URL(`http://localhost/persons/${PERSON_ID}`), state: pageState };
	}
}));

vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

async function openActionMenu(name: 'Charts' | 'More actions') {
	// bits-ui opens on pointerdown, not click.
	await fireEvent.pointerDown(await screen.findByRole('button', { name }), { button: 0, pointerType: 'mouse' });
	return screen.findByRole('menu');
}

async function chooseDelete() {
	await fireEvent.click(within(await openActionMenu('More actions')).getByRole('menuitem', { name: 'Delete' }));
}

function person(overrides: Partial<PersonDetail> = {}): PersonDetail {
	return {
		id: PERSON_ID,
		given_name: 'Ada',
		surname: 'Lovelace',
		version: 3,
		...overrides
	};
}

describe('Person detail brick-wall controls', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person());
	});

	it('offers the brick-wall control on the mainline', async () => {
		render(Page);
		const button = await screen.findByRole('button', { name: 'Mark as Brick Wall' });
		// A bordered (outline) button, not a ghost one that reads as plain text (#897).
		expect(button.getAttribute('data-slot')).toBe('button');
		expect(button.className).toBe(cn(buttonVariants({ variant: 'outline' })));
	});

	// `PUT`/`DELETE /persons/{id}/brick-wall` declare no `branch` parameter, so
	// these writes would land on the mainline while the banner promises the
	// branch. The controls are withdrawn rather than silently lying.
	it('withdraws the brick-wall control while a research branch is active', async () => {
		branchState.id = BRANCH_ID;

		render(Page);

		expect(await screen.findByText(/recorded on the mainline only/)).toBeDefined();
		expect(screen.queryByRole('button', { name: 'Mark as Brick Wall' })).toBeNull();
		expect(setPersonBrickWall).not.toHaveBeenCalled();
	});

	it('withdraws the resolve control on a branch, keeping the brick wall visible', async () => {
		branchState.id = BRANCH_ID;
		getPerson.mockResolvedValue(
			person({ brick_wall_note: 'No baptism record found', brick_wall_since: '2026-01-15T10:30:00Z' })
		);

		render(Page);

		expect(await screen.findByText('No baptism record found')).toBeDefined();
		expect(screen.queryByRole('button', { name: /Resolve Brick Wall/ })).toBeNull();
		expect(screen.getByText(/recorded on the mainline only/)).toBeDefined();
		expect(resolvePersonBrickWall).not.toHaveBeenCalled();
	});
});

describe('Person detail profile photo (#1871)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
	});

	it('shows the profile photo in the header', async () => {
		getPerson.mockResolvedValue(person({ profile_photo_id: 'photo-1' }));
		render(Page);

		const header = (await screen.findByRole('heading', { name: 'Ada Lovelace', level: 1 })).closest('.person-header')!;
		expect(header.querySelector('[data-testid="profile-photo-image"]')).not.toBeNull();
	});

	it('shows a silhouette when there is none', async () => {
		getPerson.mockResolvedValue(person());
		render(Page);

		const header = (await screen.findByRole('heading', { name: 'Ada Lovelace', level: 1 })).closest('.person-header')!;
		expect(header.querySelector('[data-testid="profile-photo"] svg')).not.toBeNull();
		expect(header.querySelector('[data-testid="profile-photo-image"]')).toBeNull();
	});
});

describe('Person detail birth and death notes (#1718)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
	});

	/** The Birth or Death section's fields, as "label: value" lines. */
	async function sectionFields(title: string) {
		const section = (await screen.findByRole('heading', { name: title, level: 2 })).closest('section')!;
		return Array.from(section.querySelectorAll('dt')).map(
			(dt) => `${dt.textContent?.trim()}: ${dt.nextElementSibling?.textContent?.trim()}`
		);
	}

	it('shows the notes in the Birth and Death sections', async () => {
		getPerson.mockResolvedValue(
			person({ birth_notes: 'No baptism found.\nAge 13 in 1851.', death_notes: 'Drowned' })
		);
		render(Page);

		expect(await sectionFields('Birth')).toContain('Notes: No baptism found.\nAge 13 in 1851.');
		expect(await sectionFields('Death')).toContain('Notes: Drowned');
	});

	it('leaves out the Notes row when there are none', async () => {
		getPerson.mockResolvedValue(person({ death_notes: 'Drowned' }));
		render(Page);

		expect((await sectionFields('Birth')).some((field) => field.startsWith('Notes:'))).toBe(false);
		expect(await sectionFields('Death')).toContain('Notes: Drowned');
	});
});

describe('Person detail badge counts (#823)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person());
		getPersonHistory.mockResolvedValue({ ...EMPTY_RESPONSE, total: 4 });
		listPersonMedia.mockResolvedValue({ ...EMPTY_RESPONSE, total: 2 });
		vi.spyOn(console, 'warn').mockImplementation(() => {});
	});

	it('shows the history count once the person has loaded', async () => {
		render(Page);
		const heading = await screen.findByRole('heading', { name: /History/ });
		await waitFor(() => expect(heading.textContent).toContain('4'));
	});

	// A person created on a branch used to fail here: the history lookup ran in
	// the same try as the person, so its failure blanked the whole page.
	it('still renders the person when the history count fails', async () => {
		branchState.id = BRANCH_ID;
		getPersonHistory.mockRejectedValue({ message: 'Person not found' });

		render(Page);

		expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeDefined();
		expect(screen.queryByText('Person not found')).toBeNull();
		const heading = screen.getByRole('heading', { name: /History/ });
		await waitFor(() => expect(getPersonHistory).toHaveBeenCalled());
		expect(heading.textContent?.trim()).toBe('History');
	});

	it('still renders the person when the media count fails', async () => {
		listPersonMedia.mockRejectedValue({ message: 'boom' });

		render(Page);

		expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeDefined();
		// The gallery reports its own failure; the page itself stays usable.
		await waitFor(() => expect(listPersonMedia).toHaveBeenCalled());
		expect(screen.getByRole('button', { name: 'Edit' })).toBeDefined();
	});
});

describe('Person detail rollback on a branch (#824)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person());
		getPersonHistory.mockResolvedValue({ ...EMPTY_RESPONSE });
		listPersonMedia.mockResolvedValue({ ...EMPTY_RESPONSE });
		getPersonRestorePoints.mockResolvedValue({ items: [], total: 0, has_more: false });
	});

	async function openHistory() {
		await fireEvent.click(await screen.findByRole('button', { name: /History/ }));
	}

	it('offers the Restore tab on the mainline', async () => {
		render(Page);
		await openHistory();
		expect(screen.getByRole('button', { name: 'Restore' })).toBeDefined();
		expect(screen.queryByText(/work on the mainline only/)).toBeNull();
	});

	// The selected tab was shown only by a class (#1061).
	it('exposes the selected history tab with aria-pressed', async () => {
		render(Page);
		await openHistory();
		const changeLog = screen.getByRole('button', { name: 'Change Log', pressed: true });
		const restore = screen.getByRole('button', { name: 'Restore', pressed: false });
		expect(screen.getByRole('group', { name: 'History view' })).toBeDefined();

		await fireEvent.click(restore);
		expect(restore.getAttribute('aria-pressed')).toBe('true');
		expect(changeLog.getAttribute('aria-pressed')).toBe('false');
		expect(changeLog.classList.contains('active')).toBe(false);
	});

	it('withdraws Restore and rollback on a branch, keeping the change log', async () => {
		branchState.id = BRANCH_ID;

		render(Page);
		await openHistory();

		expect(screen.getByText(/Restore points and rollback work on the mainline only/)).toBeDefined();
		expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Change Log' })).toBeNull();
		await waitFor(() => expect(getPersonHistory).toHaveBeenCalledWith(PERSON_ID, { limit: 20, offset: 0 }));
		expect(getPersonRestorePoints).not.toHaveBeenCalled();
	});
});

describe('Person detail by role (ADR-007)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person());
		getPersonHistory.mockResolvedValue({ ...EMPTY_RESPONSE });
		listPersonMedia.mockResolvedValue({ ...EMPTY_RESPONSE });
	});

	it('shows a viewer the person with no control that changes it', async () => {
		signInAs('viewer');
		render(Page);

		expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeDefined();
		for (const name of ['Edit', 'More actions', 'Mark as Brick Wall', 'Add family', 'Add parents']) {
			expect(screen.queryByRole('button', { name })).toBeNull();
		}
		await fireEvent.click(screen.getByRole('button', { name: /History/ }));
		expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
		expect(getPersonRestorePoints).not.toHaveBeenCalled();
	});

	it('ignores the edit and save shortcuts for a viewer (#1493)', async () => {
		signInAs('viewer');
		render(Page);

		expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeDefined();
		await fireEvent.keyDown(window, { key: 'e' });
		await fireEvent.keyDown(window, { key: 's' });

		expect(screen.queryByLabelText('Given Name')).toBeNull();
		expect(updatePerson).not.toHaveBeenCalled();
	});

	it('lets an editor change the person but not roll it back', async () => {
		signInAs('editor');
		render(Page);

		expect(await screen.findByRole('button', { name: 'Edit' })).toBeDefined();
		expect(screen.getByRole('button', { name: 'Mark as Brick Wall' })).toBeDefined();
		await fireEvent.click(screen.getByRole('button', { name: /History/ }));
		expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
		expect(screen.queryByText(/work on the mainline only/)).toBeNull();
	});

	// The server refuses a visitor the change log (ADR-008 §4).
	it('shows a visitor the person with no History panel and no history read', async () => {
		auth.phase = 'visitor';
		render(Page);

		expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeDefined();
		await waitFor(() => expect(listPersonMedia).toHaveBeenCalled());
		expect(screen.queryByRole('button', { name: /History/ })).toBeNull();
		expect(getPersonHistory).not.toHaveBeenCalled();
	});
});

// A viewer is shown a placeholder instead of a protected person (ADR-008 §3).
describe('Person detail placeholder (#1466)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(
			person({
				given_name: 'Living',
				surname: '',
				gender: 'female',
				redacted: true,
				living: true,
				family_as_child: { id: 'fam-parents', partner1_name: 'John Smith', partner2_name: 'Living' }
			})
		);
	});

	for (const role of ['viewer', 'editor'] as const) {
		it(`shows a ${role} only the name, a notice and the family links`, async () => {
			signInAs(role);
			render(Page);

			expect(await screen.findByRole('heading', { name: 'Living' })).toBeDefined();
			expect(screen.getByRole('img', { name: 'Details hidden' })).toBeDefined();
			expect(screen.getByTestId('redacted-notice').textContent).toContain('details are hidden');
			expect(screen.getByTestId('person-summary').textContent).toBe('Female');
			expect(screen.getByRole('link', { name: /John Smith/ }).getAttribute('href')).toBe('/families/fam-parents');
			expect(screen.queryByRole('img', { name: 'Living person' })).toBeNull();
			expect(screen.queryByText('Not assessed')).toBeNull();
			for (const heading of ['Birth', 'Death', 'Media', 'History']) {
				expect(screen.queryByRole('heading', { name: new RegExp(`^${heading}`) })).toBeNull();
			}
			for (const name of ['Edit', 'More actions', 'Mark as Brick Wall', 'Add family']) {
				expect(screen.queryByRole('button', { name })).toBeNull();
				expect(screen.queryByRole('link', { name })).toBeNull();
			}
			expect(getPersonHistory).not.toHaveBeenCalled();
			expect(listPersonMedia).not.toHaveBeenCalled();
			expect(getPersonLifeEvents).not.toHaveBeenCalled();
		});
	}
});

describe('Person detail family shortcuts (#826)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
	});

	it('offers Add family and Add parents when the person has neither', async () => {
		getPerson.mockResolvedValue(person());
		render(Page);

		const addFamily = await screen.findByRole('link', { name: 'Add family' });
		expect(addFamily.getAttribute('href')).toBe(`/families/add?partner1=${PERSON_ID}`);
		const addParents = screen.getByRole('link', { name: 'Add parents' });
		expect(addParents.getAttribute('href')).toBe(`/families/add?child=${PERSON_ID}`);
		expect(screen.getByText('No parents recorded.')).toBeDefined();
	});

	it('keeps Add family but withdraws Add parents once parents are recorded', async () => {
		getPerson.mockResolvedValue(
			person({
				family_as_child: { id: 'fam-parents', partner1_name: 'John Smith', partner2_name: 'Ann Jones' },
				families_as_partner: [{ id: 'fam-own', partner1_name: 'Ada Lovelace' }]
			})
		);
		render(Page);

		expect(await screen.findByRole('link', { name: 'Add family' })).toBeDefined();
		expect(screen.queryByRole('link', { name: 'Add parents' })).toBeNull();
		expect(screen.getByText(/John Smith/).closest('a')?.getAttribute('href')).toBe('/families/fam-parents');
	});

	it("shows the parent link's phrase, or its type when it has none (#1977)", async () => {
		getPerson.mockResolvedValue(
			person({
				family_as_child: {
					id: 'fam-parents',
					partner1_name: 'John Example',
					child_relationship_type: 'other',
					pedigree_phrase: 'Stepchild of the husband'
				}
			})
		);
		const { unmount } = render(Page);

		const phrase = await screen.findByText('Stepchild of the husband');
		expect(phrase.closest('a')?.getAttribute('href')).toBe('/families/fam-parents');
		expect(screen.queryByText('other')).toBeNull();
		unmount();

		getPerson.mockResolvedValue(
			person({
				family_as_child: { id: 'fam-parents', partner1_name: 'John Example', child_relationship_type: 'adopted' }
			})
		);
		render(Page);
		const type = await screen.findByText('adopted');
		expect(type.closest('a')?.getAttribute('href')).toBe('/families/fam-parents');
	});

	it('shows an association naming the person under a family event (#1981)', async () => {
		getPerson.mockResolvedValue(person());
		getPersonAssociations.mockResolvedValueOnce([
			{
				id: 'a1',
				person_id: 'owner-id',
				person_name: 'John Example',
				fact_type: 'person_baptism',
				fact_id: 'e1',
				associate_id: PERSON_ID,
				role: 'godparent',
				version: 1
			}
		]);
		render(Page);

		const link = await screen.findByRole('link', { name: 'John Example' });
		expect(link.getAttribute('href')).toBe('/persons/owner-id');
		expect(screen.getByRole('heading', { name: 'Associations' })).toBeDefined();
		expect(screen.getByText('Godparent of')).toBeDefined();
		expect(screen.getByText('Baptism')).toBeDefined();
	});

	it('offers the shortcuts on a branch too, since family writes follow the branch', async () => {
		branchState.id = BRANCH_ID;
		getPerson.mockResolvedValue(person());
		render(Page);

		expect(await screen.findByRole('link', { name: 'Add family' })).toBeDefined();
		expect(screen.getByRole('link', { name: 'Add parents' })).toBeDefined();
	});
});

describe('Person detail edit form', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		updatePerson.mockResolvedValue({ id: PERSON_ID, version: 4 });
	});

	async function discard() {
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Discard' }));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
	}

	async function openEdit() {
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
	}

	async function save() {
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
		await waitFor(() => expect(updatePerson).toHaveBeenCalled());
		return updatePerson.mock.calls[0][1];
	}

	// An omitted field is left unchanged by the API, so a cleared field must be
	// sent as an empty string or it can never be removed.
	it('sends a cleared field as an empty string', async () => {
		getPerson.mockResolvedValue(person({ birth_place: 'London', notes: 'A note' }));
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Birth Place'), { target: { value: '' } });
		await fireEvent.input(screen.getByLabelText('Notes'), { target: { value: '' } });
		const body = await save();

		expect(body).toMatchObject({ birth_place: '', notes: '', given_name: 'Ada', surname: 'Lovelace' });
	});

	it('edits the birth and death notes, sending a cleared one as an empty string (#1718)', async () => {
		getPerson.mockResolvedValue(person({ birth_notes: 'No baptism found.', death_notes: 'Drowned' }));
		await openEdit();

		expect((screen.getByLabelText('Birth Notes') as HTMLTextAreaElement).value).toBe('No baptism found.');
		expect((screen.getByLabelText('Death Notes') as HTMLTextAreaElement).value).toBe('Drowned');
		await fireEvent.input(screen.getByLabelText('Birth Notes'), { target: { value: 'Born at sea' } });
		await fireEvent.input(screen.getByLabelText('Death Notes'), { target: { value: '' } });
		const body = await save();

		expect(body).toMatchObject({ birth_notes: 'Born at sea', death_notes: '' });
	});

	/** The latitude and longitude inputs under a place (#1033). */
	function coordinates(place: string) {
		const group = within(screen.getByRole('group', { name: `${place} coordinates` }));
		return { latitude: group.getByLabelText('Latitude'), longitude: group.getByLabelText('Longitude') };
	}

	function describedBy(input: HTMLElement) {
		const id = input.getAttribute('aria-describedby');
		return id ? document.getElementById(id)?.textContent?.replace(/\s+/g, ' ').trim() : undefined;
	}

	const BOSTON_AND_SYDNEY = {
		birth_place: 'Boston',
		birth_place_latitude: 'N42.3601',
		birth_place_longitude: 'W71.0589',
		birth_place_coordinates_origin: { source: 'imported' as const },
		death_place: 'Sydney',
		death_place_latitude: 'S33.8688',
		death_place_longitude: 'E151.2093',
		death_place_coordinates_origin: { source: 'geocoded' as const, provider: 'Nominatim', precision: 'partial' as const }
	};

	it('shows each stored pair in signed decimal degrees, with its origin (#1033, #1563)', async () => {
		getPerson.mockResolvedValue(person(BOSTON_AND_SYDNEY));
		await openEdit();

		const birth = coordinates('Birth Place');
		const death = coordinates('Death Place');
		expect((birth.latitude as HTMLInputElement).value).toBe('42.3601');
		expect((birth.longitude as HTMLInputElement).value).toBe('-71.0589');
		expect((death.latitude as HTMLInputElement).value).toBe('-33.8688');
		expect((death.longitude as HTMLInputElement).value).toBe('151.2093');
		// A geocoder's guess must not read as a location taken from a source.
		expect(describedBy(birth.latitude)).toBe('Imported');
		expect(describedBy(death.longitude)).toBe('Geocoded by Nominatim, partial match');
	});

	it('sends typed coordinates in GEDCOM form', async () => {
		getPerson.mockResolvedValue(person({ birth_place: 'Boston', death_place: 'Sydney' }));
		await openEdit();

		const birth = coordinates('Birth Place');
		await fireEvent.input(birth.latitude, { target: { value: '42.3601' } });
		await fireEvent.input(birth.longitude, { target: { value: '-71.0589' } });
		const death = coordinates('Death Place');
		await fireEvent.input(death.latitude, { target: { value: '-33.8688' } });
		await fireEvent.input(death.longitude, { target: { value: '151.2093' } });
		const body = await save();

		expect(body).toMatchObject({
			birth_place_latitude: 'N42.3601',
			birth_place_longitude: 'W71.0589',
			death_place_latitude: 'S33.8688',
			death_place_longitude: 'E151.2093'
		});
	});

	it('leaves out a pair that is as stored, so it keeps its origin', async () => {
		getPerson.mockResolvedValue(person(BOSTON_AND_SYDNEY));
		await openEdit();
		const body = await save();
		expect(body).not.toHaveProperty('birth_place_latitude');
		expect(body).not.toHaveProperty('birth_place_longitude');
		expect(body).not.toHaveProperty('death_place_latitude');
	});

	it('sends null for both halves of a cleared pair', async () => {
		getPerson.mockResolvedValue(person(BOSTON_AND_SYDNEY));
		await openEdit();

		const birth = coordinates('Birth Place');
		await fireEvent.input(birth.latitude, { target: { value: '' } });
		await fireEvent.input(birth.longitude, { target: { value: '' } });
		// The origin was of the stored pair, so it goes with it.
		expect(screen.getAllByTestId('coordinates-origin')).toHaveLength(1);
		const body = await save();

		expect(body.birth_place_latitude).toBeNull();
		expect(body.birth_place_longitude).toBeNull();
		expect(body).not.toHaveProperty('death_place_latitude');
	});

	it.each([
		['north', '-71.0589', 'latitude', 'Latitude must be a number of degrees, such as 42.3601.'],
		['91', '-71.0589', 'latitude', 'Latitude must be between -90 and 90.'],
		['42.3601', '-181', 'longitude', 'Longitude must be between -180 and 180.'],
		['42.3601', '', 'longitude', 'Enter a longitude too, or clear the latitude.']
	] as const)('refuses %s, %s on the %s input without saving', async (latitude, longitude, field, message) => {
		getPerson.mockResolvedValue(person({ birth_place: 'Boston' }));
		await openEdit();

		const birth = coordinates('Birth Place');
		await fireEvent.input(birth.latitude, { target: { value: latitude } });
		await fireEvent.input(birth.longitude, { target: { value: longitude } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

		const input = birth[field];
		await waitFor(() => expect(input.getAttribute('aria-invalid')).toBe('true'));
		expect(describedBy(input)).toBe(message);
		await waitFor(() => expect(document.activeElement).toBe(input));
		expect(updatePerson).not.toHaveBeenCalled();
	});

	// The record's own pair overrides the place's, so empty inputs must not read
	// as "no coordinates" when the place has a pair (#1033, #1736).
	it("shows the place's pair as a hint while the record has none", async () => {
		getPerson.mockResolvedValue(
			person({
				birth_place: 'Boston',
				birth_place_resolved: { id: 'p1', latitude: 'N42.3601', longitude: 'W71.0589' }
			})
		);
		await openEdit();

		const birth = coordinates('Birth Place');
		const hint = "The place has coordinates, 42.3601, -71.0589. A pair typed here is for this record only.";
		expect(describedBy(birth.latitude)).toBe(hint);
		await fireEvent.input(birth.latitude, { target: { value: '1' } });
		expect(screen.queryByTestId('coordinates-place-hint')).toBeNull();
		await fireEvent.input(birth.latitude, { target: { value: '' } });
		// Renamed, the place's pair is no longer this place's.
		await fireEvent.input(screen.getByLabelText('Birth Place'), { target: { value: 'Salem' } });
		expect(screen.queryByTestId('coordinates-place-hint')).toBeNull();
	});

	it('asks for a place name before saving a pair without one', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		const death = coordinates('Death Place');
		await fireEvent.input(death.latitude, { target: { value: '1' } });
		await fireEvent.input(death.longitude, { target: { value: '2' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

		expect(await screen.findByText('Enter a place name for these coordinates.')).toBeTruthy();
		expect(updatePerson).not.toHaveBeenCalled();
	});

	// Many real records have no surname (#911); the form must not block saving them.
	it('saves a person who has no surname', async () => {
		getPerson.mockResolvedValue(person({ surname: '' }));
		await openEdit();

		// Constraint validation is what blocks the browser's submit.
		const form = screen.getByLabelText('Surname').closest('form')!;
		expect(form.checkValidity()).toBe(true);
		await fireEvent.input(screen.getByLabelText('Notes'), { target: { value: 'Monarch' } });
		const body = await save();

		expect(body).toMatchObject({ given_name: 'Ada', surname: '', notes: 'Monarch' });
	});

	// An imported person may have only a surname, or no name at all (#1054).
	it('saves a person with a surname and no given name', async () => {
		getPerson.mockResolvedValue(person({ given_name: '', surname: 'Tudor' }));
		await openEdit();

		const form = screen.getByLabelText('Given Name').closest('form')!;
		expect(form.checkValidity()).toBe(true);
		await fireEvent.input(screen.getByLabelText('Notes'), { target: { value: 'Surname only' } });
		const body = await save();

		expect(body).toMatchObject({ given_name: '', surname: 'Tudor', notes: 'Surname only' });
	});

	it('saves a person with no name at all', async () => {
		getPerson.mockResolvedValue(person({ given_name: '', surname: '' }));
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Birth Place'), { target: { value: 'London' } });
		const body = await save();

		expect(body).toMatchObject({ given_name: '', surname: '', birth_place: 'London' });
	});

	// An update may leave a person nameless only if it already was (#1709),
	// the same rule as the name edit form and the API.
	it('refuses to clear both name parts of a named person', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Given Name'), { target: { value: '' } });
		await fireEvent.input(screen.getByLabelText('Surname'), { target: { value: ' ' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

		expect((await screen.findByRole('alert')).textContent?.trim()).toBe('Enter a given name or a surname');
		expect(updatePerson).not.toHaveBeenCalled();
	});

	it('sends a cleared surname as an empty string', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Surname'), { target: { value: '' } });
		const body = await save();

		expect(body.surname).toBe('');
	});

	it('sends gender unknown when a known gender is changed to Unknown', async () => {
		getPerson.mockResolvedValue(person({ gender: 'female' }));
		await openEdit();

		await fireEvent.change(screen.getByLabelText('Gender'), { target: { value: 'unknown' } });
		const body = await save();

		expect(body.gender).toBe('unknown');
	});

	// "Not assessed" saved as unknown and then read "Unknown" (#1110).
	describe('research status', () => {
		const select = () => screen.getByLabelText('Research Status') as HTMLSelectElement;

		it('offers one option for the unassessed state, labelled as the badge is', async () => {
			getPerson.mockResolvedValue(person());
			render(Page);
			// The header badge reads the same for a person with no status recorded.
			expect(await screen.findByText('Not assessed')).toBeDefined();
			await fireEvent.click(screen.getByRole('button', { name: 'Edit' }));

			const labels = Array.from(select().options, (o) => o.textContent?.trim());
			expect(labels.filter((l) => /assessed|unknown/i.test(l ?? ''))).toEqual(['Not assessed - No conclusion yet']);
			expect(select().value).toBe('unknown');
		});

		it('does not set a status on a person with none when saved unchanged', async () => {
			getPerson.mockResolvedValue(person());
			await openEdit();
			const body = await save();
			expect(body.research_status).toBeUndefined();
		});

		it('round-trips Not assessed: saved as unknown, shown as Not assessed after reload', async () => {
			getPerson.mockResolvedValue(person({ research_status: 'certain' }));
			await openEdit();
			expect(select().value).toBe('certain');

			await fireEvent.change(select(), { target: { value: 'unknown' } });
			getPerson.mockResolvedValue(person({ research_status: 'unknown', version: 4 }));
			const body = await save();
			expect(body.research_status).toBe('unknown');

			const edit = await screen.findByRole('button', { name: 'Edit' });
			expect(screen.getByText('Not assessed')).toBeDefined();
			expect(screen.queryByText('Unknown')).toBeNull();
			await fireEvent.click(edit);
			expect(select().value).toBe('unknown');
			expect(select().selectedOptions[0].textContent?.trim()).toBe('Not assessed - No conclusion yet');
		});
	});

	it('moves focus into the form on Edit and back to Edit on Cancel', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();
		await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('Given Name')));

		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit' })));
	});

	// Escape in a field used to drop every edit unasked (#1097).
	it('asks before Escape discards edits, and keeps them when declined', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		const given = screen.getByLabelText('Given Name') as HTMLInputElement;
		given.focus();
		await fireEvent.input(given, { target: { value: 'Augusta' } });
		await fireEvent.keyDown(given, { key: 'Escape' });

		const dialog = await screen.findByRole('alertdialog');
		expect(dialog.textContent).toContain('Discard your unsaved changes?');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));

		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect((screen.getByLabelText('Given Name') as HTMLInputElement).value).toBe('Augusta');
	});

	it('keeps the edits when Escape closes the discard dialog', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		const given = screen.getByLabelText('Given Name');
		given.focus();
		await fireEvent.input(given, { target: { value: 'Augusta' } });
		await fireEvent.keyDown(given, { key: 'Escape' });
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.keyDown(dialog, { key: 'Escape' });

		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect((screen.getByLabelText('Given Name') as HTMLInputElement).value).toBe('Augusta');
	});

	it('leaves edit mode on Escape once the discard is confirmed', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		const given = screen.getByLabelText('Given Name');
		given.focus();
		await fireEvent.input(given, { target: { value: 'Augusta' } });
		await fireEvent.keyDown(given, { key: 'Escape' });
		await discard();

		expect(screen.queryByLabelText('Given Name')).toBeNull();
		await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit' })));
	});

	it('leaves edit mode on Escape without asking when nothing changed', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		const given = screen.getByLabelText('Given Name');
		given.focus();
		await fireEvent.keyDown(given, { key: 'Escape' });

		expect(screen.queryByRole('alertdialog')).toBeNull();
		expect(screen.queryByLabelText('Given Name')).toBeNull();
	});

	// Escape on a form button matched the layout's close-modal, not cancel (#1139).
	it('leaves edit mode on Escape from a form button, after the discard prompt', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Given Name'), { target: { value: 'Augusta' } });
		const saveButton = screen.getByRole('button', { name: 'Save Changes' });
		saveButton.focus();
		await fireEvent.keyDown(saveButton, { key: 'Escape' });
		await discard();

		expect(screen.queryByLabelText('Given Name')).toBeNull();
	});

	// An overlay's Escape also reached the page's cancel (#1139).
	it('keeps edit mode when Escape closes the search dropdown', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();
		await fireEvent.input(screen.getByLabelText('Given Name'), { target: { value: 'Augusta' } });
		render(SearchBox);
		const search = screen.getByRole('combobox', { name: 'Search' });
		search.focus();
		await fireEvent.input(search, { target: { value: 'Smith' } });
		expect(search.getAttribute('aria-expanded')).toBe('true');

		await fireEvent.keyDown(search, { key: 'Escape' });

		expect(search.getAttribute('aria-expanded')).toBe('false');
		expect(screen.queryByRole('alertdialog')).toBeNull();
		expect(screen.getByLabelText('Given Name')).toBeDefined();
	});

	it('keeps edit mode when Escape closes the accessibility panel', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();
		await fireEvent.input(screen.getByLabelText('Given Name'), { target: { value: 'Augusta' } });
		const onClose = vi.fn();
		render(AccessibilityPanel, { open: true, onClose });
		const closeButton = screen.getByRole('button', { name: 'Close accessibility settings' });
		closeButton.focus();

		await fireEvent.keyDown(closeButton, { key: 'Escape' });

		expect(onClose).toHaveBeenCalled();
		expect(screen.queryByRole('alertdialog')).toBeNull();
		expect(screen.getByLabelText('Given Name')).toBeDefined();
	});

	it('announces a save in the live region', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();
		await save();
		await waitFor(() => expect(screen.getByTestId('announcer').textContent).toContain('Person saved'));
	});

	it('returns focus to Edit after a save', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();
		await save();
		await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit' })));
	});

	// A rejected date must not wipe the form (#904).
	it('shows a rejected save in the form and keeps what was typed', async () => {
		getPerson.mockResolvedValue(person());
		updatePerson.mockRejectedValue({ message: 'invalid input: birth_date: "garbage" is not a recognized date' });
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Birth Date'), { target: { value: 'garbage' } });
		await save();

		expect((await screen.findByRole('alert')).textContent).toContain('is not a recognized date');
		expect((screen.getByLabelText('Birth Date') as HTMLInputElement).value).toBe('garbage');

		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByText(/is not a recognized date/)).toBeNull();
	});

	// An unreadable date is a dead end without a way to keep it as text (#978).
	it('offers to keep an unreadable date as text and resubmits it as a phrase', async () => {
		getPerson.mockResolvedValue(person());
		updatePerson.mockRejectedValueOnce({
			code: 'VALIDATION_ERROR',
			message: 'invalid input: birth_date: "Sept 5, 1850" is not a recognized date',
			details: { field: 'birth_date', unreadable: true }
		});
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Birth Date'), { target: { value: 'Sept 5, 1850' } });
		await save();
		await fireEvent.click(await screen.findByRole('button', { name: 'Keep as text' }));

		await waitFor(() => expect(updatePerson).toHaveBeenCalledTimes(2));
		expect(updatePerson.mock.calls[1][1].birth_date).toBe('(Sept 5, 1850)');
	});

	it('offers no Keep as text for a date that reads but does not exist', async () => {
		getPerson.mockResolvedValue(person());
		updatePerson.mockRejectedValue({
			code: 'VALIDATION_ERROR',
			message: 'invalid input: death_date: "31 FEB 1900" is not a real calendar date',
			details: { field: 'death_date', unreadable: false }
		});
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Death Date'), { target: { value: '31 FEB 1900' } });
		await save();

		expect((await screen.findByRole('alert')).textContent).toContain('is not a real calendar date');
		expect(screen.queryByRole('button', { name: 'Keep as text' })).toBeNull();
	});

	// A rejected date was shown below the form with the server's raw prefix (#1112).
	it('shows a rejected date beside its field, tied to it and focused', async () => {
		getPerson.mockResolvedValue(person());
		updatePerson.mockRejectedValue({
			code: 'VALIDATION_ERROR',
			message: 'invalid input: birth_date: "31 FEB 1900" is not a real calendar date',
			details: { field: 'birth_date', unreadable: false }
		});
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Birth Date'), { target: { value: '31 FEB 1900' } });
		await save();

		const input = screen.getByLabelText('Birth Date');
		const message = await screen.findByRole('alert');
		expect(message.textContent?.trim()).toBe('"31 FEB 1900" is not a real calendar date');
		expect(input.closest('.date-field')?.contains(message)).toBe(true);
		expect(input.getAttribute('aria-invalid')).toBe('true');
		expect(input.getAttribute('aria-describedby')).toBe(message.id);
		expect(screen.getByLabelText('Death Date').hasAttribute('aria-invalid')).toBe(false);
		await waitFor(() => expect(document.activeElement).toBe(input));

		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
		expect(screen.getByLabelText('Birth Date').hasAttribute('aria-invalid')).toBe(false);
	});

	it('says what a converted date was saved as', async () => {
		getPerson.mockResolvedValueOnce(person());
		getPerson.mockResolvedValue(person({ birth_date: { raw: 'ABT 1850' }, version: 4 }));
		await openEdit();

		await fireEvent.input(screen.getByLabelText('Birth Date'), { target: { value: 'about 1850' } });
		await save();

		expect(await screen.findByText(/Saved as ABT 1850 from “about 1850”/)).toBeTruthy();
	});

	// A create that converted a date navigates here with what it stored (#996).
	it('says what a create stored a converted date as', async () => {
		getPerson.mockResolvedValue(person({ birth_date: { raw: 'ABT 1850' } }));
		pageState.savedAs = { birth_date: { typed: 'about 1850', stored: 'ABT 1850' } };
		try {
			render(Page);
			expect(await screen.findByText(/Saved as ABT 1850 from “about 1850”/)).toBeTruthy();
		} finally {
			delete pageState.savedAs;
		}
	});

	// Back/Forward replays that state after the date may have been edited (#996).
	it('drops a create note the stored date no longer matches', async () => {
		getPerson.mockResolvedValue(person({ birth_date: { raw: '1851' } }));
		pageState.savedAs = { birth_date: { typed: 'about 1850', stored: 'ABT 1850' } };
		try {
			render(Page);
			await screen.findByText('1851');
			expect(screen.queryByText(/Saved as/)).toBeNull();
		} finally {
			delete pageState.savedAs;
		}
	});

	it('sends no gender when it is untouched', async () => {
		getPerson.mockResolvedValue(person());
		await openEdit();

		const body = await save();

		expect(body.gender).toBeUndefined();
	});

	// ADR-008: an editor marks a person private and overrides the living rule.
	describe('privacy', () => {
		it('sends no privacy change when the controls are untouched', async () => {
			getPerson.mockResolvedValue(person({ living: true, living_override: 'auto' }));
			await openEdit();

			const body = await save();

			expect(body.private).toBeUndefined();
			expect(body.living_override).toBeUndefined();
		});

		it('marks the person private and overrides the living rule', async () => {
			getPerson.mockResolvedValue(person({ living: true, living_override: 'auto' }));
			await openEdit();

			expect(screen.getByText(/The rule currently counts this person as living/)).toBeDefined();
			await fireEvent.click(screen.getByLabelText('Private person'));
			await fireEvent.change(screen.getByLabelText('Living status'), { target: { value: 'deceased' } });
			const body = await save();

			expect(body).toMatchObject({ private: true, living_override: 'deceased' });
		});

		it('unmarks a private person and resets the override to the rule', async () => {
			getPerson.mockResolvedValue(person({ private: true, living: false, living_override: 'deceased' }));
			await openEdit();

			const checkbox = screen.getByLabelText('Private person') as HTMLInputElement;
			expect(checkbox.checked).toBe(true);
			await fireEvent.click(checkbox);
			await fireEvent.change(screen.getByLabelText('Living status'), { target: { value: 'auto' } });
			const body = await save();

			expect(body).toMatchObject({ private: false, living_override: 'auto' });
		});

		it('marks a living, private person in the header', async () => {
			getPerson.mockResolvedValue(person({ private: true, living: true }));
			render(Page);

			expect(await screen.findByRole('img', { name: 'Living person' })).toBeDefined();
			expect(screen.getByRole('img', { name: 'Private person' })).toBeDefined();
		});
	});
});

// Geocoder candidates fill a place's inputs, saved only with the form (#1607).
describe('Person detail edit form geocoder lookup (#1607)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		setGeocoderEnabled(true);
		getPerson.mockResolvedValue(person({ birth_place: 'Boston', version: 3 }));
		updatePerson.mockImplementation(async () => person({ version: 4 }));
		geocodePlace.mockResolvedValue({ items: [bostonCandidate], total: 1 });
	});

	async function openEdit() {
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
	}

	it('offers no lookup when the geocoder is disabled', async () => {
		setGeocoderEnabled(false);
		await openEdit();
		expect(screen.getByLabelText('Birth Place')).toBeTruthy();
		expect(screen.queryByRole('button', { name: /^Look up/ })).toBeNull();
	});

	it('saves a pick only with the form, as geocoded', async () => {
		await openEdit();
		await pickFirstCandidate('Birth Place');
		expect(updatePerson).not.toHaveBeenCalled();

		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
		await waitFor(() => expect(updatePerson).toHaveBeenCalled());
		expect(updatePerson.mock.calls[0][1]).toMatchObject({
			birth_place_latitude: 'N42.3554334',
			birth_place_longitude: 'W71.060511',
			birth_place_coordinates_origin: { source: 'geocoded', provider: 'Nominatim', precision: 'full' }
		});
		expect(updatePerson.mock.calls[0][1]).not.toHaveProperty('death_place_coordinates_origin');
	});

	it('sends no write for a pick abandoned by cancelling the edit', async () => {
		await openEdit();
		await pickFirstCandidate('Birth Place');
		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		expect(updatePerson).not.toHaveBeenCalled();
	});
});

describe('Person detail header', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person());
	});

	it('links to each chart from the Charts menu, for a viewer too (#2220)', async () => {
		signInAs('viewer');
		render(Page);
		const items = within(await openActionMenu('Charts')).getAllByRole('menuitem');
		expect(items.map((item) => [item.textContent, item.getAttribute('href')])).toEqual([
			['Tree', `/tree/${PERSON_ID}`],
			['Pedigree', `/pedigree/${PERSON_ID}`],
			['Descendants', `/descendancy/${PERSON_ID}`],
			['Ahnentafel', `/ahnentafel/${PERSON_ID}`]
		]);
	});

	it.each<[string, Partial<PersonDetail>, string]>([
		[
			'sex, years and age',
			{ gender: 'male', birth_date: { year: 1840, month: 1, day: 2 }, death_date: { year: 1912, month: 3, day: 4 } },
			'Male · 1840–1912 (72 years)'
		],
		['years alone with no sex', { birth_date: { year: 1840 }, living: false }, 'b. 1840'],
		['sex alone with no dates', { gender: 'female' }, 'Female']
	])('shows %s under the name (#1027)', async (_, overrides, expected) => {
		getPerson.mockResolvedValue(person(overrides));
		render(Page);
		expect((await screen.findByTestId('person-summary')).textContent).toBe(expected);
	});

	it('shows no line under the name when nothing is known', async () => {
		render(Page);
		expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeDefined();
		expect(screen.queryByTestId('person-summary')).toBeNull();
	});
});

describe('Person detail delete', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person());
	});

	it('deletes only once the dialog is confirmed, then says so on the people list', async () => {
		render(Page);
		await chooseDelete();

		const dialog = await screen.findByRole('alertdialog');
		expect(dialog.textContent).toContain('Delete Ada Lovelace?');
		expect(deletePerson).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		await waitFor(() =>
			expect(goto).toHaveBeenCalledWith('/persons', { state: { notice: 'Ada Lovelace was deleted.' } })
		);
	});

	it('cancelling the dialog deletes nothing', async () => {
		render(Page);
		await chooseDelete();
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));

		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect(deletePerson).not.toHaveBeenCalled();
	});

	// The refusal used to arrive only after "This cannot be undone." (#1113).
	it.each([
		['a partner', { families_as_partner: [{ id: 'f1', partner1_name: 'Ada Lovelace', partner2_name: 'William King' }] }],
		['a child', { family_as_child: { id: 'f2', partner1_name: 'George Byron' } }]
	])('says a person who is %s in a family cannot be deleted, instead of offering to', async (_role, linked) => {
		getPerson.mockResolvedValue(person(linked as Partial<PersonDetail>));
		render(Page);
		await chooseDelete();

		const dialog = await screen.findByRole('alertdialog');
		expect(dialog.textContent).toContain('Remove them from their families first');
		expect(dialog.textContent).not.toContain('This cannot be undone');
		expect(within(dialog).queryByRole('button', { name: 'Delete' })).toBeNull();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect(deletePerson).not.toHaveBeenCalled();
	});
});

describe('Person detail failed actions (#899)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person({ birth_place: 'London' }));
	});

	async function editBirthPlace(value: string) {
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
		await fireEvent.input(screen.getByLabelText('Birth Place'), { target: { value } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
	}

	it('keeps the form and the typed edits when a save fails, showing why inline', async () => {
		updatePerson.mockRejectedValueOnce({ status: 400, message: 'Invalid birth date' });
		await editBirthPlace('Marylebone');

		expect((await screen.findByRole('alert')).textContent).toContain('Invalid birth date');
		expect((screen.getByLabelText('Birth Place') as HTMLInputElement).value).toBe('Marylebone');
	});

	it('compares the edits with the latest version on a 409', async () => {
		updatePerson.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' });
		getPerson
			.mockResolvedValueOnce(person({ birth_place: 'London' }))
			.mockResolvedValueOnce(person({ birth_place: 'Westminster', version: 4 }));
		await editBirthPlace('Marylebone');

		expect(await screen.findByText(/changed elsewhere while you were editing/)).toBeTruthy();
		const row = screen.getByRole('rowheader', { name: 'Birth Place' }).closest('tr')!;
		expect(row.textContent).toContain('Marylebone');
		expect(row.textContent).toContain('Westminster');
		// Only the fields that differ are compared.
		expect(screen.queryByRole('rowheader', { name: 'Surname' })).toBeNull();
		expect((screen.getByLabelText('Birth Place') as HTMLInputElement).value).toBe('Marylebone');
	});

	it('saves the edits over the latest version when the user keeps them', async () => {
		updatePerson.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' }).mockResolvedValueOnce({});
		getPerson
			.mockResolvedValueOnce(person({ birth_place: 'London' }))
			.mockResolvedValue(person({ birth_place: 'Westminster', version: 4 }));
		await editBirthPlace('Marylebone');

		await fireEvent.click(await screen.findByRole('button', { name: 'Save my edits' }));

		await waitFor(() => expect(updatePerson).toHaveBeenCalledTimes(2));
		expect(updatePerson.mock.calls[1][1]).toMatchObject({ birth_place: 'Marylebone', version: 4 });
	});

	it("keeps another writer's changes to the fields the user did not edit", async () => {
		updatePerson.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' }).mockResolvedValueOnce({});
		getPerson
			.mockResolvedValueOnce(person({ birth_place: 'London' }))
			.mockResolvedValue(person({ birth_place: 'London', notes: 'Theirs', version: 4 }));
		await editBirthPlace('Marylebone');

		// Only the edited field is compared.
		expect(await screen.findByRole('rowheader', { name: 'Birth Place' })).toBeTruthy();
		expect(screen.queryByRole('rowheader', { name: 'Notes' })).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: 'Save my edits' }));

		await waitFor(() => expect(updatePerson).toHaveBeenCalledTimes(2));
		expect(updatePerson.mock.calls[1][1]).toMatchObject({ birth_place: 'Marylebone', notes: 'Theirs', version: 4 });
	});

	it('shows a 409 that is not a change elsewhere as it came', async () => {
		updatePerson.mockRejectedValueOnce({
			status: 409,
			code: 'CONFLICT',
			message: 'Branch is merged and cannot be written to'
		});
		await editBirthPlace('Marylebone');

		expect((await screen.findByRole('alert')).textContent).toContain('Branch is merged');
		// The code says it is a refusal, so the person is not re-read (#940).
		expect(getPerson).toHaveBeenCalledTimes(1);
		expect(screen.queryByText(/changed elsewhere/)).toBeNull();
		expect((screen.getByLabelText('Birth Place') as HTMLInputElement).value).toBe('Marylebone');
	});

	it('replaces the edits with the latest version when the user takes it', async () => {
		updatePerson.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' });
		getPerson
			.mockResolvedValueOnce(person({ birth_place: 'London' }))
			.mockResolvedValueOnce(person({ birth_place: 'Westminster', version: 4 }));
		await editBirthPlace('Marylebone');

		await fireEvent.click(await screen.findByRole('button', { name: 'Use the latest version' }));

		expect((screen.getByLabelText('Birth Place') as HTMLInputElement).value).toBe('Westminster');
		expect(screen.queryByText(/changed elsewhere/)).toBeNull();
		expect(updatePerson).toHaveBeenCalledTimes(1);
	});

	it('drops "me" when the deleted person was the home person (#1444)', async () => {
		getHomePerson.mockResolvedValueOnce({ person: person() }).mockResolvedValueOnce({});
		await loadHomePerson();
		expect(homePerson.person?.id).toBe(PERSON_ID);

		render(Page);
		await chooseDelete();
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		await waitFor(() => expect(homePerson.person).toBeNull());
		expect(goto).toHaveBeenCalled();
	});

	// A refusal the loaded person did not foresee, e.g. a family added elsewhere.
	it('keeps the person, and the dialog open, when a delete is refused', async () => {
		deletePerson.mockRejectedValueOnce({ status: 409, message: 'Person is linked to families and cannot be deleted' });
		render(Page);
		await chooseDelete();
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		expect((await within(dialog).findByRole('alert')).textContent).toContain('linked to families');
		expect(screen.getByRole('alertdialog')).toBeTruthy();
		expect(goto).not.toHaveBeenCalled();
	});

	it('says a malformed id is not found, never the raw binding error, with no Retry (#1096)', async () => {
		getPerson.mockRejectedValueOnce({
			status: 400,
			message: "Invalid format for parameter id: error unmarshaling 'xyz' text as *uuid.UUID"
		});
		render(Page);

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('This person could not be found');
		expect(alert.textContent).not.toContain('unmarshaling');
		expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
	});
});

// Editing the primary name renames the person (#1093), so the header follows a
// name edit without a reload.
describe('Person detail name edits', () => {
	const primary = {
		id: 'n1',
		person_id: PERSON_ID,
		given_name: 'Ada',
		surname: 'Lovelace',
		name_type: 'birth',
		is_primary: true
	} as apiModule.PersonName;

	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPersonNames.mockResolvedValue({ items: [primary], total: 1 });
		updatePersonName.mockResolvedValue({ ...primary, given_name: 'Augusta Ada' });
	});

	afterEach(() => {
		getPersonNames.mockImplementation(async () => ({ items: [], total: 0 }));
	});

	it('refreshes the header after the primary name is edited', async () => {
		getPerson
			.mockResolvedValueOnce(person())
			.mockResolvedValue(person({ given_name: 'Augusta Ada', version: 4 }));
		render(Page);
		expect((await screen.findByRole('heading', { level: 1 })).textContent).toContain('Ada Lovelace');

		const names = screen.getByRole('heading', { name: /^Names/ }).closest('.name-section') as HTMLElement;
		await fireEvent.click(within(names).getByRole('button', { name: 'Edit' }));
		await fireEvent.input(within(names).getByLabelText(/^Given Name/), { target: { value: 'Augusta Ada' } });
		await fireEvent.submit(within(names).getByLabelText(/^Given Name/).closest('form')!);

		await waitFor(() =>
			expect(screen.getByRole('heading', { level: 1 }).textContent).toContain('Augusta Ada Lovelace')
		);
		expect(getPerson).toHaveBeenCalledTimes(2);
	});
});

describe('Person detail life events (#1621)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person({ death_date: { raw: '14 MAR 1901', year: 1901 }, death_place: 'Lowell' }));
	});

	// An import keeps a record death's cause, age and address on a dateless
	// row (#1455), which belongs on the Death section, not in the list.
	it("lists the person's life events and shows the record death's detail on Death", async () => {
		const event = { owner_type: 'person', owner_id: PERSON_ID, is_negated: false, version: 1 } as const;
		getPersonLifeEvents.mockResolvedValue({
			items: [
				{ ...event, id: 'burial', fact_type: 'person_burial', place: 'St. Patrick Cemetery' },
				{ ...event, id: 'detail', fact_type: 'person_death', cause: 'Drowned', age: '63y', holds_record_detail: true }
			],
			total: 2
		});
		render(Page);

		expect(await screen.findByRole('heading', { name: /^Life events/ })).toBeDefined();
		expect(await screen.findByText('St. Patrick Cemetery')).toBeDefined();
		const death = screen.getByRole('heading', { name: 'Death' }).closest('section')!;
		expect(within(death).getByText('Drowned')).toBeDefined();
		expect(within(death).getByText('63y')).toBeDefined();
		expect(within(death).queryByText('Address')).toBeNull();
		expect(getPersonLifeEvents).toHaveBeenCalledWith(PERSON_ID);
	});
});

describe('Person detail life event delete (#1945)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		signInAs('editor');
		getPerson.mockResolvedValue(person());
	});

	// The delete moves media placed under the event onto the person, bumping
	// their versions, so the gallery reads them again.
	it("re-reads the person's media after a life event is deleted", async () => {
		const event = { owner_type: 'person', owner_id: PERSON_ID, is_negated: false, version: 1 } as const;
		getPersonLifeEvents.mockResolvedValue({
			items: [{ ...event, id: 'burial', fact_type: 'person_burial', place: 'St. Patrick Cemetery' }],
			total: 1
		});
		render(Page);
		await screen.findByText('St. Patrick Cemetery');
		await waitFor(() => expect(listPersonMedia).toHaveBeenCalled());
		await new Promise((resolve) => setTimeout(resolve, 0));
		const before = listPersonMedia.mock.calls.length;

		const row = screen.getByText('St. Patrick Cemetery').closest('li')!;
		await fireEvent.click(within(row).getByRole('button', { name: 'Delete' }));
		getPersonLifeEvents.mockResolvedValue({ items: [], total: 0 });
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

		await waitFor(() => expect(listPersonMedia).toHaveBeenCalledTimes(before + 1));
	});
});

describe('Person detail life timeline (#1031)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		getPerson.mockResolvedValue(person({ death_date: { raw: '14 MAR 1901', year: 1901 }, death_place: 'Lowell' }));
	});

	it("puts the page's loaded life events on the timeline beside the record death", async () => {
		const event = { owner_type: 'person', owner_id: PERSON_ID, is_negated: false, version: 1 } as const;
		getPersonLifeEvents.mockResolvedValue({
			items: [{ ...event, id: 'burial', fact_type: 'person_burial', date: { raw: '1901', year: 1901 }, place: 'St. Patrick Cemetery' }],
			total: 1
		});
		render(Page);

		const timeline = await screen.findByRole('list', { name: 'Life timeline' });
		await waitFor(() =>
			expect(within(timeline).getAllByRole('listitem').map((li) => li.querySelector('strong')?.textContent)).toEqual(['Death', 'Burial'])
		);
	});
});
