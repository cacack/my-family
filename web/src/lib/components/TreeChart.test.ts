import { afterAll, beforeAll, describe, it, expect, vi, afterEach } from 'vitest';
import { render, cleanup, fireEvent } from '@testing-library/svelte';
import TreeChart from './TreeChart.svelte';
import type { FamilyTree } from '#lib/api/client.js';
import { CARD_PHOTO_SIZE, CARD_TEXT_INSET, MIN_CARD_FONT_PX } from '#lib/utils/chart.js';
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
				given_name: 'Stacie',
				surname: 'Brownlee',
				gender: 'female',
				child_family_id: 'fam-spouse-parents',
				has_father: true,
				has_mother: false,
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

	it.each(['compact', 'standard', 'wide'] as const)(
		'shows profile photos on person and spouse cards with the text beside them (%s, #2277)',
		(layout) => {
			const root = sampleFamilyTree.root;
			const { container } = render(TreeChart, {
				layout,
				data: {
					...sampleFamilyTree,
					root: {
						...root,
						given_name: 'Bartholomew Maximilian',
						profile_photo_id: 'photo-1',
						spouses: [{ ...root.spouses![0], name: 'Wilhelmina Featherstonehaugh', profile_photo_id: 'photo-2' }]
					}
				}
			});

			const focus = container.querySelector('.node[data-role="focus"]')!;
			const spouse = container.querySelector('.spouse-group')!;
			expect(focus.querySelector('image')?.getAttribute('href')).toContain('/media/photo-1/thumbnail');
			expect(spouse.querySelector('image')?.getAttribute('href')).toContain('/media/photo-2/thumbnail');

			const father = container.querySelector('.node[data-person-id="father-1"]')!;
			expect(father.querySelector('image')).toBeNull();
			expect(father.querySelector('.card-photo path')).not.toBeNull();

			for (const [card, rect] of [
				[focus, '.node-card'],
				[spouse, '.spouse-card']
			] as const) {
				const right = Number(card.querySelector(rect)!.getAttribute('width')) / 2;
				const photoRight = -right + CARD_TEXT_INSET + CARD_PHOTO_SIZE;
				const lines = [...card.querySelectorAll<SVGTextElement>(':scope > text')];
				expect(lines).toHaveLength(3);
				for (const line of lines) {
					const x = Number(line.getAttribute('x'));
					const half = line.getComputedTextLength() / 2;
					expect(x - half).toBeGreaterThanOrEqual(photoRight);
					expect(x + half).toBeLessThanOrEqual(right);
				}
			}
		}
	);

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

	it('renders bottom + add-relative tabs only when canEdit is true and card is not redacted', () => {
		const { container: viewerContainer } = render(TreeChart, {
			data: sampleFamilyTree,
			canEdit: false
		});
		expect(viewerContainer.querySelectorAll('.add-relative-tab').length).toBe(0);

		cleanup();

		const { container: editorContainer } = render(TreeChart, {
			data: {
				...sampleFamilyTree,
				siblings: [{ id: 'sib-redacted', given_name: 'Living', redacted: true }]
			},
			canEdit: true
		});
		// 4 non-redacted nodes + 1 non-redacted spouse = 5 tabs
		expect(editorContainer.querySelectorAll('.add-relative-tab').length).toBe(5);
	});

	it('fires onOpenAddMenu when a card + tab is clicked without triggering onPersonClick', async () => {
		const onPersonClick = vi.fn();
		const onOpenAddMenu = vi.fn();
		const { container } = render(TreeChart, {
			data: sampleFamilyTree,
			canEdit: true,
			onPersonClick,
			onOpenAddMenu
		});

		const addTab = container.querySelector('[aria-label="Add relative to David Hooey"]')!;
		expect(addTab).toBeTruthy();
		await fireEvent.click(addTab);

		expect(onOpenAddMenu).toHaveBeenCalledTimes(1);
		expect(onOpenAddMenu).toHaveBeenCalledWith(
			expect.objectContaining({
				id: 'focus-1',
				name: 'David Hooey'
			})
		);
		expect(onPersonClick).not.toHaveBeenCalled();

		const spouseAddTab = container.querySelector('[aria-label="Add relative to Stacie Brownlee"]')!;
		expect(spouseAddTab).toBeTruthy();
		await fireEvent.click(spouseAddTab);

		expect(onOpenAddMenu).toHaveBeenCalledTimes(2);
		expect(onOpenAddMenu).toHaveBeenLastCalledWith(
			expect.objectContaining({
				id: 'spouse-1',
				name: 'Stacie Brownlee',
				given_name: 'Stacie',
				surname: 'Brownlee',
				gender: 'female',
				child_family_id: 'fam-spouse-parents',
				has_father: true,
				has_mother: false,
				preselected_family_id: 'fam-focus',
				needs_spouses_lookup: true
			})
		);
		expect(onPersonClick).not.toHaveBeenCalled();
	});

	it('renders focus-ring circles for both .card-detail-btn and .add-relative-tab controls', () => {
		const { container } = render(TreeChart, {
			data: sampleFamilyTree,
			canEdit: true
		});

		const detailButtons = container.querySelectorAll('.card-detail-btn');
		expect(detailButtons.length).toBe(6); // 5 nodes + 1 spouse
		for (const btn of detailButtons) {
			expect(btn.querySelector('circle.detail-focus-ring')).toBeTruthy();
		}

		const addTabs = container.querySelectorAll('.add-relative-tab');
		expect(addTabs.length).toBe(6);
		for (const tab of addTabs) {
			expect(tab.querySelector('circle.plus-focus-ring')).toBeTruthy();
		}
	});
});
