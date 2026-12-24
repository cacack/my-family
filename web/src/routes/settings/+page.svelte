<script lang="ts">
	/**
	 * The tree's privacy settings (owner only, ADR-008 §6): the living
	 * threshold, whether viewers see living people in full, and whether
	 * visitors may browse without signing in (ADR-007). The server keeps them
	 * beside the accounts, so they survive restarts. From here the owner also
	 * previews the tree as a viewer or a visitor sees it (#1413), downloads
	 * a backup of the whole instance (#15), chooses whether backups carry the
	 * uploaded files (#2249), and empties the tree before a fresh
	 * import (#1869).
	 */
	import { tick } from 'svelte';
	import { goto } from '$app/navigation';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ActionError from '#lib/components/ActionError.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import LoadingState from '#lib/components/LoadingState.svelte';
	import LiveRegion from '#lib/components/LiveRegion.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import RoleNotice from '#lib/components/auth/RoleNotice.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { api, type ApiError, type EmptyTreeResult, type PrivacySettings } from '#lib/api/client.js';

	type AnonymousAccess = PrivacySettings['anonymous_access'];
	import { can } from '#lib/stores/access.svelte.js';
	import { startPreview, type PreviewAs } from '#lib/stores/auth.svelte.js';
	import { revalidateActiveBranch } from '#lib/stores/activeBranch.svelte.js';
	import { loadHomePerson, resetHomePerson } from '#lib/stores/homePerson.svelte.js';

	// The range the server accepts (openapi.yaml, PrivacySettings).
	const MIN_YEARS = 50;
	const MAX_YEARS = 150;

	let liveRegion: LiveRegion | undefined = $state();

	let saved = $state<PrivacySettings | null>(null);
	let thresholdYears = $state(110);
	let viewersSeeLiving = $state(true);
	let anonymousAccess = $state<AnonymousAccess>('none');
	let loading = $state(true);
	let loadError: string | null = $state(null);
	let saving = $state(false);
	let saveError: string | null = $state(null);
	let downloading = $state(false);
	let backupError: string | null = $state(null);
	// Whether backups carry the uploaded files, as saved (#2249).
	let backupIncludesMedia = $state(true);
	let savingBackupSetting = $state(false);
	let backupSettingError: string | null = $state(null);
	// How many media files the owner has been told a backup would lack, for
	// each of the two download buttons: the one beside Empty tree carries the
	// uploads whatever the setting says, so the two can differ.
	type BackupButton = 'backup' | 'empty-tree';
	let missingFiles = $state<Record<BackupButton, number>>({ backup: 0, 'empty-tree': 0 });
	// What the owner types to empty the tree; the server checks the same words.
	const EMPTY_TREE_PHRASE = 'empty tree';
	let confirmingEmpty = $state(false);
	let emptied = $state<EmptyTreeResult | null>(null);
	let emptyButton: HTMLButtonElement | null = $state(null);
	let emptiedNotice: HTMLElement | null = $state(null);

	const owner = $derived(can('owner'));
	const changed = $derived(
		saved !== null &&
			(thresholdYears !== saved.living_threshold_years ||
				viewersSeeLiving !== saved.viewers_see_living ||
				anonymousAccess !== saved.anonymous_access)
	);

	// The preview shows the saved settings and leaves the page, so it waits
	// until unsaved changes are saved or put back (#1542).
	const previewDescribedBy = $derived(changed ? 'preview-hint preview-unsaved' : 'preview-hint');
	// Saving a new visitor choice would let visitors in before the owner has
	// previewed them, so that change is put back, not saved, to preview first.
	const accessChanged = $derived(saved !== null && anonymousAccess !== saved.anonymous_access);
	// The server reports the effective access (#1470): a saved "may browse"
	// that this server refuses reads as "must sign in", flagged as switched off.
	const viewingOff = $derived(saved?.anonymous_viewing_off === true);
	const visitorsDescribedBy = $derived(viewingOff ? 'visitors-off visitors-hint' : 'visitors-hint');

	function show(settings: PrivacySettings) {
		saved = settings;
		thresholdYears = settings.living_threshold_years;
		viewersSeeLiving = settings.viewers_see_living;
		anonymousAccess = settings.anonymous_access;
	}

	async function load() {
		loading = true;
		try {
			const [privacy, backup] = await Promise.all([api.getPrivacySettings(), api.getBackupSettings()]);
			show(privacy);
			backupIncludesMedia = backup.include_media;
			loadError = null;
		} catch (e) {
			const apiError = e as ApiError;
			loadError =
				apiError.status && apiError.status < 500
					? apiError.message
					: 'Failed to load the settings. Please try again.';
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		if (owner) load();
	});

	/** Start the preview and look at the tree from its home page. */
	function preview(as: PreviewAs) {
		if (changed) return;
		startPreview(as);
		goto('/');
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		saving = true;
		saveError = null;
		try {
			show(
				await api.updatePrivacySettings({
					living_threshold_years: thresholdYears,
					viewers_see_living: viewersSeeLiving,
					anonymous_access: anonymousAccess
				})
			);
			liveRegion?.announce('Privacy settings saved');
		} catch (e) {
			saveError = (e as ApiError).message || 'Could not save the settings. Try again.';
		} finally {
			saving = false;
		}
	}

	/** Give focus back to a control that lost it by being disabled while its request ran. */
	async function refocus(control: HTMLElement) {
		await tick();
		if (document.activeElement === document.body) control.focus();
	}

	/**
	 * Save the backup setting as soon as it is changed, so the download beside
	 * it always follows what the checkbox shows. A failed save puts the checkbox
	 * back to the saved value.
	 */
	async function saveBackupSetting(event: Event & { currentTarget: HTMLInputElement }) {
		const checkbox = event.currentTarget;
		savingBackupSetting = true;
		backupSettingError = null;
		try {
			backupIncludesMedia = (await api.updateBackupSettings({ include_media: checkbox.checked })).include_media;
			missingFiles.backup = 0;
			backupError = null;
			liveRegion?.announce(
				backupIncludesMedia ? 'Backups now include uploaded files' : 'Backups now leave uploaded files out'
			);
		} catch (e) {
			const apiError = e as ApiError;
			backupSettingError =
				(apiError.status && apiError.status < 500 && apiError.message) ||
				'Could not save the backup setting. Try again.';
		} finally {
			checkbox.checked = backupIncludesMedia;
			savingBackupSetting = false;
			void refocus(checkbox);
		}
	}

	/**
	 * Ask the server whether it can make a backup, then download the archive
	 * through a plain link, so the browser streams it to disk rather than
	 * holding it in memory (#1833). A refusal, such as a database that needs
	 * `myfamily rebuild` first, is shown here instead of a silently failed
	 * download (#1830). The check cannot foresee a failure while the archive
	 * is written (a full temp disk, an I/O error) or a database that changes
	 * between the two requests; those reach the link, so the browser's
	 * download list shows them, not this page.
	 *
	 * Media files missing on the server do not stop a backup, but nothing says
	 * so once it is downloading. The first press therefore only says how many
	 * the archive would lack, and the next one downloads it (ADR-020 §6).
	 *
	 * The backup offered beside Empty tree is a full one: emptying the tree
	 * deletes the uploaded files, so it carries them whatever the setting says.
	 * The other follows the setting, which another tab may have changed since
	 * this page read it; then the page says so before it downloads anything.
	 */
	async function downloadBackup(from: BackupButton, button: HTMLElement) {
		const full = from === 'empty-tree';
		downloading = true;
		backupError = null;
		try {
			if (!full) {
				const { include_media } = await api.getBackupSettings();
				if (include_media !== backupIncludesMedia) {
					backupIncludesMedia = include_media;
					missingFiles.backup = 0;
					backupError = `The backup setting was changed elsewhere: backups now ${
						include_media ? 'include uploaded files' : 'leave uploaded files out'
					}. Download again to make one.`;
					return;
				}
			}
			const missing = (await api.checkBackup(full)).missing_media_files;
			const told = missing <= missingFiles[from];
			missingFiles[from] = missing;
			if (!told) return;
		} catch (e) {
			const apiError = e as ApiError;
			// A proxy's 4xx can carry no message (an HTML body over HTTP/2), so
			// fall back to the generic text rather than showing nothing.
			backupError =
				(apiError.status && apiError.status < 500 && apiError.message) ||
				'Could not make the backup. Try again.';
			return;
		} finally {
			downloading = false;
			void refocus(button);
		}
		const a = document.createElement('a');
		a.href = api.backupUrl(full);
		// The server names the file; `download` keeps the page in place.
		a.download = '';
		a.click();
	}

	function plural(n: number, one: string, many: string): string {
		return `${n} ${n === 1 ? one : many}`;
	}

	/**
	 * Empty the tree (#1869). A failure throws, so the dialog stays open and
	 * shows it. Once emptied, the research branch and the home person the
	 * page's stores hold are gone too, so they are checked again.
	 */
	async function emptyTree() {
		const held = await api.emptyTree(EMPTY_TREE_PHRASE);
		emptied = held;
		missingFiles = { backup: 0, 'empty-tree': 0 };
		liveRegion?.announce(
			`Tree emptied: ${plural(held.persons, 'person', 'people')}, ${plural(held.families, 'family', 'families')} and ${plural(held.sources, 'source', 'sources')} removed`
		);
		resetHomePerson();
		void loadHomePerson();
		void revalidateActiveBranch();
	}
