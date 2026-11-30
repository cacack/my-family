<script lang="ts">
	import PlaceJoin from '#lib/components/PlaceJoin.svelte';
	import PlaceSuggestions from '#lib/components/PlaceSuggestions.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';

	// A change in one reloads the other, which then reads the places anew.
	let suggestionsRun = $state(0);
	let joinRun = $state(0);
</script>

<svelte:head>
	<title>Join Places | My Family</title>
</svelte:head>

<div class="join-page">
	<PageHeader
		title="Join Places"
		description="Say that two spellings name one place, such as Köln and Cologne. Every record keeps the spelling it was given; both are read as one place."
	/>

	{#key suggestionsRun}
		<PlaceSuggestions onchange={() => joinRun++} />
	{/key}

	{#key joinRun}
		<PlaceJoin onchange={() => suggestionsRun++} />
	{/key}
</div>

<style>
	.join-page {
		display: flex;
		flex-direction: column;
		gap: 1.5rem;
		max-width: var(--page-width-list);
		margin: 0 auto;
		padding: 1.5rem;
	}
</style>
