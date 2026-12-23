<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { can } from '#lib/stores/access.svelte.js';
	import { api, type ApiError, type GedcomImport } from '#lib/api/client.js';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ImportProgressBar from '#lib/components/import/ImportProgress.svelte';
	import ImportIssues from '#lib/components/import/ImportIssues.svelte';
	import ImportNotKept from '#lib/components/import/ImportNotKept.svelte';
	import { importFailure } from '#lib/components/import/importFailure.js';
	import { findStartedImport, latestImportId } from '#lib/components/import/findStartedImport.js';
	import { importFollower } from '#lib/components/import/importFollower.js';
	import BranchImportBlocked from '#lib/components/import/BranchImportBlocked.svelte';
	import RoleNotice from '#lib/components/auth/RoleNotice.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';

	/**
	 * GEDCOM import always writes the mainline, so it is withdrawn while a
	 * research branch is active (#825) — see BranchImportBlocked.
	 */
	const importBlockedByBranch = $derived(activeBranch.id !== null);

	let file: File | null = $state(null);
	// The upload is on its way; the server has not started the import yet.
	let starting = $state(false);
	/**
	 * The import shown: one running, or the last one, which may have ended
	 * while the page was closed. It runs on the server, apart from this page
	 * (#2120), which follows it by asking how it is getting on.
	 */
	let job = $state<GedcomImport | null>(null);
	// Why a file was refused before an import started.
	let error: string | null = $state(null);
	// The last check on a running import failed; it goes on regardless.
	let followFailed = $state(false);
	/**
	 * Show the full result of a completed import. An import that ended while
	 * the page followed it shows it at once; one that had ended before the
	 * page opened is summed up above the upload, its result a click away.
	 */
	let showResult = $state(false);
	let dragOver = $state(false);

	const running = $derived(job?.state === 'running' ? job : null);
	const result = $derived(job?.state === 'completed' ? (job.result ?? null) : null);
	const failure = $derived(importFailure(job));

	let destroyed = false;
	// The headings of the running import and of the result, which take focus
	// when they replace the control that had it.
	let runningHeading: HTMLElement | undefined = $state();
	let resultHeading: HTMLElement | undefined = $state();

	const follower = importFollower({
		shown: () => job,
		show: (latest) => (job = latest),
		starting: () => starting,
		followFailed: (failed) => (followFailed = failed),
		ended: async () => {
			const hadFocus = runningHeading !== undefined && document.activeElement === runningHeading;
			showResult = true;
			if (hadFocus) {
				await tick();
				(resultHeading ?? document.querySelector<HTMLElement>('.import-section h2'))?.focus();
			}
		}
	});

	async function viewResult() {
		showResult = true;
		await tick();
		resultHeading?.focus();
	}

	onMount(async () => {
		if (!can('owner')) return;
		try {
			const latest = await api.getLatestGedcomImport();
			if (destroyed || !latest || job || starting) return;
			job = latest;
			if (latest.state === 'running') follower.follow(latest.id);
		} catch {
			// The page works without it: it offers a new import.
		}
	});

	onDestroy(() => {
		destroyed = true;
		follower.stop();
	});

	function plural(n: number, one: string, many: string): string {
		return `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`;
	}

	function formatWhen(iso: string): string {
		return new Date(iso).toLocaleString('en-US', { dateStyle: 'medium', timeStyle: 'short' });
	}

	const NOT_GEDCOM_FILE = 'Please select a GEDCOM file (.ged or .gedcom)';

	/** The import accepts GEDCOM text files only (no zip or .gdz archives). */
	function isGedcomFile(f: File): boolean {
		return /\.(ged|gedcom)$/i.test(f.name);
	}

	function handleFileSelect(e: Event) {
		const input = e.target as HTMLInputElement;
		if (input.files && input.files.length > 0) {
			job = null;
			if (isGedcomFile(input.files[0])) {
				file = input.files[0];
				error = null;
			} else {
				file = null;
				error = NOT_GEDCOM_FILE;
			}
			// Let the same file be picked again after a rejection.
			input.value = '';
		}
	}

	function handleDrop(e: DragEvent) {
		e.preventDefault();
		dragOver = false;
		if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
			const droppedFile = e.dataTransfer.files[0];
			if (isGedcomFile(droppedFile)) {
				file = droppedFile;
				job = null;
				error = null;
			} else {
				error = NOT_GEDCOM_FILE;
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

	async function importFile() {
		if (!file || importBlockedByBranch) return;
		starting = true;
		error = null;
		job = null;
		// The file this start sends, though the picker may change meanwhile.
		const submitted = file;
		const before = await latestImportId();

		try {
			job = await api.startGedcomImport(submitted);
			if (job.state === 'running') {
				follower.follow(job.id);
			} else {
				showResult = true;
			}
			// The pressed button is gone: the import's own view takes focus.
			await tick();
			(runningHeading ?? resultHeading)?.focus();
		} catch (e) {
			const status = (e as ApiError).status;
			// A lost connection or a proxy's timeout does not say the server
			// refused the upload: the import may have started. Find out
			// before offering the same file again, which would import it twice.
			if (status === undefined || status >= 500) {
				const started = await findStartedImport(submitted.name, before);
				if (started === 'unknown') {
					error =
						'The connection failed, so it is not known whether the import started. Reload this page to see the last import before you try again.';
				} else if (started) {
					job = started;
					if (started.state === 'running') {
						follower.follow(started.id);
					} else {
						showResult = true;
					}
					return;
				} else {
					error = (e as { message?: string }).message || 'Import failed';
				}
			} else {
				error = (e as { message?: string }).message || 'Import failed';
			}
		} finally {
			starting = false;
		}
	}

	function reset() {
		follower.cancel();
		file = null;
		job = null;
		error = null;
		showResult = false;
	}
</script>

<svelte:head>
	<title>Import | My Family</title>
</svelte:head>

<div class="import-page">
	<PageHeader title="Import" />

	<div class="content">
		<section class="import-section">
			<h2 tabindex="-1">Import GEDCOM File</h2>
			<p class="description">
				Import your family tree data from a GEDCOM file (5.5, 5.5.1 or 7.0). This will add all individuals and
				families to your database.
			</p>

			{#if !can('owner')}
				<RoleNotice action="Importing GEDCOM" required="owner" />
				{#if can('editor')}
					<p class="export-link">
						To download the tree instead, go to <a href="/export">Export</a>.
					</p>
				{/if}
			{:else if importBlockedByBranch}
				<BranchImportBlocked />
			{:else if running}
				<div class="running" data-testid="import-running">
					<h3 tabindex="-1" bind:this={runningHeading}>Importing "{running.filename}"</h3>
					<p class="description">
						The import runs on the server: you can leave this page, and it shows how the import
						ended when you come back.
					</p>
					{#if running.progress}
						<div class="import-progress-wrap">
							<ImportProgressBar progress={running.progress} />
						</div>
					{/if}
					{#if followFailed}
						<p class="follow-failed" role="status">
							Could not reach the server to check on the import. It goes on there; this page keeps
							trying.
						</p>
					{/if}
				</div>
			{:else if result && job && showResult}
				<div class="result" class:success={result.success}>
					<h3 tabindex="-1" bind:this={resultHeading}>
						{result.success ? 'Import Successful!' : 'Import Completed with Issues'}
					</h3>
					<p class="result-meta">
						"{job.filename}"{#if job.finished_at}, finished {formatWhen(job.finished_at)}{/if}
					</p>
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

					<ImportNotKept notKept={result.not_kept} failed={(result.errors?.length ?? 0) > 0} />

					<ImportIssues kind="warning" issues={result.warnings ?? []} />
					<ImportIssues kind="error" issues={result.errors ?? []} />

					<div class="result-actions">
						<Button variant="outline" onclick={reset}>Import Another</Button>
						<Button href="/persons">View People</Button>
					</div>
				</div>
			{:else}
				{#if result && job}
					<div class="last-import" data-testid="last-import">
						<p>
							Last import: "{job.filename}"{#if job.finished_at}, finished {formatWhen(
									job.finished_at
								)}{/if}. {plural(result.persons_imported, 'person', 'people')}, {plural(
								result.families_imported,
								'family',
								'families'
							)} and {plural(result.media_imported, 'media item', 'media items')} imported{#if result.errors?.length}, with {plural(
									result.errors.length,
									'error',
									'errors'
								)}{/if}.
						</p>
						<Button variant="outline" size="sm" onclick={viewResult}>View result</Button>
					</div>
				{/if}
					<div
					class="drop-zone"
					class:drag-over={dragOver}
					ondrop={handleDrop}
					ondragover={handleDragOver}
					ondragleave={handleDragLeave}
					role="region"
					aria-label={file ? `Selected file: ${file.name}` : 'GEDCOM file drop zone - drag and drop files here or use the browse button'}
				>
					{#if file}
						<div class="file-info">
							<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
								<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
								<polyline points="14 2 14 8 20 8" />
							</svg>
							<span class="file-name">{file.name}</span>
							<span class="file-size">({(file.size / 1024).toFixed(1)} KB)</span>
							<button class="remove-btn" onclick={reset} aria-label="Remove selected file">&times;</button>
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

				{#if error || failure}
					<p class="error-message" role="alert">{error ?? failure}</p>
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
		</section>
	</div>
</div>

<style>
	.import-page {
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.content {
		display: flex;
		flex-direction: column;
		gap: 2rem;
		margin-top: 1.5rem;
	}

	section {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	h2 {
		margin: 0 0 0.5rem;
		font-size: 1.125rem;
		color: #1e293b;
	}

	.description {
		margin: 0 0 1.5rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.export-link {
		margin: 1rem 0 0;
		font-size: 0.875rem;
	}

	.export-link a {
		color: var(--color-link);
		text-decoration: underline;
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

	.running h3 {
		margin: 0 0 0.25rem;
		font-size: 1rem;
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.result-meta {
		margin: -0.5rem 0 1rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
		overflow-wrap: anywhere;
	}

	.last-import {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem;
		margin-bottom: 1rem;
		padding: 0.75rem 1rem;
		border: 1px solid var(--color-border);
		border-radius: 8px;
		font-size: 0.875rem;
		overflow-wrap: anywhere;
	}

	.last-import p {
		margin: 0;
		flex: 1 1 16rem;
	}

	.follow-failed {
		margin-top: 0.75rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.import-progress-wrap {
		margin-top: 1rem;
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

	.result-actions {
		display: flex;
		gap: 0.75rem;
		margin-top: 1.5rem;
	}
</style>
