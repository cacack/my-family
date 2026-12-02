<script lang="ts">
	/**
	 * A map of where one person's events happened (#1030): birth, death and
	 * life events with coordinates, numbered in date order (undated last), with
	 * a numbered list below it and a "Not mapped" list of the events whose
	 * place has no coordinates. Shows nothing when no event names a place.
	 * Built from the site-wide map's projection, world outline and clustering,
	 * without its zoom and details panel.
	 */
	import * as d3 from 'd3';
	import * as topojson from 'topojson-client';
	import type { Topology, GeometryCollection as TopoGeometryCollection } from 'topojson-specification';
	import { formatGenDate, type LifeEvent, type PersonDetail } from '#lib/api/client.js';
	import InfoSection from './InfoSection.svelte';
	import { observeChartResize } from '#lib/utils/chart.js';
	import { clusterPoints, type MapCluster } from '#lib/utils/mapClusters.js';
	import { fitMapProjection } from '#lib/utils/mapProjection.js';
	import { personPlaces, placeEventText, type MappedPlace } from '#lib/utils/personPlaces.js';
	import { loadWorldAtlas } from '#lib/utils/worldAtlas.js';

	interface Props {
		person: PersonDetail;
		/** The person's life event rows, as the API lists them. */
		lifeEvents: LifeEvent[];
	}

	let { person, lifeEvents }: Props = $props();

	// Space kept between a marker's centre and the map edge
	const MIN_MARGIN = 24;
	const MAX_MARGIN = 48;
	// How far the map may zoom in past filling it with the world, so one town's events still spread out a little
	const MAX_ZOOM = 32;
	const MARKER_HEIGHT = 20;

	const places = $derived(personPlaces(person, lifeEvents));

	let container: HTMLDivElement | undefined = $state();
	// The world outline failed to load; the markers and the list still work without it
	let baseMapFailed = $state(false);
	// Loaded once and reused when the map is redrawn on resize
	let worldAtlas: Promise<Topology> | null = null;

	// Smaller than the site-wide map's mapHeight: this map sits among the person's details
	function personMapHeight(width: number): number {
		return Math.max(220, Math.min(width * 0.6, 320));
	}

	/** The numbers a marker shows, lowest first: "1, 5". */
	function markerText(items: MappedPlace[]): string {
		return items
			.map((item) => item.number)
			.sort((a, b) => a - b)
			.join(', ');
	}

	/**
	 * Half the width of a marker's pill, which grows with its text. 3.2px is
	 * about half a character's width at the 11px .marker text size; change both together.
	 */
	function markerRadius(items: MappedPlace[]): number {
		return Math.max(MARKER_HEIGHT / 2, 4 + markerText(items).length * 3.2);
	}

	/** Each event the marker holds, by number: "1. Birth, ABT 1838, Skibbereen; 5. ...". */
	function markerLabel(items: MappedPlace[]): string {
		return [...items]
			.sort((a, b) => a.number - b.number)
			.map((item) => `${item.number}. ${placeEventText(item.entry)}`)
			.join('; ');
	}

	function worldOutline(): Promise<Topology> {
		worldAtlas ??= loadWorldAtlas();
		return worldAtlas;
	}

	function renderMap(el: HTMLDivElement, mapped: MappedPlace[]) {
		d3.select(el).select('svg').remove();

		const width = el.clientWidth;
		const height = personMapHeight(width);
		const svg = d3
			.select(el)
			.append('svg')
			.attr('width', width)
			.attr('height', height)
			.attr('viewBox', `0 0 ${width} ${height}`);
		const baseLayer = svg.append('g');
		const markerLayer = svg.append('g');

		// Keep room for the widest marker there could be, up to a limit
		const margin = Math.min(MAX_MARGIN, Math.max(MIN_MARGIN, markerRadius(mapped)));
		const projection = fitMapProjection(
			width,
			height,
			mapped.map((item) => item.position),
			margin,
			MAX_ZOOM
		);

		const clusters = clusterPoints(
			mapped,
			(item) => projection(item.position) ?? [0, 0],
			markerRadius
		)
			// Tab through the markers in the order of the person's life
			.sort((a, b) => Math.min(...a.items.map((i) => i.number)) - Math.min(...b.items.map((i) => i.number)));

		const markers = markerLayer
			.selectAll<SVGGElement, MapCluster<MappedPlace>>('.marker')
			.data(clusters)
			.enter()
			.append('g')
			.attr('class', 'marker')
			.attr('transform', (c) => `translate(${c.x},${c.y})`)
			.attr('tabindex', 0)
			.attr('role', 'img')
			.attr('aria-label', (c) => markerLabel(c.items));
		markers.append('title').text((c) => markerLabel(c.items));
		markers
			.append('rect')
			.attr('x', (c) => -markerRadius(c.items))
			.attr('y', -MARKER_HEIGHT / 2)
			.attr('width', (c) => 2 * markerRadius(c.items))
			.attr('height', MARKER_HEIGHT)
			.attr('rx', MARKER_HEIGHT / 2);
		markers
			.append('text')
			.attr('text-anchor', 'middle')
			.attr('dy', '0.35em')
			.text((c) => markerText(c.items));

		// The world outline is drawn underneath when it arrives; markers don't wait for it
		const path = d3.geoPath().projection(projection);
		worldOutline()
			.then((world) => {
				const countries = topojson.feature(world, world.objects.countries as TopoGeometryCollection);
				const features = 'features' in countries ? countries.features : [countries];
				baseLayer
					.selectAll('.country')
					.data(features)
					.enter()
					.append('path')
					.attr('class', 'country')
					.attr('d', path as unknown as string);
				baseMapFailed = false;
			})
			.catch(() => {
				// Try again on the next redraw
				worldAtlas = null;
				baseMapFailed = true;
			});
	}

	$effect(() => {
		const mapped = places.mapped;
		const el = container;
		if (!el || mapped.length === 0) return;
		renderMap(el, mapped);
		// The height follows the width, so only width changes need a redraw
		return observeChartResize(el, () => renderMap(el, mapped));
	});
