<script lang="ts">
	/**
	 * Places that may be one place (#1741): pairs of places whose keys differ
	 * only in accents, Unicode compatibility characters or runs of inner
	 * spaces, most records first. Nothing is joined on its own. Accept joins the
	 * place with fewer records to the other with an alias (ADR-009 §3); dismiss
	 * records that they are not one place, so the pair is not offered again.
	 *
	 * Shown to an editor on the mainline only, as aliases and dismissals are
	 * main-only; it renders nothing otherwise, leaving the page to explain.
	 * `onchange` is called after an accept or a dismissal.
	 */
	import { onMount } from 'svelte';
	import { api, type PlaceSuggestion } from '#lib/api/client.js';
	import { can } from '#lib/stores/access.svelte.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import LoadingState from './LoadingState.svelte';
	import ErrorState from './ErrorState.svelte';
	import EmptyState from './EmptyState.svelte';

	interface Props {
		onchange?: () => void;
	}

	let { onchange }: Props = $props();

	/** What each reason says about a pair. */
	const REASONS: Record<PlaceSuggestion['reasons'][number], string> = {
		accents: 'accents',
		compatibility: 'special characters',
		spaces: 'spacing'
	};

	const shown = $derived(can('editor') && !activeBranch.id);

	let suggestions: PlaceSuggestion[] = $state([]);
	let loading = $state(true);
	let loadError: string | null = $state(null);
	let busy = $state(false);
	let error: string | null = $state(null);
	let notice: string | null = $state(null);

	async function load() {
		loading = true;
		loadError = null;
		try {
			suggestions = (await api.listPlaceSuggestions()).items;
		} catch (e) {
			console.error('Failed to load place suggestions:', e);
			loadError = 'Failed to load suggestions. Please try again.';
		} finally {
			loading = false;
		}
	}

	async function run(action: () => Promise<string>) {
		busy = true;
		error = null;
		notice = null;
		try {
			notice = await action();
			await load();
			onchange?.();
		} catch (e) {
			error = (e as { message?: string }).message || 'The change failed.';
		} finally {
			busy = false;
		}
	}

	function accept(s: PlaceSuggestion) {
		run(async () => {
			await api.aliasPlace(s.place.id, s.target.id, s.place.version);
			return `Records of ${s.place.name} now belong to ${s.target.name}.`;
		});
	}

	function dismiss(s: PlaceSuggestion) {
		run(async () => {
			await api.dismissPlaceSuggestion(s.place.id, s.target.id);
			return `${s.place.name} and ${s.target.name} will not be suggested again.`;
		});
	}

	function differs(s: PlaceSuggestion): string {
		return 'Differ only in ' + s.reasons.map((r) => REASONS[r]).join(' and ');
	}

	onMount(() => {
		if (shown) load();
	});
</script>

{#if shown}
	<section class="place-suggestions" aria-labelledby="place-suggestions-heading">
		<h2 id="place-suggestions-heading">Places that may be the same</h2>
		{#if error}
			<div class="form-error" role="alert">{error}</div>
		{/if}
		{#if notice}
			<div class="form-notice" role="status">{notice}</div>
		{/if}
		{#if loading && suggestions.length === 0}
			<LoadingState label="Loading suggestions..." />
		{:else if loadError}
			<ErrorState message={loadError} onRetry={load} />
		{:else if suggestions.length === 0}
			<EmptyState
				message="No places look like the same place."
				description="Places are suggested here when their spellings differ only in accents, special characters or spacing."
			/>
		{:else}
			<ul>
				{#each suggestions as s (s.place.id + s.target.id)}
					<li data-testid="place-suggestion">
						<div class="pair">
							<p>
								<strong class="name">{s.place.name}</strong> ({s.place.count}) may be
								<strong class="name">{s.target.name}</strong> ({s.target.count})
							</p>
							<p class="reasons">{differs(s)}</p>
						</div>
						<div class="actions">
							<Button
								size="sm"
								disabled={busy}
								aria-label="Join {s.place.name} to {s.target.name}"
								onclick={() => accept(s)}
							>
								Join
							</Button>
							<Button
								variant="outline"
								size="sm"
								disabled={busy}
								aria-label="Not the same: {s.place.name} and {s.target.name}"
								onclick={() => dismiss(s)}
							>
								Not the same
							</Button>
						</div>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{/if}

<style>
	.place-suggestions {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		padding: 1rem;
		border: 1px solid var(--border);
		border-radius: 8px;
		background: var(--card);
	}

	h2 {
		margin: 0;
		font-size: 1.0625rem;
	}

	ul {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding-bottom: 0.75rem;
		border-bottom: 1px solid var(--border);
		font-size: 0.875rem;
	}

	li:last-child {
		padding-bottom: 0;
		border-bottom: none;
	}

	.pair {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.pair p {
		margin: 0;
	}

	/* Keep runs of spaces visible: they may be all that differs. */
	.name {
		white-space: pre-wrap;
	}

	.reasons {
		color: var(--color-text-muted);
	}

	.actions {
		display: flex;
		gap: 0.5rem;
	}

	.form-error,
	.form-notice {
		padding: 0.75rem;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	.form-error {
		background: #fef2f2;
		border: 1px solid #fecaca;
		color: #b91c1c;
	}

	.form-notice {
		background: #f0fdf4;
		border: 1px solid #bbf7d0;
		color: var(--color-success);
	}
</style>
