<script lang="ts">
	import { onDestroy, tick } from 'svelte';
	import { api, type ApiError, type GedcomImport } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import BranchImportBlocked from '#lib/components/import/BranchImportBlocked.svelte';
	import ImportProgress from '#lib/components/import/ImportProgress.svelte';
	import { importFailure } from '#lib/components/import/importFailure.js';
	import { findStartedImport, latestImportId } from '#lib/components/import/findStartedImport.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';

	interface Props {
		onComplete: (data: { personCount: number }) => void;
		onBack: () => void;
	}

	let { onComplete, onBack }: Props = $props();

	let file: File | null = $state(null);
	// The upload is on its way; the server has not started the import yet.
	let starting = $state(false);
	// The import started here. It runs on the server, and this step follows
	// it as the import page does (#2120, #2123).
	let job = $state<GedcomImport | null>(null);
	// Why a file was refused before an import started.
	let refusal: string | null = $state(null);
	// The last check on a running import failed; it goes on regardless.
	let followFailed = $state(false);
	let dragOver = $state(false);

	const running = $derived(job?.state === 'running' ? job : null);
	const result = $derived(job?.state === 'completed' ? (job.result ?? null) : null);
	const error = $derived(refusal ?? importFailure(job));

	// GEDCOM import always writes the mainline; withdraw it on a branch (#825).
	const importBlockedByBranch = $derived(activeBranch.id !== null);

	const FOLLOW_INTERVAL_MS = 1000;
	let followTimer: ReturnType<typeof setTimeout> | undefined;
	let destroyed = false;
	// The headings that take focus when they replace the control that had it;
	// the step's own heading when the import ends without a result.
	let stepHeading: HTMLElement | undefined = $state();
	let runningHeading: HTMLElement | undefined = $state();
	let resultHeading: HTMLElement | undefined = $state();

	/** Ask how the import id is getting on until it ends. */
	function follow(id: string) {
		clearTimeout(followTimer);
		followTimer = setTimeout(async () => {
			// An answer for an import the step no longer shows is dropped.
			const stale = () => destroyed || job?.id !== id;
			try {
				const latest = await api.getGedcomImport(id);
				if (stale()) return;
				job = latest;
				followFailed = false;
			} catch (e) {
				if (stale()) return;
				if ((e as ApiError).status === 404) {
					// The server no longer knows the import, as after a restart
					// that kept no reports: show the latest it knows instead.
					followFailed = false;
					await showLatestInstead();
					return;
				}
				followFailed = true;
			}
			if (job?.state === 'running') {
				follow(id);
				return;
			}
			const hadFocus = runningHeading !== undefined && document.activeElement === runningHeading;
			if (hadFocus) {
				await tick();
				(resultHeading ?? stepHeading)?.focus();
			}
		}, FOLLOW_INTERVAL_MS);
	}

	/** Show the latest import the server knows of in place of the one shown. */
	async function showLatestInstead() {
		const forgotten = job?.id;
		let latest: GedcomImport | null = null;
		try {
			latest = await api.getLatestGedcomImport();
		} catch {
			// The step works without it: it offers the file again.
		}
		// An import started meanwhile is not replaced.
		if (destroyed || starting || job?.id !== forgotten) return;
		job = latest;
		if (latest?.state === 'running') follow(latest.id);
	}

	onDestroy(() => {
		destroyed = true;
		clearTimeout(followTimer);
	});

	function handleFileSelect(e: Event) {
		const input = e.target as HTMLInputElement;
		if (input.files && input.files.length > 0) {
			const selected = input.files[0];
			const name = selected.name.toLowerCase();
			if (name.endsWith('.ged') || name.endsWith('.gedcom')) {
				file = selected;
				job = null;
				refusal = null;
			} else {
				refusal = 'Please select a GEDCOM file (.ged or .gedcom)';
			}
		}
	}

	function handleDrop(e: DragEvent) {
		e.preventDefault();
		dragOver = false;
		if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
			const droppedFile = e.dataTransfer.files[0];
			if (droppedFile.name.toLowerCase().endsWith('.ged') || droppedFile.name.toLowerCase().endsWith('.gedcom')) {
				file = droppedFile;
				job = null;
				refusal = null;
			} else {
				refusal = 'Please select a GEDCOM file (.ged or .gedcom)';
			}
		}
	}

	function handleDragOver(e: DragEvent) {
		e.preventDefault();
		dragOver = true;
	}

	function handleDragLeave() {
		dragOver = false;
	}

	function clearFile() {
		file = null;
		job = null;
		refusal = null;
	}

	async function importFile() {
		if (!file || importBlockedByBranch) return;
		starting = true;
		refusal = null;
		job = null;
		// The file this start sends, though the picker may change meanwhile.
		const submitted = file;
		const before = await latestImportId();

		try {
			job = await api.startGedcomImport(submitted);
			if (job.state === 'running') follow(job.id);
			// The pressed button is gone: the import's own view takes focus.
			await tick();
			(runningHeading ?? resultHeading ?? stepHeading)?.focus();
		} catch (e) {
			const status = (e as ApiError).status;
			// A lost connection or a proxy's timeout does not say the server
			// refused the upload: the import may have started. Find out
			// before offering the same file again, which would import it twice.
			if (status === undefined || status >= 500) {
				const started = await findStartedImport(submitted.name, before);
				if (started === 'unknown') {
					refusal =
						'The connection failed, so it is not known whether the import started. Check the last import on the Import & Export page before you try again.';
				} else if (started) {
					job = started;
					if (started.state === 'running') follow(started.id);
					await tick();
					(runningHeading ?? resultHeading ?? stepHeading)?.focus();
					return;
				} else {
					refusal = (e as { message?: string }).message || 'Import failed';
				}
			} else {
				refusal = (e as { message?: string }).message || 'Import failed';
			}
		} finally {
			starting = false;
		}
	}
