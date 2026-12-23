<script lang="ts">
	/**
	 * The heading block at the top of a page: the breadcrumb trail, an optional
	 * back link, the h1 with any status badges beside it (`badges`), a one-line description, any
	 * extra notes (`children`), and the page's actions. The actions wrap below
	 * the title when the row runs out of room, so no page needs its own
	 * breakpoint for them. Unlike ActionBar, it prints, back link and actions
	 * included; only the trail is left out, as app.css hides every nav on paper.
	 *
	 * Rich description content (links, several paragraphs, notes) goes in
	 * `children`, styled by the page. See docs/CONVENTIONS.md#ui-building-blocks.
	 */
	import type { Snippet } from 'svelte';
	import Breadcrumb from './Breadcrumb.svelte';
	import type { Crumb } from '#lib/navigation.js';

	let {
		title,
		description,
		parents,
		breadcrumb = true,
		back,
		headingEl = $bindable(null),
		badges,
		actions,
		children
	}: {
		title: string;
		description?: string;
		/** Records between the nav destination and this page in the trail, e.g. a chart's person. */
		parents?: Crumb[];
		/** False under an ActionBar, which already shows the page's trail. */
		breadcrumb?: boolean;
		/** A back link above the title, e.g. `{ href: '/persons', label: 'People' }`. */
		back?: { href: string; label: string };
		/** The h1, for pages that move focus to it. */
		headingEl?: HTMLHeadingElement | null;
		/** Status badges on the title's line, wrapping under it when it is long. */
		badges?: Snippet;
		actions?: Snippet;
		children?: Snippet;
	} = $props();
</script>

<header class="page-header">
	<div class="page-header-text">
		{#if breadcrumb}
			<Breadcrumb {title} {parents} />
		{/if}
		{#if back}
			<a href={back.href} class="back-link">&larr; {back.label}</a>
		{/if}
		<div class="title-row">
			<h1 bind:this={headingEl} tabindex="-1">{title}</h1>
			{@render badges?.()}
		</div>
		{#if description}
			<p class="description">{description}</p>
		{/if}
		{@render children?.()}
	</div>
	{#if actions}
		<div class="page-header-actions">
			{@render actions()}
		</div>
	{/if}
</header>

<style>
	.page-header {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 0.75rem 1rem;
		margin-bottom: 1.5rem;
	}

	.page-header-text {
		flex: 1 1 20rem;
		min-width: 0;
	}

	/* 24px tall, the minimum touch target (WCAG 2.5.8). */
	.back-link {
		display: inline-flex;
		align-items: center;
		min-height: 24px;
		margin-bottom: 0.5rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
		text-decoration: none;
	}

	.back-link:hover {
		color: var(--color-link);
	}

	.title-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 0.625rem;
	}

	h1 {
		min-width: 0;
		margin: 0;
		font-size: 1.5rem;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	h1:focus {
		outline: none;
	}

	.description {
		margin: 0.25rem 0 0;
		max-width: 46rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.page-header-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}
</style>
