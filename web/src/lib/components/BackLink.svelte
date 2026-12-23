<script lang="ts">
	/**
	 * The link above a page's title that returns to the in-app page the user
	 * came from (#2147). It shows nothing on a page opened directly, whose
	 * breadcrumb leads up instead, or on a page in the main navigation.
	 * PageHeader and ActionBar render it; pages don't use it directly.
	 * See docs/CONVENTIONS.md#ui-building-blocks.
	 */
	import { page } from '$app/state';
	import { isNavDestination } from '#lib/navigation.js';
	import { originOf } from '#lib/utils/backLink.svelte.js';

	const href = $derived(isNavDestination(page.url.pathname) ? null : originOf(page.url));
</script>

{#if href}
	<!-- The data attribute tells backLink.svelte.ts that a click on it goes back. -->
	<a {href} class="back-link" data-history-back>&larr; Back</a>
{/if}

<style>
	/* 24px tall, the minimum touch target (WCAG 2.5.8). */
	.back-link {
		display: inline-flex;
		align-items: center;
		min-height: 24px;
		color: var(--color-text-muted);
		font-size: 0.875rem;
		text-decoration: none;
	}

	.back-link:hover {
		color: var(--color-link);
	}
</style>
