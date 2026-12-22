<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Check,
    Copy,
    Download,
    ExternalLink,
    Maximize2,
    Clock,
    HardDrive,
    Cloud,
    FileWarning,
    FileText,
    FileArchive,
    FileCode2,
    File as FileIcon,
    WrapText,
    Pin,
    BookOpen,
    Code2,
    ListTree,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import LanguageToggle from './LanguageToggle.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import Footer from './Footer.svelte';
  import MarkdownPreview from './MarkdownPreview.svelte';
  import { api, type FileItem } from '../lib/api';
  import type { RenderedMarkdown } from '../lib/markdown';
  import { copyToClipboard, formatDuration } from '../lib/utils';
  import { formatBytes, formatDate, formatRetention, t, tp, translateError } from '../lib/i18n/index.svelte';

  let { id }: { id: string } = $props();

  let file = $state<FileItem | null>(null);
  let textContent = $state<string>('');
  let highlightedLines = $state<string[]>([]);
  let mdRendered = $state<RenderedMarkdown | null>(null);
  let mdMode = $state<'preview' | 'source'>('preview');
  let showToc = $state(typeof window !== 'undefined' ? window.innerWidth >= 1024 : true);

  let loading = $state(true);
  let error = $state('');
  let copiedView = $state(false);
  let copiedRaw = $state(false);
  let copiedText = $state(false);
  let wrapLines = $state(false);
  let mediaEl = $state<HTMLElement | null>(null);

  const isMarkdown = $derived(
    !!file &&
      (file.ext === 'md' ||
        file.ext === 'markdown' ||
        file.language === 'markdown')
  );

  onMount(async () => {
    try {
      file = await api.getPublicFile(id);
      document.title = `${file.original_name} — Claudy`;

      const isMd =
        file.ext === 'md' ||
        file.ext === 'markdown' ||
        file.language === 'markdown';

      if (isMd || file.kind === 'text' || file.kind === 'code' || file.is_note) {
        textContent = await api.getPublicText(id);
        if (isMd) {
          // Lazy-load marked + DOMPurify only for Markdown files
          const { renderMarkdown } = await import('../lib/markdown');
          mdRendered = renderMarkdown(textContent);
        }
        const { highlightCode } = await import('../lib/highlight');
        const html = highlightCode(textContent, file.language || 'plaintext');
        highlightedLines = html.split('\n');
      }
    } catch (e) {
      error = translateError(e, 'viewer.fileNotFoundDesc');
    } finally {
      loading = false;
    }
  });

  async function copyLink(kind: 'view' | 'raw' | 'text') {
    if (!file) return;
    const target = kind === 'view' ? file.view_url : kind === 'raw' ? file.raw_url : textContent;
    const ok = await copyToClipboard(target);
    if (!ok) return;
    if (kind === 'view') {
      copiedView = true;
      setTimeout(() => (copiedView = false), 1800);
    } else if (kind === 'raw') {
      copiedRaw = true;
      setTimeout(() => (copiedRaw = false), 1800);
    } else {
      copiedText = true;
      setTimeout(() => (copiedText = false), 1800);
    }
  }

  function enterFullscreen() {
    if (!mediaEl) return;
    if (document.fullscreenElement) {
      document.exitFullscreen().catch(() => {});
    } else {
      mediaEl.requestFullscreen?.().catch(() => {});
    }
  }
  function handleViewerKeydown(e: KeyboardEvent) {
    const tag = (e.target as HTMLElement | null)?.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === 'f' && (file?.kind === 'image' || file?.kind === 'video')) {
      e.preventDefault();
      enterFullscreen();
    }
  }
</script>

<svelte:window onkeydown={handleViewerKeydown} />

