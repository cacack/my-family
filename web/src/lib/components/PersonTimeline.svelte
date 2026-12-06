<script lang="ts">
	/**
	 * One person's life in date order (#1031): birth, life events, the
	 * marriage of each family they are a partner in, and death, with their
	 * age at each. Entries with no year are listed under "Undated" rather
	 * than given a made-up place. Marriages are read from each family, since
	 * the person's family summaries carry no marriage date or place.
	 */
	import { api, formatGenDate, type FamilyDetail, type LifeEvent, type PersonDetail } from '#lib/api/client.js';
	import InfoSection from './InfoSection.svelte';
	import { ageText, buildTimeline, isApproximate, timelineEntries } from '#lib/utils/timeline.js';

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
	const timeline = $derived(buildTimeline(timelineEntries(person, lifeEvents, families)));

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
</script>

<InfoSection title="Life timeline">
	{#if familiesFailed}
		<p class="warning" role="status">Some marriages could not be loaded, so the timeline may be missing them.</p>
	{/if}
	{#if timeline.dated.length === 0 && timeline.undated.length === 0}
		<p class="empty">No dated events yet.</p>
	{:else}
		{#if timeline.dated.length > 0}
			<ol class="timeline" aria-label="Life timeline">
				{#each timeline.dated as entry (entry.key)}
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
