<script lang="ts">
	import { can } from '#lib/stores/access.svelte.js';
	import { api } from '#lib/api/client.js';
	import { ExportButton } from '#lib/components/export/index.js';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import MainlineNotice from '#lib/components/MainlineNotice.svelte';
	import RoleNotice from '#lib/components/auth/RoleNotice.svelte';
	import { Button } from '#lib/components/ui/button/index.js';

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
	<title>Export | My Family</title>
</svelte:head>

<div class="export-page">
	<PageHeader
		title="Export"
		description="Download your family tree data. GEDCOM files can be imported into other genealogy software, while JSON and CSV formats are useful for data analysis."
	/>

	{#if !can('editor')}
		<RoleNotice action="Exporting the tree" required="editor" />
	{:else}
		<MainlineNotice
			message="Exports always cover the mainline, even while a research branch is active. Changes made on your branch are not included until the branch is merged."
		/>
		<div class="content">
			<section>
				<h2>GEDCOM Format</h2>
				<p class="option-description">Standard genealogy format compatible with most software.</p>
				<ExportButton label="Export GEDCOM" showEstimate={true} />
			</section>

			<section>
				<h2>Custom Export</h2>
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
			</section>
		</div>
	{/if}
</div>

<style>
	.export-page {
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.content {
		display: flex;
		flex-direction: column;
		gap: 2rem;
	}

	section {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	h2 {
		margin: 0 0 0.25rem;
		font-size: 1.125rem;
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

	.option-description {
		margin: 0 0 0.75rem;
		color: var(--color-text-muted);
		font-size: 0.8125rem;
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
