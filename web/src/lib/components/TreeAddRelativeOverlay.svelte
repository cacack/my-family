<script lang="ts" module>
	export type RelativeRelation = 'parent' | 'sibling' | 'partner' | 'child';

	export interface RelativeActionPick {
		relation: RelativeRelation;
		presetGender: 'male' | 'female' | 'unknown';
		title: string;
	}
</script>

<script lang="ts">
	import { formatYear } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import type { TreeTargetPerson } from './TreeChart.svelte';

	interface Props {
		person: TreeTargetPerson | null;
		onClose: () => void;
		onPickAction: (pick: RelativeActionPick) => void;
		onViewPerson?: (personId: string) => void;
		onCenterTree?: (personId: string) => void;
		isRoot?: boolean;
	}

	let {
		person,
		onClose,
		onPickAction,
		onViewPerson,
		onCenterTree,
		isRoot = false
	}: Props = $props();

	type FocusTarget = HTMLElement | SVGElement;

	let overlayRef: HTMLDivElement | undefined = $state();
	let closeButtonRef: HTMLButtonElement | undefined = $state();
	let returnFocusTo: FocusTarget | null = null;
	let returnFocusPersonId: string | null = null;
	let wasOpen = false;

	const canAddFather = $derived(person ? !person.has_father : false);
	const canAddMother = $derived(person ? !person.has_mother : false);
	const hasAnySpouse = $derived(person ? (person.spouses?.length ?? 0) > 0 : false);

	function getActiveFocusTarget(): FocusTarget | null {
		if (typeof document === 'undefined') return null;
		const el = document.activeElement;
		if (
			(el instanceof HTMLElement || el instanceof SVGElement) &&
			el !== document.body &&
			el !== document.documentElement &&
			typeof el.focus === 'function'
		) {
			return el;
		}
		return null;
	}

	function getFocusableElements(): HTMLElement[] {
		if (!overlayRef) return [];
		return Array.from(
			overlayRef.querySelectorAll<HTMLElement>(
				'button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])'
			)
		).filter((el) => el.getAttribute('aria-hidden') !== 'true');
	}

	function findReplacementTrigger(personId: string | null): FocusTarget | null {
		if (typeof document === 'undefined' || !personId) return null;
		const escaped =
			typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
				? CSS.escape(personId)
				: personId.replace(/"/g, '\\"');
		return (
			document.querySelector<FocusTarget>(`[data-person-id="${escaped}"] .add-relative-tab`) ??
			document.querySelector<HTMLElement>('.tree-chart')
		);
	}

	function restoreFocus() {
		const target = returnFocusTo;
		const personId = returnFocusPersonId;
		returnFocusTo = null;
		returnFocusPersonId = null;
		const focusAlreadyMoved =
			document.activeElement !== null &&
			document.activeElement !== document.body &&
			document.activeElement !== document.documentElement &&
			document.activeElement.isConnected;
		if (focusAlreadyMoved) return;
		if (target?.isConnected) {
			target.focus();
			return;
		}
		findReplacementTrigger(personId)?.focus();
	}

	$effect(() => {
		const isOpen = person !== null;
		if (isOpen && !wasOpen) {
			wasOpen = true;
			returnFocusPersonId = person.id;
			const active = getActiveFocusTarget();
			if (active && !overlayRef?.contains(active)) {
				returnFocusTo = active;
			}
			const firstFocusable = getFocusableElements()[0] ?? closeButtonRef ?? overlayRef;
			firstFocusable?.focus();
		} else if (isOpen && overlayRef && !overlayRef.contains(document.activeElement)) {
			const firstFocusable = getFocusableElements()[0] ?? closeButtonRef ?? overlayRef;
			firstFocusable?.focus();
		} else if (!isOpen && wasOpen) {
			wasOpen = false;
			restoreFocus();
		}
	});

	$effect(() => {
		return () => {
			if (wasOpen) {
				wasOpen = false;
				restoreFocus();
			}
		};
	});

	function formatDates(p: TreeTargetPerson): string {
		const birth = p.birth_date?.year;
		const death = p.death_date?.year;
		if (!birth && !death) return '';
		if (birth && !death) return `b. ${formatYear(birth)}`;
		if (!birth && death) return `d. ${formatYear(death)}`;
		return `${formatYear(birth!)} - ${formatYear(death!)}`;
	}

	function handleFocusTrap(e: KeyboardEvent) {
		if (!overlayRef) return;
		const focusable = getFocusableElements();
		if (focusable.length === 0) {
			e.preventDefault();
			overlayRef.focus();
			return;
		}
		const first = focusable[0];
		const last = focusable[focusable.length - 1];
		const active = document.activeElement;

		if (e.shiftKey) {
			if (active === first || active === overlayRef || !overlayRef.contains(active)) {
				e.preventDefault();
				last.focus();
			}
		} else if (active === last || !overlayRef.contains(active)) {
			e.preventDefault();
			first.focus();
		}
	}

	function handleWindowKeydownCapture(e: KeyboardEvent) {
		if (!person) return;
		if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			onClose();
			return;
		}
		if (e.key === 'Tab') {
			handleFocusTrap(e);
		}
	}

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === e.currentTarget) {
			onClose();
		}
	}
