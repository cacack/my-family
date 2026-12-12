<script lang="ts">
	import type { Person, PersonSummary } from '#lib/api/client.js';
	import { formatGenDate, formatPersonName, formatLifespan } from '#lib/api/client.js';
	import UncertaintyBadge from './UncertaintyBadge.svelte';
	import PrivacyBadges from './PrivacyBadges.svelte';
	import ProfilePhoto from './ProfilePhoto.svelte';
	import { Card, CardContent } from '#lib/components/ui/card/index.js';

	interface Props {
		person: Person | PersonSummary;
		variant?: 'default' | 'compact';
		href?: string;
		onclick?: () => void;
	}

	let { person, variant = 'default', href, onclick }: Props = $props();

	// Derived so a card whose person changes in place (a family's edited
	// partner) shows the new person.
	const fullName = $derived(formatPersonName(person));
	const lifespan = $derived(formatLifespan(person));
	const birthDate = $derived(person.birth_date ? formatGenDate(person.birth_date) : null);
	const deathDate = $derived(
		'death_date' in person && person.death_date ? formatGenDate(person.death_date) : null
	);

	// Get research_status if available (Person has it, PersonSummary doesn't)
	const researchStatus = $derived(
		'research_status' in person ? person.research_status : undefined
	);

	// The privacy marks, where the person carries them (a family's partner and
	// child summaries don't).
	const living = $derived('living' in person && person.living === true);
	const isPrivate = $derived('private' in person && person.private === true);
	// A placeholder has nothing more to show than its name (ADR-008 §3).
	const redacted = $derived(person.redacted === true);

	const cardSize = $derived(variant === 'compact' ? 'sm' : 'default');
</script>

{#snippet cardInner()}
	<ProfilePhoto
		mediaId={person.profile_photo_id}
		gender={person.gender}
		size={variant === 'compact' ? 'sm' : 'md'}
	/>
	<div class="info">
		<div class="name-row">
			<h3 class="name" class:compact={variant === 'compact'}>{fullName}</h3>
			{#if researchStatus && !redacted}
				<UncertaintyBadge status={researchStatus} size="small" />
			{/if}
			<PrivacyBadges {living} private={isPrivate} {redacted} />
		</div>
		{#if redacted}
			<!-- No dates to show. -->
		{:else if variant === 'default'}
			{#if birthDate}
				<p class="detail">b. {birthDate}</p>
			{/if}
			{#if deathDate}
				<p class="detail">d. {deathDate}</p>
			{/if}
		{:else}
			<p class="lifespan">{lifespan}</p>
		{/if}
	</div>
{/snippet}

<Card size={cardSize} class="p-0 hover:ring-foreground/20 hover:shadow-sm transition-all">
	<CardContent class="p-0">
		{#if href}
			<a {href} class="card-link" data-slot="card-link" class:compact={variant === 'compact'}>
				{@render cardInner()}
			</a>
		{:else}
			<button type="button" class="card-link" class:compact={variant === 'compact'} {onclick}>
				{@render cardInner()}
			</button>
		{/if}
	</CardContent>
</Card>

<style>
	.card-link {
		display: flex;
		align-items: flex-start;
		gap: 0.75rem;
		padding: 1rem;
		text-decoration: none;
		color: inherit;
		cursor: pointer;
		width: 100%;
		text-align: left;
	}

	.card-link.compact {
		padding: 0.625rem 0.75rem;
		gap: 0.5rem;
	}

	.info {
		flex: 1;
		min-width: 0;
	}

	.name-row {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.name {
		margin: 0;
		font-size: 0.9375rem;
		font-weight: 600;
		color: #1e293b;
		/* Wrap, never truncate: the card is the only place the full text shows. */
		overflow-wrap: anywhere;
	}

	.name.compact {
		font-size: 0.875rem;
	}

	.detail {
		margin: 0.25rem 0 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.lifespan {
		margin: 0.125rem 0 0;
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	:global(body.high-contrast) .lifespan {
		color: var(--color-text-muted);
	}
</style>
