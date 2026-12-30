<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Check,
    ChevronLeft,
    ChevronRight,
    Copy,
    Download,
    ExternalLink,
    Image as ImageIcon,
    Maximize2,
    PictureInPicture2,
    QrCode,
    ZoomIn,
    ZoomOut,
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
    Lock,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import LanguageToggle from './LanguageToggle.svelte';
  import LoadingSkeleton from './LoadingSkeleton.svelte';
  import QrCodeModal from './QrCodeModal.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import Footer from './Footer.svelte';
  import MarkdownPreview from './MarkdownPreview.svelte';
  import { api, type ArchiveListing, type FileItem, type FileNeighbors } from '../lib/api';
  import type { RenderedMarkdown } from '../lib/markdown';
  import { copyImageToClipboard, copyToClipboard, formatDuration } from '../lib/utils';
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
  let copiedImage = $state(false);
  let qrOpen = $state(false);
  let wrapLines = $state(false);
  let mediaEl = $state<HTMLElement | null>(null);
  let videoEl = $state<HTMLVideoElement | null>(null);
  let audioEl = $state<HTMLAudioElement | null>(null);
  let playbackRate = $state(1);

  // Image zoom & pan state
  let imgZoom = $state(1);
  let imgPanX = $state(0);
  let imgPanY = $state(0);
  let isPanning = $state(false);
  let panStartX = 0;
  let panStartY = 0;

  // Archive preview & authorized neighbor navigation
  let archiveData = $state<ArchiveListing | null>(null);
  let archiveError = $state(false);
  let neighbors = $state<FileNeighbors | null>(null);

  const canPiP = $derived(typeof document !== 'undefined' && 'pictureInPictureEnabled' in document && (document as Document & { pictureInPictureEnabled?: boolean }).pictureInPictureEnabled);

  const isMarkdown = $derived(
    !!file &&
      (file.ext === 'md' ||
        file.ext === 'markdown' ||
        file.language === 'markdown')
  );

  const isZip = $derived(
    !!file &&
      (file.ext?.toLowerCase() === 'zip' ||
        file.mime_type === 'application/zip' ||
        file.mime_type === 'application/x-zip-compressed')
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
      } else if (
        file.ext?.toLowerCase() === 'zip' ||
        file.mime_type === 'application/zip' ||
        file.mime_type === 'application/x-zip-compressed'
      ) {
        api.getFileArchive(id).then((res) => { archiveData = res; }).catch(() => { archiveError = true; });
      }

      // Authorized neighbor navigation (only attempt when a session cookie is present to avoid 401 noise on public pages)
      if (typeof document !== 'undefined' && document.cookie.includes('claudy_csrf=')) {
        api.getFileNeighbors(id).then((res) => {
          if (res && (res.prev_id || res.next_id)) neighbors = res;
        }).catch(() => {});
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
  function setSpeed(rate: number) {
    playbackRate = rate;
    if (videoEl) videoEl.playbackRate = rate;
    if (audioEl) audioEl.playbackRate = rate;
  }

  function togglePiP() {
    if (!videoEl || !canPiP) return;
    if (document.pictureInPictureElement) {
      document.exitPictureInPicture?.().catch(() => {});
    } else {
      videoEl.requestPictureInPicture?.().catch(() => {});
    }
  }

  function resetZoom() {
    imgZoom = 1;
    imgPanX = 0;
    imgPanY = 0;
  }

  function zoomBy(delta: number) {
    const next = Math.min(5, Math.max(0.25, Math.round((imgZoom + delta) * 100) / 100));
    imgZoom = next;
    if (next <= 1) { imgPanX = 0; imgPanY = 0; }
  }

  function onImgWheel(e: WheelEvent) {
    if (!e.ctrlKey && !e.metaKey && imgZoom === 1) return;
    e.preventDefault();
    zoomBy(e.deltaY < 0 ? 0.25 : -0.25);
  }

  function onImgPointerDown(e: PointerEvent) {
    if (imgZoom <= 1) return;
    isPanning = true;
    panStartX = e.clientX - imgPanX;
    panStartY = e.clientY - imgPanY;
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
  }

  function onImgPointerMove(e: PointerEvent) {
    if (!isPanning) return;
    imgPanX = e.clientX - panStartX;
    imgPanY = e.clientY - panStartY;
  }

  function onImgPointerUp() {
    isPanning = false;
  }

  function navigateTo(targetId?: string) {
    if (!targetId) return;
    window.location.href = `/${encodeURIComponent(targetId)}`;
  }

  function formatBitrate(bps?: number): string {
    if (!bps || bps <= 0) return '';
    return bps >= 1_000_000 ? `${(bps / 1_000_000).toFixed(2)} Mbps` : `${Math.round(bps / 1000)} kbps`;
  }

  function formatSampleRate(hz?: number): string {
    if (!hz || hz <= 0) return '';
    return `${(hz / 1000).toFixed(hz % 1000 === 0 ? 0 : 1)} kHz`;
  }

  async function copyImage() {
    if (!file) return;
    if (await copyImageToClipboard(file.raw_url)) {
      copiedImage = true;
      setTimeout(() => (copiedImage = false), 1800);
    }
  }

  function handleViewerKeydown(e: KeyboardEvent) {
    const tag = (e.target as HTMLElement | null)?.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === 'f' && (file?.kind === 'image' || file?.kind === 'video')) {
      e.preventDefault();
      enterFullscreen();
    } else if (e.key === 'ArrowLeft' && neighbors?.prev_id) {
      e.preventDefault();
      navigateTo(neighbors.prev_id);
    } else if (e.key === 'ArrowRight' && neighbors?.next_id) {
      e.preventDefault();
      navigateTo(neighbors.next_id);
    }
  }
