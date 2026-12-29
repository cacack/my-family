<script lang="ts">
	import NoHomePerson from '#lib/components/NoHomePerson.svelte';

	let { data } = $props();
</script>

<NoHomePerson title="Descendancy Chart" loadFailed={data.loadFailed} />
