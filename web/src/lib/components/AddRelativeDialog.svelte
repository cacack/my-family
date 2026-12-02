<script lang="ts">
	import {
		api,
		formatPersonName,
		missingNameError,
		type Gender,
		type PersonSummary,
		type RelationType
	} from '#lib/api/client.js';
	import { CHILD_RELATIONSHIPS, type ChildRelationship } from './AddChildDialog.svelte';
	import ActionError from './ActionError.svelte';
	import FormRow from './FormRow.svelte';
	import PersonSelector from './PersonSelector.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import type { TreeTargetPerson } from './TreeChart.svelte';
	import type { RelativeActionPick } from './TreeAddRelativeOverlay.svelte';

	interface Props {
		open: boolean;
		targetPerson: TreeTargetPerson | null;
		action: RelativeActionPick | null;
		onSaved: (addedPersonId: string, message: string) => void;
	}

	let {
		open = $bindable(false),
		targetPerson,
		action,
		onSaved
	}: Props = $props();

	let mode: 'create' | 'existing' = $state('create');
	let givenName = $state('');
	let surname = $state('');
	let gender: Gender = $state('unknown');
	let birthDate = $state('');
	let deathDate = $state('');
	let existingPerson: PersonSummary | null = $state(null);

	let childRelationship: ChildRelationship = $state('biological');
	let selectedFamilyId = $state('');
	let partnerRelationType: RelationType = $state('marriage');
	let marriageDate = $state('');

	// For adding a sibling when the target person does not have a parent family yet (DI-005 requires >= 1 partner)
	let resolvedChildFamilyId: string | null = $state(null);
	let loadingContext = $state(false);
	let sharedParentGivenName = $state('');
	let sharedParentSurname = $state('');

	let saving = $state(false);
	let error: string | null = $state(null);

	function defaultSurnameFor(target: TreeTargetPerson | null, pick: RelativeActionPick | null): string {
		if (!target || !pick) return '';
		if (pick.relation === 'partner') return '';
		if (pick.relation === 'parent' && pick.presetGender === 'female') return '';
		return target.surname ?? '';
	}

	$effect(() => {
		if (open && targetPerson && action) {
			mode = 'create';
			givenName = '';
			surname = defaultSurnameFor(targetPerson, action);
			gender = action.presetGender;
			birthDate = '';
			deathDate = '';
			existingPerson = null;
			childRelationship = 'biological';
			partnerRelationType = 'marriage';
			marriageDate = '';
			selectedFamilyId = targetPerson.spouses?.[0]?.family_id ?? '';
			resolvedChildFamilyId = targetPerson.child_family_id ?? null;
			sharedParentGivenName = '';
			sharedParentSurname = targetPerson.surname ?? '';
			error = null;

			if (
				(action.relation === 'sibling' || action.relation === 'parent') &&
				!targetPerson.child_family_id
			) {
				loadingContext = true;
				api
					.getPerson(targetPerson.id)
					.then((detail) => {
						if (detail.family_as_child?.id) {
							resolvedChildFamilyId = detail.family_as_child.id;
						}
					})
					.catch(() => {
						// Ignore context fetch errors; submission will handle or create
					})
					.finally(() => {
						loadingContext = false;
					});
			}
		}
	});

	const excludeIds = $derived.by(() => {
		if (!targetPerson) return [];
		const ids = [targetPerson.id];
		for (const sp of targetPerson.spouses ?? []) {
			ids.push(sp.id);
		}
		return ids;
	});

	const needsSharedParent = $derived(
		action?.relation === 'sibling' && !loadingContext && !resolvedChildFamilyId
	);

	async function handleSubmit(e: Event) {
		e.preventDefault();
		if (!targetPerson || !action || saving) return;

		error = null;

		if (mode === 'create') {
			const nameErr = missingNameError({
				given_name: givenName.trim(),
				surname: surname.trim()
			});
			if (nameErr) {
				error = nameErr;
				return;
			}
		} else if (!existingPerson) {
			error = 'Select a person to link.';
			return;
		}

		if (needsSharedParent) {
			const parentErr = missingNameError({
				given_name: sharedParentGivenName.trim(),
				surname: sharedParentSurname.trim()
			});
			if (parentErr) {
				error = `Shared parent: ${parentErr}`;
				return;
			}
		}

		saving = true;
		try {
			let relativeId: string;
			let relativeDisplayName: string;

			if (mode === 'create') {
				const created = await api.createPerson({
					given_name: givenName.trim(),
					surname: surname.trim(),
					gender,
					...(birthDate.trim() ? { birth_date: birthDate.trim() } : {}),
					...(deathDate.trim() ? { death_date: deathDate.trim() } : {})
				});
				relativeId = created.id;
				relativeDisplayName = formatPersonName(created);
			} else {
				relativeId = existingPerson!.id;
				relativeDisplayName = formatPersonName(existingPerson!);
			}

			if (action.relation === 'parent') {
				if (resolvedChildFamilyId) {
					const fam = await api.getFamily(resolvedChildFamilyId);
					if (!fam.partner1_id) {
						await api.updateFamily(fam.id, {
							partner1_id: relativeId,
							version: fam.version
						});
					} else if (!fam.partner2_id) {
						await api.updateFamily(fam.id, {
							partner2_id: relativeId,
							version: fam.version
						});
					} else {
						throw { message: 'Both parent slots are already filled for this family.' };
					}
				} else {
					const fam = await api.createFamily({
						partner1_id: relativeId,
						relationship_type: 'marriage'
					});
					resolvedChildFamilyId = fam.id;
					await api.addChildToFamily(fam.id, {
						person_id: targetPerson.id,
						relationship_type: 'biological'
					});
				}
			} else if (action.relation === 'partner') {
				await api.createFamily({
					partner1_id: targetPerson.id,
					partner2_id: relativeId,
					relationship_type: partnerRelationType,
					...(marriageDate.trim() ? { marriage_date: marriageDate.trim() } : {})
				});
			} else if (action.relation === 'child') {
				let famId = selectedFamilyId;
				if (!famId) {
					const fam = await api.createFamily({
						partner1_id: targetPerson.id,
						relationship_type: 'unknown'
					});
					famId = fam.id;
				}
				await api.addChildToFamily(famId, {
					person_id: relativeId,
					relationship_type: childRelationship
				});
			} else if (action.relation === 'sibling') {
				let famId = resolvedChildFamilyId;
				if (!famId) {
					const parent = await api.createPerson({
						given_name: sharedParentGivenName.trim(),
						surname: sharedParentSurname.trim(),
						gender: 'unknown'
					});
					const fam = await api.createFamily({
						partner1_id: parent.id,
						relationship_type: 'unknown'
					});
					famId = fam.id;
					resolvedChildFamilyId = fam.id;
					await api.addChildToFamily(famId, {
						person_id: targetPerson.id,
						relationship_type: 'biological'
					});
				}
				await api.addChildToFamily(famId, {
					person_id: relativeId,
					relationship_type: childRelationship
				});
			}

			open = false;
			onSaved(relativeId, `Added ${relativeDisplayName}`);
		} catch (err) {
			error = (err as { message?: string }).message || 'Failed to add relative.';
		} finally {
			saving = false;
		}
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>{action?.title ?? 'Add relative'}</Dialog.Title>
			<Dialog.Description>
				{#if targetPerson}
					Add or link a relative for {targetPerson.name}.
				{/if}
			</Dialog.Description>
		</Dialog.Header>

		<div class="mode-toggle" role="group" aria-label="How to add this relative">
			<button
				type="button"
				aria-pressed={mode === 'create'}
				onclick={() => (mode = 'create')}
				disabled={saving}
			>
				Create new person
			</button>
			<button
				type="button"
				aria-pressed={mode === 'existing'}
				onclick={() => (mode = 'existing')}
				disabled={saving}
			>
				Link existing person
			</button>
		</div>

		<form onsubmit={handleSubmit} class="add-relative-form">
			{#if mode === 'create'}
				<FormRow>
					<label class="field">
						Given Name
						<input
							type="text"
							bind:value={givenName}
							placeholder="e.g., John"
							disabled={saving}
						/>
					</label>
					<label class="field">
						Surname
						<input
							type="text"
							bind:value={surname}
							placeholder="e.g., Smith"
							disabled={saving}
						/>
					</label>
				</FormRow>

				<fieldset class="gender-group" disabled={saving}>
					<legend>Gender</legend>
					<div class="gender-toggle">
						<button
							type="button"
							aria-pressed={gender === 'male'}
							onclick={() => (gender = 'male')}
						>
							Male
						</button>
						<button
							type="button"
							aria-pressed={gender === 'female'}
							onclick={() => (gender = 'female')}
						>
							Female
						</button>
						<button
							type="button"
							aria-pressed={gender === 'unknown'}
							onclick={() => (gender = 'unknown')}
						>
							Unknown
						</button>
					</div>
				</fieldset>

				<FormRow>
					<label class="field">
						<span>Birth Date <span class="optional">(optional)</span></span>
						<input
							type="text"
							bind:value={birthDate}
							placeholder="e.g., 12 DEC 1974"
							disabled={saving}
						/>
					</label>
					<label class="field">
						<span>Death Date <span class="optional">(optional)</span></span>
						<input
							type="text"
							bind:value={deathDate}
							placeholder="e.g., 2020"
							disabled={saving}
						/>
					</label>
				</FormRow>
			{:else}
				<PersonSelector
					label="Relative"
					selectedPerson={existingPerson}
					onSelect={(picked) => (existingPerson = picked)}
					{excludeIds}
					disabled={saving}
				/>
			{/if}

			{#if action?.relation === 'child' || action?.relation === 'sibling'}
				<label class="field">
					Relationship to the parents
					<select bind:value={childRelationship} disabled={saving}>
						{#each CHILD_RELATIONSHIPS as option (option.value)}
							<option value={option.value}>{option.label}</option>
						{/each}
					</select>
				</label>
			{/if}

			{#if action?.relation === 'child' && (targetPerson?.spouses?.length ?? 0) > 0}
				<label class="field">
					Other parent
					<select bind:value={selectedFamilyId} disabled={saving}>
						{#each targetPerson?.spouses ?? [] as sp (sp.family_id)}
							<option value={sp.family_id}>{sp.name || 'Unknown'}</option>
						{/each}
						<option value="">No second parent (new family)</option>
					</select>
				</label>
			{/if}

			{#if action?.relation === 'partner'}
				<FormRow>
					<label class="field">
						Relationship Type
						<select bind:value={partnerRelationType} disabled={saving}>
							<option value="marriage">Marriage</option>
							<option value="partnership">Partnership</option>
							<option value="unknown">Unknown</option>
						</select>
					</label>
					<label class="field">
						<span>Marriage Date <span class="optional">(optional)</span></span>
						<input
							type="text"
							bind:value={marriageDate}
							placeholder="e.g., 15 JUN 2000"
							disabled={saving}
						/>
					</label>
				</FormRow>
			{/if}

			{#if needsSharedParent}
				<fieldset class="shared-parent-box" disabled={saving}>
					<legend>Shared Parent</legend>
					<p class="shared-parent-hint">
						{targetPerson?.name} does not have a parent family yet. Name one shared parent to link them as siblings.
					</p>
					<FormRow>
						<label class="field">
							Parent Given Name
							<input
								type="text"
								bind:value={sharedParentGivenName}
								placeholder="e.g., Francis"
							/>
						</label>
						<label class="field">
							Parent Surname
							<input
								type="text"
								bind:value={sharedParentSurname}
								placeholder="e.g., Hooey"
							/>
						</label>
					</FormRow>
				</fieldset>
			{/if}

			{#if error}
				<ActionError message={error} />
			{/if}

			<Dialog.Footer>
				<Button
					type="button"
					variant="outline"
					disabled={saving}
					onclick={() => (open = false)}
				>
					Cancel
				</Button>
				<Button type="submit" disabled={saving || (mode === 'existing' && !existingPerson)}>
					{saving ? 'Saving...' : action?.title ?? 'Save'}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

<style>
	.mode-toggle,
	.gender-toggle {
		display: flex;
		gap: 0;
	}

	.mode-toggle {
		margin-bottom: 0.5rem;
	}

	.mode-toggle button,
	.gender-toggle button {
		flex: 1;
		padding: 0.5rem 0.75rem;
		border: 1px solid #cbd5e1;
		background: #ffffff;
		font-size: 0.875rem;
		font-weight: 500;
		color: #334155;
		cursor: pointer;
	}

	.mode-toggle button:first-child,
	.gender-toggle button:first-child {
		border-radius: 6px 0 0 6px;
	}

	.mode-toggle button:last-child,
	.gender-toggle button:last-child {
		border-radius: 0 6px 6px 0;
	}

	.mode-toggle button:not(:first-child),
	.gender-toggle button:not(:first-child) {
		border-left: none;
	}

	.mode-toggle button[aria-pressed='true'],
	.gender-toggle button[aria-pressed='true'] {
		background: var(--color-action);
		color: #ffffff;
		border-color: var(--color-action);
	}

	.add-relative-form {
		display: flex;
		flex-direction: column;
		gap: 1rem;
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		font-weight: 600;
		color: #374151;
	}

	.optional {
		font-weight: 400;
		color: var(--color-text-muted);
	}

	.field input,
	.field select {
		padding: 0.625rem 0.75rem;
		border: 1px solid #d1d5db;
		border-radius: 6px;
		font-size: 0.875rem;
		font-weight: 400;
		background: #ffffff;
		color: #0f172a;
	}

	.field input:focus,
	.field select:focus {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 1px;
	}

	.gender-group {
		border: none;
		padding: 0;
		margin: 0;
	}

	.gender-group legend {
		font-size: 0.875rem;
		font-weight: 600;
		color: #374151;
		margin-bottom: 0.375rem;
	}

	.shared-parent-box {
		border: 1px solid #cbd5e1;
		border-radius: 8px;
		padding: 0.875rem;
		margin: 0;
		background: #f8fafc;
	}

	.shared-parent-box legend {
		font-size: 0.875rem;
		font-weight: 600;
		color: #1e293b;
		padding: 0 0.25rem;
	}

	.shared-parent-hint {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		margin: 0 0 0.75rem;
	}
</style>
