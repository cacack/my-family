<script lang="ts">
	import { tick } from 'svelte';
	import { page } from '$app/state';
	import { api, type ApiError, type ChangeEntry, type GlobalChangeHistoryResponse, type RollbackResponse } from '#lib/api/client.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import DiffView from './DiffView.svelte';
	import MergedFromChip from './MergedFromChip.svelte';
	import {
		CHANGE_ENTITY_TYPES,
		ENTITY_TYPE_LABELS,
		changeActionLabel,
		changeEntryLink,
		entityTypeLabel,
		unnamedEntityLabel
	} from '#lib/utils/changeEntries.js';
	import { readEnum, setQuery } from '#lib/utils/urlState.js';
	import ErrorState from './ErrorState.svelte';
	import LoadingState from './LoadingState.svelte';
	import EmptyState from './EmptyState.svelte';
	import ActionError from './ActionError.svelte';
	import MediaRestorePoints from './MediaRestorePoints.svelte';
	import RollbackSuccessBanner from './RollbackSuccessBanner.svelte';
	import { can } from '#lib/stores/access.svelte.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';

	interface Props {
		entityType?: string;
		entityId?: string;
	}

	let { entityType, entityId }: Props = $props();

	let history: GlobalChangeHistoryResponse | null = $state(null);
	let loading = $state(true);
	let loadingMore = $state(false);
	let error: string | null = $state(null);
	// A failed "Load more" keeps the entries already shown (#899).
	let loadMoreError: string | null = $state(null);
	let expandedEntries: Set<string> = $state(new Set());
	// Rolling back needs the owner (ADR-007) and the mainline (ADR-005).
	const canRollback = $derived(can('owner') && activeBranch.id === null);
	/** The media entry whose item's restore points are open. */
	let restoringEntry: string | null = $state(null);
	/** The last restore made here, reported on the entry it was made from. */
	let restored: { entryId: string; response: RollbackResponse } | null = $state(null);

	// The global view's entity-type filter lives in the URL (see urlState.ts),
	// so Back, reload and a copied link keep it. It refines the view, so it
	// replaces. An entity's own history has no filter and ignores the URL.
	const FILTER_TYPES = ['', ...CHANGE_ENTITY_TYPES] as const;
	const filterEntityType = $derived(
		entityId ? '' : readEnum(page.url.searchParams, 'type', FILTER_TYPES, '')
	);

	const PAGE_SIZE = 20;

	function formatTimestamp(iso: string): string {
		const date = new Date(iso);
		return date.toLocaleDateString('en-US', {
			month: 'short',
			day: 'numeric',
			year: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		});
	}

	// A change made before accounts existed, or in open mode, has no user_id:
	// it was the owner's (ADR-007). A user_id whose account is gone has no
	// user_name, so the ID stands in for it.
	const OWNER_BEFORE_ACCOUNTS = 'Owner (before accounts)';

	function getActionBadgeVariant(action: string): 'destructive' | undefined {
		return action === 'deleted' ? 'destructive' : undefined;
	}

	function getActionBadgeClass(action: string): string {
		switch (action) {
			case 'created':
			case 'restored':
				return 'bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-400';
			case 'updated':
				return 'bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-400';
			case 'merged':
			case 'reverted':
				return 'bg-purple-100 text-purple-800 dark:bg-purple-900/30 dark:text-purple-400';
			default:
				return '';
		}
	}

	function getEntityLink(entry: ChangeEntry): string | null {
		return changeEntryLink(entry);
	}

	function toggleExpanded(id: string) {
		const newSet = new Set(expandedEntries);
		if (newSet.has(id)) {
			newSet.delete(id);
		} else {
			newSet.add(id);
		}
		expandedEntries = newSet;
	}

	let root: HTMLDivElement | undefined = $state();

	async function loadHistory() {
		loading = true;
		error = null;
		loadMoreError = null;
		try {
			if (entityType && entityId) {
				// Entity-specific history
				if (entityType === 'person') {
					history = await api.getPersonHistory(entityId, { limit: PAGE_SIZE, offset: 0 });
				} else if (entityType === 'family') {
					history = await api.getFamilyHistory(entityId, { limit: PAGE_SIZE, offset: 0 });
				} else if (entityType === 'source') {
					history = await api.getSourceHistory(entityId, { limit: PAGE_SIZE, offset: 0 });
				}
			} else {
				// Global history
				history = await api.getGlobalHistory({
					entity_type: filterEntityType || undefined,
					limit: PAGE_SIZE
				});
			}
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to load history';
			history = null;
		} finally {
			loading = false;
		}
	}

	/**
	 * Report a restore on the entry it was made from, keeping the reader's
	 * place. The log is oldest first, so the restore's own entry is read only
	 * when the log had been read to its end.
	 */
	async function handleRestored(entryId: string, response: RollbackResponse) {
		// The reader may have opened another entry's while the restore ran: leave them there.
		const stillHere = restoringEntry === entryId;
		if (stillHere) restoringEntry = null;
		restored = { entryId, response };
		await tick();
		// The button that opened the dialog went with the restore points.
		if (stillHere) document.getElementById(`restore-points-${entryId}`)?.focus();
		if (history && !history.has_more) {
			history = { ...history, has_more: true };
			await loadMore();
		}
	}

	async function loadMore() {
		if (!history || !history.has_more) return;

		loadingMore = true;
		loadMoreError = null;
		try {
			const nextOffset = history.offset + history.limit;
			let moreHistory: GlobalChangeHistoryResponse;

			if (entityType && entityId) {
				if (entityType === 'person') {
					moreHistory = await api.getPersonHistory(entityId, { limit: PAGE_SIZE, offset: nextOffset });
				} else if (entityType === 'family') {
					moreHistory = await api.getFamilyHistory(entityId, { limit: PAGE_SIZE, offset: nextOffset });
				} else if (entityType === 'source') {
					moreHistory = await api.getSourceHistory(entityId, { limit: PAGE_SIZE, offset: nextOffset });
				} else {
					return;
				}
			} else {
				// The change log pages by the last entry received: a reader who
				// may not see every record has no offsets (ADR-008 §5).
				moreHistory = await api.getGlobalHistory({
					entity_type: filterEntityType || undefined,
					limit: PAGE_SIZE,
					after: history.items[history.items.length - 1]?.id
				});
			}

			history = {
				...moreHistory,
				items: [...history.items, ...moreHistory.items]
			};
		} catch (e) {
			// A refused cursor means the last entry shown is no longer visible
			// to this reader, so the change log starts again from the top
			// (ADR-008 §5). Other failures keep the entries already shown.
			if (!(entityType && entityId) && (e as ApiError).code === 'unknown_cursor') {
				await loadHistory();
				// The Load more button the reader pressed is gone; keep keyboard
				// focus on the restarted change log.
				await tick();
				root?.focus();
				return;
			}
			loadMoreError = (e as { message?: string }).message || 'Failed to load more';
		} finally {
			loadingMore = false;
		}
	}

	function handleFilterChange(e: Event) {
		setQuery(page.url, { type: (e.target as HTMLSelectElement).value });
	}

	$effect(() => {
		loadHistory();
	});
