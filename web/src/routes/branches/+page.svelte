<script lang="ts">
	import { can, isVisitor } from '#lib/stores/access.svelte.js';
	import { api, type ApiError, type Branch, type BranchOutcome } from '#lib/api/client.js';
	import BranchOutcomeBadge from '#lib/components/branch/BranchOutcomeBadge.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import CloseBranchDialog, {
		type BranchCloseResult
	} from '#lib/components/branch/CloseBranchDialog.svelte';
	import {
		BRANCH_OUTCOMES,
		HYPOTHESIS_MAX_LENGTH,
		OUTCOME_LABELS,
		branchOutcome,
		promotionSummary
	} from '#lib/utils/branchResearch.js';
	import { activeBranch, switchBranch } from '#lib/stores/activeBranch.svelte.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { branchMergeSummary, isIncompleteMerge } from '#lib/utils/mergeState.js';
	import { branchPageHref } from '#lib/utils/branchPages.js';
	import BranchDriftIndicator from '#lib/components/BranchDriftIndicator.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';

	// Mirrors the maxLength on BranchCreate in openapi.yaml.
	const NAME_MAX_LENGTH = 100;
	const DESCRIPTION_MAX_LENGTH = 500;

	let branches: Branch[] = $state([]);
	let loading = $state(true);
	let error: string | null = $state(null);
	/** Set when the server has no branch registry configured (503). */
	let unavailable = $state(false);

	// Create dialog
	let createOpen = $state(false);
	let creating = $state(false);
	let createError: string | null = $state(null);
	let newName = $state('');
	let newDescription = $state('');
	let newHypothesis = $state('');
	let newOutcome: BranchOutcome = $state('open');

	// Close dialog (#836)
	let closeTarget: Branch | null = $state(null);
	/** What the last close did, shown above the list until the next action. */
	let closeNotice: { branchId: string; text: string; warning: string | null } | null =
		$state(null);

	// Filters: lifecycle status and outcome. "all" shows every branch.
	type StatusFilter = 'all' | Branch['status'];
	const STATUS_FILTERS: { value: StatusFilter; label: string }[] = [
		{ value: 'all', label: 'All' },
		{ value: 'active', label: 'Active' },
		{ value: 'merged', label: 'Merged' },
		{ value: 'archived', label: 'Closed' }
	];
	let statusFilter: StatusFilter = $state('all');
	let outcomeFilter: BranchOutcome | 'all' = $state('all');

	const visibleBranches = $derived(
		branches.filter(
			(b) =>
				(statusFilter === 'all' || b.status === statusFilter) &&
				(outcomeFilter === 'all' || branchOutcome(b.outcome) === outcomeFilter)
		)
	);
	const activeBranches = $derived(visibleBranches.filter((b) => b.status === 'active'));
	const mergedBranches = $derived(visibleBranches.filter((b) => b.status === 'merged'));
	const closedBranches = $derived(visibleBranches.filter((b) => b.status === 'archived'));
	// Both halves measure the trimmed name, because the trimmed name is what
	// `handleCreate` actually sends: trailing whitespace must not cost the user
	// a significant character.
	const nameValid = $derived(
		newName.trim().length > 0 && newName.trim().length <= NAME_MAX_LENGTH
	);

	function formatTimestamp(iso: string): string {
		return new Date(iso).toLocaleDateString('en-US', {
			month: 'short',
			day: 'numeric',
			year: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		});
	}

	async function loadBranches() {
		loading = true;
		error = null;
		unavailable = false;
		try {
			// Drift rides on the list: one server-side query covers every card.
			const result = await api.listBranches({ includeDrift: true });
			branches = result.items;
		} catch (e) {
			const apiError = e as ApiError;
			if (apiError.status === 503) {
				unavailable = true;
			} else {
				error = apiError.message || 'Failed to load branches';
			}
			branches = [];
		} finally {
			loading = false;
		}
	}

	function openCreate() {
		newName = '';
		newDescription = '';
		newHypothesis = '';
		newOutcome = 'open';
		createError = null;
		createOpen = true;
	}

	async function handleCreate(event: Event) {
		event.preventDefault();
		if (!nameValid || creating) return;

		creating = true;
		createError = null;
		try {
			const description = newDescription.trim();
			const hypothesis = newHypothesis.trim();
			await api.createBranch({
				name: newName.trim(),
				// Omit rather than send "": an empty description is absence, not a value.
				...(description ? { description } : {}),
				...(hypothesis ? { hypothesis } : {}),
				// `open` is the server's default, so only a different verdict is sent.
				...(newOutcome !== 'open' ? { outcome: newOutcome } : {})
			});
			createOpen = false;
			await loadBranches();
		} catch (e) {
			createError = (e as ApiError).message || 'Failed to create branch';
		} finally {
			creating = false;
		}
	}

	function openClose(branch: Branch) {
		closeNotice = null;
		closeTarget = branch;
	}

	async function handleClosed(result: BranchCloseResult) {
		const closed = result.branch;
		closeTarget = null;
		// Closing the branch we are standing on would leave every scoped read
		// pointing at purged overlay rows. This reloads the page.
		if (activeBranch.id === closed.id) {
			switchBranch(null);
		}
		const outcome = OUTCOME_LABELS[branchOutcome(closed.outcome)].toLowerCase();
		const copied = result.promotion ? ` ${promotionSummary(result.promotion)}` : '';
		closeNotice = {
			branchId: closed.id,
			text: `Closed "${closed.name}" as ${outcome}.${copied}`,
			warning: result.promotionError
		};
		await loadBranches();
	}

	/** The status as a person reads it: an archived branch was closed. */
	function statusLabel(status: Branch['status']): string {
		return status === 'archived' ? 'closed' : status;
	}

	function statusVariant(status: Branch['status']): 'secondary' | 'outline' | undefined {
		return status === 'active' ? undefined : status === 'merged' ? 'secondary' : 'outline';
	}

	$effect(() => {
		loadBranches();
	});