</script>

<div class="import-step">
	<button class="back-btn" onclick={onBack}>&larr; Back</button>

	<h2 tabindex="-1" bind:this={stepHeading}>Import GEDCOM File</h2>
	<p class="description">Upload your existing family tree data from a GEDCOM file (5.5, 5.5.1 or 7.0).</p>

	{#if importBlockedByBranch}
		<BranchImportBlocked />
	{:else if running}
		<div class="running" data-testid="import-running">
			<h3 tabindex="-1" bind:this={runningHeading}>Importing "{running.filename}"</h3>
			<p class="description">
				The import runs on the server: you can leave this page, and the Import &amp; Export page
				shows how it ended.
			</p>
			{#if running.progress}
				<ImportProgress progress={running.progress} />
			{/if}
			{#if followFailed}
				<p class="follow-failed" role="status">
					Could not reach the server to check on the import. It goes on there; this page keeps
					trying.
				</p>
			{/if}
		</div>
	{:else if result}
		<div class="result">
			<h3 tabindex="-1" bind:this={resultHeading}>Import Successful!</h3>
			<div class="stats">
				<div class="stat">
					<span class="value">{result.persons_imported}</span>
					<span class="label">People imported</span>
				</div>
				<div class="stat">
					<span class="value">{result.families_imported}</span>
					<span class="label">Families imported</span>
				</div>
				<div class="stat">
					<span class="value">{result.media_imported}</span>
					<span class="label">Media imported</span>
				</div>
			</div>

			{#if result.warnings && result.warnings.length > 0}
				<div class="warnings">
					<h4>Warnings ({result.warnings.length})</h4>
					<ul>
						{#each result.warnings.slice(0, 5) as warning}
							<li>Line {warning.line}: {warning.message}</li>
						{/each}
						{#if result.warnings.length > 5}
							<li class="more">...and {result.warnings.length - 5} more</li>
						{/if}
					</ul>
				</div>
			{/if}

			<Button size="lg" onclick={() => onComplete({ personCount: result?.persons_imported ?? 0 })} class="w-full mt-4">
				Continue
			</Button>
		</div>
	{:else}
		<div
			class="drop-zone"
			class:drag-over={dragOver}
			ondrop={handleDrop}
			ondragover={handleDragOver}
			ondragleave={handleDragLeave}
			role="region"
			aria-label={file ? `Selected file: ${file.name}` : 'GEDCOM file drop zone'}
		>
			{#if file}
				<div class="file-info">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
						<polyline points="14 2 14 8 20 8" />
					</svg>
					<span class="file-name">{file.name}</span>
					<span class="file-size">({(file.size / 1024).toFixed(1)} KB)</span>
					<button class="remove-btn" onclick={clearFile} aria-label="Remove selected file">&times;</button>
				</div>
			{:else}
				<svg class="upload-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
					<polyline points="17 8 12 3 7 8" />
					<line x1="12" y1="3" x2="12" y2="15" />
				</svg>
				<p>Drag and drop a GEDCOM file here, or</p>
				<label class="file-label">
					<input type="file" accept=".ged,.gedcom" onchange={handleFileSelect} hidden />
					Browse Files
				</label>
			{/if}
		</div>

		{#if error}
			<p class="error-message" role="alert">{error}</p>
		{/if}

		{#if file}
			<Button size="lg" onclick={importFile} disabled={starting} class="w-full mt-4">
				{#if starting}
					<span class="spinner"></span>
					Uploading...
				{:else}
					Import File
				{/if}
			</Button>
		{/if}
	{/if}
</div>

<style>
	.import-step {
		max-width: 540px;
		margin: 0 auto;
	}

	.back-btn {
		background: none;
		border: none;
		padding: 0;
		font-size: 0.875rem;
		color: var(--color-text-muted);
		cursor: pointer;
		margin-bottom: 1rem;
		font-family: inherit;
	}

	.back-btn:hover {
		color: var(--color-link);
	}

	h2 {
		margin: 0 0 0.5rem;
		font-size: 1.5rem;
		color: #1e293b;
	}

	.description {
		margin: 0 0 1.5rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.drop-zone {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		padding: 2.5rem;
		border: 2px dashed #cbd5e1;
		border-radius: 8px;
		background: #f8fafc;
		transition: all 0.15s;
	}

	.drop-zone.drag-over {
		border-color: #3b82f6;
		background: #eff6ff;
	}

	.upload-icon {
		width: 3rem;
		height: 3rem;
		color: var(--color-text-muted);
		margin-bottom: 1rem;
	}

	.drop-zone p {
		margin: 0 0 0.75rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.file-label {
		display: inline-block;
		padding: 0.625rem 1.25rem;
		background: white;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		font-size: 0.875rem;
		font-weight: 500;
		color: #475569;
		cursor: pointer;
		transition: all 0.15s;
	}

	.file-label:hover {
		background: #f1f5f9;
		border-color: #94a3b8;
	}

	.file-info {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.file-info svg {
		width: 1.5rem;
		height: 1.5rem;
		color: #3b82f6;
	}

	.file-name {
		font-weight: 500;
		color: #1e293b;
	}

	.file-size {
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.remove-btn {
		margin-left: 0.5rem;
		width: 1.5rem;
		height: 1.5rem;
		border: none;
		background: #f1f5f9;
		border-radius: 50%;
		font-size: 1rem;
		color: var(--color-text-muted);
		cursor: pointer;
		line-height: 1;
	}

	.remove-btn:hover {
		background: #e2e8f0;
		color: #1e293b;
	}

	.error-message {
		color: #dc2626;
		font-size: 0.875rem;
		margin: 1rem 0 0;
		text-align: center;
	}

	.spinner {
		width: 1rem;
		height: 1rem;
		border: 2px solid rgba(255, 255, 255, 0.3);
		border-top-color: white;
		border-radius: 50%;
		animation: spin 0.6s linear infinite;
	}

	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}

	.running h3 {
		margin: 0 0 0.25rem;
		font-size: 1rem;
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.follow-failed {
		margin-top: 0.75rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.result {
		padding: 1.5rem;
		background: #f0fdf4;
		border: 1px solid #86efac;
		border-radius: 8px;
	}

	.result h3 {
		margin: 0 0 1rem;
		color: #166534;
		font-size: 1.125rem;
	}

	.stats {
		display: flex;
		flex-wrap: wrap;
		gap: 1rem 2rem;
		margin-bottom: 1rem;
	}

	.stat {
		display: flex;
		flex-direction: column;
	}

	.stat .value {
		font-size: 1.5rem;
		font-weight: 700;
		color: #166534;
	}

	.stat .label {
		font-size: 0.8125rem;
		color: #15803d;
	}

	.warnings {
		margin-top: 1rem;
		padding: 1rem;
		background: white;
		border-radius: 6px;
	}

	.warnings h4 {
		margin: 0 0 0.5rem;
		font-size: 0.875rem;
		color: #a16207;
	}

	.warnings ul {
		margin: 0;
		padding: 0 0 0 1.25rem;
		font-size: 0.8125rem;
	}

	.warnings li {
		color: #854d0e;
	}

	.more {
		font-style: italic;
		color: var(--color-text-muted);
	}

	/* High contrast mode */
	:global(body.high-contrast) h2 {
		color: var(--color-text);
	}

	:global(body.high-contrast) .description {
		color: var(--color-text-muted);
	}

	:global(body.high-contrast) .drop-zone {
		background: var(--color-bg-secondary);
		border-color: var(--a11y-color-border);
	}

	:global(body.high-contrast) .drop-zone.drag-over {
		border-color: var(--color-focus-ring);
	}

	:global(body.high-contrast) .file-name {
		color: var(--color-text);
	}

	:global(body.high-contrast) .back-btn {
		color: var(--color-text-muted);
	}

	:global(body.high-contrast) .back-btn:hover {
		color: var(--color-focus-ring);
	}

	:global(body.high-contrast) .result {
		background: var(--color-bg-secondary);
		border-color: var(--a11y-color-border);
	}

	:global(body.high-contrast) .result h3 {
		color: var(--color-text);
	}

	:global(body.high-contrast) .stat .value {
		color: var(--color-text);
	}

	:global(body.high-contrast) .stat .label {
		color: var(--color-text-muted);
	}
</style>
