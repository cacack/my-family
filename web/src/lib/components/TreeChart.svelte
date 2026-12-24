<script lang="ts" module>
	import type { GenDate, SpouseInfo } from '#lib/api/client.js';

	export type LayoutMode = 'compact' | 'standard' | 'wide';

	export interface TreeTargetPerson {
		id: string;
		given_name?: string;
		surname?: string;
		name: string;
		gender?: string;
		birth_date?: GenDate;
		death_date?: GenDate;
		child_family_id?: string;
		has_father?: boolean;
		has_mother?: boolean;
		spouses?: SpouseInfo[];
		preselected_family_id?: string;
		needs_spouses_lookup?: boolean;
		living?: boolean;
		private?: boolean;
		redacted?: boolean;
	}
</script>

<script lang="ts">
	import * as d3 from 'd3';
	import { onMount } from 'svelte';
	import {
		formatGenDate,
		formatPersonName,
		formatYear,
		type FamilyTree,
		type TreeNode
	} from '#lib/api/client.js';
	import { describeContextKeys } from '#lib/keyboard/shortcuts.js';
	import { getFontScale } from '#lib/stores/accessibilitySettings.svelte.js';
	import {
		appendCardPhotos,
		appendPrivacyMarkers,
		CARD_TEXT_X,
		cardTextWidth,
		cardTitle,
		centreOnX,
		fitText,
		fitTransform,
		measureWith,
		motionDuration,
		nameLines,
		observeChartResize,
		offscreenX,
		scaleAbout,
		scaleBounds,
		touchScrollsPage,
		wrapLabel,
		type ScaleExtent
	} from '#lib/utils/chart.js';
	import {
		layoutFamilyTree,
		type CoupleConnector,
		type ParentChildConnector,
		type PlacedSpouseCard,
		type PlacedTreeNode,
		type TreeLayoutConfig
	} from '#lib/utils/treeLayout.js';
	import { personBadgeNames } from '#lib/utils/privacy.js';
	import OffscreenIndicator from './OffscreenIndicator.svelte';

	const LAYOUTS: Record<LayoutMode, TreeLayoutConfig> = {
		compact: {
			cardWidth: 132,
			cardHeight: 70,
			horizontalGap: 14,
			verticalGap: 44,
			spouseGap: 10,
			spouseCardScale: 0.92,
			cousinSeparation: 1.05
		},
		standard: {
			cardWidth: 152,
			cardHeight: 78,
			horizontalGap: 22,
			verticalGap: 52,
			spouseGap: 14,
			spouseCardScale: 0.92,
			cousinSeparation: 1.05
		},
		wide: {
			cardWidth: 172,
			cardHeight: 84,
			horizontalGap: 36,
			verticalGap: 60,
			spouseGap: 18,
			spouseCardScale: 0.92,
			cousinSeparation: 1.05
		}
	};

	const SCALE_EXTENT: ScaleExtent = [0.1, 4];
	const HIT_RADIUS = 14;
	const PLUS_TAB_RADIUS = 11;

	interface Props {
		data: FamilyTree;
		layout?: LayoutMode;
		selectedPersonId?: string | null;
		canEdit?: boolean;
		onPersonClick?: (personId: string) => void;
		onViewPerson?: (personId: string) => void;
		onOpenAddMenu?: (person: TreeTargetPerson) => void;
	}

	let {
		data,
		layout = 'standard',
		selectedPersonId = null,
		canEdit = false,
		onPersonClick,
		onViewPerson,
		onOpenAddMenu
	}: Props = $props();

	const canActivatePerson = $derived(Boolean(onPersonClick));

	let container: HTMLDivElement = $state()!;
	let svg: d3.Selection<SVGSVGElement, unknown, null, undefined>;
	let g: d3.Selection<SVGGElement, unknown, null, undefined>;
	let linkLayer: d3.Selection<SVGGElement, unknown, null, undefined>;
	let nodeLayer: d3.Selection<SVGGElement, unknown, null, undefined>;
	let contentScale = 1;
	let zoom: d3.ZoomBehavior<SVGSVGElement, unknown>;
	let zoomTarget: d3.ZoomTransform | null = null;

	let placedNodes: PlacedTreeNode[] = [];
	let nodeMap: Map<string, PlacedTreeNode> = new Map();
	let targetMap: Map<string, TreeTargetPerson> = new Map();
	let treeBounds: { x: number; y: number; width: number; height: number } | null = null;
	let collapsedAncestors: Set<string> = new Set();
	let collapsedDescendants: Set<string> = new Set();
	let lastRootId: string | null = null;
	let lastLayout: LayoutMode | null = null;

	let offscreen = $state.raw<{ left: number[]; right: number[] }>({ left: [], right: [] });

	function toTargetPerson(node: TreeNode): TreeTargetPerson {
		return {
			id: node.id,
			given_name: node.given_name,
			surname: node.surname,
			name: formatPersonName(node),
			gender: node.gender,
			birth_date: node.birth_date,
			death_date: node.death_date,
			child_family_id: node.child_family_id,
			has_father: Boolean(node.has_father || node.father),
			has_mother: Boolean(node.has_mother || node.mother),
			spouses: node.spouses,
			living: node.living,
			private: node.private,
			redacted: node.redacted
		};
	}

	function spouseToTargetPerson(sc: PlacedSpouseCard): TreeTargetPerson {
		let given = sc.spouse.given_name ?? '';
		let surname = sc.spouse.surname ?? '';
		if (sc.spouse.given_name === undefined && sc.spouse.surname === undefined) {
			const parts = (sc.spouse.name || '').trim().split(/\s+/);
			surname = parts.length > 1 ? parts[parts.length - 1] : '';
			given = parts.length > 1 ? parts.slice(0, -1).join(' ') : parts[0] || '';
		}
		return {
			id: sc.spouse.id,
			given_name: given,
			surname,
			name: sc.spouse.name || 'Unknown',
			gender: sc.spouse.gender,
			child_family_id: sc.spouse.child_family_id,
			has_father: Boolean(sc.spouse.has_father),
			has_mother: Boolean(sc.spouse.has_mother),
			spouses: [
				{
					id: sc.partnerId,
					family_id: sc.spouse.family_id,
					name: formatPersonName(sc.partnerNode.data),
					marriage_date: sc.spouse.marriage_date
				}
			],
			preselected_family_id: sc.spouse.family_id,
			needs_spouses_lookup: true,
			living: sc.spouse.living,
			private: sc.spouse.private,
			redacted: sc.spouse.redacted
		};
	}

	function renderChart() {
		if (!container || !data?.root) return;

		const preserveTransform =
			svg &&
			lastRootId === data.root.id &&
			lastLayout === layout &&
			contentScale === getFontScale();
		const savedTransform = preserveTransform ? d3.zoomTransform(svg.node()!) : null;

		if (lastRootId !== data.root.id) {
			collapsedAncestors = new Set();
			collapsedDescendants = new Set();
		}
		lastRootId = data.root.id;
		lastLayout = layout;

		d3.select(container).selectAll('*').remove();

		const [width, height] = viewportSize();
		zoomTarget = null;

		svg = d3
			.select(container)
			.append('svg')
			.attr('width', '100%')
			.attr('height', '100%')
			.attr('viewBox', `0 0 ${width} ${height}`);

		g = svg.append('g');
		contentScale = getFontScale();
		const content = g
			.append('g')
			.attr('class', 'chart-content')
			.attr('transform', `scale(${contentScale})`);
		linkLayer = content.append('g').attr('class', 'links');
		nodeLayer = content.append('g').attr('class', 'nodes');

		zoom = d3
			.zoom<SVGSVGElement, unknown>()
			.scaleExtent(SCALE_EXTENT)
			.on('zoom', (event) => {
				g.attr('transform', event.transform);
				if (event.sourceEvent) zoomTarget = null;
				updateOffscreen(event.transform);
			});

		svg.call(zoom);
		touchScrollsPage(svg.node()!);

		const config = LAYOUTS[layout];
		const { cardWidth, cardHeight } = config;
		const laidOut = layoutFamilyTree(data, config, collapsedAncestors, collapsedDescendants);
		treeBounds = {
			x: laidOut.bounds.x,
			y: laidOut.bounds.y,
			width: laidOut.bounds.width,
			height: laidOut.bounds.height + PLUS_TAB_RADIUS * 2
		};

		placedNodes = laidOut.nodes;
		nodeMap = new Map();
		targetMap = new Map();
		for (const n of laidOut.nodes) {
			nodeMap.set(n.id, n);
			targetMap.set(n.id, toTargetPerson(n.data));
		}
		for (const s of laidOut.spouses) {
			targetMap.set(s.id, spouseToTargetPerson(s));
		}

		const elbowPath = d3
			.line<{ x: number; y: number }>()
			.x((d) => d.x)
			.y((d) => d.y);

		// Draw couple connectors
		linkLayer
			.selectAll('.couple-link')
			.data(laidOut.coupleLinks)
			.enter()
			.append('path')
			.attr('class', 'couple-link')
			.attr('fill', 'none')
			.attr('stroke', '#94a3b8')
			.attr('stroke-width', 2)
			.attr('stroke-dasharray', (d: CoupleConnector) => (d.dashed ? '4,2' : null))
			.attr('d', (d: CoupleConnector) =>
				elbowPath(
					d.points ?? [
						{ x: d.x1, y: d.y1 },
						{ x: d.x2, y: d.y2 }
					]
				)
			);

		// Draw parent-child elbow links
		linkLayer
			.selectAll('.link')
			.data(laidOut.childLinks)
			.enter()
			.append('path')
			.attr('class', 'link')
			.attr('data-child-id', (d: ParentChildConnector) => d.childId)
			.attr('fill', 'none')
			.attr('stroke', '#94a3b8')
			.attr('stroke-width', 2)
			.attr('d', (d: ParentChildConnector) => elbowPath(d.points));

		// Create person node groups
		const nodeGroups = nodeLayer
			.selectAll<SVGGElement, PlacedTreeNode>('.node')
			.data(laidOut.nodes)
			.enter()
			.append('g')
			.attr('class', 'node')
			.attr('data-person-id', (d) => d.id)
			.attr('data-role', (d) => d.role)
			.attr('transform', (d) => `translate(${d.x},${d.y})`)
			.style('cursor', () => (canActivatePerson ? 'pointer' : null))
			.on('click', (_event, d) => {
				if (onPersonClick && d.id) {
					onPersonClick(d.id);
				}
			});

		renderPersonCards(nodeGroups, cardWidth, cardHeight);
		renderSpouseCards(laidOut.spouses);

		if (savedTransform) {
			svg.call(zoom.transform, savedTransform);
		} else {
			const fit = fitToContent();
			if (fit) svg.call(zoom.transform, fit);
		}
	}

	function borderColor(gender?: string, isSelected = false): string {
		if (isSelected) return '#f59e0b';
		if (gender === 'male') return '#0891b2'; // MyHeritage teal/cyan for male
		if (gender === 'female') return '#ec4899'; // MyHeritage rose/pink for female
		return '#64748b';
	}

	function fillColor(gender?: string, isFocus = false): string {
		if (isFocus) return '#ffffff';
		if (gender === 'male') return '#f0fdfa';
		if (gender === 'female') return '#fdf2f8';
		return '#f8fafc';
	}

	function renderPersonCards(
		nodeGroups: d3.Selection<SVGGElement, PlacedTreeNode, SVGGElement, unknown>,
		cardWidth: number,
		cardHeight: number
	) {
		const cardTriggers = nodeGroups.append('g').attr('class', 'node-card-trigger');
		if (canActivatePerson) {
			cardTriggers
				.attr('role', 'button')
				.attr('tabindex', 0)
				.attr('aria-label', (d) => `Center tree on ${formatPersonName(d.data)}`)
				.on('keydown', (event: KeyboardEvent, d) => {
					if (event.key !== 'Enter' && event.key !== ' ') return;
					event.preventDefault();
					event.stopPropagation();
					if (onPersonClick && d.id) {
						onPersonClick(d.id);
					}
				});
		}

		// Card background
		cardTriggers
			.append('rect')
			.attr('class', 'node-card')
			.attr('x', -cardWidth / 2)
			.attr('y', -cardHeight / 2)
			.attr('width', cardWidth)
			.attr('height', cardHeight)
			.attr('rx', 8)
			.attr('fill', (d) => fillColor(d.data.gender, d.role === 'focus'))
			.attr('stroke', (d) => borderColor(d.data.gender, d.id === selectedPersonId))
			.attr('stroke-width', (d) => (d.id === selectedPersonId || d.role === 'focus' ? 3 : 2));

		// Selection ring
		cardTriggers
			.filter((d) => d.id === selectedPersonId)
			.insert('rect', '.node-card')
			.attr('class', 'selection-ring')
			.attr('x', -cardWidth / 2 - 4)
			.attr('y', -cardHeight / 2 - 4)
			.attr('width', cardWidth + 8)
			.attr('height', cardHeight + 8)
			.attr('rx', 12)
			.attr('fill', 'none')
			.attr('stroke', '#f59e0b')
			.attr('stroke-width', 2)
			.attr('stroke-dasharray', '4,2');

		nodeGroups.append('title').text((d) => cardTitle(d.data));
		appendPrivacyMarkers(nodeGroups, (d) => d.data, cardWidth, cardHeight);
		appendCardPhotos(nodeGroups, (d) => d.data, cardWidth);

		// Given name
		nodeGroups
			.append('text')
			.attr('class', 'given-name')
			.attr('x', CARD_TEXT_X)
			.attr('y', -13)
			.attr('text-anchor', 'middle')
			.attr('font-size', '13px')
			.attr('font-weight', '600')
			.attr('fill', '#1e293b')
			.attr('pointer-events', 'none')
			.text((d) => nameLines(d.data)[0])
			.each(function () {
				fitText(this, cardTextWidth(cardWidth));
			});

		// Surname
		nodeGroups
			.append('text')
			.attr('class', 'surname')
			.attr('x', CARD_TEXT_X)
			.attr('y', 3)
			.attr('text-anchor', 'middle')
			.attr('font-size', '13px')
			.attr('font-weight', '500')
			.attr('fill', '#334155')
			.attr('pointer-events', 'none')
			.text((d) => nameLines(d.data)[1])
			.each(function () {
				fitText(this, cardTextWidth(cardWidth));
			});

		// Birth-death dates
		nodeGroups
			.append('text')
			.attr('class', 'dates')
			.attr('x', CARD_TEXT_X)
			.attr('y', 19)
			.attr('text-anchor', 'middle')
			.attr('font-size', '11px')
			.attr('fill', '#475569')
			.attr('pointer-events', 'none')
			.text((d) => {
				const birth = d.data.birth_date?.year;
				const death = d.data.death_date?.year;
				if (!birth && !death) return '';
				if (birth && !death) return `b. ${formatYear(birth)}`;
				if (!birth && death) return `d. ${formatYear(death)}`;
				return `${formatYear(birth!)} - ${formatYear(death!)}`;
			});

		// Bottom-right detail/edit icon button (MyHeritage pencil/profile icon)
		const detailButtons = nodeGroups
			.append('g')
			.attr('class', 'card-detail-btn')
			.attr('transform', `translate(${cardWidth / 2 - 14}, ${cardHeight / 2 - 14})`)
			.attr('role', 'button')
			.attr('tabindex', 0)
			.attr('aria-label', (d) => `View ${formatPersonName(d.data)}`)
			.style('cursor', 'pointer')
			.on('click', (event, d) => {
				event.stopPropagation();
				onViewPerson?.(d.id);
			})
			.on('keydown', (event: KeyboardEvent, d) => {
				if (event.key !== 'Enter' && event.key !== ' ') return;
				event.preventDefault();
				event.stopPropagation();
				onViewPerson?.(d.id);
			});

		detailButtons
			.append('circle')
			.attr('r', HIT_RADIUS)
			.attr('fill', 'transparent');

		detailButtons
			.append('circle')
			.attr('class', 'detail-focus-ring')
			.attr('r', PLUS_TAB_RADIUS)
			.attr('fill', 'none');

		detailButtons
			.append('path')
			.attr('d', 'M12 20h9M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z')
			.attr('transform', 'translate(-6, -6) scale(0.5)')
			.attr('fill', 'none')
			.attr('stroke', '#475569')
			.attr('stroke-width', 2)
			.attr('stroke-linecap', 'round')
			.attr('stroke-linejoin', 'round');

		// Bottom-center protruding '+' tab (MyHeritage Add Relative trigger) for editors on non-redacted cards
		if (canEdit) {
			const editableNodes = nodeGroups.filter((d) => !d.data.redacted);
			appendAddRelativeTab(
				editableNodes,
				cardHeight,
				(d) => formatPersonName(d.data),
				(d) => toTargetPerson(d.data)
			);
		}
	}

	function appendAddRelativeTab<D>(
		selection: d3.Selection<SVGGElement, D, SVGGElement, unknown>,
		cardHeight: number,
		getName: (d: D) => string,
		getTarget: (d: D) => TreeTargetPerson
	) {
		const plusTabs = selection
			.append('g')
			.attr('class', 'add-relative-tab')
			.attr('data-testid', 'add-relative-tab')
			.attr('transform', `translate(0, ${cardHeight / 2 + 2})`)
			.attr('role', 'button')
			.attr('tabindex', 0)
			.attr('aria-label', (d) => `Add relative to ${getName(d)}`)
			.style('cursor', 'pointer')
			.on('click', (event, d) => {
				event.stopPropagation();
				onOpenAddMenu?.(getTarget(d));
			})
			.on('keydown', (event: KeyboardEvent, d) => {
				if (event.key !== 'Enter' && event.key !== ' ') return;
				event.preventDefault();
				event.stopPropagation();
				onOpenAddMenu?.(getTarget(d));
			});

		// Invisible touch hit circle >= 14px radius per CONVENTIONS.md
		plusTabs
			.append('circle')
			.attr('class', 'plus-hit-area')
			.attr('r', HIT_RADIUS)
			.attr('fill', 'transparent');

		// Focus ring
		plusTabs
			.append('circle')
			.attr('class', 'plus-focus-ring')
			.attr('r', HIT_RADIUS)
			.attr('fill', 'none');

		// Protruding tab pill background
		plusTabs
			.append('circle')
			.attr('class', 'plus-tab-bg')
			.attr('r', PLUS_TAB_RADIUS)
			.attr('fill', '#ffffff')
			.attr('stroke', '#64748b')
			.attr('stroke-width', 1.5);

		// '+' glyph
		plusTabs
			.append('text')
			.attr('class', 'plus-tab-label')
			.attr('aria-hidden', 'true')
			.attr('text-anchor', 'middle')
			.attr('dominant-baseline', 'central')
			.attr('font-size', '14px')
			.attr('font-weight', '700')
			.attr('fill', '#1e293b')
			.attr('pointer-events', 'none')
			.text('+');
	}

	function renderSpouseCards(spouses: PlacedSpouseCard[]) {
		spouses.forEach((sc) => {
			const { spouse, x: spouseX, y: spouseY, width: spouseCardWidth, height: spouseCardHeight } = sc;
			const spouseLabel = spouse.name || 'Unknown';
			const spouseGroup = nodeLayer
				.append('g')
				.datum(sc)
				.attr('class', 'spouse-group')
				.attr('data-person-id', spouse.id)
				.attr('transform', `translate(${spouseX},${spouseY})`)
				.style('cursor', () => (canActivatePerson ? 'pointer' : null))
				.on('click', () => {
					if (onPersonClick && spouse.id) {
						onPersonClick(spouse.id);
					}
				});

			const cardTrigger = spouseGroup
				.append('g')
				.datum(sc)
				.attr('class', 'spouse-card-trigger');
			if (canActivatePerson) {
				cardTrigger
					.attr('role', 'button')
					.attr('tabindex', 0)
					.attr('aria-label', `Center tree on ${spouseLabel}`)
					.on('keydown', (event: KeyboardEvent) => {
						if (event.key !== 'Enter' && event.key !== ' ') return;
						event.preventDefault();
						event.stopPropagation();
						if (onPersonClick && spouse.id) {
							onPersonClick(spouse.id);
						}
					});
			}

			cardTrigger
				.append('rect')
				.attr('class', 'spouse-card')
				.attr('x', -spouseCardWidth / 2)
				.attr('y', -spouseCardHeight / 2)
				.attr('width', spouseCardWidth)
				.attr('height', spouseCardHeight)
				.attr('rx', 6)
				.attr('fill', '#f8fafc')
				.attr('stroke', spouse.id === selectedPersonId ? '#f59e0b' : '#64748b')
				.attr('stroke-width', spouse.id === selectedPersonId ? 3 : 1.5);

			if (spouse.id === selectedPersonId) {
				cardTrigger
					.insert('rect', '.spouse-card')
					.attr('class', 'selection-ring')
					.attr('x', -spouseCardWidth / 2 - 3)
					.attr('y', -spouseCardHeight / 2 - 3)
					.attr('width', spouseCardWidth + 6)
					.attr('height', spouseCardHeight + 6)
					.attr('rx', 9)
					.attr('fill', 'none')
					.attr('stroke', '#f59e0b')
					.attr('stroke-width', 2)
					.attr('stroke-dasharray', '4,2');
			}

			spouseGroup
				.append('title')
				.text([spouseLabel, ...personBadgeNames(spouse)].join(', '));
			appendPrivacyMarkers(spouseGroup, (d) => d.spouse, spouseCardWidth, spouseCardHeight);
			appendCardPhotos(spouseGroup, (d) => d.spouse, spouseCardWidth);

			const nameText1 = spouseGroup
				.append('text')
				.attr('x', CARD_TEXT_X)
				.attr('y', -11)
				.attr('text-anchor', 'middle')
				.attr('font-size', '11px')
				.attr('font-weight', '600')
				.attr('fill', '#1e293b')
				.attr('pointer-events', 'none');

			const nameText2 = spouseGroup
				.append('text')
				.attr('x', CARD_TEXT_X)
				.attr('y', 2)
				.attr('text-anchor', 'middle')
				.attr('font-size', '11px')
				.attr('font-weight', '600')
				.attr('fill', '#1e293b')
				.attr('pointer-events', 'none');

			const [nameLine1, nameLine2] = wrapLabel(
				spouseLabel,
				cardTextWidth(spouseCardWidth),
				measureWith(nameText1.node()!)
			);
			nameText1.text(nameLine1);
			nameText2.text(nameLine2);

			spouseGroup
				.append('text')
				.attr('x', CARD_TEXT_X)
				.attr('y', 16)
				.attr('text-anchor', 'middle')
				.attr('font-size', '11px')
				.attr('fill', '#475569')
				.attr('pointer-events', 'none')
				.text(
					spouse.marriage_date
						? `m. ${spouse.marriage_date.year != null ? formatYear(spouse.marriage_date.year) : formatGenDate(spouse.marriage_date)}`
						: ''
				);

			// Detail button on spouse card
			const detailBtn = spouseGroup
				.append('g')
				.attr('class', 'card-detail-btn')
				.attr('transform', `translate(${spouseCardWidth / 2 - 12}, ${spouseCardHeight / 2 - 12})`)
				.attr('role', 'button')
				.attr('tabindex', 0)
				.attr('aria-label', `View ${spouse.name || 'Unknown'}`)
				.style('cursor', 'pointer')
				.on('click', (event) => {
					event.stopPropagation();
					onViewPerson?.(spouse.id);
				})
				.on('keydown', (event: KeyboardEvent) => {
					if (event.key !== 'Enter' && event.key !== ' ') return;
					event.preventDefault();
					event.stopPropagation();
					onViewPerson?.(spouse.id);
				});

			detailBtn.append('circle').attr('r', HIT_RADIUS).attr('fill', 'transparent');
			detailBtn
				.append('circle')
				.attr('class', 'detail-focus-ring')
				.attr('r', PLUS_TAB_RADIUS)
				.attr('fill', 'none');
			detailBtn
				.append('path')
				.attr('d', 'M12 20h9M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z')
				.attr('transform', 'translate(-5, -5) scale(0.45)')
				.attr('fill', 'none')
				.attr('stroke', '#475569')
				.attr('stroke-width', 2)
				.attr('stroke-linecap', 'round')
				.attr('stroke-linejoin', 'round');

			if (canEdit && !spouse.redacted) {
				appendAddRelativeTab(
					spouseGroup as unknown as d3.Selection<SVGGElement, PlacedSpouseCard, SVGGElement, unknown>,
					spouseCardHeight,
					(d) => d.spouse.name || 'Unknown',
					(d) => spouseToTargetPerson(d)
				);
			}
		});
	}

	function viewportSize(): [number, number] {
		const { width, height } = container.getBoundingClientRect();
		return [width || 800, height || 600];
	}

	function updateViewBox() {
		if (!svg) return;
		const [width, height] = viewportSize();
		svg.attr('viewBox', `0 0 ${width} ${height}`);
	}

	function fitToContent(): d3.ZoomTransform | null {
		if (!treeBounds || placedNodes.length === 0) return null;
		const [width, height] = viewportSize();
		const focusNode = placedNodes.find((n) => n.role === 'focus') ?? placedNodes[0];
		const focus = { x: focusNode.x * contentScale, y: focusNode.y * contentScale };
		return fitTransform(scaleBounds(treeBounds, contentScale), width, height, SCALE_EXTENT, focus);
	}

	function updateOffscreen(t: d3.ZoomTransform) {
		if (!container) return;
		const nearby = placedNodes
			.filter((d) => Math.abs(d.generationOffset) <= 1 && d.role !== 'focus')
			.map((d) => d.x * contentScale);
		const [width] = viewportSize();
		offscreen = offscreenX(nearby, (LAYOUTS[layout].cardWidth / 2) * contentScale, t, width);
	}

	function panToOffscreen(side: 'left' | 'right') {
		const x = offscreen[side][0];
		if (x === undefined || !svg) return;
		const [width] = viewportSize();
		animateZoomTo(centreOnX(zoomTarget ?? d3.zoomTransform(svg.node()!), x, width));
	}

	function animateZoomTo(target: d3.ZoomTransform) {
		zoomTarget = target;
		svg
			.transition()
			.duration(motionDuration(300))
			.call(zoom.transform, target)
			.on('end interrupt cancel', () => {
				if (zoomTarget === target) zoomTarget = null;
			});
	}

	function zoomBy(factor: number) {
		if (!svg || !zoom) return;
		const [width, height] = viewportSize();
		const from = zoomTarget ?? d3.zoomTransform(svg.node()!);
		animateZoomTo(scaleAbout(from, factor, [width / 2, height / 2], SCALE_EXTENT));
	}

	export function zoomIn() {
		zoomBy(1.2);
	}

	export function zoomOut() {
		zoomBy(0.8);
	}

	export function resetZoom() {
		if (!svg || !zoom) return;
		const fit = fitToContent();
		if (fit) animateZoomTo(fit);
	}

	export function getTargetPerson(personId: string): TreeTargetPerson | null {
		return targetMap.get(personId) ?? null;
	}

	export function getFatherId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		return node?.data.father?.id ?? node?.data.mother?.id ?? null;
	}

	export function getMotherId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		return node?.data.mother?.id ?? null;
	}

	export function getFirstChildId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		const children = node?.data.children;
		return children && children.length > 0 ? children[0].id : null;
	}

	export function getNextSiblingId(): string | null {
		if (!selectedPersonId) return null;
		const current = nodeMap.get(selectedPersonId);
		if (!current) return null;
		const sameRow = placedNodes
			.filter((n) => n.generationOffset === current.generationOffset)
			.sort((a, b) => a.x - b.x);
		const idx = sameRow.findIndex((n) => n.id === selectedPersonId);
		return idx >= 0 && idx < sameRow.length - 1 ? sameRow[idx + 1].id : null;
	}

	export function getPrevSiblingId(): string | null {
		if (!selectedPersonId) return null;
		const current = nodeMap.get(selectedPersonId);
		if (!current) return null;
		const sameRow = placedNodes
			.filter((n) => n.generationOffset === current.generationOffset)
			.sort((a, b) => a.x - b.x);
		const idx = sameRow.findIndex((n) => n.id === selectedPersonId);
		return idx > 0 ? sameRow[idx - 1].id : null;
	}

	export function getRootId(): string | null {
		return data?.root?.id ?? null;
	}

	function updateSelectionHighlight() {
		if (!g) return;
		const config = LAYOUTS[layout];
		const { cardWidth, cardHeight } = config;

		g.selectAll<SVGRectElement, PlacedTreeNode>('.node-card')
			.attr('stroke', (d) => borderColor(d.data.gender, d.id === selectedPersonId))
			.attr('stroke-width', (d) => (d.id === selectedPersonId || d.role === 'focus' ? 3 : 2));

		g.selectAll('.selection-ring').remove();

		const selectedNode = g
			.selectAll<SVGGElement, PlacedTreeNode>('.node .node-card-trigger')
			.filter((d) => d.id === selectedPersonId);

		selectedNode
			.insert('rect', '.node-card')
			.attr('class', 'selection-ring')
			.attr('x', -cardWidth / 2 - 4)
			.attr('y', -cardHeight / 2 - 4)
			.attr('width', cardWidth + 8)
			.attr('height', cardHeight + 8)
			.attr('rx', 12)
			.attr('fill', 'none')
			.attr('stroke', '#f59e0b')
			.attr('stroke-width', 2)
			.attr('stroke-dasharray', '4,2');
	}

	onMount(() => {
		renderChart();
		return observeChartResize(container, renderChart, updateViewBox);
	});

	$effect(() => {
		if (data && layout && getFontScale() && canEdit !== undefined) {
			renderChart();
		}
	});

	$effect(() => {
		if (selectedPersonId !== undefined && g) {
			updateSelectionHighlight();
		}
	});
