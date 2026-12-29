<script lang="ts">
	import NoHomePerson from '#lib/components/NoHomePerson.svelte';

	let { data } = $props();
</script>

<NoHomePerson title="Pedigree Chart" loadFailed={data.loadFailed} />
