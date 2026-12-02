<script lang="ts">
	import { can } from '#lib/stores/access.svelte.js';
	import {
		api,
		isStaleVersion,
		type Citation,
		type EvidenceType,
		type FactType,
		type InformantType,
		type Source,
		type SourceQuality
	} from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import FormRow from '#lib/components/FormRow.svelte';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import ConflictError from './ConflictError.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import CitationTemplateForm from './CitationTemplateForm.svelte';
	import PrivacyBadges from './PrivacyBadges.svelte';
	import { PERSON_FACT_TYPES, formatFactTypeShort } from '#lib/utils/evidence.js';
	import { EVIDENCE_TYPE_OPTIONS, INFORMANT_TYPE_OPTIONS, SOURCE_QUALITY_OPTIONS } from '#lib/utils/enumOptions.js';

	interface Props {
		personId: string;
	}

	let { personId }: Props = $props();

	const RECORD_FACT_TYPES: FactType[] = ['person_birth', 'person_death'];

	let citations: Citation[] = $state([]);
	let loading = $state(true);
	let error: string | null = $state(null);

	// Add citation form state
	let showAddForm = $state(false);
	let saving = $state(false);
	let deleteTarget: Citation | null = $state(null);
	let deleteOpen = $state(false);
	let markingId: string | null = $state(null);

	// Citation entry mode: 'freeform' or 'template'
	let citationMode: 'freeform' | 'template' = $state('freeform');

	// Template state
	let templateId: string | undefined = $state(undefined);
	let templateFields: Record<string, string> = $state({});

	// Conflict retry state
	let conflictError = $state(false);
	let retryAction: (() => Promise<void>) | null = $state(null);
	let retrying = $state(false);

	// Source search state
	let sourceSearchQuery = $state('');
	let sourceSearchResults: Source[] = $state([]);
	let sourceSearchLoading = $state(false);
	let showSourceDropdown = $state(false);
	let selectedSource: Source | null = $state(null);
	let sourceDebounceTimer: ReturnType<typeof setTimeout> | null = null;

	// New citation form
	let newCitation = $state({
		source_id: '',
		fact_type: 'person_birth' as FactType,
		page: '',
		volume: '',
		source_quality: '' as SourceQuality | '',
		informant_type: '' as InformantType | '',
		evidence_type: '' as EvidenceType | '',
		quoted_text: '',
		analysis: ''
	});

	async function loadCitations() {
		loading = true;
		error = null;
		try {
			const result = await api.getPersonCitations(personId);
			citations = result.citations;
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to load citations';
		} finally {
			loading = false;
		}
	}

	async function searchSources(query: string) {
		if (query.length < 2) {
			sourceSearchResults = [];
			return;
		}

		sourceSearchLoading = true;
		try {
			const result = await api.searchSources(query, 10);
			sourceSearchResults = result.sources;
		} catch {
			sourceSearchResults = [];
		} finally {
			sourceSearchLoading = false;
		}
	}

	function handleSourceInput(e: Event) {
		const input = e.target as HTMLInputElement;
		sourceSearchQuery = input.value;
		showSourceDropdown = true;
		selectedSource = null;
		newCitation.source_id = '';

		if (sourceDebounceTimer) {
			clearTimeout(sourceDebounceTimer);
		}
		sourceDebounceTimer = setTimeout(() => {
			searchSources(sourceSearchQuery);
		}, 300);
	}

	function selectSource(source: Source) {
		selectedSource = source;
		sourceSearchQuery = source.title;
		newCitation.source_id = source.id;
		showSourceDropdown = false;
		sourceSearchResults = [];
	}

	function handleSourceFocus() {
		if (sourceSearchQuery.length >= 2 && sourceSearchResults.length > 0) {
			showSourceDropdown = true;
		}
	}

	function handleSourceBlur() {
		setTimeout(() => {
			showSourceDropdown = false;
		}, 200);
	}

	async function handleRetry() {
		if (!retryAction) return;
		retrying = true;
		conflictError = false;
		error = null;
		try {
			await retryAction();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
			} else {
				error = (e as { message?: string }).message || 'Operation failed';
			}
		} finally {
			retrying = false;
		}
	}

	function openAddForm() {
		newCitation = {
			source_id: '',
			fact_type: 'person_birth',
			page: '',
			volume: '',
			source_quality: '',
			informant_type: '',
			evidence_type: '',
			quoted_text: '',
			analysis: ''
		};
		sourceSearchQuery = '';
		selectedSource = null;
		sourceSearchResults = [];
		citationMode = 'freeform';
		templateId = undefined;
		templateFields = {};
		showAddForm = true;
		error = null;
	}

	function handleTemplateChange(_newTemplateId: string | undefined, newFields: Record<string, string>) {
		// templateId is synced via bind:templateId
		templateFields = newFields;
	}

	function cancelAdd() {
		showAddForm = false;
		error = null;
	}

	async function saveNewCitation() {
		if (!newCitation.source_id) {
			error = 'Please select a source';
			return;
		}

		saving = true;
		error = null;
		try {
			await api.createCitation({
				source_id: newCitation.source_id,
				fact_type: newCitation.fact_type,
				fact_owner_id: personId,
				// A birth or death cited here is the one held on the person's
				// record, which fact_id names by the person's own ID (#1319).
				fact_id: RECORD_FACT_TYPES.includes(newCitation.fact_type) ? personId : undefined,
				page: newCitation.page.trim() || undefined,
				volume: newCitation.volume.trim() || undefined,
				source_quality: newCitation.source_quality || undefined,
				informant_type: newCitation.informant_type || undefined,
				evidence_type: newCitation.evidence_type || undefined,
				quoted_text: newCitation.quoted_text.trim() || undefined,
				analysis: newCitation.analysis.trim() || undefined,
				template_id: citationMode === 'template' && templateId ? templateId : undefined,
				fields:
					citationMode === 'template' && templateId && Object.keys(templateFields).length > 0
						? templateFields
						: undefined
			});
			showAddForm = false;
			conflictError = false;
			loadCitations();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = () => saveNewCitation();
			} else {
				error = (e as { message?: string }).message || 'Failed to create citation';
			}
		} finally {
			saving = false;
		}
	}

	/**
	 * Run from the delete dialog. A stale version closes it and offers Try
	 * Again here; any other failure is shown in the dialog.
	 */
	async function deleteCitation(citation: Citation) {
		try {
			await api.deleteCitation(citation.id, citation.version);
			conflictError = false;
			loadCitations();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = async () => {
					const result = await api.getPersonCitations(personId);
					const fresh = result.citations.find((c) => c.id === citation.id);
					if (!fresh) {
						conflictError = false;
						citations = result.citations;
						return;
					}
					await deleteCitation(fresh);
				};
			} else {
				throw e;
			}
		}
	}

	/**
	 * Mark the citation private, or unmark it (ADR-008). A stale version
	 * offers Try Again, which applies the same mark to the latest version.
	 */
	async function setPrivate(citation: Citation, mark: boolean) {
		// Required: `aria-disabled` does not block clicks. Not `disabled`
		// while saving, which would drop the button's focus.
		if (markingId === citation.id) return;
		markingId = citation.id;
		error = null;
		try {
			const saved = await api.updateCitation(citation.id, { private: mark, version: citation.version });
			// In place, so the button keeps focus.
			citations = citations.map((c) =>
				c.id === saved.id ? { ...c, private: saved.private, version: saved.version } : c
			);
			conflictError = false;
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = async () => {
					const result = await api.getPersonCitations(personId);
					citations = result.citations;
					const fresh = result.citations.find((c) => c.id === citation.id);
					if (!fresh) {
						conflictError = false;
						return;
					}
					await setPrivate(fresh, mark);
				};
			} else {
				error = (e as { message?: string }).message || 'Failed to update citation';
			}
		} finally {
			markingId = null;
		}
	}

	function formatFactType(type: string): string {
		return type.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
	}

	$effect(() => {
		if (personId) {
			loadCitations();
		}
	});
