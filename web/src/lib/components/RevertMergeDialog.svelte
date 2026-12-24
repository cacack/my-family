<script lang="ts" module>
	import type { BranchMergeRevertPlan, MergeRevertRecord } from '#lib/api/client.js';

	/** Mirrors the maxLength on `BranchMergeRevertRequest.reason` in openapi.yaml. */
	export const REVERT_REASON_MAX_LENGTH = 1000;

	/** How many records left as they are the dialog lists before "Show all". */
	export const SKIPPED_PREVIEW_LIMIT = 20;

	/**
	 * What a revert does, counted by outcome. Conflicts with no decision are
	 * planned as undone, so while there are any the count is an upper bound.
	 * A refused revert can list conflicts the plan did not have.
	 */
	export function revertSummary(
		plan: BranchMergeRevertPlan,
		conflictCount = plan.conflicts.length
	): string {
		const count = (outcome: MergeRevertRecord['outcome']) =>
			plan.records.filter((record) => record.outcome === outcome).length;
		const [deleted, restored, changed] = [count('deleted'), count('restored'), count('changed')];
		const parts: string[] = [];
		if (deleted > 0) parts.push(`${deleted} it created ${deleted === 1 ? 'is' : 'are'} deleted`);
		if (restored > 0) parts.push(`${restored} it deleted ${restored === 1 ? 'comes' : 'come'} back`);
		if (changed > 0) {
			parts.push(`${changed} it edited ${changed === 1 ? 'gets its' : 'get their'} earlier values back`);
		}
		const detail =
			parts.length > 1 ? `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}` : parts[0];
		const upTo = conflictCount > 0 ? 'up to ' : '';
		return (
			`Reverting this merge changes ${upTo}${plan.record_count} ` +
			`${plan.record_count === 1 ? 'record' : 'records'} on the mainline${detail ? `: ${detail}` : ''}.`
		);
	}
</script>

