import { describe, it, expect } from 'vitest';
import { layoutFamilyTree, type TreeLayoutConfig } from './treeLayout.js';
import type { FamilyTree } from '#lib/api/client.js';

const CONFIG: TreeLayoutConfig = {
	cardWidth: 150,
	cardHeight: 76,
	horizontalGap: 20,
	verticalGap: 48,
	spouseGap: 14,
	spouseCardScale: 0.92,
	cousinSeparation: 1.05
};

describe('layoutFamilyTree', () => {
	const sampleTree: FamilyTree = {
		root: {
			id: 'focus-1',
			given_name: 'David',
			surname: 'Hooey',
			gender: 'male',
			father: {
				id: 'father-1',
				given_name: 'Francis',
				surname: 'Hooey',
				gender: 'male'
			},
			mother: {
				id: 'mother-1',
				given_name: 'Elizabeth',
				surname: 'Cobb',
				gender: 'female'
			},
			spouses: [
				{
					id: 'spouse-1',
					family_id: 'fam-focus',
					name: 'Stacie Brownlee'
				}
			],
			children: [
				{
					id: 'child-1',
					given_name: 'Carter',
					surname: 'Hooey',
					gender: 'male',
					family_id: 'fam-focus'
				},
				{
					id: 'child-2',
					given_name: 'Teagan',
					surname: 'Hooey',
					gender: 'female',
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
				spouses: [
					{
						id: 'sib-spouse-1',
						family_id: 'fam-sib',
						name: 'Kerry Hogg'
					}
				],
				children: [
					{
						id: 'niece-1',
						given_name: 'Lauren',
						surname: 'Hooey',
						gender: 'female',
						family_id: 'fam-sib'
					}
				]
			}
		]
	};

	it('places focus person at (0,0), ancestors at y < 0, siblings at y = 0, and descendants at y > 0 without overlap', () => {
		const layout = layoutFamilyTree(sampleTree, CONFIG);

		const focus = layout.nodes.find((n) => n.id === 'focus-1')!;
		expect(focus).toBeDefined();
		expect(focus.x).toBe(0);
		expect(focus.y).toBe(0);
		expect(focus.role).toBe('focus');

		const father = layout.nodes.find((n) => n.id === 'father-1')!;
		const mother = layout.nodes.find((n) => n.id === 'mother-1')!;
		expect(father.y).toBeLessThan(0);
		expect(mother.y).toBeLessThan(0);
		expect(father.x).toBeLessThan(mother.x);

		const sibling = layout.nodes.find((n) => n.id === 'sibling-1')!;
		expect(sibling.y).toBe(0);
		expect(sibling.x).toBeGreaterThan(focus.x);

		const child1 = layout.nodes.find((n) => n.id === 'child-1')!;
		const child2 = layout.nodes.find((n) => n.id === 'child-2')!;
		expect(child1.y).toBeGreaterThan(0);
		expect(child2.y).toBeGreaterThan(0);

		// Verify no two cards overlap
		for (let i = 0; i < layout.cards.length; i++) {
			for (let j = i + 1; j < layout.cards.length; j++) {
				const a = layout.cards[i];
				const b = layout.cards[j];
				const overlapX = Math.abs(a.x - b.x) < (a.width + b.width) / 2;
				const overlapY = Math.abs(a.y - b.y) < (a.height + b.height) / 2;
				expect(overlapX && overlapY).toBe(false);
			}
		}
	});

	it('respects collapsedAncestors and collapsedDescendants', () => {
		const layout = layoutFamilyTree(
			sampleTree,
			CONFIG,
			new Set(['focus-1']),
			new Set(['focus-1'])
		);
		expect(layout.nodes.find((n) => n.id === 'father-1')).toBeUndefined();
		expect(layout.nodes.find((n) => n.id === 'child-1')).toBeUndefined();
		expect(layout.nodes.find((n) => n.id === 'sibling-1')).toBeDefined();
	});
});
