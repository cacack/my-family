<script lang="ts">
	import { can } from '#lib/stores/access.svelte.js';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { api, isVersionConflict, recordLoadError, type LoadFailure, type SourceDetail, type SourceType, type Citation } from '#lib/api/client.js';
	import ExternalLinks from '#lib/components/ExternalLinks.svelte';
	import InfoSection from '#lib/components/InfoSection.svelte';
	import MediaGallery from '#lib/components/MediaGallery.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import ActionBar from '#lib/components/ActionBar.svelte';
	import FormRow from '#lib/components/FormRow.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import PrivacyBadges from '#lib/components/PrivacyBadges.svelte';
	import PrivacyFields from '#lib/components/PrivacyFields.svelte';
	import { formatFactType, subjectRoute, subjectTypeOf } from '#lib/utils/evidence.js';
	import { SOURCE_TYPES } from '#lib/utils/sourceTypes.js';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import ActionError from '#lib/components/ActionError.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import LiveRegion from '#lib/components/LiveRegion.svelte';
	import { asDatePhrase, savedAsNotes, savedAsText, unreadableDateField, type SavedAs } from '#lib/utils/dateInput.js';
	import SaveConflict from '#lib/components/SaveConflict.svelte';
	import { SaveConflictFlow, type ConflictRow } from '#lib/utils/saveConflict.svelte.js';

	let source: SourceDetail | null = $state(null);
	let loading = $state(true);
	let error: string | null = $state(null);
	let loadError: LoadFailure | null = $state(null);
	let unreadableDate = $state(false);
	// The publish date as stored, when that differs from the form typed (#957).
	let savedAs: SavedAs | undefined = $state();
	let editing = $state(false);
	let saving = $state(false);
	let deleteOpen = $state(false);
	let liveRegion: LiveRegion | undefined = $state();
	// The server refuses deleting a cited source; the loaded source says so
	// already, so the dialog explains instead of warning (#1113).
	const deleteRefusal = $derived.by(() =>
		source?.citation_count
			? 'This source is cited. Delete or move its citations first.'
			: null
	);

	// Form state
	let formData = $state({
		source_type: '' as SourceType | '',
		title: '',
		author: '',
		publisher: '',
		publish_date: '',
		url: '',
		repository_name: '',
		collection_name: '',
		call_number: '',
		notes: '',
		private: false
	});

	const saveConflict = new SaveConflictFlow<SourceDetail, typeof formData>({
		base: () => source,
		formFrom,
		form: () => formData,
		adopt: (latest, form) => {
			source = latest;
			formData = form;
		},
		save: () => saveSource()
	});

	// The edit form's fields, in its order, for comparing with the latest version.
	const conflictRows: ConflictRow<typeof formData>[] = [
		{ key: 'source_type', label: 'Source Type', format: (value) => sourceTypeLabel(String(value)) },
		{ key: 'title', label: 'Title' },
		{ key: 'author', label: 'Author' },
		{ key: 'publisher', label: 'Publisher' },
		{ key: 'publish_date', label: 'Publish Date' },
		{ key: 'url', label: 'URL' },
		{ key: 'repository_name', label: 'Repository Name' },
		{ key: 'collection_name', label: 'Collection Name' },
		{ key: 'call_number', label: 'Call Number' },
		{ key: 'notes', label: 'Notes' },
		{ key: 'private', label: 'Private', format: (value) => (value ? 'Yes' : 'No') }
	];

	function sourceTypeLabel(value: string): string {
		return SOURCE_TYPES.find((type) => type.value === value)?.label ?? value;
	}

	async function loadSource(id: string) {
		loading = true;
		error = null;
		loadError = null;
		try {
			source = await api.getSource(id);
			resetForm();
		} catch (e) {
			loadError = recordLoadError(e, 'source');
			source = null;
		} finally {
			loading = false;
		}
	}

	/** The edit form's values for a source as saved. */
	function formFrom(saved: SourceDetail): typeof formData {
		return {
			source_type: saved.source_type,
			title: saved.title,
			author: saved.author || '',
			publisher: saved.publisher || '',
			publish_date: saved.publish_date || '',
			url: saved.url || '',
			repository_name: saved.repository_name || '',
			collection_name: saved.collection_name || '',
			call_number: saved.call_number || '',
			notes: saved.notes || '',
			private: saved.private === true
		};
	}

	function resetForm() {
		if (source) {
			formData = formFrom(source);
		}
	}

	function startEdit() {
		resetForm();
		editing = true;
		error = null;
		unreadableDate = false;
		savedAs = undefined;
		saveConflict.clear();
	}

	function cancelEdit() {
		resetForm();
		editing = false;
		error = null;
		unreadableDate = false;
		saveConflict.clear();
	}

	async function saveSource() {
		if (!source) return;
		if (!formData.title.trim()) {
			error = 'Title is required';
			return;
		}

		saving = true;
		error = null;
		unreadableDate = false;
		saveConflict.clear();
		// Reloading the source resets the form, so the date as typed is kept.
		const typedDate = { publish_date: formData.publish_date };
		try {
			await api.updateSource(source.id, {
				source_type: formData.source_type || undefined,
				// Optional fields are always sent: an empty string clears the field,
				// whereas an omitted one is left unchanged.
				title: formData.title.trim(),
				author: formData.author.trim(),
				publisher: formData.publisher.trim(),
				publish_date: formData.publish_date.trim(),
				url: formData.url.trim(),
				repository_name: formData.repository_name.trim(),
				collection_name: formData.collection_name.trim(),
				call_number: formData.call_number.trim(),
				notes: formData.notes.trim(),
				// Sent only when changed, so saving leaves the restriction alone.
				private: formData.private !== (source.private === true) ? formData.private : undefined,
				version: source.version
			});
			await loadSource(source.id);
			if (source) savedAs = savedAsNotes(typedDate, { publish_date: source.publish_date || '' }).publish_date;
			editing = false;
			liveRegion?.announce('Source saved');
		} catch (e) {
			// Only a stale version is compared with the latest (#940); other 409s
			// are refusals, and a source that can't be re-read shows the refusal.
			const id = source.id;
			if (!(isVersionConflict(e) && (await saveConflict.load(() => api.getSource(id))))) {
				error = (e as { message?: string }).message || 'Failed to save';
				unreadableDate = unreadableDateField(e, ['publish_date']) !== null;
			}
		} finally {
			saving = false;
		}
	}

	/** Save an unreadable publish date as a date phrase, so it is kept as text (#957). */
	function keepDateAsText() {
		formData.publish_date = asDatePhrase(formData.publish_date);
		saveSource();
	}

	/** Run from the delete dialog, which shows a failure. */
	async function deleteSource() {
		if (!source) return;
		await api.deleteSource(source.id, source.version);
		goto('/sources', { state: { notice: `"${source.title}" was deleted.` } });
	}

	function formatSourceType(type: string): string {
		return type.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
	}

	$effect(() => {
		const id = page.params.id;
		if (id) {
			loadSource(id);
		}
	});

	// Computed property for citations list
	function getCitations(): Citation[] {
		return source?.citations ?? [];
	}

	/** The page's h1, which the breadcrumb ends with. A soft navigation keeps the last record while loading. */
	const heading = $derived.by(() => {
		if (loading) return 'Source';
		if (loadError) return loadError.title;
		return source ? source.title : 'Source';
	});
