<script lang="ts">
	/**
	 * Historical events (#1893): the events entered for this tree, which an
	 * editor adds, edits and deletes, and the bundled set, whose events an
	 * editor can hide from every timeline and show again. Both are shown on
	 * person timelines by ADR-012's lifetime and country rule.
	 */
	import { tick } from 'svelte';
	import { can } from '#lib/stores/access.svelte.js';
	import { api, isVersionConflict, type HistoricalEvent, type HistoricalEventCategory } from '#lib/api/client.js';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import MainlineNotice from '#lib/components/MainlineNotice.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import LiveRegion from '#lib/components/LiveRegion.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import FormRow from '#lib/components/FormRow.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { HISTORICAL_CATEGORY_LABELS, historicalScope, historicalYears } from '#lib/utils/timeline.js';

	const CATEGORIES = Object.keys(HISTORICAL_CATEGORY_LABELS) as HistoricalEventCategory[];

	let events: HistoricalEvent[] = $state([]);
	let loading = $state(true);
	let loadError: string | null = $state(null);
	let liveRegion: LiveRegion | undefined = $state();

	const userEvents = $derived(events.filter((e) => e.origin === 'user'));
	let filter = $state('');
	const bundledEvents = $derived(
		events.filter((e) => e.origin === 'bundled' && e.name.toLowerCase().includes(filter.trim().toLowerCase()))
	);

	// A save reloads the list while an earlier load may still run: only the
	// latest may land. A hide or show that lands during a load makes the load
	// read again, so a list read before it never undoes it on screen.
	let loadSeq = 0;
	let writeSeq = 0;

	async function load() {
		const seq = ++loadSeq;
		const writes = writeSeq;
		loading = true;
		loadError = null;
		try {
			const items = (await api.listHistoricalEvents()).items;
			if (seq !== loadSeq) return;
			if (writes !== writeSeq) {
				void load();
				return;
			}
			events = items;
		} catch (e) {
			if (seq !== loadSeq) return;
			console.error('Failed to load historical events:', e);
			loadError = 'Failed to load historical events. Please try again.';
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	$effect(() => {
		load();
	});

	// The add and edit form: one per page, editing `editing` or adding when null.
	// A new event starts with no category, so a hurried entry is not filed under one it never chose.
	type Form = { name: string; start_year: string; end_year: string; category: HistoricalEventCategory | ''; countries: string; citations: string };
	const emptyForm = (): Form => ({ name: '', start_year: '', end_year: '', category: '', countries: '', citations: '' });
	let formOpen = $state(false);
	let editing: HistoricalEvent | null = $state(null);
	let form: Form = $state(emptyForm());
	let saving = $state(false);
	let formError: string | null = $state(null);

	let nameInput: HTMLInputElement | null = $state(null);
	let categorySelect: HTMLSelectElement | null = $state(null);
	/** Set when a save was refused for want of a category, until one is chosen. */
	let categoryMissing = $state(false);
	const categoryInvalid = $derived(categoryMissing && form.category === '');

	// The pressed Add Event leaves with the form open, so focus goes to the form's first field.
	async function focusForm() {
		await tick();
		nameInput?.focus();
	}

	function openAdd() {
		editing = null;
		form = emptyForm();
		formError = null;
		categoryMissing = false;
		formOpen = true;
		focusForm();
	}

	function openEdit(event: HistoricalEvent) {
		editing = event;
		form = {
			name: event.name,
			start_year: String(event.start_year),
			end_year: event.end_year != null ? String(event.end_year) : '',
			category: event.category,
			countries: (event.countries ?? []).join('\n'),
			citations: (event.citations ?? []).join('\n')
		};
		formError = null;
		categoryMissing = false;
		formOpen = true;
		focusForm();
	}

	// The header's Add Event is hidden while the form is open (one primary Add per view),
	// so closing an add form returns focus to it.
	let addButton: HTMLElement | null = $state(null);

	async function closeForm() {
		const wasAdding = editing === null;
		formOpen = false;
		editing = null;
		if (wasAdding) {
			await tick();
			addButton?.focus();
		}
	}

	/** One entry per non-blank line. */
	const lines = (text: string) => text.split('\n').map((l) => l.trim()).filter(Boolean);

	async function save() {
		const name = form.name.trim();
		const start = Number(form.start_year.trim());
		const end = form.end_year.trim() ? Number(form.end_year.trim()) : null;
		if (!name) {
			formError = 'Name is required.';
			return;
		}
		if (!form.start_year.trim() || !Number.isInteger(start) || start === 0) {
			formError = 'Start year must be a year, such as 1889.';
			return;
		}
		if (end !== null && (!Number.isInteger(end) || end <= start)) {
			formError = 'End year must be after the start year; leave it empty for a single year.';
			return;
		}
		const category = form.category;
		if (!category) {
			formError = 'Choose a category; Other is for an event none of them fits.';
			categoryMissing = true;
			categorySelect?.focus();
			return;
		}
		saving = true;
		formError = null;
		const countries = lines(form.countries);
		const citations = lines(form.citations);
		try {
			if (editing) {
				await api.updateHistoricalEvent(editing.id, {
					version: editing.version ?? 1,
					name,
					start_year: start,
					end_year: end,
					category,
					countries: countries.length ? countries : null,
					citations: citations.length ? citations : null
				});
				liveRegion?.announce(`Saved ${name}.`);
			} else {
				await api.createHistoricalEvent({
					name,
					start_year: start,
					end_year: end ?? undefined,
					category,
					countries: countries.length ? countries : undefined,
					citations: citations.length ? citations : undefined
				});
				liveRegion?.announce(`Added ${name}.`);
			}
			closeForm();
			await load();
		} catch (e) {
			if (editing && isVersionConflict(e)) {
				// Keep what was typed, take the latest version, and say so.
				const id = editing.id;
				await load();
				const latest = events.find((ev) => ev.id === id);
				if (latest) {
					editing = latest;
					formError = 'Someone else changed this event since you opened it. Your changes are kept here; check the list, then save again to replace theirs.';
				} else {
					formError = 'Someone else deleted this event since you opened it.';
				}
			} else {
				formError = (e as { message?: string }).message || 'Failed to save the event.';
			}
		} finally {
			saving = false;
		}
	}

	let deleting: HistoricalEvent | null = $state(null);
	let deleteOpen = $state(false);

	let userEventsHeading: HTMLHeadingElement | undefined = $state();

	// Set when a delete met a newer version: a retry from the same dialog must
	// not delete a version nobody confirmed.
	let deleteStale = false;
	const STALE_DELETE =
		'Someone else changed this event since the list was read. Close this, check the event, and delete it again if you still mean to.';

	function openDelete(event: HistoricalEvent) {
		deleting = event;
		deleteStale = false;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (!deleting) return;
		if (deleteStale) throw new Error(STALE_DELETE);
		const target = deleting;
		try {
			await api.deleteHistoricalEvent(target.id, target.version ?? 1);
		} catch (e) {
			if (!isVersionConflict(e)) throw e;
			deleteStale = true;
			await load();
			throw new Error(STALE_DELETE);
		}
		liveRegion?.announce(`Deleted ${target.name}.`);
		deleting = null;
		await load();
	}

	// The bundled events with a hide or show in flight, each settled on its own.
	let toggling: Set<string> = $state(new Set());
	let toggleError: string | null = $state(null);

	async function setHidden(event: HistoricalEvent, hidden: boolean) {
		toggling = new Set(toggling).add(event.id);
		toggleError = null;
		try {
			await api.setBundledHistoricalEventHidden(event.id, hidden);
			writeSeq++;
			events = events.map((e) => (e.id === event.id ? { ...e, hidden: hidden || undefined } : e));
			liveRegion?.announce(hidden ? `${event.name} is hidden from timelines.` : `${event.name} is shown on timelines.`);
		} catch (e) {
			toggleError = (e as { message?: string }).message || `Failed to change ${event.name}.`;
		} finally {
			const next = new Set(toggling);
			next.delete(event.id);
			toggling = next;
		}
	}
</script>

<svelte:head>
	<title>Historical Events | My Family</title>
</svelte:head>

<LiveRegion bind:this={liveRegion} />

<ConfirmDialog
	bind:open={deleteOpen}
	title={`Delete "${deleting?.name ?? ''}"?`}
	description="It leaves every timeline. Its history keeps a record of it."
	confirmLabel="Delete"
	onconfirm={confirmDelete}
	focusAfterConfirm={() => userEventsHeading?.focus()}
/>

<div class="historical-page">
	<PageHeader
		title="Historical Events"
		description="Events shown on a person's timeline when they fall in the person's lifetime and in a country of their places, or apply everywhere."
	>
		{#snippet actions()}
			{#if can('editor') && !formOpen}<Button bind:ref={addButton} onclick={openAdd} disabled={saving}>Add Event</Button>{/if}
		{/snippet}
	</PageHeader>

	<MainlineNotice
		message="Historical events are shared across all branches. Adding, editing, deleting or hiding one here changes the mainline, and every research branch sees the change."
	/>

	{#if formOpen}
		<form class="entity-form" aria-label={editing ? 'Edit historical event' : 'Add historical event'} onsubmit={(e) => { e.preventDefault(); save(); }}>
			<h2>{editing ? `Edit ${editing.name}` : 'Add a historical event'}</h2>
			{#if formError}
				<div id="historical-event-form-error" class="form-error" role="alert">{formError}</div>
			{/if}
			<label>
				<span>Name <span class="required">*</span></span>
				<input type="text" bind:this={nameInput} bind:value={form.name} maxlength="200" required />
			</label>
			<FormRow>
				<label>
					<span>Start year <span class="required">*</span></span>
					<input type="text" inputmode="numeric" bind:value={form.start_year} required />
				</label>
				<label>
					End year
					<input type="text" inputmode="numeric" bind:value={form.end_year} aria-describedby="end-year-hint" />
					<span id="end-year-hint" class="hint">Empty for a single year</span>
				</label>
				<label>
					<span>Category <span class="required">*</span></span>
					<select
						bind:this={categorySelect}
						bind:value={form.category}
						aria-required="true"
						aria-invalid={categoryInvalid ? 'true' : undefined}
						aria-describedby={categoryInvalid ? 'historical-event-form-error' : undefined}
					>
						<option value="" disabled>Choose…</option>
						{#each CATEGORIES as category (category)}
							<option value={category}>{HISTORICAL_CATEGORY_LABELS[category]}</option>
						{/each}
					</select>
				</label>
			</FormRow>
			<label>
				Countries
				<textarea bind:value={form.countries} rows="2" aria-describedby="countries-hint"></textarea>
				<span id="countries-hint" class="hint">One per line, written as the last part of a place, such as Scotland. Empty for worldwide.</span>
			</label>
			<label>
				Citations
				<textarea bind:value={form.citations} rows="3" aria-describedby="citations-hint"></textarea>
				<span id="citations-hint" class="hint">One per line: where the event is documented.</span>
			</label>
			<div class="form-actions">
				<Button variant="outline" onclick={closeForm} disabled={saving}>Cancel</Button>
				<Button type="submit" disabled={saving}>{saving ? 'Saving...' : editing ? 'Save' : 'Add Event'}</Button>
			</div>
		</form>
	{/if}

	{#if loading}
		<LoadingState label="Loading historical events..." />
	{:else if loadError}
		<ErrorState message={loadError} onRetry={load} />
	{:else}
		<section aria-labelledby="user-events-heading">
			<h2 id="user-events-heading" tabindex="-1" bind:this={userEventsHeading}>Entered for this tree</h2>
			{#if userEvents.length === 0}
				<EmptyState message="No events entered yet. Add a local event, such as a mill fire or a county flood, to show it on timelines." />
			{:else}
				<ul class="event-list">
					{#each userEvents as event (event.id)}
						<li class="event">
							<div class="event-main">
								<strong>{event.name}</strong>
								<span class="muted">{historicalYears(event)} · {HISTORICAL_CATEGORY_LABELS[event.category]}</span>
								<span class="muted">{historicalScope(event)}</span>
								{#if event.citations?.length}
									<ul class="citations" aria-label="Citations">
										{#each event.citations as citation, i (i)}
											<li>{citation}</li>
										{/each}
									</ul>
								{/if}
							</div>
							{#if can('editor')}
								<div class="event-actions">
									<Button variant="outline" size="sm" disabled={saving} onclick={() => openEdit(event)} aria-label={`Edit ${event.name}`}>Edit</Button>
									<Button variant="outline" size="sm" disabled={saving} onclick={() => openDelete(event)} aria-label={`Delete ${event.name}`}>Delete</Button>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</section>

		<section aria-labelledby="bundled-events-heading">
			<h2 id="bundled-events-heading">Included with the app</h2>
			<p class="muted">Drawn from Wikidata. A hidden event is left off every timeline in this tree.</p>
			<label class="filter">
				Filter by name
				<input type="search" bind:value={filter} />
			</label>
			{#if toggleError}
				<div class="form-error" role="alert">{toggleError}</div>
			{/if}
			<ul class="event-list">
				{#each bundledEvents as event (event.id)}
					<li class="event" class:hidden-event={event.hidden}>
						<div class="event-main">
							<a href={event.source_url} target="_blank" rel="noopener noreferrer">{event.name}</a>
							<span class="muted">{historicalYears(event)} · {HISTORICAL_CATEGORY_LABELS[event.category]}</span>
							<span class="muted">{historicalScope(event)}</span>
							{#if event.hidden}<span class="badge">Hidden</span>{/if}
						</div>
						{#if can('editor')}
							<div class="event-actions">
								<Button
									variant="outline"
									size="sm"
									disabled={toggling.has(event.id)}
									onclick={() => setHidden(event, !event.hidden)}
									aria-label={`${event.hidden ? 'Show' : 'Hide'} ${event.name}`}
								>
									{event.hidden ? 'Show' : 'Hide'}
								</Button>
							</div>
						{/if}
					</li>
				{:else}
					<li class="muted">No event matches.</li>
				{/each}
			</ul>
		</section>
	{/if}
</div>

<style>
	.historical-page {
		max-width: var(--page-width-list);
		margin: 0 auto;
		padding: 1.5rem;
	}

	section {
		margin-top: 1.5rem;
	}

	section h2 {
		font-size: 1.125rem;
		color: var(--color-text);
		margin: 0 0 0.5rem;
	}

	.muted {
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.entity-form {
		background: var(--color-card);
		color: var(--color-card-foreground);
		border-radius: 12px;
		border: 1px solid var(--color-border);
		padding: 1.5rem;
		display: flex;
		flex-direction: column;
		gap: 1rem;
		margin-bottom: 1.5rem;
	}

	.entity-form h2 {
		margin: 0;
		font-size: 1.125rem;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.entity-form label,
	.filter {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
		min-width: 0;
	}

	.entity-form input,
	.entity-form select,
	.entity-form textarea,
	.filter input {
		padding: 0.625rem 0.75rem;
		border: 1px solid var(--color-input);
		background: var(--color-background);
		color: var(--color-foreground);
		border-radius: 6px;
		font-size: 0.875rem;
		min-width: 0;
	}

	.hint {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.required {
		color: var(--color-destructive);
	}

	.form-error {
		padding: 0.75rem;
		background: var(--color-card);
		border: 1px solid var(--color-destructive);
		border-radius: 6px;
		color: var(--color-destructive);
		font-size: 0.875rem;
	}

	.form-actions {
		display: flex;
		justify-content: flex-end;
		gap: 0.75rem;
		padding-top: 1rem;
		border-top: 1px solid var(--color-border);
	}

	.filter {
		max-width: 20rem;
		margin: 0.75rem 0;
	}

	.event-list {
		list-style: none;
		margin: 0;
		padding: 0;
		background: var(--color-card);
		color: var(--color-card-foreground);
		border: 1px solid var(--color-border);
		border-radius: 12px;
	}

	.event {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem 1rem;
		padding: 0.75rem 1rem;
		border-bottom: 1px solid var(--color-border);
	}

	.event:last-child {
		border-bottom: none;
	}

	.event-list > .muted {
		padding: 0.75rem 1rem;
	}

	.event-main {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0.25rem 0.75rem;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.event-main a {
		color: var(--color-link);
		font-weight: 500;
	}

	.hidden-event .event-main a {
		color: var(--color-text-muted);
		text-decoration: line-through;
	}

	.badge {
		font-size: 0.75rem;
		padding: 0.125rem 0.5rem;
		border-radius: 999px;
		background: var(--color-muted);
		color: var(--color-muted-foreground);
	}

	.citations {
		flex-basis: 100%;
		margin: 0.25rem 0 0;
		padding-left: 1.25rem;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.event-actions {
		display: flex;
		gap: 0.5rem;
	}
</style>
