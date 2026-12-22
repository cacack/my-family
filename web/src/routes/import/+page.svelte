<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { can } from '#lib/stores/access.svelte.js';
	import { api, type ApiError, type GedcomImport } from '#lib/api/client.js';
	import { ExportButton } from '#lib/components/export/index.js';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ImportProgressBar from '#lib/components/import/ImportProgress.svelte';
	import ImportNotKept from '#lib/components/import/ImportNotKept.svelte';
	import BranchImportBlocked from '#lib/components/import/BranchImportBlocked.svelte';
	import MainlineNotice from '#lib/components/MainlineNotice.svelte';
	import RoleNotice from '#lib/components/auth/RoleNotice.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';

	/**
	 * GEDCOM import always writes the mainline, so it is withdrawn while a
	 * research branch is active (#825) — see BranchImportBlocked. Exports stay
	 * available but are labelled: they cover the mainline too.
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
	// Bumped after each import so the export panel re-reads its record counts.
	let importCount = $state(0);

	const running = $derived(job?.state === 'running' ? job : null);
	const result = $derived(job?.state === 'completed' ? (job.result ?? null) : null);
	const failure = $derived.by(() => {
		if (job?.state !== 'failed') return null;
		const message = job.error?.message ?? 'Import failed';
		if (job.error?.code === 'import_incomplete') {
			return `The import of "${job.filename}" was interrupted: the server stopped before it finished. The records it stored stay in the tree, and importing the file again adds every record again, so empty the tree in Settings or restore a backup before you retry.`;
		}
		// The parser's own wording means nothing to most people.
		return message.startsWith('failed to parse GEDCOM')
			? `"${job.filename}" could not be read as a GEDCOM file. Check that it is a GEDCOM export from your genealogy software.`
			: message;
	});

	const FOLLOW_INTERVAL_MS = 1000;
	let followTimer: ReturnType<typeof setTimeout> | undefined;
	let destroyed = false;
	// The headings of the running import and of the result, which take focus
	// when they replace the control that had it.
	let runningHeading: HTMLElement | undefined = $state();
	let resultHeading: HTMLElement | undefined = $state();

	/** Ask how the import id is getting on until it ends. */
	function follow(id: string) {
		clearTimeout(followTimer);
		followTimer = setTimeout(async () => {
			// An answer for an import the page no longer shows is dropped.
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
			showResult = true;
			importCount++;
			if (hadFocus) {
				await tick();
				(resultHeading ?? document.querySelector<HTMLElement>('.import-section h2'))?.focus();
			}
		}, FOLLOW_INTERVAL_MS);
	}

	async function viewResult() {
		showResult = true;
		await tick();
		resultHeading?.focus();
	}

	/** Show the latest import the server knows of in place of the one shown. */
	async function showLatestInstead() {
		const forgotten = job?.id;
		let latest: GedcomImport | null = null;
		try {
			latest = await api.getLatestGedcomImport();
		} catch {
			// The page works without it: it offers a new import.
		}
		// An import started meanwhile is not replaced.
		if (destroyed || starting || job?.id !== forgotten) return;
		job = latest;
		if (latest?.state === 'running') follow(latest.id);
	}

	onMount(async () => {
		if (!can('owner')) return;
		try {
			const latest = await api.getLatestGedcomImport();
			if (destroyed || !latest || job || starting) return;
			job = latest;
			if (latest.state === 'running') follow(latest.id);
		} catch {
			// The page works without it: it offers a new import.
		}
	});

	onDestroy(() => {
		destroyed = true;
		clearTimeout(followTimer);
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

	// Export state
	type EntityType = 'tree' | 'persons' | 'families' | 'sources' | 'citations' | 'events' | 'attributes';
	type ExportFormat = 'json' | 'csv';

	let exportEntityType: EntityType = $state('tree');
	let exportFormat: ExportFormat = $state('json');
	let exporting = $state(false);
	let exportError: string | null = $state(null);

	// Available fields for CSV export
	const personFields = [
		{ id: 'id', label: 'ID' },
		{ id: 'given_name', label: 'Given Name' },
		{ id: 'surname', label: 'Surname' },
		{ id: 'full_name', label: 'Full Name' },
		{ id: 'gender', label: 'Gender' },
		{ id: 'birth_date', label: 'Birth Date' },
		{ id: 'birth_place', label: 'Birth Place' },
		{ id: 'death_date', label: 'Death Date' },
		{ id: 'death_place', label: 'Death Place' },
		{ id: 'notes', label: 'Notes' }
	];

	const familyFields = [
		{ id: 'id', label: 'ID' },
		{ id: 'partner1_given_name', label: 'Partner 1 Given Name' },
		{ id: 'partner1_surname', label: 'Partner 1 Surname' },
		{ id: 'partner2_given_name', label: 'Partner 2 Given Name' },
		{ id: 'partner2_surname', label: 'Partner 2 Surname' },
		{ id: 'relationship_type', label: 'Relationship Type' },
		{ id: 'marriage_date', label: 'Marriage Date' },
		{ id: 'marriage_place', label: 'Marriage Place' },
		{ id: 'marriage_type_detail', label: 'Marriage Type' },
		{ id: 'marriage_notes', label: 'Marriage Notes' },
		{ id: 'child_count', label: 'Child Count' },
		{ id: 'notes', label: 'Notes' }
	];

	const sourceFields = [
		{ id: 'id', label: 'ID' },
		{ id: 'source_type', label: 'Type' },
		{ id: 'title', label: 'Title' },
		{ id: 'author', label: 'Author' },
		{ id: 'publisher', label: 'Publisher' },
		{ id: 'publish_date', label: 'Publish Date' },
		{ id: 'url', label: 'URL' },
		{ id: 'repository_name', label: 'Repository' },
		{ id: 'collection_name', label: 'Collection' },
		{ id: 'call_number', label: 'Call Number' },
		{ id: 'citation_count', label: 'Citation Count' },
		{ id: 'notes', label: 'Notes' }
	];

	const citationFields = [
		{ id: 'id', label: 'ID' },
		{ id: 'source_id', label: 'Source ID' },
		{ id: 'source_title', label: 'Source Title' },
		{ id: 'fact_type', label: 'Fact Type' },
		{ id: 'fact_owner_id', label: 'Fact Owner' },
		{ id: 'fact_id', label: 'Cited Event or Attribute' },
		{ id: 'page', label: 'Page' },
		{ id: 'volume', label: 'Volume' },
		{ id: 'source_quality', label: 'Source Quality' },
		{ id: 'informant_type', label: 'Informant Type' },
		{ id: 'evidence_type', label: 'Evidence Type' },
		{ id: 'quoted_text', label: 'Quoted Text' },
		{ id: 'analysis', label: 'Analysis' }
	];

	const eventFields = [
		{ id: 'id', label: 'ID' },
		{ id: 'owner_type', label: 'Owner Type' },
		{ id: 'owner_id', label: 'Owner ID' },
		{ id: 'fact_type', label: 'Event Type' },
		{ id: 'type_detail', label: 'Event Type Detail' },
		{ id: 'date', label: 'Date' },
		{ id: 'place', label: 'Place' },
		{ id: 'description', label: 'Description' },
		{ id: 'cause', label: 'Cause' },
		{ id: 'age', label: 'Age' },
		{ id: 'research_status', label: 'Research Status' }
	];

	const attributeFields = [
		{ id: 'id', label: 'ID' },
		{ id: 'person_id', label: 'Person ID' },
		{ id: 'fact_type', label: 'Attribute Type' },
		{ id: 'value', label: 'Value' },
		{ id: 'date', label: 'Date' },
		{ id: 'place', label: 'Place' }
	];

	// Selected fields (default all selected)
	let selectedPersonFields: Set<string> = $state(new Set(personFields.map((f) => f.id)));
	let selectedFamilyFields: Set<string> = $state(new Set(familyFields.map((f) => f.id)));
	let selectedSourceFields: Set<string> = $state(new Set(sourceFields.map((f) => f.id)));
	let selectedCitationFields: Set<string> = $state(new Set(citationFields.map((f) => f.id)));
	let selectedEventFields: Set<string> = $state(new Set(eventFields.map((f) => f.id)));
	let selectedAttributeFields: Set<string> = $state(new Set(attributeFields.map((f) => f.id)));

	function toggleField(fieldId: string, entityType: EntityType) {
		if (entityType === 'persons') {
			const newSet = new Set(selectedPersonFields);
			if (newSet.has(fieldId)) newSet.delete(fieldId);
			else newSet.add(fieldId);
			selectedPersonFields = newSet;
		} else if (entityType === 'families') {
			const newSet = new Set(selectedFamilyFields);
			if (newSet.has(fieldId)) newSet.delete(fieldId);
			else newSet.add(fieldId);
			selectedFamilyFields = newSet;
		} else if (entityType === 'sources') {
			const newSet = new Set(selectedSourceFields);
			if (newSet.has(fieldId)) newSet.delete(fieldId);
			else newSet.add(fieldId);
			selectedSourceFields = newSet;
		} else if (entityType === 'citations') {
			const newSet = new Set(selectedCitationFields);
			if (newSet.has(fieldId)) newSet.delete(fieldId);
			else newSet.add(fieldId);
			selectedCitationFields = newSet;
		} else if (entityType === 'events') {
			const newSet = new Set(selectedEventFields);
			if (newSet.has(fieldId)) newSet.delete(fieldId);
			else newSet.add(fieldId);
			selectedEventFields = newSet;
		} else if (entityType === 'attributes') {
			const newSet = new Set(selectedAttributeFields);
			if (newSet.has(fieldId)) newSet.delete(fieldId);
			else newSet.add(fieldId);
			selectedAttributeFields = newSet;
		}
	}

	function selectAllFields(entityType: EntityType) {
		if (entityType === 'persons') {
			selectedPersonFields = new Set(personFields.map((f) => f.id));
		} else if (entityType === 'families') {
			selectedFamilyFields = new Set(familyFields.map((f) => f.id));
		} else if (entityType === 'sources') {
			selectedSourceFields = new Set(sourceFields.map((f) => f.id));
		} else if (entityType === 'citations') {
			selectedCitationFields = new Set(citationFields.map((f) => f.id));
		} else if (entityType === 'events') {
			selectedEventFields = new Set(eventFields.map((f) => f.id));
		} else if (entityType === 'attributes') {
			selectedAttributeFields = new Set(attributeFields.map((f) => f.id));
		}
	}

	function selectNoFields(entityType: EntityType) {
		if (entityType === 'persons') {
			selectedPersonFields = new Set();
		} else if (entityType === 'families') {
			selectedFamilyFields = new Set();
		} else if (entityType === 'sources') {
			selectedSourceFields = new Set();
		} else if (entityType === 'citations') {
			selectedCitationFields = new Set();
		} else if (entityType === 'events') {
			selectedEventFields = new Set();
		} else if (entityType === 'attributes') {
			selectedAttributeFields = new Set();
		}
	}

	function getFieldsForEntityType(entityType: EntityType) {
		switch (entityType) {
			case 'persons': return personFields;
			case 'families': return familyFields;
			case 'sources': return sourceFields;
			case 'citations': return citationFields;
			case 'events': return eventFields;
			case 'attributes': return attributeFields;
			default: return [];
		}
	}

	function getSelectedFieldsForEntityType(entityType: EntityType): Set<string> {
		switch (entityType) {
			case 'persons': return selectedPersonFields;
			case 'families': return selectedFamilyFields;
			case 'sources': return selectedSourceFields;
			case 'citations': return selectedCitationFields;
			case 'events': return selectedEventFields;
			case 'attributes': return selectedAttributeFields;
			default: return new Set();
		}
	}

	// The picker's display order, not tick order, so CSV columns stay stable (#1125).
	function getOrderedSelectedFieldIds(entityType: EntityType): string[] {
		const selected = getSelectedFieldsForEntityType(entityType);
		return getFieldsForEntityType(entityType)
			.filter((f) => selected.has(f.id))
			.map((f) => f.id);
	}

	// An empty selection would otherwise export the server's default columns.
	const noFieldsSelected = $derived.by(
		() =>
			exportEntityType !== 'tree' &&
			exportFormat === 'csv' &&
			getSelectedFieldsForEntityType(exportEntityType).size === 0
	);

	function getEntityLabel(entityType: EntityType): string {
		switch (entityType) {
			case 'tree': return 'Tree';
			case 'persons': return 'People';
			case 'families': return 'Families';
			case 'sources': return 'Sources';
			case 'citations': return 'Citations';
			case 'events': return 'Events';
			case 'attributes': return 'Attributes';
			default: return '';
		}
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
		const attemptedAt = Date.now();

		try {
			job = await api.startGedcomImport(file);
			if (job.state === 'running') {
				follow(job.id);
			} else {
				showResult = true;
				importCount++;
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
				const started = await findStartedImport(file.name, attemptedAt);
				if (started === 'unknown') {
					error =
						'The connection failed, so it is not known whether the import started. Reload this page to see the last import before you try again.';
				} else if (started) {
					job = started;
					if (started.state === 'running') {
						follow(started.id);
					} else {
						showResult = true;
						importCount++;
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

	/**
	 * The import of filename the server started since attemptedAt, null when it
	 * started none, or 'unknown' when the server cannot be asked.
	 */
	async function findStartedImport(
		filename: string,
		attemptedAt: number
	): Promise<GedcomImport | null | 'unknown'> {
		try {
			const latest = await api.getLatestGedcomImport();
			// A minute's grace for the clocks of the server and this page.
			const ours =
				latest?.filename === filename && Date.parse(latest.started_at) >= attemptedAt - 60_000;
			return ours ? latest : null;
		} catch {
			return 'unknown';
		}
	}

	function reset() {
		clearTimeout(followTimer);
		file = null;
		job = null;
		error = null;
		showResult = false;
	}

	async function exportData() {
		exporting = true;
		exportError = null;

		try {
			let data: string;
			let filename: string;
			let contentType: string;

			if (exportEntityType === 'tree') {
				data = await api.exportTree();
				filename = 'family-tree.json';
				contentType = 'application/json';
			} else if (exportEntityType === 'persons') {
				const fields =
					exportFormat === 'csv' ? getOrderedSelectedFieldIds('persons') : undefined;
				data = await api.exportPersons(exportFormat, fields);
				filename = `persons.${exportFormat}`;
				contentType = exportFormat === 'csv' ? 'text/csv' : 'application/json';
			} else if (exportEntityType === 'families') {
				const fields =
					exportFormat === 'csv' ? getOrderedSelectedFieldIds('families') : undefined;
				data = await api.exportFamilies(exportFormat, fields);
				filename = `families.${exportFormat}`;
				contentType = exportFormat === 'csv' ? 'text/csv' : 'application/json';
			} else if (exportEntityType === 'sources') {
				const fields =
					exportFormat === 'csv' ? getOrderedSelectedFieldIds('sources') : undefined;
				data = await api.exportSources(exportFormat, fields);
				filename = `sources.${exportFormat}`;
				contentType = exportFormat === 'csv' ? 'text/csv' : 'application/json';
			} else if (exportEntityType === 'citations') {
				const fields =
					exportFormat === 'csv' ? getOrderedSelectedFieldIds('citations') : undefined;
				data = await api.exportCitations(exportFormat, fields);
				filename = `citations.${exportFormat}`;
				contentType = exportFormat === 'csv' ? 'text/csv' : 'application/json';
			} else if (exportEntityType === 'events') {
				const fields =
					exportFormat === 'csv' ? getOrderedSelectedFieldIds('events') : undefined;
				data = await api.exportEvents(exportFormat, fields);
				filename = `events.${exportFormat}`;
				contentType = exportFormat === 'csv' ? 'text/csv' : 'application/json';
			} else if (exportEntityType === 'attributes') {
				const fields =
					exportFormat === 'csv' ? getOrderedSelectedFieldIds('attributes') : undefined;
				data = await api.exportAttributes(exportFormat, fields);
				filename = `attributes.${exportFormat}`;
				contentType = exportFormat === 'csv' ? 'text/csv' : 'application/json';
			} else {
				throw new Error(`Unknown entity type: ${exportEntityType}`);
			}

			const blob = new Blob([data], { type: contentType });
			const url = URL.createObjectURL(blob);
			const a = document.createElement('a');
			a.href = url;
			a.download = filename;
			a.click();
			URL.revokeObjectURL(url);
		} catch (e) {
			exportError = (e as { message?: string }).message || 'Export failed';
		} finally {
			exporting = false;
		}
	}
</script>

<svelte:head>
	<title>Import & Export | My Family</title>
</svelte:head>

<div class="import-page">
	<PageHeader title="Import & Export" />

	<div class="content">
		<section class="import-section">
			<h2 tabindex="-1">Import GEDCOM File</h2>
			<p class="description">
				Import your family tree data from a GEDCOM file (5.5, 5.5.1 or 7.0). This will add all individuals and
				families to your database.
			</p>

			{#if !can('owner')}
				<RoleNotice action="Importing GEDCOM" required="owner" />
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

					{#if result.warnings && result.warnings.length > 0}
						<div class="warnings">
							<h4>Warnings ({result.warnings.length})</h4>
							<ul>
								{#each result.warnings.slice(0, 10) as warning}
									<li>
										Line {warning.line}: {warning.message}
										{#if warning.record} ({warning.record}){/if}
									</li>
								{/each}
								{#if result.warnings.length > 10}
									<li class="more">...and {result.warnings.length - 10} more warnings</li>
								{/if}
							</ul>
						</div>
					{/if}

					{#if result.errors && result.errors.length > 0}
						<div class="errors">
							<h4>Errors ({result.errors.length})</h4>
							<ul>
								{#each result.errors.slice(0, 10) as err}
									<li>
										Line {err.line}: {err.message}
										{#if err.record} ({err.record}){/if}
									</li>
								{/each}
								{#if result.errors.length > 10}
									<li class="more">...and {result.errors.length - 10} more errors</li>
								{/if}
							</ul>
						</div>
					{/if}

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

		<section class="export-section">
			<h2>Export Data</h2>
			{#if !can('editor')}
				<RoleNotice action="Exporting the tree" required="editor" />
			{:else}
			<MainlineNotice
				message="Exports always cover the mainline, even while a research branch is active. Changes made on your branch are not included until the branch is merged."
			/>
			<p class="description">
				Download your family tree data in various formats. GEDCOM files can be imported into other
				genealogy software, while JSON and CSV formats are useful for data analysis.
			</p>

			<!-- GEDCOM Export with Progress Tracking -->
			<div class="export-option">
				<h3>GEDCOM Format</h3>
				<p class="option-description">Standard genealogy format compatible with most software.</p>
				{#key importCount}
					<ExportButton label="Export GEDCOM" showEstimate={true} />
				{/key}
			</div>

			<hr class="divider" />

			<!-- Custom Export -->
			<div class="export-option">
				<h3>Custom Export</h3>
				<p class="option-description">Export specific data types in JSON or CSV format.</p>

				<!-- Entity Type Selector -->
				<div class="form-group">
					<span class="form-label" id="export-entity-type-label">What to export</span>
					<div class="radio-group radio-group-wrap" role="radiogroup" aria-labelledby="export-entity-type-label">
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="tree"
								bind:group={exportEntityType}
							/>
							<span>Complete Tree</span>
						</label>
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="persons"
								bind:group={exportEntityType}
							/>
							<span>People</span>
						</label>
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="families"
								bind:group={exportEntityType}
							/>
							<span>Families</span>
						</label>
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="sources"
								bind:group={exportEntityType}
							/>
							<span>Sources</span>
						</label>
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="citations"
								bind:group={exportEntityType}
							/>
							<span>Citations</span>
						</label>
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="events"
								bind:group={exportEntityType}
							/>
							<span>Events</span>
						</label>
						<label class="radio-label">
							<input
								type="radio"
								name="entityType"
								value="attributes"
								bind:group={exportEntityType}
							/>
							<span>Attributes</span>
						</label>
					</div>
				</div>

				<!-- Format Selector (only for persons/families) -->
				{#if exportEntityType !== 'tree'}
					<div class="form-group">
						<span class="form-label" id="export-format-label">Format</span>
						<div class="radio-group" role="radiogroup" aria-labelledby="export-format-label">
							<label class="radio-label">
								<input
									type="radio"
									name="format"
									value="json"
									bind:group={exportFormat}
								/>
								<span>JSON</span>
							</label>
							<label class="radio-label">
								<input
									type="radio"
									name="format"
									value="csv"
									bind:group={exportFormat}
								/>
								<span>CSV</span>
							</label>
						</div>
					</div>

					<!-- Field Picker (only for CSV) -->
					{#if exportFormat === 'csv'}
						<div class="form-group">
							<div class="field-picker-header">
								<span class="form-label" id="export-fields-label">Fields to include</span>
								<div class="field-picker-actions">
									<Button
										variant="link"
										size="sm"
										onclick={() => selectAllFields(exportEntityType)}
									>
										Select All
									</Button>
									<Button
										variant="link"
										size="sm"
										onclick={() => selectNoFields(exportEntityType)}
									>
										Select None
									</Button>
								</div>
							</div>
							<div class="field-picker" role="group" aria-labelledby="export-fields-label">
								{#each getFieldsForEntityType(exportEntityType) as field}
									<label class="checkbox-label">
										<input
											type="checkbox"
											checked={getSelectedFieldsForEntityType(exportEntityType).has(field.id)}
											onchange={() => toggleField(field.id, exportEntityType)}
										/>
										<span>{field.label}</span>
									</label>
								{/each}
							</div>
							{#if noFieldsSelected}
								<p class="option-description" id="export-fields-hint">
									Select at least one field to export.
								</p>
							{/if}
						</div>
					{/if}
				{/if}

				{#if exportError}
					<p class="error-message" role="alert">{exportError}</p>
				{/if}

				<Button
					class="h-auto min-h-9 whitespace-normal"
					onclick={exportData}
					disabled={exporting || noFieldsSelected}
					aria-describedby={noFieldsSelected ? 'export-fields-hint' : undefined}
				>
					{#if exporting}
						<span class="spinner"></span>
						Exporting...
					{:else}
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
							<polyline points="7 10 12 15 17 10" />
							<line x1="12" y1="15" x2="12" y2="3" />
						</svg>
						Export {getEntityLabel(exportEntityType)} as {exportEntityType === 'tree' ? 'JSON' : exportFormat.toUpperCase()}
					{/if}
				</Button>
			</div>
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

	.warnings,
	.errors {
		margin-top: 1rem;
		padding: 1rem;
		background: white;
		border-radius: 6px;
	}

	.warnings h4,
	.errors h4 {
		margin: 0 0 0.5rem;
		font-size: 0.875rem;
	}

	.warnings h4 {
		color: #a16207;
	}

	.errors h4 {
		color: #dc2626;
	}

	.warnings ul,
	.errors ul {
		margin: 0;
		padding: 0 0 0 1.25rem;
		font-size: 0.8125rem;
	}

	.warnings li {
		color: #854d0e;
	}

	.errors li {
		color: #991b1b;
	}

	.more {
		font-style: italic;
		color: var(--color-text-muted);
	}

	.result-actions {
		display: flex;
		gap: 0.75rem;
		margin-top: 1.5rem;
	}

	.export-section {
		background: #fafafa;
	}

	.export-option {
		margin-bottom: 1.5rem;
	}

	.export-option:last-child {
		margin-bottom: 0;
	}

	.export-option h3 {
		margin: 0 0 0.25rem;
		font-size: 0.9375rem;
		font-weight: 600;
		color: #1e293b;
	}

	.option-description {
		margin: 0 0 0.75rem;
		color: var(--color-text-muted);
		font-size: 0.8125rem;
	}

	.divider {
		border: none;
		border-top: 1px solid #e2e8f0;
		margin: 1.5rem 0;
	}

	.form-group {
		margin-bottom: 1rem;
	}

	.form-label {
		display: block;
		margin-bottom: 0.5rem;
		font-size: 0.875rem;
		font-weight: 500;
		color: #374151;
	}

	.radio-group {
		display: flex;
		flex-wrap: wrap;
		gap: 1rem;
	}

	.radio-label {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		cursor: pointer;
		font-size: 0.875rem;
		color: #475569;
	}

	.radio-label input[type='radio'] {
		width: 1rem;
		height: 1rem;
		accent-color: #3b82f6;
	}

	.field-picker-header {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 0.5rem;
	}

	.field-picker-header .form-label {
		margin-bottom: 0;
	}

	.field-picker-actions {
		display: flex;
		gap: 0.75rem;
	}

	.field-picker {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(140px, 100%), 1fr));
		gap: 0.5rem;
		padding: 1rem;
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
	}

	.checkbox-label {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		cursor: pointer;
		font-size: 0.8125rem;
		color: #475569;
	}

	.checkbox-label input[type='checkbox'] {
		width: 0.875rem;
		height: 0.875rem;
		accent-color: #3b82f6;
	}
</style>
