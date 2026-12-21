<script lang="ts">
	/**
	 * What this server runs and where it comes from (#2112): the license and
	 * source (AGPL-3.0 §13 offers the source to network users), the project's
	 * links and the data credits, for everyone, before sign-in too (the layout
	 * shows this page to a signed-out user). The server shapes the rest by
	 * role: a signed-in account sees the version, and the owner sees the build
	 * and the daily update check's result (#2113).
	 */
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ActionError from '#lib/components/ActionError.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import LiveRegion from '#lib/components/LiveRegion.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { api, type About, type ApiError } from '#lib/api/client.js';
	import { auth } from '#lib/stores/access.svelte.js';
	import { getAppConfig } from '#lib/stores/appConfig.svelte.js';
	import { REPO_URL, buildText, releaseUrl, reportUrl, sourceUrl } from '#lib/about.js';

	let liveRegion: LiveRegion | undefined = $state();

	let about = $state<About | null>(null);
	let loading = $state(true);
	let loadError: string | null = $state(null);
	let copied = $state(false);
	let copyError: string | null = $state(null);

	const version = $derived(about?.version);
	const build = $derived(about?.build);
	const notes = $derived(releaseUrl(version));
	const geocoderEnabled = $derived(getAppConfig().geocoder_enabled);
	const signedOut = $derived(auth.phase === 'signed-out');

	// Each load forgets what the last viewer was shown, and only the latest
	// load's answer is kept.
	let request = 0;
	async function load() {
		const current = ++request;
		about = null;
		loadError = null;
		if (auth.phase === 'signed-out') {
			// Nothing the server could add before sign-in: it would answer 401.
			loading = false;
			return;
		}
		loading = true;
		try {
			const result = await api.getAbout();
			if (current === request) about = result;
		} catch (e) {
			if (current !== request) return;
			const apiError = e as ApiError;
			loadError =
				apiError.status && apiError.status < 500
					? apiError.message
					: 'Failed to load the version. Please try again.';
		} finally {
			if (current === request) loading = false;
		}
	}

	// The server answers by role, so ask again when the user or the preview changes.
	$effect(() => {
		void [auth.phase, auth.account?.id, auth.previewAs];
		copied = false;
		copyError = null;
		load();
	});

	async function copy() {
		if (!about) return;
		copyError = null;
		try {
			await navigator.clipboard.writeText(buildText(about));
			copied = true;
			liveRegion?.announce('Build details copied');
		} catch {
			copied = false;
			copyError = 'Could not copy the details. Select the text above and copy it instead.';
		}
	}

	function localized(iso?: string): string {
		if (!iso) return 'never';
		const date = new Date(iso);
		return Number.isNaN(date.getTime())
			? iso
			: date.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	}
</script>

<svelte:head>
	<title>About | My Family</title>
</svelte:head>

<LiveRegion bind:this={liveRegion} />

