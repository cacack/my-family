<script lang="ts">
	/**
	 * The bar at the top of a page whose heading lives in its body (an entity
	 * detail page, a printable report): the breadcrumb trail and the back link on the left and the page's
	 * actions on the right, wrapping below it when the row runs out of room.
	 * It never prints. Pages with their own heading use PageHeader instead.
	 * See docs/CONVENTIONS.md#ui-building-blocks.
	 */
	import type { Snippet } from 'svelte';
	import BackLink from './BackLink.svelte';
	import Breadcrumb from './Breadcrumb.svelte';
	import type { Crumb } from '#lib/navigation.js';

	let {
		title,
		parents,
		actions
	}: {
		/** The h1 the page body shows, for the trail's last level. */
		title: string;
		/** Records between the nav destination and this page in the trail, e.g. a report's person. */
		parents?: Crumb[];
		actions?: Snippet;
	} = $props();
</script>

<div class="action-bar">
	<div class="wayfinding">
		<Breadcrumb {title} {parents} />
		<BackLink />
	</div>
	{#if actions}
		<div class="action-bar-actions">
			{@render actions()}
		</div>
	{/if}
</div>

<style>
	.action-bar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem 1rem;
		margin-bottom: 1.5rem;
	}

	/* Wide enough for a short trail, yet a person's six actions still fit beside it on a detail page. */
	.wayfinding {
		flex: 1 1 14rem;
		min-width: 0;
	}

	.action-bar-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	@media print {
		.action-bar {
			display: none;
		}
	}
</style>
