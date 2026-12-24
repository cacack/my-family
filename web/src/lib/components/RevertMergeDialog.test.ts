import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import type { ComponentProps } from 'svelte';
import RevertMergeDialog, { SKIPPED_PREVIEW_LIMIT, revertSummary } from './RevertMergeDialog.svelte';
import type {
	Branch,
	BranchMergeRevertPlan,
	MergeRevertBlocker,
	MergeRevertConflict,
	MergeRevertRecord
} from '#lib/api/client.js';

const ADA = 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';
const GRACE = 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb';
const NOTE = 'cccccccc-cccc-cccc-cccc-cccccccccccc';
const CENSUS = 'eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee';
const PHOTO = 'ffffffff-ffff-ffff-ffff-ffffffffffff';
const FAMILY = 'dddddddd-dddd-dddd-dddd-dddddddddddd';

const branch: Branch = {
	id: '11111111-1111-1111-1111-111111111111',
	name: 'Maternal Smith line',
	base_position: 42,
	status: 'merged',
	created_at: '2026-01-15T10:30:00Z',
	merged_at: '2026-02-01T09:00:00Z',
	outcome: 'open',
	subjects: [],
	proof_summary_ids: []
};

function record(
	stream_id: string,
	entity_name: string,
	outcome: MergeRevertRecord['outcome'],
	extra: Partial<MergeRevertRecord> = {}
): MergeRevertRecord {
	return { stream_id, entity_type: 'person', entity_name, outcome, ...extra };
}

function plan(overrides: Partial<BranchMergeRevertPlan> = {}): BranchMergeRevertPlan {
	return {
		record_count: 2,
		counts_by_type: { person: 2 },
		records: [record(ADA, 'Ada Lovelace', 'changed'), record(GRACE, 'Grace Hopper', 'deleted')],
		conflicts: [],
		blockers: [],
		...overrides
	};
}

/** Ada's surname, edited on the mainline after the merge. */
function changed(now = 'King'): MergeRevertConflict {
	return {
		stream_id: ADA,
		entity_type: 'person',
		entity_name: 'Ada Lovelace',
		reason: 'changed',
		supported_resolutions: ['revert', 'keep'],
		state: `ada-${now}`,
		fields: [
			{ field: 'surname', label: 'Surname', before_value: 'Byron', after_value: 'Lovelace', now_value: now },
			{ field: 'notes', label: 'Notes', before_value: null, after_value: 'x', now_value: null }
		]
	};
}

/** Grace, whom the merge created, with a note added since. */
const attached: MergeRevertConflict = {
	stream_id: GRACE,
	entity_type: 'person',
	entity_name: 'Grace Hopper',
	reason: 'attached',
	supported_resolutions: ['revert', 'keep'],
	state: 'grace-1',
	attached: [{ stream_id: NOTE, entity_type: 'note', entity_name: 'Found a mooth' }]
};

const mergedAway: MergeRevertConflict = {
	stream_id: ADA,
	entity_type: 'person',
	entity_name: 'Ada Lovelace',
	reason: 'merged_away',
	detail: 'This person has since been merged into Augusta King.',
	supported_resolutions: ['keep'],
	state: 'ada-merged'
};

const blocker: MergeRevertBlocker = {
	stream_id: GRACE,
	entity_type: 'person',
	entity_name: 'Grace Hopper',
	referenced_id: FAMILY,
	referenced_type: 'family',
	referenced_name: 'Hopper & Murray',
	kind: 'still_referenced',
	message: 'Undoing the merge deletes the person "Grace Hopper", which the family "Hopper & Murray" refers to.'
};

const conflictRefusal = (conflicts: MergeRevertConflict[]) => ({
	code: 'merge_revert_conflicts',
	message: 'Some records have been changed since the merge.',
	status: 409,
	conflicts
});

type Props = ComponentProps<typeof RevertMergeDialog>;
const onclose = vi.fn();
const onrefresh = vi.fn();
const onprecheck = vi.fn();
const onrevert = vi.fn();

function renderDialog(overrides: Partial<Props> = {}) {
	return render(RevertMergeDialog, {
		props: {
			open: true,
			branch,
			changesHref: '/snapshots/compare?from=s&to=current&until=131',
			onprecheck,
			onrevert,
			onclose,
			onrefresh,
			...overrides
		}
	});
}

