<script lang="ts">
	import {
		api,
		formatPersonName,
		missingNameError,
		type AddRelativeRequest,
		type FamilySummary,
		type Gender,
		type PersonSummary,
		type RelationType
	} from '#lib/api/client.js';
	import { CHILD_RELATIONSHIPS, type ChildRelationship } from './AddChildDialog.svelte';
	import ActionError from './ActionError.svelte';
	import FormRow from './FormRow.svelte';
	import LoadingState from './LoadingState.svelte';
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

	interface PartnerFamilyOption {
		family_id: string;
		label: string;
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
	let targetChildRelationship: ChildRelationship = $state('biological');
	const UNSELECTED_FAMILY = '__choose__';
	let partnerFamilyOptions: PartnerFamilyOption[] = $state([]);
	let selectedFamilyId = $state('');
	let partnerRelationType: RelationType = $state('unknown');
	let marriageDate = $state('');

	// Resolved parent family and lookup state when context is not present on the tree node/spouse card
	let resolvedChildFamilyId: string | null = $state(null);
	let loadingContext = $state(false);
	let contextError: string | null = $state(null);
	let contextSeq = 0;
	let sessionSeq = 0;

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

	function initialPartnerOptions(person: TreeTargetPerson): PartnerFamilyOption[] {
		return (person.spouses ?? []).map((sp) => ({
			family_id: sp.family_id,
			label: sp.name || 'Unknown'
		}));
	}

	function buildPartnerFamilyOptions(
		person: TreeTargetPerson,
		families: FamilySummary[]
	): PartnerFamilyOption[] {
		const knownByFamilyId = new Map<string, string>();
		for (const sp of person.spouses ?? []) {
			knownByFamilyId.set(sp.family_id, sp.name || 'Unknown');
		}

		const options: PartnerFamilyOption[] = [];
		const seen = new Set<string>();

		for (const fam of families) {
			seen.add(fam.id);
			const knownLabel = knownByFamilyId.get(fam.id);
			if (knownLabel) {
				options.push({ family_id: fam.id, label: knownLabel });
				continue;
			}

			const p1 = fam.partner1_name?.trim() ?? '';
			const p2 = fam.partner2_name?.trim() ?? '';
			let label: string;
			if (p1 && p2) {
				if (p1 === person.name && p2 !== person.name) {
					label = p2;
				} else if (p2 === person.name && p1 !== person.name) {
					label = p1;
				} else {
					label = `${p1} & ${p2}`;
				}
			} else {
				label = 'Single-parent family';
			}
			options.push({ family_id: fam.id, label });
		}

		return options;
	}

	function loadContext(person: TreeTargetPerson, pick: RelativeActionPick) {
		const needsChildFamilyLookup =
			(pick.relation === 'parent' || pick.relation === 'sibling') && !person.child_family_id;
		const needsPartnerFamiliesLookup = pick.relation === 'child';

		if (!needsChildFamilyLookup && !needsPartnerFamiliesLookup) {
			++contextSeq;
			loadingContext = false;
			contextError = null;
			return;
		}

		const seq = ++contextSeq;
		loadingContext = true;
		contextError = null;

		api
			.getPerson(person.id)
			.then((detail) => {
				if (seq !== contextSeq) return;
				if (needsChildFamilyLookup) {
					resolvedChildFamilyId = detail.family_as_child?.id ?? null;
				}
				if (needsPartnerFamiliesLookup) {
					const options = buildPartnerFamilyOptions(person, detail.families_as_partner ?? []);
					partnerFamilyOptions = options;
					const preselected = person.preselected_family_id;
					if (preselected) {
						selectedFamilyId = options.some((opt) => opt.family_id === preselected)
							? preselected
							: UNSELECTED_FAMILY;
					} else if (!options.some((opt) => opt.family_id === selectedFamilyId)) {
						selectedFamilyId = options[0]?.family_id ?? '';
					}
				}
			})
			.catch((err) => {
				if (seq !== contextSeq) return;
				contextError =
					(err as { message?: string }).message || 'Failed to load family details.';
			})
			.finally(() => {
				if (seq === contextSeq) {
					loadingContext = false;
				}
			});
	}

	$effect(() => {
		if (open && targetPerson && action) {
			++sessionSeq;
			saving = false;
			mode = 'create';
			givenName = '';
			surname = defaultSurnameFor(targetPerson, action);
			gender = action.presetGender;
			birthDate = '';
			deathDate = '';
			existingPerson = null;
			childRelationship = 'biological';
			targetChildRelationship = 'biological';
			partnerRelationType = 'unknown';
			marriageDate = '';
			const initialOptions = initialPartnerOptions(targetPerson);
			partnerFamilyOptions = initialOptions;
			selectedFamilyId =
				targetPerson.preselected_family_id ?? initialOptions[0]?.family_id ?? '';
			resolvedChildFamilyId = targetPerson.child_family_id ?? null;
			sharedParentGivenName = '';
			sharedParentSurname = targetPerson.surname ?? '';
			error = null;

			loadContext(targetPerson, action);
		} else {
			++sessionSeq;
			++contextSeq;
			saving = false;
			loadingContext = false;
			contextError = null;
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
		action?.relation === 'sibling' &&
			!loadingContext &&
			!contextError &&
			!resolvedChildFamilyId
	);

	const createsChildLink = $derived(
		action?.relation === 'child' ||
			action?.relation === 'sibling' ||
			(action?.relation === 'parent' &&
				!loadingContext &&
				!contextError &&
				!resolvedChildFamilyId)
	);

	const needsExplicitFamilyChoice = $derived(
		action?.relation === 'child' && selectedFamilyId === UNSELECTED_FAMILY
	);

	async function handleSubmit(e: Event) {
		e.preventDefault();
		if (!targetPerson || !action || saving || loadingContext || contextError) return;

		error = null;

		if (needsExplicitFamilyChoice) {
			error = 'Choose another parent or select "No second parent (new family)".';
			return;
		}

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

		const saveSeq = sessionSeq;
		const targetId = targetPerson.id;
		saving = true;
		try {
			const payload: AddRelativeRequest = {
				relation: action.relation,
				...(mode === 'create'
					? {
							person: {
								given_name: givenName.trim(),
								surname: surname.trim(),
								gender,
								...(birthDate.trim() ? { birth_date: birthDate.trim() } : {}),
								...(deathDate.trim() ? { death_date: deathDate.trim() } : {})
							}
						}
					: {
							existing_person_id: existingPerson!.id
						})
			};

			if (action.relation === 'parent') {
				if (resolvedChildFamilyId) {
					payload.family_id = resolvedChildFamilyId;
				} else {
					payload.child_relationship_type = childRelationship;
				}
			} else if (action.relation === 'partner') {
				payload.relationship_type = partnerRelationType;
				if (marriageDate.trim()) {
					payload.marriage_date = marriageDate.trim();
				}
			} else if (action.relation === 'child') {
				payload.child_relationship_type = childRelationship;
				if (selectedFamilyId) {
					payload.family_id = selectedFamilyId;
				}
			} else if (action.relation === 'sibling') {
				payload.child_relationship_type = childRelationship;
				if (resolvedChildFamilyId) {
					payload.family_id = resolvedChildFamilyId;
				} else {
					payload.shared_parent = {
						given_name: sharedParentGivenName.trim(),
						surname: sharedParentSurname.trim(),
						gender: 'unknown'
					};
					payload.target_child_relationship_type = targetChildRelationship;
				}
			}

			const result = await api.addPersonRelative(targetId, payload);
			if (saveSeq !== sessionSeq) return;
			open = false;
			onSaved(result.person.id, `Added ${formatPersonName(result.person)}`);
		} catch (err) {
			if (saveSeq !== sessionSeq) return;
			error = (err as { message?: string }).message || 'Failed to add relative.';
		} finally {
			if (saveSeq === sessionSeq) {
				saving = false;
			}
		}
	}
</script>

<Dialog.Root
	{open}
	onOpenChange={(next) => {
		if (!saving) {
			open = next;
		}
	}}
>
	<Dialog.Content
		class="sm:max-w-lg"
		showCloseButton={!saving}
		escapeKeydownBehavior={saving ? 'ignore' : 'close'}
		interactOutsideBehavior={saving ? 'ignore' : 'close'}
	>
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

			{#if loadingContext}
				<LoadingState label="Loading family details..." />
			{/if}

			{#if contextError}
				<ActionError
					message={contextError}
					action={{
						label: 'Retry',
						disabled: saving || loadingContext,
						onclick: () => {
							if (targetPerson && action) {
								loadContext(targetPerson, action);
							}
						}
					}}
				/>
			{/if}

			{#if createsChildLink}
				<label class="field">
					Relationship to the parents
					<select bind:value={childRelationship} disabled={saving}>
						{#each CHILD_RELATIONSHIPS as option (option.value)}
							<option value={option.value}>{option.label}</option>
						{/each}
					</select>
				</label>
			{/if}

			{#if action?.relation === 'child' && (partnerFamilyOptions.length > 0 || selectedFamilyId === UNSELECTED_FAMILY)}
				<label class="field">
					Other parent
					<select bind:value={selectedFamilyId} disabled={saving || loadingContext}>
						{#if selectedFamilyId === UNSELECTED_FAMILY}
							<option value={UNSELECTED_FAMILY}>Choose another parent or new family...</option>
						{/if}
						{#each partnerFamilyOptions as opt (opt.family_id)}
							<option value={opt.family_id}>{opt.label}</option>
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
							<option value="unknown">Unknown</option>
							<option value="marriage">Marriage</option>
							<option value="partnership">Partnership</option>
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
					<label class="field shared-parent-rel">
						{targetPerson?.name ?? 'Target'}'s relationship to shared parent
						<select bind:value={targetChildRelationship} disabled={saving}>
							{#each CHILD_RELATIONSHIPS as option (option.value)}
								<option value={option.value}>{option.label}</option>
							{/each}
						</select>
					</label>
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
				<Button
					type="submit"
					disabled={
						saving ||
						loadingContext ||
						Boolean(contextError) ||
						needsExplicitFamilyChoice ||
						(mode === 'existing' && !existingPerson)
					}
				>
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

	.shared-parent-rel {
		margin-top: 0.75rem;
	}
</style>
