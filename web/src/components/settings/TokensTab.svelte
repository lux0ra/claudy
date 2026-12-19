<script lang="ts">
  import { onMount } from 'svelte';
  import { Check, Copy, KeyRound, Plus, Trash2 } from 'lucide-svelte';
  import { api, type APIToken } from '../../lib/api';
  import { copyToClipboard, formatDate } from '../../lib/utils';

  let { onToast }: { onToast: (msg: string, kind?: 'ok' | 'err') => void } = $props();

  let tokens = $state<APIToken[]>([]);
  let tokenName = $state('');
  let tokenExpireDays = $state('0');
  let newSecret = $state('');
  let copiedSecret = $state(false);
  let copiedEndpoint = $state(false);

  async function load() {
    try {
      const tRes = await api.listTokens();
      tokens = tRes.tokens;
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load API tokens', 'err');
    }
  }

  onMount(load);

  async function createToken(e: SubmitEvent) {
    e.preventDefault();
    if (!tokenName.trim()) return;
    try {
      const days = Number(tokenExpireDays);
      const res = await api.createToken({
        name: tokenName.trim(),
        scopes: 'upload',
        expire_days: days > 0 ? days : undefined,
      });
      newSecret = res.secret;
      tokenName = '';
      tokens = [res.token, ...tokens];
      onToast('API token created');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed creating token', 'err');
    }
  }

  async function revokeToken(id: string) {
    try {
      await api.revokeToken(id);
      tokens = tokens.map((t) => (t.id === id ? { ...t, revoked: true } : t));
      onToast('Token revoked');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed revoking token', 'err');
    }
  }

  async function copySecret() {
    if (!newSecret) return;
    const ok = await copyToClipboard(newSecret);
    if (ok) {
      copiedSecret = true;
      setTimeout(() => (copiedSecret = false), 1500);
    } else {
      onToast('Clipboard unavailable — copy the token manually', 'err');
    }
  }

  async function copyEndpoint() {
    const ok = await copyToClipboard(`${window.location.origin}/api/upload`);
    if (ok) {
      copiedEndpoint = true;
      setTimeout(() => (copiedEndpoint = false), 1500);
    } else {
      onToast('Clipboard unavailable — copy the URL manually', 'err');
    }
  }
</script>

<div class="space-y-4">
  <section class="rounded-lg border border-border bg-card p-4 space-y-4">
    <div class="flex items-center gap-2 text-xs font-medium">
      <KeyRound class="h-4 w-4 text-muted-foreground" />
      <span>API Upload Tokens (MacShot, OBS, CLI)</span>
    </div>

    <form onsubmit={createToken} class="flex flex-wrap items-center gap-2">
      <input
        type="text"
        bind:value={tokenName}
        placeholder="Token name (e.g. MacShot, OBS macOS)"
        required
        class="h-8 flex-1 min-w-[180px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
      />
      <select bind:value={tokenExpireDays} class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground">
        <option value="0">Never expires</option>
        <option value="30">30 days</option>
        <option value="90">90 days</option>
        <option value="365">1 year</option>
      </select>
      <button type="submit" class="inline-flex h-8 items-center gap-1 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 cursor-pointer">
        <Plus class="h-3.5 w-3.5" /> Create Token
      </button>
    </form>

    {#if newSecret}
      <div class="rounded-md border border-foreground/30 bg-muted/40 p-3 space-y-2 text-xs">
        <div class="flex items-center justify-between gap-2">
          <span class="font-medium">Copy your new token now — it will not be shown again:</span>
          <button type="button" onclick={() => (newSecret = '')} class="text-muted-foreground hover:text-foreground cursor-pointer">Dismiss</button>
        </div>
        <div class="flex items-center gap-2">
          <code class="flex-1 select-all break-all rounded bg-background px-2 py-1.5 font-mono text-[11px] border border-border">{newSecret}</code>
          <button type="button" onclick={copySecret} class="inline-flex h-8 shrink-0 items-center gap-1 rounded-md border border-border bg-card px-2.5 hover:bg-accent cursor-pointer">
            {#if copiedSecret}<Check class="h-3.5 w-3.5 text-emerald-500" /> Copied{:else}<Copy class="h-3.5 w-3.5" /> Copy{/if}
          </button>
        </div>
      </div>
    {/if}

    <div class="divide-y divide-border rounded-md border border-border">
      {#if tokens.length === 0}
        <p class="p-3 text-xs text-muted-foreground">No scoped API tokens yet.</p>
      {:else}
        {#each tokens as t (t.id)}
          <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span class="font-medium break-all">{t.name}</span>
                <code class="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{t.prefix}...</code>
                {#if t.revoked}
                  <span class="shrink-0 rounded bg-destructive/10 px-1.5 py-0.5 text-[10px] text-destructive">Revoked</span>
                {/if}
              </div>
              <p class="text-[11px] text-muted-foreground">
                Created {formatDate(t.created_at)}
                {#if t.last_used_at} &middot; Last used {formatDate(t.last_used_at)}{/if}
              </p>
            </div>
            {#if !t.revoked}
              <button
                type="button"
                onclick={() => revokeToken(t.id)}
                class="inline-flex h-7 items-center gap-1 rounded border border-border px-2 text-[11px] text-destructive hover:bg-destructive/10 cursor-pointer"
              >
                <Trash2 class="h-3 w-3" /> Revoke
              </button>
            {/if}
          </div>
        {/each}
      {/if}
    </div>
  </section>

  <!-- Quick Upload Endpoint Info -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-2 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="font-medium">MacShot / OBS / CLI Upload Endpoint</h2>
      <button
        type="button"
        onclick={copyEndpoint}
        class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-background px-2 text-[11px] hover:bg-accent cursor-pointer"
      >
        {#if copiedEndpoint}<Check class="h-3 w-3 text-emerald-500" /> Copied URL{:else}<Copy class="h-3 w-3 text-muted-foreground" /> Copy URL{/if}
      </button>
    </div>
    <div class="rounded-md border border-border bg-background px-3 py-2 font-mono text-[11px] break-all text-foreground">
      {window.location.origin}/api/upload
    </div>
    <p class="text-[11px] text-muted-foreground leading-relaxed">
      Header: <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">X-Upload-Token</code> &middot;
      Field: <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">file</code> &middot;
      Template: <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">{'{json:url}'}</code>
    </p>
  </section>
</div>
