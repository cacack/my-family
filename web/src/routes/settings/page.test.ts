import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import SettingsPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';
import { auth } from '#lib/stores/access.svelte.js';

const { goto } = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => ({ goto: (href: string) => goto(href) }));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getPrivacySettings: vi.fn(),
			updatePrivacySettings: vi.fn(),
			getBackupSettings: vi.fn(),
			updateBackupSettings: vi.fn(),
			checkBackup: vi.fn(),
			backupUrl: actual.api.backupUrl,
			emptyTree: vi.fn(),
			getHomePerson: vi.fn(async () => ({}))
		}
	};
});

const api = vi.mocked(apiModule.api);

describe('Settings page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		signInAs('owner');
		api.getPrivacySettings.mockResolvedValue({ living_threshold_years: 110, viewers_see_living: true, anonymous_access: 'none' });
		api.getBackupSettings.mockResolvedValue({ include_media: true });
	});

	const threshold = () => screen.getByLabelText('Living threshold (years)') as HTMLInputElement;
	const viewers = () => screen.getByLabelText('Viewers see living people') as HTMLInputElement;
	const saveButton = () => screen.getByRole('button', { name: 'Save settings' }) as HTMLButtonElement;

	it('shows the saved settings, with nothing to save until one changes', async () => {
		render(SettingsPage);
		await waitFor(() => expect(threshold().value).toBe('110'));
		expect(viewers().checked).toBe(true);
		expect(threshold().min).toBe('50');
		expect(threshold().max).toBe('150');
		expect(saveButton().disabled).toBe(true);
	});

	it('says what viewers see when the viewers setting is off', async () => {
		render(SettingsPage);
		await waitFor(() => expect(viewers()).toBeTruthy());
		expect(viewers().getAttribute('aria-describedby')).toBe('viewers-see-living-hint');
		const hint = document.getElementById('viewers-see-living-hint')?.textContent ?? '';
		expect(hint).toMatch(/see a living person as "Living"/);
		expect(hint).not.toMatch(/not enforced/i);
	});

	it('says what visitors see, and no longer that letting them in is unavailable', async () => {
		render(SettingsPage);
		await waitFor(() => expect(viewers()).toBeTruthy());
		const hint = document.getElementById('visitors-hint')?.textContent ?? '';
		expect(hint).toMatch(/Visitors will not see living people/);
		expect(hint).not.toMatch(/not available yet/i);
	});

	it('saves changed settings and announces it', async () => {
		api.updatePrivacySettings.mockResolvedValue({ living_threshold_years: 100, viewers_see_living: false, anonymous_access: 'none' });
		render(SettingsPage);
		await waitFor(() => expect(threshold().value).toBe('110'));

		await fireEvent.input(threshold(), { target: { value: '100' } });
		await fireEvent.click(viewers());
		await fireEvent.click(saveButton());

		expect(api.updatePrivacySettings).toHaveBeenCalledWith({
			living_threshold_years: 100,
			viewers_see_living: false,
			anonymous_access: 'none'
		});
		await waitFor(() => expect(screen.getByTestId('announcer').textContent).toContain('Privacy settings saved'));
		expect(saveButton().disabled).toBe(true);
	});

	it('shows a refused save and keeps what was entered', async () => {
		api.updatePrivacySettings.mockRejectedValue({ status: 400, message: 'living threshold must be between 50 and 150 years, not 40' });
		render(SettingsPage);
		await waitFor(() => expect(threshold().value).toBe('110'));

		await fireEvent.input(threshold(), { target: { value: '120' } });
		await fireEvent.click(saveButton());

		expect(await screen.findByText(/must be between 50 and 150/)).toBeDefined();
		expect(threshold().value).toBe('120');
	});

	it('offers visitor access, saying what visitors will and will not see', async () => {
		api.updatePrivacySettings.mockResolvedValue({ living_threshold_years: 110, viewers_see_living: true, anonymous_access: 'viewer' });
		render(SettingsPage);
		const closed = (await screen.findByLabelText('Must sign in to see anything')) as HTMLInputElement;
		const open = screen.getByLabelText('May browse the tree as viewers') as HTMLInputElement;
		expect(closed.checked).toBe(true);
		const group = screen.getByRole('group', { name: 'Visitors who are not signed in' });
		const hint = document.getElementById(group.getAttribute('aria-describedby') ?? '')?.textContent ?? '';
		expect(hint).toMatch(/will see people who have died/);
		expect(hint).toMatch(/will not see living people/);

		await fireEvent.click(open);
		await fireEvent.click(saveButton());
		expect(api.updatePrivacySettings).toHaveBeenCalledWith({
			living_threshold_years: 110,
			viewers_see_living: true,
			anonymous_access: 'viewer'
		});
	});

	it('links the visitors setting to the visitor preview (#1414)', async () => {
		render(SettingsPage);
		const group = await screen.findByRole('group', { name: 'Visitors who are not signed in' });
		const hint = document.getElementById(group.getAttribute('aria-describedby') ?? '');
		const link = hint?.querySelector('a');
		expect(link?.textContent).toBe('Preview the tree as a visitor');
		// The preview ignores unsaved changes, so the link says it uses the saved settings (#1542).
		expect(link?.parentElement?.textContent).toMatch(/preview\s+uses\s+the\s+saved\s+settings/);
		const target = document.getElementById(link?.getAttribute('href')?.slice(1) ?? '');
		expect(target?.querySelector('button')?.textContent?.trim()).toBe('Preview as a visitor');
	});

	it.each(['Preview as a visitor', 'Preview as a viewer'])(
		'%s waits until unsaved changes are saved, saying why (#1542)',
		async (name) => {
			// The saved response matches the form after the click, so saving clears the change.
			api.updatePrivacySettings.mockResolvedValue({
				living_threshold_years: 110,
				viewers_see_living: true,
				anonymous_access: 'viewer'
			});
			render(SettingsPage);
			const button = (await screen.findByRole('button', { name })) as HTMLButtonElement;
			expect(button.disabled).toBe(false);
			expect(document.getElementById('preview-unsaved')).toBeNull();

			await fireEvent.click(screen.getByLabelText('May browse the tree as viewers'));
			expect(button.disabled).toBe(true);
			const reason = document.getElementById('preview-unsaved');
			expect(reason?.textContent).toMatch(/unsaved changes/);
			expect(reason?.textContent).toMatch(/saved\s+settings/);
			// The visitor choice is put back, not saved, to preview before letting visitors in.
			expect(reason?.textContent).toMatch(/before\s+letting\s+them\s+in/);
			expect(button.getAttribute('aria-describedby')?.split(' ')).toContain('preview-unsaved');
			await fireEvent.click(button);
			expect(auth.previewAs).toBeNull();
			expect(goto).not.toHaveBeenCalled();

			await fireEvent.click(saveButton());
			await waitFor(() => expect(button.disabled).toBe(false));
			expect(document.getElementById('preview-unsaved')).toBeNull();
			expect(button.getAttribute('aria-describedby')).toBe('preview-hint');
		}
	);

	it('says anonymous viewing is switched off on this server when the saved choice is inactive (#1470)', async () => {
		api.getPrivacySettings.mockResolvedValue({
			living_threshold_years: 110,
			viewers_see_living: true,
			anonymous_access: 'none',
			anonymous_viewing_off: true
		});
		render(SettingsPage);
		await waitFor(() => expect(document.getElementById('visitors-off')).not.toBeNull());
		expect(document.getElementById('visitors-off')?.textContent).toMatch(/Anonymous viewing is switched off on this server/);
		const visitors = screen.getByRole('group', { name: 'Visitors who are not signed in' });
		expect(visitors.getAttribute('aria-describedby')).toBe('visitors-off visitors-hint');
		expect((screen.getByLabelText('Must sign in to see anything') as HTMLInputElement).checked).toBe(true);
		expect(document.getElementById('visitors-off')?.textContent).toMatch(/Saving these settings stores "Must sign in"/);

		// Choosing to let visitors browse is refused while viewing is off, so
		// the notice stops promising what saving stores.
		await fireEvent.click(screen.getByLabelText('May browse the tree as viewers'));
		const notice = document.getElementById('visitors-off')?.textContent ?? '';
		expect(notice).not.toMatch(/Saving these settings stores/);
		expect(notice).toMatch(/refuses to save "May browse the tree as viewers"/);
	});

	it('says nothing about anonymous viewing being off when the server lets the saved choice stand', async () => {
		render(SettingsPage);
		await waitFor(() => expect(threshold().value).toBe('110'));
		expect(document.getElementById('visitors-off')).toBeNull();
		const visitors = screen.getByRole('group', { name: 'Visitors who are not signed in' });
		expect(visitors.getAttribute('aria-describedby')).toBe('visitors-hint');
	});

	it('only tells the owner to put the visitor choice back when that is what changed (#1542)', async () => {
		render(SettingsPage);
		await waitFor(() => expect(threshold().value).toBe('110'));

		await fireEvent.input(threshold(), { target: { value: '120' } });
		const reason = document.getElementById('preview-unsaved')?.textContent ?? '';
		expect(reason).toMatch(/unsaved changes/);
		expect(reason).not.toMatch(/letting them in/);
	});

	it('tells a non-owner the page needs the owner, and loads nothing', async () => {
		signInAs('editor');
		render(SettingsPage);
		expect(screen.getByTestId('role-notice').textContent).toContain('needs the owner role');
		expect(api.getPrivacySettings).not.toHaveBeenCalled();
		expect(screen.queryByRole('button', { name: 'Download backup' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Empty tree...' })).toBeNull();
	});

	it('empties the tree only once the owner types the confirmation, then says so (#1869)', async () => {
		api.emptyTree.mockResolvedValue({ persons: 3, families: 1, sources: 2, media_files_left: 0 });
		render(SettingsPage);
		const trigger = await screen.findByRole('button', { name: 'Empty tree...' });
		const hint = document.getElementById(trigger.getAttribute('aria-describedby') ?? '')?.textContent ?? '';
		expect(hint).toMatch(/accounts, API tokens and these settings stay/);
		expect(hint).toMatch(/download a backup first/);
		expect(screen.getByRole('button', { name: 'Download a backup first' })).toBeTruthy();

		await fireEvent.click(trigger);
		const dialog = await screen.findByRole('alertdialog');
		const confirm = within(dialog).getByRole('button', { name: 'Empty tree' }) as HTMLButtonElement;
		expect(confirm.disabled).toBe(true);
		await fireEvent.input(within(dialog).getByLabelText('Type empty tree to confirm'), { target: { value: 'empty tree' } });
		await fireEvent.click(confirm);

		expect(api.emptyTree).toHaveBeenCalledWith('empty tree');
		await waitFor(() =>
			expect(screen.getByTestId('announcer').textContent).toContain(
				'Tree emptied: 3 people, 1 family and 2 sources removed'
			)
		);
		expect(screen.getByRole('link', { name: 'Import a GEDCOM file' }).getAttribute('href')).toBe('/import');
		expect(screen.queryByText(/could not be deleted/)).toBeNull();
	});

	it('says how many media files an emptied tree left on the server (#100)', async () => {
		api.emptyTree.mockResolvedValue({ persons: 1, families: 0, sources: 0, media_files_left: 2 });
		render(SettingsPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Empty tree...' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.input(within(dialog).getByLabelText('Type empty tree to confirm'), { target: { value: 'empty tree' } });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Empty tree' }));
		expect((await screen.findByText(/could not be deleted/)).textContent).toMatch(/2 media files could not be deleted/);
	});

	it('keeps the dialog open with the reason when the tree cannot be emptied (#1869)', async () => {
		api.emptyTree.mockRejectedValue({ status: 409, message: 'Another change, such as an import, is still running.' });
		render(SettingsPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Empty tree...' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.input(within(dialog).getByLabelText('Type empty tree to confirm'), { target: { value: 'empty tree' } });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Empty tree' }));

		await waitFor(() => expect(within(dialog).getByRole('alert').textContent).toContain('still running'));
		expect(screen.queryByRole('link', { name: 'Import a GEDCOM file' })).toBeNull();
	});

	it('offers the owner a backup download, saying what it holds (#15)', async () => {
		render(SettingsPage);
		const button = await screen.findByRole('button', { name: 'Download backup' });
		const hint = document.getElementById(button.getAttribute('aria-describedby') ?? '')?.textContent ?? '';
		expect(hint).toMatch(/not encrypted/);
		expect(hint).toMatch(/password hash/);
		expect(hint).toMatch(/myfamily verify-backup/);
		// Not every media file: those in the owner's own folder are not in it (#2247).
		expect(hint).toMatch(/source and uploaded file/);
	});

	it('checks the backup, then streams the archive through a link without fetching it (#1833)', async () => {
		api.checkBackup.mockResolvedValue({ missing_media_files: 0 });
		const fetchSpy = vi.spyOn(globalThis, 'fetch');
		const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
			expect(api.checkBackup).toHaveBeenCalledOnce();
			expect(this.getAttribute('href')).toBe('/api/v1/backup');
			expect(this.hasAttribute('download')).toBe(true);
		});
		try {
			render(SettingsPage);
			await fireEvent.click(await screen.findByRole('button', { name: 'Download backup' }));
			await waitFor(() => expect(click).toHaveBeenCalledOnce());
			expect(fetchSpy).not.toHaveBeenCalled();
			expect(screen.queryByRole('alert')).toBeNull();
		} finally {
			click.mockRestore();
			fetchSpy.mockRestore();
		}
	});

	it('says how many media files a backup would lack before downloading it (#100)', async () => {
		api.checkBackup.mockResolvedValue({ missing_media_files: 2 });
		const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
		try {
			render(SettingsPage);
			await fireEvent.click(await screen.findByRole('button', { name: 'Download backup' }));
			expect((await screen.findByRole('alert')).textContent).toMatch(/2 media files are missing from the server/);
			expect(click).not.toHaveBeenCalled();

			// More went missing since: say so first, too.
			api.checkBackup.mockResolvedValue({ missing_media_files: 3 });
			await fireEvent.click(screen.getByRole('button', { name: 'Download backup as it is' }));
			await waitFor(() => expect(screen.getByRole('alert').textContent).toMatch(/3 media files are missing/));
			expect(click).not.toHaveBeenCalled();

			await fireEvent.click(await screen.findByRole('button', { name: 'Download backup as it is' }));
			await waitFor(() => expect(click).toHaveBeenCalledOnce());
		} finally {
			click.mockRestore();
		}
	});

	const includeUploads = () => screen.findByLabelText('Include uploaded files in backups') as Promise<HTMLInputElement>;

	it('turns uploaded files in backups off and on, saying what off means (#2249)', async () => {
		render(SettingsPage);
		const checkbox = await includeUploads();
		expect(checkbox.checked).toBe(true);
		const hint = document.getElementById(checkbox.getAttribute('aria-describedby') ?? '')?.textContent ?? '';
		expect(hint).toMatch(/MEDIA_DIR\), so that directory needs its own\s+backup/);
		expect(hint).toMatch(/MEDIA_LIBRARY_DIR\) never are/);
		expect(screen.queryByText(/other backups\s+lack them/)).toBeNull();

		api.updateBackupSettings.mockResolvedValue({ include_media: false });
		await fireEvent.click(checkbox);
		expect(api.updateBackupSettings).toHaveBeenCalledWith({ include_media: false });
		await waitFor(() => expect(screen.getByTestId('announcer').textContent).toContain('leave uploaded files out'));
		expect(checkbox.checked).toBe(false);
		expect(screen.getByText(/other backups\s+lack them/)).toBeTruthy();
		expect(document.getElementById('backup-hint')?.textContent).not.toMatch(/uploaded file/);

		api.updateBackupSettings.mockResolvedValue({ include_media: true });
		await fireEvent.click(checkbox);
		await waitFor(() => expect(screen.queryByText(/other backups\s+lack them/)).toBeNull());
		expect(checkbox.checked).toBe(true);
	});

	it('puts the checkbox back when the backup setting is not saved (#2249)', async () => {
		api.updateBackupSettings.mockRejectedValue({ status: 409, message: 'An import is storing its records.' });
		render(SettingsPage);
		const checkbox = await includeUploads();
		await fireEvent.click(checkbox);
		expect((await screen.findByRole('alert')).textContent).toContain('An import is storing its records.');
		expect(checkbox.checked).toBe(true);
		expect(checkbox.disabled).toBe(false);
		expect(screen.queryByText(/other backups\s+lack them/)).toBeNull();
	});

	it('always includes uploads in the backup beside Empty tree, telling each button apart (#2249)', async () => {
		api.getBackupSettings.mockResolvedValue({ include_media: false });
		// Only the full backup reads the media directory, so only it lacks files.
		api.checkBackup.mockImplementation(async (full) => ({ missing_media_files: full ? 2 : 0 }));
		const hrefs: (string | null)[] = [];
		const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
			hrefs.push(this.getAttribute('href'));
		});
		try {
			render(SettingsPage);
			const beside = await screen.findByRole('button', { name: 'Download a backup first' });
			expect(document.getElementById(beside.getAttribute('aria-describedby') ?? '')?.textContent).toMatch(
				/includes the uploaded files/
			);
			await fireEvent.click(beside);
			expect((await screen.findByRole('alert')).textContent).toMatch(/2 media files are missing/);
			await fireEvent.click(screen.getByRole('button', { name: 'Download backup' }));
			await waitFor(() => expect(hrefs).toEqual(['/api/v1/backup']));
			await fireEvent.click(await screen.findByRole('button', { name: 'Download a backup as it is' }));
			await waitFor(() => expect(hrefs).toEqual(['/api/v1/backup', '/api/v1/backup?full=true']));
		} finally {
			click.mockRestore();
		}
	});

	it('says the backup setting changed elsewhere before downloading by it (#2249)', async () => {
		api.checkBackup.mockResolvedValue({ missing_media_files: 0 });
		const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
		try {
			render(SettingsPage);
			const checkbox = await includeUploads();
			api.getBackupSettings.mockResolvedValue({ include_media: false });
			await fireEvent.click(screen.getByRole('button', { name: 'Download backup' }));
			expect((await screen.findByRole('alert')).textContent).toMatch(/backups now leave uploaded files out/);
			expect(checkbox.checked).toBe(false);
			expect(click).not.toHaveBeenCalled();
			await fireEvent.click(screen.getByRole('button', { name: 'Download backup' }));
			await waitFor(() => expect(click).toHaveBeenCalledOnce());
			expect(screen.queryByRole('alert')).toBeNull();
		} finally {
			click.mockRestore();
		}
	});

	it('keeps the backup setting as it is while a backup is checked (#2249)', async () => {
		let answer: (check: { missing_media_files: number }) => void = () => {};
		api.checkBackup.mockReturnValue(new Promise((resolve) => (answer = resolve)));
		render(SettingsPage);
		const checkbox = await includeUploads();
		await fireEvent.click(screen.getByRole('button', { name: 'Download backup' }));
		expect(checkbox.disabled).toBe(true);
		await waitFor(() => expect(api.checkBackup).toHaveBeenCalled());
		answer({ missing_media_files: 1 });
		await waitFor(() => expect(checkbox.disabled).toBe(false));
	});

	it('shows why a backup was refused instead of a failed download (#1830)', async () => {
		const reason = 'This database holds coordinates ... Stop every server and run "myfamily rebuild", which records them, then back up again.';
		api.checkBackup.mockRejectedValue({ status: 409, code: 'backup_needs_rebuild', message: reason });
		const click = vi.spyOn(HTMLAnchorElement.prototype, 'click');
		try {
			render(SettingsPage);
			const button = (await screen.findByRole('button', { name: 'Download backup' })) as HTMLButtonElement;
			await fireEvent.click(button);
			expect((await screen.findByRole('alert')).textContent).toContain('myfamily rebuild');
			expect(button.disabled).toBe(false);
			expect(click).not.toHaveBeenCalled();
		} finally {
			click.mockRestore();
		}
	});

	it('says a failed backup can be tried again, without the server error (#1830)', async () => {
		api.checkBackup.mockRejectedValue({ status: 500, code: 'INTERNAL_ERROR', message: 'An internal error occurred' });
		render(SettingsPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Download backup' }));
		expect((await screen.findByRole('alert')).textContent).toContain('Could not make the backup. Try again.');
	});

	it('still says something when a refusal carries no message (#1830)', async () => {
		api.checkBackup.mockRejectedValue({ status: 413, code: 'UNKNOWN_ERROR', message: '' });
		render(SettingsPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Download backup' }));
		expect((await screen.findByRole('alert')).textContent).toContain('Could not make the backup. Try again.');
	});

	it.each([
		['Preview as a visitor', 'visitor'],
		['Preview as a viewer', 'viewer']
	] as const)('%s starts the preview and opens the home page (#1413)', async (name, as) => {
		render(SettingsPage);
		const button = await screen.findByRole('button', { name });
		await fireEvent.click(button);
		expect(auth.previewAs).toBe(as);
		expect(document.cookie).toContain(`myfamily_preview=${as}`);
		expect(goto).toHaveBeenCalledWith('/');
		document.cookie = 'myfamily_preview=; Path=/; Max-Age=0';
	});
});