</script>

<svelte:head>
	<title>Research Branches | My Family</title>
</svelte:head>

{#snippet branchCard(branch: Branch)}
	<!-- A visitor reads the mainline only (ADR-008 §4): branchPageHref gives
	     them no link to a branch's comparison or research. -->
	{@const compareHref = branchPageHref(branch.id)}
	{@const researchHref = branchPageHref(branch.id, 'research')}
	<article class="branch-card">
		<div class="branch-head">
			<div class="branch-title">
				{#if compareHref}
					<a href={compareHref} class="branch-name">{branch.name}</a>
				{:else}
					<span class="branch-name">{branch.name}</span>
				{/if}
				<Badge variant={statusVariant(branch.status)} class="capitalize">
					{statusLabel(branch.status)}
				</Badge>
				<BranchOutcomeBadge outcome={branch.outcome} />
				{#if activeBranch.id === branch.id}
					<Badge class="bg-violet-100 text-violet-800">Current</Badge>
				{/if}
				{#if isIncompleteMerge(branch)}
					<Badge variant="outline" class="border-orange-500 text-orange-800">Merge unfinished</Badge>
				{/if}
				{#if branch.reverted_at}
					<Badge variant="outline">Merge reverted</Badge>
				{/if}
			</div>
			<div class="branch-actions">
				{#if branch.status === 'active'}
					{#if activeBranch.id === branch.id}
						<Button variant="outline" size="sm" onclick={() => switchBranch(null)}>
							Return to mainline
						</Button>
					{:else if !isVisitor()}
						<Button variant="outline" size="sm" onclick={() => switchBranch(branch)}>
							Switch to branch
						</Button>
					{/if}
					{#if can('editor')}
						<Button variant="destructive" size="sm" onclick={() => openClose(branch)}>
							Close
						</Button>
					{/if}
				{/if}
				{#if branch.status === 'archived' && researchHref}
					<Button variant="outline" size="sm" href={researchHref}>
						Research
					</Button>
				{/if}
				{#if compareHref}
					<!-- Finishing a merge writes to the mainline, an editor's change. -->
					{#if isIncompleteMerge(branch) && can('editor')}
						<Button size="sm" href={compareHref}>Finish merge</Button>
					{/if}
					<Button variant="ghost" size="sm" href={compareHref}>Compare</Button>
				{/if}
			</div>
		</div>

		{#if branch.hypothesis}
			<p class="branch-hypothesis" data-testid="card-hypothesis">
				<span class="hypothesis-label">Question</span>
				{branch.hypothesis}
			</p>
		{/if}

		{#if branch.description}
			<p class="branch-description">{branch.description}</p>
		{/if}

		<dl class="branch-meta">
			<div>
				<dt>Forked at</dt>
				<dd>position {branch.base_position}</dd>
			</div>
			<div>
				<dt>Created</dt>
				<dd>{formatTimestamp(branch.created_at)}</dd>
			</div>
			{#if (branch.subjects ?? []).length > 0}
				<div>
					<dt>Subjects</dt>
					<dd>{branch.subjects.length}</dd>
				</div>
			{/if}
			{#if branch.merged_at}
				<div>
					<dt>Merged</dt>
					<dd>{formatTimestamp(branch.merged_at)}</dd>
				</div>
			{/if}
			{#if branch.reverted_at}
				<div>
					<dt>Merge reverted</dt>
					<dd>{formatTimestamp(branch.reverted_at)}</dd>
				</div>
			{/if}
			{#if branch.closed_at}
				<div>
					<dt>Closed</dt>
					<dd>{formatTimestamp(branch.closed_at)}</dd>
				</div>
			{/if}
		</dl>

		{#if isIncompleteMerge(branch)}
			<p class="merge-unfinished" role="note">
				Its merge did not finish. {branchMergeSummary(branch)}
			</p>
		{/if}

		{#if branch.close_reason}
			<p class="merge-note" data-testid="close-reason">
				<span class="merge-note-label">Why it was closed</span>
				{branch.close_reason}
			</p>
		{/if}

		{#if branch.status === 'active' && branch.drift}
			<p class="branch-drift">
				<BranchDriftIndicator drift={branch.drift} />
			</p>
		{/if}

		{#if branch.merge_note}
			<p class="merge-note"><span class="merge-note-label">Merge note</span> {branch.merge_note}</p>
		{/if}
	</article>
{/snippet}

<div class="branches-page">
	<PageHeader title="Research Branches">
		<p class="description">
			Explore a line of research in isolation, then compare it against the mainline. A branch
			covers people, families, sources, citations, notes, media, associations and your evidence
			and research, and search, browse, the map, charts and reports follow it. Brick walls,
			repositories, quality checks and exports stay on the mainline, and those pages say so.
		</p>
		<p class="description">
			A branch is a live view over the mainline, not a frozen copy: records you haven't edited
			on it always show the mainline's current data, so there is nothing to rebase. Each active
			branch below says how far the mainline has moved since it was created.
		</p>
		{#snippet actions()}
			{#if !unavailable && can('editor')}
				<Button onclick={openCreate}>New branch</Button>
			{/if}
		{/snippet}
	</PageHeader>

	{#if loading}
		<LoadingState label="Loading branches..." />
	{:else if unavailable}
		<EmptyState
			message="Branches are not configured"
			description="The branch registry is not configured on this server, so research branches are unavailable."
		/>
	{:else if error}
		<ErrorState message={error} onRetry={loadBranches} />
	{:else if branches.length === 0}
		<EmptyState
			message="No research branches yet"
			description="Create one to explore a speculative line without touching the mainline."
		/>
	{:else}
		{#if closeNotice}
			{@const researchHref = branchPageHref(closeNotice.branchId, 'research')}
			<div class="notice" role="status">
				<p>
					{closeNotice.text}
					{#if researchHref}<a href={researchHref}>View its research</a>{/if}
				</p>
				{#if closeNotice.warning}
					<p class="notice-warning">
						{closeNotice.warning}
						{#if researchHref}You can copy them from the branch's research page.{/if}
					</p>
				{/if}
			</div>
		{/if}

		<div class="filters" role="group" aria-label="Filter branches">
			<div class="status-filter" role="radiogroup" aria-label="Status">
				{#each STATUS_FILTERS as option (option.value)}
					<Button
						variant={statusFilter === option.value ? 'default' : 'outline'}
						size="sm"
						role="radio"
						aria-checked={statusFilter === option.value}
						onclick={() => (statusFilter = option.value)}
					>
						{option.label}
					</Button>
				{/each}
			</div>
			<div class="outcome-filter">
				<span aria-hidden="true">Outcome</span>
				<select class="native-select" bind:value={outcomeFilter} aria-label="Filter by outcome">
					<option value="all">Any outcome</option>
					{#each BRANCH_OUTCOMES as option (option)}
						<option value={option}>{OUTCOME_LABELS[option]}</option>
					{/each}
				</select>
			</div>
		</div>

		{#if visibleBranches.length === 0}
			<EmptyState message="No branches match these filters." />
		{/if}
		{#if activeBranches.length > 0}
			<section class="branch-group">
				<h2>Active</h2>
				{#each activeBranches as branch (branch.id)}
					{@render branchCard(branch)}
				{/each}
			</section>
		{/if}
		{#if mergedBranches.length > 0}
			<section class="branch-group">
				<h2>Merged</h2>
				{#each mergedBranches as branch (branch.id)}
					{@render branchCard(branch)}
				{/each}
			</section>
		{/if}
		{#if closedBranches.length > 0}
			<section class="branch-group">
				<h2>Closed</h2>
				{#each closedBranches as branch (branch.id)}
					{@render branchCard(branch)}
				{/each}
			</section>
		{/if}
	{/if}
</div>

<Dialog.Root bind:open={createOpen}>
	<Dialog.Content class="sm:max-w-md">
		<Dialog.Header>
			<Dialog.Title>New research branch</Dialog.Title>
			<Dialog.Description>
				The branch forks from the current mainline position. Changes made on it stay isolated
				until it is merged.
			</Dialog.Description>
			<p class="dialog-note" data-testid="live-overlay-note">
				Branches are live, not frozen: records you don't edit on the branch keep showing the
				mainline's current data, including mainline edits made after you branch, so you never
				need to rebase. Only the records you edit on the branch are held apart from the mainline.
			</p>
		</Dialog.Header>

		<form onsubmit={handleCreate}>
			<div class="field">
				<Label for="branch-name">Name</Label>
				<Input
					id="branch-name"
					bind:value={newName}
					maxlength={NAME_MAX_LENGTH}
					placeholder="Maternal Smith line"
					required
				/>
				<span class="field-hint">{newName.length}/{NAME_MAX_LENGTH}</span>
			</div>

			<div class="field">
				<Label for="branch-hypothesis">Research question (optional)</Label>
				<Textarea
					id="branch-hypothesis"
					bind:value={newHypothesis}
					maxlength={HYPOTHESIS_MAX_LENGTH}
					rows={3}
					placeholder="Was Mary Smith (b. 1842) the daughter of John Smith of Albany?"
				/>
				<span class="field-hint">{newHypothesis.length}/{HYPOTHESIS_MAX_LENGTH}</span>
			</div>

			<div class="field">
				<Label for="branch-outcome">Outcome</Label>
				<select id="branch-outcome" class="native-select" bind:value={newOutcome}>
					{#each BRANCH_OUTCOMES as option (option)}
						<option value={option}>{OUTCOME_LABELS[option]}</option>
					{/each}
				</select>
			</div>

			<div class="field">
				<Label for="branch-description">Description (optional)</Label>
				<Textarea
					id="branch-description"
					bind:value={newDescription}
					maxlength={DESCRIPTION_MAX_LENGTH}
					rows={3}
					placeholder="What this branch explores"
				/>
				<span class="field-hint">{newDescription.length}/{DESCRIPTION_MAX_LENGTH}</span>
			</div>

			{#if createError}
				<div class="dialog-error" role="alert">{createError}</div>
			{/if}

			<Dialog.Footer>
				<Button
					type="button"
					variant="outline"
					disabled={creating}
					onclick={() => (createOpen = false)}
				>
					Cancel
				</Button>
				<Button type="submit" disabled={creating || !nameValid}>
					{creating ? 'Creating...' : 'Create branch'}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

<CloseBranchDialog
	branch={closeTarget}
	onclosed={handleClosed}
	oncancel={() => (closeTarget = null)}
/>

<style>
	.merge-unfinished {
		margin: 0.5rem 0 0;
		padding: 0.5rem 0.75rem;
		background: #fff7ed;
		border: 1px solid #fb923c;
		border-radius: 6px;
		color: #7c2d12;
		font-size: 0.8125rem;
	}

	.branches-page {
		max-width: var(--page-width-list);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.description {
		margin: 0.25rem 0 0;
		font-size: 0.875rem;
		color: var(--color-text-muted);
		max-width: 46rem;
	}

	.branch-group {
		margin-bottom: 2rem;
	}

	.branch-group h2 {
		margin: 0 0 0.75rem;
		font-size: 0.8125rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}

	.branch-card {
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		padding: 1rem;
	}

	.branch-card + .branch-card {
		margin-top: 0.75rem;
	}

	.branch-head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 0.75rem;
		flex-wrap: wrap;
	}

	.branch-title {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		flex-wrap: wrap;
	}

	.branch-name {
		min-width: 0;
		overflow-wrap: anywhere;
		font-size: 1rem;
		font-weight: 600;
		color: #1e293b;
		text-decoration: none;
	}

	a.branch-name:hover {
		color: var(--color-link);
	}

	.branch-actions {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		flex-wrap: wrap;
	}

	.branch-description {
		margin: 0.5rem 0 0;
		font-size: 0.875rem;
		color: #475569;
	}

	.branch-hypothesis {
		margin: 0.5rem 0 0;
		font-size: 0.875rem;
		color: #1e293b;
	}

	.hypothesis-label {
		margin-right: 0.375rem;
		font-size: 0.6875rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--color-text-muted);
	}

	.native-select {
		height: 2.25rem;
		padding: 0 0.5rem;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		background: white;
		font-size: 0.875rem;
	}

	.branch-meta {
		display: flex;
		gap: 1.5rem;
		flex-wrap: wrap;
		margin: 0.75rem 0 0;
	}

	.branch-meta div {
		display: flex;
		flex-direction: column;
		gap: 0.125rem;
	}

	.branch-meta dt {
		font-size: 0.6875rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--color-text-muted);
	}

	.branch-meta dd {
		margin: 0;
		font-size: 0.8125rem;
		color: #475569;
	}

	.branch-drift {
		margin: 0.75rem 0 0;
		color: #475569;
	}

	.dialog-note {
		margin: 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.merge-note {
		margin: 0.75rem 0 0;
		padding-top: 0.75rem;
		border-top: 1px solid #f1f5f9;
		font-size: 0.8125rem;
		color: #475569;
	}

	.merge-note-label {
		font-weight: 600;
		color: var(--color-text-muted);
	}

	.filters {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem;
		flex-wrap: wrap;
		margin-bottom: 1.25rem;
	}

	.status-filter {
		display: flex;
		gap: 0.375rem;
		flex-wrap: wrap;
	}

	.outcome-filter {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.notice {
		margin-bottom: 1rem;
		padding: 0.75rem 1rem;
		background: #f0fdf4;
		border: 1px solid #bbf7d0;
		border-radius: 8px;
		font-size: 0.875rem;
		color: #166534;
	}

	.notice p {
		margin: 0;
	}

	.notice a {
		margin-left: 0.25rem;
		font-weight: 500;
		text-decoration: underline;
	}

	.notice-warning {
		margin-top: 0.375rem !important;
		color: #92400e;
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		margin-bottom: 1rem;
	}

	.field-hint {
		align-self: flex-end;
		font-size: 0.6875rem;
		color: var(--color-text-muted);
	}

	.dialog-error {
		margin-bottom: 1rem;
		padding: 0.75rem;
		background: hsl(var(--destructive) / 0.1);
		border: 1px solid hsl(var(--destructive) / 0.3);
		border-radius: 6px;
		color: hsl(var(--destructive));
		font-size: 0.8125rem;
	}
</style>
