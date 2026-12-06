<script lang="ts">
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import {
		api,
		formatPersonName,
		recordLoadError,
		type FamilyTree,
		type LoadFailure,
		type TreeNode
	} from '#lib/api/client.js';
	import TreeChart, {
		type LayoutMode,
		type TreeTargetPerson
	} from '#lib/components/TreeChart.svelte';
	import TreeAddRelativeOverlay, {
		type RelativeActionPick
	} from '#lib/components/TreeAddRelativeOverlay.svelte';
	import AddRelativeDialog from '#lib/components/AddRelativeDialog.svelte';
	import { can } from '#lib/stores/access.svelte.js';
	import { CHART_DEFAULTS, readChartOptions, setQuery } from '#lib/utils/urlState.js';
	import { createShortcutHandler } from '#lib/keyboard/useShortcuts.svelte.js';
	import { describeContextKeys } from '#lib/keyboard/shortcuts.js';
	import { useBackLink } from '#lib/utils/backLink.svelte.js';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';

	let treeData: FamilyTree | null = $state(null);
	let error: LoadFailure | null = $state(null);
	let loading = $state(true);

	const personId = $derived(page.params.id);
	const chartOptions = $derived(readChartOptions(page.url.searchParams));
	const generations = $derived(chartOptions.generations);
	const layout: LayoutMode = $derived(chartOptions.layout);
	const canEdit = $derived(can('editor'));

	let chart: TreeChart | undefined = $state();
	let selectedPersonId: string | null = $state(null);
	let announceMessage: string = $state('');

	// Radial add-relative overlay & dialog state
	let overlayPerson: TreeTargetPerson | null = $state(null);
	let dialogOpen = $state(false);
	let dialogTarget: TreeTargetPerson | null = $state(null);
	let dialogAction: RelativeActionPick | null = $state(null);
	let lastPersonId: string | undefined;

	const rootName = $derived.by(() => (treeData?.root ? formatPersonName(treeData.root) : null));
	const back = useBackLink(() => ({
		href: `/persons/${personId}`,
		label: rootName ?? 'Back'
	}));

	function announce(message: string) {
		announceMessage = '';
		setTimeout(() => {
			announceMessage = message;
		}, 50);
	}

	function findPersonNameInNode(node: TreeNode | undefined, id: string): string | null {
		if (!node) return null;
		if (node.id === id) {
			return formatPersonName(node);
		}
		for (const sp of node.spouses ?? []) {
			if (sp.id === id) return sp.name || 'Unknown';
		}
		if (node.father) {
			const res = findPersonNameInNode(node.father, id);
			if (res) return res;
		}
		if (node.mother) {
			const res = findPersonNameInNode(node.mother, id);
			if (res) return res;
		}
		for (const child of node.children ?? []) {
			const res = findPersonNameInNode(child, id);
			if (res) return res;
		}
		return null;
	}

	function findPersonName(id: string): string | null {
		if (!treeData?.root) return null;
		const inRoot = findPersonNameInNode(treeData.root, id);
		if (inRoot) return inRoot;
		for (const sib of treeData.siblings ?? []) {
			const inSib = findPersonNameInNode(sib, id);
			if (inSib) return inSib;
		}
		return null;
	}

	function navigateToParent() {
		if (!chart) return;
		const parentId = chart.getFatherId();
		if (parentId) {
			selectedPersonId = parentId;
			const name = findPersonName(parentId);
			announce(`Navigated to parent: ${name || 'Unknown'}`);
		}
	}

	function navigateToFirstChild() {
		if (!chart) return;
		const childId = chart.getFirstChildId();
		if (childId) {
			selectedPersonId = childId;
			const name = findPersonName(childId);
			announce(`Navigated to child: ${name || 'Unknown'}`);
		}
	}

	function navigateToPrevSibling() {
		if (!chart) return;
		const sibId = chart.getPrevSiblingId();
		if (sibId) {
			selectedPersonId = sibId;
			const name = findPersonName(sibId);
			announce(`Navigated to previous relative: ${name || 'Unknown'}`);
		}
	}

	function navigateToNextSibling() {
		if (!chart) return;
		const sibId = chart.getNextSiblingId();
		if (sibId) {
			selectedPersonId = sibId;
			const name = findPersonName(sibId);
			announce(`Navigated to next relative: ${name || 'Unknown'}`);
		}
	}

	function navigateToRoot() {
		if (!chart) return;
		const rootId = chart.getRootId();
		if (rootId) {
			selectedPersonId = rootId;
			const name = findPersonName(rootId);
			announce(`Navigated to root: ${name || 'Unknown'}`);
		}
	}

	function viewPersonDetail() {
		if (selectedPersonId) {
			goto(`/persons/${selectedPersonId}`);
		}
	}

	function handleZoomIn() {
		chart?.zoomIn();
	}

	function handleZoomOut() {
		chart?.zoomOut();
	}

	function handleResetView() {
		chart?.resetZoom();
		announce('View reset');
	}

	const { handleKeydown } = createShortcutHandler('tree', {
		'navigate-parent': navigateToParent,
		'navigate-first-child': navigateToFirstChild,
		'navigate-prev-sibling': navigateToPrevSibling,
		'navigate-next-sibling': navigateToNextSibling,
		'navigate-root': navigateToRoot,
		'view-person-detail': viewPersonDetail,
		'zoom-in': handleZoomIn,
		'zoom-out': handleZoomOut,
		'reset-view': handleResetView
	});

	let loadSeq = 0;

	async function loadTree(id: string, gens: number, preserveView = false) {
		const seq = ++loadSeq;
		if (!preserveView) {
			loading = true;
		}
		error = null;
		try {
			const result = await api.getTree(id, gens);
			if (seq !== loadSeq) return;
			treeData = result;
			if (!preserveView && treeData?.root?.id) {
				selectedPersonId = treeData.root.id;
			}
		} catch (e) {
			if (seq !== loadSeq) return;
			error = recordLoadError(e, 'person');
			treeData = null;
			selectedPersonId = null;
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	function handlePersonClick(id: string) {
		goto(`/tree/${id}${page.url.search}`);
	}

	function handleViewPerson(id: string) {
		goto(`/persons/${id}`);
	}

	function handleOpenAddMenu(person: TreeTargetPerson) {
		selectedPersonId = person.id;
		overlayPerson = person;
	}

	function handlePickRelativeAction(pick: RelativeActionPick) {
		dialogTarget = overlayPerson;
		dialogAction = pick;
		overlayPerson = null;
		dialogOpen = true;
	}

	async function handleRelativeSaved(_addedId: string, message: string) {
		announce(message);
		const rootAtSave = personId;
		if (rootAtSave && personId === rootAtSave) {
			await loadTree(rootAtSave, generations, true);
		}
	}

	function setChartOption(updates: { gens?: number; layout?: LayoutMode }) {
		setQuery(page.url, updates, { defaults: CHART_DEFAULTS });
	}

	function handleGenerationsChange(e: Event) {
		setChartOption({ gens: parseInt((e.target as HTMLSelectElement).value, 10) });
	}

	$effect(() => {
		if (personId) {
			if (lastPersonId !== undefined && lastPersonId !== personId) {
				overlayPerson = null;
				dialogOpen = false;
				dialogTarget = null;
				dialogAction = null;
			}
			lastPersonId = personId;
			loadTree(personId, generations);
		}
	});
</script>

<svelte:head>
	<title>{rootName ? `Family Tree: ${rootName}` : 'Family Tree'} | My Family</title>
</svelte:head>

<svelte:window onkeydown={handleKeydown} />

<div role="status" aria-live="polite" aria-atomic="true" class="sr-only">
	{announceMessage}
</div>

<div class="tree-page">
	<div class="chart-container">
		<PageHeader title="Family Tree" back={back.link}>
			{#snippet actions()}
				<fieldset class="controls" disabled={!treeData}>
					<label>
						Generations:
						<select value={generations} onchange={handleGenerationsChange}>
							<option value={2}>2</option>
							<option value={3}>3</option>
							<option value={4}>4</option>
							<option value={5}>5</option>
							<option value={6}>6</option>
							<option value={7}>7</option>
							<option value={8}>8</option>
							<option value={9}>9</option>
							<option value={10}>10</option>
						</select>
					</label>
					<div class="layout-toggle">
						<button
							aria-pressed={layout === 'compact'}
							onclick={() => setChartOption({ layout: 'compact' })}
							title="Compact layout"
						>
							Compact
						</button>
						<button
							aria-pressed={layout === 'standard'}
							onclick={() => setChartOption({ layout: 'standard' })}
							title="Standard layout"
						>
							Standard
						</button>
						<button
							aria-pressed={layout === 'wide'}
							onclick={() => setChartOption({ layout: 'wide' })}
							title="Wide layout"
						>
							Wide
						</button>
					</div>
					<div class="zoom-controls">
						<button onclick={() => chart?.zoomIn()} title="Zoom In">+</button>
						<button onclick={() => chart?.zoomOut()} title="Zoom Out">-</button>
						<button onclick={() => chart?.resetZoom()} title="Reset Zoom">Reset</button>
					</div>
				</fieldset>
			{/snippet}
		</PageHeader>

		{#if loading}
			<LoadingState label="Loading family tree..." />
		{:else if error}
			<ErrorState
				message={error.message}
				notFound={error.notFound}
				onRetry={() => loadTree(page.params.id ?? '', generations)}
			/>
		{:else if treeData}
			<div class="chart-area">
				<TreeChart
					bind:this={chart}
					data={treeData}
					{layout}
					{selectedPersonId}
					{canEdit}
					onPersonClick={handlePersonClick}
					onViewPerson={handleViewPerson}
					onOpenAddMenu={handleOpenAddMenu}
				/>
				<TreeAddRelativeOverlay
					person={overlayPerson}
					isRoot={overlayPerson?.id === treeData.root.id}
					onClose={() => (overlayPerson = null)}
					onPickAction={handlePickRelativeAction}
					onViewPerson={handleViewPerson}
					onCenterTree={handlePersonClick}
				/>
			</div>
			<div class="chart-info">
				<span class="stat">
					{treeData.total_ancestors ?? 0} ancestor{treeData.total_ancestors !== 1 ? 's' : ''}
				</span>
				<span class="stat">
					{treeData.total_descendants ?? 0} descendant{treeData.total_descendants !== 1 ? 's' : ''}
				</span>
			</div>
			<p class="hint">
				Click a card to center the tree on that person, or click + beneath a card to add a parent, sibling, partner, or child. Scroll to zoom, drag to pan (two fingers on a touchscreen). Keys:
				{describeContextKeys('tree')}. Press ? for all shortcuts.
			</p>
		{:else}
			<EmptyState message="No family tree data available." />
		{/if}
	</div>
</div>

<AddRelativeDialog
	bind:open={dialogOpen}
	targetPerson={dialogTarget}
	action={dialogAction}
	onSaved={handleRelativeSaved}
/>

<style>
	.tree-page {
		display: flex;
		flex-direction: column;
		flex: 1;
		background: #f8fafc;
	}

	.controls {
		min-width: 0;
		margin: 0;
		padding: 0;
		border: 0;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem 1.5rem;
	}

	.controls:disabled {
		opacity: 0.5;
	}

	.controls label {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.controls select {
		padding: 0.375rem 0.75rem;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		background: white;
		font-size: 0.875rem;
	}

	.layout-toggle {
		display: flex;
		gap: 0;
	}

	.layout-toggle button {
		padding: 0.375rem 0.625rem;
		border: 1px solid #cbd5e1;
		background: white;
		color: #475569;
		font-size: 0.75rem;
		font-weight: 500;
		cursor: pointer;
		transition: all 0.15s;
	}

	.layout-toggle button:first-child {
		border-radius: 6px 0 0 6px;
	}

	.layout-toggle button:last-child {
		border-radius: 0 6px 6px 0;
	}

	.layout-toggle button:not(:first-child) {
		border-left: none;
	}

	.layout-toggle button:hover {
		background: #f1f5f9;
	}

	.layout-toggle button[aria-pressed='true'] {
		background: var(--color-action);
		color: white;
		border-color: var(--color-action);
	}

	.layout-toggle button[aria-pressed='true'] + button {
		border-left-color: var(--color-action);
	}

	.zoom-controls {
		display: flex;
		gap: 0.25rem;
	}

	.zoom-controls button {
		padding: 0.375rem 0.75rem;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		background: white;
		color: #1e293b;
		font-size: 0.875rem;
		font-weight: 500;
		cursor: pointer;
		transition: all 0.15s;
	}

	.zoom-controls button:hover {
		background: #f1f5f9;
		border-color: #94a3b8;
	}

	.chart-container {
		flex: 1;
		display: flex;
		flex-direction: column;
		padding: 1rem 2rem;
		min-height: 0;
	}

	.chart-area {
		position: relative;
		flex: 1;
		background: white;
		border-radius: 12px;
		box-shadow: 0 1px 3px rgba(0, 0, 0, 0.1);
		overflow: hidden;
		min-height: 240px;
	}

	.chart-info {
		display: flex;
		justify-content: center;
		gap: 1.5rem;
		margin-top: 0.5rem;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.stat {
		background: #f1f5f9;
		padding: 0.25rem 0.75rem;
		border-radius: 9999px;
	}

	.hint {
		text-align: center;
		color: var(--color-text-muted);
		font-size: 0.75rem;
		margin: 0.75rem 0 0;
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}

	@media (max-width: 768px) {
		.chart-container {
			padding: 0.75rem 1rem;
		}
	}
</style>
