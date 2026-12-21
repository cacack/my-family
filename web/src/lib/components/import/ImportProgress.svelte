<script lang="ts">
	import type { GedcomImportProgress } from '#lib/api/client.js';

	interface Props {
		progress: GedcomImportProgress;
	}

	let { progress }: Props = $props();

	type StepName = GedcomImportProgress['steps'][number]['name'];

	// What each step of the import is called in the list of steps (#2123).
	const STEP_LABELS: Record<StepName, string> = {
		reading: 'Reading the file',
		repositories: 'Repositories',
		sources: 'Sources',
		persons: 'People',
		families: 'Families',
		citations: 'Citations',
		events: 'Events',
		attributes: 'Attributes',
		notes: 'Notes',
		submitters: 'Submitters',
		associations: 'Associations',
		lds_ordinances: 'LDS ordinances',
		media: 'Media',
		checking: 'Checking what was kept'
	};

	function doing(name: StepName): string {
		if (name === 'reading' || name === 'checking') return STEP_LABELS[name];
		return `Storing ${STEP_LABELS[name].toLowerCase()}`;
	}

	const running = $derived(progress.steps.find((s) => s.state === 'running'));
	// Said of the step under way, in the header and to assistive technology.
	const now = $derived(running ? doing(running.name) : 'Finishing the import');
	// The percentage is absent for a step with no count to report (the final
	// check), and the bar then shows the step under way without a value.
	const percent = $derived(progress.percent);

	function count(n: number): string {
		return n.toLocaleString('en-US');
	}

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

	/** A step's count: bytes read, records stored, or none for the check. */
	function stepCount(step: GedcomImportProgress['steps'][number]): string {
		if (step.name === 'checking') return '';
		if (step.name === 'reading') {
			if (step.state === 'done' || step.total < 0) return formatBytes(step.done);
			return `${formatBytes(step.done)} of ${formatBytes(step.total)}`;
		}
		if (step.state === 'running') return `${count(step.done)} of ${count(step.total)}`;
		return count(step.total);
	}

	/** The server's estimate of the seconds left to store the records, in words. */
	function timeLeft(seconds: number): string {
		if (seconds < 60) return 'Less than a minute';
		const minutes = Math.ceil(seconds / 60);
		if (minutes < 60) return `About ${minutes} ${minutes === 1 ? 'minute' : 'minutes'}`;
		const hours = Math.floor(minutes / 60);
		const rest = minutes % 60;
		const h = `${hours} ${hours === 1 ? 'hour' : 'hours'}`;
		return rest === 0 ? `About ${h}` : `About ${h} ${rest} ${rest === 1 ? 'minute' : 'minutes'}`;
	}
</script>

<div class="import-progress">
	<div class="progress-header">
		<span class="phase-text">{now}</span>
		{#if percent !== undefined}
			<span class="percentage-text">{percent}%</span>
		{/if}
	</div>
	<div
		class="progress-bar-container"
		class:indeterminate={percent === undefined}
		role="progressbar"
		aria-label="Import progress"
		aria-valuemin={0}
		aria-valuemax={100}
		aria-valuenow={percent}
		aria-valuetext={percent === undefined ? now : `${percent}%, ${now.toLowerCase()}`}
	>
		{#if percent !== undefined}
			<div class="progress-bar-fill" style="width: {percent}%"></div>
		{:else}
			<div class="progress-bar-fill indeterminate-fill"></div>
		{/if}
	</div>
	{#if progress.storing_seconds_remaining !== undefined}
		<p class="estimate" data-testid="import-estimate">
			{timeLeft(progress.storing_seconds_remaining)} left to store the records (estimate)
		</p>
	{/if}

	<!-- Announced when the step changes, not on every record. -->
	<div class="sr-only" role="status" aria-live="polite" aria-atomic="true">{now}</div>

	<ol class="steps" aria-label="Import steps">
		{#each progress.steps as step (step.name)}
			<li
				class="step {step.state}"
				aria-current={step.state === 'running' ? 'step' : undefined}
			>
				<span class="mark" aria-hidden="true">
					{#if step.state === 'done'}✓{:else if step.state === 'running'}●{:else}○{/if}
				</span>
				<span class="step-label">{STEP_LABELS[step.name]}</span>
				<span class="step-count">{stepCount(step)}</span>
				<span class="sr-only">
					{step.state === 'done' ? 'done' : step.state === 'running' ? 'in progress' : 'to do'}
				</span>
			</li>
		{/each}
	</ol>

	{#if progress.failures > 0}
		<p class="failures" data-testid="import-failures">
			{count(progress.failures)}
			{progress.failures === 1 ? 'error' : 'errors'} so far{#if progress.last_failure}. Latest: {progress.last_failure}{/if}
		</p>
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
		gap: 0.5rem;
		margin-bottom: 0.375rem;
	}

	.phase-text {
		font-size: 0.875rem;
		font-weight: 500;
		color: var(--color-text);
	}

	.percentage-text {
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text);
		font-variant-numeric: tabular-nums;
	}

	.progress-bar-container {
		width: 100%;
		height: 0.5rem;
		background: var(--color-muted);
		border-radius: 9999px;
		overflow: hidden;
	}

	.progress-bar-fill {
		height: 100%;
		background: var(--color-primary);
		border-radius: 9999px;
		transition: width 0.3s ease-out;
	}

	/* A step with no count to report (the final check). */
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

	@media (prefers-reduced-motion: reduce) {
		.indeterminate-fill {
			animation: none;
			width: 100%;
			opacity: 0.4;
		}
	}

	.estimate {
		margin: 0.375rem 0 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.steps {
		list-style: none;
		margin: 0.75rem 0 0;
		padding: 0;
		font-size: 0.8125rem;
	}

	.step {
		display: grid;
		grid-template-columns: 1.25rem 1fr auto;
		gap: 0.25rem;
		padding: 0.125rem 0;
		color: var(--color-text-muted);
	}

	.step.running {
		color: var(--color-text);
		font-weight: 600;
	}

	.step.done .mark {
		color: var(--color-success);
	}

	.step-count {
		font-variant-numeric: tabular-nums;
		text-align: right;
	}

	.failures {
		margin: 0.75rem 0 0;
		font-size: 0.8125rem;
		color: var(--color-destructive);
		overflow-wrap: anywhere;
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
</style>
