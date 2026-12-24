import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent, within } from '@testing-library/svelte';
import Page from './+page.svelte';
import { auth } from '#lib/stores/access.svelte.js';
import type * as apiModule from '#lib/api/client.js';
import type { BranchChangeEntry, Snapshot, SnapshotComparisonResult } from '#lib/api/client.js';
import { resetRouter } from '#lib/test/fakeRouter.svelte.js';

const OLDER_ID = '11111111-1111-1111-1111-111111111111';
const NEWER_ID = '22222222-2222-2222-2222-222222222222';
const PERSON_ID = '99999999-9999-9999-9999-999999999999';
const FAMILY_ID = '88888888-8888-8888-8888-888888888888';

// Hoisted so the module mocks below (which vitest lifts above the imports) can
// close over them.
const { compareSnapshots, compareSnapshotToCurrent, branchState } = vi.hoisted(() => ({
	compareSnapshots: vi.fn(),
	compareSnapshotToCurrent: vi.fn(),
	branchState: {
		activeBranch: {
			id: null as string | null,
			branch: null as { name: string } | null,
			revalidating: false,
			notice: null
		}
	}
}));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			compareSnapshots: (a: string, b: string) => compareSnapshots(a, b),
			compareSnapshotToCurrent: (id: string, until?: number) =>
				until === undefined ? compareSnapshotToCurrent(id) : compareSnapshotToCurrent(id, until)
		}
	};
});

// A soft navigation between two comparisons reuses the component, so the
// route has to be drivable rather than fixed.
vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);

vi.mock('#lib/stores/activeBranch.svelte.js', () => branchState);

function navigateTo(query: string) {
	resetRouter(`/snapshots/compare${query}`);
}

const older: Snapshot = {
	id: OLDER_ID,
	name: 'Pre-DNA results',
	description: 'Before the kit came back',
	position: 42,
	created_at: '2026-01-15T10:30:00Z'
};

const newer: Snapshot = {
	id: NEWER_ID,
	name: 'Post-DNA results',
	position: 80,
	created_at: '2026-02-01T12:00:00Z'
};

const personUpdate: BranchChangeEntry = {
	id: 'e1',
	timestamp: '2026-01-20T09:00:00Z',
	entity_type: 'person',
	entity_id: PERSON_ID,
	entity_name: 'Mary Smith',
	action: 'updated',
	changes: { birth_place: { old_value: 'Ohio', new_value: 'Franklin County, Ohio' } }
};

const familyCreate: BranchChangeEntry = {
	id: 'e2',
	timestamp: '2026-01-21T09:00:00Z',
	entity_type: 'family',
	entity_id: FAMILY_ID,
	entity_name: 'John Smith & Mary Jones',
	action: 'created'
};

const personDelete: BranchChangeEntry = {
	id: 'e3',
	timestamp: '2026-01-22T09:00:00Z',
	entity_type: 'person',
	entity_id: '77777777-7777-7777-7777-777777777777',
	entity_name: 'Duplicate John',
	action: 'deleted'
};

// A sub-record: no page of its own, so it links to the person that presents it.
const LIFE_EVENT_ID = '88888888-8888-8888-8888-888888888888';
const subRecord: BranchChangeEntry = {
	id: 'e4',
	timestamp: '2026-01-20T09:00:01Z',
	entity_type: 'life_event',
	entity_id: LIFE_EVENT_ID,
	entity_name: 'Birth, 1850, Ohio',
	action: 'updated',
	parent_entity_type: 'person',
	parent_entity_id: PERSON_ID,
	changes: { place: { old_value: 'Kentucky', new_value: 'Ohio' } }
};

function comparison(overrides: Partial<SnapshotComparisonResult> = {}): SnapshotComparisonResult {
	const changes = overrides.changes ?? [personUpdate, subRecord, familyCreate, personDelete];
	return {
		snapshot1: older,
		snapshot2: newer,
		changes,
		total_count: changes.length,
		has_more: false,
		older_first: true,
		...overrides
	};
}

