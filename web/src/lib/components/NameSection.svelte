<script lang="ts">
	import { can } from '#lib/stores/access.svelte.js';
	import { api, clearedNameError, isStaleVersion, missingNameError, type PersonName, type NameType } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import FormRow from '#lib/components/FormRow.svelte';
	import ConflictError from './ConflictError.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import { NAME_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';

	interface Props {
		personId: string;
		/** Called after a name is added, edited or deleted. */
		onNamesChanged?: () => void;
	}

	let { personId, onNamesChanged }: Props = $props();

	let names: PersonName[] = $state([]);
	let loading = $state(true);
	let error: string | null = $state(null);

	// Add name form state
	let showAddForm = $state(false);
	let saving = $state(false);
	let deleteTarget: PersonName | null = $state(null);
	let deleteOpen = $state(false);
	let editingId: string | null = $state(null);

	// Conflict retry state
	let conflictError = $state(false);
	let retryAction: (() => Promise<void>) | null = $state(null);
	let retrying = $state(false);

	// Form state for add/edit. name_type is '' for an imported name with no
	// GEDCOM TYPE (#1131); the API has no way to set it back to untyped, so
	// only such a name offers "Unspecified", and saving it leaves the type alone.
	let formData = $state({
		given_name: '',
		surname: '',
		name_prefix: '',
		name_suffix: '',
		surname_prefix: '',
		nickname: '',
		name_type: 'birth' as NameType | '',
		name_type_phrase: '',
		is_primary: false,
		notes: ''
	});

	// The notes a name had when its edit began. Notes may hold shared-note
	// pointers such as `@N1@` (#1165); an edit that leaves them unchanged
	// omits `notes`, so the stored text is never rewritten (#1351).
	let originalNotes = $state('');
	const NOTE_POINTER = /^@[^@\s]+@$/m;

	async function loadNames() {
		loading = true;
		error = null;
		try {
			const result = await api.getPersonNames(personId);
			names = result.items;
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to load names';
		} finally {
			loading = false;
		}
	}

	function resetForm() {
		formData = {
			given_name: '',
			surname: '',
			name_prefix: '',
			name_suffix: '',
			surname_prefix: '',
			nickname: '',
			name_type: 'birth',
			name_type_phrase: '',
			is_primary: false,
			notes: ''
		};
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
		resetForm();
		editingId = null;
		showAddForm = true;
		error = null;
	}

	function cancelAdd() {
		showAddForm = false;
		error = null;
	}

	function startEdit(name: PersonName) {
		editingId = name.id;
		formData = {
			given_name: name.given_name,
			surname: name.surname,
			name_prefix: name.name_prefix || '',
			name_suffix: name.name_suffix || '',
			surname_prefix: name.surname_prefix || '',
			nickname: name.nickname || '',
			// An untyped name has no name_type (#1121, #1131); keep it untyped.
			name_type: name.name_type || '',
			name_type_phrase: name.name_type_phrase || '',
			is_primary: name.is_primary,
			notes: name.notes || ''
		};
		originalNotes = name.notes || '';
		showAddForm = false;
		error = null;
	}

	function cancelEdit() {
		editingId = null;
		error = null;
	}

	async function saveNewName() {
		error = missingNameError(formData);
		if (error) return;
		if (!formData.name_type) {
			error = 'Name type is required';
			return;
		}

		saving = true;
		error = null;
		try {
			await api.addPersonName(personId, {
				given_name: formData.given_name.trim(),
				surname: formData.surname.trim(),
				name_prefix: formData.name_prefix.trim() || undefined,
				name_suffix: formData.name_suffix.trim() || undefined,
				surname_prefix: formData.surname_prefix.trim() || undefined,
				nickname: formData.nickname.trim() || undefined,
				name_type: formData.name_type,
				name_type_phrase: formData.name_type_phrase.trim() || undefined,
				is_primary: formData.is_primary,
				notes: formData.notes.trim() || undefined
			});
			showAddForm = false;
			conflictError = false;
			loadNames();
			onNamesChanged?.();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = () => saveNewName();
			} else {
				error = (e as { message?: string }).message || 'Failed to add name';
			}
		} finally {
			saving = false;
		}
	}

	async function saveEdit() {
		if (!editingId) return;
		const original = names.find((n) => n.id === editingId);
		// A primary name sets the person's name, which mirrors the current
		// primary, so promoting a nameless name is checked against that too.
		const primary = formData.is_primary ? names.find((n) => n.is_primary) : undefined;
		error = original
			? (clearedNameError(original, formData) ?? (primary ? clearedNameError(primary, formData) : null))
			: missingNameError(formData);
		if (error) return;

		saving = true;
		error = null;
		try {
			await api.updatePersonName(personId, editingId, {
				given_name: formData.given_name.trim(),
				surname: formData.surname.trim(),
				name_prefix: formData.name_prefix.trim(),
				name_suffix: formData.name_suffix.trim(),
				surname_prefix: formData.surname_prefix.trim(),
				nickname: formData.nickname.trim(),
				name_type: formData.name_type || undefined,
				name_type_phrase: formData.name_type_phrase.trim(),
				is_primary: formData.is_primary,
				notes: formData.notes.trim() === originalNotes.trim() ? undefined : formData.notes.trim()
			});
			editingId = null;
			conflictError = false;
			loadNames();
			onNamesChanged?.();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = () => saveEdit();
			} else {
				error = (e as { message?: string }).message || 'Failed to update name';
			}
		} finally {
			saving = false;
		}
	}

	/**
	 * Run from the delete dialog. A stale version closes it and offers Try
	 * Again here; any other failure is shown in the dialog.
	 */
	async function deleteName(name: PersonName) {
		saving = true;
		error = null;
		try {
			await api.deletePersonName(personId, name.id);
			conflictError = false;
			loadNames();
			onNamesChanged?.();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = () => deleteName(name);
			} else {
				throw e;
			}
		} finally {
			saving = false;
		}
	}

	function formatDisplayName(name: PersonName): string {
		const parts: string[] = [];
		if (name.name_prefix) parts.push(name.name_prefix);
		parts.push(name.given_name);
		if (name.nickname) parts.push(`"${name.nickname}"`);
		if (name.surname_prefix) parts.push(name.surname_prefix);
		if (name.surname) parts.push(name.surname);
		if (name.name_suffix) parts.push(name.name_suffix);
		return parts.join(' ');
	}

	// The phrase describes the type (GEDCOM TYPE PHRASE, #1983); it is the
	// label of an `other` name and qualifies any other type's label.
	function nameTypeBadgeInfo(type: NameType, phrase?: string): { label: string; bg: string; color: string } {
		const info = nameTypeBadgeStyle(type);
		if (!phrase) return info;
		return { ...info, label: type === 'other' ? phrase : `${info.label}: ${phrase}` };
	}

	function nameTypeBadgeStyle(type: NameType): { label: string; bg: string; color: string } {
		switch (type) {
			case 'birth':
				return { label: 'Birth', bg: '#dbeafe', color: 'var(--color-link)' };
			case 'married':
				return { label: 'Married', bg: '#fce7f3', color: '#be185d' };
			case 'aka':
				return { label: 'AKA', bg: '#f3e8ff', color: '#7e22ce' };
			case 'immigrant':
				return { label: 'Immigrant', bg: '#dcfce7', color: '#15803d' };
			case 'religious':
				return { label: 'Religious', bg: '#fef9c3', color: '#b45309' };
			case 'professional':
				return { label: 'Professional', bg: '#f1f5f9', color: 'var(--color-text-muted)' };
			case 'maiden':
				return { label: 'Maiden', bg: '#ffedd5', color: '#c2410c' };
			case 'other':
				return { label: 'Other', bg: '#f1f5f9', color: 'var(--color-text-muted)' };
			default:
				return { label: type, bg: '#f1f5f9', color: 'var(--color-text-muted)' };
		}
	}

	$effect(() => {
		if (personId) {
			showAddForm = false;
			editingId = null;
			deleteOpen = false;
			resetForm();
			loadNames();
		}
	});
