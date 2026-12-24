<script lang="ts">
	/**
	 * The trail above a page's title: the page's fixed place under the main
	 * navigation, e.g. "Browse > People > Victoria Hanover", however it was
	 * reached (#2145). PageHeader and ActionBar render it; pages don't use it
	 * directly. The home page has none. On a phone a trail of three or more
	 * levels shows the first and last, with a `…` button that reveals the rest.
	 * The trail keeps to one line, cutting record names short, except on a phone
	 * once revealed, where the whole path is what was asked for.
	 * See docs/DESIGN.md#wayfinding.
	 */
	import { tick } from 'svelte';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import { page } from '$app/state';
	import { Button } from '#lib/components/ui/button/index.js';
	import { trailFor, type Crumb } from '#lib/navigation.js';
	import { can, isVisitor } from '#lib/stores/access.svelte.js';

	interface Props {
		/** The page's h1, shown as the last level. */
		title: string;
		/** Records between the nav destination and this page, e.g. a chart's person. */
		parents?: Crumb[];
	}

	let { title, parents = [] }: Props = $props();

	const path = $derived(page.url.pathname);
	const trail = $derived(trailFor(path, title, { parents, can, visitor: isVisitor() }));

	// Kept per path, so moving to another record collapses the trail again.
	let revealedOn: string | null = $state(null);
	const collapsed = $derived(trail.length > 2 && revealedOn !== path);

	let list: HTMLOListElement | undefined = $state();

	// The nav levels are short and keep their width; record names give way.
	const navLevels = $derived(trail.length - 1 - parents.length);

	/** Shows the middle levels, and moves focus to them from the button this removes. */
	async function reveal() {
		revealedOn = path;
		await tick();
		const first = list?.children[1] as HTMLElement | undefined;
		(first?.querySelector('a') ?? first)?.focus();
	}
</script>

{#snippet separator()}
	<ChevronRight class="size-3.5 shrink-0" aria-hidden="true" />
{/snippet}

{#if trail.length > 0}
	<nav class="breadcrumb" aria-label="Breadcrumb">
		<ol bind:this={list} class:revealed={!collapsed}>
			{#each trail as crumb, i (i)}
				{@const last = i === trail.length - 1}
				{#if collapsed && i === 1}
					<li class="reveal">
						{@render separator()}
						<Button
							variant="outline"
							size="xs"
							aria-label="Show hidden levels"
							aria-expanded={false}
							onclick={reveal}>…</Button
						>
					</li>
				{/if}
				<li class:hidden-level={collapsed && i > 0 && !last} class:nav-level={i < navLevels} tabindex="-1">
					{#if i > 0}{@render separator()}{/if}
					{#if crumb.href && !last}
						<a href={crumb.href} title={crumb.label}>{crumb.label}</a>
					{:else}
						<span title={crumb.label} aria-current={last ? 'page' : undefined}>{crumb.label}</span>
					{/if}
				</li>
			{/each}
		</ol>
	</nav>
{/if}

<style>
	.breadcrumb {
		margin-bottom: 0.25rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	ol {
		display: flex;
		align-items: center;
		gap: 0 0.25rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	li {
		display: flex;
		align-items: center;
		gap: 0.25rem;
		min-width: 0;
	}

	.nav-level,
	.reveal {
		flex-shrink: 0;
	}

	/* 24px tall, the minimum touch target (WCAG 2.5.8). */
	a,
	li > span {
		min-width: 0;
		line-height: 24px;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	a {
		color: var(--color-link);
		text-decoration: none;
	}

	a:hover {
		text-decoration: underline;
	}

	[aria-current='page'] {
		color: var(--color-text);
	}

	/* The trail collapses at the width where the header stacks for a phone. */
	.reveal {
		display: none;
	}

	@media (max-width: 639px) {
		.reveal {
			display: flex;
		}

		.hidden-level {
			display: none;
		}

		.revealed {
			flex-wrap: wrap;
		}

		.revealed :is(a, li > span) {
			white-space: normal;
			overflow-wrap: anywhere;
		}
	}
</style>
