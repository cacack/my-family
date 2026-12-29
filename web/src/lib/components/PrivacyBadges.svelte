<script lang="ts">
	/**
	 * Marks a protected person or record (ADR-008): "Living" when the living
	 * rule counts the person as living, "Private" when the record is marked
	 * private, and "Details hidden" alone on the placeholder shown instead of
	 * a person the reader may not see (ADR-008 §3). Each badge is an image
	 * with its own accessible name, so a screen reader announces it with the
	 * name beside it. Renders nothing for a record that is none of these.
	 */
	import EyeOff from '@lucide/svelte/icons/eye-off';
	import Lock from '@lucide/svelte/icons/lock';
	import Shield from '@lucide/svelte/icons/shield';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import {
		LIVING_BADGE_NAME,
		REDACTED_BADGE_NAME,
		privateBadgeName,
		type PrivacyMarked
	} from '#lib/utils/privacy.js';

	/**
	 * A person passes everything that carries its marks as `marks`, so no
	 * caller can leave one out; any other record passes its private flag and
	 * the noun that names it in the badge ("family", "source").
	 */
	type Props =
		| { marks: PrivacyMarked | undefined; private?: never; noun?: never }
		| { marks?: never; private: boolean | undefined; noun: string };

	let { marks, private: recordPrivate, noun }: Props = $props();

	const living = $derived(marks?.living);
	const isPrivate = $derived(marks ? marks.private : recordPrivate);
	// A placeholder's other marks are not shown.
	const redacted = $derived(marks?.redacted);
</script>

{#if redacted}
	<span class="privacy-badges">
		<Badge
			variant="outline"
			role="img"
			aria-label={REDACTED_BADGE_NAME}
			title="Shown as a placeholder: you may not see this person's details"
			class="privacy-badge"
			data-testid="redacted-badge"
		>
			<EyeOff aria-hidden="true" />
			<span aria-hidden="true">Details hidden</span>
		</Badge>
	</span>
{:else if living || isPrivate}
	<span class="privacy-badges">
		{#if living}
			<Badge
				variant="outline"
				role="img"
				aria-label={LIVING_BADGE_NAME}
				title="Counts as living under the living rule"
				class="privacy-badge"
				data-testid="living-badge"
			>
				<Shield aria-hidden="true" />
				<span aria-hidden="true">Living</span>
			</Badge>
		{/if}
		{#if isPrivate}
			<Badge
				variant="outline"
				role="img"
				aria-label={privateBadgeName(noun)}
				title="Marked private"
				class="privacy-badge"
				data-testid="private-badge"
			>
				<Lock aria-hidden="true" />
				<span aria-hidden="true">Private</span>
			</Badge>
		{/if}
	</span>
{/if}

<style>
	.privacy-badges {
		display: inline-flex;
		flex-wrap: wrap;
		gap: 0.25rem;
		vertical-align: middle;
	}

	.privacy-badges :global(.privacy-badge) {
		border-color: #94a3b8;
		color: #334155;
		background: #f8fafc;
	}

	:global(body.high-contrast) .privacy-badges :global(.privacy-badge) {
		background: var(--color-bg);
		border-color: var(--a11y-color-border);
		color: var(--color-text);
	}
</style>