const confirmButton = () =>
	screen.queryByRole('button', { name: /^(Revert merge|Reverting\.\.\.)$/ }) as HTMLButtonElement | null;
const ready = () => waitFor(() => expect(confirmButton()).not.toBeNull());

async function choose(streamId: string, resolution: 'revert' | 'keep') {
	await fireEvent.click(document.querySelector<HTMLElement>(`#revert-${streamId}-${resolution}`)!);
}

describe('RevertMergeDialog', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		onprecheck.mockResolvedValue(plan());
		onrevert.mockResolvedValue(undefined);
	});
	// bits-ui releases its body-scroll lock on a short timer; let it run.
	afterEach(async () => {
		await new Promise((resolve) => setTimeout(resolve, 30));
	});

	it('says how many records change, links to the change list, and sends nothing until confirmed', async () => {
		renderDialog();
		// Nothing to confirm before the plan is in.
		expect(confirmButton()).toBeNull();
		await ready();

		expect(
			screen.getByText(
				'Reverting this merge changes 2 records on the mainline: 1 it created is deleted and 1 it edited gets its earlier values back.'
			)
		).toBeDefined();
		expect(screen.getByRole('link', { name: /See what this merge changed/ }).getAttribute('href')).toBe(
			'/snapshots/compare?from=s&to=current&until=131'
		);
		expect(onrevert).not.toHaveBeenCalled();

		await fireEvent.input(screen.getByLabelText('Reason (optional)'), { target: { value: '  Wrong Ada ' } });
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalledTimes(1));
		expect(onrevert.mock.calls).toEqual([[{ reason: 'Wrong Ada' }]]);
	});

	it('sends nothing when cancelled', async () => {
		renderDialog();
		await ready();
		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		expect(onclose).toHaveBeenCalled();
		expect(onrevert).not.toHaveBeenCalled();
	});

	it('lists the conflicts of a 409 with both values, and resubmits with a choice per record', async () => {
		onrevert.mockRejectedValueOnce(conflictRefusal([changed(), attached]));
		renderDialog();
		await ready();
		await fireEvent.click(confirmButton()!);

		const ada = (await screen.findByRole('heading', { name: /Ada Lovelace/ })).closest('li')!;
		const rows = within(ada).getAllByRole('row').map((row) =>
			[...row.querySelectorAll('th,td')].map((cell) => cell.textContent?.trim())
		);
		expect(rows).toEqual([
			['Field', 'Before the merge', 'Now'],
			['Surname', 'Byron', 'King'],
			['Notes', 'Not set', 'Not set']
		]);
		const grace = screen.getByRole('heading', { name: /Grace Hopper/ }).closest('li')!;
		expect(within(grace).getByRole('list').textContent).toContain('Found a mooth');
		expect(within(grace).getByText(/undoing it deletes it, and what was added to it since/)).toBeDefined();
		expect(screen.getByText('Some records have been changed since the merge.')).toBeDefined();
		// The plan had no conflicts, but its count is now only an upper bound.
		expect(screen.getByText(/changes up to 2 records on the mainline/)).toBeDefined();
		expect(onclose).not.toHaveBeenCalled();

		// Nothing is chosen for the user, and the revert waits for both.
		expect(screen.getAllByRole('radio').filter((r) => r.getAttribute('aria-checked') === 'true')).toEqual([]);
		expect(confirmButton()!.disabled).toBe(true);
		await choose(ADA, 'keep');
		expect(screen.getByText(/1\s+record still needs a decision/)).toBeDefined();
		expect(confirmButton()!.disabled).toBe(true);
		await choose(GRACE, 'revert');
		await fireEvent.click(confirmButton()!);

		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(onrevert.mock.calls[1]).toEqual([
			{
				resolutions: [
					{ stream_id: ADA, resolution: 'keep', state: 'ada-King' },
					{ stream_id: GRACE, resolution: 'revert', state: 'grace-1' }
				]
			}
		]);
	});

	it('asks for the decisions the precheck already found, and only those the server supports', async () => {
		onprecheck.mockResolvedValue(
			plan({
				record_count: 1,
				records: [record(ADA, 'Ada Lovelace', 'kept'), record(GRACE, 'Grace Hopper', 'deleted')],
				conflicts: [mergedAway]
			})
		);
		renderDialog();
		await ready();

		expect(screen.getByText(/changes up to 1 record on the mainline/)).toBeDefined();
		expect(screen.getByText(mergedAway.detail!)).toBeDefined();
		expect(screen.getAllByRole('radio').map((r) => r.id)).toEqual([`revert-${ADA}-keep`]);
		expect(confirmButton()!.disabled).toBe(true);
	});

	it('asks again when a record changed under its decision, and keeps the other choices', async () => {
		onprecheck.mockResolvedValue(plan({ conflicts: [changed(), attached] }));
		onrevert.mockRejectedValueOnce(conflictRefusal([changed('Noel'), attached]));
		renderDialog();
		await ready();
		await choose(ADA, 'revert');
		await choose(GRACE, 'keep');
		await fireEvent.click(confirmButton()!);

		expect(await screen.findByText('Noel')).toBeDefined();
		const checked = screen.getAllByRole('radio').filter((r) => r.getAttribute('aria-checked') === 'true');
		expect(checked.map((r) => r.id)).toEqual([`revert-${GRACE}-keep`]);
		await waitFor(() => expect(confirmButton()!.disabled).toBe(true));
		expect(screen.getByText(/Some records changed while you were deciding/)).toBeDefined();
		expect(screen.getByText(/1\s+record still needs a decision/)).toBeDefined();

		// Each request says what its decisions were made against.
		await choose(ADA, 'keep');
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		const sent = onrevert.mock.calls.map(([request]) => request.resolutions);
		expect(sent).toEqual([
			[
				{ stream_id: ADA, resolution: 'revert', state: 'ada-King' },
				{ stream_id: GRACE, resolution: 'keep', state: 'grace-1' }
			],
			[
				{ stream_id: GRACE, resolution: 'keep', state: 'grace-1' },
				{ stream_id: ADA, resolution: 'keep', state: 'ada-Noel' }
			]
		]);
	});

	it('asks again for a record whose change does not show in the values listed', async () => {
		onprecheck.mockResolvedValue(plan({ conflicts: [attached] }));
		onrevert.mockRejectedValueOnce(conflictRefusal([{ ...attached, state: 'grace-2' }]));
		renderDialog();
		await ready();
		await choose(GRACE, 'revert');
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText(/1\s+record still needs a decision/)).toBeDefined();
	});

	it.each([
		{
			code: 'merge_revert_unsupported' as const,
			message: "This merge holds a change that can't be undone yet.",
			unsupported: [
				{
					stream_id: ADA,
					entity_type: 'person',
					entity_name: 'Ada Lovelace',
					reason: 'This merge combined Ada Byron into Ada Lovelace.'
				}
			],
			names: ['Ada Lovelace', 'This merge combined Ada Byron into Ada Lovelace.'],
			button: null
		},
		{ code: 'merge_incomplete' as const, message: 'This merge did not finish.', names: [], button: 'Refresh' },
		{ code: 'merge_nothing_to_revert' as const, message: 'It would change nothing.', names: [], button: null }
	])('explains a merge refused with $code and offers no confirm', async ({ names, button, ...refusal }) => {
		onprecheck.mockResolvedValue(plan({ record_count: 0, records: [], refusal }));
		renderDialog();

		expect(await screen.findByText(refusal.message)).toBeDefined();
		expect(screen.getByText("This merge can't be reverted")).toBeDefined();
		for (const name of names) expect(screen.getByText(name)).toBeDefined();
		expect(confirmButton()).toBeNull();
		expect(screen.getByRole('button', { name: 'Close' })).toBeDefined();
		expect(!!screen.queryByRole('button', { name: 'Refresh' })).toBe(button === 'Refresh');
	});

	it('names what would be left dangling and offers no confirm when keeping it leaves nothing to revert', async () => {
		const onlyGrace = { record_count: 1, records: [record(GRACE, 'Grace Hopper', 'deleted')] };
		onprecheck.mockResolvedValue(plan({ ...onlyGrace, blockers: [blocker] }));
		const first = renderDialog();
		expect(await screen.findByText(blocker.message)).toBeDefined();
		expect(screen.getByText("This merge can't be reverted")).toBeDefined();
		expect(screen.queryByRole('checkbox')).toBeNull();
		expect(confirmButton()).toBeNull();
		first.unmount();

		onprecheck.mockResolvedValue(plan(onlyGrace));
		onrevert.mockRejectedValue({ code: 'merge_revert_blocked', message: 'Blocked', status: 409, blockers: [blocker] });
		renderDialog();
		await ready();
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText(blocker.message)).toBeDefined();
		expect(screen.getByText("This merge can't be reverted")).toBeDefined();
		expect(confirmButton()).toBeNull();
	});

	const keepBox = (streamId: string) => document.querySelector<HTMLElement>(`#revert-${streamId}-keep`)!;

	it('offers to keep a record that blocks the revert, and sends that', async () => {
		onprecheck.mockResolvedValue(plan({ blockers: [blocker] }));
		renderDialog();
		expect(await screen.findByText(blocker.message)).toBeDefined();
		expect(screen.getByText('Revert the merge of Maternal Smith line?')).toBeDefined();
		expect(screen.getByText(/changes up to 2 records/)).toBeDefined();
		expect(confirmButton()).toBeNull();

		const grace = screen.getByRole('group', { name: /Grace Hopper/ });
		const box = within(grace).getByRole('checkbox', { name: /Keep it as it is now/ });
		await fireEvent.click(box);
		expect(screen.queryByText(blocker.message)).toBeNull();
		expect(confirmButton()!.disabled).toBe(false);
		// The one kept is no longer said to be deleted.
		expect(screen.getByText(/changes up to 1 record on the mainline: 1 it edited gets/)).toBeDefined();
		// Taking it back puts the blocker back.
		await fireEvent.click(box);
		expect(screen.getByText(/changes up to 2 records/)).toBeDefined();
		expect(screen.getByText(blocker.message)).toBeDefined();
		expect(confirmButton()).toBeNull();

		await fireEvent.click(box);
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(onrevert.mock.calls).toEqual([[{ resolutions: [{ stream_id: GRACE, resolution: 'keep' }] }]]);
	});

	it('offers each record a refusal finds in the way, and keeps the choices already made', async () => {
		const ada: MergeRevertBlocker = { ...blocker, stream_id: ADA, entity_name: 'Ada Lovelace', message: 'Ada is needed.' };
		const records = [...plan().records, record(NOTE, 'A note', 'deleted')];
		onprecheck.mockResolvedValue(plan({ record_count: 3, records, blockers: [blocker] }));
		const refusal = { code: 'merge_revert_blocked', message: 'Blocked', status: 409, blockers: [ada] };
		onrevert.mockRejectedValueOnce(refusal);
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		await fireEvent.click(confirmButton()!);

		expect(await screen.findByText('Ada is needed.')).toBeDefined();
		expect(keepBox(GRACE).getAttribute('aria-checked')).toBe('true');
		expect(keepBox(ADA).getAttribute('aria-checked')).toBe('false');
		expect(confirmButton()).toBeNull();
		await fireEvent.click(keepBox(ADA));
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(onrevert.mock.calls[1][0].resolutions).toEqual([
			{ stream_id: GRACE, resolution: 'keep' },
			{ stream_id: ADA, resolution: 'keep' }
		]);
	});

	/** Grace, blocked, to whom the merge added a census and a photo with a tag on it. */
	const withAdditions = (overrides: Partial<BranchMergeRevertPlan> = {}) =>
		plan({
			record_count: 5,
			records: [
				...plan().records,
				record(CENSUS, 'Census: Norwich', 'deleted', { entity_type: 'life_event', added_to: [GRACE] }),
				record(PHOTO, 'Portrait', 'deleted', { entity_type: 'media', added_to: [GRACE] }),
				record(NOTE, 'Tag on Portrait', 'deleted', { entity_type: 'media_tag', added_to: [PHOTO] })
			],
			blockers: [blocker],
			...overrides
		});
	const addedList = () => screen.queryByRole('group', { name: /The merge also added these to Grace Hopper/ });
	const sentLast = () =>
		Object.fromEntries(
			(onrevert.mock.lastCall![0].resolutions ?? []).map((r: { stream_id: string; resolution: string }) => [
				r.stream_id,
				r.resolution
			])
		);

	it('names what the merge added to a kept record, and undoes it when only the record is kept', async () => {
		onprecheck.mockResolvedValue(withAdditions());
		renderDialog();
		await screen.findByText(blocker.message);
		expect(addedList()).toBeNull();
		const grace = screen.getByRole('group', { name: /^Person Grace Hopper$/ });
		expect(within(grace).getByText(/What the merge added to it is still undone/)).toBeDefined();
		await fireEvent.click(keepBox(GRACE));

		const boxes = within(addedList()!).getAllByRole('checkbox');
		expect(boxes.map((box) => box.getAttribute('aria-checked'))).toEqual(['false', 'false']);
		expect(within(addedList()!).getByRole('checkbox', { name: /Census: Norwich/ })).toBeDefined();
		expect(within(addedList()!).getByRole('checkbox', { name: /Portrait/ })).toBeDefined();
		expect(screen.getByText(/changes up to 4 records on the mainline: 3 it created are deleted/)).toBeDefined();
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(sentLast()).toEqual({ [GRACE]: 'keep' });
	});

	it('keeps what is ticked along with a record, and only while that is kept', async () => {
		onprecheck.mockResolvedValue(withAdditions());
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		await fireEvent.click(within(addedList()!).getByRole('checkbox', { name: /Census: Norwich/ }));
		expect(screen.getByText(/changes up to 3 records on the mainline: 2 it created are deleted/)).toBeDefined();

		// Undoing Grace undoes it too.
		await fireEvent.click(keepBox(GRACE));
		expect(addedList()).toBeNull();
		expect(screen.getByText(/changes up to 5 records/)).toBeDefined();

		await fireEvent.click(keepBox(GRACE));
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(sentLast()).toEqual({ [GRACE]: 'keep', [CENSUS]: 'keep' });
	});

	it('names what was added to a record kept along with another, and keeps all of it at once', async () => {
		onprecheck.mockResolvedValue(withAdditions());
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		await fireEvent.click(within(addedList()!).getByRole('checkbox', { name: /Portrait/ }));
		expect(within(addedList()!).getByRole('checkbox', { name: /Tag on Portrait/ })).toBeDefined();

		await fireEvent.click(within(addedList()!).getByRole('button', { name: 'Keep all 3' }));
		const states = () => within(addedList()!).getAllByRole('checkbox').map((b) => b.getAttribute('aria-checked'));
		expect(states()).toEqual(['true', 'true', 'true']);
		await fireEvent.click(within(addedList()!).getByRole('button', { name: 'Keep none of these' }));
		expect(states()).toEqual(['false', 'false']);
		await fireEvent.click(within(addedList()!).getByRole('button', { name: 'Keep all 3' }));
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(sentLast()).toEqual({ [GRACE]: 'keep', [CENSUS]: 'keep', [PHOTO]: 'keep', [NOTE]: 'keep' });
	});

	it('leaves an added record with a conflict of its own to that choice', async () => {
		const census: MergeRevertConflict = {
			...changed(),
			stream_id: CENSUS,
			entity_type: 'life_event',
			entity_name: 'Census: Norwich',
			state: 'census-1'
		};
		onprecheck.mockResolvedValue(withAdditions({ conflicts: [attached, census], blockers: [] }));
		renderDialog();
		await ready();
		await choose(GRACE, 'keep');
		expect(within(addedList()!).queryByRole('checkbox', { name: /Census/ })).toBeNull();
		expect(within(addedList()!).getByText(/Has a choice of its own/)).toBeDefined();
		await fireEvent.click(within(addedList()!).getByRole('button', { name: 'Keep all 2' }));
		expect(confirmButton()!.disabled).toBe(true);
		await choose(CENSUS, 'revert');
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(sentLast()).toEqual({ [GRACE]: 'keep', [CENSUS]: 'revert', [PHOTO]: 'keep', [NOTE]: 'keep' });
	});

	it('lets giving up a record kept along with another clear the blocker it caused', async () => {
		const source: MergeRevertBlocker = {
			...blocker,
			stream_id: ADA,
			entity_type: 'source',
			entity_name: 'Register',
			referenced_id: CENSUS,
			kind: 'deletes_kept',
			message: 'Undoing it deletes the census too.'
		};
		onprecheck.mockResolvedValue(withAdditions());
		onrevert.mockRejectedValueOnce({ code: 'merge_revert_blocked', message: 'Blocked', status: 409, blockers: [source] });
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		const census = () => within(addedList()!).getByRole('checkbox', { name: /Census: Norwich/ });
		await fireEvent.click(census());
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText(source.message)).toBeDefined();
		expect(census().getAttribute('aria-checked')).toBe('true');
		expect(confirmButton()).toBeNull();
		await fireEvent.click(census());
		expect(screen.queryByText(source.message)).toBeNull();
		expect(confirmButton()!.disabled).toBe(false);
	});

	it('does not let a decision about another record clear a blocker', async () => {
		onprecheck.mockResolvedValue(plan({ conflicts: [changed()], blockers: [blocker] }));
		renderDialog();
		await screen.findByText(blocker.message);
		await choose(ADA, 'keep');
		expect(screen.getByText(blocker.message)).toBeDefined();
		expect(confirmButton()).toBeNull();
		await fireEvent.click(keepBox(GRACE));
		expect(confirmButton()!.disabled).toBe(false);
	});

	it.each([
		{ how: 'the other record it names', extra: { referenced_id: ADA } },
		{ how: 'any record, for a line of descent', extra: { kind: 'own_ancestor' as const } }
	])('lets a decision about $how clear a blocker', async ({ extra }) => {
		const mutual = { ...blocker, ...extra };
		onprecheck.mockResolvedValue(plan({ conflicts: [changed()], blockers: [mutual, { ...mutual, stream_id: ADA }] }));
		renderDialog();
		// Both are in the way, but keeping one may do for both.
		expect(await screen.findAllByText(blocker.message)).toHaveLength(2);
		expect(screen.queryByText("This merge can't be reverted")).toBeNull();
		await choose(ADA, 'keep');
		expect(screen.queryByText(blocker.message)).toBeNull();
		expect(confirmButton()!.disabled).toBe(false);
	});

	it('lets taking back a decision clear a blocker found with it, about other records', async () => {
		// Keeping Grace also keeps what cites the note; undoing her removes it.
		const cited = { ...blocker, stream_id: NOTE, entity_type: 'note', entity_name: 'A note', message: 'It is cited.' };
		const records = [...plan().records, record(NOTE, 'A note', 'deleted')];
		onprecheck.mockResolvedValue(plan({ record_count: 3, records, conflicts: [attached] }));
		onrevert.mockRejectedValueOnce({ code: 'merge_revert_blocked', message: 'Blocked', status: 409, blockers: [cited] });
		renderDialog();
		await ready();
		await choose(GRACE, 'keep');
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText('It is cited.')).toBeDefined();
		expect(confirmButton()).toBeNull();

		await choose(GRACE, 'revert');
		expect(screen.queryByText('It is cited.')).toBeNull();
		expect(confirmButton()!.disabled).toBe(false);
	});

	it('keeps the choices open when a new plan has only the record left out', async () => {
		onprecheck.mockResolvedValueOnce(plan({ blockers: [blocker] }));
		onrevert
			.mockRejectedValueOnce({ code: 'merge_revert_stale', message: 'Try again.', status: 409 })
			.mockRejectedValueOnce({ code: 'merge_nothing_to_revert', message: 'x', status: 409 });
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		const onlyGrace = { record_count: 1, records: [record(GRACE, 'Grace Hopper', 'deleted')] };
		onprecheck.mockResolvedValue(plan({ ...onlyGrace, blockers: [blocker] }));
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onprecheck).toHaveBeenCalledTimes(2));
		await ready();
		expect(screen.queryByText("This merge can't be reverted")).toBeNull();
		expect(keepBox(GRACE).getAttribute('aria-checked')).toBe('true');

		// No conflicts here: the records left out alone keep the choices open.
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText(/fix what stands in its way on the mainline/)).toBeDefined();
		await fireEvent.click(keepBox(GRACE));
		expect(screen.getByText(blocker.message)).toBeDefined();
		expect(keepBox(GRACE).getAttribute('aria-checked')).toBe('false');
		expect(confirmButton()).toBeNull();
	});

	it('keeps a record left out across a conflict and a new plan, unless it now needs a decision', async () => {
		onprecheck.mockResolvedValue(plan({ blockers: [blocker] }));
		onrevert
			.mockRejectedValueOnce(conflictRefusal([changed()]))
			.mockRejectedValueOnce({ code: 'merge_revert_stale', message: 'Try again.', status: 409 })
			.mockRejectedValueOnce(conflictRefusal([changed(), attached]));
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		await fireEvent.click(confirmButton()!);

		await screen.findByRole('heading', { name: /Ada Lovelace/ });
		expect(keepBox(GRACE).getAttribute('aria-checked')).toBe('true');
		await choose(ADA, 'revert');
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onprecheck).toHaveBeenCalledTimes(2));
		await ready();
		expect(keepBox(GRACE).getAttribute('aria-checked')).toBe('true');
		await fireEvent.click(confirmButton()!);

		expect(await screen.findByText(/choose again for each one without a choice/)).toBeDefined();
		expect(screen.queryByRole('checkbox')).toBeNull();
		expect(document.querySelectorAll(`#revert-${GRACE}-keep`)).toHaveLength(1);
		expect(keepBox(GRACE).getAttribute('aria-checked')).toBe('false');
	});

	it('forgets a record left out that a new plan does not have', async () => {
		onprecheck.mockResolvedValueOnce(plan({ blockers: [blocker] }));
		onrevert.mockRejectedValueOnce({ code: 'invalid_resolution', message: 'x', status: 400 });
		renderDialog();
		await screen.findByText(blocker.message);
		await fireEvent.click(keepBox(GRACE));
		onprecheck.mockResolvedValue(plan({ record_count: 1, records: [record(ADA, 'Ada Lovelace', 'changed')] }));
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onprecheck).toHaveBeenCalledTimes(2));
		await ready();
		expect(screen.queryByRole('checkbox')).toBeNull();
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(onrevert.mock.calls[1]).toEqual([{}]);
	});

	it('offers the confirm again once a blocked decision is changed', async () => {
		onprecheck.mockResolvedValue(plan({ conflicts: [attached], blockers: [blocker] }));
		renderDialog();
		expect(await screen.findByText(blocker.message)).toBeDefined();
		// Undoing it is what the plan assumed, so it is still blocked.
		await choose(GRACE, 'revert');
		expect(confirmButton()).toBeNull();
		await choose(GRACE, 'keep');
		expect(screen.queryByText(blocker.message)).toBeNull();
		expect(confirmButton()!.disabled).toBe(false);
	});

	it('says so when every record left can only be kept', async () => {
		onprecheck.mockResolvedValue(
			plan({ record_count: 0, records: [record(ADA, 'Ada Lovelace', 'kept')], conflicts: [mergedAway] })
		);
		renderDialog();
		expect(await screen.findByText(/would change nothing/)).toBeDefined();
		expect(screen.getByText(mergedAway.detail!)).toBeDefined();
		expect(confirmButton()).toBeNull();
	});

	it('keeps the choices open when they would revert nothing', async () => {
		onprecheck.mockResolvedValue(plan({ conflicts: [changed()] }));
		onrevert.mockRejectedValue({ code: 'merge_nothing_to_revert', message: 'x', status: 409 });
		renderDialog();
		await ready();
		await choose(ADA, 'keep');
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText(/Undo at least one record/)).toBeDefined();
		expect(screen.getAllByRole('radio')).toHaveLength(2);
	});

	it('plans again when the tree moved, and waits for a new confirm', async () => {
		onrevert.mockRejectedValueOnce({ code: 'merge_revert_stale', message: 'The tree changed.', status: 409 });
		renderDialog();
		await ready();
		onprecheck.mockResolvedValue(plan({ record_count: 1, records: [record(ADA, 'Ada Lovelace', 'changed')] }));
		await fireEvent.click(confirmButton()!);

		expect(await screen.findByText(/changes 1 record on the mainline/)).toBeDefined();
		expect(screen.getByText('The tree changed.')).toBeDefined();
		expect(onprecheck).toHaveBeenCalledTimes(2);
		expect(onrevert).toHaveBeenCalledTimes(1);
	});

	it.each(['merge_revert_stale', 'invalid_resolution'])(
		'keeps a choice that clears a blocker when %s makes it plan again',
		async (code) => {
			onprecheck.mockResolvedValue(plan({ conflicts: [attached], blockers: [blocker] }));
			onrevert.mockRejectedValueOnce({ code, message: 'Try again.', status: code === 'invalid_resolution' ? 400 : 409 });
			renderDialog();
			expect(await screen.findByText(blocker.message)).toBeDefined();
			await choose(GRACE, 'keep');
			await fireEvent.click(confirmButton()!);

			await waitFor(() => expect(onprecheck).toHaveBeenCalledTimes(2));
			await ready();
			expect(screen.queryByText(blocker.message)).toBeNull();
			expect(document.querySelector(`#revert-${GRACE}-keep`)!.getAttribute('aria-checked')).toBe('true');
			await fireEvent.click(confirmButton()!);
			await waitFor(() => expect(onclose).toHaveBeenCalled());
			expect(onrevert.mock.calls[1]).toEqual([{ resolutions: [{ stream_id: GRACE, resolution: 'keep', state: 'grace-1' }] }]);
		}
	);

	it('keeps the choice of a record that a new plan no longer lists as a conflict', async () => {
		onprecheck.mockResolvedValueOnce(plan({ conflicts: [changed()] }));
		onrevert.mockRejectedValueOnce({ code: 'merge_revert_stale', message: 'Try again.', status: 409 });
		renderDialog();
		await ready();
		await choose(ADA, 'keep');
		onprecheck.mockResolvedValue(plan({ records: [record(ADA, 'Ada Lovelace', 'changed')] }));
		await fireEvent.click(confirmButton()!);

		await waitFor(() => expect(onprecheck).toHaveBeenCalledTimes(2));
		await ready();
		expect(document.querySelector(`#revert-${ADA}-keep`)!.getAttribute('aria-checked')).toBe('true');
		await fireEvent.click(confirmButton()!);
		await waitFor(() => expect(onclose).toHaveBeenCalled());
		expect(onrevert.mock.calls[1]).toEqual([
			{ resolutions: [{ stream_id: ADA, resolution: 'keep', state: 'ada-King' }] }
		]);
	});

	it('does not offer to repeat a revert whose outcome is unknown', async () => {
		onrevert.mockRejectedValue(new TypeError('Failed to fetch'));
		renderDialog();
		await ready();
		await fireEvent.click(confirmButton()!);

		expect(await screen.findByText('It is not clear whether the merge was reverted')).toBeDefined();
		expect(confirmButton()).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
		expect(onrefresh).toHaveBeenCalled();
		expect(onclose).toHaveBeenCalled();
	});

	it('shows any other refusal beside the choices already made', async () => {
		onprecheck.mockResolvedValue(plan({ conflicts: [changed()] }));
		onrevert.mockRejectedValue({ code: 'import_running', message: 'An import is running.', status: 409 });
		renderDialog();
		await ready();
		await choose(ADA, 'revert');
		await fireEvent.click(confirmButton()!);
		expect(await screen.findByText('An import is running.')).toBeDefined();
		await waitFor(() => expect(confirmButton()!.disabled).toBe(false));
	});

	it.each([new TypeError('Failed to fetch'), { message: 'boom', status: 500 }])(
		'offers to plan again when the plan failed, without the raw error',
		async (error) => {
			onprecheck.mockRejectedValueOnce(error);
			renderDialog();
			const said = await screen.findByText(/could not say what reverting this merge would change/);
			expect(screen.queryByText(error.message)).toBeNull();
			await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
			await ready();
			expect(said.isConnected).toBe(false);
		}
	);

	it('says why the server refused to plan', async () => {
		onprecheck.mockRejectedValueOnce({ message: 'You may not do this.', status: 403 });
		renderDialog();
		expect(await screen.findByText('You may not do this.')).toBeDefined();
	});

	it('lists what is left as it is, with why, all of it on request', async () => {
		const gone = Array.from({ length: SKIPPED_PREVIEW_LIMIT + 1 }, (_, i) =>
			record(`gone-${i}`, `Person ${i}`, 'already_undone', { reason: `Deleted since ${i}` })
		);
		onprecheck.mockResolvedValue(plan({ records: [...plan().records, ...gone] }));
		renderDialog();
		await ready();
		expect(screen.getByText('Deleted since 0')).toBeDefined();
		expect(screen.queryByText(`Person ${SKIPPED_PREVIEW_LIMIT}`)).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: `Show all ${gone.length}` }));
		expect(screen.getByText(`Person ${SKIPPED_PREVIEW_LIMIT}`)).toBeDefined();
	});
});

describe('revertSummary', () => {
	it('says so when the choices leave nothing to change', () => {
		const kept = new Map([
			[ADA, 'keep' as const],
			[GRACE, 'keep' as const]
		]);
		expect(revertSummary(plan(), 2, kept)).toBe('With these choices nothing on the mainline changes.');
	});

	it('counts each kind of change', () => {
		const records = [
			record('1', 'a', 'deleted'),
			record('2', 'b', 'deleted'),
			record('3', 'c', 'restored'),
			record('4', 'd', 'changed'),
			record('5', 'e', 'kept')
		];
		expect(revertSummary(plan({ record_count: 4, records }))).toBe(
			'Reverting this merge changes 4 records on the mainline: 2 it created are deleted, 1 it deleted comes back and 1 it edited gets its earlier values back.'
		);
	});
});