<div class="min-h-screen flex flex-col bg-background text-foreground">
  <header class="sticky top-0 z-20 border-b border-border bg-background">
    <div class="mx-auto flex h-13 max-w-6xl items-center justify-between gap-3 px-4">
      <div class="flex min-w-0 items-center gap-2.5">
        <a href="/" class="flex items-center gap-2 text-sm font-semibold tracking-tight text-foreground shrink-0">
          <Logo size={18} />
          <span>Claudy</span>
        </a>
        {#if file}
          <span class="text-border">/</span>
          <span class="truncate text-sm text-muted-foreground font-mono" title={file.original_name}>
            {file.original_name}
          </span>
          {#if file.pinned}
            <Pin class="h-3.5 w-3.5 text-muted-foreground shrink-0" />
          {/if}
        {/if}
      </div>

      <div class="flex items-center gap-1.5 shrink-0">
        {#if file}
          <button
            type="button"
            onclick={() => copyLink('view')}
            class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-card px-2.5 text-xs font-medium text-foreground transition-colors hover:bg-accent cursor-pointer"
          >
            {#if copiedView}
              <Check class="h-3.5 w-3.5 text-emerald-500" />
              <span>{t('common.copied')}</span>
            {:else}
              <Copy class="h-3.5 w-3.5 text-muted-foreground" />
              <span class="hidden sm:inline">{t('common.copyLink')}</span>
            {/if}
          </button>

          {#if file.kind === 'image' || file.kind === 'video'}
            <button
              type="button"
              onclick={enterFullscreen}
              title={t('viewer.fullscreen')}
              aria-label={t('viewer.fullscreen')}
              class="inline-flex h-8 w-8 items-center justify-center rounded-md border border-border bg-card text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
            >
              <Maximize2 class="h-3.5 w-3.5" />
            </button>
          {/if}

          <a
            href={`${file.raw_url}?download=1`}
            download={file.original_name}
            class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background transition-opacity hover:opacity-90"
          >
            <Download class="h-3.5 w-3.5" />
            <span class="hidden sm:inline">{t('common.download')}</span>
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
    {:else if error || !file}
      <div class="my-auto flex max-w-sm flex-col items-center gap-3 rounded-xl border border-border bg-card p-8 text-center">
        <FileWarning class="h-8 w-8 text-muted-foreground" />
        <h1 class="text-base font-medium">{t('viewer.fileNotFound')}</h1>
        <p class="text-xs text-muted-foreground">
          {error || t('viewer.fileNotFoundDesc')}
        </p>
      </div>
    {:else}
      <div class="w-full max-w-6xl flex flex-col gap-4">
        {#if file.kind === 'image'}
          <div
            bind:this={mediaEl}
            class="relative flex items-center justify-center overflow-hidden rounded-xl border border-border bg-card min-h-[260px] max-h-[76vh]"
          >
            <img
              src={file.raw_url}
              alt={file.original_name}
              class="max-h-[76vh] w-auto max-w-full object-contain select-none"
            />
          </div>
        {:else if file.kind === 'video'}
          <div
            bind:this={mediaEl}
            class="relative flex items-center justify-center overflow-hidden rounded-xl border border-border bg-background min-h-[260px] max-h-[76vh]"
          >
            <!-- svelte-ignore a11y_media_has_caption -->
            <video
              src={file.raw_url}
              controls
              playsinline
              preload="metadata"
              class="max-h-[76vh] w-full object-contain"
            ></video>
          </div>
        {:else if file.kind === 'audio'}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-8">
            <p class="text-sm font-medium font-mono">{file.original_name}</p>
            <audio src={file.raw_url} controls preload="metadata" class="w-full max-w-lg"></audio>
          </div>
        {:else if isMarkdown && mdRendered}
          <!-- Markdown Document Viewer (Preview / Source + TOC) -->
          <div class="overflow-hidden rounded-xl border border-border bg-card">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-muted/40 px-4 py-2 text-xs">
              <div class="flex items-center gap-2">
                <div class="inline-flex rounded-md border border-border bg-background p-0.5">
                  <button
                    type="button"
                    onclick={() => (mdMode = 'preview')}
                    class={`inline-flex items-center gap-1.5 rounded px-2.5 py-1 text-xs transition-colors cursor-pointer ${
                      mdMode === 'preview' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <BookOpen class="h-3.5 w-3.5" />
                    <span>{t('viewer.preview')}</span>
                  </button>
                  <button
                    type="button"
                    onclick={() => (mdMode = 'source')}
                    class={`inline-flex items-center gap-1.5 rounded px-2.5 py-1 text-xs transition-colors cursor-pointer ${
                      mdMode === 'source' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <Code2 class="h-3.5 w-3.5" />
                    <span>{t('viewer.source')}</span>
                  </button>
                </div>

                {#if mdMode === 'preview' && mdRendered.toc.length > 0}
                  <button
                    type="button"
                    onclick={() => (showToc = !showToc)}
                    class={`inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] transition-colors cursor-pointer ${
                      showToc ? 'border-foreground/40 bg-accent text-foreground' : 'border-border text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <ListTree class="h-3.5 w-3.5" />
                    <span>{t('viewer.contents', { count: mdRendered.toc.length })}</span>
                  </button>
                {/if}
              </div>

              <div class="flex items-center gap-1.5">
                {#if mdMode === 'source'}
                  <button
                    type="button"
                    onclick={() => (wrapLines = !wrapLines)}
                    class={`inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] transition-colors cursor-pointer ${
                      wrapLines ? 'border-foreground bg-foreground text-background' : 'border-border text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <WrapText class="h-3 w-3" />
                    <span>{t('viewer.wrap')}</span>
                  </button>
                {/if}
                <button
                  type="button"
                  onclick={() => copyLink('text')}
                  class="inline-flex items-center gap-1 rounded border border-border bg-background px-2 py-1 text-[11px] text-foreground hover:bg-accent cursor-pointer"
                >
                  {#if copiedText}
                    <Check class="h-3 w-3 text-emerald-500" />
                    <span>{t('viewer.copiedSource')}</span>
                  {:else}
                    <Copy class="h-3 w-3 text-muted-foreground" />
                    <span>{t('viewer.copySource')}</span>
                  {/if}
                </button>
              </div>
            </div>

            {#if mdMode === 'preview'}
              <div class="flex flex-col lg:flex-row">
                {#if showToc && mdRendered.toc.length > 0}
                  <aside class="lg:w-60 shrink-0 border-b lg:border-b-0 lg:border-r border-border bg-muted/20 p-4">
                    <div class="lg:sticky lg:top-18 space-y-1">
                      <p class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">
                        {t('viewer.onThisPage')}
                      </p>
                      <nav class="space-y-1 max-h-[65vh] overflow-y-auto pr-1">
                        {#each mdRendered.toc as item}
                          <a
                            href={`#${item.id}`}
                            style={`padding-left: ${Math.max(0, item.level - 1) * 10}px`}
                            class="block truncate py-0.5 text-xs text-muted-foreground hover:text-foreground transition-colors"
                            title={item.text}
                          >
                            {item.text}
                          </a>
                        {/each}
                      </nav>
                    </div>
                  </aside>
                {/if}

                <div class="min-w-0 flex-1 px-5 py-6 sm:px-8 sm:py-7">
                  <MarkdownPreview
                    html={mdRendered.html}
                    codeBlocks={mdRendered.codeBlocks}
                    mermaidBlocks={mdRendered.mermaidBlocks}
                    mathBlocks={mdRendered.mathBlocks}
                    truncated={mdRendered.truncated}
                  />
                </div>
              </div>
            {:else}
              <div class="max-h-[72vh] overflow-auto p-3 font-mono text-xs leading-relaxed">
                <table class="w-full border-collapse">
                  <tbody>
                    {#each highlightedLines as line, idx}
                      <tr>
                        <td class="select-none pr-4 text-right align-top text-muted-foreground/50 w-10">{idx + 1}</td>
                        <td class={wrapLines ? 'whitespace-pre-wrap break-all' : 'whitespace-pre'}>
                          {@html line || '&nbsp;'}
                        </td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              </div>
            {/if}
          </div>
        {:else if file.kind === 'text' || file.kind === 'code' || file.is_note}
          <div class="overflow-hidden rounded-xl border border-border bg-card">
            <div class="flex items-center justify-between border-b border-border bg-muted/40 px-3.5 py-2 text-xs">
              <div class="flex items-center gap-2 text-muted-foreground font-mono">
                <FileCode2 class="h-3.5 w-3.5" />
                <span>{file.language || 'plaintext'}</span>
                <span>&middot;</span>
                <span>{tp('plural.line', highlightedLines.length)}</span>
              </div>
              <div class="flex items-center gap-1.5">
                <button
                  type="button"
                  onclick={() => (wrapLines = !wrapLines)}
                  class={`inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] transition-colors cursor-pointer ${
                    wrapLines ? 'border-foreground bg-foreground text-background' : 'border-border text-muted-foreground hover:text-foreground'
                  }`}
                >
                  <WrapText class="h-3 w-3" />
                  <span>{t('viewer.wrap')}</span>
                </button>
                <button
                  type="button"
                  onclick={() => copyLink('text')}
                  class="inline-flex items-center gap-1 rounded border border-border px-2 py-1 text-[11px] text-foreground hover:bg-accent cursor-pointer"
                >
                  {#if copiedText}
                    <Check class="h-3 w-3 text-emerald-500" />
                    <span>{t('common.copied')}</span>
                  {:else}
                    <Copy class="h-3 w-3 text-muted-foreground" />
                    <span>{t('viewer.copyCode')}</span>
                  {/if}
                </button>
              </div>
            </div>
            <div class="max-h-[70vh] overflow-auto p-3 font-mono text-xs leading-relaxed">
              <table class="w-full border-collapse">
                <tbody>
                  {#each highlightedLines as line, idx}
                    <tr>
                      <td class="select-none pr-4 text-right align-top text-muted-foreground/50 w-10">{idx + 1}</td>
                      <td class={wrapLines ? 'whitespace-pre-wrap break-all' : 'whitespace-pre'}>
                        {@html line || '&nbsp;'}
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          </div>
        {:else}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-10 text-center">
            <div class="flex h-12 w-12 items-center justify-center rounded-xl border border-border bg-muted text-muted-foreground">
              {#if file.kind === 'archive'}
                <FileArchive class="h-6 w-6" />
              {:else if file.kind === 'pdf'}
                <FileText class="h-6 w-6" />
              {:else}
                <FileIcon class="h-6 w-6" />
              {/if}
            </div>
            <div>
              <h1 class="text-sm font-semibold font-mono">{file.original_name}</h1>
              <p class="mt-1 text-xs text-muted-foreground">
                {formatBytes(file.size)} &middot; {file.mime_type}
              </p>
            </div>
            <div class="flex flex-wrap items-center justify-center gap-2">
              {#if file.kind === 'pdf'}
                <a
                  href={file.raw_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  class="inline-flex h-9 items-center gap-2 rounded-md border border-border bg-background px-4 text-xs font-medium text-foreground hover:bg-accent"
                >
                  <ExternalLink class="h-3.5 w-3.5" />
                  <span>{t('viewer.openPdf')}</span>
                </a>
              {/if}
              <a
                href={`${file.raw_url}?download=1`}
                download={file.original_name}
                class="inline-flex h-9 items-center gap-2 rounded-md bg-foreground px-4 text-xs font-medium text-background hover:opacity-90"
              >
                <Download class="h-3.5 w-3.5" />
                <span>{t('viewer.downloadOriginal')}</span>
              </a>
            </div>
          </div>
        {/if}

        <!-- Metadata footer -->
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-card px-4 py-3 text-xs text-muted-foreground">
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5">
            <span class="font-mono text-foreground">{formatBytes(file.size)}</span>
            {#if file.width && file.height}
              <span class="font-mono">{file.width}&times;{file.height}</span>
            {/if}
            {#if file.duration_ms}
              <span class="font-mono">{formatDuration(file.duration_ms)}</span>
            {/if}
            <span>{formatDate(file.uploaded_at)}</span>
            <span class="font-mono">{file.mime_type}</span>
            <span class="inline-flex items-center gap-1">
              {#if file.storage_type === 'local'}
                <HardDrive class="h-3.5 w-3.5" /> SSD
              {:else}
                <Cloud class="h-3.5 w-3.5" /> OCI
              {/if}
            </span>
            <span class="inline-flex items-center gap-1">
              <Clock class="h-3.5 w-3.5" />
              {formatRetention(file.expires_at, file.pinned)}
            </span>
          </div>

          <div class="flex items-center gap-2">
            <button
              type="button"
              onclick={() => copyLink('raw')}
              class="inline-flex items-center gap-1 rounded border border-border px-2 py-1 text-xs text-foreground transition-colors hover:bg-accent cursor-pointer"
            >
              {#if copiedRaw}
                <Check class="h-3 w-3 text-emerald-500" />
                <span>{t('viewer.directUrlCopied')}</span>
              {:else}
                <Copy class="h-3 w-3 text-muted-foreground" />
                <span>{t('viewer.copyDirectUrl')}</span>
              {/if}
            </button>
            <a
              href={file.raw_url}
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 rounded border border-border px-2 py-1 text-xs text-foreground transition-colors hover:bg-accent"
            >
              <span>{t('viewer.raw')}</span>
              <ExternalLink class="h-3 w-3 text-muted-foreground" />
            </a>
          </div>
        </div>
      </div>
    {/if}
  </main>
  <Footer />
</div>
