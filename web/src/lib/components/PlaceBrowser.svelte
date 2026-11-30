<script lang="ts">
	import { page } from '$app/state';
	import { api, loadErrorFailure, notFoundFailure, type ApiError, type LoadFailure, type PlaceEntry } from '#lib/api/client.js';
	import { setQuery } from '#lib/utils/urlState.js';
	import ErrorState from './ErrorState.svelte';
	import LoadingState from './LoadingState.svelte';
	import EmptyState from './EmptyState.svelte';

	let places: PlaceEntry[] = $state([]);
	// The places from the top level down to the one being browsed.
	let breadcrumb: PlaceEntry[] = $state([]);
	let loading = $state(true);
	let error: LoadFailure | null = $state(null);

	// The ID of the place being browsed lives in the URL (see urlState.ts), so
	// Back, reload and a copied link return to it. Drilling in is navigation,
	// so it pushes.
	const currentParent = $derived(page.url.searchParams.get('parent') ?? '');

	// Back/Forward can start loads faster than they finish: only the latest one may land.
	let loadSeq = 0;

	async function loadPlaces() {
		const seq = ++loadSeq;
		const parent = currentParent;
		loading = true;
		error = null;
		try {
			const result = await api.getPlaceHierarchy(parent);
			if (seq !== loadSeq) return;
			places = result.items;
			breadcrumb = result.breadcrumb || [];
		} catch (e) {
			if (seq !== loadSeq) return;
			console.error('Failed to load places:', e);
			// The only 400 is a parent that is not an ID: a link from before
			// places had IDs (#1737), which no retry can load.
			error =
				parent && (e as ApiError)?.status === 400
					? notFoundFailure('place', 'This place link is out of date or wrong.')
					: loadErrorFailure(e, 'places');
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	function browse(parent: string) {
		setQuery(page.url, { parent }, { push: true });
	}

	function navigateToPlace(place: PlaceEntry) {
		if (place.has_children) {
			browse(place.id);
		}
	}

	function navigateToBreadcrumb(index: number) {
		browse(index < 0 ? '' : breadcrumb[index].id);
	}

	$effect(() => {
		loadPlaces();
	});
</script>

<!-- A place's name with the jurisdiction label of its level, when the file states one (#1740). -->
{#snippet placeName(place: PlaceEntry)}
	<span class="place-name">
		{place.name}{#if place.label}<span class="sr-only">,</span>
			<span class="place-label">{place.label}</span>{/if}
	</span>
{/snippet}

<div class="place-browser">
	{#if loading}
		<LoadingState label="Loading places..." />
	{:else if error}
		<ErrorState message={error.message} notFound={error.notFound} onRetry={loadPlaces} />
		{#if error.notFound}
			<div class="view-all">
				<a href="/browse/places" class="view-all-link" data-slot="action-link">Browse all places</a>
			</div>
		{/if}
	{:else}
		<!-- Breadcrumb Navigation -->
		<nav class="breadcrumb" aria-label="Place hierarchy">
			<button class="breadcrumb-item" class:active={breadcrumb.length === 0} onclick={() => navigateToBreadcrumb(-1)}>
				<svg class="home-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<path d="M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
					<polyline points="9 22 9 12 15 12 15 22" />
				</svg>
				All Places
			</button>

			{#each breadcrumb as crumb, i (crumb.id)}
				<span class="breadcrumb-separator">/</span>
				<button
					class="breadcrumb-item"
					class:active={i === breadcrumb.length - 1}
					onclick={() => navigateToBreadcrumb(i)}
				>
					{crumb.name}
				</button>
			{/each}
		</nav>

		<!-- Place List -->
		<div class="place-list">
			{#if places.length === 0}
				{#if currentParent}
					<EmptyState message="No sub-locations found for this place." />
				{:else}
					<EmptyState message="No places found." />
				{/if}
			{:else}
				<div class="place-grid">
					{#each places as place (place.id)}
						{#if place.has_children}
							<button class="place-item expandable" onclick={() => navigateToPlace(place)}>
								<div class="place-info">
									{@render placeName(place)}
									{#if place.has_children}
										<span class="place-hint">Click to view sub-locations</span>
									{/if}
								</div>
								<div class="place-actions">
									<span class="place-count">{place.count}</span>
									<svg class="chevron-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
										<polyline points="9 18 15 12 9 6" />
									</svg>
								</div>
							</button>
						{:else}
							<a
								href="/browse/places/{place.id}"
								class="place-item"
								data-slot="card-link"
							>
								<div class="place-info">
									{@render placeName(place)}
								</div>
								<span class="place-count">{place.count}</span>
							</a>
						{/if}
					{/each}
				</div>
			{/if}
		</div>

		{#if currentParent && places.length > 0}
			<div class="view-all">
				<a href="/browse/places/{currentParent}" class="view-all-link" data-slot="action-link">
					View all people from {breadcrumb[breadcrumb.length - 1]?.name ?? 'this place'}
				</a>
			</div>
		{/if}
	{/if}
</div>

<style>
	.place-browser {
		max-width: 100%;
	}

	.breadcrumb {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
		padding: 1rem;
		background: #f8fafc;
		border-radius: 8px;
		margin-bottom: 1.5rem;
	}

	.breadcrumb-item {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		padding: 0.375rem 0.75rem;
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		color: #475569;
		cursor: pointer;
		transition: all 0.15s ease;
	}

	.breadcrumb-item:hover {
		background: #f1f5f9;
		border-color: #3b82f6;
		color: var(--color-link);
	}

	.breadcrumb-item.active {
		background: var(--color-action);
		border-color: var(--color-action);
		color: white;
		cursor: default;
	}

	.home-icon {
		width: 1rem;
		height: 1rem;
	}

	.breadcrumb-separator {
		color: var(--color-text-muted);
	}

	.place-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(280px, 100%), 1fr));
		gap: 0.75rem;
	}

	.place-item {
		display: flex;
		justify-content: space-between;
		align-items: center;
		padding: 1rem 1.25rem;
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		text-decoration: none;
		color: inherit;
		cursor: pointer;
		transition: all 0.15s ease;
		text-align: left;
		width: 100%;
	}

	.place-item:hover {
		background: #f8fafc;
		border-color: #3b82f6;
		transform: translateY(-1px);
		box-shadow: 0 2px 4px rgba(0, 0, 0, 0.05);
	}

	.place-item.expandable {
		border-left: 3px solid #3b82f6;
	}

	.place-info {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		min-width: 0;
	}

	.place-name {
		font-weight: 500;
		color: #1e293b;
		overflow-wrap: anywhere;
	}

	.place-label {
		margin-left: 0.375rem;
		font-size: 0.75rem;
		font-weight: 400;
		color: var(--color-text-muted);
	}

	.place-hint {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.place-actions {
		display: flex;
		align-items: center;
		gap: 0.75rem;
	}

	.place-count {
		display: flex;
		align-items: center;
		justify-content: center;
		min-width: 28px;
		height: 28px;
		padding: 0 8px;
		background: #f1f5f9;
		color: #475569;
		font-size: 0.75rem;
		font-weight: 600;
		border-radius: 14px;
	}

	.chevron-icon {
		width: 1.25rem;
		height: 1.25rem;
		color: var(--color-text-muted);
	}

	.place-item:hover .chevron-icon {
		color: #3b82f6;
	}

	.view-all {
		margin-top: 1.5rem;
		text-align: center;
	}

	.view-all-link {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.75rem 1.5rem;
		background: #f1f5f9;
		color: #475569;
		border-radius: 8px;
		text-decoration: none;
		font-size: 0.875rem;
		font-weight: 500;
		transition: all 0.15s ease;
	}

	.view-all-link:hover {
		background: #e2e8f0;
		color: #1e293b;
	}

	/* Mobile responsive */
	@media (max-width: 640px) {
		.breadcrumb {
			padding: 0.75rem;
		}

		.breadcrumb-item {
			padding: 0.25rem 0.5rem;
			font-size: 0.8125rem;
		}

		.place-grid {
			grid-template-columns: 1fr;
		}

		.place-item {
			padding: 0.875rem 1rem;
		}
	}
</style>