</script>

{#snippet missingNotice(missing: number)}
	{#if missing > 0}
		<p class="missing-files" role="alert">
			{plural(missing, 'media file is', 'media files are')} missing from the server, so a backup would not hold
			{missing === 1 ? 'it' : 'them'}. Put {missing === 1 ? 'it' : 'them'} back in the server's media directory
			first, or download the backup as it is.
		</p>
	{/if}
{/snippet}

<svelte:head>
	<title>Settings | My Family</title>
</svelte:head>

<LiveRegion bind:this={liveRegion} />

<div class="settings-page">
	<PageHeader
		title="Settings"
		description="Who counts as living, what viewers may see of them, whether visitors may look, backups, and emptying the tree."
	/>

	{#if !owner}
		<RoleNotice action="Changing the tree's settings" required="owner" />
	{:else if loading}
		<LoadingState label="Loading settings..." />
	{:else if loadError}
		<ErrorState message={loadError} onRetry={load} />
	{:else}
		<section class="panel" aria-labelledby="privacy-heading">
			<h2 id="privacy-heading">Privacy</h2>
			<form class="panel-form" onsubmit={save}>
				<div class="field">
					<Label for="living-threshold">Living threshold (years)</Label>
					<Input
						id="living-threshold"
						type="number"
						inputmode="numeric"
						required
						min={MIN_YEARS}
						max={MAX_YEARS}
						step={1}
						class="threshold-input"
						bind:value={thresholdYears}
						aria-describedby="living-threshold-hint"
					/>
					<p id="living-threshold-hint" class="hint">
						A person with no recorded death, burial or cremation counts as living unless they were born
						(or christened or baptized) more than this many years ago. Between {MIN_YEARS} and {MAX_YEARS}.
						An editor can override it for one person.
					</p>
				</div>
				<div class="field">
					<label class="check">
						<input type="checkbox" bind:checked={viewersSeeLiving} aria-describedby="viewers-see-living-hint" />
						Viewers see living people
					</label>
					<p id="viewers-see-living-hint" class="hint">
						When off, viewers see a living person as "Living", with no dates, places or other details, as
						visitors do. Editors and the owner always see everyone.
					</p>
				</div>
				<fieldset class="field visitors" aria-describedby={visitorsDescribedBy}>
					<legend>Visitors who are not signed in</legend>
					{#if viewingOff}
						<p id="visitors-off" class="hint visitors-off">
							Anonymous viewing is switched off on this server. The saved setting lets visitors browse, but
							this server refuses them, so everyone must sign in.
							{#if anonymousAccess === 'none'}
								Saving these settings stores "Must sign in".
							{:else}
								This server refuses to save "May browse the tree as viewers"; choose "Must sign in" to save.
							{/if}
						</p>
					{/if}
					<label class="check">
						<input type="radio" name="anonymous-access" value="none" bind:group={anonymousAccess} />
						Must sign in to see anything
					</label>
					<label class="check">
						<input type="radio" name="anonymous-access" value="viewer" bind:group={anonymousAccess} />
						May browse the tree as viewers
					</label>
					<div id="visitors-hint" class="hint">
						<p>
							Visitors will see people who have died, with their names, dates, places, families and sources, and
							the charts, map and search.
						</p>
						<p>
							Visitors will not see living people (each shows as "Living", with no name or details), records
							marked private, who made each change, or submitters' contact details. They cannot change, export or
							import anything.
						</p>
						<p>
							<a href="#preview">Preview the tree as a visitor</a> to see exactly what they will see. The
							preview uses the saved settings, so preview first, then let visitors in.
						</p>
					</div>
				</fieldset>
				{#if saveError}
					<ActionError message={saveError} />
				{/if}
				<div>
					<Button type="submit" disabled={saving || !changed}>
						{saving ? 'Saving...' : 'Save settings'}
					</Button>
				</div>
			</form>
		</section>
		<section id="preview" class="panel" aria-labelledby="preview-heading">
			<h2 id="preview-heading">Preview</h2>
			<p id="preview-hint" class="hint preview-intro">
				See the tree exactly as the server shows it to someone else, under the saved settings: the pages show
				only what they may see, and the changes they may not make are gone. A banner at the top ends the
				preview. You can preview visitors before letting them in.
			</p>
			{#if changed}
				<p id="preview-unsaved" class="hint preview-unsaved">
					You have unsaved changes. The preview shows the saved settings and leaving would lose your changes,
					so save them or set them back to their saved values first.
					{#if accessChanged}
						To preview visitors before letting them in, set "Visitors who are not signed in" back first.
					{/if}
				</p>
			{/if}
			<div class="preview-actions">
				<Button
					variant="outline"
					disabled={changed}
					aria-describedby={previewDescribedBy}
					onclick={() => preview('visitor')}
				>
					Preview as a visitor
				</Button>
				<Button
					variant="outline"
					disabled={changed}
					aria-describedby={previewDescribedBy}
					onclick={() => preview('viewer')}
				>
					Preview as a viewer
				</Button>
			</div>
		</section>
		<section class="panel" aria-labelledby="backup-heading">
			<h2 id="backup-heading">Backup</h2>
			<p id="backup-hint" class="hint backup-intro">
				One file with the whole instance: every person{backupIncludesMedia ? ', source and uploaded file' : ' and source'}, the
				history of every change, the accounts and the settings. It is not encrypted and holds living people, private records and every account's
				password hash, so keep it as safe as the database.
				<code>myfamily verify-backup</code> checks that a saved file is intact.
			</p>
			<div class="field backup-setting">
				<label class="check">
					<input
						type="checkbox"
						checked={backupIncludesMedia}
						disabled={savingBackupSetting || downloading}
						onchange={saveBackupSetting}
						aria-describedby="backup-media-hint"
					/>
					Include uploaded files in backups
				</label>
				<p id="backup-media-hint" class="hint">
					Applies here and to <code>myfamily backup</code>, and is saved at once. When off, backups are smaller but lack
					the uploads the server keeps in its media directory (<code>MEDIA_DIR</code>), so that directory needs its own
					backup. Uploads stored in the database are always included; files shown from your own media folder
					(<code>MEDIA_LIBRARY_DIR</code>) never are.
				</p>
			</div>
			{#if backupSettingError}
				<div class="backup-error">
					<ActionError message={backupSettingError} />
				</div>
			{/if}
			{#if backupError}
				<div class="backup-error">
					<ActionError message={backupError} />
				</div>
			{/if}
			{@render missingNotice(missingFiles.backup)}
			<Button
				variant="outline"
				disabled={downloading || savingBackupSetting}
				aria-describedby="backup-hint"
				class="backup-action"
				onclick={(e) => downloadBackup('backup', e.currentTarget)}
			>
				{downloading ? 'Preparing backup...' : missingFiles.backup > 0 ? 'Download backup as it is' : 'Download backup'}
			</Button>
		</section>
		<section class="panel" aria-labelledby="empty-tree-heading">
			<h2 id="empty-tree-heading">Empty tree</h2>
			<p id="empty-tree-hint" class="hint empty-tree-intro">
				Removes every person, family, source, citation, note, media file, place, research branch and snapshot, and the
				history of every change, so a fresh import starts from nothing. The accounts, API tokens and these settings stay.
				It cannot be undone: download a backup first if you may want the tree back.
			</p>
			{#if emptied}
				<p class="empty-tree-done" tabindex="-1" bind:this={emptiedNotice}>
					The tree is empty. <a href="/import">Import a GEDCOM file</a> to start again.
					{#if emptied.media_files_left > 0}
						{plural(emptied.media_files_left, 'media file', 'media files')} could not be deleted from the server's media
						directory. Empty the tree again to delete {emptied.media_files_left === 1 ? 'it' : 'them'}; the server's log
						says why.
					{/if}
				</p>
			{/if}
			{#if !backupIncludesMedia}
				<p id="empty-tree-backup-hint" class="empty-tree-backup">
					The backup offered here includes the uploaded files, which emptying the tree deletes. Your other backups
					lack them while "Include uploaded files in backups" is off.
				</p>
			{/if}
			{@render missingNotice(missingFiles['empty-tree'])}
			<div class="empty-tree-actions">
				<Button
					variant="outline"
					disabled={downloading}
					aria-describedby={backupIncludesMedia ? undefined : 'empty-tree-backup-hint'}
					onclick={(e) => downloadBackup('empty-tree', e.currentTarget)}
				>
					{downloading ? 'Preparing backup...' : missingFiles['empty-tree'] > 0 ? 'Download a backup as it is' : 'Download a backup first'}
				</Button>
				<Button
					variant="destructive"
					aria-describedby="empty-tree-hint"
					bind:ref={emptyButton}
					onclick={() => (confirmingEmpty = true)}
				>
					Empty tree...
				</Button>
			</div>
		</section>
		<ConfirmDialog
			bind:open={confirmingEmpty}
			title="Empty the whole tree?"
			description="Every person, family, source, media file, research branch and snapshot is removed, with the history of every change. The accounts, API tokens and settings stay. This cannot be undone."
			confirmLabel="Empty tree"
			busyLabel="Emptying..."
			confirmPhrase={EMPTY_TREE_PHRASE}
			onconfirm={emptyTree}
			focusAfterConfirm={() => (emptiedNotice ?? emptyButton)?.focus()}
		/>
	{/if}
</div>

<style>
	.settings-page {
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

	.panel-form {
		display: flex;
		flex-direction: column;
		gap: 1rem;
		max-width: 32rem;
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 0.375rem;
	}

	.field :global(.threshold-input) {
		max-width: 8rem;
	}

	.check {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.875rem;
		font-weight: 500;
	}

	.check input {
		width: 1rem;
		height: 1rem;
	}

	.check input:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	.visitors {
		margin: 0;
		padding: 0;
		border: 0;
		min-width: 0;
	}

	.visitors legend {
		padding: 0;
		margin-bottom: 0.375rem;
		font-size: 0.875rem;
		font-weight: 500;
	}

	.preview-intro {
		max-width: 32rem;
	}

	.hint.visitors-off {
		margin-bottom: 0.5rem;
		color: var(--color-text);
	}

	.hint.preview-unsaved {
		max-width: 32rem;
		margin-top: 0.75rem;
		color: var(--color-text);
	}

	.backup-intro {
		max-width: 32rem;
	}

	.backup-setting {
		max-width: 32rem;
		margin-top: 0.75rem;
	}

	.backup-error {
		max-width: 32rem;
		margin-top: 0.75rem;
	}

	.settings-page :global(.backup-action) {
		margin-top: 0.75rem;
	}

	.empty-tree-intro {
		max-width: 32rem;
	}

	.empty-tree-backup,
	.missing-files {
		max-width: 32rem;
		margin: 0.75rem 0 0;
		font-size: 0.875rem;
	}

	.empty-tree-done {
		max-width: 32rem;
		margin: 0.75rem 0 0;
		font-size: 0.875rem;
	}

	.empty-tree-done a {
		color: var(--color-link);
		text-decoration: underline;
	}

	.empty-tree-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-top: 0.75rem;
	}

	.preview-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-top: 0.75rem;
	}

	.hint p {
		margin: 0 0 0.375rem;
	}

	.hint a {
		color: var(--color-link);
		text-decoration: underline;
	}

	.hint a:hover {
		color: var(--color-link-hover);
	}

	.hint {
		margin: 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}
</style>
