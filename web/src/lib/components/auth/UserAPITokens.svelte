<script lang="ts">
	/**
	 * One user's API tokens, for an owner on the Users page (#1681): each
	 * token's name and when it was created and last used, never its secret,
	 * with a control to revoke it, as for a token that may have leaked.
	 */
	import ActionError from '#lib/components/ActionError.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { api, type APIToken, type ApiError, type User } from '#lib/api/client.js';

	interface Props {
		user: User;
		/** Tells screen readers that a token was revoked. */
		announce?: (message: string) => void;
	}

	let { user, announce }: Props = $props();

	let tokens: APIToken[] = $state([]);
	let loaded = $state(false);
	let loadError: string | null = $state(null);
	let busy: Record<string, boolean> = $state({});
	let rowErrors: Record<string, string> = $state({});

	async function load(userId: string) {
		try {
			tokens = await api.listUserAPITokens(userId);
			loadError = null;
		} catch (e) {
			loadError = (e as ApiError).message || 'Could not load the API tokens.';
		} finally {
			loaded = true;
		}
	}

	// Reloads for another user only, not when the page replaces the user
	// record after a role change.
	const userId = $derived(user.id);
	$effect(() => {
		load(userId);
	});

	async function revoke(token: APIToken) {
		busy[token.id] = true;
		delete rowErrors[token.id];
		try {
			await api.revokeUserAPIToken(user.id, token.id);
			announce?.(`API token ${token.name} of ${user.display_name} revoked`);
		} catch (e) {
			const apiError = e as ApiError;
			if (apiError.status !== 404) {
				rowErrors[token.id] = apiError.message || 'Could not revoke the token. Try again.';
				return;
			}
			// Revoked meanwhile, by its user or another owner: it is gone either way.
			announce?.(`API token ${token.name} of ${user.display_name} was already revoked`);
		} finally {
			busy[token.id] = false;
		}
		tokens = tokens.filter((t) => t.id !== token.id);
	}

	function when(iso: string): string {
		return new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	}
</script>

<!-- Nothing shows while the list loads: a page-level LoadingState in each
	user's row would only flicker. -->
{#if loaded}
	<div class="user-tokens">
		{#if loadError}
			<ActionError message={loadError} />
		{:else if tokens.length === 0}
			<p class="meta">No API tokens.</p>
		{:else}
			<ul class="tokens" aria-label="API tokens of {user.display_name}">
				{#each tokens as token (token.id)}
					<li class="token" data-testid="user-api-token">
						<div class="token-head">
							<div class="token-text">
								<span class="title">API token: {token.name}</span>
								<span class="meta">
									Created {when(token.created_at)}.
									{token.last_used_at ? `Last used ${when(token.last_used_at)}.` : 'Never used.'}
								</span>
							</div>
							<Button
								variant="outline"
								size="sm"
								disabled={busy[token.id]}
								onclick={() => revoke(token)}
								aria-label="Revoke API token {token.name} of {user.display_name}"
							>
								{busy[token.id] ? 'Revoking...' : 'Revoke'}
							</Button>
						</div>
						{#if rowErrors[token.id]}
							<ActionError message={rowErrors[token.id]} />
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</div>
{/if}

<style>
	.user-tokens {
		border-top: 1px solid #e2e8f0;
		padding-top: 0.75rem;
	}

	.meta {
		margin: 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
		overflow-wrap: anywhere;
	}

	.tokens {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
	}

	.token {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
	}

	.token-head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 0.75rem;
	}

	.token-text {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.title {
		font-size: 0.875rem;
		font-weight: 600;
		overflow-wrap: anywhere;
	}
</style>
