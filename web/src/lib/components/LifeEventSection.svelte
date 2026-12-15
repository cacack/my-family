<script lang="ts">
	/**
	 * A person's (#1621) or a family's (#1949) life events: burials,
	 * residences, emigrations, or engagements, banns, divorces and the other
	 * events beside the record's birth, death or marriage, in the order the
	 * API lists them (by date, undated last). An editor adds, edits and
	 * deletes them here; a viewer sees the list only. Birth, death and
	 * marriage rows the list can hold (an imported negative assertion, a
	 * competing death) belong to the owner's record, which the API changes
	 * only through that record, so they offer Delete alone, to remove an
	 * assertion that proves wrong (#1951); a row holding the record's own
	 * detail is left out: the person page shows it on its timeline through
	 * `onLoaded`; the family page passes no `onLoaded`, so the detail of a
	 * family's record marriage is not shown there.
	 */
	import {
		api,
		formatGenDate,
		isVersionConflict,
		type ApiError,
		type FactType,
		type LifeEvent,
		type LifeEventCreate,
		type LifeEventList,
		type LifeEventUpdate
	} from '#lib/api/client.js';
	import { can } from '#lib/stores/access.svelte.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import InfoSection from './InfoSection.svelte';
	import FormRow from './FormRow.svelte';
	import ActionError from './ActionError.svelte';
	import ConfirmDialog, { type ErrorLink } from './ConfirmDialog.svelte';
	import EmptyState from './EmptyState.svelte';
	import LoadingState from './LoadingState.svelte';
	import SaveConflict from './SaveConflict.svelte';
	import { FAMILY_LIFE_EVENT_TYPE_OPTIONS, PERSON_LIFE_EVENT_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';
	import { SaveConflictFlow, type ConflictRow } from '#lib/utils/saveConflict.svelte.js';
	import {
		asDatePhrase,
		dateErrorAttrs,
		dateErrorId,
		dateFieldError,
		focusFirstInvalid,
		type DateFieldError
	} from '#lib/utils/dateInput.js';
	import { isRecordFactRow, lifeEventLabel, listedLifeEvents } from '#lib/utils/lifeEvents.js';
	import CoordinateFields from './CoordinateFields.svelte';
	import {
		coordinateChange,
		coordinatePairError,
		toDecimalDegrees,
		type CoordinateError,
		type GedcomCoordinates
	} from '#lib/utils/coordinates.js';

	type OwnerType = 'person' | 'family';

	interface Props {
		ownerType: OwnerType;
		ownerId: string;
		/** Called with every row the API returned, after each load. */
		onLoaded?: (events: LifeEvent[]) => void;
		/** Called after an event is deleted, which moves media placed under it onto the owner (#1945). */
		onDeleted?: () => void;
	}

	let { ownerType, ownerId, onLoaded, onDeleted }: Props = $props();

	let section: InfoSection | undefined = $state();

	/** What differs between a person's and a family's list: its endpoints, types and wording. */
	const OWNERS: Record<
		OwnerType,
		{
			list: (id: string) => Promise<LifeEventList>;
			create: (id: string, data: LifeEventCreate) => Promise<LifeEvent>;
			typeOptions: typeof PERSON_LIFE_EVENT_TYPE_OPTIONS;
			typeHint: string;
			emptyHint: string;
		}
	> = {
		person: {
			list: (id) => api.getPersonLifeEvents(id),
			create: (id, data) => api.createPersonLifeEvent(id, data),
			typeOptions: PERSON_LIFE_EVENT_TYPE_OPTIONS,
			typeHint: 'Birth and death are edited on the person.',
			emptyHint: 'Add a burial, a residence, an emigration or another event.'
		},
		family: {
			list: (id) => api.getFamilyLifeEvents(id),
			create: (id, data) => api.createFamilyLifeEvent(id, data),
			typeOptions: FAMILY_LIFE_EVENT_TYPE_OPTIONS,
			typeHint: 'The marriage is edited on the family.',
			emptyHint: 'Add an engagement, a divorce, a residence or another event.'
		}
	};
	const owner = $derived(OWNERS[ownerType]);

	/**
	 * The fields an add or edit form sets; the type is fixed once added. The
	 * place's pair is typed in signed decimal degrees (#1948).
	 */
	type EventForm = {
		type_detail: string;
		date: string;
		place: string;
		place_latitude: string;
		place_longitude: string;
		description: string;
	};
	/** The text fields, sent as typed; the pair is sent with `coordinateChange`. */
	const FORM_FIELDS = ['type_detail', 'date', 'place', 'description'] as const;
	/** The API names a refused date `date` (`details.field`). */
	const DATE_FIELDS = ['date'] as const;

	let events: LifeEvent[] = $state([]);
	const listed = $derived(listedLifeEvents(events));
	let loading = $state(true);
	let loadFailed = $state(false);

	let adding = $state(false);
	/** The event whose edit form is open. */
	let editing: LifeEvent | null = $state(null);
	let factType: FactType | '' = $state('');
	let form: EventForm = $state(emptyForm());
	let formEl: HTMLFormElement | undefined = $state();
	let saving = $state(false);
	let formError: string | null = $state(null);
	let dateError: DateFieldError<'date'> | null = $state(null);
	/** The coordinate input a save was stopped for (#1948). */
	let coordinateError: CoordinateError | null = $state(null);
	/** A refusal outside a form, such as a delete of a version changed since. */
	let actionError: string | null = $state(null);

	let deleteTarget: LifeEvent | null = $state(null);
	let deleteOpen = $state(false);
	/** "Delete this burial?", or "Delete "No birth"?" for a negative assertion (#1951). */
	const deleteTitle = $derived.by(() => {
		if (!deleteTarget) return 'Delete this event?';
		const label = lifeEventLabel(deleteTarget);
		return deleteTarget.is_negated ? `Delete "${label}"?` : `Delete this ${label.toLowerCase()}?`;
	});

	const conflict = new SaveConflictFlow<LifeEvent, EventForm>({
		base: () => editing,
		formFrom,
		form: () => form,
		adopt: (latest, values) => {
			editing = latest;
			form = values;
		},
		save: () => saveEdit(),
		// A coordinate pair is one location (#1033).
		together: [['place_latitude', 'place_longitude']]
	});
	const conflictRows: ConflictRow<EventForm>[] = [
		{ key: 'type_detail', label: 'Detail' },
		{ key: 'date', label: 'Date' },
		{ key: 'place', label: 'Place' },
		{ key: 'place_latitude', label: 'Place latitude' },
		{ key: 'place_longitude', label: 'Place longitude' },
		{ key: 'description', label: 'Description' }
	];

	function emptyForm(): EventForm {
		return { type_detail: '', date: '', place: '', place_latitude: '', place_longitude: '', description: '' };
	}

	function formFrom(event: LifeEvent): EventForm {
		return {
			type_detail: event.type_detail ?? '',
			date: event.date?.raw ?? '',
			place: event.place ?? '',
			place_latitude: toDecimalDegrees(event.place_latitude, 'latitude'),
			place_longitude: toDecimalDegrees(event.place_longitude, 'longitude'),
			description: event.description ?? ''
		};
	}

	/** The pair as typed. */
	function typedPair() {
		return { latitude: form.place_latitude, longitude: form.place_longitude };
	}

	/** The event's stored pair; none on an add form. */
	function savedPair(event: LifeEvent | null): GedcomCoordinates | undefined {
		return event ? { latitude: event.place_latitude, longitude: event.place_longitude } : undefined;
	}

	/** Stop a save for a pair that can't be sent, shown on its input; true when stopped. */
	function refuseCoordinates(saved?: GedcomCoordinates): boolean {
		coordinateError = coordinatePairError(typedPair(), form.place, saved);
		if (coordinateError) focusFirstInvalid(formEl);
		return coordinateError !== null;
	}

	/** The pair to send, in GEDCOM form, when it differs from `saved`. */
	function coordinatesUpdate(saved?: GedcomCoordinates) {
		const change = coordinateChange(typedPair(), saved);
		return change && { place_latitude: change.latitude, place_longitude: change.longitude };
	}

	/**
	 * Counts list reads, so a slower, older read (such as the last owner's,
	 * still in flight after a navigation) never overwrites a newer one or
	 * hands the page another owner's rows. Bumped when the owner changes
	 * or the section goes away.
	 */
	let loadRequest = 0;

	function showEvents(items: LifeEvent[]) {
		events = items;
		onLoaded?.(items);
	}

	async function load() {
		const request = ++loadRequest;
		loading = true;
		loadFailed = false;
		try {
			const items = (await owner.list(ownerId)).items;
			if (request === loadRequest) showEvents(items);
		} catch (e) {
			if (request !== loadRequest) return;
			console.error('Failed to load life events:', e);
			loadFailed = true;
		} finally {
			if (request === loadRequest) loading = false;
		}
	}

	function clearFormState() {
		formError = null;
		dateError = null;
		coordinateError = null;
		conflict.clear();
	}

	function openAdd() {
		editing = null;
		factType = '';
		form = emptyForm();
		clearFormState();
		actionError = null;
		adding = true;
	}

	function startEdit(event: LifeEvent) {
		adding = false;
		editing = event;
		form = formFrom(event);
		clearFormState();
		actionError = null;
	}

	function closeForm() {
		adding = false;
		editing = null;
		clearFormState();
	}

	/** A refused save: a date the server can't take is shown on the date field, anything else under the form. */
	function showRefusal(e: unknown, fallback: string) {
		dateError = dateFieldError(e, DATE_FIELDS);
		if (dateError) focusFirstInvalid(formEl);
		else formError = (e as { message?: string }).message || fallback;
	}

	async function saveNew() {
		if (!factType) {
			formError = 'Choose a type.';
			return;
		}
		formError = null;
		dateError = null;
		if (refuseCoordinates()) return;
		const coordinates = coordinatesUpdate();
		saving = true;
		try {
			await owner.create(ownerId, {
				fact_type: factType,
				type_detail: form.type_detail.trim() || undefined,
				date: form.date.trim() || undefined,
				place: form.place.trim() || undefined,
				// A new pair is never a clear, so both halves are strings here.
				place_latitude: coordinates?.place_latitude ?? undefined,
				place_longitude: coordinates?.place_longitude ?? undefined,
				description: form.description.trim() || undefined
			});
			closeForm();
			await load();
		} catch (e) {
			showRefusal(e, 'Failed to add the event');
		} finally {
			saving = false;
		}
	}

	/** The fields changed from `base`, so another writer's change to the others is kept; empty clears. */
	function changes(base: LifeEvent): LifeEventUpdate | null {
		const before = formFrom(base);
		const update: LifeEventUpdate = { version: base.version };
		let changed = false;
		for (const key of FORM_FIELDS) {
			const value = form[key].trim();
			if (value !== before[key].trim()) {
				update[key] = value || null;
				changed = true;
			}
		}
		const coordinates = coordinatesUpdate(savedPair(base));
		if (coordinates) {
			Object.assign(update, coordinates);
			changed = true;
		}
		return changed ? update : null;
	}

	async function saveEdit() {
		const base = editing;
		if (!base) return;
		if (refuseCoordinates(savedPair(base))) return;
		const update = changes(base);
		if (!update) {
			closeForm();
			return;
		}
		saving = true;
		clearFormState();
		try {
			await api.updateLifeEvent(base.id, update);
			closeForm();
			await load();
		} catch (e) {
			// Only a stale version is compared with the latest; any other refusal is shown as it came.
			if (!(isVersionConflict(e) && (await conflict.load(() => latestVersion(base.id))))) {
				showRefusal(e, 'Failed to save the event');
			}
		} finally {
			saving = false;
		}
	}

	/**
	 * The event as saved now, from a fresh list, which the page shows too. It
	 * is a list read of its own, so an older load() still in flight cannot
	 * overwrite it (#1954), and it ends that load's spinner in its place.
	 */
	async function latestVersion(id: string): Promise<LifeEvent> {
		const request = ++loadRequest;
		try {
			const items = (await owner.list(ownerId)).items;
			if (request !== loadRequest) throw new Error('The list was read again since');
			loadFailed = false;
			showEvents(items);
			const latest = items.find((event) => event.id === id);
			if (!latest) throw new Error('The event is no longer listed');
			return latest;
		} finally {
			if (request === loadRequest) loading = false;
		}
	}

	/** Save an unreadable date as a date phrase, so it is kept as text (#978). */
	function keepDateAsText() {
		form.date = asDatePhrase(form.date);
		if (editing) saveEdit();
		else saveNew();
	}

	/**
	 * Run from the delete dialog, which shows any refusal; one for a citation
	 * that names the event links to that citation's source, where it is
	 * removed or moved (#1949). A stale version closes it and says so here
	 * instead, with the list re-read, so the event is deleted only as now saved.
	 */
	async function deleteEvent(event: LifeEvent) {
		actionError = null;
		try {
			await api.deleteLifeEvent(event.id, event.version);
			onDeleted?.();
		} catch (e) {
			if (!isVersionConflict(e)) throw withCitationLink(e);
			actionError = 'This event was changed elsewhere, so it was not deleted. Check it and delete it again.';
		}
		await load();
	}

	/** A refusal for a citation that names the event, with a link to the citation's source. */
	function withCitationLink(e: unknown): unknown {
		const sourceId = (e as ApiError)?.details?.source_id;
		if (typeof sourceId !== 'string') return e;
		const link: ErrorLink = { href: `/sources/${sourceId}`, label: 'Open the citing source' };
		return { ...(e as ApiError), link };
	}

	$effect(() => {
		if (ownerId) {
			closeForm();
			deleteOpen = false;
			actionError = null;
			load();
		}
		return () => {
			loadRequest++;
		};
	});
</script>

<ConfirmDialog
	bind:open={deleteOpen}
	title={deleteTitle}
	description={`It will be removed from this ${ownerType}. This cannot be undone.`}
	onconfirm={() => deleteTarget && deleteEvent(deleteTarget)}
	focusAfterConfirm={() => section?.focusHeading()}
/>

{#snippet eventForm(event: LifeEvent | null)}
	<form
		class="event-form"
		aria-label={event ? `Edit ${lifeEventLabel(event).toLowerCase()}` : 'Add a life event'}
		bind:this={formEl}
		onsubmit={(e) => {
			e.preventDefault();
			if (event) saveEdit();
			else saveNew();
		}}
	>
		<FormRow>
			{#if event}
				<div class="fixed-type">
					<span class="field-label">Type</span>
					<span>{lifeEventLabel(event)}</span>
				</div>
			{:else}
				<label>
					<span>Type <span class="required">*</span></span>
					<select bind:value={factType} required>
						<option value="" disabled>Choose a type</option>
						{#each owner.typeOptions as option (option.value)}
							<option value={option.value}>{option.label}</option>
						{/each}
					</select>
					<span class="field-hint">{owner.typeHint}</span>
				</label>
			{/if}
			<label>
				Detail (GEDCOM TYPE)
				<input type="text" bind:value={form.type_detail} placeholder="e.g., Military service" />
			</label>
		</FormRow>

		<FormRow>
			<div class="date-field">
				<label>
					Date
					<input
						type="text"
						bind:value={form.date}
						{...dateErrorAttrs(dateError, 'date')}
						placeholder="e.g., 12 MAY 1851 or about 1850"
					/>
				</label>
				{#if dateError}
					<ActionError
						id={dateErrorId('date')}
						message={dateError.message}
						action={dateError.unreadable
							? { label: 'Keep as text', onclick: keepDateAsText, disabled: saving }
							: undefined}
					/>
				{/if}
			</div>
			<div class="place-field">
				<label>
					Place
					<input type="text" bind:value={form.place} maxlength="500" />
				</label>
				<CoordinateFields
					id="event-place"
					place="Place"
					bind:latitude={form.place_latitude}
					bind:longitude={form.place_longitude}
					error={coordinateError}
					saved={savedPair(event)}
					placePair={event && form.place === (event.place ?? '') ? event.place_resolved : undefined}
				/>
			</div>
		</FormRow>

		<label>
			Description
			<textarea bind:value={form.description} rows="2" maxlength="2000"></textarea>
		</label>

		{#if conflict.latest}
			<SaveConflict
				noun="event"
				fields={conflict.fields(conflictRows)}
				onKeepMine={conflict.keepMine}
				onUseLatest={conflict.useLatest}
				busy={saving}
			/>
		{:else if formError}
			<ActionError message={formError} />
		{/if}

		<div class="form-actions">
			<Button variant="outline" onclick={closeForm} disabled={saving}>Cancel</Button>
			<Button type="submit" disabled={saving}>
				{saving ? 'Saving...' : event ? 'Save' : 'Add event'}
			</Button>
		</div>
	</form>
{/snippet}

<InfoSection bind:this={section} title="Life events">
	{#snippet badge()}
		{#if listed.length > 0}
			<Badge variant="outline" class="ml-2">{listed.length}</Badge>
		{/if}
	{/snippet}
	{#snippet actions()}
		{#if can('editor') && !adding && !loading && !loadFailed}
			<Button variant="outline" size="sm" onclick={openAdd}>Add event</Button>
		{/if}
	{/snippet}

	{#if actionError}
		<ActionError message={actionError} />
	{/if}

	{#if loading}
		<LoadingState label="Loading life events..." />
	{:else if loadFailed}
		<ActionError
			message="Failed to load life events. Please try again."
			action={{ label: 'Retry', onclick: load }}
		/>
	{:else}
		{#if adding}
			{@render eventForm(null)}
		{/if}
		{#if listed.length === 0}
			{#if !adding}
				<EmptyState
					message="No life events yet."
					description={can('editor') ? owner.emptyHint : undefined}
				/>
			{/if}
		{:else}
			<ul class="event-list">
				{#each listed as event (event.id)}
					<li class="event-item">
						{#if editing?.id === event.id}
							{@render eventForm(event)}
						{:else}
							<div class="event-date" class:undated={!event.date}>
								{event.date ? formatGenDate(event.date) : 'No date'}
							</div>
							<div class="event-body">
								<p class="event-type">
									<strong class:negated={event.is_negated}>{lifeEventLabel(event)}</strong>
									{#if event.type_detail}
										<span class="event-detail">· {event.type_detail}</span>
									{/if}
								</p>
								{#if event.place}
									<p class="event-place">{event.place}</p>
								{/if}
								{#if event.description}
									<p class="event-description">{event.description}</p>
								{/if}
							</div>
							{#if can('editor')}
								<div class="event-actions">
									{#if !isRecordFactRow(event)}
										<Button variant="ghost" size="sm" onclick={() => startEdit(event)}>Edit</Button>
									{/if}
									<Button
										variant="ghost"
										size="sm"
										onclick={() => {
											deleteTarget = event;
											deleteOpen = true;
										}}>Delete</Button
									>
								</div>
							{/if}
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	{/if}
</InfoSection>

<style>
	.event-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.event-item {
		display: grid;
		grid-template-columns: 9rem minmax(0, 1fr) auto;
		gap: 0.25rem 1rem;
		align-items: start;
		padding: 0.75rem 0;
		border-top: 1px solid #f1f5f9;
	}

	.event-item:first-child {
		border-top: none;
		padding-top: 0;
	}

	/* An open form takes the whole row. */
	.event-item:has(.event-form) {
		display: block;
	}

	.event-date {
		font-size: 0.875rem;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.event-date.undated {
		color: var(--color-text-muted);
		font-size: 0.8125rem;
	}

	.event-body p {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.event-type {
		font-size: 0.875rem;
		color: var(--color-text);
	}

	.event-type strong {
		font-weight: 600;
	}

	.event-type strong.negated {
		font-style: italic;
	}

	.event-detail,
	.event-place,
	.event-description {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.event-description {
		white-space: pre-line;
	}

	.event-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem;
	}

	/* Narrow screens: the date sits above the event, the controls below it. */
	@media (max-width: 640px) {
		.event-item {
			grid-template-columns: minmax(0, 1fr);
		}
	}

	.event-form {
		background: #f8fafc;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		padding: 1rem;
		margin-bottom: 1rem;
	}

	.event-form label,
	.fixed-type,
	.date-field,
	.place-field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.fixed-type span:last-child {
		padding: 0.5rem 0;
		color: var(--color-text);
	}

	.required {
		color: #dc2626;
	}

	.field-hint {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.event-form input,
	.event-form select,
	.event-form textarea {
		padding: 0.5rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		font-family: inherit;
		background: white;
		color: var(--color-text);
	}

	.event-form textarea {
		resize: vertical;
	}

	.event-form input:focus,
	.event-form select:focus,
	.event-form textarea:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.form-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: 0.75rem;
		margin-top: 1rem;
		padding-top: 1rem;
		border-top: 1px solid #e2e8f0;
	}
</style>
