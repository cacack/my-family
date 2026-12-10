import { describe, it, expect, vi, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/svelte';
import { flushSync } from 'svelte';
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

	it('moves focus into the modal on open, traps Tab/Shift+Tab, and restores focus to trigger on close', async () => {
		const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
		const trigger = document.createElementNS('http://www.w3.org/2000/svg', 'g');
		trigger.setAttribute('tabindex', '0');
		svg.appendChild(trigger);
		document.body.appendChild(svg);

		try {
			trigger.focus();
			expect(document.activeElement).toBe(trigger);

			const onClose = vi.fn();
			const { rerender } = render(TreeAddRelativeOverlay, {
				person: null,
				onClose,
				onPickAction: vi.fn()
			});

			await rerender({ person: targetPerson, onClose, onPickAction: vi.fn() });
			flushSync();

			const closeBtn = screen.getByRole('button', { name: 'Close add relative menu' });
			const lastBtn = screen.getByRole('button', { name: /Add daughter/i });
			expect(document.activeElement).toBe(closeBtn);

			// Shift+Tab from first element wraps to last element
			await fireEvent.keyDown(window, { key: 'Tab', shiftKey: true });
			expect(document.activeElement).toBe(lastBtn);

			// Tab from last element wraps back to first element
			await fireEvent.keyDown(window, { key: 'Tab' });
			expect(document.activeElement).toBe(closeBtn);

			// Closing restores focus to the SVG trigger element
			await rerender({ person: null, onClose, onPickAction: vi.fn() });
			flushSync();
			expect(document.activeElement).toBe(trigger);
		} finally {
			svg.remove();
		}
	});

	it('restores focus to the replacement add-relative tab when chart re-rendering disconnected the original trigger', async () => {
		const oldSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
		const oldTrigger = document.createElementNS('http://www.w3.org/2000/svg', 'g');
		oldTrigger.setAttribute('tabindex', '0');
		oldSvg.appendChild(oldTrigger);
		document.body.appendChild(oldSvg);

		const newSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
		const nodeGroup = document.createElementNS('http://www.w3.org/2000/svg', 'g');
		nodeGroup.setAttribute('data-person-id', 'p-1');
		const replacementTrigger = document.createElementNS('http://www.w3.org/2000/svg', 'g');
		replacementTrigger.setAttribute('class', 'add-relative-tab');
		replacementTrigger.setAttribute('tabindex', '0');
		nodeGroup.appendChild(replacementTrigger);
		newSvg.appendChild(nodeGroup);

		try {
			oldTrigger.focus();
			const { rerender } = render(TreeAddRelativeOverlay, {
				person: null,
				onClose: vi.fn(),
				onPickAction: vi.fn()
			});

			await rerender({ person: targetPerson, onClose: vi.fn(), onPickAction: vi.fn() });
			flushSync();

			// Simulate D3 replacing the SVG while the overlay is open
			oldSvg.remove();
			document.body.appendChild(newSvg);

			await rerender({ person: null, onClose: vi.fn(), onPickAction: vi.fn() });
			flushSync();
			expect(document.activeElement).toBe(replacementTrigger);
		} finally {
			oldSvg.remove();
			newSvg.remove();
		}
	});
});
