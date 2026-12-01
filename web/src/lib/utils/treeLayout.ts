/**
 * Geometry for the unified interactive family tree chart (MyHeritage-style
 * hourglass view): ancestors above (y < 0), the focus person, their spouses,
 * and their siblings (with sibling spouses) on the focus generation (y = 0),
 * and descendants of the focus person and siblings below (y > 0).
 */
import * as d3 from 'd3';
import type { FamilyTree, SpouseInfo, TreeNode } from '#lib/api/client.js';
import type { CardBox } from './descendancyLayout.js';

export interface TreeLayoutConfig {
	cardWidth: number;
	cardHeight: number;
	horizontalGap: number;
	verticalGap: number;
	spouseGap: number;
	spouseCardScale: number;
	cousinSeparation: number;
}

export type TreeNodeRole = 'focus' | 'ancestor' | 'sibling' | 'descendant';

export interface PlacedTreeNode extends CardBox {
	id: string;
	data: TreeNode;
	role: TreeNodeRole;
	/** Depth from the focus generation: negative for ancestors, 0 for focus/siblings, positive for descendants. */
	generationOffset: number;
	/** Whether this node has ancestors above it that can be collapsed/expanded. */
	canCollapseAncestors: boolean;
	/** Number of ancestors hidden when this node's ancestors are collapsed. */
	hiddenAncestorCount: number;
	/** Whether this node has descendants below it that can be collapsed/expanded. */
	canCollapseDescendants: boolean;
	/** Number of descendants hidden when this node's descendants are collapsed. */
	hiddenDescendantCount: number;
}

export interface PlacedSpouseCard extends CardBox {
	id: string;
	partnerId: string;
	partnerNode: PlacedTreeNode;
	spouse: SpouseInfo;
	index: number;
	linkFromX: number;
	dropX: number;
}

/** A horizontal connector line between two partners (either an ancestor couple or a person and spouse). */
export interface CoupleConnector {
	x1: number;
	y1: number;
	x2: number;
	y2: number;
	dropX: number;
	dropY: number;
	dashed: boolean;
}

/** An elbow connector from a couple's midpoint (or single parent) down to a child card. */
export interface ParentChildConnector {
	childId: string;
	spouseId?: string;
	points: { x: number; y: number }[];
}

export interface TreeLayoutResult {
	nodes: PlacedTreeNode[];
	spouses: PlacedSpouseCard[];
	coupleLinks: CoupleConnector[];
	childLinks: ParentChildConnector[];
	cards: CardBox[];
	bounds: { x: number; y: number; width: number; height: number };
}

function rowWidth(spouseCount: number, config: TreeLayoutConfig): number {
	return config.cardWidth + spouseCount * (config.spouseGap + config.cardWidth * config.spouseCardScale);
}

function spouseCount(node: TreeNode): number {
	return node.spouses?.length ?? 0;
}

export function countAllAncestors(node: TreeNode): number {
	let count = 0;
	if (node.father) count += 1 + countAllAncestors(node.father);
	if (node.mother) count += 1 + countAllAncestors(node.mother);
	return count;
}

export function countAllDescendants(node: TreeNode): number {
	let count = 0;
	for (const child of node.children ?? []) {
		count += 1 + countAllDescendants(child);
	}
	return count;
}

interface SubtreeDescendancy {
	nodes: PlacedTreeNode[];
	spouses: PlacedSpouseCard[];
	coupleLinks: CoupleConnector[];
	childLinks: ParentChildConnector[];
	minX: number;
	maxX: number;
}

