<script lang="ts">
	import * as d3 from 'd3';
	import { onMount } from 'svelte';
	import { formatGenDate, formatPersonName, formatYear, type DescendancyNode } from '#lib/api/client.js';
	import { describeContextKeys } from '#lib/keyboard/shortcuts.js';
	import { getFontScale } from '#lib/stores/accessibilitySettings.svelte.js';
	import {
		appendCardPhotos,
		appendPrivacyMarkers,
		CARD_TEXT_INSET,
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
		layoutDescendancy,
		type ChildLink,
		type DescendancyLayoutConfig,
		type SpouseCard
	} from '#lib/utils/descendancyLayout.js';
	import { personBadgeNames } from '#lib/utils/privacy.js';
	import OffscreenIndicator from './OffscreenIndicator.svelte';

	export type LayoutMode = 'compact' | 'standard' | 'wide';

	const LAYOUTS: Record<LayoutMode, DescendancyLayoutConfig> = {
		compact: {
			cardWidth: 120,
			cardHeight: 65,
			horizontalGap: 8,
			verticalGap: 25,
			spouseGap: 8,
			spouseCardScale: 0.9
		},
		standard: {
			cardWidth: 140,
			cardHeight: 75,
			horizontalGap: 20,
			verticalGap: 40,
			spouseGap: 12,
			spouseCardScale: 0.9
		},
		wide: {
			cardWidth: 160,
			cardHeight: 80,
			horizontalGap: 40,
			verticalGap: 50,
			spouseGap: 16,
			spouseCardScale: 0.9
		}
	};

	const SCALE_EXTENT: ScaleExtent = [0.1, 4];

	interface Props {
		data: DescendancyNode;
		layout?: LayoutMode;
		selectedPersonId?: string | null;
		onPersonClick?: (personId: string) => void;
		onSelectionChange?: (personId: string | null) => void;
	}

	let {
		data,
		layout = 'standard',
		selectedPersonId = null,
		onPersonClick,
		onSelectionChange
	}: Props = $props();

	let container: HTMLDivElement;
	let svg: d3.Selection<SVGSVGElement, unknown, null, undefined>;
	let g: d3.Selection<SVGGElement, unknown, null, undefined>;
	// Links (spouse connectors included) sit in a layer below the cards (#1025)
	let linkLayer: d3.Selection<SVGGElement, unknown, null, undefined>;
	let nodeLayer: d3.Selection<SVGGElement, unknown, null, undefined>;
	// Chart units per layout unit: the Accessibility font-size scale (#1103)
	let contentScale = 1;
	let zoom: d3.ZoomBehavior<SVGSVGElement, unknown>;
	// Where the running animated zoom is heading, so quick +/- clicks chain
	let zoomTarget: d3.ZoomTransform | null = null;

	// Map of person ID to their node data for navigation
	let nodeMap: Map<string, d3.HierarchyPointNode<DescendancyNode>> = new Map();
	// Store the tree data for navigation
	let treeNodes: d3.HierarchyPointNode<DescendancyNode>[] = [];
	// Extent of every card, for fitting the view
	let treeBounds: { x: number; y: number; width: number; height: number } | null = null;
	// Children lying off either side of the view (chart-unit x, nearest first)
	let offscreen = $state.raw<{ left: number[]; right: number[] }>({ left: [], right: [] });

	function renderChart() {
		if (!container || !data) return;

		// Clear existing content
		d3.select(container).selectAll('*').remove();

		const [width, height] = viewportSize();
		zoomTarget = null;

		// Create SVG
		svg = d3
			.select(container)
			.append('svg')
			.attr('width', '100%')
			.attr('height', '100%')
			.attr('viewBox', `0 0 ${width} ${height}`);

		// Create group for zoomable content, drawn at the font-size scale
		g = svg.append('g');
		contentScale = getFontScale();
		const content = g.append('g').attr('class', 'chart-content').attr('transform', `scale(${contentScale})`);
		linkLayer = content.append('g').attr('class', 'links');
		nodeLayer = content.append('g').attr('class', 'nodes');

		// Setup zoom behavior
		zoom = d3
			.zoom<SVGSVGElement, unknown>()
			.scaleExtent(SCALE_EXTENT)
			.on('zoom', (event) => {
				g.attr('transform', event.transform);
				// A wheel or drag gesture replaces any pending button zoom
				if (event.sourceEvent) zoomTarget = null;
				updateOffscreen(event.transform);
			});

		svg.call(zoom);
		touchScrollsPage(svg.node()!);

		const config = LAYOUTS[layout];
		const { cardWidth, cardHeight } = config;
		const { nodes, links, spouses, bounds } = layoutDescendancy(data, config);
		treeBounds = bounds;

		// Store nodes for navigation and build the nodeMap
		treeNodes = nodes;
		nodeMap = new Map();
		nodes.forEach((node) => {
			if (node.data.id) {
				nodeMap.set(node.data.id, node);
			}
		});

		// Draw links from each couple (or lone parent) down to their children
		const linkPath = d3
			.line<{ x: number; y: number }>()
			.x((d) => d.x)
			.y((d) => d.y);
		linkLayer.selectAll('.link')
			.data(links)
			.enter()
			.append('path')
			.attr('class', 'link')
			.attr('data-child-id', (d) => d.child.data.id)
			.attr('data-spouse-id', (d) => d.spouse?.id ?? null)
			.attr('fill', 'none')
			.attr('stroke', '#94a3b8')
			.attr('stroke-width', 2)
			.attr('d', (d: ChildLink) => linkPath(d.points));

		// Create node groups
		const nodeGroups = nodeLayer
			.selectAll('.node')
			.data(nodes)
			.enter()
			.append('g')
			.attr('class', 'node')
			.attr('transform', (d) => `translate(${d.x},${d.y})`)
			.style('cursor', 'pointer')
			.on('click', (_event, d) => {
				if (onPersonClick && d.data.id) {
					onPersonClick(d.data.id);
				}
			});

		// Render main person card
		renderPersonCard(nodeGroups, cardWidth, cardHeight);

		renderSpouseCards(spouses);

		// Initial zoom to fit
		const fit = fitToContent();
		if (fit) svg.call(zoom.transform, fit);
	}

	function viewportSize(): [number, number] {
		// Fractional size: a rounded viewBox would scale the chart slightly below 1:1
		const { width, height } = container.getBoundingClientRect();
		return [width || 800, height || 600];
	}

	// Keep one SVG unit per pixel when only the height changes, preserving zoom and pan
	function updateViewBox() {
		if (!svg) return;
		const [width, height] = viewportSize();
		svg.attr('viewBox', `0 0 ${width} ${height}`);
	}

	// The transform that fits the drawn tree, keeping the root in view
	function fitToContent(): d3.ZoomTransform | null {
		if (!treeBounds || treeNodes.length === 0) return null;
		const [width, height] = viewportSize();
		const root = { x: treeNodes[0].x * contentScale, y: treeNodes[0].y * contentScale };
		return fitTransform(scaleBounds(treeBounds, contentScale), width, height, SCALE_EXTENT, root);
	}

	function updateOffscreen(t: d3.ZoomTransform) {
		if (!container) return;
		const children = treeNodes.filter((d) => d.depth === 1).map((d) => d.x * contentScale);
		const [width] = viewportSize();
		offscreen = offscreenX(children, (LAYOUTS[layout].cardWidth / 2) * contentScale, t, width);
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
			// A touch on the chart stops the animation (interrupt, or cancel before its first frame); a newer step's target stays
			.on('end interrupt cancel', () => {
				if (zoomTarget === target) zoomTarget = null;
			});
	}

	function renderPersonCard(
		nodeGroups: d3.Selection<
			SVGGElement,
			d3.HierarchyPointNode<DescendancyNode>,
			SVGGElement,
			unknown
		>,
		cardWidth: number,
		cardHeight: number
	) {
		// Node card background
		nodeGroups
			.append('rect')
			.attr('class', 'node-card')
			.attr('x', -cardWidth / 2)
			.attr('y', -cardHeight / 2)
			.attr('width', cardWidth)
			.attr('height', cardHeight)
			.attr('rx', 8)
			.attr('fill', (d) => {
				if (d.data.gender === 'male') return '#dbeafe';
				if (d.data.gender === 'female') return '#fce7f3';
				return '#f1f5f9';
			})
			.attr('stroke', (d) => {
				if (d.data.id === selectedPersonId) return '#f59e0b'; // Amber for selected
				if (d.data.gender === 'male') return '#3b82f6';
				if (d.data.gender === 'female') return '#ec4899';
				return '#64748b';
			})
			.attr('stroke-width', (d) => (d.data.id === selectedPersonId ? 3 : 2));

		// Add selection ring for better visibility
		nodeGroups
			.filter((d) => d.data.id === selectedPersonId)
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

		// Full name on hover, since the lines below may be truncated, with the
		// privacy marks the card carries
		nodeGroups
			.append('title')
			.text((d) => cardTitle(d.data));
		appendPrivacyMarkers(nodeGroups, (d) => d.data, cardWidth, cardHeight);
		appendCardPhotos(nodeGroups, (d) => d.data, cardWidth);

		// Given name (first line)
		nodeGroups
			.append('text')
			.attr('y', -14)
			.attr('text-anchor', 'middle')
			.attr('font-size', '13px')
			.attr('font-weight', '600')
			.attr('fill', '#1e293b')
			.attr('x', CARD_TEXT_X)
			.text((d) => nameLines(d.data)[0])
			.each(function () {
				fitText(this, cardTextWidth(cardWidth));
			});

		// Surname (second line)
		nodeGroups
			.append('text')
			.attr('y', 2)
			.attr('text-anchor', 'middle')
			.attr('font-size', '13px')
			.attr('font-weight', '500')
			.attr('fill', '#475569')
			.attr('x', CARD_TEXT_X)
			.text((d) => nameLines(d.data)[1])
			.each(function () {
				fitText(this, cardTextWidth(cardWidth));
			});

		// Birth-death dates (third line)
		nodeGroups
			.append('text')
			.attr('y', 18)
			.attr('x', CARD_TEXT_X)
			.attr('text-anchor', 'middle')
			.attr('font-size', '11px')
			.attr('fill', '#64748b')
			.text((d) => {
				const birth = d.data.birth_date?.year;
				const death = d.data.death_date?.year;
				if (!birth && !death) return '';
				if (birth && !death) return `b. ${formatYear(birth)}`;
				if (!birth && death) return `d. ${formatYear(death)}`;
				return `${formatYear(birth!)} - ${formatYear(death!)}`;
			});
	}

	function renderSpouseCards(spouses: SpouseCard[]) {
		spouses.forEach(({ spouse, linkFromX, x: spouseX, y: spouseY, width: spouseCardWidth, height: spouseCardHeight }) => {
			// Create spouse group
			const spouseGroup = nodeLayer
				.append('g')
				.datum(spouse)
				.attr('class', 'spouse-group')
				.attr('transform', `translate(${spouseX},${spouseY})`)
				.style('cursor', 'pointer')
				.on('click', () => {
					if (onPersonClick && spouse.id) {
						onPersonClick(spouse.id);
					}
				});

			// Draw horizontal connector line from the previous card to this spouse
			linkLayer
				.append('line')
				.attr('class', 'spouse-link')
				.attr('x1', linkFromX)
				.attr('y1', spouseY)
				.attr('x2', spouseX - spouseCardWidth / 2)
				.attr('y2', spouseY)
				.attr('stroke', '#94a3b8')
				.attr('stroke-width', 2)
				.attr('stroke-dasharray', '4,2');

			// Spouse card background (neutral: the API gives no gender for spouses)
			spouseGroup
				.append('rect')
				.attr('class', 'spouse-card')
				.attr('x', -spouseCardWidth / 2)
				.attr('y', -spouseCardHeight / 2)
				.attr('width', spouseCardWidth)
				.attr('height', spouseCardHeight)
				.attr('rx', 6)
				.attr('fill', '#f1f5f9')
				.attr('stroke', spouse.id === selectedPersonId ? '#f59e0b' : '#64748b')
				.attr('stroke-width', spouse.id === selectedPersonId ? 3 : 1.5)
				.attr('opacity', 0.95);

			// Selection ring for spouse if selected
			if (spouse.id === selectedPersonId) {
				spouseGroup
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

			// Full name on hover, since the lines below may be truncated, with the
			// privacy marks the card carries
			spouseGroup
				.append('title')
				.text([spouse.name || 'Unknown', ...personBadgeNames(spouse)].join(', '));
			appendPrivacyMarkers(spouseGroup, (s) => s, spouseCardWidth, spouseCardHeight);

			// Spouse name, wrapped over two lines that fit inside the card
			const nameText1 = spouseGroup
				.append('text')
				.attr('y', -10)
				.attr('text-anchor', 'middle')
				.attr('font-size', '11px')
				.attr('font-weight', '600')
				.attr('fill', '#1e293b');

			const nameText2 = spouseGroup
				.append('text')
				.attr('y', 3)
				.attr('text-anchor', 'middle')
				.attr('font-size', '11px')
				.attr('font-weight', '600')
				.attr('fill', '#1e293b');

			const [nameLine1, nameLine2] = wrapLabel(
				spouse.name || 'Unknown',
				spouseCardWidth - 2 * CARD_TEXT_INSET,
				measureWith(nameText1.node()!)
			);
			nameText1.text(nameLine1);
			nameText2.text(nameLine2);

			// Marriage date
			spouseGroup
				.append('text')
				.attr('y', 16)
				.attr('text-anchor', 'middle')
				.attr('font-size', '11px')
				.attr('fill', '#64748b')
				.text(spouse.marriage_date
						? `m. ${spouse.marriage_date.year != null ? formatYear(spouse.marriage_date.year) : formatGenDate(spouse.marriage_date)}`
						: '');
		});

		// With several spouses, number each marriage where its children's line
		// starts, naming both partners on hover (#1099). Drawn last, over the cards
		spouses
			.filter(({ node }) => (node.data.spouses?.length ?? 0) > 1)
			.forEach(({ node, spouse, index, dropX, y }) => {
				const badge = g
					.append('g')
					.attr('class', 'marriage-badge')
					.attr('transform', `translate(${dropX},${y})`);
				badge
					.append('title')
					.text(`Marriage ${index + 1}: ${formatPersonName(node.data)} and ${spouse.name || 'Unknown'}`);
				badge.append('circle').attr('r', 8).attr('fill', '#ffffff').attr('stroke', '#94a3b8').attr('stroke-width', 1.5);
				badge
					.append('text')
					.attr('text-anchor', 'middle')
					.attr('dy', '0.35em')
					.attr('font-size', '11px')
					.attr('font-weight', '600')
					.attr('fill', '#475569')
					.text(index + 1);
			});
	}

	// Zoom control functions
	// Each step starts from a running step's target, so rapid clicks add up; with none running, from the current view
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

	// Navigation helper functions
	/**
	 * Get the first child of the currently selected person
	 */
	export function getFirstChildId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		if (!node) return null;
		const children = node.data.children;
		return children && children.length > 0 ? children[0].id : null;
	}

	/**
	 * Get the parent of the currently selected person (in the descendancy tree)
	 */
	export function getParentId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		if (!node || !node.parent) return null;
		return node.parent.data.id || null;
	}

	/**
	 * Get the root person ID (starting person of the descendancy)
	 */
	export function getRootId(): string | null {
		return data?.id || null;
	}

	/**
	 * Get the next sibling ID
	 */
	export function getNextSiblingId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		if (!node || !node.parent) return null;
		const siblings = node.parent.children || [];
		const currentIndex = siblings.findIndex((s) => s.data.id === selectedPersonId);
		if (currentIndex >= 0 && currentIndex < siblings.length - 1) {
			return siblings[currentIndex + 1].data.id || null;
		}
		return null;
	}

	/**
	 * Get the previous sibling ID
	 */
	export function getPrevSiblingId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		if (!node || !node.parent) return null;
		const siblings = node.parent.children || [];
		const currentIndex = siblings.findIndex((s) => s.data.id === selectedPersonId);
		if (currentIndex > 0) {
			return siblings[currentIndex - 1].data.id || null;
		}
		return null;
	}

	/**
	 * Get the first spouse ID of the selected person
	 */
	export function getSpouseId(): string | null {
		if (!selectedPersonId) return null;
		const node = nodeMap.get(selectedPersonId);
		if (!node) return null;
		const spouses = node.data.spouses;
		return spouses && spouses.length > 0 ? spouses[0].id : null;
	}

	/**
	 * Check if a person exists in the current descendancy view
	 */
	export function hasNode(personId: string): boolean {
		return nodeMap.has(personId);
	}

	/**
	 * Update selection highlighting without full re-render
	 */
	function updateSelectionHighlight() {
		if (!g) return;

		const config = LAYOUTS[layout];
		const cardWidth = config.cardWidth;
		const cardHeight = config.cardHeight;

		// Update existing node cards
		g.selectAll<SVGRectElement, d3.HierarchyPointNode<DescendancyNode>>('.node-card')
			.attr('stroke', (d) => {
				if (d.data.id === selectedPersonId) return '#f59e0b';
				if (d.data.gender === 'male') return '#3b82f6';
				if (d.data.gender === 'female') return '#ec4899';
				return '#64748b';
			})
			.attr('stroke-width', (d) => (d.data.id === selectedPersonId ? 3 : 2));

		// Remove old selection rings
		g.selectAll('.selection-ring').remove();

		// Add new selection ring for main nodes
		const selectedNode = g
			.selectAll<SVGGElement, d3.HierarchyPointNode<DescendancyNode>>('.node')
			.filter((d) => d.data.id === selectedPersonId);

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

		// Re-render when the width changes; a height-only change keeps the view
		return observeChartResize(container, renderChart, updateViewBox);
	});

	// Re-render when data or layout changes
	$effect(() => {
		// Reading the scale here redraws the chart when the font-size setting changes
		if (data && layout && getFontScale()) {
			renderChart();
		}
	});

	// Update selection highlighting when selectedPersonId changes (without full re-render)
	$effect(() => {
		if (selectedPersonId !== undefined && g) {
			updateSelectionHighlight();
		}
	});
</script>

<div class="chart-frame">
	<div
		class="descendancy-chart"
		bind:this={container}
		role="application"
		aria-label="Descendancy chart. Keys: {describeContextKeys('descendancy')}."
		tabindex="0"
	></div>
	<OffscreenIndicator
		left={offscreen.left.length}
		right={offscreen.right.length}
		noun={['child', 'children']}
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

	.descendancy-chart {
		width: 100%;
		height: 100%;
		min-height: 240px;
		/* Size from the page, never from the drawn SVG, or the chart could grow but not shrink */
		contain: size;
		background: #fafafa;
		border-radius: 8px;
		overflow: hidden;
	}

	.descendancy-chart:focus {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	:global(.descendancy-chart .node:hover rect.node-card) {
		filter: brightness(0.95);
	}

	:global(.descendancy-chart .spouse-group:hover rect.spouse-card) {
		filter: brightness(0.95);
	}

	/* High contrast mode support for selection indicator */
	@media (forced-colors: active) {
		:global(.descendancy-chart .selection-ring) {
			stroke: Highlight !important;
			stroke-width: 3px !important;
		}

		:global(.descendancy-chart .node-card[stroke-width="3"]) {
			stroke: Highlight !important;
		}
	}
</style>
