<script lang="ts">
  import { onMount } from 'svelte';
  import {
    ChevronRight,
    Clock,
    Download,
    File as FileIcon,
    FileArchive,
    FileCode2,
    FileText,
    FileWarning,
    Film,
    Folder,
    Lock,
    Music,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import LanguageToggle from './LanguageToggle.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import Footer from './Footer.svelte';
  import MarkdownPreview from './MarkdownPreview.svelte';
  import { api, type FileItem, type PublicShareResponse } from '../lib/api';
  import type { RenderedMarkdown } from '../lib/markdown';
  import { formatBytes, formatDate, t, tp, translateError } from '../lib/i18n/index.svelte';

  let { key }: { key: string } = $props();

  let data = $state<PublicShareResponse | null>(null);
  let loading = $state(true);
  let error = $state('');
  let password = $state('');
  let unlocking = $state(false);
  let unlockError = $state('');

  let textContent = $state('');
  let mdRendered = $state<RenderedMarkdown | null>(null);
  let previewFile = $state<FileItem | null>(null);

  async function load(folderId = '') {
    loading = true;
    error = '';
    try {
      data = await api.getPublicShare(key, folderId);
      if (data.locked) {
        document.title = `${t('share.protectedTitle')} — Claudy`;
      } else if (data.target_type === 'file' && data.file) {
        document.title = `${data.file.original_name} — Claudy`;
        const f = data.file;
        const isOneTime = (data.max_downloads ?? 0) === 1;
        const isMd = f.ext === 'md' || f.ext === 'markdown' || f.language === 'markdown';
        if (!isOneTime && (isMd || f.kind === 'text' || f.kind === 'code' || f.is_note) && data.text_url) {
          const res = await fetch(data.text_url, { credentials: 'same-origin' });
          if (res.ok) {
            textContent = await res.text();
            if (isMd) {
              const { renderMarkdown } = await import('../lib/markdown');
              mdRendered = renderMarkdown(textContent);
            }
          }
        }
      } else if (data.target_type === 'folder' && data.folder) {
        document.title = `${data.folder.name} — Claudy`;
      }
    } catch (e) {
      error = translateError(e, 'share.linkInvalid');
    } finally {
      loading = false;
    }
  }

  async function handleUnlock(e: SubmitEvent) {
    e.preventDefault();
    if (!password || unlocking) return;
    unlocking = true;
    unlockError = '';
    try {
      await api.unlockPublicShare(key, password);
      password = '';
      await load();
    } catch (err) {
      unlockError = translateError(err, 'share.incorrectPassword');
    } finally {
      unlocking = false;
    }
  }

  onMount(() => load());
</script>

<div class="min-h-screen flex flex-col bg-background text-foreground">
  <header class="sticky top-0 z-20 border-b border-border bg-background/80 backdrop-blur-md">
    <div class="mx-auto flex h-13 max-w-6xl items-center justify-between gap-3 px-4">
      <div class="flex min-w-0 items-center gap-2.5">
        <a href="/" class="flex items-center gap-2 text-sm font-semibold tracking-tight text-foreground shrink-0">
          <Logo size={18} />
          <span>Claudy</span>
        </a>
        {#if data && !data.locked}
          <span class="text-border">/</span>
          <span class="truncate text-xs text-muted-foreground font-mono">
            {data.target_type === 'file' ? data.file?.original_name : data.root_folder?.name}
          </span>
        {/if}
      </div>

      <div class="flex items-center gap-1.5 shrink-0">
        {#if data && !data.locked && data.target_type === 'file' && data.download_url && data.file}
          <a
            href={`${data.download_url}?download=1`}
            download={data.file.original_name}
            class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90"
          >
            <Download class="h-3.5 w-3.5" />
            <span>{t('common.download')}</span>
          </a>
        {/if}
        <LanguageToggle />
        <ThemeToggle />
      </div>
    </div>
  </header>

  <main class="flex-1 flex flex-col items-center p-4 sm:p-6">
    {#if loading}
      <div class="my-auto h-7 w-7 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
    {:else if error || !data}
      <div class="my-auto flex max-w-sm flex-col items-center gap-3 rounded-xl border border-border bg-card p-8 text-center">
        <FileWarning class="h-8 w-8 text-muted-foreground" />
        <h1 class="text-base font-medium">{t('share.linkUnavailable')}</h1>
        <p class="text-xs text-muted-foreground">{error || t('share.linkInvalid')}</p>
      </div>
    {:else if data.locked}
      <div class="my-auto w-full max-w-xs rounded-xl border border-border bg-card p-6 shadow-xs space-y-4">
        <div class="flex items-center gap-2.5">
          <div class="flex h-8 w-8 items-center justify-center rounded-lg border border-border bg-muted text-foreground">
            <Lock class="h-4 w-4" />
          </div>
          <div>
            <h1 class="text-sm font-semibold">{t('share.protectedLink')}</h1>
            <p class="text-xs text-muted-foreground">{t('share.enterPassword')}</p>
          </div>
        </div>
        <form onsubmit={handleUnlock} class="flex flex-col gap-3">
          <input
            type="password"
            bind:value={password}
            placeholder={t('share.passwordPlaceholder')}
            required
            class="h-9 w-full rounded-md border border-border bg-background px-3 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          {#if unlockError}
            <p class="text-xs text-destructive">{unlockError}</p>
          {/if}
          <button
            type="submit"
            disabled={unlocking}
            class="h-9 w-full rounded-md bg-foreground text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {unlocking ? t('share.checking') : t('share.unlock')}
          </button>
        </form>
      </div>
    {:else if data.target_type === 'file' && data.file}
      {@const f = data.file}
      {@const isOneTime = (data.max_downloads ?? 0) === 1}
      {@const isLimited = (data.max_downloads ?? 0) > 0}
      <div class="w-full max-w-5xl flex flex-col gap-4">
        {#if isLimited}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-8 sm:p-10 text-center">
            <div class="flex h-12 w-12 items-center justify-center rounded-xl border border-border bg-muted text-muted-foreground">
              <Download class="h-6 w-6" />
            </div>
            <div class="space-y-1">
              <h1 class="text-sm font-semibold font-mono break-all">{f.original_name}</h1>
              <p class="text-xs text-muted-foreground">
                {formatBytes(f.size)} &middot; {f.mime_type}
              </p>
              <p class="text-[11px] text-muted-foreground">
                {isOneTime
                  ? t('share.oneTimeHint')
                  : t('share.downloadsUsed', { used: data.download_count ?? 0, max: data.max_downloads ?? 0 })}
              </p>
            </div>
            <a
              href={`${data.download_url}?download=1`}
              download={f.original_name}
              class="inline-flex h-9 items-center gap-2 rounded-md bg-foreground px-4 text-xs font-medium text-background hover:opacity-90"
            >
              <Download class="h-3.5 w-3.5" />
              <span>{isOneTime ? t('share.downloadOneTime') : t('share.downloadFile')}</span>
            </a>
          </div>
        {:else if f.kind === 'image'}
          <div class="flex items-center justify-center overflow-hidden rounded-xl border border-border bg-card min-h-[240px] max-h-[76vh]">
            <img src={data.download_url} alt={f.original_name} class="max-h-[76vh] w-auto max-w-full object-contain" />
          </div>
        {:else if f.kind === 'video'}
          <div class="flex items-center justify-center overflow-hidden rounded-xl border border-border bg-background min-h-[240px] max-h-[76vh]">
            <!-- svelte-ignore a11y_media_has_caption -->
            <video src={data.download_url} controls playsinline preload="metadata" class="max-h-[76vh] w-full object-contain"></video>
          </div>
        {:else if f.kind === 'audio'}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-8">
            <p class="text-sm font-medium font-mono">{f.original_name}</p>
            <audio src={data.download_url} controls preload="metadata" class="w-full max-w-lg"></audio>
          </div>
        {:else if mdRendered}
          <div class="rounded-xl border border-border bg-card px-5 py-6 sm:px-8 sm:py-7">
            <MarkdownPreview
              html={mdRendered.html}
              codeBlocks={mdRendered.codeBlocks}
              mermaidBlocks={mdRendered.mermaidBlocks}
              mathBlocks={mdRendered.mathBlocks}
              truncated={mdRendered.truncated}
            />
          </div>
        {:else if textContent}
          <pre class="max-h-[72vh] overflow-auto rounded-xl border border-border bg-card p-4 font-mono text-xs leading-relaxed">{textContent}</pre>
        {:else}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-10 text-center">
            <FileIcon class="h-8 w-8 text-muted-foreground" />
            <div>
              <h1 class="text-sm font-semibold font-mono">{f.original_name}</h1>
              <p class="mt-1 text-xs text-muted-foreground">{formatBytes(f.size)} &middot; {f.mime_type}</p>
            </div>
            <a
              href={`${data.download_url}?download=1`}
              download={f.original_name}
              class="inline-flex h-9 items-center gap-2 rounded-md bg-foreground px-4 text-xs font-medium text-background hover:opacity-90"
            >
              <Download class="h-3.5 w-3.5" />
              <span>{t('common.download')}</span>
            </a>
          </div>
        {/if}

        <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-4 py-2.5 text-xs text-muted-foreground">
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
            <span class="font-mono text-foreground">{formatBytes(f.size)}</span>
            <span>{formatDate(f.uploaded_at)}</span>
            {#if data.expires_at}
              <span class="inline-flex items-center gap-1"><Clock class="h-3 w-3" /> {t('share.linkExpires', { date: formatDate(data.expires_at) })}</span>
            {/if}
          </div>
          {#if data.label}
            <span class="text-foreground">{data.label}</span>
          {/if}
        </div>
      </div>
    {:else if data.target_type === 'folder'}
      <div class="w-full max-w-6xl space-y-4">
        <!-- Breadcrumbs & meta -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <nav class="flex items-center gap-1 overflow-x-auto no-scrollbar whitespace-nowrap text-xs text-muted-foreground">
            {#each data.breadcrumbs || [] as bc, idx (bc.id)}
              {#if idx > 0}<ChevronRight class="h-3.5 w-3.5 shrink-0 opacity-50" />{/if}
              <button
                type="button"
                onclick={() => load(bc.id)}
                class={`shrink-0 rounded px-1.5 py-1 hover:bg-accent hover:text-foreground cursor-pointer ${
                  bc.id === data.folder?.id ? 'font-medium text-foreground' : ''
                }`}
              >
                {bc.name}
              </button>
            {/each}
          </nav>
          <div class="flex items-center gap-3 text-[11px] font-mono text-muted-foreground">
            <span>{tp('plural.file', data.total ?? 0)}</span>
            {#if data.expires_at}
              <span class="inline-flex items-center gap-1"><Clock class="h-3 w-3" /> {formatDate(data.expires_at)}</span>
            {/if}
          </div>
        </div>

        <!-- Subfolders -->
        {#if (data.folders || []).length > 0}
          <section class="grid grid-cols-1 gap-2.5 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each data.folders || [] as sf (sf.id)}
              <button
                type="button"
                onclick={() => load(sf.id)}
                class="flex items-center gap-2.5 rounded-lg border border-border bg-card px-3 py-2.5 text-left text-xs hover:border-muted-foreground/50 cursor-pointer"
              >
                <Folder class="h-4 w-4 shrink-0 text-muted-foreground" />
                <div class="min-w-0">
                  <div class="truncate font-medium text-foreground">{sf.name}</div>
                  <div class="font-mono text-[10px] text-muted-foreground">
                    {tp('plural.file', sf.file_count)}{sf.subfolder_count > 0 ? ` · ${tp('plural.folder', sf.subfolder_count)}` : ''}
                  </div>
                </div>
              </button>
            {/each}
          </section>
        {/if}

        <!-- Files -->
        {#if (data.files || []).length === 0}
          <div class="rounded-lg border border-border bg-card py-12 text-center text-xs text-muted-foreground">
            {t('share.emptyFolder')}
          </div>
        {:else}
          <section class="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each data.files || [] as f (f.id)}
              <article class="rounded-lg border border-border bg-card overflow-hidden">
                <button
                  type="button"
                  onclick={() => (previewFile = f)}
                  class="flex aspect-video w-full items-center justify-center bg-muted cursor-pointer overflow-hidden"
                >
                  {#if f.thumb_url}
                    <img src={f.thumb_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                  {:else if f.kind === 'image'}
                    <img src={f.raw_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                  {:else if f.kind === 'video'}
                    <Film class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'audio'}
                    <Music class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'code' || f.kind === 'text' || f.is_note}
                    <FileCode2 class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'archive'}
                    <FileArchive class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'pdf'}
                    <FileText class="h-7 w-7 text-muted-foreground" />
                  {:else}
                    <FileIcon class="h-7 w-7 text-muted-foreground" />
                  {/if}
                </button>
                <div class="p-3 flex items-center justify-between gap-2 text-xs">
                  <div class="min-w-0">
                    <p class="truncate font-medium text-foreground" title={f.original_name}>{f.original_name}</p>
                    <p class="font-mono text-[10px] text-muted-foreground">{formatBytes(f.size)}</p>
                  </div>
                  <a
                    href={`${f.raw_url}?download=1`}
                    download={f.original_name}
                    title={t('common.download')}
                    class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground shrink-0"
                  >
                    <Download class="h-3.5 w-3.5" />
                  </a>
                </div>
              </article>
            {/each}
          </section>
        {/if}
      </div>
    {/if}
  </main>
  <Footer />
</div>

{#if previewFile}
  <div
    role="presentation"
    onclick={() => (previewFile = null)}
    onkeydown={(e) => e.key === 'Escape' && (previewFile = null)}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-md"
  >
    <div
      role="dialog"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (previewFile = null)}
      class="w-full max-w-4xl max-h-[90dvh] flex flex-col rounded-xl border border-border bg-card overflow-hidden shadow-xl"
    >
      <div class="flex items-center justify-between gap-2 border-b border-border px-4 py-2.5 text-xs">
        <span class="truncate font-mono font-medium">{previewFile.original_name}</span>
        <div class="flex items-center gap-2 shrink-0">
          <a
            href={`${previewFile.raw_url}?download=1`}
            download={previewFile.original_name}
            class="inline-flex h-7 items-center gap-1 rounded bg-foreground px-2.5 text-[11px] font-medium text-background"
          >
            <Download class="h-3 w-3" /> {t('common.download')}
          </a>
          <button type="button" onclick={() => (previewFile = null)} class="rounded px-2 py-1 text-muted-foreground hover:bg-accent cursor-pointer">
            {t('common.close')}
          </button>
        </div>
      </div>
      <div class="flex-1 overflow-auto flex items-center justify-center bg-background p-4">
        {#if previewFile.kind === 'image'}
          <img src={previewFile.raw_url} alt={previewFile.original_name} class="max-h-[75dvh] max-w-full object-contain" />
        {:else if previewFile.kind === 'video'}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video src={previewFile.raw_url} controls playsinline class="max-h-[75dvh] max-w-full"></video>
        {:else if previewFile.kind === 'audio'}
          <audio src={previewFile.raw_url} controls class="w-full max-w-md"></audio>
        {:else}
          <div class="py-10 text-center space-y-3 text-xs text-muted-foreground">
            <p>{previewFile.mime_type} &middot; {formatBytes(previewFile.size)}</p>
            <a
              href={`${previewFile.raw_url}?download=1`}
              download={previewFile.original_name}
              class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background"
            >
              <Download class="h-3.5 w-3.5" /> {t('share.downloadFile')}
            </a>
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
