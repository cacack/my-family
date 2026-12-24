<script lang="ts">
	import { can, isVisitor } from '#lib/stores/access.svelte.js';
	import { tick } from 'svelte';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { api, clearedNameError, isVersionConflict, recordLoadError, type LoadFailure, type PersonDetail, type ChangeHistoryResponse, type Media, type ResearchStatus, type LivingOverride, type RollbackResponse, type LifeEvent, formatGenDate, formatPersonName, type Gender } from '#lib/api/client.js';
	import ChangeHistory from '#lib/components/ChangeHistory.svelte';
	import RestorePointBrowser from '#lib/components/RestorePointBrowser.svelte';
	import RollbackConfirmDialog from '#lib/components/RollbackConfirmDialog.svelte';
	import RollbackSuccessBanner from '#lib/components/RollbackSuccessBanner.svelte';
	import MediaGallery from '#lib/components/MediaGallery.svelte';
	import ProfilePhoto from '#lib/components/ProfilePhoto.svelte';
	import AssociationSection from '#lib/components/AssociationSection.svelte';
	import CitationSection from '#lib/components/CitationSection.svelte';
	import EvidencePanel from '#lib/components/EvidencePanel.svelte';
	import NameSection from '#lib/components/NameSection.svelte';
	import LifeEventSection from '#lib/components/LifeEventSection.svelte';
	import PersonTimeline from '#lib/components/PersonTimeline.svelte';
	import PersonPlaces from '#lib/components/PersonPlaces.svelte';
	import UncertaintyBadge from '#lib/components/UncertaintyBadge.svelte';
	import PrivacyBadges from '#lib/components/PrivacyBadges.svelte';
	import PrivacyFields from '#lib/components/PrivacyFields.svelte';
	import CoordinateFields from '#lib/components/CoordinateFields.svelte';
	import RelationshipToYou from '#lib/components/RelationshipToYou.svelte';
	import { createShortcutHandler } from '#lib/keyboard/useShortcuts.svelte.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Ellipsis from '@lucide/svelte/icons/ellipsis';
	import ActionBar from '#lib/components/ActionBar.svelte';
	import FormRow from '#lib/components/FormRow.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import ExternalLinks from '#lib/components/ExternalLinks.svelte';
	import InfoSection from '#lib/components/InfoSection.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import SaveConflict from '#lib/components/SaveConflict.svelte';
	import ActionError from '#lib/components/ActionError.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import LiveRegion from '#lib/components/LiveRegion.svelte';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import { loadHomePerson } from '#lib/stores/homePerson.svelte.js';
	import { ROLLBACK_MAINLINE_ONLY } from '#lib/utils/rollbackScope.js';
	import { GENDER_OPTIONS, LIVING_OVERRIDE_OPTIONS, RESEARCH_STATUS_OPTIONS, optionLabel } from '#lib/utils/enumOptions.js';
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
	import { vitals } from '#lib/utils/vitals.js';
	import { formatAddress, recordDetail } from '#lib/utils/lifeEvents.js';
	import type { InfoField } from '#lib/components/InfoSection.svelte';
	
	const DATE_FIELDS = ['birth_date', 'death_date'] as const;
	type DateField = (typeof DATE_FIELDS)[number];
	const PLACE_FIELDS = ['birth_place', 'death_place'] as const;
	type PlaceField = (typeof PLACE_FIELDS)[number];

	const CHARTS = [
		{ path: 'tree', label: 'Tree' },
		{ path: 'pedigree', label: 'Pedigree' },
		{ path: 'descendancy', label: 'Descendants' },
		{ path: 'ahnentafel', label: 'Ahnentafel' }
	];

	let person: PersonDetail | null = $state(null);
	let loading = $state(true);
	// The placeholder shown instead of a person the reader may not see has
	// only a name and sex, and nothing to edit or research (ADR-008 §3).
	const redacted = $derived.by(() => person?.redacted === true);
	const canEdit = $derived(can('editor') && !redacted);
	// A failed load replaces the page; a failed save or brick-wall
	// change is shown inline and leaves the page and the form intact (#899);
	// a failed delete is shown in its dialog.
	let loadError: LoadFailure | null = $state(null);
	let actionError: string | null = $state(null);
	let saveError: string | null = $state(null);
	// `person` is replaced before "Save my edits" saves because `savePerson`
	// takes its version, and its "sent only when changed" baseline, from it.
	const saveConflict = new SaveConflictFlow<PersonDetail, typeof formData>({
		base: () => person,
		formFrom,
		form: () => formData,
		adopt: (latest, form) => {
			person = latest;
			formData = form;
		},
		save: () => savePerson(),
		// A coordinate pair is one location (#1033).
		together: [
			['birth_place_latitude', 'birth_place_longitude'],
			['death_place_latitude', 'death_place_longitude']
		]
	});
	// The date field a save was refused for, shown beside it (#1112); an
	// unreadable one is offered to keep as text (#978).
	let dateError: DateFieldError<DateField> | null = $state(null);
	// The dates the last save stored in another form than typed (#978).
	let savedAs: Partial<Record<DateField, SavedAs>> = $state({});
	// The coordinate input a save was stopped for, by place (#1033).
	let coordinateErrors: Partial<Record<PlaceField, CoordinateError>> = $state({});
	// The geocoder candidate picked into each place's inputs (#1607).
	let picks: Record<PlaceField, CoordinatePick | null> = $state({ birth_place: null, death_place: null });
	let editing = $state(false);
	let saving = $state(false);
	let deleteOpen = $state(false);
	// The delete dialog opens only once the menu has closed and given focus back
	// to its button: opened sooner, it would return focus to the removed item.
	let deleteChosen = false;
	function openChosenDelete() {
		if (!deleteChosen) return;
		deleteChosen = false;
		setTimeout(() => (deleteOpen = true));
	}
	let discardOpen = $state(false);
	let liveRegion: LiveRegion | undefined = $state();
	// The server refuses deleting a person in any family; the loaded person
	// says so already, so the dialog explains instead of warning (#1113).
	const deleteRefusal = $derived.by(() =>
		person && (person.families_as_partner?.length || person.family_as_child)
			? `${formatPersonName(person)} is a partner or child in a family. Remove them from their families first.`
			: null
	);
	// The person's life event rows, for the timeline (#1031) and for the rows
	// holding the record birth's and death's own detail (cause, age, address),
	// shown on that record rather than as events (#1455).
	let lifeEvents: LifeEvent[] = $state([]);
	let mediaGallery: MediaGallery | undefined = $state();
	function detailFields(factType: 'person_birth' | 'person_death'): InfoField[] {
		const detail = recordDetail(lifeEvents, factType);
		if (!detail) return [];
		return [
			{ label: 'Cause', value: detail.cause },
			{ label: 'Age', value: detail.age },
			{ label: 'Address', value: formatAddress(detail.address) }
		].filter((field) => field.value);
	}
	// The record birth's or death's notes (#1718), shown only when there are some.
	function notesField(notes: string | undefined): InfoField[] {
		return notes ? [{ label: 'Notes', value: notes }] : [];
	}
	let historyExpanded = $state(false);
	let historyTab: 'history' | 'restore' = $state('history');
	let historyCount: number | null = $state(null);
	let mediaCount: number | null = $state(null);

	// Brick wall state.
	//
	// Every other write on this page goes through a branch-scoped operation, but
	// `PUT`/`DELETE /persons/{id}/brick-wall` declare no `branch` parameter, so
	// they would land on the mainline while the banner promises the opposite.
	// The controls are therefore withdrawn on a branch. Brick walls are
	// event-sourced (#802); branch-scoping them is follow-up under #676.
	const brickWallOnMainlineOnly = $derived(activeBranch.id !== null);
	const BRICK_WALL_MAINLINE_ONLY =
		'Brick walls are recorded on the mainline only, so they cannot be changed while a research branch is active.';
	let showBrickWallForm = $state(false);
	let brickWallNote = $state('');
	let brickWallSaving = $state(false);
	let brickWallCelebrating = $state(false);
	let brickWallToast = $state('');

	// Rollback is mainline-only (ADR-005, #824): its version and deleted checks
	// read the mainline, so on a branch the Restore tab and the rollback dialog
	// are withdrawn (the API refuses a branch-scoped rollback as a backstop). The
	// change log stays: on a branch it is the branch's view of the person.
	const rollbackOnMainlineOnly = $derived(activeBranch.id !== null);
	// Rolling back needs the owner (ADR-007); for anyone else the history is
	// only the change log.
	const canRollback = $derived(can('owner') && !rollbackOnMainlineOnly);

	// Rollback state
	let rollbackDialog = $state({ open: false, targetVersion: 0, targetSummary: '' });
	let rollbackSuccess: { show: boolean; message: string; changes?: Record<string, unknown> } = $state({ show: false, message: '' });

	// Form state
	let formData = $state({
		given_name: '',
		surname: '',
		gender: 'unknown' as Gender,
		birth_date: '',
		birth_place: '',
		// In signed decimal degrees, as typed (#1033).
		birth_place_latitude: '',
		birth_place_longitude: '',
		death_date: '',
		death_place: '',
		death_place_latitude: '',
		death_place_longitude: '',
		birth_notes: '',
		death_notes: '',
		notes: '',
		research_status: 'unknown' as ResearchStatus,
		private: false,
		living_override: 'auto' as LivingOverride
	});

	async function loadPerson(id: string) {
		loading = true;
		loadError = null;
		try {
			person = await api.getPerson(id);
			resetForm();
			const stored = formFrom(person);
			savedAs = {
				birth_date: stillStored(savedAs.birth_date, stored.birth_date),
				death_date: stillStored(savedAs.death_date, stored.death_date)
			};
		} catch (e) {
			loadError = recordLoadError(e, 'person');
			person = null;
		} finally {
			loading = false;
		}
		if (person && !person.redacted) {
			await loadCounts(id);
		}
	}

	// Guards loadCounts against a slower, older request overwriting a newer one.
	let countsRequest = 0;

	/**
	 * The badge counts, loaded independently of the person (#823): a count that
	 * fails to load drops its badge but never blanks the page. The History panel
	 * reports its own load error when opened. A visitor has no History panel.
	 */
	async function loadCounts(id: string) {
		const request = ++countsRequest;
		const [history, media] = await Promise.allSettled([
			isVisitor() ? null : api.getPersonHistory(id, { limit: 1, offset: 0 }),
			api.listPersonMedia(id, { limit: 1, offset: 0 })
		]);
		if (request !== countsRequest) return;
		historyCount = history.status === 'fulfilled' ? (history.value?.total ?? null) : null;
		mediaCount = media.status === 'fulfilled' ? media.value.total : null;
		for (const result of [history, media]) {
			if (result.status === 'rejected') {
				console.warn('Failed to load a person badge count', result.reason);
			}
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
		if (person) {
			await loadPerson(person.id);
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

	function handleMediaAdded(media: Media) {
		if (mediaCount !== null) {
			mediaCount++;
		}
	}

	/** The gallery chose, cleared or deleted the profile photo (#1871): the header shows it at once. */
	function handleProfilePhotoChange(mediaId: string | null) {
		if (person) person.profile_photo_id = mediaId ?? undefined;
	}

	/**
	 * A name edit bumps the person's version and, on the primary name, renames
	 * the person (#1093), so the header and form are refreshed in place. While
	 * the person form is open it is left alone: saving it then reports the
	 * stale version instead of silently reverting the name.
	 */
	async function handleNamesChanged() {
		if (!person || editing) return;
		try {
			person = await api.getPerson(person.id);
			resetForm();
		} catch {
			// The header keeps the last loaded person; the next load reports the error.
		}
	}

	async function markBrickWall() {
		if (brickWallOnMainlineOnly) return;
		if (!person || !brickWallNote.trim()) return;
		brickWallSaving = true;
		actionError = null;
		try {
			await api.setPersonBrickWall(person.id, brickWallNote.trim());
			await loadPerson(person.id);
			showBrickWallForm = false;
			brickWallNote = '';
		} catch (e) {
			actionError = (e as { message?: string }).message || 'Failed to mark brick wall';
		} finally {
			brickWallSaving = false;
		}
	}

	async function resolveBrickWall() {
		if (brickWallOnMainlineOnly) return;
		if (!person) return;
		brickWallSaving = true;
		actionError = null;
		try {
			await api.resolvePersonBrickWall(person.id);
			brickWallCelebrating = true;
			brickWallToast = 'Brick wall broken! Great research breakthrough!';
			await loadPerson(person.id);
			setTimeout(() => {
				brickWallCelebrating = false;
				brickWallToast = '';
			}, 3000);
		} catch (e) {
			actionError = (e as { message?: string }).message || 'Failed to resolve brick wall';
		} finally {
			brickWallSaving = false;
		}
	}

	function cancelBrickWallForm() {
		showBrickWallForm = false;
		brickWallNote = '';
	}

	function formatBrickWallDate(dateStr: string): string {
		return new Date(dateStr).toLocaleDateString();
	}

	function formatBrickWallDuration(dateStr: string): string {
		const date = new Date(dateStr);
		const now = new Date();
		const diffMs = now.getTime() - date.getTime();
		const diffDays = Math.floor(diffMs / (1000 * 60 * 60 * 24));
		if (diffDays === 0) return 'today';
		if (diffDays === 1) return '1 day ago';
		if (diffDays < 30) return `${diffDays} days ago`;
		const diffMonths = Math.floor(diffDays / 30);
		if (diffMonths === 1) return '1 month ago';
		if (diffMonths < 12) return `${diffMonths} months ago`;
		const diffYears = Math.floor(diffMonths / 12);
		if (diffYears === 1) return '1 year ago';
		return `${diffYears} years ago`;
	}

	/** The edit form's values for a person as saved. */
	function formFrom(saved: PersonDetail): typeof formData {
		return {
			given_name: saved.given_name,
			surname: saved.surname,
			gender: saved.gender || 'unknown',
			birth_date: saved.birth_date?.raw || '',
			birth_place: saved.birth_place || '',
			birth_place_latitude: toDecimalDegrees(saved.birth_place_latitude, 'latitude'),
			birth_place_longitude: toDecimalDegrees(saved.birth_place_longitude, 'longitude'),
			death_date: saved.death_date?.raw || '',
			death_place: saved.death_place || '',
			death_place_latitude: toDecimalDegrees(saved.death_place_latitude, 'latitude'),
			death_place_longitude: toDecimalDegrees(saved.death_place_longitude, 'longitude'),
			birth_notes: saved.birth_notes || '',
			death_notes: saved.death_notes || '',
			notes: saved.notes || '',
			research_status: saved.research_status || 'unknown',
			private: saved.private === true,
			living_override: saved.living_override || 'auto'
		};
	}

	function resetForm() {
		saveError = null;
		dateError = null;
		coordinateErrors = {};
		picks = { birth_place: null, death_place: null };
		if (person) {
			formData = formFrom(person);
		}
	}

	// The edit form's fields, in its order, for comparing with the latest version.
	const conflictRows: ConflictRow<typeof formData>[] = [
		{ key: 'given_name', label: 'Given Name' },
		{ key: 'surname', label: 'Surname' },
		{ key: 'gender', label: 'Gender', format: (value) => optionLabel(GENDER_OPTIONS, String(value)) },
		{ key: 'research_status', label: 'Research Status', format: (value) => optionLabel(RESEARCH_STATUS_OPTIONS, String(value)) },
		{ key: 'birth_date', label: 'Birth Date' },
		{ key: 'birth_place', label: 'Birth Place' },
		{ key: 'birth_place_latitude', label: 'Birth Place latitude' },
		{ key: 'birth_place_longitude', label: 'Birth Place longitude' },
		{ key: 'birth_notes', label: 'Birth Notes' },
		{ key: 'death_date', label: 'Death Date' },
		{ key: 'death_place', label: 'Death Place' },
		{ key: 'death_place_latitude', label: 'Death Place latitude' },
		{ key: 'death_place_longitude', label: 'Death Place longitude' },
		{ key: 'death_notes', label: 'Death Notes' },
		{ key: 'notes', label: 'Notes' },
		{ key: 'private', label: 'Private', format: (value) => (value ? 'Yes' : 'No') },
		{ key: 'living_override', label: 'Living status', format: (value) => optionLabel(LIVING_OVERRIDE_OPTIONS, String(value)) }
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
		savedAs = {};
		saveError = null;
		saveConflict.clear();
		actionError = null;
		editing = true;
		focusFirstField();
	}

	function cancelEdit() {
		resetForm();
		saveError = null;
		saveConflict.clear();
		editing = false;
		focusEditButton();
	}

	/** A place's typed pair, and the pair stored on `saved`. */
	function coordinatePair(field: PlaceField) {
		return { latitude: formData[`${field}_latitude`], longitude: formData[`${field}_longitude`] };
	}
	function savedPair(saved: PersonDetail, field: PlaceField) {
		return { latitude: saved[`${field}_latitude`], longitude: saved[`${field}_longitude`] };
	}

	/**
	 * A place's pair as the update sends it: left out when it is as stored,
	 * with a geocoded origin while it is the candidate picked (#1607).
	 */
	function coordinatesUpdate(saved: PersonDetail, field: PlaceField) {
		const change = coordinateChange(coordinatePair(field), savedPair(saved, field));
		if (!change) return {};
		const origin = pickedOrigin(coordinatePair(field), picks[field], formData[field]);
		return {
			[`${field}_latitude`]: change.latitude,
			[`${field}_longitude`]: change.longitude,
			...(origin && { [`${field}_coordinates_origin`]: origin })
		};
	}

	async function savePerson() {
		if (!person) return;
		saveError = clearedNameError(person, formData);
		if (saveError) return;
		coordinateErrors = {};
		for (const field of PLACE_FIELDS) {
			const error = coordinatePairError(coordinatePair(field), formData[field], savedPair(person, field));
			if (error) coordinateErrors[field] = error;
		}
		if (Object.keys(coordinateErrors).length) {
			focusFirstInvalid(editForm);
			return;
		}
		saving = true;
		saveConflict.clear();
		dateError = null;
		// Loading the saved person resets the form, so the dates as typed are kept.
		const typedDates = { birth_date: formData.birth_date, death_date: formData.death_date };
		try {
			await api.updatePerson(person.id, {
				// Either name part may be blank (#1054): an empty string clears it.
				given_name: formData.given_name,
				surname: formData.surname,
				// Sent only when changed, so saving a person with no gender
				// doesn't set one.
				gender: formData.gender !== (person.gender || 'unknown') ? formData.gender : undefined,
				// An empty string clears the field; an omitted one is left unchanged.
				birth_date: formData.birth_date,
				birth_place: formData.birth_place,
				death_date: formData.death_date,
				death_place: formData.death_place,
				...coordinatesUpdate(person, 'birth_place'),
				...coordinatesUpdate(person, 'death_place'),
				birth_notes: formData.birth_notes,
				death_notes: formData.death_notes,
				notes: formData.notes,
				// Sent only when changed, so saving a person with no status
				// recorded doesn't set one: both read as "Not assessed".
				research_status:
					formData.research_status !== (person.research_status || 'unknown')
						? formData.research_status
						: undefined,
				// Sent only when changed, like the fields above.
				private: formData.private !== (person.private === true) ? formData.private : undefined,
				living_override:
					formData.living_override !== (person.living_override || 'auto')
						? formData.living_override
						: undefined,
				version: person.version
			});
			await loadPerson(person.id);
			if (person) {
				savedAs = savedAsNotes(typedDates, formFrom(person));
			}
			editing = false;
			focusEditButton();
			liveRegion?.announce('Person saved');
		} catch (e) {
			// Only a stale version is compared with the latest (#940); other 409s
			// are refusals, and a person that can't be re-read shows the refusal.
			const id = person.id;
			if (!(isVersionConflict(e) && (await saveConflict.load(() => api.getPerson(id))))) {
				dateError = dateFieldError(e, DATE_FIELDS);
				if (dateError) focusFirstInvalid(editForm);
				else saveError = (e as { message?: string }).message || 'Failed to save';
			}
		} finally {
			saving = false;
		}
	}

	/** Save an unreadable date as a date phrase, so it is kept as text (#978). */
	function keepDateAsText(field: DateField) {
		formData[field] = asDatePhrase(formData[field]);
		savePerson();
	}

	/** Run from the delete dialog, which shows a failure. */
	async function deletePerson() {
		if (!person) return;
		await api.deletePerson(person.id);
		// The deleted person may have been "me" (#1444).
		loadHomePerson();
		goto('/persons', { state: { notice: `${formatPersonName(person)} was deleted.` } });
	}

	$effect(() => {
		const id = page.params.id;
		if (id) {
			// A create that stored a date in another form says so here (#996).
			savedAs = page.state.savedAs ?? {};
			lifeEvents = [];
			loadPerson(id);
		}
	});

	// Keyboard shortcut handlers
	const { handleKeydown } = createShortcutHandler('person-detail', {
		'edit': () => {
			if (!editing && person && !loading && canEdit) {
				startEdit();
			}
		},
		'save': () => {
			if (editing && !saving) {
				savePerson();
			}
		},
		// Escape is easy to press by accident, so it asks before dropping edits (#1097).
		'cancel': () => {
			if (!editing || discardOpen) return;
			if (saveConflict.hasEdits()) discardOpen = true;
			else cancelEdit();
		}
	});

	// The line under the name: sex, years and age (#1027). A placeholder has no years.
	const summaryLine = $derived.by(() => {
		if (!person) return '';
		const sex = person.gender && optionLabel(GENDER_OPTIONS, person.gender);
		return [sex, redacted ? '' : vitals(person)].filter(Boolean).join(' · ');
	});

	/** The page's h1, which the breadcrumb ends with. A soft navigation keeps the last record while loading. */
	const heading = $derived.by(() => {
		if (loading) return 'Person';
		if (loadError) return loadError.title;
		return person ? formatPersonName(person) : 'Person';
	});
</script>

<svelte:head>
	<title>{person ? formatPersonName(person) : 'Person'} | My Family</title>
</svelte:head>

<svelte:window onkeydown={handleKeydown} />

<LiveRegion bind:this={liveRegion} />

<ConfirmDialog
	bind:open={deleteOpen}
	title={`Delete ${person ? formatPersonName(person) : 'this person'}?`}
	description="This cannot be undone."
	refusal={deleteRefusal}
	onconfirm={deletePerson}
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

{#snippet personActions()}
	{#if person}
		<!-- `child` on Triggers and Items for the reasons given in BranchSwitcher.svelte. -->
		<DropdownMenu.Root>
			<DropdownMenu.Trigger>
				{#snippet child({ props })}
					<Button {...props} variant="outline">Charts <ChevronDown aria-hidden="true" /></Button>
				{/snippet}
			</DropdownMenu.Trigger>
			<DropdownMenu.Content align="end">
				{#each CHARTS as chart (chart.path)}
					<DropdownMenu.Item>
						{#snippet child({ props })}
							<a href="/{chart.path}/{person?.id}" {...props}>{chart.label}</a>
						{/snippet}
					</DropdownMenu.Item>
				{/each}
			</DropdownMenu.Content>
		</DropdownMenu.Root>
		{#if canEdit}
			<Button variant="outline" onclick={startEdit} bind:ref={editButton}>Edit</Button>
			<DropdownMenu.Root>
				<DropdownMenu.Trigger>
					{#snippet child({ props })}
						<Button {...props} variant="outline" size="icon" aria-label="More actions" title="More actions">
							<Ellipsis aria-hidden="true" />
						</Button>
					{/snippet}
				</DropdownMenu.Trigger>
				<DropdownMenu.Content align="end" onCloseAutoFocus={openChosenDelete}>
					<DropdownMenu.Item variant="destructive" onSelect={() => (deleteChosen = true)}>Delete</DropdownMenu.Item>
				</DropdownMenu.Content>
			</DropdownMenu.Root>
		{/if}
	{/if}
{/snippet}

<div class="person-page">
	<ActionBar title={heading} actions={person && !editing ? personActions : undefined} />

	{#if loading}
		<LoadingState />
	{:else if loadError}
		<ErrorState {...loadError} onRetry={() => loadPerson(page.params.id ?? '')} />
	{:else if person}
		{#if actionError}
			<ActionError message={actionError} />
		{/if}
		{#if editing}
			{#snippet dateMessage(field: DateField)}
				{#if dateError?.field === field}
					<ActionError
						id={dateErrorId(field)}
						message={dateError.message}
						action={dateError.unreadable
							? { label: 'Keep as text', onclick: () => keepDateAsText(field), disabled: saving }
							: undefined}
					/>
				{/if}
			{/snippet}

			<form class="edit-form" bind:this={editForm} onsubmit={(e) => { e.preventDefault(); savePerson(); }}>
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
						Gender
						<select bind:value={formData.gender}>
							{#each GENDER_OPTIONS as option (option.value)}
								<option value={option.value}>{option.label}</option>
							{/each}
						</select>
					</label>
					<label>
						Research Status
						<select bind:value={formData.research_status}>
							{#each RESEARCH_STATUS_OPTIONS as option (option.value)}
								<option value={option.value}>{option.label} - {option.description}</option>
							{/each}
						</select>
					</label>
				</FormRow>

				<FormRow>
					<div class="date-field">
						<label>
							Birth Date
							<input type="text" bind:value={formData.birth_date} {...dateErrorAttrs(dateError, 'birth_date')} placeholder="e.g., 1 JAN 1850 or about 1850" />
						</label>
						{@render dateMessage('birth_date')}
					</div>
					<div class="place-field">
						<label>
							Birth Place
							<input type="text" bind:value={formData.birth_place} />
						</label>
						<CoordinateFields
							id="birth-place"
							place="Birth Place"
							bind:latitude={formData.birth_place_latitude}
							bind:longitude={formData.birth_place_longitude}
							error={coordinateErrors.birth_place}
							lookup={formData.birth_place}
							bind:picked={picks.birth_place}
							saved={{
								latitude: person.birth_place_latitude,
								longitude: person.birth_place_longitude,
								origin: person.birth_place_coordinates_origin
							}}
							placePair={formData.birth_place === (person.birth_place || '') ? person.birth_place_resolved : undefined}
						/>
					</div>
				</FormRow>

				<FormRow>
					<label>
						Birth Notes
						<textarea bind:value={formData.birth_notes} rows="2"></textarea>
					</label>
				</FormRow>

				<FormRow>
					<div class="date-field">
						<label>
							Death Date
							<input type="text" bind:value={formData.death_date} {...dateErrorAttrs(dateError, 'death_date')} placeholder="e.g., 15 MAR 1920 or before 1920" />
						</label>
						{@render dateMessage('death_date')}
					</div>
					<div class="place-field">
						<label>
							Death Place
							<input type="text" bind:value={formData.death_place} />
						</label>
						<CoordinateFields
							id="death-place"
							place="Death Place"
							bind:latitude={formData.death_place_latitude}
							bind:longitude={formData.death_place_longitude}
							error={coordinateErrors.death_place}
							lookup={formData.death_place}
							bind:picked={picks.death_place}
							saved={{
								latitude: person.death_place_latitude,
								longitude: person.death_place_longitude,
								origin: person.death_place_coordinates_origin
							}}
							placePair={formData.death_place === (person.death_place || '') ? person.death_place_resolved : undefined}
						/>
					</div>
				</FormRow>

				<FormRow>
					<label>
						Death Notes
						<textarea bind:value={formData.death_notes} rows="2"></textarea>
					</label>
				</FormRow>

				<label>
					Notes
					<textarea bind:value={formData.notes} rows="4"></textarea>
				</label>

				<PrivacyFields
					noun="person"
					bind:private={formData.private}
					bind:livingOverride={formData.living_override}
					living={person.living}
				/>

				<!-- Beside the Save button, where the user is looking when it fails. -->
				{#if saveConflict.latest}
					<SaveConflict
						noun="person"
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
					<Button type="submit" disabled={saving}>
						{saving ? 'Saving...' : 'Save Changes'}
					</Button>
				</div>
			</form>
		{:else}
			<div class="person-detail">
				<div class="person-header" data-gender={person.gender}>
					<ProfilePhoto mediaId={person.profile_photo_id} gender={person.gender} size="lg" />
					<div class="person-title">
						<div class="name-row">
							<h1>{heading}</h1>
							{#if !redacted}
								<UncertaintyBadge status={person.research_status || 'unknown'} showLabel={true} />
							{/if}
							<PrivacyBadges living={person.living} private={person.private} {redacted} />
						</div>
						{#if summaryLine}
							<p class="summary-line" data-testid="person-summary">{summaryLine}</p>
						{/if}
						<RelationshipToYou {person} />
					</div>
				</div>

				{#if redacted}
					<p class="redacted-notice" role="note" data-testid="redacted-notice">
						This person's details are hidden from you. They appear as a placeholder so the
						family tree keeps its shape.
					</p>
				{:else}
					<div class="info-grid">
						<InfoSection
							title="Birth"
							fields={[
								{
									label: 'Date',
									value: formatGenDate(person.birth_date),
									note: savedAsText(savedAs.birth_date)
								},
								{ label: 'Place', value: person.birth_place },
								...detailFields('person_birth'),
								...notesField(person.birth_notes)
							]}
						/>

						<InfoSection
							title="Death"
							fields={[
								{
									label: 'Date',
									value: formatGenDate(person.death_date),
									note: savedAsText(savedAs.death_date)
								},
								{ label: 'Place', value: person.death_place },
								...detailFields('person_death'),
								...notesField(person.death_notes)
							]}
						/>
					</div>

					<LifeEventSection
						ownerType="person"
						ownerId={person.id}
						onLoaded={(events) => (lifeEvents = events)}
						onDeleted={() => mediaGallery?.reload()}
					/>

					<PersonTimeline {person} {lifeEvents} />

					<PersonPlaces {person} {lifeEvents} />

					<!-- Guard here (in addition to ExternalLinks' own empty check) so the
					     "External links" heading is suppressed when there are none. -->
					{#if person.external_ids && person.external_ids.length > 0}
						<InfoSection title="External links">
							<ExternalLinks externalIds={person.external_ids} />
						</InfoSection>
					{/if}

					<!-- Brick Wall Section -->
					<div class="brick-wall-section" class:celebrating={brickWallCelebrating}>
						{#if brickWallToast}
							<div class="brick-wall-toast" role="status" aria-live="polite">
								{brickWallToast}
							</div>
						{/if}

						{#if person.brick_wall_note && !person.brick_wall_resolved_at}
							<!-- Active brick wall -->
							<div class="brick-wall-indicator active">
								<div class="brick-wall-header">
									<Badge variant="destructive" class="gap-1 uppercase text-[0.6875rem] tracking-wide font-semibold">
										<svg viewBox="0 0 24 24" fill="currentColor" class="size-3">
											<path d="M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm1 15h-2v-2h2v2zm0-4h-2V7h2v6z"/>
										</svg>
										Brick Wall
									</Badge>
									{#if person.brick_wall_since}
										<span class="brick-wall-since">Since {formatBrickWallDuration(person.brick_wall_since)}</span>
									{/if}
								</div>
								<p class="brick-wall-note">{person.brick_wall_note}</p>
								{#if !can('editor')}
									<!-- A viewer cannot resolve it. -->
								{:else if brickWallOnMainlineOnly}
									<p class="brick-wall-mainline-only" role="note">{BRICK_WALL_MAINLINE_ONLY}</p>
								{:else}
									<Button
										variant="warning"
										onclick={resolveBrickWall}
										disabled={brickWallSaving}
									>
										{brickWallSaving ? 'Resolving...' : 'Resolve Brick Wall'}
									</Button>
								{/if}
							</div>
						{:else if person.brick_wall_resolved_at}
							<!-- Resolved brick wall -->
							<div class="brick-wall-indicator resolved">
								<div class="brick-wall-header">
									<Badge variant="outline" class="gap-1 border-green-200 bg-green-50 text-green-700 uppercase text-[0.6875rem] tracking-wide font-semibold dark:border-green-800 dark:bg-green-950 dark:text-green-400">
										<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-3">
											<polyline points="20 6 9 17 4 12" />
										</svg>
										Resolved
									</Badge>
									<span class="brick-wall-since">Resolved {formatBrickWallDate(person.brick_wall_resolved_at)}</span>
								</div>
								{#if person.brick_wall_note}
									<p class="brick-wall-note">{person.brick_wall_note}</p>
								{/if}
							</div>
						{:else if !can('editor')}
							<!-- No brick wall, and a viewer cannot mark one. -->
						{:else if brickWallOnMainlineOnly}
							<p class="brick-wall-mainline-only" role="note">{BRICK_WALL_MAINLINE_ONLY}</p>
						{:else}
							<!-- No brick wall — show Mark button -->
							{#if showBrickWallForm}
								<div class="brick-wall-form">
									<label class="brick-wall-form-label">
										Brick wall note
										<textarea
											bind:value={brickWallNote}
											placeholder="Describe the research obstacle..."
											rows="3"
										></textarea>
									</label>
									<div class="brick-wall-form-actions">
										<Button variant="outline" onclick={cancelBrickWallForm} disabled={brickWallSaving}>Cancel</Button>
										<Button
											variant="warning"
											onclick={markBrickWall}
											disabled={brickWallSaving || !brickWallNote.trim()}
										>
											{brickWallSaving ? 'Saving...' : 'Mark as Brick Wall'}
										</Button>
									</div>
								</div>
							{:else}
								<Button variant="outline" onclick={() => showBrickWallForm = true}>
									Mark as Brick Wall
								</Button>
							{/if}
						{/if}
					</div>

					{#if person.notes}
						<InfoSection title="Notes">
							<p class="notes">{person.notes}</p>
						</InfoSection>
					{/if}
				{/if}

				<InfoSection title="Families">
					{#snippet actions()}
						{#if person && canEdit}
							<Button variant="outline" size="sm" href="/families/add?partner1={person.id}">
								Add family
							</Button>
						{/if}
					{/snippet}
					{#if person.families_as_partner && person.families_as_partner.length > 0}
						<ul class="family-list">
							{#each person.families_as_partner as family}
								<li>
									<a href="/families/{family.id}">
										{family.partner1_name || 'Unknown'}
										{#if family.partner2_name} &amp; {family.partner2_name}{/if}
										{#if family.relationship_type}
											<Badge variant="secondary" class="capitalize">{family.relationship_type}</Badge>
										{/if}
									</a>
								</li>
							{/each}
						</ul>
					{:else}
						<p class="empty-links">Not a partner in any family yet.</p>
					{/if}
				</InfoSection>

				<InfoSection title="Parents">
					{#snippet actions()}
						{#if person && !person.family_as_child && canEdit}
							<Button variant="outline" size="sm" href="/families/add?child={person.id}">
								Add parents
							</Button>
						{/if}
					{/snippet}
					{#if person.family_as_child}
						<a href="/families/{person.family_as_child.id}" class="parent-link">
							{person.family_as_child.partner1_name || 'Unknown'}
							{#if person.family_as_child.partner2_name} &amp; {person.family_as_child.partner2_name}{/if}
							{#if person.family_as_child.pedigree_phrase}
								<Badge variant="secondary">{person.family_as_child.pedigree_phrase}</Badge>
							{:else if person.family_as_child.child_relationship_type && person.family_as_child.child_relationship_type !== 'biological'}
								<Badge variant="secondary" class="capitalize">{person.family_as_child.child_relationship_type}</Badge>
							{/if}
						</a>
					{:else}
						<p class="empty-links">No parents recorded.</p>
					{/if}
				</InfoSection>

				{#if !redacted}
					<AssociationSection ownerType="person" ownerId={person.id} />

					<div class="media-section">
						<InfoSection title="Media">
							{#snippet badge()}
								{#if mediaCount !== null && mediaCount > 0}
									<Badge variant="outline" class="ml-2">{mediaCount}</Badge>
								{/if}
							{/snippet}
							<MediaGallery
								bind:this={mediaGallery}
								ownerType="person"
								ownerId={person.id}
								onMediaAdded={handleMediaAdded}
								onProfilePhotoChange={handleProfilePhotoChange}
								profilePhotoId={person.profile_photo_id}
							/>
						</InfoSection>
					</div>

					<CitationSection personId={person.id} />

					<EvidencePanel subjectId={person.id} />

					<NameSection personId={person.id} onNamesChanged={handleNamesChanged} />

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
										<ChangeHistory entityType="person" entityId={person.id} />
									{:else}
										<RestorePointBrowser
											entityType="person"
											entityId={person.id}
											currentVersion={person.version}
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
							entityType="person"
							entityId={person.id}
							entityName={formatPersonName(person)}
							currentVersion={person.version}
							targetVersion={rollbackDialog.targetVersion}
							targetSummary={rollbackDialog.targetSummary}
							onConfirm={handleRollbackConfirm}
							onCancel={handleRollbackCancel}
						/>
					{/if}
				{/if}
			</div>
		{/if}
	{/if}
</div>

<style>
	.person-page {
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.person-detail {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	.person-header {
		display: flex;
		align-items: center;
		gap: 1rem;
		margin-bottom: 1.5rem;
		padding-bottom: 1.5rem;
		border-bottom: 1px solid #e2e8f0;
	}

	.name-row {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		flex-wrap: wrap;
	}

	.person-title {
		min-width: 0;
	}

	.person-title h1 {
		margin: 0;
		overflow-wrap: anywhere;
		font-size: 1.5rem;
		color: #1e293b;
	}

	.summary-line {
		margin: 0.25rem 0 0;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.redacted-notice {
		margin: 0 0 1.5rem;
		padding: 0.75rem 1rem;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		background: #f8fafc;
		color: #475569;
		font-size: 0.875rem;
	}
	:global(body.high-contrast) .redacted-notice {
		background: var(--color-bg);
		border-color: var(--a11y-color-border);
		color: var(--color-text);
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

	.notes {
		margin: 0;
		color: #475569;
		font-size: 0.875rem;
		white-space: pre-wrap;
	}

	:global(body.high-contrast) :is(.empty-links, .brick-wall-since) {
		color: var(--color-text-muted);
	}

	.empty-links {
		margin: 0;
		color: var(--color-text-muted);
		font-size: 0.875rem;
		font-style: italic;
	}

	.family-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.family-list li {
		padding: 0.5rem 0;
	}

	.family-list a {
		color: #1e293b;
		text-decoration: none;
	}

	.family-list a:hover {
		color: var(--color-link);
	}

	.parent-link {
		color: #1e293b;
		text-decoration: none;
	}

	.parent-link:hover {
		color: var(--color-link);
	}

	.media-section {
		margin-top: 1.5rem;
		padding-top: 1.5rem;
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

	/* Edit form styles */
	.edit-form {
		background: white;
		border-radius: 12px;
		border: 1px solid #e2e8f0;
		padding: 1.5rem;
	}

	label {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	/* A date input's label with any refusal of it underneath (#1112). */
	.date-field,
	.place-field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
	}

	input,
	select,
	textarea {
		padding: 0.625rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	input:focus,
	select:focus,
	textarea:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	textarea {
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

	/* Brick Wall styles */
	.brick-wall-section {
		margin: 1.5rem 0;
		padding-top: 1.5rem;
		border-top: 1px solid #e2e8f0;
	}

	.brick-wall-toast {
		padding: 0.75rem 1rem;
		margin-bottom: 1rem;
		background: #dcfce7;
		border: 1px solid #86efac;
		border-radius: 8px;
		color: #15803d;
		font-size: 0.875rem;
		font-weight: 500;
		text-align: center;
	}

	.brick-wall-indicator {
		padding: 1rem;
		border-radius: 8px;
		border: 1px solid #e2e8f0;
	}

	.brick-wall-indicator.active {
		border-left: 4px solid #f59e0b;
		background: #fffbeb;
	}

	.brick-wall-indicator.resolved {
		border-left: 4px solid #22c55e;
		background: #f0fdf4;
	}

	.brick-wall-header {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin-bottom: 0.5rem;
	}

	.brick-wall-since {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.brick-wall-note {
		margin: 0 0 0.75rem;
		font-size: 0.8125rem;
		color: #475569;
		line-height: 1.5;
	}

	.rollback-mainline-only {
		margin: 0 0 0.75rem;
		font-size: 0.8125rem;
		font-style: italic;
		color: var(--color-text-muted);
		line-height: 1.5;
	}

	.brick-wall-mainline-only {
		margin: 0;
		font-size: 0.8125rem;
		font-style: italic;
		color: var(--color-text-muted);
		line-height: 1.5;
	}

	.brick-wall-form {
		padding: 1rem;
		background: #f8fafc;
		border-radius: 8px;
		border: 1px solid #e2e8f0;
	}

	.brick-wall-form-label {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.brick-wall-form-actions {
		display: flex;
		justify-content: flex-end;
		gap: 0.5rem;
		margin-top: 0.75rem;
	}

	/* Celebration animation */
	@keyframes celebrate {
		0% { transform: scale(1); }
		50% { transform: scale(1.05); box-shadow: 0 0 20px rgba(34, 197, 94, 0.5); }
		100% { transform: scale(1); }
	}

	.celebrating {
		animation: celebrate 0.6s ease-out;
	}
</style>
