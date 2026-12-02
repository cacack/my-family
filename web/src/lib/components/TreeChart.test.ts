import { afterAll, beforeAll, describe, it, expect, vi, afterEach } from 'vitest';
import { render, cleanup, fireEvent } from '@testing-library/svelte';
import TreeChart from './TreeChart.svelte';
import type { FamilyTree } from '#lib/api/client.js';
import { MIN_CARD_FONT_PX } from '#lib/utils/chart.js';
import { mockTextLength } from '#lib/test/textLength.js';

let restoreTextLength: () => void;
beforeAll(() => {
	restoreTextLength = mockTextLength();
});
afterAll(() => restoreTextLength());
afterEach(() => cleanup());

const sampleFamilyTree: FamilyTree = {
	root: {
		id: 'focus-1',
		given_name: 'David',
		surname: 'Hooey',
		gender: 'male',
		birth_date: { year: 1974 },
		father: {
			id: 'father-1',
			given_name: 'Francis',
			surname: 'Hooey',
			gender: 'male',
			birth_date: { year: 1941 },
			death_date: { year: 2020 }
		},
		mother: {
			id: 'mother-1',
			given_name: 'Elizabeth',
			surname: 'Cobb',
			gender: 'female',
			birth_date: { year: 1947 }
		},
		spouses: [
			{
				id: 'spouse-1',
				family_id: 'fam-focus',
				name: 'Stacie Brownlee',
				marriage_date: { year: 2000 }
			}
		],
		children: [
			{
				id: 'child-1',
				given_name: 'Carter',
				surname: 'Hooey',
				gender: 'male',
				birth_date: { year: 2003 },
				family_id: 'fam-focus'
			}
		]
	},
	siblings: [
		{
			id: 'sibling-1',
			given_name: 'Clark',
			surname: 'Hooey',
			gender: 'male',
			birth_date: { year: 1976 }
		}
	]
};