<script lang="ts">
	/**
	 * Undoes a branch's merge (#1614, ADR-019): plan -> decide -> confirm.
	 *
	 * Opening it asks the server what the revert would do (`onprecheck`, which
	 * writes nothing). A merge that cannot be reverted shows why, with the
	 * records named, and no confirm. Records changed since the merge each need a
	 * decision, limited to what the server says the record supports. The page
	 * owns both requests, as it does for `MergeConfirmDialog`.
	 *
	 * A decision is about the record it was made against, whose `state` goes
	 * with it (#2254): when the server comes back with a conflict that is no
	 * longer the same, that one is asked again.
	 */
	import { tick, untrack } from 'svelte';
	import {
		isBranchMergeRevertRefusal,
		type ApiError,
		type Branch,
		type BranchMergeRevertRequest,
		type MergeRevertBlocker,
		type MergeRevertConflict,
		type MergeRevertResolution,
		type MergeRevertResolutionEntry,
		type MergeRevertUnsupportedRecord
	} from '#lib/api/client.js';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { RadioGroup, RadioGroupItem } from '#lib/components/ui/radio-group/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { entityTypeLabel, unnamedEntityLabel } from '#lib/utils/changeEntries.js';

	interface Props {
		open: boolean;
		branch: Branch;
		/** Where the merge's changes are listed. Opened beside the dialog, in a new tab. */
		changesHref: string;
		/** Plans the revert, writing nothing. */
		onprecheck: () => Promise<BranchMergeRevertPlan>;
		/** Issues the revert. Resolves once the page shows it, throws the refusal. */
		onrevert: (request: BranchMergeRevertRequest) => Promise<void>;
		onclose: () => void;
		/** The user asked for the branch as it now stands. */
		onrefresh: () => void;
		/** Takes focus after a revert, which removes the button that opened the dialog. */
		focusAfterRevert?: () => void;
	}

	let { open, branch, changesHref, onprecheck, onrevert, onclose, onrefresh, focusAfterRevert }: Props =
		$props();

	/** Why there is nothing to confirm, and the one thing left to do about it. */
	interface DeadEnd {
		title: string;
		message: string;
		records?: MergeRevertUnsupportedRecord[];
		recovery: 'close' | 'retry' | 'refresh';
	}

	const CANNOT_REVERT = "This merge can't be reverted";

	let plan: BranchMergeRevertPlan | null = $state(null);
	let loading = $state(false);
	let conflicts: MergeRevertConflict[] = $state([]);
	let blockers: MergeRevertBlocker[] = $state([]);
	/** Reassigned, never mutated: a plain `Map` does not repaint in place. */
	let decisions: Map<string, MergeRevertResolution> = $state(new Map());
	let reason = $state('');
	let deadEnd: DeadEnd | null = $state(null);
	/** A refusal that leaves the user deciding, shown above the decisions. */
	let notice: string | null = $state(null);
	let inFlight = $state(false);
	let showAllSkipped = $state(false);
	let reverted = false;
	let outcomeEl: HTMLElement | null = $state(null);
	/** Orders the plans: one asked for before the dialog was reopened is dropped. */
	let planRequest = 0;

	$effect(() => {
		if (!open) return;
		decisions = new Map();
		conflicts = [];
		reason = '';
		notice = null;
		showAllSkipped = false;
		reverted = false;
		untrack(loadPlan);
		return () => {
			planRequest++;
		};
	});

	const undecided = $derived(conflicts.filter((c) => !decisions.has(c.stream_id)).length);
	/** With nothing to decide, a blocker is only cleared on the mainline itself. */
	const blockedForGood = $derived(blockers.length > 0 && conflicts.length === 0);
	const confirmable = $derived.by(() => !loading && plan !== null && !deadEnd && blockers.length === 0);
	const outcomes = $derived.by(
		() => new Map((plan?.records ?? []).map((record) => [record.stream_id, record.outcome]))
	);
	/** Records the revert leaves alone by itself, each with the server's reason. */
	const skipped = $derived.by(() => {
		const deciding = new Set(conflicts.map((c) => c.stream_id));
		return (plan?.records ?? []).filter(
			(record) =>
				['kept', 'already_undone', 'staying_gone'].includes(record.outcome) &&
				!deciding.has(record.stream_id)
		);
	});
	const shownSkipped = $derived(showAllSkipped ? skipped : skipped.slice(0, SKIPPED_PREVIEW_LIMIT));

	const title = $derived.by(() => {
		if (deadEnd) return deadEnd.title;
		return blockedForGood ? CANNOT_REVERT : `Revert the merge of ${branch.name}?`;
	});

	function nameOf(record: { entity_type: string; entity_name: string }): string {
		return record.entity_name || unnamedEntityLabel(record.entity_type);
	}

	/** Each decision with the state of the conflict it was made about. */
	function resolutions(): MergeRevertResolutionEntry[] {
		const states = new Map(conflicts.map((c) => [c.stream_id, c.state]));
		return [...decisions].map(([stream_id, resolution]) => ({
			stream_id,
			resolution,
			state: states.get(stream_id)
		}));
	}

	/** Takes the server's conflicts, dropping each decision made about something else. */
	function adoptConflicts(next: MergeRevertConflict[]) {
		const seen = new Map(conflicts.map((c) => [c.stream_id, JSON.stringify(c)]));
		const unchanged = new Set(
			next.filter((c) => seen.get(c.stream_id) === JSON.stringify(c)).map((c) => c.stream_id)
		);
		decisions = new Map([...decisions].filter(([streamId]) => unchanged.has(streamId)));
		conflicts = next;
	}

	async function loadPlan() {
		const request = ++planRequest;
		plan = null;
		deadEnd = null;
		blockers = [];
		loading = true;
		try {
			const next = await onprecheck();
			if (request !== planRequest) return;
			// The plan is asked for without the decisions, so it leaves out a decided
			// record that conflicts no longer. The server compares its `state`.
			const listed = new Set(next.conflicts.map((c) => c.stream_id));
			const planned = new Set(next.records.map((r) => r.stream_id));
			const decided = conflicts.filter(
				(c) => decisions.has(c.stream_id) && planned.has(c.stream_id) && !listed.has(c.stream_id)
			);
			adoptConflicts([...next.conflicts, ...decided]);
			// A choice that outlived the last plan may already clear these.
			const departs = conflicts.some((c) => {
				const decided = decisions.get(c.stream_id);
				return decided !== undefined && decided !== assumedResolution(c);
			});
			blockers = departs ? [] : next.blockers;
			plan = next;
			if (next.refusal) {
				refuse(next.refusal.code, next.refusal.message, next.refusal.unsupported);
			} else if (next.record_count === 0) {
				// Every record left can only be kept, so no decision reverts anything.
				deadEnd = {
					title: CANNOT_REVERT,
					message: 'Reverting this merge would change nothing: what it changed can only be kept as it is now.',
					records: next.conflicts.map((c) => ({ ...c, reason: c.detail ?? 'It can only be kept as it is.' })),
					recovery: 'close'
				};
			}
		} catch (e) {
			if (request !== planRequest) return;
			// Only a refusal's own words: a lost request says "Failed to fetch".
			const status = (e as ApiError | null | undefined)?.status;
			const refused = status !== undefined && status >= 400 && status < 500;
			deadEnd = {
				title: 'The revert could not be planned',
				message:
					(refused && messageOf(e)) || 'The server could not say what reverting this merge would change.',
				recovery: 'retry'
			};
		} finally {
			if (request === planRequest) loading = false;
		}
	}

	/** Ends the attempt for a refusal no decision here gets past. */
	function refuse(code: string, message: string, records?: MergeRevertUnsupportedRecord[]) {
		const pageIsStale = ['branch_not_merged', 'merge_incomplete', 'merge_already_reverted'].includes(code);
		deadEnd = { title: CANNOT_REVERT, message, records, recovery: pageIsStale ? 'refresh' : 'close' };
	}

	function messageOf(error: unknown): string | null {
		const message = (error as ApiError | null | undefined)?.message;
		return typeof message === 'string' && message ? message : null;
	}

	/**
	 * How the server plans a record with no decision (`RevertPlan.Conflicts` in
	 * internal/command/branch_revert_commands.go): undone, when it can be. A
	 * plan's blockers assume it, so they are dropped once a decision says
	 * otherwise; the server checks again on confirm.
	 */
	function assumedResolution(conflict: MergeRevertConflict): MergeRevertResolution {
		return conflict.supported_resolutions.includes('revert') ? 'revert' : 'keep';
	}

	function decide(conflict: MergeRevertConflict, resolution: MergeRevertResolution) {
		if ((decisions.get(conflict.stream_id) ?? assumedResolution(conflict)) !== resolution) blockers = [];
		decisions = new Map(decisions).set(conflict.stream_id, resolution);
		notice = null;
	}

	async function handleConfirm(event: Event) {
		// Without this the AlertDialog closes on click, before the outcome.
		event.preventDefault();
		if (inFlight || !confirmable || undecided > 0) return;
		inFlight = true;
		notice = null;
		const why = reason.trim();
		const session = planRequest;
		try {
			await onrevert({
				...(why ? { reason: why } : {}),
				...(decisions.size > 0 ? { resolutions: resolutions() } : {})
			});
			// The page has moved to another branch meanwhile: this dialog is gone.
			if (session !== planRequest) return;
			reverted = true;
			onclose();
		} catch (e) {
			if (session !== planRequest) return;
			handleRefused(e);
			await tick();
			// The confirm button may be gone, or disabled; say why where focus is.
			outcomeEl?.focus();
		} finally {
			inFlight = false;
		}
	}

	function handleRefused(e: unknown) {
		if (!isBranchMergeRevertRefusal(e)) {
			const status = (e as ApiError | null | undefined)?.status;
			if (status !== undefined && status >= 400 && status < 500) {
				notice = messageOf(e) ?? 'The merge was not reverted.';
				return;
			}
			// No answer, or a failure after the append: it may have gone through.
			deadEnd = {
				title: 'It is not clear whether the merge was reverted',
				message: 'The server did not confirm the revert. Refresh to see where the merge stands before trying again.',
				recovery: 'refresh'
			};
			return;
		}
		switch (e.code) {
			case 'merge_revert_conflicts': {
				const decided = decisions.size;
				adoptConflicts(e.conflicts ?? []);
				notice =
					decisions.size < decided
						? 'Some records changed while you were deciding. Nothing was reverted; choose again for each one without a choice.'
						: e.message;
				return;
			}
			case 'merge_revert_blocked':
				blockers = e.blockers ?? [];
				if (blockers.length === 0) refuse(e.code, e.message);
				return;
			case 'merge_revert_stale':
				notice = e.message;
				loadPlan();
				return;
			case 'invalid_resolution':
				notice = 'The records changed while you were deciding. Nothing was reverted; check your choices again.';
				loadPlan();
				return;
			case 'validation_error':
				notice = e.message;
				return;
			case 'merge_nothing_to_revert':
				if (conflicts.length === 0) break;
				notice = 'With these choices nothing would be reverted. Undo at least one record, or cancel.';
				return;
		}
		refuse(e.code, e.message, e.unsupported);
	}

	function handleRecovery(event: Event) {
		event.preventDefault();
		if (deadEnd?.recovery === 'retry') {
			loadPlan();
			return;
		}
		onclose();
		onrefresh();
	}

	function optionTitle(resolution: MergeRevertResolution): string {
		return resolution === 'revert' ? "Undo the merge's change" : 'Keep it as it is now';
	}

	function optionHelp(conflict: MergeRevertConflict, resolution: MergeRevertResolution): string {
		if (resolution === 'keep') return "Leaves the whole record alone, the merge's changes included.";
		if (outcomes.get(conflict.stream_id) === 'deleted') {
			return conflict.attached?.length
				? 'The merge created this record, so undoing it deletes it, and what was added to it since.'
				: 'The merge created this record, so undoing it deletes it.';
		}
		return 'Puts back the values from before the merge, replacing what was entered since.';
	}

	function reasonLabel(conflict: MergeRevertConflict): string {
		switch (conflict.reason) {
			case 'changed':
				return 'Changed since the merge';
			case 'attached':
				return 'Added to since the merge';
			case 'merged_away':
				return 'Merged into another person since';
		}
	}

	const headingId = (streamId: string) => `revert-${streamId}-record`;
	const optionId = (streamId: string, resolution: string) => `revert-${streamId}-${resolution}`;
