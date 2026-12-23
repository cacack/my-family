import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/svelte';
import AccountMenu from './AccountMenu.svelte';

const { state, signOut, showSignIn, goto } = vi.hoisted(() => ({
	state: {
		phase: 'signed-in',
		account: null as null | { id: string; username: string; display_name: string; role: string }
	},
	signOut: vi.fn(),
	showSignIn: vi.fn(),
	goto: vi.fn()
}));
vi.mock('#lib/stores/auth.svelte.js', () => ({
	auth: state,
	signOut: () => signOut(),
	showSignIn: () => showSignIn()
}));
vi.mock('$app/navigation', () => ({ goto: (href: string) => goto(href) }));

async function open() {
	const trigger = screen.getByRole('button', { name: 'Account: Ada Lovelace' });
	await fireEvent.pointerDown(trigger, { button: 0, pointerType: 'mouse' });
}

describe('AccountMenu', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		state.phase = 'signed-in';
		state.account = { id: '1', username: 'ada', display_name: 'Ada Lovelace', role: 'owner' };
	});

	it('offers a visitor a sign-in button instead of the menu', async () => {
		state.phase = 'visitor';
		state.account = null;
		render(AccountMenu);
		expect(screen.queryByRole('button', { name: /^Account/ })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
		expect(showSignIn).toHaveBeenCalledOnce();
	});

	it('links a visitor to the About page beside the sign-in button', () => {
		state.phase = 'visitor';
		state.account = null;
		render(AccountMenu);
		expect(screen.getByRole('link', { name: 'About' }).getAttribute('href')).toBe('/about');
	});

	it('names the signed-in user and signs out', async () => {
		render(AccountMenu);
		await open();
		const item = await screen.findByRole('menuitem', { name: 'Sign out' });
		expect(screen.getByText('ada')).toBeDefined();
		await fireEvent.click(item);
		expect(signOut).toHaveBeenCalledOnce();
	});

	it.each(['owner', 'editor', 'viewer'])('lists only personal items and About for an %s', async (role) => {
		state.account = { id: '1', username: 'ada', display_name: 'Ada Lovelace', role };
		render(AccountMenu);
		await open();
		const items = (await screen.findAllByRole('menuitem')).map((i) => i.textContent?.trim());
		// Settings and Users are in the main nav's Admin menu.
		expect(items).toEqual(['Account', 'About', 'Sign out']);
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Account' }));
		expect(goto).toHaveBeenCalledWith('/account');
	});

	it.each(['owner', 'editor', 'viewer'])('opens the About page for an %s', async (role) => {
		state.account = { id: '1', username: 'ada', display_name: 'Ada Lovelace', role };
		render(AccountMenu);
		await open();
		await fireEvent.click(await screen.findByRole('menuitem', { name: 'About' }));
		expect(goto).toHaveBeenCalledWith('/about');
	});

	it('offers open mode, which has no account, an About link and nothing else', () => {
		state.phase = 'open';
		state.account = null;
		render(AccountMenu);
		expect(screen.getByRole('link', { name: 'About' }).getAttribute('href')).toBe('/about');
		expect(screen.queryByRole('button')).toBeNull();
	});

	it.each(['signed-out', 'loading'])('offers nothing when %s', (phase) => {
		state.phase = phase;
		state.account = null;
		render(AccountMenu);
		expect(screen.queryByRole('link')).toBeNull();
		expect(screen.queryByRole('button')).toBeNull();
	});
});