</script>

<svelte:window onkeydowncapture={handleWindowKeydownCapture} />

{#if person}
	<!-- svelte-ignore a11y_click_events_have_key_events -->
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
	<div
		bind:this={overlayRef}
		class="radial-overlay-backdrop"
		role="dialog"
		aria-modal="true"
		aria-label="Add relative to {person.name}"
		tabindex="-1"
		data-testid="add-relative-overlay"
		onclick={handleBackdropClick}
	>
		<div class="overlay-top-bar">
			<button
				bind:this={closeButtonRef}
				type="button"
				class="close-overlay-btn"
				onclick={onClose}
				aria-label="Close add relative menu"
			>
				<span>Close</span>
				<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<path d="M18 6 6 18M6 6l12 12" />
				</svg>
			</button>
		</div>

		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="radial-stage" onclick={handleBackdropClick}>
			<!-- Top row: Parents (Add father / Add mother) -->
			{#if canAddFather || canAddMother}
				<div class="radial-row parents-row">
					{#if canAddFather}
						<button
							type="button"
							class="radial-card male-card"
							onclick={() =>
								onPickAction({
									relation: 'parent',
									presetGender: 'male',
									title: 'Add father'
								})}
						>
							<span class="avatar-circle male-avatar" aria-hidden="true">
								<svg viewBox="0 0 24 24" fill="currentColor">
									<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
								</svg>
							</span>
							<span class="radial-card-title">Add father</span>
						</button>
					{/if}
					{#if canAddMother}
						<button
							type="button"
							class="radial-card female-card"
							onclick={() =>
								onPickAction({
									relation: 'parent',
									presetGender: 'female',
									title: 'Add mother'
								})}
						>
							<span class="avatar-circle female-avatar" aria-hidden="true">
								<svg viewBox="0 0 24 24" fill="currentColor">
									<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
								</svg>
							</span>
							<span class="radial-card-title">Add mother</span>
						</button>
					{/if}
				</div>
				<div class="connector-vertical" aria-hidden="true"></div>
			{/if}

			<!-- Middle row: Siblings (Left) — Selected Person (Center) — Partner (Right) -->
			<div class="radial-middle-row">
				<div class="siblings-col">
					<button
						type="button"
						class="radial-card male-card"
						onclick={() =>
							onPickAction({
								relation: 'sibling',
								presetGender: 'male',
								title: 'Add brother'
							})}
					>
						<span class="avatar-circle male-avatar" aria-hidden="true">
							<svg viewBox="0 0 24 24" fill="currentColor">
								<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
							</svg>
						</span>
						<span class="radial-card-title">Add brother</span>
					</button>

					<button
						type="button"
						class="radial-card female-card"
						onclick={() =>
							onPickAction({
								relation: 'sibling',
								presetGender: 'female',
								title: 'Add sister'
							})}
					>
						<span class="avatar-circle female-avatar" aria-hidden="true">
							<svg viewBox="0 0 24 24" fill="currentColor">
								<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
							</svg>
						</span>
						<span class="radial-card-title">Add sister</span>
					</button>
				</div>

				<div class="connector-horizontal" aria-hidden="true"></div>

				<!-- Center focused person card -->
				<div
					class="center-person-card"
					class:male-border={person.gender === 'male'}
					class:female-border={person.gender === 'female'}
				>
					<div class="center-person-header">
						<span
							class="avatar-circle large-avatar"
							class:male-avatar={person.gender === 'male'}
							class:female-avatar={person.gender === 'female'}
							aria-hidden="true"
						>
							<svg viewBox="0 0 24 24" fill="currentColor">
								<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
							</svg>
						</span>
						<div class="center-person-meta">
							<div class="center-person-name">{person.name}</div>
							{#if formatDates(person)}
								<div class="center-person-dates">{formatDates(person)}</div>
							{/if}
						</div>
					</div>
					<div class="center-person-actions">
						<Button
							type="button"
							variant="outline"
							size="sm"
							onclick={() => {
								const id = person.id;
								onClose();
								onViewPerson?.(id);
							}}
						>
							View Person
						</Button>
						{#if !isRoot}
							<Button
								type="button"
								variant="outline"
								size="sm"
								onclick={() => {
									const id = person.id;
									onClose();
									onCenterTree?.(id);
								}}
							>
								Center Tree
							</Button>
						{/if}
					</div>
				</div>

				<div class="connector-horizontal" aria-hidden="true"></div>

				<!-- Right column: Partner -->
				<div class="partner-col">
					<button
						type="button"
						class="radial-card"
						class:female-card={person.gender === 'male'}
						class:male-card={person.gender === 'female'}
						onclick={() =>
							onPickAction({
								relation: 'partner',
								presetGender:
									person.gender === 'male'
										? 'female'
										: person.gender === 'female'
											? 'male'
											: 'unknown',
								title: hasAnySpouse ? 'Add another partner' : 'Add partner'
							})}
					>
						<span
							class="avatar-circle"
							class:female-avatar={person.gender === 'male'}
							class:male-avatar={person.gender === 'female'}
							aria-hidden="true"
						>
							<svg viewBox="0 0 24 24" fill="currentColor">
								<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
							</svg>
						</span>
						<span class="radial-card-text">
							<span class="radial-card-title">
								{hasAnySpouse ? 'Add another partner' : 'Add partner'}
							</span>
							<span class="radial-card-subtitle">Spouse, partner, ex-partner</span>
						</span>
					</button>
				</div>
			</div>

			<div class="connector-vertical" aria-hidden="true"></div>

			<!-- Bottom row: Children (Add son / Add daughter) -->
			<div class="radial-row children-row">
				<button
					type="button"
					class="radial-card male-card"
					onclick={() =>
						onPickAction({
							relation: 'child',
							presetGender: 'male',
							title: 'Add son'
						})}
				>
					<span class="avatar-circle male-avatar" aria-hidden="true">
						<svg viewBox="0 0 24 24" fill="currentColor">
							<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
						</svg>
					</span>
					<span class="radial-card-title">Add son</span>
				</button>

				<button
					type="button"
					class="radial-card female-card"
					onclick={() =>
						onPickAction({
							relation: 'child',
							presetGender: 'female',
							title: 'Add daughter'
						})}
				>
					<span class="avatar-circle female-avatar" aria-hidden="true">
						<svg viewBox="0 0 24 24" fill="currentColor">
							<path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 18a6 6 0 0 1 12 0v2H6v-2z" />
						</svg>
					</span>
					<span class="radial-card-title">Add daughter</span>
				</button>
			</div>
		</div>
	</div>
{/if}

<style>
	.radial-overlay-backdrop {
		position: absolute;
		inset: 0;
		z-index: 20;
		background: rgba(15, 23, 42, 0.72);
		display: flex;
		flex-direction: column;
		align-items: center;
		align-items: safe center;
		justify-content: center;
		justify-content: safe center;
		padding: 1rem;
		overflow: auto;
	}

	.overlay-top-bar {
		position: absolute;
		top: 1rem;
		right: 1.25rem;
	}

	.close-overlay-btn {
		display: inline-flex;
		align-items: center;
		gap: 0.375rem;
		padding: 0.5rem 0.875rem;
		border-radius: 6px;
		border: 1px solid rgba(255, 255, 255, 0.35);
		background: rgba(15, 23, 42, 0.75);
		color: #ffffff;
		font-size: 0.9375rem;
		font-weight: 500;
		cursor: pointer;
	}

	.close-overlay-btn:hover {
		background: rgba(30, 41, 59, 0.95);
	}

	.close-overlay-btn:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	.close-overlay-btn svg {
		width: 1.125rem;
		height: 1.125rem;
	}

	.radial-stage {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 0.5rem;
		max-width: 100%;
	}

	.radial-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: center;
		gap: 1.25rem;
	}

	.radial-middle-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: center;
		gap: 0.75rem;
	}

	.siblings-col,
	.partner-col {
		display: flex;
		flex-direction: column;
		gap: 0.875rem;
	}

	.connector-vertical {
		width: 2px;
		height: 1.5rem;
		background: #cbd5e1;
	}

	.connector-horizontal {
		width: 1.75rem;
		height: 2px;
		background: #cbd5e1;
	}

	.center-person-card {
		background: #ffffff;
		border: 3px solid #64748b;
		border-radius: 10px;
		padding: 1rem 1.25rem;
		min-width: 14rem;
		max-width: 18rem;
		box-shadow: 0 10px 25px rgba(0, 0, 0, 0.25);
		display: flex;
		flex-direction: column;
		gap: 0.875rem;
	}

	.center-person-card.male-border {
		border-color: #0891b2;
	}

	.center-person-card.female-border {
		border-color: #ec4899;
	}

	.center-person-header {
		display: flex;
		align-items: center;
		gap: 0.75rem;
	}

	.center-person-meta {
		min-width: 0;
	}

	.center-person-name {
		font-size: 1rem;
		font-weight: 700;
		color: #0f172a;
		overflow-wrap: anywhere;
	}

	.center-person-dates {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		margin-top: 0.125rem;
	}

	.center-person-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.radial-card {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		background: #ffffff;
		border: 2.5px solid #64748b;
		border-radius: 10px;
		padding: 0.75rem 1.125rem;
		min-width: 12.5rem;
		cursor: pointer;
		text-align: left;
		box-shadow: 0 6px 16px rgba(0, 0, 0, 0.2);
		transition: transform 0.12s ease, box-shadow 0.12s ease;
	}

	.radial-card:hover {
		transform: translateY(-1px);
		box-shadow: 0 8px 20px rgba(0, 0, 0, 0.28);
	}

	.radial-card:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	.radial-card.male-card {
		border-color: #0891b2;
	}

	.radial-card.female-card {
		border-color: #ec4899;
	}

	.avatar-circle {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		width: 2.5rem;
		height: 2.5rem;
		border-radius: 9999px;
		background: #e2e8f0;
		color: #475569;
	}

	.avatar-circle.large-avatar {
		width: 3rem;
		height: 3rem;
	}

	.avatar-circle.male-avatar {
		background: #cffafe;
		color: #0e7490;
	}

	.avatar-circle.female-avatar {
		background: #fce7f3;
		color: #be185d;
	}

	.avatar-circle svg {
		width: 1.5rem;
		height: 1.5rem;
	}

	.radial-card-text {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.radial-card-title {
		font-size: 0.9375rem;
		font-weight: 700;
		color: #0f172a;
	}

	.radial-card-subtitle {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		margin-top: 0.125rem;
	}

	@media (max-width: 639px) {
		.connector-horizontal {
			display: none;
		}
		.radial-middle-row {
			flex-direction: column;
		}
	}
</style>