</script>

<svelte:window onkeydown={handleViewerKeydown} />

<div class="min-h-screen flex flex-col bg-background text-foreground">
  <header class="sticky top-0 z-20 glass-header">
    <div class="mx-auto flex h-13 max-w-6xl items-center justify-between gap-3 px-4">
      <div class="flex min-w-0 items-center gap-2.5">
        <a href="/" class="flex items-center gap-2 text-sm font-semibold tracking-tight text-foreground shrink-0">
          <Logo size={18} />
          <span>Claudy</span>
        </a>
        {#if file}
          <span class="text-border">/</span>
          <span class="truncate text-sm font-medium text-foreground/90" title={file.original_name}>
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
              <Check class="h-3.5 w-3.5 text-emerald-500 claudy-icon-pop" />
              <span>{t('common.copied')}</span>
            {:else}
              <Copy class="h-3.5 w-3.5 text-muted-foreground" />
              <span class="hidden sm:inline">{t('common.copyLink')}</span>
            {/if}
          </button>

          {#if file.kind === 'image' && file.mime_type !== 'image/svg+xml'}
            <button
              type="button"
              onclick={copyImage}
              title={t('files.copyImage')}
              aria-label={t('files.copyImage')}
              class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-card px-2.5 text-xs font-medium text-foreground transition-colors hover:bg-accent cursor-pointer"
            >
              {#if copiedImage}
                <Check class="h-3.5 w-3.5 text-emerald-500 claudy-icon-pop" />
                <span class="hidden sm:inline">{t('common.copied')}</span>
              {:else}
                <ImageIcon class="h-3.5 w-3.5 text-muted-foreground" />
                <span class="hidden md:inline">{t('files.copyImage')}</span>
              {/if}
            </button>
          {/if}

          <button
            type="button"
            onclick={() => (qrOpen = true)}
            title={t('qr.show')}
            aria-label={t('qr.show')}
            class="inline-flex h-8 w-8 items-center justify-center rounded-md border border-border bg-card text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <QrCode class="h-3.5 w-3.5" />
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
      <LoadingSkeleton variant="viewer" />
    {:else if error || !file}
      <div class="my-auto flex max-w-sm flex-col items-center gap-3 px-4 py-12 text-center">
        <FileWarning class="h-8 w-8 text-muted-foreground" />
        <h1 class="section-title text-base">{t('viewer.fileNotFound')}</h1>
        <p class="text-xs text-muted-foreground">
          {error || t('viewer.fileNotFoundDesc')}
        </p>
      </div>
    {:else}
      <div class="w-full max-w-6xl flex flex-col gap-4">
        {#if file.kind === 'image'}
          <div class="space-y-2">
            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div
              bind:this={mediaEl}
              onwheel={onImgWheel}
              onpointerdown={onImgPointerDown}
              onpointermove={onImgPointerMove}
              onpointerup={onImgPointerUp}
              onpointercancel={onImgPointerUp}
              class="relative flex items-center justify-center overflow-hidden rounded-xl border border-border bg-card min-h-[260px] max-h-[76vh] touch-pan-y"
              class:cursor-grab={imgZoom > 1 && !isPanning}
              class:cursor-grabbing={isPanning}
            >
              <img
                src={file.raw_url}
                alt={file.original_name}
                draggable="false"
                style={`transform: translate(${imgPanX}px, ${imgPanY}px) scale(${imgZoom}); transition: ${isPanning ? 'none' : 'transform 120ms ease-out'};`}
                class="max-h-[76vh] w-auto max-w-full object-contain select-none"
              />
            </div>
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div class="inline-flex items-center gap-1 rounded-md border border-border bg-card p-0.5">
                <button type="button" onclick={() => zoomBy(-0.25)} title={t('viewer.zoomOut')} aria-label={t('viewer.zoomOut')} class="inline-flex h-7 w-7 items-center justify-center rounded hover:bg-accent cursor-pointer"><ZoomOut class="h-3.5 w-3.5" /></button>
                <span class="px-1.5 font-mono text-[11px] text-muted-foreground min-w-[3rem] text-center">{Math.round(imgZoom * 100)}%</span>
                <button type="button" onclick={() => zoomBy(0.25)} title={t('viewer.zoomIn')} aria-label={t('viewer.zoomIn')} class="inline-flex h-7 w-7 items-center justify-center rounded hover:bg-accent cursor-pointer"><ZoomIn class="h-3.5 w-3.5" /></button>
                <button type="button" onclick={resetZoom} class="h-7 rounded px-2 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">{t('viewer.fitScreen')}</button>
                <button type="button" onclick={() => { imgZoom = 1; imgPanX = 0; imgPanY = 0; if (file?.width) imgZoom = 2; }} class="h-7 rounded px-2 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">{t('viewer.originalSize')}</button>
              </div>
              {#if neighbors}
                <div class="inline-flex items-center gap-1">
                  <button type="button" disabled={!neighbors.prev_id} onclick={() => navigateTo(neighbors?.prev_id)} aria-label={t('viewer.prevFile')} class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 text-[11px] hover:bg-accent disabled:opacity-40 cursor-pointer"><ChevronLeft class="h-3.5 w-3.5" /></button>
                  <span class="font-mono text-[11px] text-muted-foreground px-1">{neighbors.index}/{neighbors.total}</span>
                  <button type="button" disabled={!neighbors.next_id} onclick={() => navigateTo(neighbors?.next_id)} aria-label={t('viewer.nextFile')} class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 text-[11px] hover:bg-accent disabled:opacity-40 cursor-pointer"><ChevronRight class="h-3.5 w-3.5" /></button>
                </div>
              {/if}
            </div>
          </div>
        {:else if file.kind === 'video'}
          <div class="space-y-2">
            <div
              bind:this={mediaEl}
              class="relative flex items-center justify-center overflow-hidden rounded-xl border border-border bg-background min-h-[260px] max-h-[76vh]"
            >
              <!-- svelte-ignore a11y_media_has_caption -->
              <video
                bind:this={videoEl}
                src={file.raw_url}
                controls
                playsinline
                preload="metadata"
                class="max-h-[76vh] w-full object-contain"
              ></video>
            </div>
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div class="inline-flex items-center gap-1.5">
                <label class="text-[11px] text-muted-foreground" for="vid-speed">{t('viewer.speed')}</label>
                <select id="vid-speed" value={String(playbackRate)} onchange={(e) => setSpeed(Number(e.currentTarget.value))} class="h-7 rounded border border-border bg-card px-2 font-mono text-[11px]">
                  {#each [0.5, 0.75, 1, 1.25, 1.5, 2] as r}
                    <option value={String(r)}>{r}x</option>
                  {/each}
                </select>
                {#if canPiP}
                  <button type="button" onclick={togglePiP} title={t('viewer.pip')} aria-label={t('viewer.pip')} class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 text-[11px] hover:bg-accent cursor-pointer">
                    <PictureInPicture2 class="h-3.5 w-3.5" />
                  </button>
                {/if}
              </div>
              {#if neighbors}
                <div class="inline-flex items-center gap-1">
                  <button type="button" disabled={!neighbors.prev_id} onclick={() => navigateTo(neighbors?.prev_id)} aria-label={t('viewer.prevFile')} class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 text-[11px] hover:bg-accent disabled:opacity-40 cursor-pointer"><ChevronLeft class="h-3.5 w-3.5" /></button>
                  <span class="font-mono text-[11px] text-muted-foreground px-1">{neighbors.index}/{neighbors.total}</span>
                  <button type="button" disabled={!neighbors.next_id} onclick={() => navigateTo(neighbors?.next_id)} aria-label={t('viewer.nextFile')} class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 text-[11px] hover:bg-accent disabled:opacity-40 cursor-pointer"><ChevronRight class="h-3.5 w-3.5" /></button>
                </div>
              {/if}
            </div>
          </div>
        {:else if file.kind === 'audio'}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-6 sm:p-8">
            <p class="text-base font-semibold tracking-tight break-all text-center">{file.original_name}</p>
            <audio bind:this={audioEl} src={file.raw_url} controls preload="metadata" class="w-full max-w-lg"></audio>
            <div class="flex flex-wrap items-center justify-center gap-3 text-[11px] text-muted-foreground">
              <div class="inline-flex items-center gap-1.5">
                <label for="aud-speed">{t('viewer.speed')}</label>
                <select id="aud-speed" value={String(playbackRate)} onchange={(e) => setSpeed(Number(e.currentTarget.value))} class="h-6 rounded border border-border bg-background px-1.5 font-mono text-[11px]">
                  {#each [0.5, 0.75, 1, 1.25, 1.5, 2] as r}
                    <option value={String(r)}>{r}x</option>
                  {/each}
                </select>
              </div>
              {#if file.duration_ms}<span>{formatDuration(file.duration_ms)}</span>{/if}
              {#if file.audio_codec}<span class="font-mono uppercase">{file.audio_codec}</span>{/if}
              {#if file.bitrate}<span class="font-mono">{formatBitrate(file.bitrate)}</span>{/if}
              {#if file.sample_rate}<span class="font-mono">{formatSampleRate(file.sample_rate)}</span>{/if}
            </div>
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
        {:else if file.kind === 'pdf'}
          <div class="space-y-2">
            <div class="overflow-hidden rounded-xl border border-border bg-card">
              <iframe
                src={file.raw_url}
                title={file.original_name}
                class="h-[74vh] w-full bg-background"
              ></iframe>
            </div>
            <div class="flex flex-wrap items-center justify-end gap-2">
              <a
                href={file.raw_url}
                target="_blank"
                rel="noopener noreferrer"
                class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-card px-3 text-xs font-medium text-foreground hover:bg-accent"
              >
                <ExternalLink class="h-3.5 w-3.5" />
                <span>{t('viewer.openPdf')}</span>
              </a>
              <a
                href={`${file.raw_url}?download=1`}
                download={file.original_name}
                class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90"
              >
                <Download class="h-3.5 w-3.5" />
                <span>{t('viewer.downloadOriginal')}</span>
              </a>
            </div>
          </div>
        {:else if isZip}
          <div class="overflow-hidden rounded-xl border border-border bg-card">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-muted/40 px-4 py-2.5 text-xs">
              <div class="flex flex-wrap items-center gap-2">
                <FileArchive class="h-4 w-4 text-muted-foreground" />
                <span class="font-medium">{t('viewer.archiveContents')}</span>
                {#if archiveData}
                  <span class="text-muted-foreground">&middot; {t('viewer.archiveEntries', { count: archiveData.entry_count })}</span>
                  <span class="text-muted-foreground">&middot; {t('viewer.archiveUncompressed', { size: formatBytes(archiveData.total_uncompressed_bytes) })}</span>
                  {#if archiveData.encrypted}
                    <span class="inline-flex items-center gap-1 rounded border border-border px-1.5 py-0.5 text-[10px] text-amber-500">
                      <Lock class="h-2.5 w-2.5" /> {t('viewer.archiveEncrypted')}
                    </span>
                  {/if}
                {/if}
              </div>
              <a
                href={`${file.raw_url}?download=1`}
                download={file.original_name}
                class="inline-flex h-7 items-center gap-1.5 rounded bg-foreground px-2.5 text-[11px] font-medium text-background hover:opacity-90"
              >
                <Download class="h-3 w-3" />
                <span>{t('common.download')}</span>
              </a>
            </div>
            {#if archiveError}
              <div class="p-6 text-center text-xs text-muted-foreground">{t('viewer.archiveUnavailable')}</div>
            {:else if !archiveData}
              <div class="p-4"><LoadingSkeleton variant="list" count={5} /></div>
            {:else if archiveData.entries.length === 0}
              <div class="p-6 text-center text-xs text-muted-foreground">{t('viewer.archiveEmpty')}</div>
            {:else}
              {#if archiveData.truncated}
                <div class="border-b border-border px-4 py-1.5 text-[11px] text-muted-foreground">{t('viewer.archiveTruncated')}</div>
              {/if}
              <div class="max-h-[60vh] overflow-auto">
                <table class="w-full text-xs">
                  <tbody class="divide-y divide-border">
                    {#each archiveData.entries as ent, idx (`${idx}:${ent.name}`)}
                      <tr class="hover:bg-muted/30">
                        <td class="px-4 py-1.5 font-mono break-all">
                          {#if ent.encrypted}<Lock class="inline h-3 w-3 mr-1 text-amber-500" />{/if}
                          {ent.name}
                        </td>
                        <td class="px-4 py-1.5 text-right font-mono text-muted-foreground whitespace-nowrap">
                          {ent.is_dir ? '—' : formatBytes(ent.size)}
                        </td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              </div>
            {/if}
          </div>
        {:else}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-10 text-center">
            <div class="flex h-12 w-12 items-center justify-center rounded-xl border border-border bg-muted text-muted-foreground">
              {#if file.kind === 'archive'}
                <FileArchive class="h-6 w-6" />
              {:else}
                <FileIcon class="h-6 w-6" />
              {/if}
            </div>
            <div>
              <h1 class="text-base page-title text-foreground">{file.original_name}</h1>
              <p class="mt-1 text-xs text-muted-foreground">
                {formatBytes(file.size)} &middot; {file.mime_type}
              </p>
            </div>
            <div class="flex flex-wrap items-center justify-center gap-2">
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

        <!-- Unified Metadata Strip (keeps focus on file content) -->
        <div class="surface-panel px-4 py-3.5 space-y-2.5 text-xs text-muted-foreground">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5">
              <span class="font-mono font-medium text-foreground">{formatBytes(file.size)}</span>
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
                class="inline-flex items-center gap-1 rounded-md border border-border bg-background px-2.5 py-1 text-xs text-foreground transition-colors hover:bg-accent cursor-pointer"
              >
                {#if copiedRaw}
                  <Check class="h-3 w-3 text-emerald-500 claudy-icon-pop" />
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
                class="inline-flex items-center gap-1 rounded-md border border-border bg-background px-2.5 py-1 text-xs text-foreground transition-colors hover:bg-accent"
              >
                <span>{t('viewer.raw')}</span>
                <ExternalLink class="h-3 w-3 text-muted-foreground" />
              </a>
            </div>
          </div>

          {#if file.media_format || file.video_codec || file.audio_codec || file.fps || file.bitrate || file.sample_rate || file.archive_entries || file.sha256}
            <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-muted-foreground">
              <span class="font-medium text-foreground">{t('viewer.metadata')}</span>
              {#if file.media_format}<span>{t('viewer.format')}: <span class="font-mono text-foreground uppercase">{file.media_format}</span></span>{/if}
              {#if file.fps}<span>{t('viewer.fps')}: <span class="font-mono text-foreground">{file.fps}</span></span>{/if}
              {#if file.video_codec}<span>{t('viewer.videoCodec')}: <span class="font-mono text-foreground uppercase">{file.video_codec}</span></span>{/if}
              {#if file.audio_codec}<span>{t('viewer.audioCodec')}: <span class="font-mono text-foreground uppercase">{file.audio_codec}</span></span>{/if}
              {#if file.bitrate}<span>{t('viewer.bitrate')}: <span class="font-mono text-foreground">{formatBitrate(file.bitrate)}</span></span>{/if}
              {#if file.sample_rate}<span>{t('viewer.sampleRate')}: <span class="font-mono text-foreground">{formatSampleRate(file.sample_rate)}</span></span>{/if}
              {#if file.archive_entries}<span>{t('viewer.archiveEntries', { count: file.archive_entries })}</span>{/if}
              {#if file.sha256}<span class="truncate max-w-[14rem]" title={file.sha256}>{t('viewer.sha256')}: <span class="font-mono text-foreground">{file.sha256.slice(0, 16)}&hellip;</span></span>{/if}
            </div>
          {/if}
        </div>
      </div>
    {/if}
  </main>
  <Footer />
</div>

{#if qrOpen && file}
  <QrCodeModal url={window.location.href} title={file.original_name} onClose={() => (qrOpen = false)} />
{/if}