</script>

<ConfirmDialog
	bind:open={deleteOpen}
	title="Delete this citation?"
	description="This cannot be undone."
	onconfirm={() => deleteTarget && deleteCitation(deleteTarget)}
/>

<div class="citation-section">
	<div class="section-header">
		<h2>Citations <span class="count-badge">{citations.length}</span></h2>
		{#if !showAddForm && can('editor')}
			<Button variant="outline" size="sm" onclick={openAddForm}>Add Citation</Button>
		{/if}
	</div>

	{#if conflictError}
		<ConflictError onRetry={handleRetry} {retrying} />
	{:else if error}
		<div class="section-error" role="alert">{error}</div>
	{/if}

	{#if showAddForm}
		<form class="add-form" onsubmit={(e) => { e.preventDefault(); saveNewCitation(); }}>
			<!-- Citation entry mode toggle -->
			<Tabs.Root value={citationMode} onValueChange={(v) => { citationMode = v as 'freeform' | 'template'; }}>
				<Tabs.List class="mode-toggle-tabs">
					<Tabs.Trigger value="freeform">Free-form</Tabs.Trigger>
					<Tabs.Trigger value="template">Use Template</Tabs.Trigger>
				</Tabs.List>
			</Tabs.Root>

			<div class="form-group">
				<label for="source-search-input">
					<span>Source <span class="required">*</span></span>
				</label>
				<div class="source-search">
					<input
						id="source-search-input"
						type="text"
						value={sourceSearchQuery}
						oninput={handleSourceInput}
						onfocus={handleSourceFocus}
						onblur={handleSourceBlur}
						placeholder="Search for a source..."
						class="source-input"
					/>
					{#if sourceSearchLoading}
						<span class="loading-indicator"></span>
					{/if}
					{#if showSourceDropdown && (sourceSearchResults.length > 0 || (sourceSearchQuery.length >= 2 && !sourceSearchLoading))}
						<div class="source-dropdown">
							{#if sourceSearchResults.length === 0}
								<div class="no-results">No sources found</div>
							{:else}
								{#each sourceSearchResults as source}
									<button
										type="button"
										class="source-option"
										onclick={() => selectSource(source)}
									>
										<span class="source-title">{source.title}</span>
										{#if source.author}
											<span class="source-author">by {source.author}</span>
										{/if}
									</button>
								{/each}
							{/if}
						</div>
					{/if}
				</div>
				{#if selectedSource}
					<div class="selected-source">
						Selected: <strong>{selectedSource.title}</strong>
					</div>
				{/if}
			</div>

			<FormRow>
				<label>
					Fact Type
					<select bind:value={newCitation.fact_type}>
						{#each PERSON_FACT_TYPES as factType (factType)}
							<option value={factType}>{formatFactTypeShort(factType)}</option>
						{/each}
					</select>
				</label>
			</FormRow>

			{#if citationMode === 'template'}
				<!-- Template-driven citation fields -->
				<CitationTemplateForm
					bind:templateId={templateId}
					fields={templateFields}
					onchange={handleTemplateChange}
				/>
			{/if}

			<FormRow>
				<label>
					Page
					<textarea bind:value={newCitation.page} rows="1" placeholder="e.g., 42"></textarea>
				</label>
				<label>
					Volume
					<input type="text" bind:value={newCitation.volume} placeholder="e.g., Vol. 3" />
				</label>
			</FormRow>

			{#if citationMode === 'freeform'}
				<FormRow minColumnWidth="10rem">
					<label>
						Source Quality
						<select bind:value={newCitation.source_quality}>
							<option value="">Not specified</option>
							{#each SOURCE_QUALITY_OPTIONS as option (option.value)}
								<option value={option.value}>{option.label}</option>
							{/each}
						</select>
					</label>
					<label>
						Informant Type
						<select bind:value={newCitation.informant_type}>
							<option value="">Not specified</option>
							{#each INFORMANT_TYPE_OPTIONS as option (option.value)}
								<option value={option.value}>{option.label}</option>
							{/each}
						</select>
					</label>
					<label>
						Evidence Type
						<select bind:value={newCitation.evidence_type}>
							<option value="">Not specified</option>
							{#each EVIDENCE_TYPE_OPTIONS as option (option.value)}
								<option value={option.value}>{option.label}</option>
							{/each}
						</select>
					</label>
				</FormRow>
			{/if}

			<label>
				Quoted Text
				<textarea bind:value={newCitation.quoted_text} rows="2" placeholder="Exact text from the source..."></textarea>
			</label>

			<label>
				Analysis
				<textarea bind:value={newCitation.analysis} rows="2" placeholder="Your interpretation of the evidence..."></textarea>
			</label>

			<div class="form-actions">
				<Button variant="outline" onclick={cancelAdd} disabled={saving}>Cancel</Button>
				<Button type="submit" disabled={saving}>
					{saving ? 'Saving...' : 'Add Citation'}
				</Button>
			</div>
		</form>
	{/if}

	{#if loading}
		<div class="loading-state" role="status" aria-live="polite">Loading citations...</div>
	{:else if citations.length === 0 && !showAddForm}
		<div class="empty-state">
			<p>No citations yet.</p>
			{#if can('editor')}
				<Button variant="outline" size="sm" class="h-auto min-h-8 whitespace-normal" onclick={openAddForm}
					>Add the first citation</Button
				>
			{/if}
		</div>
	{:else if citations.length > 0}
		<ul class="citation-list">
			{#each citations as citation}
				<li class="citation-item">
					<div class="citation-header">
						<a href="/sources/{citation.source_id}" class="source-link">
							{citation.source_title}
						</a>
						<span class="fact-type">{formatFactType(citation.fact_type)}</span>
						<PrivacyBadges private={citation.private} noun="citation" />
					</div>

					{#if citation.page || citation.volume}
						<div class="citation-details">
							{#if citation.page}
								<span>Page: {citation.page}</span>
							{/if}
							{#if citation.volume}
								<span>Volume: {citation.volume}</span>
							{/if}
						</div>
					{/if}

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

					{#if citation.entry_date}
						<p class="entry-date">Entry recorded {citation.entry_date}</p>
					{/if}

					{#if citation.analysis}
						<p class="analysis">{citation.analysis}</p>
					{/if}

					{#if can('editor')}
						<div class="citation-actions">
							<Button
								variant="ghost"
								size="sm"
								aria-disabled={markingId === citation.id}
								onclick={() => setPrivate(citation, !citation.private)}
								>{citation.private ? 'Unmark private' : 'Mark private'}</Button
							>
							<Button
								variant="ghost"
								size="sm"
								onclick={() => {
									deleteTarget = citation;
									deleteOpen = true;
								}}>Delete</Button
							>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>

<style>
	.citation-section {
		margin-top: 1.5rem;
	}

	.section-header {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: center;
		gap: 0.5rem;
		margin-bottom: 1rem;
	}

	.section-header h2 {
		margin: 0;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.count-badge {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 1.25rem;
		height: 1.25rem;
		padding: 0 0.375rem;
		background: #dbeafe;
		border-radius: 9999px;
		font-size: 0.6875rem;
		font-weight: 600;
		color: var(--color-link);
		text-transform: none;
		letter-spacing: 0;
	}

	.section-error {
		padding: 0.75rem;
		background: #fef2f2;
		border: 1px solid #fecaca;
		border-radius: 6px;
		color: #dc2626;
		font-size: 0.875rem;
		margin-bottom: 1rem;
	}

	:global(.mode-toggle-tabs) {
		margin-bottom: 1rem;
	}

	.add-form {
		background: #f8fafc;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		padding: 1rem;
		margin-bottom: 1rem;
	}

	.form-group {
		margin-bottom: 1rem;
	}

	.form-group > label {
		display: block;
		font-size: 0.875rem;
		color: #475569;
		margin-bottom: 0.375rem;
	}

	.source-search {
		position: relative;
	}

	.source-input {
		width: 100%;
		padding: 0.625rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		background: white;
	}

	.source-input:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.loading-indicator {
		position: absolute;
		right: 0.75rem;
		top: 50%;
		transform: translateY(-50%);
		width: 1rem;
		height: 1rem;
		border: 2px solid #e2e8f0;
		border-top-color: #3b82f6;
		border-radius: 50%;
		animation: spin 0.6s linear infinite;
	}

	@keyframes spin {
		to {
			transform: translateY(-50%) rotate(360deg);
		}
	}

	.source-dropdown {
		position: absolute;
		top: calc(100% + 4px);
		left: 0;
		right: 0;
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		box-shadow: 0 4px 12px rgba(0, 0, 0, 0.1);
		z-index: 100;
		max-height: 200px;
		overflow-y: auto;
	}

	.no-results {
		padding: 0.75rem 1rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
		text-align: center;
	}

	.source-option {
		display: block;
		width: 100%;
		padding: 0.625rem 1rem;
		border: none;
		background: none;
		cursor: pointer;
		text-align: left;
		transition: background 0.15s;
	}

	.source-option:hover {
		background: #f1f5f9;
	}

	.source-title {
		display: block;
		font-size: 0.875rem;
		color: #1e293b;
	}

	.source-author {
		display: block;
		font-size: 0.75rem;
		color: var(--color-text-muted);
		margin-top: 0.125rem;
	}

	.selected-source {
		margin-top: 0.5rem;
		padding: 0.5rem;
		background: #dcfce7;
		border-radius: 4px;
		font-size: 0.8125rem;
		color: #166534;
	}

	.add-form label {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.required {
		color: #dc2626;
	}

	.add-form input,
	.add-form select,
	.add-form textarea {
		padding: 0.5rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		background: white;
	}

	.add-form input:focus,
	.add-form select:focus,
	.add-form textarea:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.add-form textarea {
		resize: vertical;
	}

	.form-actions {
		display: flex;
		justify-content: flex-end;
		gap: 0.75rem;
		margin-top: 1rem;
		padding-top: 1rem;
		border-top: 1px solid #e2e8f0;
	}

	.loading-state,
	.empty-state {
		text-align: center;
		padding: 2rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.empty-state p {
		margin: 0 0 1rem;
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
		flex-wrap: wrap;
	}

	.source-link {
		/* GEDCOM CONT lines fold into the source title (#1174). */
		white-space: pre-line;
		color: var(--color-link);
		text-decoration: none;
		font-size: 0.9375rem;
		font-weight: 500;
	}

	.source-link:hover {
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
		margin: 0.5rem 0;
		padding: 0.75rem;
		background: #f8fafc;
		border-left: 3px solid #cbd5e1;
		font-size: 0.875rem;
		color: #475569;
		font-style: italic;
	}

	.entry-date,
	.analysis {
		margin: 0.5rem 0 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.citation-actions {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		margin-top: 0.75rem;
		padding-top: 0.75rem;
		border-top: 1px solid #f1f5f9;
	}
</style>
