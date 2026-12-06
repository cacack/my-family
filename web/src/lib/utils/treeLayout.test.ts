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

	it('preserves direct horizontal gap connector for a single spouse and connects each additional spouse directly to the partner with child junctions on that couple route', () => {
		const pointOnSegment = (
			pt: { x: number; y: number },
			a: { x: number; y: number },
			b: { x: number; y: number }
		) => {
			const eps = 1e-6;
			if (Math.abs(a.y - b.y) < eps) {
				return (
					Math.abs(pt.y - a.y) < eps &&
					pt.x >= Math.min(a.x, b.x) - eps &&
					pt.x <= Math.max(a.x, b.x) + eps
				);
			}
			if (Math.abs(a.x - b.x) < eps) {
				return (
					Math.abs(pt.x - a.x) < eps &&
					pt.y >= Math.min(a.y, b.y) - eps &&
					pt.y <= Math.max(a.y, b.y) + eps
				);
			}
			return false;
		};

		const pointOnPolyline = (pt: { x: number; y: number }, pts: { x: number; y: number }[]) =>
			pts.some((p, i) => i > 0 && pointOnSegment(pt, pts[i - 1], p));

		// Single-spouse check on sampleTree
		const singleLayout = layoutFamilyTree(sampleTree, CONFIG);
		const focusNode = singleLayout.nodes.find((n) => n.id === 'focus-1')!;
		const singleSpouse = singleLayout.spouses.find((s) => s.id === 'spouse-1')!;
		const singleCouple = singleLayout.coupleLinks.find((c) => c.dashed && c.dropX === singleSpouse.dropX)!;
		expect(singleCouple.x1).toBeCloseTo(focusNode.x + CONFIG.cardWidth / 2);
		expect(singleCouple.y1).toBe(focusNode.y);
		expect(singleCouple.x2).toBeCloseTo(singleSpouse.x - singleSpouse.width / 2);
		expect(singleCouple.y2).toBe(focusNode.y);
		expect(singleCouple.dropX).toBeCloseTo((singleCouple.x1 + singleCouple.x2) / 2);
		expect(singleCouple.dropY).toBe(focusNode.y);

		// Multi-spouse tree (Alex has 3 spouses with children in each family; sibling also has 2 spouses)
		const multiTree: FamilyTree = {
			root: {
				id: 'alex',
				given_name: 'Alex',
				surname: 'Smith',
				spouses: [
					{ id: 'sp-1', family_id: 'fam-1', name: 'First Spouse' },
					{ id: 'sp-2', family_id: 'fam-2', name: 'Second Spouse' },
					{ id: 'sp-3', family_id: 'fam-3', name: 'Third Spouse' }
				],
				children: [
					{ id: 'ch-1', given_name: 'C1', family_id: 'fam-1' },
					{ id: 'ch-2', given_name: 'C2', family_id: 'fam-2' },
					{ id: 'ch-3', given_name: 'C3', family_id: 'fam-3' }
				]
			},
			siblings: [
				{
					id: 'sib',
					given_name: 'Sam',
					surname: 'Smith',
					spouses: [
						{ id: 'sib-sp-1', family_id: 'sib-fam-1', name: 'Sib First' },
						{ id: 'sib-sp-2', family_id: 'sib-fam-2', name: 'Sib Second' }
					],
					children: [{ id: 'sib-ch-2', given_name: 'SC2', family_id: 'sib-fam-2' }]
				}
			]
		};

		const layout = layoutFamilyTree(multiTree, CONFIG);
		const alex = layout.nodes.find((n) => n.id === 'alex')!;
		const alexSpouses = layout.spouses.filter((s) => s.partnerId === 'alex');
		expect(alexSpouses).toHaveLength(3);

		for (const sp of alexSpouses) {
			const couple = layout.coupleLinks.find(
				(c) => c.dashed && c.dropX === sp.dropX && c.dropY === sp.dropY
			)!;
			expect(couple).toBeDefined();
			const pts = couple.points!;
			expect(pts.length).toBeGreaterThanOrEqual(2);

			// Starts on Alex's card boundary, never on an earlier spouse card
			const start = pts[0];
			expect(start.x).toBeGreaterThanOrEqual(alex.x - alex.width / 2);
			expect(start.x).toBeLessThanOrEqual(alex.x + alex.width / 2);

			// Ends on the actual spouse card's boundary
			const end = pts[pts.length - 1];
			expect(end.x).toBeGreaterThanOrEqual(sp.x - sp.width / 2 - 1e-6);
			expect(end.x).toBeLessThanOrEqual(sp.x + sp.width / 2 + 1e-6);

			// Child junction lies directly on this couple's route
			expect(pointOnPolyline({ x: sp.dropX, y: sp.dropY }, pts)).toBe(true);
		}

		// Every child link starts at its own family spouse's (dropX, dropY) on that couple's route
		for (const [childId, spouseId] of [
			['ch-1', 'sp-1'],
			['ch-2', 'sp-2'],
			['ch-3', 'sp-3'],
			['sib-ch-2', 'sib-sp-2']
		] as const) {
			const childLink = layout.childLinks.find((l) => l.childId === childId)!;
			const sp = layout.spouses.find((s) => s.id === spouseId)!;
			const couple = layout.coupleLinks.find(
				(c) => c.dashed && c.dropX === sp.dropX && c.dropY === sp.dropY
			)!;
			expect(childLink.points[0]).toEqual({ x: sp.dropX, y: sp.dropY });
			expect(pointOnPolyline(childLink.points[0], couple.points!)).toBe(true);
		}

		// Shifted sibling's second spouse connector also starts on the sibling's own card
		const sibNode = layout.nodes.find((n) => n.id === 'sib')!;
		const sibSp2 = layout.spouses.find((s) => s.id === 'sib-sp-2')!;
		const sibCouple2 = layout.coupleLinks.find(
			(c) => c.dashed && c.dropX === sibSp2.dropX && c.dropY === sibSp2.dropY
		)!;
		expect(sibCouple2.points![0].x).toBeGreaterThanOrEqual(sibNode.x - sibNode.width / 2);
		expect(sibCouple2.points![0].x).toBeLessThanOrEqual(sibNode.x + sibNode.width / 2);
	});

	it('only connects focus parents to focus-row siblings sharing the same child_family_id', () => {
		const tree: FamilyTree = {
			root: {
				id: 'focus-1',
				given_name: 'Ellis',
				child_family_id: 'fam-adopted',
				mother: { id: 'dana', given_name: 'Dana', gender: 'female' }
			},
			siblings: [
				{ id: 'same-fam-sib', given_name: 'Sage', child_family_id: 'fam-adopted' },
				{ id: 'other-fam-sib', given_name: 'Wren', child_family_id: 'fam-birth' }
			]
		};

		const layout = layoutFamilyTree(tree, CONFIG);
		const parentConnectedChildIds = layout.childLinks.map((l) => l.childId);
		expect(parentConnectedChildIds).toContain('focus-1');
		expect(parentConnectedChildIds).toContain('same-fam-sib');
		expect(parentConnectedChildIds).not.toContain('other-fam-sib');
	});
});
