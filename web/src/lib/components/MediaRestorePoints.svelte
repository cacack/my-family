<script lang="ts">
	import type { RollbackResponse } from '#lib/api/client.js';
	import RestorePointBrowser from './RestorePointBrowser.svelte';
	import RollbackConfirmDialog from './RollbackConfirmDialog.svelte';

	/**
	 * A media item's versions, each with its restore, for the change log: the
	 * one place that still lists an item a person merge dropped (#2077).
	 */
	interface Props {
		mediaId: string;
		name: string;
		onRestored: (response: RollbackResponse) => void;
	}

	let { mediaId, name, onRestored }: Props = $props();

	let currentVersion: number | undefined = $state();
	let target: { version: number; summary: string } | null = $state(null);
	let confirming = $state(false);

	function handleConfirm(response: RollbackResponse) {
		confirming = false;
		onRestored(response);
	}
</script>

<RestorePointBrowser
	entityType="media"
	entityId={mediaId}
	bind:currentVersion
	onSelectVersion={(version, summary) => {
		target = { version, summary };
		confirming = true;
	}}
/>

{#if target && currentVersion !== undefined}
	<RollbackConfirmDialog
		bind:open={confirming}
		entityType="media"
		entityId={mediaId}
		entityName={name}
		{currentVersion}
		targetVersion={target.version}
		targetSummary={target.summary}
		onConfirm={handleConfirm}
		onCancel={() => (confirming = false)}
	/>
{/if}