</script>

{#if places.mapped.length > 0 || places.notMapped.length > 0}
	<InfoSection title="Places">
		{#if places.mapped.length > 0}
			<div class="map" bind:this={container} data-testid="person-places-map"></div>
			{#if baseMapFailed}
				<p class="notice" role="status">The world outline could not be loaded, so places are shown without it.</p>
			{/if}
			<ol class="place-list" aria-label="Mapped places">
				{#each places.mapped as item (item.entry.key)}
					<li>
						<span class="number" aria-hidden="true">{item.number}</span>
						<span class="sr-only">{item.number}.</span>
						{@render event(item.entry)}
					</li>
				{/each}
			</ol>
		{/if}
		{#if places.notMapped.length > 0}
			<h3>Not mapped</h3>
			<ul class="place-list" aria-label="Not mapped">
				{#each places.notMapped as entry (entry.key)}
					<li>
						{@render event(entry, '(no coordinates)')}
					</li>
				{/each}
			</ul>
		{/if}
	</InfoSection>
{/if}

{#snippet event(entry: (typeof places.notMapped)[number], note?: string)}
	<span class="event">
		<strong>{entry.label}</strong>{entry.detail ? ` · ${entry.detail}` : ''}
		· {formatGenDate(entry.date) || 'no date'} · {entry.place}
		{#if note}<span class="note">{note}</span>{/if}
	</span>
{/snippet}

<style>
	.map {
		width: 100%;
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		overflow: hidden;
		background: #f8fafc;
	}

	.map :global(svg) {
		display: block;
	}

	.map :global(.country) {
		fill: #e2e8f0;
		stroke: #cbd5e1;
		stroke-width: 0.5;
	}

	.map :global(.marker) {
		outline: none;
	}

	.map :global(.marker rect) {
		fill: var(--color-action);
		stroke: #fff;
		stroke-width: 2;
	}

	.map :global(.marker text) {
		fill: #fff;
		/* markerRadius() sizes the pill from this */
		font-size: 11px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
		pointer-events: none;
	}

	.map :global(.marker:focus-visible rect) {
		stroke: var(--color-focus-ring);
		stroke-width: 3;
	}

	.notice {
		margin: 0.5rem 0 0;
		font-size: 0.8125rem;
		color: #92400e;
	}

	.place-list {
		list-style: none;
		margin: 0.5rem 0 0;
		padding: 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.place-list li {
		display: flex;
		align-items: baseline;
		gap: 0.5rem;
		padding: 0.1875rem 0;
	}

	.event {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.event strong {
		font-weight: 600;
		color: var(--color-text);
	}

	.number {
		flex: none;
		min-width: 1.25rem;
		padding: 0 0.25rem;
		border-radius: 9999px;
		background: var(--color-action);
		color: #fff;
		font-size: 0.6875rem;
		font-weight: 700;
		line-height: 1.25rem;
		text-align: center;
		font-variant-numeric: tabular-nums;
	}

	.note {
		margin-left: 0.25rem;
	}

	h3 {
		margin: 0.875rem 0 0.25rem;
		font-size: 0.75rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}
</style>