</script>

<ConfirmDialog
	bind:open={deleteOpen}
	title="Delete this name?"
	description={`${deleteTarget ? formatDisplayName(deleteTarget) : ''} will be removed from this person. This cannot be undone.`}
	onconfirm={() => deleteTarget && deleteName(deleteTarget)}
/>

<div class="name-section">
	<div class="section-header">
		<h2>Names <span class="count-badge">{names.length}</span></h2>
		{#if !showAddForm && can('editor')}
			<Button variant="outline" size="sm" onclick={openAddForm}>Add Name</Button>
		{/if}
	</div>

	{#if conflictError}
		<ConflictError onRetry={handleRetry} {retrying} />
	{:else if error}
		<div class="section-error" role="alert">{error}</div>
	{/if}

	{#if showAddForm}
		<form class="add-form" onsubmit={(e) => { e.preventDefault(); saveNewName(); }}>
			<FormRow>
				<label>
					Given Name
					<input type="text" bind:value={formData.given_name} placeholder="e.g., John" />
				</label>
				<label>
					Surname
					<input type="text" bind:value={formData.surname} placeholder="e.g., Smith" />
				</label>
			</FormRow>

			<FormRow>
				<label>
					Name Prefix
					<input type="text" bind:value={formData.name_prefix} placeholder="e.g., Dr." />
				</label>
				<label>
					Name Suffix
					<input type="text" bind:value={formData.name_suffix} placeholder="e.g., Jr." />
				</label>
			</FormRow>

			<FormRow>
				<label>
					Surname Prefix
					<input type="text" bind:value={formData.surname_prefix} placeholder="e.g., von" />
				</label>
				<label>
					Nickname
					<input type="text" bind:value={formData.nickname} placeholder="e.g., Bill" />
				</label>
			</FormRow>

			<FormRow>
				<label>
					<span>Name Type <span class="required">*</span></span>
					<select bind:value={formData.name_type} required>
						{#each NAME_TYPE_OPTIONS as option (option.value)}
							<option value={option.value}>{option.label}</option>
						{/each}
					</select>
				</label>
				{#if formData.name_type === 'other' || formData.name_type_phrase}
					<label>
						Type Description
						<input type="text" bind:value={formData.name_type_phrase} placeholder="e.g., Religious name" />
					</label>
				{/if}
			</FormRow>

			<div class="checkbox-row">
				<label class="checkbox-label">
					<input type="checkbox" bind:checked={formData.is_primary} />
					Primary name
				</label>
				<span class="checkbox-note">Setting as primary will demote the current primary name</span>
			</div>

				<label>
					Notes
					<textarea bind:value={formData.notes} rows="3"></textarea>
				</label>

			<div class="form-actions">
				<Button type="button" variant="outline" onclick={cancelAdd} disabled={saving}>Cancel</Button>
				<Button type="submit" disabled={saving}>
					{saving ? 'Saving...' : 'Add Name'}
				</Button>
			</div>
		</form>
	{/if}

	{#if loading}
		<div class="loading-state" role="status" aria-live="polite">Loading names...</div>
	{:else if names.length === 0 && !showAddForm}
		<div class="empty-state">
			<p>No name variants yet.</p>
			{#if can('editor')}
				<Button variant="outline" size="sm" onclick={openAddForm}>Add the first name</Button>
			{/if}
		</div>
	{:else if names.length > 0}
		<ul class="name-list">
			{#each names as name}
				<li class="name-item">
					{#if editingId === name.id}
						<form class="add-form edit-form" onsubmit={(e) => { e.preventDefault(); saveEdit(); }}>
							<FormRow>
								<label>
									Given Name
									<input type="text" bind:value={formData.given_name} />
								</label>
								<label>
									Surname
									<input type="text" bind:value={formData.surname} />
								</label>
							</FormRow>

							<FormRow>
								<label>
									Name Prefix
									<input type="text" bind:value={formData.name_prefix} />
								</label>
								<label>
									Name Suffix
									<input type="text" bind:value={formData.name_suffix} />
								</label>
							</FormRow>

							<FormRow>
								<label>
									Surname Prefix
									<input type="text" bind:value={formData.surname_prefix} />
								</label>
								<label>
									Nickname
									<input type="text" bind:value={formData.nickname} />
								</label>
							</FormRow>

							<FormRow>
								<label>
									<span>Name Type {#if name.name_type}<span class="required">*</span>{/if}</span>
									<select bind:value={formData.name_type} required={!!name.name_type}>
										{#if !name.name_type}
											<option value="">Unspecified</option>
										{/if}
										{#each NAME_TYPE_OPTIONS as option (option.value)}
											<option value={option.value}>{option.label}</option>
										{/each}
									</select>
								</label>
								{#if formData.name_type === 'other' || formData.name_type_phrase}
									<label>
										Type Description
										<input type="text" bind:value={formData.name_type_phrase} />
									</label>
								{/if}
							</FormRow>

							<div class="checkbox-row">
								<label class="checkbox-label">
									<input type="checkbox" bind:checked={formData.is_primary} />
									Primary name
								</label>
								<span class="checkbox-note">Setting as primary will demote the current primary name</span>
							</div>

							<label>
								Notes
								<textarea bind:value={formData.notes} rows="3"></textarea>
								{#if NOTE_POINTER.test(originalNotes)}
									<span class="field-hint">A reference such as @N1@ links a shared note; keep it to keep the link.</span>
								{/if}
							</label>

							<div class="form-actions">
								<Button type="button" variant="outline" onclick={cancelEdit} disabled={saving}>Cancel</Button>
								<Button type="submit" disabled={saving}>
									{saving ? 'Saving...' : 'Save'}
								</Button>
							</div>
						</form>
					{:else}
						{@const badgeInfo = name.name_type ? nameTypeBadgeInfo(name.name_type, name.name_type_phrase) : null}
						<div class="name-header">
							<span class="name-display">{formatDisplayName(name)}</span>
							{#if badgeInfo}
								<span
									class="name-type-badge"
									style="background: {badgeInfo.bg}; color: {badgeInfo.color};"
								>
									{badgeInfo.label}
								</span>
							{/if}
							{#if name.is_primary}
								<span class="primary-badge">Primary</span>
							{/if}
						</div>

						{#if name.notes}
							<p class="name-notes">{name.notes}</p>
						{/if}

						{#if can('editor')}
						<div class="name-actions">
							<Button variant="ghost" size="sm" onclick={() => startEdit(name)}>Edit</Button>
							{#if name.is_primary}
								<span class="delete-hint">To delete this name, make another name primary first.</span>
							{:else}
								<Button
									variant="ghost"
									size="sm"
									onclick={() => {
										deleteTarget = name;
										deleteOpen = true;
									}}>Delete</Button
								>
							{/if}
						</div>
						{/if}
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>

<style>
	.name-section {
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

	.add-form {
		background: #f8fafc;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		padding: 1rem;
		margin-bottom: 1rem;
	}

	.edit-form {
		margin-bottom: 0;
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

	.add-form input[type="text"],
	.add-form select,
	.add-form textarea {
		padding: 0.5rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		background: white;
	}

	.add-form input[type="text"]:focus,
	.add-form select:focus,
	.add-form textarea:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.checkbox-row {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin-bottom: 1rem;
	}

	.checkbox-label {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
		cursor: pointer;
	}

	.checkbox-note {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.add-form textarea {
		font-family: inherit;
		resize: vertical;
	}

	.field-hint {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.name-notes {
		margin: 0.5rem 0 0;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font-size: 0.875rem;
		color: #475569;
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

	.name-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.name-item {
		padding: 1rem;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		margin-bottom: 0.75rem;
	}

	.name-item:last-child {
		margin-bottom: 0;
	}

	.name-header {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		flex-wrap: wrap;
	}

	.name-display {
		min-width: 0;
		overflow-wrap: anywhere;
		font-size: 0.9375rem;
		font-weight: 500;
		color: #1e293b;
	}

	.name-type-badge {
		display: inline-block;
		padding: 0.125rem 0.5rem;
		border-radius: 4px;
		font-size: 0.6875rem;
		text-transform: uppercase;
		font-weight: 500;
	}

	.primary-badge {
		display: inline-block;
		padding: 0.125rem 0.5rem;
		background: #dcfce7;
		color: #166534;
		border-radius: 4px;
		font-size: 0.6875rem;
		text-transform: uppercase;
		font-weight: 500;
	}

	.name-actions {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		margin-top: 0.75rem;
		padding-top: 0.75rem;
		border-top: 1px solid #f1f5f9;
	}

	.delete-hint {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}
</style>
