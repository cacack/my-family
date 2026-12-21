<script lang="ts">
	/**
	 * The structures of an imported GEDCOM file that the import did not keep,
	 * by tag path, so the user can judge whether the import is safe to rely on
	 * before leaving the page (#1861). The server counts them against an
	 * export of what the import stored, so a line listed here is neither in
	 * the tree nor in a GEDCOM export of it. notKept is undefined when the
	 * server did not count them, as for a very large file (#1942). failed is
	 * whether the import reported errors: a file with lines it could not read
	 * or records it could not store is not said to have kept every line (#1944).
	 */
	import type { ImportNotKept } from '#lib/api/client.js';

	interface Props {
		notKept: ImportNotKept[] | undefined;
		failed?: boolean;
	}

	let { notKept, failed = false }: Props = $props();

	const lines = $derived((notKept ?? []).reduce((sum, n) => sum + n.count, 0));
	const plural = (n: number, word: string) => `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`;
</script>

{#if notKept === undefined}
	<p class="mt-4 rounded-md bg-white px-4 py-3 text-sm text-muted-foreground" data-testid="import-not-kept">
		The lines the import did not keep were not counted for this file. The first warning says why.
	</p>
{:else if notKept.length === 0 && failed}
	<p class="mt-4 rounded-md bg-white px-4 py-3 text-sm text-muted-foreground" data-testid="import-not-kept">
		No line was counted as not kept, but the import reported errors, listed below, so some of the
		file may be missing.
	</p>
{:else if notKept.length === 0}
	<p class="mt-4 rounded-md bg-white px-4 py-3 text-sm text-green-800" data-testid="import-not-kept">
		Every line of the file was kept.
	</p>
{:else}
	<section
		class="mt-4 rounded-md border border-amber-300 bg-white px-4 py-3 text-sm"
		aria-labelledby="import-not-kept-heading"
		data-testid="import-not-kept"
	>
		<h4 id="import-not-kept-heading" class="m-0 text-sm font-semibold text-amber-800">
			Not kept: {plural(lines, 'line')} of the file
		</h4>
		<p class="mt-1 text-amber-900">
			These lines are not in your tree and will not be in a GEDCOM export of it. Each is listed by
			its tag path, such as INDI.BIRT.DATE for a birth's date.
		</p>
		<!-- A Tab stop with a name, so the list scrolls by keyboard. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div
			class="mt-2 max-h-64 overflow-auto rounded border border-amber-200"
			role="region"
			aria-label="Structures not kept"
			tabindex="0"
		>
			<table class="w-full border-collapse text-left">
				<thead class="sticky top-0 bg-amber-50 text-amber-900">
					<tr>
						<th scope="col" class="px-3 py-1.5 font-medium">Tag path</th>
						<th scope="col" class="px-3 py-1.5 text-right font-medium">Lines</th>
					</tr>
				</thead>
				<tbody>
					{#each notKept as n (n.path)}
						<tr class="border-t border-amber-100">
							<td class="break-all px-3 py-1 font-mono text-xs text-slate-800">{n.path}</td>
							<td class="px-3 py-1 text-right tabular-nums text-slate-800">{n.count.toLocaleString()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</section>
{/if}
