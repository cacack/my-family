<script lang="ts">
	import '../app.css';
	import favicon from '#lib/assets/favicon.svg';
	import logoMark from '#lib/assets/favicon.svg?raw';
	import { goto, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import SearchBox from '#lib/components/SearchBox.svelte';
	import KeyboardHelp from '#lib/components/KeyboardHelp.svelte';
	import AccessibilityPanel from '#lib/components/AccessibilityPanel.svelte';
	import DemoBanner from '#lib/components/DemoBanner.svelte';
	import BranchBanner from '#lib/components/BranchBanner.svelte';
	import BranchSwitcher from '#lib/components/BranchSwitcher.svelte';
	import MainNav from '#lib/components/MainNav.svelte';
	import TooltipProvider from '#lib/components/ui/tooltip/tooltip-provider.svelte';
	import AccountMenu from '#lib/components/auth/AccountMenu.svelte';
	import PreviewBanner from '#lib/components/auth/PreviewBanner.svelte';
	import SetupForm from '#lib/components/auth/SetupForm.svelte';
	import SignInForm from '#lib/components/auth/SignInForm.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import { auth, loadAuth, previewing, recheckSession } from '#lib/stores/auth.svelte.js';
	import { LINK_PAGES } from '#lib/utils/accountLinks.js';
	import { createShortcutHandler } from '#lib/keyboard/useShortcuts.svelte.js';
	import { loadAppConfig, getAppConfig } from '#lib/stores/appConfig.svelte.js';
	import { revalidateActiveBranch } from '#lib/stores/activeBranch.svelte.js';
	import { resetTrail, trackOrigin } from '#lib/utils/backLink.svelte.js';
	import { loadHomePerson, resetHomePerson } from '#lib/stores/homePerson.svelte.js';
	import type { SearchResult } from '#lib/api/client.js';

	let { children } = $props();

	const appConfig = getAppConfig();

	// Every page's Back link reads where the user came from.
	trackOrigin();

	// Who is using the app decides what it shows: the setup page, the sign-in
	// page, or the app itself (ADR-007), which a visitor sees too when the
	// owner lets visitors in. Nothing below asks the API for tree data until
	// the app is shown, so a signed-out visitor triggers no 401s.
	$effect(() => {
		loadAuth();
	});
	const appReady = $derived(auth.phase === 'open' || auth.phase === 'signed-in' || auth.phase === 'visitor');

	$effect(() => {
		if (appReady) loadAppConfig();
	});

	// Who is viewing: each page shows what its viewer may see, so a new viewer
	// gets everything fetched afresh. Signing out while visitors are let in
	// keeps the app on screen, so the page is rebuilt (the key block below)
	// rather than left showing what the signed-in user could see. Route loads
	// (the charts' home person) run again too, except when the app starts with
	// this viewer: they already ran as them (#1594). The home person is
	// forgotten first, so no page shows the last viewer's choice while the new
	// one loads, and so is the Back trail, whose URLs can hold the last viewer's
	// searches. The owner starting or stopping a preview (#1413) is a new viewer
	// too.
	const viewer = $derived(`${auth.phase}:${auth.account?.id ?? ''}:${previewing() ?? ''}`);
	// Whether the route loads may have run before this viewer: true once auth has
	// settled on anything, be it a viewer, the sign-in page or an error. It does
	// not know whether a load itself failed; one that did is not retried when the
	// app starts with this viewer. Plain, since only the effect below uses it.
	let routeLoadsStale = false;
	$effect(() => {
		if (!appReady) {
			if (auth.phase !== 'loading') routeLoadsStale = true;
			return;
		}
		// Read on purpose: it is what makes this effect re-run for a new viewer.
		void viewer;
		resetHomePerson();
		resetTrail();
		loadHomePerson();
		if (routeLoadsStale) invalidateAll();
		routeLoadsStale = true;
	});

	// Separate effect: revalidation reads the active branch id, so folding it in
	// above would re-run the config fetch whenever the branch changes.
	// A persisted branch that is gone or terminal must fall back to the mainline
	// before the user makes a write believing otherwise.
	$effect(() => {
		if (appReady) revalidateActiveBranch();
	});

	// Chart pages fill the viewport under the header instead of growing with content
	const FULL_HEIGHT_ROUTES = new Set(['/tree/[id]', '/pedigree/[id]', '/descendancy/[id]']);
	const fullHeight = $derived(FULL_HEIGHT_ROUTES.has(page.route.id ?? ''));

	// Component refs
	let searchBoxRef: SearchBox | undefined = $state();

	// Panel states
	let helpOpen = $state(false);
	let accessibilityPanelOpen = $state(false);

	function handleSearchSelect(person: SearchResult) {
		goto(`/persons/${person.id}`);
	}

	// Global keyboard shortcuts
	const { handleKeydown } = createShortcutHandler('global', {
		'go-home': () => goto('/'),
		'go-tree': () => goto('/tree'),
		'go-people': () => goto('/persons'),
		'go-families': () => goto('/families'),
		'go-sources': () => goto('/sources'),
		'go-evidence': () => goto('/evidence'),
		'go-snapshots': () => goto('/snapshots'),
		'go-search': () => goto('/search'),
		'focus-search': () => searchBoxRef?.focus(),
		'show-help': () => {
			helpOpen = !helpOpen;
		},
		// Declines when nothing is open, so Escape reaches the page (#1139).
		'close-modal': () => {
			if (helpOpen) {
				helpOpen = false;
			} else if (accessibilityPanelOpen) {
				accessibilityPanelOpen = false;
			} else {
				return false;
			}
		}
	});
</script>

<svelte:head>
	<link rel="icon" href={favicon} />
</svelte:head>

<svelte:window onkeydown={appReady ? handleKeydown : undefined} onfocus={recheckSession} />

{#if LINK_PAGES.has(page.url.pathname)}
	<!-- An invite or reset link works whether or not anyone is signed in. -->
	{@render children()}
{:else if auth.phase === 'setup'}
	<SetupForm />
{:else if auth.phase === 'signed-out' && !auth.visitorsWelcome && page.url.pathname === '/about'}
	<!-- The license and source are offered to every network user (AGPL-3.0 §13), signed in or not.
	     Where visitors are welcome they read it as one; there, signed-out means they asked to sign in. -->
	<main id="main-content" class="pre-auth-page">
		<a href="/">Sign in</a>
		{@render children()}
	</main>
{:else if auth.phase === 'signed-out'}
	<SignInForm />
{:else if auth.phase === 'error'}
	<main id="main-content" class="auth-error">
		<ErrorState title="My Family" message="Could not reach the server. Check that it is running." onRetry={() => loadAuth()} />
	</main>
{:else if appReady}

<!-- Skip link for keyboard navigation -->
<a
	href="#main-content"
	class="sr-only focus:not-sr-only focus:absolute focus:top-4 focus:left-4 focus:z-50 focus:bg-white focus:px-4 focus:py-2 focus:rounded focus:shadow-lg focus:outline-2 focus:outline-blue-500"
>
	Skip to main content
</a>

{#if appConfig.demo_mode}
	<DemoBanner />
{/if}

<PreviewBanner />

<BranchBanner />

<div class="app-layout" class:full-height={fullHeight}>
	<header class="app-header">
		<a href="/" class="logo" data-slot="nav-link">
			<span class="logo-mark">{@html logoMark}</span>
			<span class="logo-text">My Family</span>
		</a>
		<MainNav pathname={page.url.pathname} />
		<div class="header-controls">
			<BranchSwitcher />
			<div class="search-wrapper">
				<!-- Its results name people the viewer may see, so a new viewer
				     gets an empty box, like the page below (#1675). -->
				{#key viewer}
					<SearchBox bind:this={searchBoxRef} onSelect={handleSearchSelect} placeholder="Search people..." />
				{/key}
			</div>
			<!-- The search box finds people by name; this is the one way into the
			     full search, so it is not also a nav link. -->
			<a
				href="/search"
				class="icon-btn"
				data-slot="action-link"
				class:active={page.url.pathname === '/search'}
				aria-current={page.url.pathname === '/search' ? 'page' : undefined}
				aria-label="Advanced search"
				title="Advanced search"
			>
				<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<path d="M4 6h3M11 6h9M4 12h9M17 12h3M4 18h2M10 18h10" />
					<circle cx="9" cy="6" r="2" />
					<circle cx="15" cy="12" r="2" />
					<circle cx="8" cy="18" r="2" />
				</svg>
			</a>
			<button
				class="icon-btn"
				onclick={() => accessibilityPanelOpen = true}
				aria-label="Accessibility settings"
				title="Accessibility settings"
			>
				<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<circle cx="12" cy="12" r="10" />
					<circle cx="12" cy="8" r="2" />
					<path d="M12 10v6" />
					<path d="M8 14l4-2 4 2" />
					<path d="M9 18l3-4 3 4" />
				</svg>
			</button>
			<AccountMenu />
		</div>
	</header>
	<main id="main-content" class="app-main" tabindex="-1">
		<TooltipProvider>
			{#key viewer}
				{@render children()}
			{/key}
		</TooltipProvider>
	</main>
</div>

<!-- Modals/Overlays -->
<KeyboardHelp bind:open={helpOpen} onClose={() => helpOpen = false} />
<AccessibilityPanel bind:open={accessibilityPanelOpen} onClose={() => accessibilityPanelOpen = false} />
{/if}

<style>
	:global(*, *::before, *::after) {
		box-sizing: border-box;
	}

	:global(body) {
		margin: 0;
		font-family:
			-apple-system,
			BlinkMacSystemFont,
			'Segoe UI',
			Roboto,
			Oxygen,
			Ubuntu,
			sans-serif;
		background: #f8fafc;
		color: #1e293b;
	}

	:global(body.reduced-motion *),
	:global(body.reduced-motion *::before),
	:global(body.reduced-motion *::after) {
		animation-duration: 0.01ms !important;
		animation-iteration-count: 1 !important;
		transition-duration: 0.01ms !important;
	}

	.app-layout {
		min-height: 100vh;
		display: flex;
		flex-direction: column;
	}

	.app-layout.full-height {
		height: 100dvh;
		min-height: 0;
	}

	.full-height .app-main {
		display: flex;
		flex-direction: column;
		min-height: 0;
	}

	.app-header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 1rem;
		padding: 0.75rem 1.5rem;
		background: white;
		border-bottom: 1px solid #e2e8f0;
	}

	:global(body.high-contrast) .app-header {
		background: var(--color-bg-secondary);
		border-bottom-color: var(--a11y-color-border);
	}

	.logo {
		font-size: 1.25rem;
		font-weight: 700;
		color: #1F2933;
		text-decoration: none;
		display: flex;
		align-items: center;
		gap: 0.5rem;
		white-space: nowrap;
	}

	.logo-mark {
		display: flex;
		width: 28px;
		height: 28px;
	}

	.logo-mark :global(svg) {
		width: 100%;
		height: 100%;
	}

	:global(body.high-contrast) .logo {
		color: var(--color-text);
	}

	.header-controls {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin-left: auto;
		/* On narrow screens the controls wrap below the logo and menu. */
		flex-wrap: wrap;
	}

	/* On a phone the search box takes a full row of its own under the other
	   controls, rather than squeezing beside them. */
	@media (max-width: 639px) {
		.header-controls {
			flex: 1 0 100%;
		}

		.search-wrapper {
			order: 1;
			flex: 1 0 100%;
		}
	}

	/* From 1024px the controls share the logo and nav's row while their
	   narrowest form fits beside them, then wrap onto a row of their own.
	   A zero basis with a min-content floor makes that the wrap point, so a
	   larger font size wraps the row instead of laying the controls over the
	   nav (#1094). On the row they grow, and the search box takes up to 15rem.
	   Its 12rem floor keeps the placeholder readable, in rem so it scales with
	   the font size. The min-content width, and so the wrap point, is that
	   floor plus BranchSwitcher.svelte's label cap (from 1280px; below that
	   the switcher is icon-only, so the cap adds nothing), the icon buttons,
	   the account slot (AccountMenu.svelte, filled in every mode) and the
	   gaps: changing any of them moves where the row wraps, which the e2e
	   one-row check at the default font size guards.
	   1024px must match MainNav.svelte's wide-nav breakpoint. */
	@media (min-width: 1024px) {
		.header-controls {
			flex: 1 1 0;
			min-width: min-content;
			flex-wrap: nowrap;
			justify-content: flex-end;
		}

		.search-wrapper {
			flex: 0 1 15rem;
			min-width: 12rem;
		}
	}

	/* Between the width where the grouped nav appears and the width where the
	   wordmark fits beside it, the mark alone and tighter spacing (here and in
	   MainNav.svelte) keep the header on one row at the default font size,
	   with the account button a signed-in user adds (#1421).
	   Keep 1024px in sync with MainNav.svelte's wide-nav breakpoint. */
	@media (min-width: 1024px) and (max-width: 1279px) {
		.app-header {
			column-gap: 0.75rem;
			padding-inline: 1rem;
		}

		.header-controls {
			gap: 0.5rem;
		}

		.logo-text {
			position: absolute;
			width: 1px;
			height: 1px;
			overflow: hidden;
			clip: rect(0, 0, 0, 0);
			white-space: nowrap;
		}
	}

	.icon-btn {
		display: flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		width: 2.25rem;
		height: 2.25rem;
		padding: 0;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		background: white;
		color: #64748b;
		cursor: pointer;
		transition: all 0.15s;
	}

	:global(body.high-contrast) .icon-btn {
		background: var(--color-bg);
		border-color: var(--a11y-color-border);
		color: var(--color-text);
	}

	.icon-btn:hover {
		background: #f1f5f9;
		color: #1e293b;
		border-color: #cbd5e1;
	}

	:global(body.high-contrast) .icon-btn:hover {
		background: var(--color-text);
		color: var(--color-bg);
	}

	.icon-btn:focus {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	.icon-btn.active {
		background: #eff6ff;
		color: #1d4ed8;
		border-color: #bfdbfe;
	}

	/* Inverted, like the active main-nav entry (MainNav.svelte). */
	:global(body.high-contrast) .icon-btn.active {
		background: var(--color-text);
		color: var(--color-bg);
	}

	:global(body.high-contrast) .icon-btn:focus {
		outline-color: var(--color-focus-ring);
	}

	.icon-btn svg {
		width: 1.25rem;
		height: 1.25rem;
	}

	.app-main {
		flex: 1;
		overflow: auto;
	}

	.auth-error {
		max-width: 40rem;
		margin: 4rem auto;
		padding: 0 1rem;
	}

	.pre-auth-page > a {
		display: block;
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem 1.5rem 0;
		color: var(--color-link);
		text-decoration: underline;
	}

	/* Focused only as the skip link's target; children keep their own outlines. */
	.app-main:focus {
		outline: none;
	}

	:global(body.high-contrast) .app-main {
		background: var(--color-bg);
	}
</style>
