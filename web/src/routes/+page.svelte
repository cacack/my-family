<script lang="ts">
	import { can, canChooseHomePerson } from '#lib/stores/access.svelte.js';
	import { api, type Person, type FamilyDetail } from '#lib/api/client.js';
	import PersonCard from '#lib/components/PersonCard.svelte';
	import FamilyCard from '#lib/components/FamilyCard.svelte';
	import DiscoveryFeed from '#lib/components/DiscoveryFeed.svelte';
	import { onboardingState } from '#lib/stores/onboardingSettings.svelte.js';
	import OnboardingWizard from '#lib/components/onboarding/OnboardingWizard.svelte';
	import { Card, CardHeader, CardContent } from '#lib/components/ui/card/index.js';
	import MainlineNotice from '#lib/components/MainlineNotice.svelte';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import ActionError from '#lib/components/ActionError.svelte';
	import { homePerson, clearHomePerson } from '#lib/stores/homePerson.svelte.js';

	/**
	 * The onboarding wizard is for an empty *database*. On a research branch the
	 * people count is the branch's view, which can be empty while the mainline is
	 * not, and the wizard's import step writes the mainline anyway — so it never
	 * appears while a branch is active (#825).
	 */
	function shouldOnboard(personCount: number): boolean {
		// The wizard adds to the tree, so it is only for a role that can (ADR-007).
		if (activeBranch.id !== null || onboardingState.completed || !can('editor')) return false;
		return personCount === 0;
	}

	let recentPersons: Person[] = $state([]);
	let recentFamilies: FamilyDetail[] = $state([]);
	let stats = $state({ persons: 0, families: 0 });
	let loading = $state(true);
	let loadError: string | null = $state(null);
	let showOnboarding = $state(false);
	let hasSuggestions = $state(false);
	let clearing = $state(false);
	let clearError: string | null = $state(null);

	async function clearYou() {
		clearing = true;
		clearError = null;
		try {
			await clearHomePerson();
		} catch {
			clearError = 'Could not clear who you are. Please try again.';
		} finally {
			clearing = false;
		}
	}

	async function loadDashboard() {
		loading = true;
		loadError = null;
		try {
			const [personsRes, familiesRes] = await Promise.all([
				api.listPersons({ limit: 5, sort: 'updated_at', order: 'desc' }),
				api.listFamilies({ limit: 5 })
			]);
			recentPersons = personsRes.items;
			recentFamilies = familiesRes.items;
			stats = {
				persons: personsRes.total,
				families: familiesRes.total
			};
			showOnboarding = shouldOnboard(stats.persons);

			// Check if there are discovery suggestions (only if we have data)
			if (stats.persons > 0) {
				try {
					const discoveryRes = await api.getDiscoveryFeed(1);
					hasSuggestions = discoveryRes.total > 0;
				} catch {
					hasSuggestions = false;
				}
			}
		} catch (e) {
			console.error('Failed to load dashboard:', e);
			// A failed load says nothing about whether the database is empty, so
			// it shows an error rather than the onboarding wizard.
			loadError = 'Failed to load the dashboard. Please try again.';
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		loadDashboard();
	});
</script>

<svelte:head>
	<title>My Family | Genealogy</title>
</svelte:head>

