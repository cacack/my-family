<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type ExportEstimate } from '#lib/api/client.js';

	interface Props {
		onEstimateLoaded?: (estimate: ExportEstimate) => void;
		/** Called once the estimate has loaded or failed, so the export can wait for its notices. */
		onEstimateSettled?: () => void;
	}

	let { onEstimateLoaded, onEstimateSettled }: Props = $props();

	let estimate: ExportEstimate | null = $state(null);
	let loading = $state(true);
	let error: string | null = $state(null);
	/** Set when the estimate is slow, so export is no longer held back for it. */
	let slow = $state(false);

	/** How long export waits for the estimate before it is let go regardless. */
	const SETTLE_AFTER_MS = 10_000;

	onMount(() => {
		// A request that never settles must not hold the export back for good.
		const timer = setTimeout(() => {
			if (!loading) return;
			slow = true;
			onEstimateSettled?.();
		}, SETTLE_AFTER_MS);
		loadEstimate();
		return () => clearTimeout(timer);
	});

	async function loadEstimate() {
		loading = true;
		error = null;
		try {
			estimate = await api.getExportEstimate();
			onEstimateLoaded?.(estimate);
		} catch {
			error = 'Unable to estimate the export size or check what GEDCOM leaves out.';
		} finally {
			loading = false;
			onEstimateSettled?.();
		}
	}

	function plural(n: number, one: string, many: string): string {
		return `${n} ${n === 1 ? one : many}`;
	}

	function formatBytes(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
		return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
	}

	// Expose estimate for parent components
	export function getEstimate(): ExportEstimate | null {
		return estimate;
	}

	export function refresh() {
		loadEstimate();
	}
</script>

<div class="export-estimate" aria-live="polite">
	{#if loading}
		<div class="estimate-loading">
			<span class="spinner" aria-hidden="true"></span>
			<span class="text-muted-foreground">
				{slow
					? 'Still checking the export size and what GEDCOM leaves out. You can export without waiting.'
					: 'Checking the export size and what GEDCOM leaves out...'}
			</span>
		</div>
	{:else if error}
		<span class="estimate-error text-muted-foreground">{error}</span>
	{:else if estimate}
		<div class="estimate-info">
			<div class="estimate-size">
				<svg
					class="icon"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					aria-hidden="true"
				>
					<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
					<polyline points="14 2 14 8 20 8" />
				</svg>
				<span class="size-text">
					Estimated size: <strong>{formatBytes(estimate.estimated_bytes)}</strong>
				</span>
			</div>
			<div class="estimate-records">
				<span class="record-count">{estimate.total_records} total records</span>
				<span class="record-breakdown">
					({estimate.person_count} people, {estimate.family_count} families)
				</span>
			</div>
			{#if estimate.is_large_export}
				<div class="large-export-warning" role="alert">
					<svg
						class="warning-icon"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						aria-hidden="true"
					>
						<path
							d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"
						/>
						<line x1="12" y1="9" x2="12" y2="13" />
						<line x1="12" y1="17" x2="12.01" y2="17" />
					</svg>
					<span>Large export - may take a moment</span>
				</div>
			{/if}
		</div>
		<!-- No GEDCOM version holds the tree's historical events (ADR-012, #2105).
		     The estimate carries their counts so the notice costs no export build. -->
		{#if estimate.historicalEventsNotExported}
			{@const notExported = estimate.historicalEventsNotExported}
			<div class="not-exported" role="note" aria-label="Not included in GEDCOM">
				<p class="not-exported-title">Historical events are not included in GEDCOM</p>
				<ul>
					{#if notExported.userEntered > 0}
						<li>{plural(notExported.userEntered, 'historical event you entered', 'historical events you entered')}</li>
					{/if}
					{#if notExported.hiddenBundled > 0}
						<li>{plural(notExported.hiddenBundled, 'hidden mark on a built-in event', 'hidden marks on built-in events')}</li>
					{/if}
				</ul>
				<p class="not-exported-note">
					GEDCOM has no place for them. A backup or the JSON Complete Tree export keeps them.
				</p>
			</div>
		{/if}
	{/if}
</div>

<style>
	.export-estimate {
		font-size: 0.875rem;
	}

	.estimate-loading {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.spinner {
		width: 1rem;
		height: 1rem;
		border: 2px solid #e2e8f0;
		border-top-color: #3b82f6;
		border-radius: 50%;
		animation: spin 0.6s linear infinite;
	}

	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}

	.estimate-error {
		font-style: italic;
	}

	.estimate-info {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
	}

	.estimate-size {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		color: #475569;
	}

	.icon {
		width: 1rem;
		height: 1rem;
		color: #64748b;
		flex-shrink: 0;
	}

	.size-text {
		color: #475569;
	}

	.size-text strong {
		color: #1e293b;
		font-weight: 600;
	}

	.estimate-records {
		color: var(--color-text-muted);
		font-size: 0.8125rem;
		margin-left: 1.375rem;
	}

	.record-count {
		font-weight: 500;
	}

	.record-breakdown {
		color: var(--color-text-muted);
	}

	.large-export-warning {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		margin-top: 0.25rem;
		padding: 0.5rem 0.75rem;
		background: #fefce8;
		border: 1px solid #fde047;
		border-radius: 6px;
		color: #a16207;
		font-size: 0.8125rem;
	}

	.warning-icon {
		width: 1rem;
		height: 1rem;
		flex-shrink: 0;
	}

	.not-exported {
		margin-top: 0.5rem;
		background: var(--muted);
		border: 1px solid var(--border);
		border-left: 3px solid var(--warning);
		border-radius: 8px;
		padding: 0.75rem 1rem;
		font-size: 0.8125rem;
	}

	.not-exported-title {
		font-weight: 500;
		color: var(--foreground);
	}

	.not-exported ul {
		margin: 0.5rem 0;
		padding-left: 1.1rem;
		list-style: disc;
		color: var(--muted-foreground);
	}

	.not-exported-note {
		color: var(--muted-foreground);
	}

	/* Responsive adjustments */
	@media (max-width: 480px) {
		.estimate-records {
			margin-left: 0;
		}

		.record-breakdown {
			display: block;
			margin-top: 0.125rem;
		}
	}
</style>
