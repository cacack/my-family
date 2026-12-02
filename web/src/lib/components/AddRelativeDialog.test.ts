import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor, cleanup } from '@testing-library/svelte';
import AddRelativeDialog from './AddRelativeDialog.svelte';
import type * as apiModule from '#lib/api/client.js';
import type { TreeTargetPerson } from './TreeChart.svelte';

const {
	createPerson,
	createFamily,
	updateFamily,
	addChildToFamily,
	getPerson,
	getFamily,
	searchPersons
} = vi.hoisted(() => ({
	createPerson: vi.fn(),
	createFamily: vi.fn(),
	updateFamily: vi.fn(),
	addChildToFamily: vi.fn(),
	getPerson: vi.fn(),
	getFamily: vi.fn(),
	searchPersons: vi.fn()
}));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			createPerson,
			createFamily,
			updateFamily,
			addChildToFamily,
			getPerson,
			getFamily,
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
		createPerson.mockResolvedValue({
			id: 'new-person-id',
			given_name: 'Carter',
			surname: 'Hooey'
		});
		createFamily.mockResolvedValue({ id: 'new-fam-id', version: 1 });
		updateFamily.mockResolvedValue({ id: 'fam-parents', version: 2 });
		addChildToFamily.mockResolvedValue({
			person_id: 'new-person-id',
			relationship_type: 'biological'
		});
		getPerson.mockResolvedValue({
			id: 'focus-1',
			family_as_child: { id: 'fam-parents' }
		});
		getFamily.mockResolvedValue({
			id: 'fam-parents',
			partner1_id: 'father-1',
			partner2_id: undefined,
			version: 1
		});
	});

	it('creates a new child and links them to the selected spouse family', async () => {
		const onSaved = vi.fn();
		render(AddRelativeDialog, {
			open: true,
			targetPerson: target,
			action: { relation: 'child', presetGender: 'male', title: 'Add son' },
			onSaved
		});

		const givenInput = await screen.findByLabelText('Given Name');
		await fireEvent.input(givenInput, { target: { value: 'Carter' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add son' }));

		await waitFor(() =>
			expect(createPerson).toHaveBeenCalledWith(
				expect.objectContaining({
					given_name: 'Carter',
					surname: 'Hooey',
					gender: 'male'
				})
			)
		);
		await waitFor(() =>
			expect(addChildToFamily).toHaveBeenCalledWith('fam-focus', {
				person_id: 'new-person-id',
				relationship_type: 'biological'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('new-person-id', 'Added Carter Hooey');
	});

	it('creates a new sibling and links them to the target person parent family', async () => {
		const onSaved = vi.fn();
		createPerson.mockResolvedValue({
			id: 'sib-id',
			given_name: 'Clark',
			surname: 'Hooey'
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
			expect(addChildToFamily).toHaveBeenCalledWith('fam-parents', {
				person_id: 'sib-id',
				relationship_type: 'biological'
			})
		);
		expect(onSaved).toHaveBeenCalledWith('sib-id', 'Added Clark Hooey');
	});

	it('updates the open partner slot when adding a second parent to an existing child family', async () => {
		const onSaved = vi.fn();
		createPerson.mockResolvedValue({
			id: 'mother-id',
			given_name: 'Elizabeth',
			surname: 'Cobb'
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
			expect(updateFamily).toHaveBeenCalledWith('fam-parents', {
				partner2_id: 'mother-id',
				version: 1
			})
		);
		expect(onSaved).toHaveBeenCalledWith('mother-id', 'Added Elizabeth Cobb');
	});
});