</script>

<div class="change-history" bind:this={root} tabindex="-1" role="region" aria-label="Change history">
	{#if !entityType && !entityId}
		<div class="filters">
			<label>
				Entity Type
				<select value={filterEntityType} onchange={handleFilterChange}>
					<option value="">All</option>
					{#each CHANGE_ENTITY_TYPES as type (type)}
						<option value={type}>{ENTITY_TYPE_LABELS[type]}</option>
					{/each}
				</select>
			</label>
		</div>
	{/if}

	{#if loading}
		<LoadingState label="Loading history..." />
	{:else if error}
		<ErrorState message={error} onRetry={loadHistory} />
	{:else if history && history.items.length > 0}
		<div class="timeline">
			{#each history.items as entry (entry.id)}
				{@const link = getEntityLink(entry)}
				{@const hasChanges = entry.changes && Object.keys(entry.changes).length > 0}
				{@const isExpanded = expandedEntries.has(entry.id)}

				<div class="timeline-entry">
					<div class="entry-header">
						<span class="timestamp">{formatTimestamp(entry.timestamp)}</span>
						<span class="actor" title="Who made this change">{entry.user_name ?? entry.user_id ?? OWNER_BEFORE_ACCOUNTS}</span>
						<Badge variant={getActionBadgeVariant(entry.action)} class="capitalize {getActionBadgeClass(entry.action)}">{changeActionLabel(entry)}</Badge>
						{#if entry.origin === 'branch'}
							<Badge variant="outline" class="origin-badge" title="Made on this research branch">This branch</Badge>
						{:else if entry.origin === 'main'}
							<Badge variant="outline" class="origin-badge" title="Inherited from the mainline">Mainline</Badge>
						{/if}
					</div>
					<div class="entry-body">
						<span class="entity-type">{entityTypeLabel(entry.entity_type)}</span>
						{#if link}
							<a href={link} class="entity-name">{entry.entity_name}</a>
						{:else}
							<span class="entity-name" class:deleted={entry.action === 'deleted'}>{entry.entity_name}</span>
						{/if}
					</div>
					{#if entry.merged_from}
						<!-- The time above is when the merge brought it here (#832). -->
						<MergedFromChip origin={entry.merged_from} />
					{/if}

					{#if hasChanges && (entry.action === 'updated' || entry.action === 'merged')}
						<button class="toggle-changes" onclick={() => toggleExpanded(entry.id)}>
							{isExpanded ? 'Hide changes' : 'Show changes'}
							<span class="toggle-icon">{isExpanded ? '−' : '+'}</span>
						</button>

						{#if isExpanded && entry.changes}
							<div class="changes-container">
								<DiffView changes={entry.changes} />
							</div>
						{/if}
					{:else if hasChanges && (entry.action === 'created' || entry.action === 'reverted' || (entry.action === 'deleted' && entry.entity_type === 'branch')) && entry.changes}
						<div class="changes-container">
							<DiffView changes={entry.changes} />
						</div>
					{/if}

					<!-- A media item has no page to hold its versions, and one a merge dropped shows nowhere else. -->
					{#if entry.entity_type === 'media' && canRollback}
						{@const restoring = restoringEntry === entry.id}
						{@const name = entry.entity_name || unnamedEntityLabel(entry.entity_type)}
						<Button
							id="restore-points-{entry.id}"
							variant="outline"
							size="sm"
							class="mt-3"
							aria-expanded={restoring}
							aria-label="Restore points for {name}"
							onclick={() => (restoringEntry = restoring ? null : entry.id)}>Restore points</Button
						>
						{#if restoring}
							<div class="changes-container">
								<MediaRestorePoints mediaId={entry.entity_id} {name} onRestored={(response) => handleRestored(entry.id, response)} />
							</div>
						{/if}
						{#if restored?.entryId === entry.id}
							<div class="mt-3">
								<RollbackSuccessBanner
									message={restored.response.message}
									changes={restored.response.changes}
									onDismiss={() => (restored = null)}
								/>
							</div>
						{/if}
					{/if}
				</div>
			{/each}
		</div>

		{#if loadMoreError}
			<ActionError message={loadMoreError} />
		{/if}
		{#if history.has_more}
			<div class="load-more">
				<Button variant="outline" onclick={loadMore} disabled={loadingMore}>
					{loadingMore ? 'Loading...' : 'Load more'}
				</Button>
			</div>
		{/if}
	{:else}
		<EmptyState message="No changes recorded yet." />
	{/if}
</div>

<style>
	.change-history {
		width: 100%;
	}

	.filters {
		display: flex;
		gap: 1rem;
		margin-bottom: 1.5rem;
		flex-wrap: wrap;
	}

	.filters label {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.filters select {
		padding: 0.5rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		min-width: 150px;
	}

	.filters select:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.timeline {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}

	.timeline-entry {
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		padding: 1rem;
	}

	.entry-header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem;
		margin-bottom: 0.5rem;
	}

	.timestamp,
	.actor {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.entry-body {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	.entity-type {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		text-transform: capitalize;
		padding: 0.125rem 0.375rem;
		background: #f1f5f9;
		border-radius: 4px;
	}

	.entity-name {
		min-width: 0;
		overflow-wrap: anywhere;
		font-weight: 500;
		color: #1e293b;
		text-decoration: none;
	}

	a.entity-name:hover {
		color: var(--color-link);
	}

	.entity-name.deleted {
		color: var(--color-text-muted);
		text-decoration: line-through;
	}

	.toggle-changes {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		margin-top: 0.75rem;
		padding: 0.375rem 0.625rem;
		border: none;
		background: #f1f5f9;
		border-radius: 4px;
		font-size: 0.75rem;
		color: var(--color-text-muted);
		cursor: pointer;
		transition: background 0.15s;
	}

	.toggle-changes:hover {
		background: #e2e8f0;
	}

	.toggle-icon {
		font-weight: 600;
	}

	.changes-container {
		margin-top: 0.75rem;
		padding-top: 0.75rem;
		border-top: 1px solid #e2e8f0;
	}

	.load-more {
		display: flex;
		justify-content: center;
		margin-top: 1rem;
	}

</style>