</script>

<div class="chart-frame">
	<div
		class="tree-chart"
		bind:this={container}
		role="application"
		aria-label="Family tree chart. Keys: {describeContextKeys('tree')}."
		tabindex="0"
	></div>
	<OffscreenIndicator
		left={offscreen.left.length}
		right={offscreen.right.length}
		noun={['relative', 'relatives']}
		onPan={panToOffscreen}
		focusFallback={container}
	/>
</div>

<style>
	.chart-frame {
		position: relative;
		width: 100%;
		height: 100%;
	}

	.tree-chart {
		width: 100%;
		height: 100%;
		min-height: 240px;
		contain: size;
		background: #fafafa;
		border-radius: 8px;
		overflow: hidden;
	}

	.tree-chart:focus {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	:global(.tree-chart .node:hover rect.node-card),
	:global(.tree-chart .spouse-group:hover rect.spouse-card) {
		filter: brightness(0.96);
	}

	:global(.tree-chart .add-relative-tab:hover circle.plus-tab-bg) {
		fill: #e2e8f0;
		stroke: #334155;
	}

	:global(.tree-chart .add-relative-tab:focus),
	:global(.tree-chart .card-detail-btn:focus),
	:global(.tree-chart .node-card-trigger:focus),
	:global(.tree-chart .spouse-card-trigger:focus) {
		outline: none;
	}

	:global(.tree-chart .add-relative-tab:focus-visible circle.plus-focus-ring),
	:global(.tree-chart .card-detail-btn:focus-visible circle.detail-focus-ring),
	:global(.tree-chart .node-card-trigger:focus-visible rect.node-card),
	:global(.tree-chart .spouse-card-trigger:focus-visible rect.spouse-card) {
		stroke: var(--color-focus-ring);
		stroke-width: 2.5px;
	}

	@media (forced-colors: active) {
		:global(.tree-chart .selection-ring),
		:global(.tree-chart .add-relative-tab:focus-visible circle.plus-focus-ring),
		:global(.tree-chart .card-detail-btn:focus-visible circle.detail-focus-ring),
		:global(.tree-chart .node-card-trigger:focus-visible rect.node-card),
		:global(.tree-chart .spouse-card-trigger:focus-visible rect.spouse-card) {
			stroke: Highlight !important;
			stroke-width: 3px !important;
		}

		:global(.tree-chart .node-card[stroke-width='3']) {
			stroke: Highlight !important;
		}
	}
</style>
