<script lang="ts">
	/**
	 * Every media item that shows no file, across all owners (#1579): how many
	 * are left, and each with a link to its owner, whose gallery is where a file
	 * is attached. Most come from a GEDCOM import, which names files only.
	 */
	import { page } from '$app/state';
	import { api, mediaLabel, type MediaAwaitingFile } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import { clampPageToTotal, readPositiveInt, setQuery } from '#lib/utils/urlState.js';

	const PAGE_SIZE = 50;
	const OWNERS = {
		person: { label: 'Person', path: '/persons' },
		family: { label: 'Family', path: '/families' },
		source: { label: 'Source', path: '/sources' }
	} as const;

	let items: MediaAwaitingFile[] = $state([]);
	let total = $state(0);
	let libraryTimedOut = $state(false);
	let loading = $state(true);
	let error: string | null = $state(null);

	const currentPage = $derived(readPositiveInt(page.url.searchParams, 'page', 1));
	const totalPages = $derived(Math.ceil(total / PAGE_SIZE));

	// Back/Forward can start loads faster than they finish: only the latest one may land.
	let loadSeq = 0;

	async function load() {
		const seq = ++loadSeq;
		loading = true;
		error = null;
		try {
			const requestedPage = currentPage;
			const result = await api.listMediaAwaitingFile({ limit: PAGE_SIZE, offset: (requestedPage - 1) * PAGE_SIZE });
			if (seq !== loadSeq) return;
			if (clampPageToTotal(page.url, requestedPage, result.total, PAGE_SIZE)) return;
			items = result.items;
			total = result.total;
			libraryTimedOut = result.library_timed_out;
		} catch (e) {
			if (seq !== loadSeq) return;
			console.error('Failed to load media without files:', e);
			error = 'Failed to load media without files. Please try again.';
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	$effect(() => {
		load();
	});

	function goToPage(n: number) {
		setQuery(page.url, { page: n }, { push: true, defaults: { page: 1 } });
	}
</script>

<svelte:head>
	<title>Media Without Files | My Family</title>
</svelte:head>

<div class="awaiting-page">
	<PageHeader
		title="Media Without Files"
		description="Photos and documents the tree has a record of but no file for, as a GEDCOM import names files without containing them. An editor attaches a file from the media gallery of the person, family or source."
	/>

	{#if loading}
		<LoadingState label="Loading media without files..." />
	{:else if error}
		<ErrorState message={error} onRetry={load} />
	{:else if total === 0}
		<EmptyState message="No media is waiting for a file." />
	{:else}
		<p class="summary">{total.toLocaleString()} media {total === 1 ? 'item' : 'items'} without a file</p>
		{#if libraryTimedOut}
			<p class="notice" role="note">
				The media folder did not answer in time, so some items may be listed whose file is there. Reload the page to
				check again.
			</p>
		{/if}
		<ul class="awaiting-list" aria-label="Media without files">
			{#each items as { media, owner_name } (media.id)}
				{@const owner = OWNERS[media.entity_type]}
				<li class="awaiting-item">
					<span class="title">{mediaLabel(media)}</span>
					{#each media.files ?? [] as file, i (i)}
						{#if file.path}
							<span class="path">{file.path}</span>
						{/if}
					{/each}
					<span class="owner">
						{owner.label}:
						<a href="{owner.path}/{media.entity_id}">{owner_name || `Unnamed ${media.entity_type}`}</a>
					</span>
				</li>
			{/each}
		</ul>

		{#if totalPages > 1}
			<nav class="pagination" aria-label="Pages">
				<Button variant="outline" onclick={() => goToPage(currentPage - 1)} disabled={currentPage === 1}>Previous</Button>
				<span>Page {currentPage} of {totalPages}</span>
				<Button variant="outline" onclick={() => goToPage(currentPage + 1)} disabled={currentPage >= totalPages}>Next</Button>
			</nav>
		{/if}
	{/if}
</div>

<style>
	.awaiting-page {
		max-width: var(--page-width-list);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.summary {
		margin: 0 0 1rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.notice {
		margin: 0 0 1rem;
		font-size: 0.875rem;
		color: var(--color-text);
	}

	.awaiting-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}

	.awaiting-item {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		padding: 0.75rem;
		border: 1px solid var(--border);
		border-radius: 6px;
		font-size: 0.875rem;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.title {
		font-weight: 500;
	}

	.path {
		font-family: ui-monospace, monospace;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	/* The padding makes it tall enough to tap; inline, it does not move the text. */
	.owner a {
		padding-block: 0.25rem;
		color: var(--color-link);
	}

	.pagination {
		display: flex;
		flex-wrap: wrap;
		justify-content: center;
		align-items: center;
		gap: 1rem;
		margin-top: 1.5rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}
</style>
