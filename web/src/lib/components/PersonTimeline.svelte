<script lang="ts">
	/**
	 * One person's life in date order (#1031): birth, life events, the
	 * marriage of each family they are a partner in, and death, with their
	 * age at each. Entries with no year are listed under "Undated" rather
	 * than given a made-up place. Marriages are read from each family, since
	 * the person's family summaries carry no marriage date or place.
	 *
	 * With "Historical context" on, the historical events of the person's
	 * lifetime and countries (#1032, ADR-012) appear among their own, marked
	 * as such and linked to their Wikidata item. The choice is remembered.
	 * An editor can hide a bundled one for the whole tree from here (#2103);
	 * it is shown again from the Historical events page.
	 */
	import { tick } from 'svelte';
	import { can } from '#lib/stores/access.svelte.js';
	import {
		api,
		formatGenDate,
		type FamilyDetail,
		type HistoricalEvent,
		type LifeEvent,
		type PersonDetail,
		type PersonHistoricalEvents
	} from '#lib/api/client.js';
	import InfoSection from './InfoSection.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import {
		ageText,
		buildTimeline,
		historicalEntries,
		historicalScope,
		historicalYears,
		isApproximate,
		timelineEntries
	} from '#lib/utils/timeline.js';
	import { readHistoricalContext, saveHistoricalContext } from '#lib/utils/historicalContext.js';

	interface Props {
		person: PersonDetail;
		/** The person's life event rows, as the API lists them. */
		lifeEvents: LifeEvent[];
	}

	let { person, lifeEvents }: Props = $props();

	/** The families last read, and whose they are, so a re-read keeps them in place until it lands. */
	let loaded: { personId: string; families: FamilyDetail[] } | undefined = $state();
	/** Whether a family read failed, so the timeline says it may be missing a marriage. */
	let familiesFailed = $state(false);

	const families = $derived(loaded?.personId === person.id ? loaded.families : []);

	/** Whether historical events are shown, as the reader last chose. */
	let showHistorical = $state(readHistoricalContext());
	/** The historical events last read, and whose they are. */
	let historical: { personId: string; result: PersonHistoricalEvents } | undefined = $state();
	let historicalFailed = $state(false);
	const historicalResult = $derived(showHistorical && historical?.personId === person.id ? historical.result : undefined);

	/**
	 * The bundled events hidden from here, masked until the read that follows
	 * the hide lands. That read also drops any read already in flight, so a
	 * stale one cannot bring them back; after it, the server decides.
	 */
	let hiddenIds: Set<string> = $state(new Set());
	/** The bundled event with a hide or show in flight; while set, every Hide waits. */
	let busyEventId: string | null = $state(null);
	let hideError: string | null = $state(null);
	/** The event last hidden, named in the confirmation, which offers to show it again. */
	let lastHidden: { id: string; name: string; state: 'hidden' | 'shown' } | null = $state(null);
	let hiddenNotice: HTMLParagraphElement | undefined = $state();

	const shownHistorical = $derived((historicalResult?.items ?? []).filter((event) => !hiddenIds.has(event.id)));

	const timeline = $derived(
		buildTimeline([...timelineEntries(person, lifeEvents, families), ...historicalEntries(shownHistorical)])
	);

	/** Counts family reads, so an older person's families never land on a newer page. */
	let loadRequest = 0;

	async function loadFamilies(personId: string, ids: string[]) {
		const request = ++loadRequest;
		let failed = false;
		const read = await Promise.all(
			ids.map((id) =>
				api.getFamily(id).catch((e) => {
					console.error('Failed to load a family for the timeline:', e);
					failed = true;
					return undefined;
				})
			)
		);
		if (request !== loadRequest) return;
		loaded = { personId, families: read.filter((family) => family !== undefined) };
		familiesFailed = failed;
	}

	$effect(() => {
		loadFamilies(
			person.id,
			(person.families_as_partner ?? []).map((family) => family.id)
		);
		return () => loadRequest++;
	});

	/** Counts historical reads, as loadRequest does for families. */
	let historicalRequest = 0;

	async function loadHistorical(personId: string) {
		const request = ++historicalRequest;
		try {
			const result = await api.getPersonHistoricalEvents(personId);
			if (request !== historicalRequest) return;
			historical = { personId, result };
			historicalFailed = false;
			hiddenIds = new Set();
			// Shown again elsewhere (the Historical events page): the confirmation no longer holds.
			if (lastHidden?.state === 'hidden' && result.items.some((event) => event.id === lastHidden?.id)) {
				lastHidden = null;
			}
		} catch (e) {
			if (request !== historicalRequest) return;
			console.error('Failed to load historical events for the timeline:', e);
			// Matches from before the change may no longer hold: drop them.
			historical = undefined;
			historicalFailed = true;
		}
	}

	// Read again when the person or their life events change: a new date or
	// place can change which events match.
	$effect(() => {
		if (!showHistorical) return;
		void person.version;
		void lifeEvents;
		loadHistorical(person.id);
		return () => historicalRequest++;
	});

	/**
	 * Hide a bundled event for the tree, or show the one last hidden again (docs/DESIGN.md,
	 * reversible toggles): the tree-wide Hide and Show of the Historical events page. Either
	 * way the timeline reads afresh, and focus goes to the confirmation, since the pressed
	 * button leaves.
	 */
	async function setHidden(event: { id: string; name: string }, hidden: boolean) {
		busyEventId = event.id;
		hideError = null;
		try {
			await api.setBundledHistoricalEventHidden(event.id, hidden);
			const next = new Set(hiddenIds);
			if (hidden) next.add(event.id);
			else next.delete(event.id);
			hiddenIds = next;
			lastHidden = { id: event.id, name: event.name, state: hidden ? 'hidden' : 'shown' };
			loadHistorical(person.id);
			await tick();
			hiddenNotice?.focus();
		} catch (e) {
			const fallback = hidden ? `Failed to hide ${event.name}.` : `Failed to show ${event.name} again.`;
			hideError = (e as { message?: string }).message || fallback;
		} finally {
			busyEventId = null;
		}
	}

	// The confirmation and any error belong to the person they were made on.
	$effect(() => {
		void person.id;
		lastHidden = null;
		hideError = null;
	});

	function toggleHistorical(event: Event) {
		showHistorical = (event.currentTarget as HTMLInputElement).checked;
		saveHistoricalContext(showHistorical);
	}
