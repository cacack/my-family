import { describe, it, expect, vi, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/svelte';
import TreeAddRelativeOverlay from './TreeAddRelativeOverlay.svelte';
import type { TreeTargetPerson } from './TreeChart.svelte';

afterEach(() => cleanup());

const targetPerson: TreeTargetPerson = {
	id: 'p-1',
	given_name: 'David',
	surname: 'Hooey',
	name: 'David Hooey',
	gender: 'male',
	birth_date: { year: 1974 },
	has_father: true,
	has_mother: false,
	spouses: [{ id: 'sp-1', family_id: 'f-1', name: 'Stacie Brownlee' }]
};

describe('TreeAddRelativeOverlay', () => {
	it('renders radial actions around the target person and hides filled parent slots', () => {
		const onClose = vi.fn();
		const onPickAction = vi.fn();
		render(TreeAddRelativeOverlay, {
			person: targetPerson,
			onClose,
			onPickAction
		});

		expect(screen.getByText('David Hooey')).toBeDefined();
		expect(screen.getByText('b. 1974')).toBeDefined();
		// Father already exists, mother does not
		expect(screen.queryByRole('button', { name: /Add father/i })).toBeNull();
		expect(screen.getByRole('button', { name: /Add mother/i })).toBeDefined();
		// Siblings, partner, children
		expect(screen.getByRole('button', { name: /Add brother/i })).toBeDefined();
		expect(screen.getByRole('button', { name: /Add sister/i })).toBeDefined();
		expect(screen.getByRole('button', { name: /Add another partner/i })).toBeDefined();
		expect(screen.getByRole('button', { name: /Add son/i })).toBeDefined();
		expect(screen.getByRole('button', { name: /Add daughter/i })).toBeDefined();
	});

	it('emits onPickAction with preset relationship and gender when a radial card is clicked', async () => {
		const onClose = vi.fn();
		const onPickAction = vi.fn();
		render(TreeAddRelativeOverlay, {
			person: targetPerson,
			onClose,
			onPickAction
		});

		await fireEvent.click(screen.getByRole('button', { name: /Add daughter/i }));
		expect(onPickAction).toHaveBeenCalledWith({
			relation: 'child',
			presetGender: 'female',
			title: 'Add daughter'
		});
	});

	it('closes on Escape key in capture phase', async () => {
		const onClose = vi.fn();
		render(TreeAddRelativeOverlay, {
			person: targetPerson,
			onClose,
			onPickAction: vi.fn()
		});

		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(onClose).toHaveBeenCalledTimes(1);
	});
});
