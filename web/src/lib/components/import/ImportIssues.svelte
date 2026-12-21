<script lang="ts">
	/**
	 * The warnings or the errors of a GEDCOM import. The first few are shown,
	 * and the rest on request, so none is lost behind an "...and N more"
	 * (#2122). A line number is shown only when the server tracked one.
	 */
	import type { ImportError, ImportWarning } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';

	interface Props {
		kind: 'warning' | 'error';
		issues: (ImportWarning | ImportError)[];
		/** How many are shown before the rest is asked for. */
		shown?: number;
	}

	let { kind, issues, shown = 10 }: Props = $props();

	let expanded = $state(false);

	const id = $props.id();
	const plural = $derived(issues.length === 1 ? kind : `${kind}s`);
	const visible = $derived(expanded ? issues : issues.slice(0, shown));

	function text(issue: ImportWarning | ImportError): string {
		const line = issue.line ? `Line ${issue.line}: ` : '';
		const record = issue.record ? ` (${issue.record})` : '';
		return line + issue.message + record;
	}
</script>

{#if issues.length > 0}
	<section class="issues {kind}" aria-labelledby="{id}-heading">
		<h4 id="{id}-heading">{kind === 'warning' ? 'Warnings' : 'Errors'} ({issues.length})</h4>
		<ul id="{id}-list">
			{#each visible as issue, i (i)}
				<li>{text(issue)}</li>
			{/each}
		</ul>
		{#if issues.length > shown}
			<Button
				variant="outline"
				size="sm"
				class="mt-2"
				aria-expanded={expanded}
				aria-controls="{id}-list"
				onclick={() => (expanded = !expanded)}
			>
				{expanded ? `Show the first ${shown} only` : `Show all ${issues.length} ${plural}`}
			</Button>
		{/if}
	</section>
{/if}

<style>
	.issues {
		margin-top: 1rem;
		padding: 1rem;
		background: white;
		border-radius: 6px;
	}

	h4 {
		margin: 0 0 0.5rem;
		font-size: 0.875rem;
	}

	.warning h4 {
		color: #a16207;
	}

	.error h4 {
		color: #dc2626;
	}

	ul {
		margin: 0;
		padding: 0 0 0 1.25rem;
		font-size: 0.8125rem;
		overflow-wrap: anywhere;
	}

	.warning li {
		color: #854d0e;
	}

	.error li {
		color: #991b1b;
	}
</style>