<div class="about-page">
	<PageHeader
		title="About"
		description="The license and source of this software, links to the project, credits for the data it uses, and the version this server runs."
	/>

	{#if loading && !about}
		<LoadingState label="Loading version..." />
	{:else if loadError}
		<ErrorState message={loadError} onRetry={load} />
	{:else if version}
		<section class="panel" aria-labelledby="version-heading">
			<h2 id="version-heading">Version</h2>
			<p class="version">My Family {version}</p>
			<ul class="links">
				{#if notes}
					<li><a target="_blank" rel="noopener noreferrer" href={notes}>Release notes</a></li>
				{/if}
				<li><a target="_blank" rel="noopener noreferrer" href={reportUrl(version)}>Report a problem</a></li>
			</ul>
		</section>
	{/if}

	<section class="panel" aria-labelledby="license-heading">
		<h2 id="license-heading">Source code and license</h2>
		<p>My Family is free software under the GNU Affero General Public License v3.0.</p>
		<ul class="links">
			<li><a target="_blank" rel="noopener noreferrer" href="{REPO_URL}/blob/main/LICENSE">Read the license</a></li>
			<li><a target="_blank" rel="noopener noreferrer" href={sourceUrl(version)}>Get the source code</a></li>
		</ul>
	</section>

	<section class="panel" aria-labelledby="project-heading">
		<h2 id="project-heading">Project</h2>
		<ul class="links">
			<li><a target="_blank" rel="noopener noreferrer" href={REPO_URL}>Repository</a></li>
			<li><a target="_blank" rel="noopener noreferrer" href="{REPO_URL}/issues">Issues</a></li>
			<li><a target="_blank" rel="noopener noreferrer" href="{REPO_URL}#readme">Documentation</a></li>
		</ul>
	</section>

	<section class="panel" aria-labelledby="credits-heading">
		<h2 id="credits-heading">Credits</h2>
		<ul class="credits">
			<li>
				Historical events from <a target="_blank" rel="noopener noreferrer" href="https://www.wikidata.org/">Wikidata</a>, available under
				<a target="_blank" rel="noopener noreferrer" href="https://creativecommons.org/publicdomain/zero/1.0/">CC0</a>.
			</li>
			{#if geocoderEnabled || signedOut}
				<li>
					<!-- Before sign-in the server's settings cannot be read, so the credit says when it applies. -->
					{signedOut ? 'Where this server looks up places, it uses' : 'Place lookup by'}
					<a target="_blank" rel="noopener noreferrer" href="https://nominatim.org/">Nominatim</a>, with data ©
					<a target="_blank" rel="noopener noreferrer" href="https://www.openstreetmap.org/copyright">OpenStreetMap contributors</a>, available under the
					<a target="_blank" rel="noopener noreferrer" href="https://opendatacommons.org/licenses/odbl/">ODbL</a>.
				</li>
			{/if}
		</ul>
	</section>

	{#if build}
		<section class="panel" aria-labelledby="build-heading">
			<h2 id="build-heading">Build details</h2>
			<dl class="details">
				<div>
					<dt>Commit</dt>
					<dd>{build.commit}</dd>
				</div>
				<div>
					<dt>Built</dt>
					<dd>{build.build_date}</dd>
				</div>
				<div>
					<dt>Database</dt>
					<dd>{build.database}</dd>
				</div>
			</dl>
			{#if copyError}
				<div class="copy-error">
					<ActionError message={copyError} />
				</div>
			{/if}
			<Button variant="outline" class="copy-action" onclick={copy}>
				{copied ? 'Copied' : 'Copy details'}
			</Button>
		</section>

		<section class="panel" aria-labelledby="updates-heading">
			<h2 id="updates-heading">Updates</h2>
			<p class="update" data-testid="update-status">
				{#if build.update.state === 'off'}
					Update check is off. Set <code>UPDATE_CHECK_ENABLED</code> to turn it on.
				{:else if build.update.state === 'available'}
					{#if build.update.url}<a target="_blank" rel="noopener noreferrer" href={build.update.url}
							>{build.update.latest_version} is available</a
						>{:else}{build.update.latest_version} is available{/if}{build.update.checked_at
						? ` (checked ${localized(build.update.checked_at)}).`
						: '.'}
				{:else if build.update.state === 'failed'}
					Couldn't check for updates (last tried {localized(build.update.checked_at)}).
				{:else}
					<!-- A failed check keeps the last good answer, so say when it was found. -->
					You're on the latest release{#if build.update.checked_at}, as of {localized(build.update.checked_at)}{/if}.
				{/if}
			</p>
		</section>
	{/if}
</div>

<style>
	.about-page {
		max-width: var(--page-width-detail);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.panel {
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		padding: 1rem;
		margin-top: 1.5rem;
		font-size: 0.875rem;
	}

	:global(body.high-contrast) .panel {
		background: var(--color-bg);
		border-color: var(--a11y-color-border);
	}

	.panel h2 {
		margin: 0 0 0.75rem;
		font-size: 0.8125rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}

	.panel p {
		margin: 0;
	}

	.version {
		font-weight: 600;
	}

	.links {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem 1rem;
		margin: 0.75rem 0 0;
		padding: 0;
		list-style: none;
	}

	.panel h2 + .links {
		margin-top: 0;
	}

	.credits {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.panel a {
		color: var(--color-link);
		text-decoration: underline;
	}

	.panel a:hover {
		color: var(--color-link-hover);
	}

	.details {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
		margin: 0;
	}

	.details div {
		display: flex;
		gap: 0.75rem;
	}

	.details dt {
		flex-shrink: 0;
		width: 5rem;
		white-space: nowrap;
		color: var(--color-text-muted);
	}

	.details dd {
		min-width: 0;
		margin: 0;
		overflow-wrap: anywhere;
		font-family: ui-monospace, monospace;
		font-size: 0.8125rem;
	}

	.copy-error {
		max-width: 32rem;
		margin-top: 0.75rem;
	}

	.about-page :global(.copy-action) {
		margin-top: 0.75rem;
	}
</style>