</script>

<svelte:head>
	<title>{source ? source.title : 'Source'} | My Family</title>
</svelte:head>

{#snippet sourceActions()}
	<Button variant="outline" onclick={startEdit}>Edit</Button>
	<Button variant="destructive" onclick={() => (deleteOpen = true)}>Delete</Button>
{/snippet}

<LiveRegion bind:this={liveRegion} />

<ConfirmDialog
	bind:open={deleteOpen}
	title={`Delete "${source?.title ?? ''}"?`}
	description="This cannot be undone."
	refusal={deleteRefusal}
	onconfirm={deleteSource}
/>

<div class="source-page">
	<ActionBar title={heading} actions={source && !editing && can('editor') ? sourceActions : undefined} />

	{#if loading}
		<LoadingState />
	{:else if loadError}
		<ErrorState {...loadError} onRetry={() => loadSource(page.params.id ?? '')} />
	{:else if source}
		<!-- In the form, the error shows in it; out of it, a failed reload shows here. -->
		{#if error && !editing}
			<ActionError message={error} />
		{/if}
		{#if editing}
			<form class="edit-form" onsubmit={(e) => { e.preventDefault(); saveSource(); }}>
				{#if error}
					<ActionError
						message={error}
						action={unreadableDate ? { label: 'Keep as text', onclick: keepDateAsText, disabled: saving } : undefined}
					/>
				{/if}

				<FormRow>
					<label>
						Source Type
						<select bind:value={formData.source_type}>
							{#each SOURCE_TYPES as type (type.value)}
								<option value={type.value}>{type.label}</option>
							{/each}
						</select>
					</label>
					<label>
						<span>Title <span class="required">*</span></span>
						<textarea bind:value={formData.title} rows="2" required></textarea>
					</label>
				</FormRow>

				<FormRow>
					<label>
						Author
						<textarea bind:value={formData.author} rows="2"></textarea>
					</label>
					<label>
						Publisher
						<textarea bind:value={formData.publisher} rows="2"></textarea>
					</label>
				</FormRow>

				<FormRow>
					<label>
						Publish Date
						<input type="text" bind:value={formData.publish_date} placeholder="e.g., 1920 or 15 Mar 1920" />
					</label>
					<label>
						URL
						<input type="url" bind:value={formData.url} />
					</label>
				</FormRow>

				<FormRow>
					<label>
						Repository Name
						<input type="text" bind:value={formData.repository_name} placeholder="e.g., National Archives" />
					</label>
					<label>
						Collection Name
						<input type="text" bind:value={formData.collection_name} />
					</label>
				</FormRow>

				<FormRow>
					<label>
						Call Number
						<input type="text" bind:value={formData.call_number} />
					</label>
				</FormRow>

				<label>
					Notes
					<textarea bind:value={formData.notes} rows="4"></textarea>
				</label>

				<PrivacyFields noun="source" bind:private={formData.private} />

				<!-- Beside the Save button, where the user is looking when it fails. -->
				{#if saveConflict.latest}
					<SaveConflict
						noun="source"
						fields={saveConflict.fields(conflictRows)}
						onKeepMine={saveConflict.keepMine}
						onUseLatest={saveConflict.useLatest}
						busy={saving}
					/>
				{/if}

				<div class="form-actions">
					<Button variant="outline" onclick={cancelEdit} disabled={saving}>Cancel</Button>
					<Button type="submit" disabled={saving}>
						{saving ? 'Saving...' : 'Save Changes'}
					</Button>
				</div>
			</form>
		{:else}
			<div class="source-detail">
				<div class="source-header">
					<div class="source-icon">
						<svg viewBox="0 0 24 24" fill="currentColor">
							<path d="M19 2H6c-1.206 0-3 .799-3 3v14c0 2.201 1.794 3 3 3h15v-2H6.012C5.55 19.988 5 19.806 5 19s.55-.988 1.012-1H21V4c0-1.103-.897-2-2-2zm0 14H5V5c0-.806.55-.988 1-1h13v12z" />
						</svg>
					</div>
					<div class="source-title">
						<h1>{heading}</h1>
						<Badge variant="secondary">{formatSourceType(source.source_type)}</Badge>
						<PrivacyBadges private={source.private} noun="source" />
						{#if source.citation_count}
							<span class="citation-badge">{source.citation_count} {source.citation_count === 1 ? 'citation' : 'citations'}</span>
						{/if}
					</div>
				</div>

				<div class="info-grid">
					{#if source.author || source.publisher || source.publish_date}
						<InfoSection
							title="Publication Info"
							hideEmpty
							fields={[
								{ label: 'Author', value: source.author },
								{ label: 'Publisher', value: source.publisher },
								{ label: 'Date', value: source.publish_date, note: savedAsText(savedAs) }
							]}
						/>
					{/if}

					{#if source.repository_name || source.collection_name || source.call_number}
						<InfoSection
							title="Repository Info"
							hideEmpty
							fields={[
								{ label: 'Repository', value: source.repository_name },
								{ label: 'Collection', value: source.collection_name },
								{ label: 'Call Number', value: source.call_number }
							]}
						/>
					{/if}
				</div>

				{#if source.url}
					<InfoSection title="URL">
						<a href={source.url} target="_blank" rel="noopener noreferrer" class="source-url">{source.url}</a>
					</InfoSection>
				{/if}

				{#if source.notes}
					<InfoSection title="Notes">
						<p class="notes">{source.notes}</p>
					</InfoSection>
				{/if}

				<!-- Guard here (in addition to ExternalLinks' own empty check) so the
				     "External links" heading is suppressed when there are none. -->
				{#if source.external_ids && source.external_ids.length > 0}
					<InfoSection title="External links">
						<ExternalLinks externalIds={source.external_ids} />
					</InfoSection>
				{/if}

				<InfoSection title="Media">
					<MediaGallery ownerType="source" ownerId={source.id} />
				</InfoSection>

				{#if getCitations().length > 0}
					<InfoSection title={`Citations (${getCitations().length})`}>
						<ul class="citation-list">
							{#each getCitations() as citation}
								<li class="citation-item">
									<div class="citation-header">
										<a href="/{subjectRoute(citation.fact_type)}/{citation.fact_owner_id}" class="person-link">
											{subjectTypeOf(citation.fact_type) === 'family' ? 'View Family' : 'View Person'}
										</a>
										<span class="fact-type">{formatFactType(citation.fact_type)}</span>
									</div>
									<div class="citation-details">
										{#if citation.page}
											<span>Page: {citation.page}</span>
										{/if}
										{#if citation.volume}
											<span>Volume: {citation.volume}</span>
										{/if}
									</div>
									{#if citation.source_quality || citation.informant_type || citation.evidence_type}
										<div class="quality-badges">
											{#if citation.source_quality}
												<span class="quality-badge" class:original={citation.source_quality === 'original'} class:derivative={citation.source_quality === 'derivative'}>
													{citation.source_quality}
												</span>
											{/if}
											{#if citation.informant_type}
												<span class="quality-badge" class:primary={citation.informant_type === 'primary'} class:secondary={citation.informant_type === 'secondary'}>
													{citation.informant_type}
												</span>
											{/if}
											{#if citation.evidence_type}
												<span class="quality-badge" class:direct={citation.evidence_type === 'direct'} class:indirect={citation.evidence_type === 'indirect'}>
													{citation.evidence_type}
												</span>
											{/if}
										</div>
									{/if}
									{#if citation.quoted_text}
										<blockquote class="quoted-text">"{citation.quoted_text}"</blockquote>
									{/if}
								</li>
							{/each}
						</ul>
					</InfoSection>
				{/if}
			</div>
		{/if}
	{/if}
</div>

<style>
	.source-page {
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.source-detail {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	.source-header {
		display: flex;
		align-items: flex-start;
		gap: 1rem;
		margin-bottom: 1.5rem;
		padding-bottom: 1.5rem;
		border-bottom: 1px solid #e2e8f0;
	}

	.source-icon {
		flex-shrink: 0;
		width: 4rem;
		height: 4rem;
		border-radius: 12px;
		display: flex;
		align-items: center;
		justify-content: center;
		background: #f1f5f9;
		color: #64748b;
	}

	.source-icon svg {
		width: 2rem;
		height: 2rem;
	}

	.source-title {
		min-width: 0;
	}

	.source-title h1 {
		margin: 0;
		overflow-wrap: anywhere;
		/* GEDCOM CONT lines fold into the title (#1174). */
		white-space: pre-line;
		font-size: 1.5rem;
		color: #1e293b;
	}

	.citation-badge {
		display: inline-block;
		padding: 0.125rem 0.5rem;
		background: #dbeafe;
		border-radius: 4px;
		font-size: 0.75rem;
		color: var(--color-link);
		margin-top: 0.5rem;
	}

	.info-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(16rem, 100%), 1fr));
		gap: 1.5rem;
		margin-bottom: 1.5rem;
	}

	/* The grid gap spaces the sections, not their own margins. */
	.info-grid > :global(.info-section) {
		margin-bottom: 0;
	}

	.source-url {
		color: var(--color-link);
		text-decoration: none;
		font-size: 0.875rem;
		word-break: break-all;
	}

	.source-url:hover {
		text-decoration: underline;
	}

	.notes {
		margin: 0;
		color: #475569;
		font-size: 0.875rem;
		white-space: pre-wrap;
	}

	.citation-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.citation-item {
		padding: 1rem;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		margin-bottom: 0.75rem;
	}

	.citation-item:last-child {
		margin-bottom: 0;
	}

	.citation-header {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin-bottom: 0.5rem;
	}

	.person-link {
		color: var(--color-link);
		text-decoration: none;
		font-size: 0.875rem;
		font-weight: 500;
	}

	.person-link:hover {
		text-decoration: underline;
	}

	.fact-type {
		display: inline-block;
		padding: 0.125rem 0.5rem;
		background: #f1f5f9;
		border-radius: 4px;
		font-size: 0.75rem;
		color: #475569;
	}

	.citation-details {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		margin-bottom: 0.5rem;
	}

	.citation-details span {
		display: inline-block;
		vertical-align: top;
		margin-right: 1rem;
		/* A GEDCOM PAGE can span CONT lines (#1174). */
		white-space: pre-line;
	}

	.quality-badges {
		display: flex;
		gap: 0.5rem;
		margin-bottom: 0.5rem;
		flex-wrap: wrap;
	}

	.quality-badge {
		display: inline-block;
		padding: 0.125rem 0.5rem;
		border-radius: 4px;
		font-size: 0.6875rem;
		text-transform: uppercase;
		font-weight: 500;
		background: #f1f5f9;
		color: var(--color-text-muted);
	}

	.quality-badge.original,
	.quality-badge.primary,
	.quality-badge.direct {
		background: #dcfce7;
		color: #166534;
	}

	.quality-badge.derivative,
	.quality-badge.secondary,
	.quality-badge.indirect {
		background: #fef9c3;
		color: #854d0e;
	}

	.quoted-text {
		margin: 0.5rem 0 0;
		padding: 0.75rem;
		background: #f8fafc;
		border-left: 3px solid #cbd5e1;
		font-size: 0.875rem;
		color: #475569;
		font-style: italic;
	}

	/* Edit form styles */
	.edit-form {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}


	.edit-form label {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.required {
		color: #dc2626;
	}

	.edit-form input,
	.edit-form select,
	.edit-form textarea {
		padding: 0.625rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	.edit-form input:focus,
	.edit-form select:focus,
	.edit-form textarea:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.edit-form textarea {
		resize: vertical;
	}

	.form-actions {
		display: flex;
		justify-content: flex-end;
		gap: 0.75rem;
		margin-top: 1.5rem;
		padding-top: 1rem;
		border-top: 1px solid #e2e8f0;
	}
</style>