function layoutDescendantSubtree(
	rootData: TreeNode,
	rootRole: 'focus' | 'sibling',
	config: TreeLayoutConfig,
	collapsedDescendants: Set<string>,
	collapsedAncestors: Set<string>
): SubtreeDescendancy {
	const { cardWidth, cardHeight, horizontalGap, verticalGap, spouseGap } = config;
	const spouseWidth = cardWidth * config.spouseCardScale;
	const spouseHeight = cardHeight * config.spouseCardScale;

	const hierarchyRoot = d3.hierarchy<TreeNode>(rootData, (d) =>
		d.id && collapsedDescendants.has(d.id) ? undefined : d.children
	);

	const tree = d3
		.tree<TreeNode>()
		.nodeSize([1, cardHeight + verticalGap])
		.separation(
			(a, b) =>
				(rowWidth(spouseCount(a.data), config) + rowWidth(spouseCount(b.data), config)) / 2 +
				(a.parent === b.parent ? horizontalGap : 2 * horizontalGap)
		)(hierarchyRoot);

	const d3Nodes = tree.descendants();
	for (const n of d3Nodes) {
		n.x += (cardWidth - rowWidth(spouseCount(n.data), config)) / 2;
	}

	// Shift so the root of this subtree starts at x = 0
	const rootOffsetX = d3Nodes[0]?.x ?? 0;
	for (const n of d3Nodes) {
		n.x -= rootOffsetX;
	}

	const placedById = new Map<string, PlacedTreeNode>();
	const nodes: PlacedTreeNode[] = d3Nodes.map((n) => {
		const isRoot = n.depth === 0;
		const role: TreeNodeRole = isRoot ? rootRole : 'descendant';
		const hasAnc = isRoot && rootRole === 'focus' && Boolean(n.data.father || n.data.mother);
		const hasDesc = Boolean(n.data.children && n.data.children.length > 0);
		const placed: PlacedTreeNode = {
			id: n.data.id,
			data: n.data,
			role,
			generationOffset: n.depth,
			x: n.x,
			y: n.y,
			width: cardWidth,
			height: cardHeight,
			canCollapseAncestors: hasAnc,
			hiddenAncestorCount: hasAnc ? countAllAncestors(n.data) : 0,
			canCollapseDescendants: hasDesc,
			hiddenDescendantCount: hasDesc ? countAllDescendants(n.data) : 0
		};
		placedById.set(n.data.id, placed);
		return placed;
	});

	const spouses: PlacedSpouseCard[] = [];
	const coupleLinks: CoupleConnector[] = [];
	const spouseCardOf = new Map<string, PlacedSpouseCard>();

	for (const placed of nodes) {
		const nodeSpouses = placed.data.spouses ?? [];
		nodeSpouses.forEach((spouse, index) => {
			const linkFromX = placed.x + cardWidth / 2 + index * (spouseGap + spouseWidth);
			const spouseX = linkFromX + spouseGap + spouseWidth / 2;
			const dropX = linkFromX + spouseGap / 2;
			const card: PlacedSpouseCard = {
				id: spouse.id,
				partnerId: placed.id,
				partnerNode: placed,
				spouse,
				index,
				linkFromX,
				dropX,
				x: spouseX,
				y: placed.y,
				width: spouseWidth,
				height: spouseHeight
			};
			spouses.push(card);
			spouseCardOf.set(`${placed.id}/${spouse.family_id}`, card);
			coupleLinks.push({
				x1: linkFromX,
				y1: placed.y,
				x2: spouseX - spouseWidth / 2,
				y2: placed.y,
				dropX,
				dropY: placed.y,
				dashed: true
			});
		});
	}

	const treeLinks = tree.links().map(({ source: parent, target: child }) => ({
		parent: placedById.get(parent.data.id)!,
		child: placedById.get(child.data.id)!,
		card: child.data.family_id ? spouseCardOf.get(`${parent.data.id}/${child.data.family_id}`) : undefined
	}));

	const laneKey = (card?: PlacedSpouseCard) => card?.index ?? Number.POSITIVE_INFINITY;
	const lanesOf = new Map<string, number[]>();
	for (const { parent, card } of treeLinks) {
		const lanes = lanesOf.get(parent.id) ?? [];
		if (!lanes.includes(laneKey(card))) lanes.push(laneKey(card));
		lanesOf.set(parent.id, lanes);
	}
	for (const lanes of lanesOf.values()) lanes.sort((a, b) => a - b);

	const childLinks: ParentChildConnector[] = treeLinks.map(({ parent, child, card }) => {
		const lanes = lanesOf.get(parent.id)!;
		const lane = lanes.indexOf(laneKey(card));
		const busY = parent.y + cardHeight / 2 + (verticalGap * (lane + 1)) / (lanes.length + 1);
		const source = { x: card ? card.dropX : parent.x, y: card ? parent.y : parent.y + cardHeight / 2 };
		const target = { x: child.x, y: child.y - cardHeight / 2 };
		return {
			childId: child.id,
			spouseId: card?.spouse.id,
			points: [source, { x: source.x, y: busY }, { x: target.x, y: busY }, target]
		};
	});

	const allBoxes: CardBox[] = [...nodes, ...spouses];
	const minX = d3.min(allBoxes, (c) => c.x - c.width / 2) ?? -cardWidth / 2;
	const maxX = d3.max(allBoxes, (c) => c.x + c.width / 2) ?? cardWidth / 2;

	return {
		nodes,
		spouses,
		coupleLinks,
		childLinks,
		minX,
		maxX
	};
}

