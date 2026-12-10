import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor, cleanup } from '@testing-library/svelte';
import AddRelativeDialog from './AddRelativeDialog.svelte';
import type * as apiModule from '#lib/api/client.js';
import type { TreeTargetPerson } from './TreeChart.svelte';

const { addPersonRelative, getPerson, searchPersons } = vi.hoisted(() => ({
	addPersonRelative: vi.fn(),
	getPerson: vi.fn(),
	searchPersons: vi.fn()
}));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			addPersonRelative,
			getPerson,
			searchPersons
		}
	};
});

afterEach(() => cleanup());

const target: TreeTargetPerson = {
	id: 'focus-1',
	given_name: 'David',
	surname: 'Hooey',
	name: 'David Hooey',
	gender: 'male',
	child_family_id: 'fam-parents',
	spouses: [{ id: 'spouse-1', family_id: 'fam-focus', name: 'Stacie Brownlee' }]
};

describe('AddRelativeDialog', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		addPersonRelative.mockResolvedValue({
			person: {
				id: 'new-person-id',
				given_name: 'Carter',
				surname: 'Hooey',
				version: 1
			},
			family_id: 'fam-focus'
		});
		getPerson.mockResolvedValue({
			id: 'focus-1',
			family_as_child: { id: 'fam-parents' },
			families_as_partner: [
				{ id: 'fam-focus', partner1_name: 'David Hooey', partner2_name: 'Stacie Brownlee' }
			]
		});
	});

	it('creates a new child and links them to the selected spouse family in one request', async () => {
		const onSaved = vi.fn();
		render(AddRelativeDialog, {
			open: true,
			targetPerson: target,
			action: { relation: 'child', presetGender: 'male', title: 'Add son' },
			onSaved
		});

		const givenInput = await screen.findByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'Carter' } });
		const relSelect = screen.getByLabelText('Relationship to the parents');
		await fireEvent.change(relSelect, { target: { value: 'adopted' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add son' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('focus-1', {
				relation: 'child',
				person: {
					given_name: 'Carter',
					surname: 'Hooey',
					gender: 'male'
				},
				family_id: 'fam-focus',
				child_relationship_type: 'adopted'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('new-person-id', 'Added Carter Hooey');
	});

	it('creates a new sibling and links them to the target person parent family', async () => {
		const onSaved = vi.fn();
		addPersonRelative.mockResolvedValue({
			person: {
				id: 'sib-id',
				given_name: 'Clark',
				surname: 'Hooey',
				version: 1
			},
			family_id: 'fam-parents'
		});
		render(AddRelativeDialog, {
			open: true,
			targetPerson: target,
			action: { relation: 'sibling', presetGender: 'male', title: 'Add brother' },
			onSaved
		});

		const givenInput = await screen.findByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'Clark' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add brother' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('focus-1', {
				relation: 'sibling',
				person: {
					given_name: 'Clark',
					surname: 'Hooey',
					gender: 'male'
				},
				family_id: 'fam-parents',
				child_relationship_type: 'biological'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('sib-id', 'Added Clark Hooey');
	});

	it('sends family_id when adding a second parent to an existing child family', async () => {
		const onSaved = vi.fn();
		addPersonRelative.mockResolvedValue({
			person: {
				id: 'mother-id',
				given_name: 'Elizabeth',
				surname: 'Cobb',
				version: 1
			},
			family_id: 'fam-parents'
		});
		render(AddRelativeDialog, {
			open: true,
			targetPerson: target,
			action: { relation: 'parent', presetGender: 'female', title: 'Add mother' },
			onSaved
		});

		const givenInput = await screen.findByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'Elizabeth' } });
		const surnameInput = screen.getByLabelText('Surname');
		await fireEvent.input(surnameInput, { target: { value: 'Cobb' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add mother' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('focus-1', {
				relation: 'parent',
				person: {
					given_name: 'Elizabeth',
					surname: 'Cobb',
					gender: 'female'
				},
				family_id: 'fam-parents'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('mother-id', 'Added Elizabeth Cobb');
	});

	it('lets the user choose child relationship and omits marriage assumption when adding a first parent', async () => {
		const onSaved = vi.fn();
		getPerson.mockResolvedValue({
			id: 'orphan-1',
			family_as_child: undefined
		});
		addPersonRelative.mockResolvedValue({
			person: {
				id: 'father-id',
				given_name: 'Robert',
				surname: 'Smith',
				version: 1
			},
			family_id: 'new-parent-fam'
		});

		render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'orphan-1',
				given_name: 'Alex',
				surname: 'Smith',
				name: 'Alex Smith',
				gender: 'male'
			},
			action: { relation: 'parent', presetGender: 'male', title: 'Add father' },
			onSaved
		});

		const relSelect = await screen.findByLabelText('Relationship to the parents');
		await fireEvent.change(relSelect, { target: { value: 'foster' } });

		const givenInput = screen.getByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'Robert' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add father' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('orphan-1', {
				relation: 'parent',
				person: {
					given_name: 'Robert',
					surname: 'Smith',
					gender: 'male'
				},
				child_relationship_type: 'foster'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('father-id', 'Added Robert Smith');
	});

	it('defaults partner relationship_type to unknown rather than assuming marriage', async () => {
		const onSaved = vi.fn();
		addPersonRelative.mockResolvedValue({
			person: {
				id: 'partner-id',
				given_name: 'Jordan',
				surname: 'Lee',
				version: 1
			},
			family_id: 'new-partner-fam'
		});

		render(AddRelativeDialog, {
			open: true,
			targetPerson: target,
			action: { relation: 'partner', presetGender: 'female', title: 'Add partner' },
			onSaved
		});

		const givenInput = await screen.findByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'Jordan' } });
		const surnameInput = screen.getByLabelText('Surname');
		await fireEvent.input(surnameInput, { target: { value: 'Lee' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add partner' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('focus-1', {
				relation: 'partner',
				person: {
					given_name: 'Jordan',
					surname: 'Lee',
					gender: 'female'
				},
				relationship_type: 'unknown'
			})
		);
	});

	it('collects shared parent and both child relationships when adding a sibling with no parent family', async () => {
		const onSaved = vi.fn();
		getPerson.mockResolvedValue({
			id: 'root-no-parents',
			family_as_child: undefined
		});
		addPersonRelative.mockResolvedValue({
			person: {
				id: 'sib-id',
				given_name: 'claire',
				surname: 'Hooey',
				version: 1
			},
			family_id: 'shared-fam-id',
			shared_parent_id: 'shared-parent-id'
		});

		render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'root-no-parents',
				given_name: 'David',
				surname: 'Hooey',
				name: 'David Hooey',
				gender: 'male'
			},
			action: { relation: 'sibling', presetGender: 'female', title: 'Add sister' },
			onSaved
		});

		const parentGivenInput = await screen.findByLabelText('Parent Given Name');
		await fireEvent.input(parentGivenInput, { target: { value: 'Francis' } });

		const targetRelSelect = screen.getByLabelText("David Hooey's relationship to shared parent");
		await fireEvent.change(targetRelSelect, { target: { value: 'adopted' } });

		const sibRelSelect = screen.getByLabelText('Relationship to the parents');
		await fireEvent.change(sibRelSelect, { target: { value: 'foster' } });

		const givenInput = screen.getByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'claire' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add sister' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('root-no-parents', {
				relation: 'sibling',
				person: {
					given_name: 'claire',
					surname: 'Hooey',
					gender: 'female'
				},
				shared_parent: {
					given_name: 'Francis',
					surname: 'Hooey',
					gender: 'unknown'
				},
				child_relationship_type: 'foster',
				target_child_relationship_type: 'adopted'
			})
		);
	});

	it('disables submit while context lookup is pending, shows a retryable error on failure, and recovers on retry', async () => {
		let rejectFirst!: (err: unknown) => void;
		getPerson.mockImplementationOnce(
			() =>
				new Promise((_, reject) => {
					rejectFirst = reject;
				})
		);

		render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'lookup-1',
				given_name: 'Sam',
				surname: 'Jones',
				name: 'Sam Jones',
				gender: 'male'
			},
			action: { relation: 'parent', presetGender: 'male', title: 'Add father' },
			onSaved: vi.fn()
		});

		const submitBtn = await screen.findByRole('button', { name: 'Add father' });
		expect((submitBtn as HTMLButtonElement).disabled).toBe(true);
		expect(screen.getByText('Loading family details...')).toBeTruthy();

		rejectFirst({ message: 'Temporary network failure' });

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('Temporary network failure');
		expect((submitBtn as HTMLButtonElement).disabled).toBe(true);
		// Must not assume no family exists when lookup failed
		expect(screen.queryByLabelText('Relationship to the parents')).toBeNull();

		getPerson.mockResolvedValueOnce({
			id: 'lookup-1',
			family_as_child: { id: 'existing-parent-fam' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

		await waitFor(() => expect((submitBtn as HTMLButtonElement).disabled).toBe(false));
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('ignores stale context lookup responses after switching targetPerson', async () => {
		let resolveFirst!: (val: unknown) => void;
		getPerson.mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					resolveFirst = resolve;
				})
		);
		getPerson.mockResolvedValueOnce({
			id: 'person-b',
			family_as_child: undefined
		});

		const { rerender } = render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'person-a',
				given_name: 'Alice',
				surname: 'One',
				name: 'Alice One'
			},
			action: { relation: 'sibling', presetGender: 'male', title: 'Add brother' },
			onSaved: vi.fn()
		});

		await rerender({
			open: true,
			targetPerson: {
				id: 'person-b',
				given_name: 'Bob',
				surname: 'Two',
				name: 'Bob Two'
			},
			action: { relation: 'sibling', presetGender: 'male', title: 'Add brother' },
			onSaved: vi.fn()
		});

		// Wait for person-b's lookup (no family_as_child -> Shared Parent shown)
		expect(await screen.findByLabelText('Parent Given Name')).toBeTruthy();

		// Now resolve stale person-a lookup with a family_as_child; must NOT hide Bob's Shared Parent box
		resolveFirst({
			id: 'person-a',
			family_as_child: { id: 'alice-parents-fam' }
		});
		await new Promise((r) => setTimeout(r, 20));
		expect(screen.getByLabelText('Parent Given Name')).toBeTruthy();
	});

	it('loads all partner families when adding a child from a spouse card while keeping the clicked spouse family preselected', async () => {
		getPerson.mockResolvedValueOnce({
			id: 'spouse-sam',
			families_as_partner: [
				{ id: 'fam-other', partner1_name: 'Sam Jones', partner2_name: 'Pat Taylor' },
				{ id: 'fam-clicked', partner1_name: 'Alex Smith', partner2_name: 'Sam Jones' }
			]
		});

		render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'spouse-sam',
				given_name: 'Sam',
				surname: 'Jones',
				name: 'Sam Jones',
				spouses: [{ id: 'alex-id', family_id: 'fam-clicked', name: 'Alex Smith' }],
				preselected_family_id: 'fam-clicked',
				needs_spouses_lookup: true
			},
			action: { relation: 'child', presetGender: 'female', title: 'Add daughter' },
			onSaved: vi.fn()
		});

		const otherParentSelect = (await screen.findByLabelText('Other parent')) as HTMLSelectElement;
		await waitFor(() => expect(otherParentSelect.options.length).toBe(3));

		const labels = Array.from(otherParentSelect.options).map((o) => o.textContent);
		expect(labels).toEqual([
			'Pat Taylor',
			'Alex Smith',
			'No second parent (new family)'
		]);
		expect(otherParentSelect.value).toBe('fam-clicked');
	});

	it('loads an existing single-parent family on a normal tree node so adding a second child reuses it', async () => {
		const onSaved = vi.fn();
		getPerson.mockResolvedValueOnce({
			id: 'solo-parent',
			families_as_partner: [{ id: 'fam-solo', partner1_name: 'Alex Rivera' }]
		});
		addPersonRelative.mockResolvedValueOnce({
			person: {
				id: 'second-child-id',
				given_name: 'Morgan',
				surname: 'Rivera',
				version: 1
			},
			family_id: 'fam-solo'
		});

		render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'solo-parent',
				given_name: 'Alex',
				surname: 'Rivera',
				name: 'Alex Rivera',
				spouses: []
			},
			action: { relation: 'child', presetGender: 'female', title: 'Add daughter' },
			onSaved
		});

		const otherParentSelect = (await screen.findByLabelText('Other parent')) as HTMLSelectElement;
		expect(otherParentSelect.value).toBe('fam-solo');
		expect(Array.from(otherParentSelect.options).map((o) => o.textContent)).toEqual([
			'Single-parent family',
			'No second parent (new family)'
		]);

		await fireEvent.input(screen.getByLabelText('Given Name'), { target: { value: 'Morgan' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add daughter' }));

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('solo-parent', {
				relation: 'child',
				person: {
					given_name: 'Morgan',
					surname: 'Rivera',
					gender: 'female'
				},
				family_id: 'fam-solo',
				child_relationship_type: 'biological'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('second-child-id', 'Added Morgan Rivera');
	});

	it('leaves family unset and requires an explicit choice when preselected_family_id is unavailable', async () => {
		const onSaved = vi.fn();
		getPerson.mockResolvedValueOnce({
			id: 'spouse-sam',
			families_as_partner: [
				{ id: 'fam-other', partner1_name: 'Sam Jones', partner2_name: 'Pat Taylor' }
			]
		});
		addPersonRelative.mockResolvedValueOnce({
			person: {
				id: 'solo-child-id',
				given_name: 'Riley',
				surname: 'Jones',
				version: 1
			},
			family_id: 'new-solo-fam'
		});

		render(AddRelativeDialog, {
			open: true,
			targetPerson: {
				id: 'spouse-sam',
				given_name: 'Sam',
				surname: 'Jones',
				name: 'Sam Jones',
				spouses: [{ id: 'alex-id', family_id: 'fam-missing', name: 'Alex Smith' }],
				preselected_family_id: 'fam-missing',
				needs_spouses_lookup: true
			},
			action: { relation: 'child', presetGender: 'female', title: 'Add daughter' },
			onSaved
		});

		const otherParentSelect = (await screen.findByLabelText('Other parent')) as HTMLSelectElement;
		await waitFor(() => expect(otherParentSelect.value).toBe('__choose__'));

		const submitBtn = screen.getByRole('button', { name: 'Add daughter' }) as HTMLButtonElement;
		expect(submitBtn.disabled).toBe(true);

		// Selecting "No second parent (new family)" satisfies the prompt and omits family_id
		await fireEvent.change(otherParentSelect, { target: { value: '' } });
		expect(submitBtn.disabled).toBe(false);

		await fireEvent.input(screen.getByLabelText('Given Name'), { target: { value: 'Riley' } });
		await fireEvent.click(submitBtn);

		await waitFor(() =>
			expect(addPersonRelative).toHaveBeenCalledWith('spouse-sam', {
				relation: 'child',
				person: {
					given_name: 'Riley',
					surname: 'Jones',
					gender: 'female'
				},
				child_relationship_type: 'biological'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('solo-child-id', 'Added Riley Jones');
	});

	it('ignores a save that resolves or rejects after the dialog has moved on to another target', async () => {
		const onSaved = vi.fn();
		let resolveStaleSave!: (val: unknown) => void;
		addPersonRelative.mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					resolveStaleSave = resolve;
				})
		);

		const { rerender } = render(AddRelativeDialog, {
			open: true,
			targetPerson: target,
			action: { relation: 'partner', presetGender: 'female', title: 'Add partner' },
			onSaved
		});

		await fireEvent.input(await screen.findByLabelText('Given Name'), {
			target: { value: 'Jordan' }
		});
		await fireEvent.input(screen.getByLabelText('Surname'), { target: { value: 'Lee' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add partner' }));

		// Move the dialog to a new target before the first save finishes
		await rerender({
			open: true,
			targetPerson: {
				id: 'other-target',
				given_name: 'Clark',
				surname: 'Hooey',
				name: 'Clark Hooey',
				child_family_id: 'fam-parents'
			},
			action: { relation: 'partner', presetGender: 'female', title: 'Add partner' },
			onSaved
		});

		const submitBtn = screen.getByRole('button', { name: 'Add partner' }) as HTMLButtonElement;
		expect(submitBtn.disabled).toBe(false);

		resolveStaleSave({
			person: {
				id: 'stale-partner-id',
				given_name: 'Jordan',
				surname: 'Lee',
				version: 1
			},
			family_id: 'stale-fam-id'
		});
		await new Promise((r) => setTimeout(r, 20));

		expect(onSaved).not.toHaveBeenCalled();
		expect(screen.getByRole('dialog', { name: 'Add partner' })).toBeTruthy();
	});
});