{#if showOnboarding}
	<OnboardingWizard onComplete={() => { showOnboarding = false; loadDashboard(); }} />
{:else}
<div class="dashboard">
	<PageHeader title="My Family" description="Self-hosted genealogy software" />

	{#if loading}
		<LoadingState />
	{:else if loadError}
		<ErrorState message={loadError} onRetry={loadDashboard} />
	{:else}
		<MainlineNotice
			message="On a research branch, the people and family counts and the recent people and families follow your branch, but research suggestions still come from the mainline."
		/>
		<section class="stats">
			<Card class="flex flex-col items-center px-12 py-6">
				<span class="text-3xl font-bold text-foreground">{stats.persons}</span>
				<span class="mt-1 text-sm text-muted-foreground">People</span>
			</Card>
			<Card class="flex flex-col items-center px-12 py-6">
				<span class="text-3xl font-bold text-foreground">{stats.families}</span>
				<span class="mt-1 text-sm text-muted-foreground">Families</span>
			</Card>
		</section>

		{#if canChooseHomePerson() && homePerson.loaded && (homePerson.person || stats.persons > 0)}
			<Card class="mb-8" data-testid="home-person-card">
				<CardHeader>
					<h2 class="m-0 text-base font-semibold text-foreground">You in the tree</h2>
				</CardHeader>
				<CardContent>
					{#if homePerson.person}
						<PersonCard person={homePerson.person} href="/persons/{homePerson.person.id}" variant="compact" />
						<div class="you-actions">
							<Button variant="outline" size="sm" href="/tree">Your tree</Button>
							<Button variant="outline" size="sm" href="/pedigree">Your pedigree</Button>
							<Button variant="outline" size="sm" href="/descendancy">Your descendants</Button>
							<Button variant="ghost" size="sm" onclick={clearYou} disabled={clearing}>Not me</Button>
						</div>
						{#if clearError}
							<ActionError message={clearError} />
						{/if}
					{:else}
						<p class="empty">
							Choose who you are to see how everyone relates to you: open your own person page and
							choose “This is me”. <a href="/persons">Browse people</a>
						</p>
					{/if}
				</CardContent>
			</Card>
		{/if}

		{#if hasSuggestions}
			<Card class="mb-8">
				<CardHeader>
					<h2 class="m-0 text-base font-semibold text-foreground">Research Suggestions</h2>
				</CardHeader>
				<CardContent>
					<DiscoveryFeed />
				</CardContent>
			</Card>
		{/if}

		<div class="content-grid">
			<Card>
				<CardHeader class="flex-row items-center justify-between">
					<h2 class="m-0 text-base font-semibold text-foreground">Recent People</h2>
					<a href="/persons" class="text-sm text-primary no-underline hover:underline">View all</a>
				</CardHeader>
				<CardContent>
					{#if recentPersons.length === 0}
						<p class="empty">
							No people yet.{#if can('owner')} <a href="/import">Import a GEDCOM file</a> to get started.{/if}
						</p>
					{:else}
						<div class="card-list">
							{#each recentPersons as person}
								<PersonCard {person} href="/persons/{person.id}" variant="compact" />
							{/each}
						</div>
					{/if}
				</CardContent>
			</Card>

			<Card>
				<CardHeader class="flex-row items-center justify-between">
					<h2 class="m-0 text-base font-semibold text-foreground">Recent Families</h2>
					<a href="/families" class="text-sm text-primary no-underline hover:underline">View all</a>
				</CardHeader>
				<CardContent>
					{#if recentFamilies.length === 0}
						<p class="empty">No families yet.</p>
					{:else}
						<div class="card-list">
							{#each recentFamilies as family}
								<FamilyCard {family} href="/families/{family.id}" />
							{/each}
						</div>
					{/if}
				</CardContent>
			</Card>
		</div>

		{#if can('editor')}
		<Card>
			<CardHeader>
				<h2 class="m-0 text-base font-semibold text-foreground">Quick Actions</h2>
			</CardHeader>
			<CardContent>
				<div class="action-buttons">
				{#if can('owner')}
				<a href="/import" data-slot="action-link" class="action-btn primary">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
						<polyline points="17 8 12 3 7 8" />
						<line x1="12" y1="3" x2="12" y2="15" />
					</svg>
					Import GEDCOM
				</a>
				{/if}
				<a href="/persons/add" data-slot="action-link" class="action-btn">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
						<circle cx="9" cy="7" r="4" />
						<line x1="19" y1="8" x2="19" y2="14" />
						<line x1="16" y1="11" x2="22" y2="11" />
					</svg>
					Add Person
				</a>
				<a href="/families/add" data-slot="action-link" class="action-btn">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" />
						<circle cx="9" cy="7" r="4" />
						<path d="M23 21v-2a4 4 0 0 0-3-3.87" />
						<path d="M16 3.13a4 4 0 0 1 0 7.75" />
					</svg>
					Add Family
				</a>
				<a href="/persons/quick" data-slot="action-link" class="action-btn accent">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" />
					</svg>
					Quick Capture
				</a>
			</div>
			</CardContent>
		</Card>
		{/if}
	{/if}
</div>
{/if}

<style>
	.dashboard {
		max-width: var(--page-width-list);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.stats {
		display: flex;
		flex-wrap: wrap;
		gap: 1rem;
		justify-content: center;
		margin-bottom: 2rem;
	}

	.content-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(22rem, 100%), 1fr));
		gap: 1.5rem;
		margin-bottom: 2rem;
	}

	.you-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-top: 0.75rem;
	}

	.card-list {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
	}

	.empty {
		color: var(--color-text-muted);
		font-size: 0.875rem;
		text-align: center;
		padding: 1rem;
	}

	:global(body.high-contrast) .empty {
		color: var(--color-text-muted);
	}

	:global(body.high-contrast) .empty a {
		color: var(--color-link);
	}

	/* Underlined: colour alone does not set it apart from the text around it (#1116). */
	.empty a {
		color: var(--color-link);
		text-decoration: underline;
	}

	.action-buttons {
		display: flex;
		gap: 1rem;
		flex-wrap: wrap;
	}

	.action-btn {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.75rem 1.25rem;
		border-radius: 8px;
		font-size: 0.875rem;
		font-weight: 500;
		text-decoration: none;
		border: 1px solid #e2e8f0;
		background: white;
		color: #475569;
		transition: all 0.15s;
	}

	.action-btn:hover {
		border-color: #cbd5e1;
		background: #f8fafc;
	}

	.action-btn.primary {
		background: var(--color-action);
		border-color: var(--color-action);
		color: white;
	}

	.action-btn.primary:hover {
		background: var(--color-action-hover);
		border-color: var(--color-action-hover);
	}

	:global(body.high-contrast) .action-btn.primary {
		background: var(--primary);
		color: var(--primary-foreground);
	}

	.action-btn svg {
		width: 1.25rem;
		height: 1.25rem;
	}

	.action-btn.accent {
		background: #f0f9ff;
		border-color: #7dd3fc;
		color: #0369a1;
	}

	.action-btn.accent:hover {
		background: #e0f2fe;
		border-color: #38bdf8;
	}
</style>