describe('TreeChart', () => {
	it('renders ancestors, focus person, siblings, spouses, and descendants with readable font sizes', () => {
		const { container } = render(TreeChart, {
			data: sampleFamilyTree
		});

		const nodes = container.querySelectorAll('.node');
		expect(nodes.length).toBe(5); // David, Francis, Elizabeth, Clark, Carter
		const spouses = container.querySelectorAll('.spouse-group');
		expect(spouses.length).toBe(1); // Stacie

		// Check minimum font size requirement (MIN_CARD_FONT_PX = 11)
		const texts = container.querySelectorAll('svg text');
		for (const t of texts) {
			const size = parseFloat(t.getAttribute('font-size') ?? '11');
			expect(size).toBeGreaterThanOrEqual(MIN_CARD_FONT_PX);
		}
	});

	it('fires onViewPerson when a card detail button is activated without triggering onPersonClick', async () => {
		const onPersonClick = vi.fn();
		const onViewPerson = vi.fn();
		const { container } = render(TreeChart, {
			data: sampleFamilyTree,
			onPersonClick,
			onViewPerson
		});

		const viewBtn = container.querySelector('[aria-label="View David Hooey"]')!;
		expect(viewBtn).toBeTruthy();
		await fireEvent.click(viewBtn);

		expect(onViewPerson).toHaveBeenCalledTimes(1);
		expect(onViewPerson).toHaveBeenCalledWith('focus-1');
		expect(onPersonClick).not.toHaveBeenCalled();
	});

	it('preserves zoom transform across in-place data updates for the same root person', async () => {
		const { container, rerender } = render(TreeChart, {
			data: sampleFamilyTree
		});

		const initialTransform = container.querySelector('svg > g')?.getAttribute('transform');
		expect(initialTransform).toBeTruthy();

		// Rerender with an added child on the same root person
		await rerender({
			data: {
				...sampleFamilyTree,
				root: {
					...sampleFamilyTree.root,
					children: [
						...(sampleFamilyTree.root.children ?? []),
						{ id: 'child-2', given_name: 'Teagan', surname: 'Hooey', gender: 'female' }
					]
				}
			}
		});

		expect(container.querySelector('.node[data-person-id="child-2"]')).toBeTruthy();
		const afterTransform = container.querySelector('svg > g')?.getAttribute('transform');
		expect(afterTransform).toBe(initialTransform);
	});

	it('makes main person and spouse cards keyboard-focusable and activates onPersonClick on Enter and Space', async () => {
		const onPersonClick = vi.fn();
		const { container } = render(TreeChart, {
			data: sampleFamilyTree,
			onPersonClick
		});

		const personTrigger = container.querySelector<SVGGElement>(
			'.node[data-person-id="father-1"] .node-card-trigger[role="button"][tabindex="0"]'
		)!;
		expect(personTrigger).toBeTruthy();
		expect(personTrigger.getAttribute('aria-label')).toBe('Center tree on Francis Hooey');
		// Sibling controls and card text must not sit inside the button (WCAG 4.1.2 / 2.5.3)
		expect(personTrigger.querySelector('[role="button"], [tabindex="0"], text')).toBeNull();

		personTrigger.focus();
		expect(document.activeElement).toBe(personTrigger);

		await fireEvent.keyDown(personTrigger, { key: 'Enter' });
		expect(onPersonClick).toHaveBeenCalledTimes(1);
		expect(onPersonClick).toHaveBeenLastCalledWith('father-1');

		await fireEvent.keyDown(personTrigger, { key: ' ' });
		expect(onPersonClick).toHaveBeenCalledTimes(2);
		expect(onPersonClick).toHaveBeenLastCalledWith('father-1');

		const spouseTrigger = container.querySelector<SVGGElement>(
			'.spouse-group .spouse-card-trigger[role="button"][tabindex="0"]'
		)!;
		expect(spouseTrigger).toBeTruthy();
		expect(spouseTrigger.getAttribute('aria-label')).toBe('Center tree on Stacie Brownlee');
		expect(spouseTrigger.querySelector('[role="button"], [tabindex="0"], text')).toBeNull();

		spouseTrigger.focus();
		expect(document.activeElement).toBe(spouseTrigger);

		await fireEvent.keyDown(spouseTrigger, { key: 'Enter' });
		expect(onPersonClick).toHaveBeenCalledTimes(3);
		expect(onPersonClick).toHaveBeenLastCalledWith('spouse-1');

		await fireEvent.keyDown(spouseTrigger, { key: ' ' });
		expect(onPersonClick).toHaveBeenCalledTimes(4);
		expect(onPersonClick).toHaveBeenLastCalledWith('spouse-1');
	});

	it('omits button roles on card bodies when onPersonClick is not supplied', () => {
		const { container } = render(TreeChart, {
			data: sampleFamilyTree
		});

		expect(container.querySelector('.node-card-trigger[role="button"]')).toBeNull();
		expect(container.querySelector('.spouse-card-trigger[role="button"]')).toBeNull();
	});

	it('updates selection-ring highlight when selectedPersonId changes', async () => {
		const { container, rerender } = render(TreeChart, {
			data: sampleFamilyTree,
			selectedPersonId: 'focus-1'
		});

		expect(
			container.querySelector('.node[data-person-id="focus-1"] .selection-ring')
		).toBeTruthy();

		await rerender({
			data: sampleFamilyTree,
			selectedPersonId: 'father-1'
		});

		expect(container.querySelector('.node[data-person-id="focus-1"] .selection-ring')).toBeNull();
		expect(
			container.querySelector('.node[data-person-id="father-1"] .selection-ring')
		).toBeTruthy();
	});

	it('renders focus-ring circles for .card-detail-btn controls', () => {
		const { container } = render(TreeChart, {
			data: sampleFamilyTree
		});

		const detailButtons = container.querySelectorAll('.card-detail-btn');
		expect(detailButtons.length).toBe(6); // 5 nodes + 1 spouse
		for (const btn of detailButtons) {
			expect(btn.querySelector('circle.detail-focus-ring')).toBeTruthy();
		}
	});
});