describe('Snapshot comparison page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.activeBranch.id = null;
		branchState.activeBranch.branch = null;
		navigateTo(`?from=${OLDER_ID}&to=${NEWER_ID}`);
		compareSnapshots.mockResolvedValue(comparison());
	});

	it('asks a visitor to sign in instead of loading what the server refuses them', async () => {
		auth.phase = 'visitor';
		render(Page);

		expect(screen.getByTestId('empty-state').textContent).toContain('Sign in to see this comparison');
		expect(compareSnapshots).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
		expect(auth.phase).toBe('signed-out');
	});

	it('requests the pair from the query string', async () => {
		render(Page);

		await screen.findByText('Pre-DNA results');
		expect(compareSnapshots).toHaveBeenCalledWith(OLDER_ID, NEWER_ID);
	});

	it('renders both snapshots, oldest as the starting point', async () => {
		render(Page);

		await screen.findByText('Pre-DNA results');
		const labels = screen.getAllByText(/^(From|To) \((older|newer)\)$/).map((el) => el.textContent);
		expect(labels).toEqual(['From (older)', 'To (newer)']);
		expect(screen.getByText('Before the kit came back')).toBeDefined();
		expect(screen.queryByText(/Listed oldest first/)).toBeNull();
	});

	it('presents older -> newer even when the ids arrive newest first', async () => {
		navigateTo(`?from=${NEWER_ID}&to=${OLDER_ID}`);
		compareSnapshots.mockResolvedValue(
			comparison({ snapshot1: newer, snapshot2: older, older_first: false })
		);

		const { container } = render(Page);

		await screen.findByText(/Listed oldest first/);
		const names = [...container.querySelectorAll('.endpoint-name')].map((el) => el.textContent);
		expect(names).toEqual(['Pre-DNA results', 'Post-DNA results']);
		expect(screen.getByRole('link', { name: 'Link to this order' }).getAttribute('href')).toBe(
			`/snapshots/compare?from=${OLDER_ID}&to=${NEWER_ID}`
		);
	});

	it('summarizes and itemizes the changes, with a field-level diff for updates', async () => {
		render(Page);

		expect(await screen.findByText('4 changes: 1 created, 2 updated, 1 deleted.')).toBeDefined();

		const list = screen.getByRole('list', { name: 'Changes, oldest first' });
		const items = within(list).getAllByRole('listitem');
		expect(items).toHaveLength(4);

		const person = within(items[0]).getByRole('link', { name: 'Mary Smith' });
		expect(person.getAttribute('href')).toBe(`/persons/${PERSON_ID}`);
		expect(within(items[0]).getByText('Ohio')).toBeDefined();
		expect(within(items[0]).getByText('Franklin County, Ohio')).toBeDefined();

		expect(
			within(items[2]).getByRole('link', { name: 'John Smith & Mary Jones' }).getAttribute('href')
		).toBe(`/families/${FAMILY_ID}`);

		// A deleted entity has no page to link to.
		expect(within(items[3]).queryByRole('link')).toBeNull();
		expect(within(items[3]).getByText('Duplicate John').classList.contains('deleted')).toBe(true);
		// Only a deletion is struck through, not every entry without a link.
		expect(items[1].querySelector('.entity-name')?.classList.contains('deleted')).toBe(false);
	});

	it('counts restored records only when there are some (#1613)', async () => {
		const restored: BranchChangeEntry = { ...personUpdate, id: 'e9', action: 'restored', changes: undefined };
		compareSnapshots.mockResolvedValue(comparison({ changes: [personUpdate, restored], total_count: 2 }));

		render(Page);

		expect(await screen.findByText('2 changes: 0 created, 1 updated, 0 deleted, 1 restored.')).toBeDefined();
	});

	it('lists sub-records by name, with their before/after values, linked to their owner', async () => {
		render(Page);

		const list = await screen.findByRole('list', { name: 'Changes, oldest first' });
		const item = within(list).getAllByRole('listitem')[1];
		expect(within(item).getByText('Life event')).toBeDefined();
		const link = within(item).getByRole('link', { name: 'Birth, 1850, Ohio' });
		expect(link.getAttribute('href')).toBe(`/persons/${PERSON_ID}`);
		expect(within(item).getByText('Kentucky')).toBeDefined();
		expect(screen.queryByText(LIFE_EVENT_ID)).toBeNull();
		expect(screen.queryByText(/unknown/i)).toBeNull();
	});

	it('filters the list by entity type', async () => {
		render(Page);
		await screen.findByText('Mary Smith');

		await fireEvent.change(screen.getByLabelText('Show'), { target: { value: 'family' } });

		const list = screen.getByRole('list', { name: 'Changes, oldest first' });
		expect(within(list).getAllByRole('listitem')).toHaveLength(1);
		expect(within(list).getByText('John Smith & Mary Jones')).toBeDefined();

		await fireEvent.change(screen.getByLabelText('Show'), { target: { value: 'life_event' } });
		expect(within(list).getAllByRole('listitem')).toHaveLength(1);
		expect(within(list).getByText('Birth, 1850, Ohio')).toBeDefined();
	});

	it('warns when the range was truncated', async () => {
		compareSnapshots.mockResolvedValue(comparison({ has_more: true }));

		render(Page);

		expect(await screen.findByText(/more changes than can be compared at once/)).toBeDefined();
	});

	it('says so when nothing changed', async () => {
		compareSnapshots.mockResolvedValue(comparison({ changes: [] }));

		render(Page);

		const empty = await screen.findByText('No changes between these snapshots.');
		// Styled as an empty state, not the bold change count (#1108).
		expect(empty.classList.contains('empty')).toBe(true);
		expect(screen.queryByRole('list', { name: 'Changes, oldest first' })).toBeNull();
	});

	it('heads the page with the shared header and a breadcrumb up to the snapshots (#1108)', async () => {
		compareSnapshots.mockResolvedValue(comparison({ changes: [] }));

		render(Page);

		expect(screen.getByRole('heading', { level: 1, name: 'Snapshot comparison' })).toBeDefined();
		expect(screen.getByRole('link', { name: 'Research Snapshots' }).getAttribute('href')).toBe('/snapshots');
	});

	it('announces the loaded comparison to assistive tech', async () => {
		render(Page);

		await waitFor(() => {
			expect(screen.getByTestId('announcer').textContent).toContain(
				'Comparison loaded. 4 changes: 1 created, 2 updated, 1 deleted.'
			);
		});
	});

	it('does not call the server without two snapshot ids', async () => {
		navigateTo(`?from=${OLDER_ID}`);

		render(Page);

		expect(await screen.findByText('Choose two snapshots to compare.')).toBeDefined();
		expect(compareSnapshots).not.toHaveBeenCalled();
	});

	it('does not compare a snapshot with itself', async () => {
		navigateTo(`?from=${OLDER_ID}&to=${OLDER_ID}`);

		render(Page);

		expect(await screen.findByText(/Choose two different snapshots/)).toBeDefined();
		expect(compareSnapshots).not.toHaveBeenCalled();
	});

	it('explains a deleted snapshot on 404, with no Retry (#1096)', async () => {
		compareSnapshots.mockRejectedValue({ status: 404, code: 'not_found', message: 'Snapshot not found' });

		render(Page);

		expect((await screen.findByRole('alert')).textContent).toMatch(/could not be found. It may have been deleted/);
		expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
		expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
	});

	it('surfaces other failures in a friendly sentence, with Retry (#1096)', async () => {
		compareSnapshots.mockRejectedValue({ status: 500, code: 'internal', message: 'boom' });

		render(Page);

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('Failed to load the comparison. Please try again.');
		expect(alert.textContent).not.toContain('boom');
		expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
	});

	it('ignores a slow response for a pair the user has navigated away from', async () => {
		let resolveFirst: (value: SnapshotComparisonResult) => void = () => {};
		compareSnapshots.mockImplementationOnce(
			() => new Promise<SnapshotComparisonResult>((resolve) => (resolveFirst = resolve))
		);
		const third: Snapshot = { ...newer, id: '33333333-3333-3333-3333-333333333333', name: 'Third' };
		compareSnapshots.mockResolvedValueOnce(comparison({ snapshot2: third }));

		render(Page);
		navigateTo(`?from=${OLDER_ID}&to=${third.id}`);
		await screen.findByText('Third');

		resolveFirst(comparison());
		await new Promise((resolve) => setTimeout(resolve, 0));

		expect(screen.getByText('Third')).toBeDefined();
		expect(screen.queryByText('Post-DNA results')).toBeNull();
	});

	describe('compare to now', () => {
		const branchEdit = { ...personUpdate, id: 'e5', origin: 'branch' } as BranchChangeEntry;
		const inherited = { ...familyCreate, id: 'e6', origin: 'main' } as BranchChangeEntry;

		beforeEach(() => {
			navigateTo(`?from=${OLDER_ID}&to=current`);
			compareSnapshotToCurrent.mockResolvedValue({
				snapshot: older,
				head_position: 120,
				changes: [personUpdate],
				total_count: 1,
				has_more: false
			});
		});

		it('asks for the changes since the snapshot, not for a pair', async () => {
			render(Page);

			await screen.findByText('Pre-DNA results');
			expect(compareSnapshotToCurrent).toHaveBeenCalledWith(OLDER_ID);
			expect(compareSnapshots).not.toHaveBeenCalled();
			expect(screen.getByText('Now')).toBeDefined();
			expect(screen.getByText('The current state of your research')).toBeDefined();
			expect(screen.getByText('1 change: 0 created, 1 updated, 0 deleted.')).toBeDefined();
			expect(screen.getByText('Franklin County, Ohio')).toBeDefined();
		});

		it('says so when nothing changed since the snapshot', async () => {
			compareSnapshotToCurrent.mockResolvedValue({
				snapshot: older,
				head_position: 42,
				changes: [],
				total_count: 0,
				has_more: false
			});

			render(Page);

			expect(await screen.findByText('No changes since this snapshot.')).toBeDefined();
		});

		it("labels a branch's own changes and the mainline changes it inherits", async () => {
			branchState.activeBranch.id = '44444444-4444-4444-4444-444444444444';
			branchState.activeBranch.branch = { name: 'Maternal line' };
			compareSnapshotToCurrent.mockResolvedValue({
				snapshot: older,
				head_position: 120,
				changes: [branchEdit, inherited],
				total_count: 2,
				has_more: false
			});

			render(Page);

			const list = await screen.findByRole('list', { name: 'Changes, oldest first' });
			const items = within(list).getAllByRole('listitem');
			expect(within(items[0]).getByText('This branch')).toBeDefined();
			expect(within(items[1]).getByText('Mainline')).toBeDefined();
			expect(screen.queryByText(/always shows mainline data/)).toBeNull();
			expect(screen.getByRole('note').textContent).toMatch(/Maternal line/);
		});

		it('explains snapshots from another branch', async () => {
			compareSnapshotToCurrent.mockRejectedValue({
				status: 409,
				code: 'snapshot_branch_mismatch',
				message: 'Snapshots can only be compared within the branch they were taken on'
			});

			render(Page);

			expect(await screen.findByText('Snapshots from another branch')).toBeDefined();
			expect(screen.getByRole('link', { name: 'choose snapshots from this one' })).toBeDefined();
		});
	});

	describe('a fixed range, up to a log position (#833)', () => {
		const MERGED_BRANCH_ID = '55555555-5555-5555-5555-555555555555';
		const replayed: BranchChangeEntry = {
			...personUpdate,
			id: 'e7',
			merged_from: {
				branch_id: MERGED_BRANCH_ID,
				branch_name: 'Byron theory',
				note: 'the register settles it',
				merged_at: '2026-02-01T09:00:00Z',
				original_timestamp: '2026-01-25T09:00:00Z'
			}
		};

		beforeEach(() => {
			branchState.activeBranch.id = null;
			branchState.activeBranch.branch = null;
			navigateTo(`?from=${OLDER_ID}&to=current&until=131`);
			compareSnapshotToCurrent.mockResolvedValue({
				snapshot: older,
				head_position: 200,
				to_position: 131,
				changes: [replayed, familyCreate],
				total_count: 2,
				has_more: false
			});
		});

		it('asks for the range, shows where it ends and which changes a merge brought', async () => {
			render(Page);

			expect(await screen.findByText('Position 131')).toBeDefined();
			expect(compareSnapshotToCurrent).toHaveBeenCalledWith(OLDER_ID, 131);
			expect(screen.getByRole('link', { name: 'Compare to now' }).getAttribute('href')).toBe(
				`/snapshots/compare?from=${OLDER_ID}&to=current`
			);
			const chips = screen.getAllByTestId('merged-from');
			expect(chips).toHaveLength(1);
			expect(chips[0].textContent).toMatch(/via merge of Byron theory: the register settles it/);
			expect(chips[0].getAttribute('href')).toBe(`/branches/${MERGED_BRANCH_ID}`);
		});

		it('says so when the range is empty', async () => {
			compareSnapshotToCurrent.mockResolvedValue({
				snapshot: older,
				head_position: 200,
				to_position: 42,
				changes: [],
				total_count: 0,
				has_more: false
			});

			render(Page);

			expect(await screen.findByText('No changes in this range.')).toBeDefined();
		});

		it('refuses a malformed end position without asking the server', async () => {
			navigateTo(`?from=${OLDER_ID}&to=current&until=soon`);

			render(Page);

			expect(await screen.findByText(/its end position is not a log position/)).toBeDefined();
			expect(compareSnapshotToCurrent).not.toHaveBeenCalled();
		});

		it('explains a range that ends before its snapshot', async () => {
			compareSnapshotToCurrent.mockRejectedValue({
				status: 400,
				code: 'invalid_range',
				message: 'bad range'
			});

			render(Page);

			expect(await screen.findByText(/This range ends before its snapshot/)).toBeDefined();
		});

		it('calls any other 400 on a bounded range a malformed link', async () => {
			compareSnapshotToCurrent.mockRejectedValue({
				status: 400,
				code: 'invalid_request',
				message: 'invalid format for parameter id'
			});

			render(Page);

			expect(await screen.findByText(/These snapshot links are malformed/)).toBeDefined();
			expect(screen.queryByText(/This range ends before its snapshot/)).toBeNull();
		});
	});
});
