<script lang="ts">
	import NoHomePerson from '#lib/components/NoHomePerson.svelte';

	let { data } = $props();
</script>

<NoHomePerson title="Ahnentafel Report" loadFailed={data.loadFailed} />
