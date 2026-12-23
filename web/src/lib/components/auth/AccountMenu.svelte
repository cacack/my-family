<script lang="ts">
	/**
	 * The signed-in user's menu in the header (ADR-007): who, their account
	 * page, the About page, and sign out. A visitor gets a sign-in button in
	 * its place, with a link to the About page; open mode, which has no
	 * account, gets the link alone, as an icon. Settings and users are in the main nav's
	 * Admin menu (navigation.ts).
	 */
	import { goto } from '$app/navigation';
	import InfoIcon from '@lucide/svelte/icons/info';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { auth, showSignIn, signOut } from '#lib/stores/auth.svelte.js';

	const name = $derived(auth.account?.display_name ?? '');
</script>

{#if auth.phase === 'visitor'}
	<!-- One group, so a narrow header wraps the pair together rather than
	     splitting About from Sign in. -->
	<div class="visitor-actions">
		<a href="/about" class="text-btn" data-slot="action-link">About</a>
		<button type="button" class="text-btn" onclick={() => showSignIn()}>Sign in</button>
	</div>
{:else if auth.phase === 'open'}
	<!-- An icon, the size of the account button it stands in for: the word is
	     too wide for one row at 1280px beside an active branch's label. -->
	<a href="/about" class="account-btn" data-slot="action-link" aria-label="About" title="About">
		<InfoIcon class="size-5" aria-hidden="true" />
	</a>
{:else if auth.account}
	<DropdownMenu.Root>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}
				<button {...props} class="account-btn" aria-label="Account: {name}" title={name}>
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
						<circle cx="12" cy="8" r="4" />
						<path d="M4 21c0-4 4-6 8-6s8 2 8 6" />
					</svg>
				</button>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content class="w-56" align="end">
			<DropdownMenu.Label>
				<span class="block truncate">{name}</span>
				<span class="block truncate text-xs font-normal text-muted-foreground">{auth.account.username}</span>
			</DropdownMenu.Label>
			<DropdownMenu.Separator />
			<DropdownMenu.Item onSelect={() => goto('/account')}>Account</DropdownMenu.Item>
			<DropdownMenu.Item onSelect={() => goto('/about')}>About</DropdownMenu.Item>
			<DropdownMenu.Separator />
			<DropdownMenu.Item onSelect={() => signOut()}>Sign out</DropdownMenu.Item>
		</DropdownMenu.Content>
	</DropdownMenu.Root>
{/if}

<style>
	.account-btn {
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
	}

	.account-btn:hover {
		background: #f1f5f9;
		color: #1e293b;
	}

	.account-btn:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	:global(body.high-contrast) .account-btn {
		background: var(--color-bg);
		border-color: var(--a11y-color-border);
		color: var(--color-text);
	}

	.visitor-actions {
		display: flex;
		flex-shrink: 0;
		/* The header's own spacing, which narrows between 1024 and 1279px. */
		gap: inherit;
	}

	.text-btn {
		display: flex;
		align-items: center;
		flex-shrink: 0;
		height: 2.25rem;
		padding: 0 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		background: white;
		color: #1e293b;
		font-size: 0.875rem;
		font-weight: 500;
		white-space: nowrap;
		cursor: pointer;
	}

	.text-btn:hover {
		background: #f1f5f9;
	}

	.text-btn:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	:global(body.high-contrast) .text-btn {
		background: var(--color-bg);
		border-color: var(--a11y-color-border);
		color: var(--color-text);
	}

	.account-btn svg {
		width: 1.25rem;
		height: 1.25rem;
	}
</style>
