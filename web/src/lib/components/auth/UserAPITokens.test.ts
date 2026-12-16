import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import UserAPITokens from './UserAPITokens.svelte';
import * as apiModule from '#lib/api/client.js';
import type { APIToken, User } from '#lib/api/client.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: { listUserAPITokens: vi.fn(), revokeUserAPIToken: vi.fn() }
	};
});

const api = vi.mocked(apiModule.api);

const grace: User = {
	id: 'user-grace',
	username: 'grace',
	display_name: 'Grace',
	role: 'editor',
	disabled: false,
	created_at: '2026-01-01T00:00:00Z'
};
const used: APIToken = {
	id: 'token-used',
	name: 'Nightly backup',
	created_at: '2026-01-01T00:00:00Z',
	last_used_at: '2026-01-02T00:00:00Z'
};
const unused: APIToken = {
	id: 'token-unused',
	name: 'Import script',
	created_at: '2026-01-03T00:00:00Z'
};

function row(name: string): HTMLElement {
	return screen.getAllByTestId('user-api-token').find((r) => r.textContent?.includes(name)) as HTMLElement;
}

describe('UserAPITokens', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		api.listUserAPITokens.mockResolvedValue([unused, used]);
	});

	it("lists the user's tokens with when each was created and last used", async () => {
		render(UserAPITokens, { user: grace });
		await waitFor(() => expect(screen.getAllByTestId('user-api-token')).toHaveLength(2));
		expect(api.listUserAPITokens).toHaveBeenCalledWith(grace.id);
		expect(row('Nightly backup').textContent).toContain('Last used');
		expect(row('Import script').textContent).toContain('Never used.');
	});

	it('says when there are none', async () => {
		api.listUserAPITokens.mockResolvedValue([]);
		render(UserAPITokens, { user: grace });
		expect(await screen.findByText('No API tokens.')).toBeDefined();
	});

	it('shows a load failure', async () => {
		api.listUserAPITokens.mockRejectedValue({
			status: 500,
			message: 'Server error'
		});
		render(UserAPITokens, { user: grace });
		expect(await screen.findByText('Server error')).toBeDefined();
	});

	it('revokes a token and announces it', async () => {
		const announce = vi.fn();
		api.revokeUserAPIToken.mockResolvedValue(undefined);
		render(UserAPITokens, { user: grace, announce });
		await fireEvent.click(
			await screen.findByRole('button', {
				name: 'Revoke API token Nightly backup of Grace'
			})
		);
		expect(api.revokeUserAPIToken).toHaveBeenCalledWith(grace.id, used.id);
		await waitFor(() => expect(screen.getAllByTestId('user-api-token')).toHaveLength(1));
		expect(announce).toHaveBeenCalledWith('API token Nightly backup of Grace revoked');
	});

	it('drops a token revoked meanwhile', async () => {
		const announce = vi.fn();
		api.revokeUserAPIToken.mockRejectedValue({
			status: 404,
			message: 'Not found'
		});
		render(UserAPITokens, { user: grace, announce });
		await fireEvent.click(
			await screen.findByRole('button', {
				name: 'Revoke API token Nightly backup of Grace'
			})
		);
		await waitFor(() => expect(screen.getAllByTestId('user-api-token')).toHaveLength(1));
		expect(announce).toHaveBeenCalledWith('API token Nightly backup of Grace was already revoked');
	});

	it('keeps a token whose revoke failed and says why', async () => {
		api.revokeUserAPIToken.mockRejectedValue({
			status: 500,
			message: 'Disk full'
		});
		render(UserAPITokens, { user: grace });
		await fireEvent.click(
			await screen.findByRole('button', {
				name: 'Revoke API token Nightly backup of Grace'
			})
		);
		expect(await screen.findByText('Disk full')).toBeDefined();
		expect(screen.getAllByTestId('user-api-token')).toHaveLength(2);
	});
});
