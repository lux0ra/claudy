<script lang="ts">
  import { onMount } from 'svelte';
  import { smoothSlide } from '../../lib/content-motion';
  import { Check, Copy, Download, KeyRound, Plus, Trash2 } from 'lucide-svelte';
  import { api, type APIToken } from '../../lib/api';
  import { copyToClipboard } from '../../lib/utils';
  import { formatDate, t, translateError } from '../../lib/i18n/index.svelte';

  let {
    currentUser = null,
    onToast,
  }: {
    currentUser?: { username: string } | null;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
  } = $props();

  let tokens = $state<APIToken[]>([]);
  let tokenName = $state('');
  let tokenScopes = $state('upload');
  let tokenExpireDays = $state('0');
  let newSecret = $state('');
  let copiedSecret = $state(false);
  let copiedEndpoint = $state(false);
  let copiedWebDAV = $state(false);
  let webdavEnabled = $state<boolean | null>(null);

  async function load() {
    try {
      const [tRes, pol] = await Promise.all([
        api.listTokens(),
        api.getUploadPolicy().catch(() => null),
      ]);
      tokens = tRes.tokens;
      if (pol) webdavEnabled = !!pol.webdav_enabled;
    } catch (e) {
      onToast(translateError(e), 'err');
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
        scopes: tokenScopes,
        expire_days: days > 0 ? days : undefined,
      });
      newSecret = res.secret;
      tokenName = '';
      tokens = [res.token, ...tokens];
      onToast(t('tokens.created'));
    } catch (err) {
      onToast(translateError(err), 'err');
    }
  }

  async function revokeToken(id: string) {
    try {
      await api.revokeToken(id);
      tokens = tokens.map((t) => (t.id === id ? { ...t, revoked: true } : t));
      onToast(t('tokens.revoked'));
    } catch (err) {
      onToast(translateError(err), 'err');
    }
  }

  async function copySecret() {
    if (!newSecret) return;
    const ok = await copyToClipboard(newSecret);
    if (ok) {
      copiedSecret = true;
      setTimeout(() => (copiedSecret = false), 1500);
    } else {
      onToast(t('common.clipboardUnavailable'), 'err');
    }
  }

  async function copyEndpoint() {
    const ok = await copyToClipboard(`${window.location.origin}/api/upload`);
    if (ok) {
      copiedEndpoint = true;
      setTimeout(() => (copiedEndpoint = false), 1500);
    } else {
      onToast(t('common.clipboardUnavailable'), 'err');
    }
  }

  async function copyWebDAVUrl() {
    const ok = await copyToClipboard(`${window.location.origin}/dav/`);
    if (ok) {
      copiedWebDAV = true;
      setTimeout(() => (copiedWebDAV = false), 1500);
    } else {
      onToast(t('common.clipboardUnavailable'), 'err');
    }
  }

  function activeTokenPlaceholder(): string {
    return newSecret || '<YOUR_UPLOAD_TOKEN>';
  }

  function downloadShareX() {
    const origin = window.location.origin;
    const host = window.location.host;
    const cfg = {
      Version: '16.1.0',
      Name: `Claudy (${host})`,
      DestinationType: 'ImageUploader, TextUploader, FileUploader',
      RequestMethod: 'POST',
      RequestURL: `${origin}/api/upload`,
      Headers: { 'X-Upload-Token': activeTokenPlaceholder() },
      Body: 'MultipartFormData',
      FileFormName: 'file',
      URL: '{json:url}',
    };
    const blob = new Blob([JSON.stringify(cfg, null, 2)], { type: 'application/json' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = `claudy-${host.replace(/[^a-z0-9.-]/gi, '_')}.sxcu`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    onToast(t('tokens.presetDownloaded'));
  }

  async function copyMacShotConfig() {
    const text = [
      `Endpoint: ${window.location.origin}/api/upload`,
      'Method: POST (multipart/form-data)',
      `Header: X-Upload-Token: ${activeTokenPlaceholder()}`,
      'File field: file',
      'URL path: url',
    ].join('\n');
    const ok = await copyToClipboard(text);
    onToast(ok ? t('tokens.presetCopied') : t('common.clipboardUnavailable'), ok ? 'ok' : 'err');
  }

  async function copyIOSShortcut() {
    const text = [
      'iOS / macOS Shortcut — Upload to Claudy:',
      '1. Receive Files / Images from Share Sheet',
      `2. Get Contents of URL: ${window.location.origin}/api/upload`,
      '   Method: POST · Request Body: Form',
      `   Header: X-Upload-Token = ${activeTokenPlaceholder()}`,
      '   Form field: file = Shortcut Input (File)',
      '3. Get Dictionary Value for "url" -> Copy to Clipboard',
    ].join('\n');
    const ok = await copyToClipboard(text);
    onToast(ok ? t('tokens.presetCopied') : t('common.clipboardUnavailable'), ok ? 'ok' : 'err');
  }
</script>

<div class="space-y-5">
  <section class="surface-panel p-5 space-y-4">
    <div class="space-y-1">
      <div class="flex items-center gap-2 section-title">
        <KeyRound class="h-4 w-4 text-muted-foreground" />
        <span>{t('tokens.title')}</span>
      </div>
      <p class="text-[11px] text-muted-foreground">
        {t('tokens.desc', { username: currentUser?.username || 'admin' })}
      </p>
    </div>

    <form onsubmit={createToken} class="flex flex-wrap items-center gap-2">
      <input
        type="text"
        bind:value={tokenName}
        placeholder={t('tokens.namePlaceholder')}
        required
        class="h-8 flex-1 min-w-[180px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
      />
      <select bind:value={tokenScopes} class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground">
        <option value="upload">{t('tokens.scopeUpload')}</option>
        <option value="upload,webdav">{t('tokens.scopeUploadWebdav')}</option>
      </select>
      <select bind:value={tokenExpireDays} class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground">
        <option value="0">{t('time.neverExpires')}</option>
        <option value="30">{t('time.days30')}</option>
        <option value="90">{t('time.days90')}</option>
        <option value="365">{t('time.year1')}</option>
      </select>
      <button type="submit" class="inline-flex h-8 items-center gap-1 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 cursor-pointer">
        <Plus class="h-3.5 w-3.5" /> {t('tokens.create')}
      </button>
    </form>

    {#if newSecret}
      <div transition:smoothSlide={{ duration: 230 }} class="rounded-md border border-foreground/30 bg-muted/40 p-3 space-y-2 text-xs">
        <div class="flex items-center justify-between gap-2">
          <span class="font-medium">{t('tokens.copyNow')}</span>
          <button type="button" onclick={() => (newSecret = '')} class="text-muted-foreground hover:text-foreground cursor-pointer">{t('common.dismiss')}</button>
        </div>
        <div class="flex items-center gap-2">
          <code class="flex-1 select-all break-all rounded bg-background px-2 py-1.5 font-mono text-[11px] border border-border">{newSecret}</code>
          <button type="button" onclick={copySecret} class="inline-flex h-8 shrink-0 items-center gap-1 rounded-md border border-border bg-card px-2.5 hover:bg-accent cursor-pointer">
            {#if copiedSecret}<Check class="h-3.5 w-3.5 text-emerald-500 claudy-icon-pop" /> {t('common.copied')}{:else}<Copy class="h-3.5 w-3.5" /> {t('common.copy')}{/if}
          </button>
        </div>
      </div>
    {/if}

    <div class="divide-y divide-border rounded-md border border-border inset-surface">
      {#if tokens.length === 0}
        <p class="p-3 text-xs text-muted-foreground">{t('tokens.empty')}</p>
      {:else}
        {#each tokens as tok (tok.id)}
          <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span class="font-medium break-all">{tok.name}</span>
                <code class="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{tok.prefix}...</code>
                {#if tok.scopes && tok.scopes.includes('webdav')}
                  <span class="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-foreground">{'WebDAV'}</span>
                {/if}
                {#if tok.revoked}
                  <span class="shrink-0 rounded bg-destructive/10 px-1.5 py-0.5 text-[10px] text-destructive">{t('common.revoked')}</span>
                {/if}
              </div>
              <p class="text-[11px] text-muted-foreground">
                {t('tokens.createdAt', { date: formatDate(tok.created_at) })}
                {#if tok.expires_at} &middot; {t('tokens.expiresAt', { date: formatDate(tok.expires_at) })}{:else} &middot; {t('time.neverExpires')}{/if}
                {#if tok.last_used_at} &middot; {t('tokens.lastUsedAt', { date: formatDate(tok.last_used_at) })}{/if}
              </p>
            </div>
            {#if !tok.revoked}
              <button
                type="button"
                onclick={() => revokeToken(tok.id)}
                class="inline-flex h-7 items-center gap-1 rounded border border-border px-2 text-[11px] text-destructive hover:bg-destructive/10 cursor-pointer"
              >
                <Trash2 class="h-3 w-3" /> {t('common.revoke')}
              </button>
            {/if}
          </div>
        {/each}
      {/if}
    </div>
  </section>

  <!-- Quick Upload Endpoint & Integration Instructions -->
  <section class="surface-panel p-5 space-y-3.5 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="section-title">{t('tokens.endpointTitle')}</h2>
      <button
        type="button"
        onclick={copyEndpoint}
        class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-background px-2 text-[11px] hover:bg-accent cursor-pointer"
      >
        {#if copiedEndpoint}<Check class="h-3 w-3 text-emerald-500 claudy-icon-pop" /> {t('common.copiedUrl')}{:else}<Copy class="h-3 w-3 text-muted-foreground" /> {t('common.copyUrl')}{/if}
      </button>
    </div>
    <div class="rounded-md border border-border bg-background px-3 py-2 font-mono inset-surface text-[11px] break-all text-foreground">
      {window.location.origin}/api/upload
    </div>
    <div class="grid gap-2 sm:grid-cols-2 text-[11px] text-muted-foreground">
      <div class="rounded-md border border-border/60 bg-background/50 p-2.5 inset-surface space-y-1">
        <div class="font-medium text-foreground">MacShot / ShareX</div>
        <p>{t('tokens.methodLabel')} <code class="font-mono text-foreground">POST</code> &middot; {t('tokens.headerLabel')} <code class="font-mono text-foreground">X-Upload-Token</code> &middot; {t('tokens.fileFieldLabel')} <code class="font-mono text-foreground">file</code> &middot; {t('tokens.urlTemplateLabel')} <code class="font-mono text-foreground">{'{json:url}'}</code></p>
      </div>
      <div class="rounded-md border border-border/60 bg-background/50 p-2.5 inset-surface space-y-1">
        <div class="font-medium text-foreground">OBS / CLI (curl)</div>
        <code class="block break-all font-mono text-[10px] text-foreground">curl -H "X-Upload-Token: &lt;token&gt;" -F "file=@shot.png" {window.location.origin}/api/upload</code>
      </div>
    </div>

    <div class="space-y-1.5 pt-1">
      <div class="text-[11px] font-medium text-muted-foreground">{t('tokens.presetsTitle')}</div>
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          onclick={downloadShareX}
          class="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent cursor-pointer"
        >
          <Download class="h-3 w-3 text-muted-foreground" />
          <span>{t('tokens.downloadShareX')}</span>
        </button>
        <button
          type="button"
          onclick={copyMacShotConfig}
          class="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent cursor-pointer"
        >
          <Copy class="h-3 w-3 text-muted-foreground" />
          <span>{t('tokens.copyMacShot')}</span>
        </button>
        <button
          type="button"
          onclick={copyIOSShortcut}
          class="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent cursor-pointer"
        >
          <Copy class="h-3 w-3 text-muted-foreground" />
          <span>{t('tokens.copyShortcut')}</span>
        </button>
      </div>
    </div>
  </section>

  <!-- WebDAV Network Drive -->
  <section class="surface-panel p-5 space-y-3 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="space-y-0.5">
        <div class="flex items-center gap-2">
          <h2 class="section-title">{t('tokens.webdavTitle')}</h2>
          {#if webdavEnabled !== null}
            <span class={`rounded px-1.5 py-0.5 text-[10px] font-medium ${webdavEnabled ? 'bg-foreground text-background' : 'bg-muted text-muted-foreground'}`}>
              {webdavEnabled ? t('common.enabled') : t('tokens.webdavDisabledHint')}
            </span>
          {/if}
        </div>
        <p class="text-[11px] text-muted-foreground">{t('tokens.webdavDesc')}</p>
      </div>
      <button
        type="button"
        onclick={copyWebDAVUrl}
        class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-background px-2 text-[11px] hover:bg-accent cursor-pointer"
      >
        {#if copiedWebDAV}<Check class="h-3 w-3 text-emerald-500 claudy-icon-pop" /> {t('common.copiedUrl')}{:else}<Copy class="h-3 w-3 text-muted-foreground" /> {t('common.copyUrl')}{/if}
      </button>
    </div>
    <div class="rounded-md border border-border bg-background px-3 py-2 font-mono inset-surface text-[11px] break-all text-foreground">
      {window.location.origin}/dav/
    </div>
    <p class="text-[11px] text-muted-foreground">
      {t('tokens.webdavAuthHint', { username: currentUser?.username || 'admin' })}
    </p>
  </section>
</div>