</script>

{#snippet historicalToggle()}
	<div class="header-actions">
		<label class="toggle">
			<input type="checkbox" checked={showHistorical} onchange={toggleHistorical} />
			Historical context
		</label>
		<a class="manage" href="/historical-events">Manage historical events</a>
	</div>
{/snippet}

<InfoSection title="Life timeline" actions={historicalToggle}>
	{#if familiesFailed}
		<p class="warning" role="status">Some marriages could not be loaded, so the timeline may be missing them.</p>
	{/if}
	{#if lastHidden}
		<p class="note" role="status" tabindex="-1" bind:this={hiddenNotice}>
			{#if lastHidden.state === 'shown'}
				{lastHidden.name} is shown again.
			{:else}
				{lastHidden.name} is hidden for the whole tree.
				<Button variant="outline" size="xs" onclick={() => lastHidden && setHidden(lastHidden, false)} disabled={busyEventId !== null}>Show again</Button>
				<a href="/historical-events">Manage hidden events</a>
			{/if}
		</p>
	{/if}
	{#if hideError}
		<p class="error" role="alert">{hideError}</p>
	{/if}
	{#if showHistorical && historicalFailed}
		<p class="warning" role="status">Historical events could not be loaded.</p>
	{:else if historicalResult?.no_lifetime_reason === 'no_birth_year'}
		<p class="note" role="status">
			Historical events need a birth year, or a christening or baptism date, to place them in this life.
		</p>
	{:else if historicalResult?.no_lifetime_reason === 'death_before_birth'}
		<p class="note" role="status">Historical events are not shown because the death year is before the birth year.</p>
	{/if}
	{#if timeline.dated.length === 0 && timeline.undated.length === 0}
		<p class="empty">No dated events yet.</p>
	{:else}
		{#if timeline.dated.length > 0}
			<ol class="timeline" aria-label="Life timeline">
				{#each timeline.dated as entry (entry.key)}
					{#if entry.historical}
						{@const age = ageText(person.birth_date, { ...entry.date, qualifier: 'abt' })}
						<li class="entry historical">
							<span class="dot" aria-hidden="true"></span>
							<div class="entry-body">
								<p class="entry-top">
									<span class="kind">Historical</span>
									{#if entry.historical.source_url}
										<a href={entry.historical.source_url} target="_blank" rel="noopener noreferrer">{entry.label}</a>
									{:else}
										<!-- Entered for this tree (#1893): its citations are on the Historical events page. -->
										<a href="/historical-events">{entry.label}</a>
									{/if}
									<span class="muted">· {entry.detail}</span>
									<span class="muted scope">· {historicalScope(entry.historical)}</span>
									<span class="entry-date">{historicalYears(entry.historical)}</span>
									<!-- Age and Hide wrap together, so Hide never drops onto a line of its own. -->
									<span class="trail">
										{#if age}
											<span class="age">{age}</span>
										{/if}
										{#if entry.historical.origin === 'bundled' && can('editor')}
											{@const event = entry.historical}
											<Button
												variant="outline"
												size="xs"
												onclick={() => setHidden(event, true)}
												disabled={busyEventId !== null}
												aria-label={`Hide ${event.name} for the whole tree`}
												title="Hide for the whole tree"
											>
												{busyEventId === event.id ? 'Hiding…' : 'Hide'}
											</Button>
										{/if}
									</span>
								</p>
							</div>
						</li>
					{:else}
						{@const age = ageText(person.birth_date, entry.date)}
						<li class="entry" class:record={entry.isRecord}>
							<span class="dot" aria-hidden="true"></span>
							<div class="entry-body">
								<p class="entry-top">
									<strong>{entry.label}</strong>
									{#if entry.detail}
										<span class="muted">· {entry.detail}</span>
									{/if}
									<span class="entry-date">
										{formatGenDate(entry.date)}
										{#if isApproximate(entry.date)}
											<span class="approximate">approximate</span>
										{/if}
									</span>
									{#if age && !entry.isBirth}
										<span class="age">{age}</span>
									{/if}
								</p>
								{#if entry.place}
									<p class="muted">{entry.place}</p>
								{/if}
							</div>
						</li>
					{/if}
				{/each}
			</ol>
		{/if}
		{#if timeline.undated.length > 0}
			<h3 id="timeline-undated">Undated</h3>
			<ul class="undated" aria-labelledby="timeline-undated">
				{#each timeline.undated as entry (entry.key)}
					<li>
						<strong>{entry.label}</strong>
						{#if entry.detail}· {entry.detail}{/if}
						{#if entry.date}· {formatGenDate(entry.date)}{/if}
						{#if entry.place}· {entry.place}{/if}
					</li>
				{/each}
			</ul>
		{/if}
	{/if}
</InfoSection>

<style>
	.timeline {
		list-style: none;
		margin: 0;
		padding: 0;
		position: relative;
	}

	/* The rail behind the dots. */
	.timeline::before {
		content: '';
		position: absolute;
		left: 0.4375rem;
		top: 0.5rem;
		bottom: 0.5rem;
		width: 2px;
		background: var(--color-border);
	}

	.entry {
		display: grid;
		grid-template-columns: 1rem minmax(0, 1fr);
		gap: 0.75rem;
		padding: 0.375rem 0;
		position: relative;
	}

	.dot {
		width: 1rem;
		height: 1rem;
		margin-top: 0.125rem;
		border-radius: 50%;
		border: 2px solid var(--color-primary);
		background: var(--color-card);
		z-index: 1;
	}

	.entry.record .dot {
		background: var(--color-primary);
	}

	/* A historical event: a small hollow square in the muted color, so it never reads as the person's own. */
	.entry.historical .dot {
		width: 0.625rem;
		height: 0.625rem;
		margin: 0.3125rem 0.1875rem 0;
		border-radius: 1px;
		border-color: var(--color-text-muted);
	}

	.entry.historical .entry-top {
		color: var(--color-text-muted);
		font-style: italic;
	}

	.entry.historical a {
		color: inherit;
		font-weight: 500;
	}

	.kind {
		padding: 0 0.25rem;
		border: 1px solid var(--color-border);
		border-radius: 3px;
		font-size: 0.6875rem;
		font-style: normal;
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}

	.toggle {
		display: inline-flex;
		align-items: center;
		gap: 0.375rem;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		cursor: pointer;
	}

	.header-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.25rem 1rem;
	}

	.manage,
	.note a {
		font-size: 0.8125rem;
		color: var(--color-link);
	}

	.trail {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		margin-left: auto;
		white-space: nowrap;
		font-style: normal;
	}

	.error {
		margin: 0 0 0.5rem;
		font-size: 0.8125rem;
		color: var(--color-destructive);
	}

	.note {
		margin: 0 0 0.5rem;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.entry-body p {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.entry-top {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0.25rem 0.625rem;
		font-size: 0.875rem;
		color: var(--color-text);
	}

	.entry-top strong {
		font-weight: 600;
	}

	.entry-date {
		font-variant-numeric: tabular-nums;
	}

	.approximate {
		margin-left: 0.25rem;
		padding: 0 0.25rem;
		border: 1px solid var(--color-border);
		border-radius: 3px;
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.age {
		margin-left: auto;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		font-variant-numeric: tabular-nums;
	}

	.muted,
	.undated,
	.empty {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	h3 {
		margin: 0.875rem 0 0.25rem;
		font-size: 0.75rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}

	.undated {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.undated li {
		padding: 0.1875rem 0;
		overflow-wrap: anywhere;
	}

	.undated strong {
		font-weight: 600;
		color: var(--color-text);
	}

	.empty {
		margin: 0;
	}

	.warning {
		margin: 0 0 0.5rem;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}
</style>
