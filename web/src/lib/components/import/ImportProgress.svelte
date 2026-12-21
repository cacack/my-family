<script lang="ts">
	import type { GedcomImportProgress } from '#lib/api/client.js';

	interface Props {
		progress: GedcomImportProgress;
	}

	let { progress }: Props = $props();

	// What each step of the import is called (#2120).
	const PHASE_LABELS: Record<GedcomImportProgress['phase'], string> = {
		reading: 'Reading the file',
		storing: 'Storing records',
		checking: 'Checking what was kept'
	};

	// Whether a meaningful percentage is available (the step's total is known).
	let determinate = $derived(progress.total > 0);
	let percent = $derived(
		determinate ? Math.min(100, Math.floor((progress.done * 100) / progress.total)) : -1
	);

	// Format a byte count as a human-readable size.
	function formatBytes(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		const units = ['KB', 'MB', 'GB'];
		let value = bytes / 1024;
		let unit = 0;
		while (value >= 1024 && unit < units.length - 1) {
			value /= 1024;
			unit++;
		}
		return `${value.toFixed(1)} ${units[unit]}`;
	}

	// The step's count: bytes read, or records stored. Checking has none.
	let detail = $derived.by(() => {
		if (progress.phase === 'reading') {
			return determinate
				? `${formatBytes(progress.done)} of ${formatBytes(progress.total)} read`
				: `${formatBytes(progress.done)} read`;
		}
		if (progress.phase === 'storing') {
			return `${progress.done.toLocaleString('en-US')} of ${progress.total.toLocaleString('en-US')} records stored`;
		}
		return '';
	});
</script>

<div
	class="import-progress"
	role="progressbar"
	aria-valuenow={determinate ? percent : undefined}
	aria-valuemin={0}
	aria-valuemax={100}
	aria-label={determinate
		? `${PHASE_LABELS[progress.phase]}: ${percent}% complete`
		: PHASE_LABELS[progress.phase]}
>
	<div class="progress-header">
		<span class="phase-text">{PHASE_LABELS[progress.phase]}</span>
		{#if determinate}
			<span class="percentage-text">{percent}%</span>
		{/if}
	</div>
	<div class="progress-bar-container" class:indeterminate={!determinate}>
		{#if determinate}
			<div class="progress-bar-fill" style="width: {percent}%"></div>
		{:else}
			<div class="progress-bar-fill indeterminate-fill"></div>
		{/if}
	</div>
	{#if detail}
		<div class="progress-detail">
			<span class="sr-only">Progress: </span>
			{detail}
		</div>
	{/if}
</div>

<style>
	.import-progress {
		width: 100%;
	}

	.progress-header {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 0.375rem;
	}

	.phase-text {
		font-size: 0.875rem;
		font-weight: 500;
		color: #475569;
	}

	.percentage-text {
		font-size: 0.875rem;
		font-weight: 600;
		color: #1e293b;
		font-variant-numeric: tabular-nums;
	}

	.progress-bar-container {
		width: 100%;
		height: 0.5rem;
		background: #e2e8f0;
		border-radius: 9999px;
		overflow: hidden;
	}

	.progress-bar-fill {
		height: 100%;
		background: #3b82f6;
		border-radius: 9999px;
		transition: width 0.3s ease-out;
	}

	/* Indeterminate animation when the total size is unknown. */
	.indeterminate-fill {
		width: 40%;
		animation: indeterminate 1.2s ease-in-out infinite;
	}

	@keyframes indeterminate {
		0% {
			transform: translateX(-100%);
		}
		100% {
			transform: translateX(250%);
		}
	}

	.progress-detail {
		margin-top: 0.25rem;
		font-size: 0.75rem;
		color: var(--color-text-muted);
		text-align: right;
		font-variant-numeric: tabular-nums;
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}

	@media (max-width: 480px) {
		.progress-header {
			flex-direction: column;
			align-items: flex-start;
			gap: 0.125rem;
		}

		.percentage-text {
			font-size: 0.8125rem;
		}
	}
</style>