</script>

{#snippet recordName(record: { entity_type: string; entity_name: string })}
	<span class="entity-type">{entityTypeLabel(record.entity_type)}</span>
	<span class="entity-name">{nameOf(record)}</span>
{/snippet}

{#snippet blockerList()}
	<ul class="problem-list" aria-label="What stands in the way">
		{#each blockers as blocker (`${blocker.kind}:${blocker.stream_id}:${blocker.referenced_id}`)}
			<li>{blocker.message}</li>
		{/each}
	</ul>
{/snippet}

<AlertDialog.Root
	{open}
	onOpenChange={(isOpen) => {
		if (!isOpen && !inFlight) onclose();
	}}
>
	<AlertDialog.Content
		class="max-h-[85vh] overflow-y-auto sm:max-w-2xl"
		escapeKeydownBehavior={inFlight ? 'ignore' : 'close'}
		interactOutsideBehavior={inFlight ? 'ignore' : 'close'}
		onCloseAutoFocus={(e) => {
			if (!reverted) return;
			e.preventDefault();
			// After the focus scope has let go, or it pulls focus back.
			setTimeout(() => focusAfterRevert?.());
		}}
	>
		<AlertDialog.Header>
			<AlertDialog.Title>{title}</AlertDialog.Title>
			{#if !deadEnd}
				<AlertDialog.Description>
					{#if blockedForGood}
						Undoing it would leave the tree inconsistent. Nothing was changed. Fix what is named here on
						the mainline first, then revert the merge.
					{:else if plan}
						{revertSummary(plan, conflicts.length)}
					{:else}
						Nothing is changed until you confirm.
					{/if}
				</AlertDialog.Description>
			{/if}
		</AlertDialog.Header>

		{#if notice || deadEnd || blockers.length > 0}
			<div class="outcome" tabindex="-1" bind:this={outcomeEl}>
				{#if notice}
					<p class="notice" role="alert">{notice}</p>
				{/if}
				{#if deadEnd}
					<p class="message" role="alert">{deadEnd.message}</p>
					{#if deadEnd.records && deadEnd.records.length > 0}
						<ul class="record-list" aria-label="Records that can't be undone">
							{#each deadEnd.records as record, i (i)}
								<li>
									<div class="record-head">{@render recordName(record)}</div>
									<p class="record-reason">{record.reason}</p>
								</li>
							{/each}
						</ul>
					{/if}
				{:else if blockers.length > 0}
					<div class="problems" role="alert">
						{#if !blockedForGood}
							<p>
								Undoing every record would leave the tree inconsistent. Keep a record named here if it is
								listed below, or fix it on the mainline first.
							</p>
						{/if}
						{@render blockerList()}
					</div>
				{/if}
			</div>
		{/if}

		{#if loading}
			<LoadingState label="Working out what would change..." />
		{:else if plan && !deadEnd && !blockedForGood}
			<p class="hint">
				The merge and the revert both stay in the history. A merge can be reverted only once, and this
				branch can't be merged again.
				<a href={changesHref} target="_blank" rel="noopener noreferrer"
					>See what this merge changed<span class="sr-only"> (opens in a new tab)</span></a
				>
			</p>

			{#if conflicts.length > 0}
				<section aria-labelledby="revert-decisions-heading">
					<h3 id="revert-decisions-heading">Changed since the merge ({conflicts.length})</h3>
					<p class="hint">Choose what happens to each. Everything else is reverted as planned.</p>
					<ul class="record-list">
						{#each conflicts as conflict (conflict.stream_id)}
							{@const decided = decisions.get(conflict.stream_id)}
							{@const isNew = outcomes.get(conflict.stream_id) === 'deleted'}
							<li>
								<div class="record-head">
									<h4 id={headingId(conflict.stream_id)}>{@render recordName(conflict)}</h4>
									<Badge variant="outline">{reasonLabel(conflict)}</Badge>
								</div>
								{#if conflict.detail}
									<p class="record-reason">{conflict.detail}</p>
								{/if}

								{#if conflict.fields && conflict.fields.length > 0}
									<table>
										<caption class="sr-only">
											{nameOf(conflict)} before the merge and now
										</caption>
										<thead>
											<tr>
												<th scope="col">Field</th>
												<th scope="col">Before the merge</th>
												<th scope="col">Now</th>
											</tr>
										</thead>
										<tbody>
											{#each conflict.fields as field (field.field)}
												<tr>
													<th scope="row">{field.label}</th>
													<td>
														{#if field.before_value != null}{field.before_value}{:else}
															<em>{isNew ? "Didn't exist" : 'Not set'}</em>
														{/if}
													</td>
													<td>
														{#if field.now_value != null}{field.now_value}{:else}<em>Not set</em>{/if}
													</td>
												</tr>
											{/each}
										</tbody>
									</table>
								{/if}

								{#if conflict.attached && conflict.attached.length > 0}
									<p class="record-reason">Undoing it also removes what was added to it since:</p>
									<ul class="attached" aria-label="Added to {nameOf(conflict)} since the merge">
										{#each conflict.attached as attached (attached.stream_id)}
											<li>{@render recordName(attached)}</li>
										{/each}
									</ul>
									{#if conflict.attached.some((a) => a.entity_type === 'media_tag')}
										<p class="record-reason">
											A tag on someone else's photo stays there, but no longer names this person.
										</p>
									{/if}
								{/if}

								<RadioGroup
									value={decided ?? ''}
									onValueChange={(value) => decide(conflict, value as MergeRevertResolution)}
									disabled={inFlight}
									aria-labelledby={headingId(conflict.stream_id)}
									class="mt-3 gap-2"
								>
									{#each conflict.supported_resolutions as option (option)}
										<div class="option">
											<RadioGroupItem value={option} id={optionId(conflict.stream_id, option)} class="mt-1" />
											<Label
												for={optionId(conflict.stream_id, option)}
												class="cursor-pointer flex-col items-start gap-0.5 font-normal"
											>
												<span class="option-title">{optionTitle(option)}</span>
												<span class="hint">{optionHelp(conflict, option)}</span>
											</Label>
										</div>
									{/each}
								</RadioGroup>
							</li>
						{/each}
					</ul>
				</section>
			{/if}

			{#if skipped.length > 0}
				<section aria-labelledby="revert-skipped-heading">
					<h3 id="revert-skipped-heading">Left as they are ({skipped.length})</h3>
					<ul class="record-list">
						{#each shownSkipped as record (record.stream_id)}
							<li>
								<div class="record-head">{@render recordName(record)}</div>
								{#if record.reason}<p class="record-reason">{record.reason}</p>{/if}
							</li>
						{/each}
					</ul>
					{#if shownSkipped.length < skipped.length}
						<Button variant="outline" size="sm" class="mt-2" onclick={() => (showAllSkipped = true)}>
							Show all {skipped.length}
						</Button>
					{/if}
				</section>
			{/if}

			<div class="field">
				<Label for="revert-reason">Reason (optional)</Label>
				<Textarea
					id="revert-reason"
					bind:value={reason}
					rows={2}
					maxlength={REVERT_REASON_MAX_LENGTH}
					disabled={inFlight}
					placeholder="Why the merge is being undone"
				/>
			</div>
		{/if}

		<AlertDialog.Footer>
			{#if confirmable && undecided > 0}
				<p class="undecided" role="status">
					{undecided}
					{undecided === 1 ? 'record still needs' : 'records still need'} a decision.
				</p>
			{/if}
			<AlertDialog.Cancel
				disabled={inFlight}
				aria-disabled={inFlight}
				class="aria-disabled:pointer-events-none aria-disabled:opacity-50"
			>
				{deadEnd || blockedForGood ? 'Close' : 'Cancel'}
			</AlertDialog.Cancel>
			{#if deadEnd && deadEnd.recovery !== 'close'}
				<AlertDialog.Action onclick={handleRecovery}>
					{deadEnd.recovery === 'retry' ? 'Try again' : 'Refresh'}
				</AlertDialog.Action>
			{:else if confirmable}
				<AlertDialog.Action
					variant="destructive"
					disabled={inFlight || undecided > 0}
					onclick={handleConfirm}
				>
					{inFlight ? 'Reverting...' : 'Revert merge'}
				</AlertDialog.Action>
			{/if}
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

<style>
	.outcome {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		outline: none;
	}

	.message {
		margin: 0;
		font-size: 0.875rem;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	h3 {
		margin: 0 0 0.5rem;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text);
	}

	h4 {
		margin: 0;
		font-size: 0.875rem;
	}

	.hint {
		margin: 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.hint a {
		color: var(--color-link);
		text-decoration: underline;
	}

	section > .hint {
		margin-bottom: 0.5rem;
	}

	.notice,
	.problems {
		margin: 0;
		padding: 0.75rem;
		border: 1px solid var(--border);
		border-left: 3px solid var(--warning);
		border-radius: 6px;
		background: var(--color-bg-secondary);
		font-size: 0.875rem;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.problems p {
		margin: 0 0 0.5rem;
	}

	.problem-list {
		list-style: disc;
		margin: 0;
		padding-left: 1.25rem;
	}

	.problem-list li + li {
		margin-top: 0.25rem;
	}

	.record-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}

	.record-list > li {
		min-width: 0;
		padding: 0.75rem;
		border: 1px solid var(--border);
		border-radius: 6px;
	}

	.record-head {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		flex-wrap: wrap;
	}

	.record-reason {
		margin: 0.375rem 0 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		overflow-wrap: anywhere;
	}

	.entity-type {
		font-size: 0.75rem;
		font-weight: 400;
		color: var(--color-text-muted);
	}

	.entity-name {
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.attached {
		list-style: none;
		margin: 0.375rem 0 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
	}

	/* Fixed, or one long value squeezes the other columns to a letter's width. */
	table {
		width: 100%;
		table-layout: fixed;
		margin-top: 0.5rem;
		border-collapse: collapse;
		font-size: 0.8125rem;
	}

	th,
	td {
		padding: 0.375rem 0.5rem;
		border: 1px solid var(--border);
		text-align: left;
		vertical-align: top;
		overflow-wrap: anywhere;
	}

	thead th:first-child {
		width: 32%;
	}

	thead th {
		background: var(--color-bg-secondary);
		color: var(--color-text-muted);
		font-weight: 600;
	}

	em {
		color: var(--color-text-muted);
	}

	.option {
		display: flex;
		align-items: flex-start;
		gap: 0.5rem;
	}

	.option-title {
		font-size: 0.875rem;
		font-weight: 500;
		color: var(--color-text);
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
	}

	.undecided {
		margin: 0 auto 0 0;
		align-self: center;
		font-size: 0.8125rem;
		color: var(--color-text);
	}
</style>