function shiftSubtree(sub: SubtreeDescendancy, dx: number): void {
	if (dx === 0) return;
	for (const n of sub.nodes) n.x += dx;
	for (const s of sub.spouses) {
		s.x += dx;
		s.linkFromX += dx;
		s.dropX += dx;
	}
	for (const c of sub.coupleLinks) {
		c.x1 += dx;
		c.x2 += dx;
		c.dropX += dx;
	}
	for (const l of sub.childLinks) {
		for (const pt of l.points) pt.x += dx;
	}
	sub.minX += dx;
	sub.maxX += dx;
}

/**
 * Lays out the entire unified family tree:
 * - Focus person at (0, 0), with spouses to the right and descendants below.
 * - Siblings (and their spouses and children) to the right of the focus person's subtree on row y = 0.
 * - Ancestors of the focus person above (y < 0), connected by couple marriage lines and parent-child buses.
 */
export function layoutFamilyTree(
	treeData: FamilyTree,
	config: TreeLayoutConfig,
	collapsedAncestors: Set<string> = new Set(),
	collapsedDescendants: Set<string> = new Set()
): TreeLayoutResult {
	const { cardWidth, cardHeight, horizontalGap, verticalGap } = config;
	const verticalSpacing = cardHeight + verticalGap;

	// 1. Lay out focus person's descendant subtree (anchored at x = 0, y = 0)
	const focusSub = layoutDescendantSubtree(
		treeData.root,
		'focus',
		config,
		collapsedDescendants,
		collapsedAncestors
	);

	const allNodes: PlacedTreeNode[] = [...focusSub.nodes];
	const allSpouses: PlacedSpouseCard[] = [...focusSub.spouses];
	const allCoupleLinks: CoupleConnector[] = [...focusSub.coupleLinks];
	const allChildLinks: ParentChildConnector[] = [...focusSub.childLinks];

	// 2. Lay out each sibling's subtree to the right of the previous subtree
	let currentMaxX = focusSub.maxX;
	const focusRowChildren: PlacedTreeNode[] = [focusSub.nodes[0]];

	for (const sibling of treeData.siblings ?? []) {
		const sibSub = layoutDescendantSubtree(
			sibling,
			'sibling',
			config,
			collapsedDescendants,
			collapsedAncestors
		);
		const dx = currentMaxX + 2 * horizontalGap - sibSub.minX;
		shiftSubtree(sibSub, dx);
		currentMaxX = sibSub.maxX;

		allNodes.push(...sibSub.nodes);
		allSpouses.push(...sibSub.spouses);
		allCoupleLinks.push(...sibSub.coupleLinks);
		allChildLinks.push(...sibSub.childLinks);
		focusRowChildren.push(sibSub.nodes[0]);
	}

	// 3. Lay out ancestors upward (y < 0) if the focus person has parents and isn't collapsed
	const rootHasParents = Boolean(treeData.root.father || treeData.root.mother);
	if (rootHasParents && !collapsedAncestors.has(treeData.root.id)) {
		const ancestorHierarchy = d3.hierarchy<TreeNode>(treeData.root, (d) => {
			if (d.id && collapsedAncestors.has(d.id)) return undefined;
			const parents: TreeNode[] = [];
			if (d.father) parents.push(d.father);
			if (d.mother) parents.push(d.mother);
			return parents.length > 0 ? parents : undefined;
		});

		const ancestorTree = d3
			.tree<TreeNode>()
			.nodeSize([cardWidth + horizontalGap, verticalSpacing])
			.separation((a, b) => (a.parent === b.parent ? 1 : config.cousinSeparation))(ancestorHierarchy);

		// Center the focus person's parents over the midpoint of the focus row children (focus person + siblings)
		const firstChildX = focusRowChildren[0].x;
		const lastChildX = focusRowChildren[focusRowChildren.length - 1].x;
		const focusGroupMidX = (firstChildX + lastChildX) / 2;
		const ancRootX = ancestorTree.x;

		const ancPlacedById = new Map<string, PlacedTreeNode>();
		ancPlacedById.set(treeData.root.id, focusSub.nodes[0]);

		for (const d of ancestorTree.descendants()) {
			if (d.depth === 0) continue; // Focus person is already placed
			const x = d.x - ancRootX + focusGroupMidX;
			const y = -d.depth * verticalSpacing;
			const hasMoreAnc = Boolean(d.data.father || d.data.mother);
			const placed: PlacedTreeNode = {
				id: d.data.id,
				data: d.data,
				role: 'ancestor',
				generationOffset: -d.depth,
				x,
				y,
				width: cardWidth,
				height: cardHeight,
				canCollapseAncestors: hasMoreAnc,
				hiddenAncestorCount: hasMoreAnc ? countAllAncestors(d.data) : 0,
				canCollapseDescendants: false,
				hiddenDescendantCount: 0
			};
			ancPlacedById.set(d.data.id, placed);
			allNodes.push(placed);
		}

		// Connect each node in the ancestor tree from its parents above it
		for (const d of ancestorTree.descendants()) {
			const parentNodes = d.children ?? [];
			if (parentNodes.length === 0) continue;

			const placedParents = parentNodes
				.map((p) => ancPlacedById.get(p.data.id))
				.filter((p): p is PlacedTreeNode => Boolean(p));
			if (placedParents.length === 0) continue;

			let dropX: number;
			let dropY: number;

			if (placedParents.length === 2) {
				const [leftP, rightP] =
					placedParents[0].x <= placedParents[1].x
						? [placedParents[0], placedParents[1]]
						: [placedParents[1], placedParents[0]];
				const x1 = leftP.x + cardWidth / 2;
				const x2 = rightP.x - cardWidth / 2;
				dropX = (x1 + x2) / 2;
				dropY = leftP.y;
				allCoupleLinks.push({
					x1,
					y1: leftP.y,
					x2,
					y2: rightP.y,
					dropX,
					dropY,
					dashed: false
				});
			} else {
				dropX = placedParents[0].x;
				dropY = placedParents[0].y + cardHeight / 2;
			}

			// For depth === 0 (the focus person), the parents connect down to the focus person AND all siblings
			const targetChildren = d.depth === 0 ? focusRowChildren : [ancPlacedById.get(d.data.id)!];
			const busY = placedParents[0].y + cardHeight / 2 + verticalGap / 2;

			for (const child of targetChildren) {
				allChildLinks.push({
					childId: child.id,
					points: [
						{ x: dropX, y: dropY },
						{ x: dropX, y: busY },
						{ x: child.x, y: busY },
						{ x: child.x, y: child.y - cardHeight / 2 }
					]
				});
			}
		}
	}

	const cards: CardBox[] = [
		...allNodes.map((n) => ({ x: n.x, y: n.y, width: n.width, height: n.height })),
		...allSpouses.map((s) => ({ x: s.x, y: s.y, width: s.width, height: s.height }))
	];

	const left = d3.min(cards, (c) => c.x - c.width / 2) ?? -cardWidth / 2;
	const right = d3.max(cards, (c) => c.x + c.width / 2) ?? cardWidth / 2;
	const top = d3.min(cards, (c) => c.y - c.height / 2) ?? -cardHeight / 2;
	const bottom = d3.max(cards, (c) => c.y + c.height / 2) ?? cardHeight / 2;

	return {
		nodes: allNodes,
		spouses: allSpouses,
		coupleLinks: allCoupleLinks,
		childLinks: allChildLinks,
		cards,
		bounds: {
			x: left,
			y: top,
			width: right - left,
			height: bottom - top
		}
	};
}
