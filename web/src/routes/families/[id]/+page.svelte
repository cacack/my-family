<script lang="ts">
	import { can, isVisitor } from '#lib/stores/access.svelte.js';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { tick } from 'svelte';
	import {
		api,
		isVersionConflict,
		recordLoadError,
		type LoadFailure,
		type FamilyChild,
		type FamilyDetail,
		type PersonSummary,
		type RollbackResponse,
		formatGenDate,
		formatPersonName,
		formatFamilyName,
		type RelationType
	} from '#lib/api/client.js';
	import AddChildDialog from '#lib/components/AddChildDialog.svelte';
	import AssociationSection from '#lib/components/AssociationSection.svelte';
	import LifeEventSection from '#lib/components/LifeEventSection.svelte';
	import PartnerPickers, { partnerChanges } from '#lib/components/PartnerPickers.svelte';
	import PersonCard from '#lib/components/PersonCard.svelte';
	import ProfilePhoto from '#lib/components/ProfilePhoto.svelte';
	import PrivacyBadges from '#lib/components/PrivacyBadges.svelte';
	import PrivacyFields from '#lib/components/PrivacyFields.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import LiveRegion from '#lib/components/LiveRegion.svelte';
	import ChangeHistory from '#lib/components/ChangeHistory.svelte';
	import ExternalLinks from '#lib/components/ExternalLinks.svelte';
	import InfoSection from '#lib/components/InfoSection.svelte';
	import MediaGallery from '#lib/components/MediaGallery.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import SaveConflict from '#lib/components/SaveConflict.svelte';
	import ActionError from '#lib/components/ActionError.svelte';
	import RestorePointBrowser from '#lib/components/RestorePointBrowser.svelte';
	import RollbackConfirmDialog from '#lib/components/RollbackConfirmDialog.svelte';
	import RollbackSuccessBanner from '#lib/components/RollbackSuccessBanner.svelte';
	import { createShortcutHandler } from '#lib/keyboard/useShortcuts.svelte.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import ActionBar from '#lib/components/ActionBar.svelte';
	import FormRow from '#lib/components/FormRow.svelte';
	import CoordinateFields from '#lib/components/CoordinateFields.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import { ROLLBACK_MAINLINE_ONLY } from '#lib/utils/rollbackScope.js';
	import { RELATION_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';
	import { DISCARD_EDITS_PROMPT, SaveConflictFlow, type ConflictRow } from '#lib/utils/saveConflict.svelte.js';
	import {
		asDatePhrase,
		dateErrorAttrs,
		dateErrorId,
		dateFieldError,
		focusFirstInvalid,
		savedAsNotes,
		savedAsText,
		stillStored,
		type DateFieldError,
		type SavedAs
	} from '#lib/utils/dateInput.js';
	import { coordinateChange, coordinatePairError, toDecimalDegrees, type CoordinateError } from '#lib/utils/coordinates.js';
	import { pickedOrigin, type CoordinatePick } from '#lib/utils/geocode.js';

	let family: FamilyDetail | null = $state(null);
	let loading = $state(true);
	// A failed load replaces the page; a failed save or refresh is shown
	// inline and leaves the page and the form intact (#899); a failed delete
	// is shown in its dialog.
	let loadError: LoadFailure | null = $state(null);
	let actionError: string | null = $state(null);
	let editing = $state(false);
	let saving = $state(false);
	let saveError: string | null = $state(null);
	// The edits a save conflict compares and carries over: the form's fields
	// and the chosen partners, by id.
	type FamilyEdits = typeof formData & { partner1_id: string; partner2_id: string };
	// `family` is replaced before "Save my edits" saves because `saveFamily`
	// takes its version, and its "sent only when changed" baseline, from it.
	const saveConflict = new SaveConflictFlow<FamilyDetail, FamilyEdits>({
		base: () => family,
		formFrom: (saved) => ({
			...formFrom(saved),
			partner1_id: saved.partner1_id ?? '',
			partner2_id: saved.partner2_id ?? ''
		}),
		form: () => ({ ...formData, partner1_id: partner1?.id ?? '', partner2_id: partner2?.id ?? '' }),
		adopt: (latest, { partner1_id, partner2_id, ...fields }) => {
			// A partner the edits don't change is the latest one; otherwise it is
			// the one the user chose, still in the picker.
			if (partner1_id === (latest.partner1_id ?? '')) {
				partner1 = partnerSummary(latest.partner1_id, latest.partner1);
			}
			if (partner2_id === (latest.partner2_id ?? '')) {
				partner2 = partnerSummary(latest.partner2_id, latest.partner2);
			}
			family = latest;
			formData = fields;
		},
		save: () => saveFamily(),
		// A coordinate pair is one location (#1033).
		together: [['marriage_place_latitude', 'marriage_place_longitude']]
	});
	// A save refused for the marriage date, shown beside it (#1112); an
	// unreadable one is offered to keep as text (#978).
	let dateError: DateFieldError<'marriage_date'> | null = $state(null);
	// The coordinate input a save was stopped for (#1033).
	let coordinateError: CoordinateError | null = $state(null);
	// The geocoder candidate picked into the inputs (#1607).
	let picked: CoordinatePick | null = $state(null);
	// The marriage date, when the last save stored it in another form than
	// typed (#978).
	let savedAs: SavedAs | undefined = $state();
	let historyExpanded = $state(false);
	let historyTab: 'history' | 'restore' = $state('history');
	let historyCount: number | null = $state(null);

	// Rollback is mainline-only (ADR-005, #824); see ROLLBACK_MAINLINE_ONLY.
	const rollbackOnMainlineOnly = $derived(activeBranch.id !== null);
	// Rolling back needs the owner (ADR-007); for anyone else the history is
	// only the change log.
	const canRollback = $derived(can('owner') && !rollbackOnMainlineOnly);

	// Rollback state
	let rollbackDialog = $state({ open: false, targetVersion: 0, targetSummary: '' });
	let rollbackSuccess: { show: boolean; message: string; changes?: Record<string, unknown> } = $state({ show: false, message: '' });

	// Children: the Add child dialog and the Remove child confirmation.
	let addChildOpen = $state(false);
	let removeOpen = $state(false);
	let removeTarget: FamilyChild | null = $state(null);
	let childrenSection: InfoSection | undefined = $state();
	let mediaGallery: MediaGallery | undefined = $state();

	let deleteOpen = $state(false);
	let discardOpen = $state(false);
	// The server refuses deleting a family with children; the loaded family
	// says so already, so the dialog explains instead of warning (#1113).
	const deleteRefusal = $derived.by(() =>
		family?.children?.length
			? 'This family still has children. Remove them from the family first.'
			: null
	);

	// Polite live region for the outcome of saves and child changes.
	let liveRegion: LiveRegion | undefined = $state();
	function announce(message: string) {
		liveRegion?.announce(message);
	}

	// The partner pickers of the edit form.
	let partner1: PersonSummary | null = $state(null);
	let partner2: PersonSummary | null = $state(null);
	// A family must keep at least one partner; the server refuses clearing both.
	const hasPartner = $derived(!!partner1 || !!partner2);

	/** The family's partners and children: none of them can be added as a child. */
	function linkedIds(current: FamilyDetail | null): string[] {
		if (!current) return [];
		return [
			...(current.partner1_id ? [current.partner1_id] : []),
			...(current.partner2_id ? [current.partner2_id] : []),
			...childIdsOf(current)
		];
	}

	function childIdsOf(current: FamilyDetail | null): string[] {
		return (current?.children ?? []).map((child) => child.person_id);
	}

	const linkedPersonIds = $derived(linkedIds(family));
	const childIds = $derived(childIdsOf(family));

	// Form state
	let formData = $state({
		relationship_type: 'unknown' as RelationType,
		marriage_date: '',
		marriage_place: '',
		// In signed decimal degrees, as typed (#1033).
		marriage_place_latitude: '',
		marriage_place_longitude: '',
		private: false
	});

	async function loadFamily(id: string) {
		loading = true;
		loadError = null;
		try {
			family = await api.getFamily(id);
			resetForm();
			savedAs = stillStored(savedAs, formFrom(family).marriage_date);
		} catch (e) {
			loadError = recordLoadError(e, 'family');
			family = null;
		} finally {
			loading = false;
		}
		if (family) {
			await loadHistoryCount(id);
		}
	}

	/**
	 * Re-read the family after a change made on this page, without the loading
	 * state: the page stays mounted, so focus and open dialogs are not lost.
	 */
	async function refreshFamily(id: string) {
		family = await api.getFamily(id);
		resetForm();
		await loadHistoryCount(id);
	}

	// Guards loadHistoryCount against a slower, older request overwriting a newer one.
	let historyCountRequest = 0;

	/**
	 * The History badge count, loaded independently of the family (#823): if it
	 * fails the badge is dropped but the page still renders. The History panel
	 * reports its own load error when opened.
	 */
	async function loadHistoryCount(id: string) {
		const request = ++historyCountRequest;
		// A visitor has no History panel.
		if (isVisitor()) return;
		try {
			const response = await api.getFamilyHistory(id, { limit: 1, offset: 0 });
			if (request === historyCountRequest) historyCount = response.total;
		} catch (e) {
			if (request === historyCountRequest) historyCount = null;
			console.warn('Failed to load the family history count', e);
		}
	}

	function toggleHistory() {
		historyExpanded = !historyExpanded;
	}

	function handleSelectVersion(version: number, summary: string) {
		if (!canRollback) return;
		rollbackDialog = { open: true, targetVersion: version, targetSummary: summary };
	}

	async function handleRollbackConfirm(response: RollbackResponse) {
		rollbackDialog = { open: false, targetVersion: 0, targetSummary: '' };
		if (family) {
			await loadFamily(family.id);
		}
		historyTab = 'history';
		rollbackSuccess = {
			show: true,
			message: response.message || 'Successfully restored to version ' + response.new_version,
			changes: response.changes
		};
	}

	function handleRollbackCancel() {
		rollbackDialog = { open: false, targetVersion: 0, targetSummary: '' };
	}

	function dismissRollbackSuccess() {
		rollbackSuccess = { show: false, message: '' };
	}

	/** A partner as the picker shows it; a partner without a summary keeps its id. */
	function partnerSummary(
		id: string | undefined,
		summary: PersonSummary | undefined
	): PersonSummary | null {
		if (!id) return null;
		if (summary) return summary;
		return { id, given_name: '', surname: '' };
	}

	/** The edit form's values for a family as saved. */
	function formFrom(saved: FamilyDetail): typeof formData {
		return {
			relationship_type: saved.relationship_type || 'unknown',
			marriage_date: saved.marriage_date?.raw || '',
			marriage_place: saved.marriage_place || '',
			marriage_place_latitude: toDecimalDegrees(saved.marriage_place_latitude, 'latitude'),
			marriage_place_longitude: toDecimalDegrees(saved.marriage_place_longitude, 'longitude'),
			private: saved.private === true
		};
	}

	function resetForm() {
		if (family) {
			partner1 = partnerSummary(family.partner1_id, family.partner1);
			partner2 = partnerSummary(family.partner2_id, family.partner2);
			formData = formFrom(family);
		}
		picked = null;
	}

	function partnerName(partner: PersonSummary | null): string {
		return partner ? formatPersonName(partner) || 'Unknown' : '';
	}

	function relationLabel(value: string): string {
		return RELATION_TYPE_OPTIONS.find((option) => option.value === value)?.label ?? value;
	}

	/** A partner's name by id, from the pickers or the latest saved version. */
	function partnerNameById(id: unknown): string {
		const latest = saveConflict.latest;
		const known = [partner1, partner2];
		if (latest) {
			known.push(
				partnerSummary(latest.partner1_id, latest.partner1),
				partnerSummary(latest.partner2_id, latest.partner2)
			);
		}
		return id ? partnerName(known.find((partner) => partner?.id === id) ?? null) : '';
	}

	// The edit form's fields, in its order, for comparing with the latest version.
	const conflictRows: ConflictRow<FamilyEdits>[] = [
		{ key: 'partner1_id', label: 'Partner 1', format: partnerNameById },
		{ key: 'partner2_id', label: 'Partner 2', format: partnerNameById },
		{ key: 'relationship_type', label: 'Relationship Type', format: (value) => relationLabel(String(value)) },
		{ key: 'marriage_date', label: 'Marriage Date' },
		{ key: 'marriage_place', label: 'Marriage Place' },
		{ key: 'marriage_place_latitude', label: 'Marriage Place latitude' },
		{ key: 'marriage_place_longitude', label: 'Marriage Place longitude' },
		{ key: 'private', label: 'Private', format: (value) => (value ? 'Yes' : 'No') }
	];

	// The Edit button and the form replace each other, so focus is moved
	// explicitly or it falls to the page body.
	let editButton: HTMLElement | null = $state(null);
	let editForm: HTMLFormElement | null = $state(null);

	async function focusFirstField() {
		await tick();
		editForm?.querySelector<HTMLElement>('input, select, textarea, button')?.focus();
	}

	async function focusEditButton() {
		await tick();
		editButton?.focus();
	}

	function startEdit() {
		resetForm();
		saveError = null;
		saveConflict.clear();
		dateError = null;
		coordinateError = null;
		savedAs = undefined;
		actionError = null;
		editing = true;
		focusFirstField();
	}

	function cancelEdit() {
		resetForm();
		saveError = null;
		saveConflict.clear();
		dateError = null;
		coordinateError = null;
		editing = false;
		focusEditButton();
	}

	async function saveFamily() {
		if (!family || !hasPartner) return;
		const pair = { latitude: formData.marriage_place_latitude, longitude: formData.marriage_place_longitude };
		const savedPair = { latitude: family.marriage_place_latitude, longitude: family.marriage_place_longitude };
		coordinateError = coordinatePairError(pair, formData.marriage_place, savedPair);
		if (coordinateError) {
			focusFirstInvalid(editForm);
			return;
		}
		// Left out when it is as stored, so the API keeps it and its origin.
		const coordinates = coordinateChange(pair, savedPair);
		saving = true;
		saveError = null;
		saveConflict.clear();
		dateError = null;
		// Refreshing the family resets the form, so the date as typed is kept.
		const typedDate = { marriage_date: formData.marriage_date };
		try {
			await api.updateFamily(family.id, {
				// Sent only when changed, so saving a family with no type
				// doesn't set one.
				relationship_type:
					formData.relationship_type !== (family.relationship_type || 'unknown')
						? formData.relationship_type
						: undefined,
				// An empty string clears the field; an omitted one is left unchanged.
				marriage_date: formData.marriage_date,
				marriage_place: formData.marriage_place,
				...(coordinates && {
					marriage_place_latitude: coordinates.latitude,
					marriage_place_longitude: coordinates.longitude,
					marriage_place_coordinates_origin: pickedOrigin(pair, picked, formData.marriage_place)
				}),
				// Sent only when changed, like the relationship type.
				private: formData.private !== (family.private === true) ? formData.private : undefined,
				...partnerChanges(family, partner1, partner2),
				version: family.version
			});
			await refreshFamily(family.id);
			if (family) savedAs = savedAsNotes(typedDate, formFrom(family)).marriage_date;
			editing = false;
			focusEditButton();
			announce('Family saved');
		} catch (e) {
			// Only a stale version is compared with the latest (#940); other 409s
			// are refusals, and a family that can't be re-read shows the refusal.
			const id = family.id;
			if (!(isVersionConflict(e) && (await saveConflict.load(() => api.getFamily(id))))) {
				dateError = dateFieldError(e, ['marriage_date']);
				if (dateError) focusFirstInvalid(editForm);
				else saveError = (e as { message?: string }).message || 'Failed to save';
			}
		} finally {
			saving = false;
		}
	}

	/** Save an unreadable marriage date as a date phrase, so it is kept as text (#978). */
	function keepDateAsText() {
		formData.marriage_date = asDatePhrase(formData.marriage_date);
		saveFamily();
	}

	/** Run from the delete dialog, which shows a failure. */
	async function deleteFamily() {
		if (!family) return;
		await api.deleteFamily(family.id);
		goto('/families', { state: { notice: `The ${getPartnerDisplay()} family was deleted.` } });
	}

	function childName(child: FamilyChild): string {
		return child.person ? formatPersonName(child.person) : 'Unknown';
	}

	async function handleChildAdded(_child: FamilyChild, person: PersonSummary) {
		if (!family) return;
		try {
			await refreshFamily(family.id);
		} catch (e) {
			actionError =
				'The child was added, but the family could not be reloaded: ' +
				((e as { message?: string }).message || 'unknown error');
			return;
		}
		announce(`${formatPersonName(person)} added as a child`);
	}

	function openRemoveChild(child: FamilyChild) {
		removeTarget = child;
		removeOpen = true;
	}

	/** Run from the remove dialog, which shows a failure. */
	async function confirmRemoveChild() {
		if (!family || !removeTarget) return;
		const target = removeTarget;
		await api.removeChildFromFamily(family.id, target.person_id);
		await refreshFamily(family.id);
		announce(`${childName(target)} removed from this family`);
	}

	function getPartnerDisplay(): string {
		return family ? formatFamilyName(family) : '';
	}

	$effect(() => {
		const id = page.params.id;
		if (id) {
			// A create that stored the date in another form says so here (#996).
			savedAs = page.state.savedAs?.marriage_date;
			loadFamily(id);
		}
	});

	// Keyboard shortcut handlers
	const { handleKeydown } = createShortcutHandler('family-detail', {
		// The Edit button is hidden from a viewer, so its shortcut is too (#1493).
		'edit': () => {
			if (!editing && family && !loading && can('editor')) {
				startEdit();
			}
		},
		'save': () => {
			if (editing && !saving) {
				saveFamily();
			}
		},
		// Escape is easy to press by accident, so it asks before dropping edits (#1097).
		'cancel': () => {
			if (!editing || discardOpen) return;
			if (saveConflict.hasEdits()) discardOpen = true;
			else cancelEdit();
		}
	});

	/** The page's h1, which the breadcrumb ends with. A soft navigation keeps the last record while loading. */
	const heading = $derived.by(() => {
		if (loading) return 'Family';
		if (loadError) return loadError.title;
		return family ? getPartnerDisplay() : 'Family';
	});
</script>

<svelte:head>
	<title>{family ? getPartnerDisplay() : 'Family'} | My Family</title>
</svelte:head>

<svelte:window onkeydown={handleKeydown} />

<LiveRegion bind:this={liveRegion} />

<ConfirmDialog
	bind:open={deleteOpen}
	title={`Delete the ${family ? getPartnerDisplay() : ''} family?`}
	description="This cannot be undone."
	refusal={deleteRefusal}
	onconfirm={deleteFamily}
/>

<ConfirmDialog
	bind:open={discardOpen}
	title={DISCARD_EDITS_PROMPT}
	description="The changes you made in this form will be lost."
	confirmLabel="Discard"
	cancelLabel="Keep editing"
	onconfirm={cancelEdit}
	focusAfterConfirm={focusEditButton}
/>

{#snippet familyActions()}
	{#if family}
		<Button variant="outline" href="/families/{family.id}/group-sheet">Group Sheet</Button>
		{#if can('editor')}
			<Button variant="outline" onclick={startEdit} bind:ref={editButton}>Edit</Button>
			<Button variant="destructive" onclick={() => (deleteOpen = true)}>Delete</Button>
		{/if}
	{/if}
{/snippet}

<div class="family-page">
	<ActionBar title={heading} back={{ href: '/families', label: 'Families' }} actions={family && !editing ? familyActions : undefined} />

	{#if loading}
		<LoadingState />
	{:else if loadError}
		<ErrorState {...loadError} onRetry={() => loadFamily(page.params.id ?? '')} />
	{:else if family}
		{#if actionError}
			<ActionError message={actionError} />
		{/if}
		{#if editing}
			<form class="edit-form" bind:this={editForm} onsubmit={(e) => { e.preventDefault(); saveFamily(); }}>
				<h2 class="edit-title">{getPartnerDisplay()}</h2>

				<PartnerPickers bind:partner1 bind:partner2 excludeIds={childIds} disabled={saving} />

				<FormRow>
					<label>
						Relationship Type
						<select bind:value={formData.relationship_type}>
							{#each RELATION_TYPE_OPTIONS as option (option.value)}
								<option value={option.value}>{option.label}</option>
							{/each}
						</select>
					</label>
				</FormRow>

				<FormRow>
					<div class="date-field">
						<label>
							Marriage Date
							<input type="text" bind:value={formData.marriage_date} {...dateErrorAttrs(dateError, 'marriage_date')} placeholder="e.g., 1 JAN 1850 or about 1850" />
						</label>
						{#if dateError}
							<ActionError
								id={dateErrorId('marriage_date')}
								message={dateError.message}
								action={dateError.unreadable ? { label: 'Keep as text', onclick: keepDateAsText, disabled: saving } : undefined}
							/>
						{/if}
					</div>
					<div class="place-field">
						<label>
							Marriage Place
							<input type="text" bind:value={formData.marriage_place} />
						</label>
						<CoordinateFields
							id="marriage-place"
							place="Marriage Place"
							bind:latitude={formData.marriage_place_latitude}
							bind:longitude={formData.marriage_place_longitude}
							error={coordinateError}
							lookup={formData.marriage_place}
							bind:picked
							saved={{
								latitude: family.marriage_place_latitude,
								longitude: family.marriage_place_longitude,
								origin: family.marriage_place_coordinates_origin
							}}
							placePair={formData.marriage_place === (family.marriage_place || '') ? family.marriage_place_resolved : undefined}
						/>
					</div>
				</FormRow>

				<PrivacyFields noun="family" bind:private={formData.private} />

				<!-- Beside the Save button, where the user is looking when it fails. -->
				{#if saveConflict.latest}
					<SaveConflict
						noun="family"
						fields={saveConflict.fields(conflictRows)}
						onKeepMine={saveConflict.keepMine}
						onUseLatest={() => {
							saveConflict.useLatest();
							focusFirstField();
						}}
						busy={saving}
					/>
				{:else if saveError}
					<ActionError message={saveError} />
				{/if}

				<div class="form-actions">
					<Button variant="outline" onclick={cancelEdit} disabled={saving}>Cancel</Button>
					<Button type="submit" disabled={saving || !hasPartner}>
						{saving ? 'Saving...' : 'Save Changes'}
					</Button>
				</div>
			</form>
		{:else}
			<div class="family-detail">
				<div class="family-header">
					<h1>{getPartnerDisplay()}</h1>
					{#if family.relationship_type}
						<span class="relationship-badge">{family.relationship_type}</span>
					{/if}
					<PrivacyBadges private={family.private} noun="family" />
				</div>

				<div class="partners-section">
					<h2>Partners</h2>
					<div class="partners-grid">
						{#if family.partner1}
							<PersonCard person={family.partner1} href="/persons/{family.partner1.id}" />
						{/if}

						{#if family.partner2}
							<PersonCard person={family.partner2} href="/persons/{family.partner2.id}" />
						{/if}
					</div>
				</div>

				{#if family.marriage_date || family.marriage_place}
					<InfoSection
						title="Marriage"
						hideEmpty
						fields={[
							{ label: 'Date', value: formatGenDate(family.marriage_date), note: savedAsText(savedAs) },
							{ label: 'Place', value: family.marriage_place }
						]}
					/>
				{/if}

				<InfoSection
					bind:this={childrenSection}
					title={`Children${family.children && family.children.length > 0 ? `\u00a0(${family.children.length})` : ''}`}
				>
					{#snippet actions()}
						{#if can('editor')}
							<Button variant="outline" size="sm" onclick={() => (addChildOpen = true)}>Add child</Button>
						{/if}
					{/snippet}
					{#if family.children && family.children.length > 0}
						<ul class="children-list">
							{#each family.children as child (child.person_id)}
								<li>
									<ProfilePhoto mediaId={child.person?.profile_photo_id} gender={child.person?.gender} size="sm" />
									<a href="/persons/{child.person?.id || child.person_id}">
										{childName(child)}
									</a>
									{#if child.relationship_type && child.relationship_type !== 'biological'}
										<span class="child-type">({child.relationship_type})</span>
									{/if}
									<PrivacyBadges living={child.person?.living} private={child.person?.private} redacted={child.person?.redacted} />
									{#if can('editor')}
										<button
											type="button"
											class="remove-child"
											aria-label="Remove {childName(child)} from this family"
											onclick={() => openRemoveChild(child)}
										>
											Remove
										</button>
									{/if}
								</li>
							{/each}
						</ul>
					{:else}
						<p class="empty-message">No children recorded</p>
					{/if}
				</InfoSection>

				<LifeEventSection ownerType="family" ownerId={family.id} onDeleted={() => mediaGallery?.reload()} />

				<AssociationSection ownerType="family" ownerId={family.id} />

				<InfoSection title="Media">
					<MediaGallery bind:this={mediaGallery} ownerType="family" ownerId={family.id} />
				</InfoSection>

				<!-- Guard here (in addition to ExternalLinks' own empty check) so the
				     "External links" heading is suppressed when there are none. -->
				{#if family.external_ids && family.external_ids.length > 0}
					<InfoSection title="External links">
						<ExternalLinks externalIds={family.external_ids} />
					</InfoSection>
				{/if}

				{#if rollbackSuccess.show}
					<RollbackSuccessBanner
						message={rollbackSuccess.message}
						changes={rollbackSuccess.changes}
						onDismiss={dismissRollbackSuccess}
					/>
				{/if}

				<!-- A visitor may not read the change log (ADR-008 §4). -->
				{#if !isVisitor()}
					<div class="history-section">
						<button class="history-header" onclick={toggleHistory}>
							<h2>
								History
								{#if historyCount !== null}
									<Badge variant="outline" class="ml-2">{historyCount}</Badge>
								{/if}
							</h2>
							<span class="expand-icon">{historyExpanded ? '−' : '+'}</span>
						</button>
						{#if historyExpanded}
							{#if !can('owner')}
								<!-- Only the owner rolls back, so there is no Restore tab. -->
							{:else if rollbackOnMainlineOnly}
								<p class="rollback-mainline-only" role="note">{ROLLBACK_MAINLINE_ONLY}</p>
							{:else}
								<div class="history-tabs" role="group" aria-label="History view">
									<button
										type="button"
										class="tab-btn"
										aria-pressed={historyTab === 'history'}
										onclick={() => historyTab = 'history'}
									>
										Change Log
									</button>
									<button
										type="button"
										class="tab-btn"
										aria-pressed={historyTab === 'restore'}
										onclick={() => historyTab = 'restore'}
									>
										Restore
									</button>
								</div>
							{/if}
							<div class="history-content">
								{#if historyTab === 'history' || !canRollback}
									<ChangeHistory entityType="family" entityId={family.id} />
								{:else}
									<RestorePointBrowser
										entityType="family"
										entityId={family.id}
										currentVersion={family.version}
										onSelectVersion={handleSelectVersion}
									/>
								{/if}
							</div>
						{/if}
					</div>
				{/if}

				{#if canRollback}
					<RollbackConfirmDialog
						open={rollbackDialog.open}
						entityType="family"
						entityId={family.id}
						entityName={getPartnerDisplay()}
						currentVersion={family.version}
						targetVersion={rollbackDialog.targetVersion}
						targetSummary={rollbackDialog.targetSummary}
						onConfirm={handleRollbackConfirm}
						onCancel={handleRollbackCancel}
					/>
				{/if}

				<AddChildDialog
					bind:open={addChildOpen}
					familyId={family.id}
					familyName={getPartnerDisplay()}
					excludeIds={linkedPersonIds}
					onAdded={handleChildAdded}
				/>

				<ConfirmDialog
					bind:open={removeOpen}
					title="Remove this child from the family?"
					description={`${removeTarget ? childName(removeTarget) : ''} will no longer be recorded as a child of ${getPartnerDisplay()}. The person is kept; only the link is removed, and it stays in the family's history.`}
					confirmLabel="Remove child"
					busyLabel="Removing..."
					onconfirm={confirmRemoveChild}
					focusAfterConfirm={() => childrenSection?.focusHeading()}
				/>
			</div>
		{/if}
	{/if}
</div>

<style>
	.family-page {
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.rollback-mainline-only {
		margin: 0 0 0.75rem;
		font-size: 0.8125rem;
		font-style: italic;
		color: var(--color-text-muted);
		line-height: 1.5;
	}

	.family-detail {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	.family-header {
		margin-bottom: 1.5rem;
		padding-bottom: 1.5rem;
		border-bottom: 1px solid #e2e8f0;
	}

	.family-header h1 {
		margin: 0 0 0.5rem;
		font-size: 1.5rem;
		color: #1e293b;
	}

	.relationship-badge {
		display: inline-block;
		padding: 0.25rem 0.75rem;
		background: #f1f5f9;
		border-radius: 4px;
		font-size: 0.875rem;
		color: #475569;
		text-transform: capitalize;
	}

	.partners-section {
		margin-bottom: 1.5rem;
	}

	.partners-section h2 {
		margin: 0 0 0.75rem;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
	}

	.partners-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(12rem, 100%), 1fr));
		gap: 1rem;
	}

	.remove-child {
		/* At the row's end: the row is a flex line. */
		margin-left: auto;
		padding: 0.125rem 0.5rem;
		border: 1px solid transparent;
		border-radius: 6px;
		background: none;
		color: #b91c1c;
		font-size: 0.8125rem;
		cursor: pointer;
	}

	.remove-child:hover {
		background: #fef2f2;
		border-color: #fecaca;
	}

	.remove-child:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 1px;
	}

	.children-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.children-list li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
		padding: 0.5rem 0;
		border-bottom: 1px solid #f1f5f9;
	}

	.children-list li:last-child {
		border-bottom: none;
	}

	.children-list a {
		color: #1e293b;
		text-decoration: none;
	}

	.children-list a:hover {
		color: var(--color-link);
	}

	.child-type {
		color: var(--color-text-muted);
		font-size: 0.75rem;
		margin-left: 0.5rem;
	}

	.empty-message {
		margin: 0;
		color: var(--color-text-muted);
		font-size: 0.875rem;
		font-style: italic;
	}

	/* Edit form styles */
	.edit-form {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	.edit-title {
		margin: 0 0 1.5rem;
		font-size: 1.25rem;
		color: #1e293b;
	}

	label {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	/* The date input's label with any refusal of it underneath (#1112). */
	.date-field,
	.place-field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
	}

	input,
	select {
		padding: 0.625rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	input:focus,
	select:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.form-actions {
		display: flex;
		justify-content: flex-end;
		gap: 0.75rem;
		margin-top: 1.5rem;
		padding-top: 1rem;
		border-top: 1px solid #e2e8f0;
	}

	/* History section styles */
	.history-section {
		margin-top: 1.5rem;
		padding-top: 1.5rem;
		border-top: 1px solid #e2e8f0;
	}

	.history-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		width: 100%;
		padding: 0;
		border: none;
		background: none;
		cursor: pointer;
		text-align: left;
	}

	.history-header h2 {
		display: flex;
		align-items: center;
		margin: 0;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
	}

	.expand-icon {
		font-size: 1.25rem;
		font-weight: 600;
		color: #64748b;
	}

	.history-content {
		margin-top: 1rem;
	}

	/* History tab styles */
	.history-tabs {
		display: flex;
		gap: 0;
		margin-top: 0.75rem;
		margin-bottom: 0.75rem;
		border-bottom: 2px solid #e2e8f0;
	}

	.tab-btn {
		padding: 0.5rem 1rem;
		border: none;
		background: none;
		font-size: 0.8125rem;
		font-weight: 500;
		color: var(--color-text-muted);
		cursor: pointer;
		border-bottom: 2px solid transparent;
		margin-bottom: -2px;
		transition: color 0.15s, border-color 0.15s;
	}

	.tab-btn:hover {
		color: #475569;
	}

	.tab-btn[aria-pressed='true'] {
		color: var(--color-link);
		border-bottom-color: #3b82f6;
	}
</style>
