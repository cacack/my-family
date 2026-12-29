<script lang="ts">
	/** Renders `Page` under the navigation tracking the root layout sets up, for tests of the Back link. */
	import type { Component } from 'svelte';
	import { trackOrigin } from '#lib/utils/backLink.svelte.js';

	let { Page }: { Page: Component } = $props();
	// SvelteKit always passes `data`; a route's own load does not run here.
	const RoutePage = $derived(Page as unknown as Component<{ data: object }>);

	trackOrigin();
</script>

<RoutePage data={{}} />
